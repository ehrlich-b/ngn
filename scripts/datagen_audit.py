#!/usr/bin/env python3
"""Summarize closed NGNP1 shards, price a run, and audit stored scores."""

import argparse
from collections import Counter, defaultdict
from datetime import datetime
import json
import math
from pathlib import Path
import random
import statistics
import struct

if __package__:
    from .datagen_records import RECORD_BYTES, board_key, shard_records
    from .genloop import closed_shards, read_json
else:
    from datagen_records import RECORD_BYTES, board_key, shard_records
    from genloop import closed_shards, read_json


PLY_LIMITS = (40, 80, 120)
SCORE_LIMITS = (25, 100, 400)
SIGN_NAMES = {-1: "negative", 0: "zero", 1: "positive"}


def labels(record):
    score, result, stm, ply = struct.unpack_from("<hBBH", record, 24)
    if result > 2 or stm > 1 or record[30:] != b"\0\0":
        raise ValueError("Expected retained, unflagged NGNP1 records")
    return score, result, ply


def input_shards(root):
    items = closed_shards(root)
    if not items:
        raise ValueError(f"No closed NGNP1 shards under {root}")
    return items


def wdl(results):
    return dict(zip(("white_wins", "draws", "white_losses"), reversed(results)))


def summarize(root, wall_seconds=None):
    items = input_shards(root)
    keys, totals, terminations = set(), Counter(), Counter()
    filtered = Counter({name: 0 for name in ("in_check", "capture", "promotion", "mate")})
    outcomes, targets = Counter(), Counter()
    starts, ends, seeds = [], [], []
    unscored_lo = unscored_hi = 0
    core_seconds = 0.0
    for item in items:
        meta = read_json(item["path"] + ".json")
        starts.append(datetime.fromisoformat(meta["started_at"]))
        ends.append(datetime.fromisoformat(meta["closed_at"]))
        core_seconds += meta["elapsed_seconds"]
        outcomes.update(dict(enumerate(meta["game_results"])))
        filtered.update(meta["filtered"])
        terminations.update(meta["terminations"])
        totals.update({name: meta[name] for name in ("attempts", "rejected_openings", "dropped_games", "unscored_searches",
                                                     "games", "game_plies", "positions", "bytes")})
        dropped, unscored = meta["dropped_games"], meta["unscored_searches"]
        unscored_lo += max(0, dropped - (meta["status"] == "interrupted"), unscored - meta["rejected_openings"])
        unscored_hi += min(dropped, unscored)
        seeds.append({"seed": meta["seed"], "elapsed_seconds": meta["elapsed_seconds"],
                      "game_wdl": wdl(meta["game_results"]), "records": meta["positions"]})
        with Path(item["path"]).open("rb") as stream:
            for record in shard_records(stream):
                _, result, _ = labels(record)
                keys.add(board_key(record))
                targets[result] += 1
    if wall_seconds is not None:
        if len(items) != 1:
            raise ValueError("An external wall clock applies to a single worker")
        core_seconds = wall_seconds
    else:
        wall_seconds = (max(ends) - min(starts)).total_seconds()
    if (not math.isfinite(wall_seconds) or not math.isfinite(core_seconds) or
            min(wall_seconds, core_seconds) <= 0 or not totals["positions"] or not totals["games"]):
        raise ValueError("Summary requires positive measured time, games, and records")
    if (sum(outcomes.values()) != totals["games"] or sum(terminations.values()) != totals["games"] or
            sum(targets.values()) != totals["positions"] or unscored_lo > unscored_hi):
        raise ValueError("Shard game/record counters are inconsistent")
    return {"workers": len(items), "wall_seconds": wall_seconds, "core_hours": core_seconds / 3600,
            "accepted_games": totals["games"], "unscored_games_range": [unscored_lo, unscored_hi],
            "dropped_games": totals["dropped_games"], "unscored_searches": totals["unscored_searches"],
            "opening_attempts": totals["attempts"], "rejected_openings": totals["rejected_openings"],
            "records": totals["positions"], "distinct_boards": len(keys),
            "records_per_core_hour": totals["positions"] * 3600 / core_seconds,
            "distinct_per_core_hour": len(keys) * 3600 / core_seconds,
            "payload_bytes": totals["bytes"], "bytes_per_record": totals["bytes"] / totals["positions"],
            "bytes_per_hour": totals["bytes"] * 3600 / wall_seconds,
            "bytes_per_core_hour": totals["bytes"] * 3600 / core_seconds,
            "mean_game_plies": totals["game_plies"] / totals["games"],
            "game_wdl": wdl([outcomes[i] for i in range(3)]), "record_wdl": wdl([targets[i] for i in range(3)]),
            "filtered": dict(filtered), "terminations": dict(terminations), "seeds": seeds, "shards": items}


def pricing(stats, workers, seconds_left, minimum_rate, target):
    rate = stats["distinct_per_core_hour"]
    core_hours_left = workers * seconds_left / 3600
    projected = rate * core_hours_left
    return {"workers": workers, "seconds_left": seconds_left, "rate_floor": minimum_rate,
            "target": target, "distinct_per_core_hour": rate, "projected_distinct": projected,
            "minimum_rate_for_remaining_time": target / core_hours_left if core_hours_left else None,
            "price_payload_bytes": stats["payload_bytes"], "projected_payload_bytes": stats["bytes_per_core_hour"] * core_hours_left,
            "estimated_payload_at_target_bytes": math.ceil(target * stats["payload_bytes"] / stats["distinct_boards"]),
            "minimum_distinct_payload_bytes": target * RECORD_BYTES,
            "proceed": rate >= minimum_rate and projected >= target}


def stratum(record):
    score, _, ply = labels(record)
    return sum(ply >= cap for cap in PLY_LIMITS), sum(abs(score) >= cap for cap in SCORE_LIMITS)


def name(key):
    return f"ply{key[0]}_abs_score{key[1]}"


def sample(root, output, size, seed):
    rng = random.Random(seed)
    items = input_shards(root)
    reservoirs, populations = defaultdict(list), Counter()
    for item in items:
        with Path(item["path"]).open("rb") as stream:
            for record in shard_records(stream):
                key = stratum(record)
                populations[key] += 1
                pool = reservoirs[key]
                if len(pool) < size:
                    pool.append(record)
                else:
                    slot = rng.randrange(populations[key])
                    if slot < size:
                        pool[slot] = record
    population = sum(populations.values())
    if not len(populations) <= size <= population:
        raise ValueError(f"Sample size must be between {len(populations)} populated strata and {population} records")
    quotas = {key: max(1, n * size // population) for key, n in populations.items()}
    # Round proportional quotas, preserving at least one from every populated stratum.
    while sum(quotas.values()) < size:
        key = max((key for key in sorted(quotas) if quotas[key] < populations[key]),
                  key=lambda key: populations[key] * size - quotas[key] * population)
        quotas[key] += 1
    while sum(quotas.values()) > size:
        key = max((key for key in sorted(quotas) if quotas[key] > 1),
                  key=lambda key: quotas[key] * population - populations[key] * size)
        quotas[key] -= 1
    with output.open("xb") as stream:
        for key in sorted(quotas):
            stream.writelines(rng.sample(reservoirs[key], quotas[key]))
    return {"shards": items, "size": size, "seed": seed, "ply_bucket_starts": (0, *PLY_LIMITS),
            "absolute_score_bucket_starts_cp": (0, *SCORE_LIMITS),
            "strata": {name(key): {"population": populations[key], "sample": quotas[key]} for key in sorted(quotas)}}


def sign(score):
    return (score > 0) - (score < 0)


def audit_metrics(pairs):
    differences, result_matches = [], 0
    sign_matches, nonzero_matches, nonzero_pairs = 0, 0, 0
    outcome = {value: [0, 0, 0] for value in SIGN_NAMES}
    deep_mates = 0
    for record, rescore in pairs:
        stored, result, _ = labels(record)
        deep = rescore["white_score"]
        agreement = sign(stored) == sign(deep)
        sign_matches += agreement
        if stored and deep:
            nonzero_matches += agreement
            nonzero_pairs += 1
        result_matches += sign(stored) == result - 1
        outcome[sign(stored)][result] += 1
        deep_mates += rescore["mate"]
        if not rescore["mate"]:
            differences.append(deep - stored)
    count = len(pairs)
    distribution = None
    if differences:
        differences.sort()
        distribution = {"n": len(differences), "mean": statistics.mean(differences),
                        "mean_absolute": statistics.mean(map(abs, differences)), "stdev": statistics.pstdev(differences),
                        "min": differences[0], "max": differences[-1],
                        **{f"p{p}": differences[round((len(differences) - 1) * p / 100)] for p in (5, 25, 50, 75, 95)},
                        **{f"within_{cp}_cp": sum(abs(delta) <= cp for delta in differences) / len(differences)
                           for cp in (25, 50, 100)}}
    return {"n": count, "deep_mates": deep_mates, "deep_minus_stored_cp_nonmate": distribution,
            "sign_agreement": sign_matches / count, "nonzero_sign_pairs": nonzero_pairs,
            "nonzero_sign_agreement": nonzero_matches / nonzero_pairs if nonzero_pairs else None,
            "result_sign_agreement": result_matches / count,
            "result_by_stored_sign": {SIGN_NAMES[value]: wdl(results) for value, results in outcome.items()}}


def audit(sample_path, rescores_path, nodes):
    strata = defaultdict(list)
    by_stm = defaultdict(list)
    pairs = []
    with sample_path.open("rb") as sample_stream, rescores_path.open() as output_stream:
        for record, line in zip(shard_records(sample_stream), output_stream, strict=True):
            row = json.loads(line)
            if (type(row["white_score"]) is not int or type(row["mate"]) is not bool or
                    type(row["nodes"]) is not int or not 0 <= row["nodes"] <= nodes):
                raise ValueError("Invalid rescore output")
            pairs.append((record, row))
            strata[stratum(record)].append(pairs[-1])
            by_stm[record[27]].append(pairs[-1])
    if not pairs:
        raise ValueError("No rescored records")
    return {"node_budget": nodes, "overall": audit_metrics(pairs),
            "by_stm": {color: audit_metrics(by_stm[stm]) for stm, color in enumerate(("white", "black")) if by_stm[stm]},
            "strata": {name(key): audit_metrics(strata[key]) for key in sorted(strata)}}


def main():
    cli = argparse.ArgumentParser(description=__doc__)
    commands = cli.add_subparsers(dest="command", required=True)
    p = commands.add_parser("summarize")
    p.add_argument("root", type=Path)
    p.add_argument("--wall-seconds", type=float)
    p = commands.add_parser("sample")
    p.add_argument("root", type=Path)
    p.add_argument("output", type=Path)
    p.add_argument("--size", type=int, required=True)
    p.add_argument("--seed", type=int, required=True)
    p = commands.add_parser("audit")
    p.add_argument("sample", type=Path)
    p.add_argument("rescores", type=Path)
    p.add_argument("--nodes", type=int, required=True)
    p = commands.add_parser("price")
    p.add_argument("summary", type=Path)
    p.add_argument("--workers", type=int, required=True)
    p.add_argument("--seconds-left", type=int, required=True)
    p.add_argument("--minimum-rate", type=int, required=True)
    p.add_argument("--target", type=int, required=True)
    args = cli.parse_args()
    try:
        if args.command == "summarize":
            result = summarize(args.root, args.wall_seconds)
        elif args.command == "sample":
            if args.size < 1:
                raise ValueError("Sample size must be positive")
            result = sample(args.root, args.output, args.size, args.seed)
        elif args.command == "audit":
            if args.nodes < 1:
                raise ValueError("Node budget must be positive")
            result = audit(args.sample, args.rescores, args.nodes)
        else:
            stats = read_json(args.summary)
            if (args.workers < 1 or stats["workers"] != args.workers or args.seconds_left < 0 or
                    args.minimum_rate < 1 or args.target < 1):
                raise ValueError("Pricing requires matching workers and bounded positive targets")
            result = pricing(stats, args.workers, args.seconds_left, args.minimum_rate, args.target)
        print(json.dumps(result, indent=2, allow_nan=False))
        return 2 if args.command == "price" and not result["proceed"] else 0
    except (OSError, ValueError, KeyError) as error:
        cli.exit(1, f"datagen audit: {error}\n")


if __name__ == "__main__":
    raise SystemExit(main())
