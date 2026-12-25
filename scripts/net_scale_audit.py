#!/usr/bin/env python3
"""Score a fixed sample and run cold UCI depth searches with NGN networks."""

import argparse
from concurrent.futures import ThreadPoolExecutor
import csv
import hashlib
import json
from pathlib import Path
import random
import re
from statistics import median
import subprocess
import sys

SEED = 20261124
MARGINS = {
    "FutilityMargin": 98,
    "ReverseFutilityMargin": 57,
    "DeltaMargin": 301,
    "SEECaptureThreshold": 106,
}
COUNTERS = ("nodes", "fut", "rfp", "qdelta", "seecap", "seeq", "qsee", "lmrre")
EVAL = re.compile(r"info string eval backend (ngnn\d+) score_cp (-?\d+) "
                  r"pov side-to-move policy base-SearchSTM correction-history excluded")
COUNTER_LINES = ("stats", "sd_prune", "sd_q", "sd_lmr")
DEPTH = 10
SEARCH_COUNT = 200
TOLERANCE = 0.10


class UCI:
    def __init__(self, binary):
        self.process = subprocess.Popen([binary.resolve()], stdin=subprocess.PIPE,
                                        stdout=subprocess.PIPE, text=True)

    def __enter__(self):
        return self

    def __exit__(self, kind, error, trace):
        if error is None:
            self.send("quit")
            self.process.communicate(timeout=10)
            if self.process.returncode:
                raise RuntimeError(f"engine exited {self.process.returncode}")
        else:
            self.process.kill()
            self.process.communicate(timeout=10)

    def send(self, commands):
        self.process.stdin.write(commands + "\n")
        self.process.stdin.flush()

    def read(self):
        line = self.process.stdout.readline()
        if not line:
            raise RuntimeError("unexpected UCI EOF")
        line = line.rstrip()
        if line.startswith("info string error"):
            raise RuntimeError(line)
        return line

    def until(self, marker):
        lines = []
        while True:
            line = self.read()
            if line.startswith(marker):
                return lines, line
            lines.append(line)

    def option(self, name, value, verify=False):
        self.send(f"setoption name {name} value {value}")
        if verify:
            self.send(f"getoption name {name}")
            _, current = self.until("info string option current: ")
            if current != f"info string option current: {name} = {value}":
                raise RuntimeError(f"expected {name}={value}, got {current}")

    def scores(self, positions, backend):
        values = []
        # Keep each write below the pipe's atomic-write limit, then drain its replies.
        for start in range(0, len(positions), 24):
            chunk = positions[start:start + 24]
            self.send("\n".join(f"position fen {fen}\neval" for fen in chunk))
            for _ in chunk:
                line = self.read()
                match = EVAL.fullmatch(line)
                if not match or match[1] != backend:
                    raise RuntimeError(f"expected {backend} eval, received {line!r}")
                values.append(int(match[2]))
        return values

    def search(self, fen, depth):
        self.send(f"ucinewgame\nisready")
        self.until("readyok")
        self.send(f"position fen {fen}\ngo depth {depth}")
        lines, best = self.until("bestmove ")
        iterations = [line.split() for line in lines if line.startswith("info depth ")]
        signature = []
        for fields in iterations:
            indices = [fields.index(key) for key in ("depth", "seldepth", "score", "nodes", "hashfull", "pv")]
            d, sel, score, nodes, hashfull, pv = indices
            signature.append({
                "depth": int(fields[d + 1]), "seldepth": int(fields[sel + 1]),
                "score": fields[score + 1:score + 3], "nodes": int(fields[nodes + 1]),
                "hashfull": int(fields[hashfull + 1]), "pv": fields[pv + 1:],
            })
        # The engine can finish early after proving mate. Reject any other
        # incomplete search, including a fallback move without a depth report.
        if not signature or (signature[-1]["depth"] != depth and signature[-1]["score"][0] != "mate"):
            raise RuntimeError(f"incomplete depth-{depth} search for {fen}: {lines!r}")
        stats = {}
        for line in lines:
            fields = line.split()
            if fields[:2] == ["info", "string"] and len(fields) > 2 and fields[2] in COUNTER_LINES:
                for key, value in zip(fields[3::2], fields[4::2]):
                    count = int(value)
                    if key in stats and stats[key] != count:
                        raise RuntimeError(f"inconsistent {key} counter")
                    stats[key] = count
        extra = [line for line in lines if not line.startswith("info depth ")]
        return {"bestmove": best, "iterations": signature, "extra": extra}, stats


def settings(path):
    options = {}
    for line in path.read_text().splitlines():
        name, value = line.split("=", 1)
        if name in options:
            raise ValueError(f"duplicate UCI option {name}")
        options[name] = int(value)
    if len(options) != 12 or any(options.get(name) != value for name, value in MARGINS.items()):
        raise ValueError("expected all 12 A2 settings with the recorded margins")
    return {**options, "W2MaterialScale": 1}


def measure(binary, path, backend, positions, options, search_count):
    with UCI(binary) as uci:
        uci.send("uci")
        uci.until("uciok")
        uci.option("EvalFile", path)
        uci.option("UseNNUE", "true")
        uci.option("W2MaterialScale", 0, verify=True)
        raw = uci.scores(positions, backend)
        for name, value in options.items():
            uci.option(name, value, verify=True)
        scaled = uci.scores(positions, backend)
        rows = []
        if search_count:
            uci.option("Threads", 1)
            uci.option("Hash", 128)
            uci.option("OwnBook", "false")
            uci.send("debug on")
        for fen in positions[:search_count]:
            signature, stats = uci.search(fen, DEPTH)
            last = signature["iterations"][-1]
            if stats["depth"] != last["depth"] or stats["nodes"] != last["nodes"]:
                raise RuntimeError(f"debug counters disagree with final iteration for {fen}")
            rows.append((last["depth"], *(stats[key] for key in COUNTERS)))
        return raw, scaled, rows


def slope_pairs(baseline, number=200000):
    rng = random.Random(SEED)
    pairs = []
    while len(pairs) < number:
        i, j = rng.sample(range(len(baseline)), 2)
        dx = baseline[i] - baseline[j]
        if dx:
            pairs.append((i, j, dx))
    return pairs


def eval_stats(scores, baseline, pairs):
    absolute = sorted(map(abs, scores))
    quantiles = [absolute[(len(scores) - 1) * p // 100] for p in (10, 25, 50, 75, 90, 95, 99)]
    median_ratio = median(abs(y) / abs(x) for x, y in zip(baseline, scores) if x)
    slope = median((scores[i] - scores[j]) / dx for i, j, dx in pairs)
    crossing = [100 * sum(value >= margin for value in absolute) / len(scores)
                for margin in MARGINS.values()]
    return quantiles, median_ratio, slope, crossing


def verdict(ratios):
    if all(1 - TOLERANCE <= value <= 1 + TOLERANCE for scales in ratios.values()
           for pair in scales for value in pair):
        return "transfers"
    stable = all(
        abs(raw_ratio - scaled_ratio) <= TOLERANCE
        and abs(raw_slope - scaled_slope) <= TOLERANCE
        and abs(raw_ratio - raw_slope) <= TOLERANCE
        and abs(scaled_ratio - scaled_slope) <= TOLERANCE
        and scaled_slope > 0
        for (raw_ratio, raw_slope), (scaled_ratio, scaled_slope) in ratios.values()
    )
    if stable:
        factors = ", ".join(f"{name} {scaled[1]:.3f}" for name, (_, scaled) in ratios.items())
        return f"rescale — multiply score margins by {factors}."
    return "ablate — `setoption name W2MaterialScale value 0`"


def table(header, rows):
    def row(items):
        return "| " + " | ".join(map(str, items)) + " |"
    return "\n".join([row(header), row(["---"] * len(header)), *(row(items) for items in rows)])


def ratio_tables(measured):
    ratios = {name: [] for name in measured}
    sections = []
    for mode, title in enumerate(("Material scale off", "A2 with material scale on")):
        baseline = measured["V"][mode]
        pairs = slope_pairs(baseline)
        rows = []
        for name, values in measured.items():
            quantiles, ratio, slope, crossing = eval_stats(values[mode], baseline, pairs)
            ratios[name].append((ratio, slope))
            rows.append([name, *quantiles, f"{ratio:.3f}", f"{slope:.3f}",
                         *(f"{value:.2f}%" for value in crossing)])
        sections.extend([f"### {title}", table(
            ["Net", "p10", "p25", "p50", "p75", "p90", "p95", "p99", "Median ratio",
             "Theil–Sen", *(f"≥ {v}" for v in MARGINS.values())], rows)])
    return sections, ratios


def report(sample, position_hash, options, measured):
    yield "# Evaluation scale and pruning"
    yield (f"Seed `{SEED}` selected **{len(sample['positions']):,}** unique FENs from "
           f"{sample['unique_fens']:,} distinct quiet FENs "
           f"({sample['eligible_plies']:,} eligible played plies in {sample['games']:,} games). "
           "Quiet means the side to move is out of check and the preceding move was neither a "
           "capture nor en passant. Games are replayed from their PGN starts. The sampler "
           "deduplicates exact engine FENs, takes a uniform reservoir, then shuffles it. "
           f"All nets used this order. SHA-256 of the newline-terminated FEN list is `{position_hash}`.")
    yield ("UCI `eval` reports side-to-move search units before correction history. "
           "Quantiles use the lower order statistic of |eval|. The median ratio is paired "
           "|eval(net)| / |eval(V)|, excluding V=0. The approximate Theil–Sen slope is the "
           "median signed score slope over 200,000 fixed-seed sampled pairs with unequal V "
           "scores, shared by all nets within each table. Crossing shares include equality "
           "and all positions. Threshold crossings are scale diagnostics. SEE applies its cutoff "
           "to exchange values.")
    yield "## Static evaluation"
    static, ratios = ratio_tables(measured)
    yield from static
    yield "## Depth-10 pruning"
    yield ("Every net searched the first 200 sampled FENs using `go depth 10`, Threads=1, "
           "Hash=128 MiB, OwnBook=false and a cold TT and histories per FEN. Counts come from "
           "the existing UCI debug statistics. FEN roots start without PGN repetition history. "
           "A proven mate may finish before depth 10.")
    yield "`" + " ".join(f"{name}={value}" for name, value in options.items()) + "`"
    headings = ["Net", "Nodes", "Futility", "Reverse futility", "Q delta", "Capture SEE",
                "Quiet SEE", "Q SEE", "LMR re-search", "Early mates"]
    totals = {name: list(map(sum, zip(*(row[1:] for row in values[2]))))
              for name, values in measured.items()}
    yield table(headings, ([name, *(f"{count:,}" for count in total),
                           sum(row[0] < DEPTH for row in measured[name][2])]
                          for name, total in totals.items()))
    yield "Events per 1,000 total nodes, summed over the same 200 positions."
    yield table(headings[:1] + headings[2:-1],
                ([name, *(f"{1000 * count / total[0]:.2f}" for count in total[1:])]
                 for name, total in totals.items()))
    yield ("The factors below describe score scale. They are estimates for a follow-up "
           "tune-off. A single factor cannot capture every quantile or pruning rate.")
    yield ("Transfer requires both scale estimates within 10% of V with material scale off "
           "and on. Rescaling additionally requires the two estimates to agree within 0.10 "
           "and remain within 0.10 across the material toggle. A material-scale ablation "
           "holds all 12 tuned options fixed and isolates that toggle.")
    yield verdict(ratios)


def write_csv(path, headings, rows):
    with path.open("w", newline="") as stream:
        writer = csv.writer(stream, lineterminator="\n")
        writer.writerow(headings)
        writer.writerows(rows)


def demonstrate(args):
    sample = json.loads(subprocess.check_output(
        [args.sampler.resolve(), "-seed", str(SEED), args.pgn]))
    positions = sample["positions"]
    if len(positions) < 50000 or len(set(positions)) != len(positions):
        raise ValueError("expected at least 50,000 unique sampled FENs")
    names = ("V", "G1", "W90", "W100", "N7")
    backends = ("ngnn3", "ngnn3", "ngnn3", "ngnn3", "ngnn7")
    options = settings(args.settings)
    count = 0 if args.eval_only else SEARCH_COUNT
    args.output.mkdir(parents=True, exist_ok=True)
    with ThreadPoolExecutor(max_workers=2) as executor:
        jobs = {name: executor.submit(measure, args.binary, path, backend, positions, options, count)
                for name, path, backend in zip(names, args.nets, backends)}
        measured = {}
        for name, job in jobs.items():
            measured[name] = job.result()
            print(f"{name}: {len(positions)} raw and scaled scores, {count} searches", flush=True)
    position_bytes = ("\n".join(positions) + "\n").encode()
    (args.output / "positions.fen").write_bytes(position_bytes)
    columns = [(f"{name}_{mode}", measured[name][index]) for name in names
               for index, mode in enumerate(("raw", "scaled"))]
    write_csv(args.output / "evals.csv", [name for name, _ in columns],
              zip(*(values for _, values in columns)))
    if not args.eval_only:
        write_csv(args.output / "search.csv", ["net", "sample_index", "depth", *COUNTERS],
                  ((name, index, *row) for name, values in measured.items()
                   for index, row in enumerate(values[2])))
        paragraphs = report(sample, hashlib.sha256(position_bytes).hexdigest(), options, measured)
        (args.output / "SCALE.md").write_text("\n\n".join(paragraphs) + "\n")


def identity(args):
    panel = json.loads(args.panel.read_text())
    if panel["threads"] != 1 or panel["hash_mib"] != 128:
        raise ValueError("identity panel does not match the single-threaded 128 MiB profile")
    ids = [position["id"] for position in panel["positions"]]
    if not ids or len(set(ids)) != len(ids):
        raise ValueError("identity panel needs unique position IDs")
    with UCI(args.baseline) as baseline, UCI(args.candidate) as candidate:
        protocols = []
        for uci in (baseline, candidate):
            uci.send("uci")
            lines, _ = uci.until("uciok")
            uci.send("position startpos\neval")
            protocols.append([*lines, uci.read()])
        if not protocols[0] or protocols[0] != protocols[1]:
            raise RuntimeError("default UCI handshake or default evaluation changed")
        rows = []
        for position in panel["positions"]:
            before, _ = baseline.search(position["fen"], 11)
            after, _ = candidate.search(position["fen"], 11)
            if before != after:
                raise RuntimeError(f"default search changed for {position['id']}: {before} != {after}")
            if any(line.startswith(tuple(f"info string {key} " for key in COUNTER_LINES))
                   for line in after["extra"]):
                raise RuntimeError(f"default search exposed debug counters for {position['id']}")
            rows.append({"id": position["id"], "fen": position["fen"],
                         "base": before, "candidate": after})
            print(f"{position['id']}: {after['iterations'][-1]['nodes']} nodes")
    args.output.write_text(json.dumps({"default_uci": protocols[0], "positions": rows},
                                     indent=2) + "\n")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    actions = parser.add_subparsers(dest="action", required=True)
    audit = actions.add_parser("audit")
    audit.add_argument("--eval-only", action="store_true")
    for name in ("binary", "sampler", "pgn", "settings", "output"):
        audit.add_argument(name, type=Path)
    audit.add_argument("nets", nargs=5, type=Path, metavar="NET (V G1 W90 W100 N7)")
    audit.set_defaults(run=demonstrate)
    check = actions.add_parser("identity")
    for name in ("baseline", "candidate", "panel", "output"):
        check.add_argument(name, type=Path)
    check.set_defaults(run=identity)
    args = parser.parse_args()
    try:
        args.run(args)
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError) as error:
        sys.exit(str(error))


if __name__ == "__main__":
    main()
