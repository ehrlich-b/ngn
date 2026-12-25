"""Replay the V identity panel in separately gated groups."""
import argparse
from collections import Counter
from contextlib import ExitStack
import gzip
import json
import os
from pathlib import Path
import subprocess

from analyze import search_signature
import run

REPO = Path.cwd()
PROOF = Path(os.environ["NGNN7_PROOF_DIR"])
WORK = Path(os.environ["NGNN7_WORK_DIR"])
V = run.NET
V_SHA = "b8ba4c8d0a9763d6430ca15806c389a2cf542f29bc4723a20f3ad4377f82dcb4"
BASE = "f1c1bcb02b8b07be6bbcb76a142532ad6c9826a4"
START = "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1"
GROUPS = ("panel-1", "panel-2", "panel-3", "openings")
ROLES = ("base", "candidate")
run.PREFIX = ["taskset", "-c", "14-15", "nice", "-n", "19"]
run.env = lambda: dict(os.environ)


def git(source, *args):
    return subprocess.check_output(["git", *args], cwd=source, text=True).strip()


def quiet():
    subprocess.run(["bash", os.environ["NGNN7_QUIET_RUN"], "true"], check=True)


def build(source, label, revision):
    quiet()
    binary = WORK / f"ngn-{label}"
    subprocess.run([run.GO, "build", "-p", "2", "-pgo=default.pgo", "-trimpath",
                    "-o", binary, "."], cwd=source, check=True)
    receipt = run.metadata(binary)
    settings = receipt["go_version_m"]
    assert f"vcs.revision={revision}\n" in settings
    assert "vcs.modified=false" in settings
    assert "-pgo=default.pgo" in settings and "-trimpath=true" in settings
    print(settings, end="", flush=True)
    return binary


class UCI(run.UCI):
    def __init__(self, binary, label):
        self.positions = []
        super().__init__(binary, V, label)
        self.send("eval")
        self.send("isready")
        assert any("eval backend ngnn3 " in line for line in self.until("readyok"))

    def send(self, command):
        if command.startswith("position "):
            self.positions.append(command)
        super().send(command)

    def checked_search(self, fen, depth):
        assert len(fen.split()) >= 6 and not fen.startswith("fen ")
        before = len(self.positions)
        result = self.search(fen, depth)
        assert self.positions[before:] == ["position fen " + fen], self.positions[before:]
        return result


def positions(group):
    if group == "openings":
        opening_moves = (PROOF / "raw/openings-200.txt").read_text().splitlines()
        assert len(opening_moves) == 200
        # Preserve the repetition history encoded by the original move sequence.
        return [(i, f"{START} moves {moves}") for i, moves in enumerate(opening_moves, 1)]
    offset = GROUPS.index(group) * 10
    return [(p["id"], p["fen"]) for p in run.PANEL[offset:offset + 10]]


def identity(group):
    assert run.sha(V) == V_SHA
    head = git(REPO, "rev-parse", "HEAD")
    assert git(REPO, "rev-parse", "HEAD:default.pgo") == git(REPO, "rev-parse", f"{BASE}:default.pgo")
    base = WORK / "base"
    if not base.exists():
        quiet()
        subprocess.run(["git", "worktree", "add", "--detach", base, BASE],
                       cwd=REPO, check=True)
    binaries = (build(base, "base", BASE), build(REPO, "candidate", head))
    run.RAW = WORK
    pairs = []
    group_positions = positions(group)
    depth, repeats = (11, 1) if group == "openings" else (14, 3)
    with ExitStack() as stack:
        workers = {}
        quiet()
        for role, binary in zip(ROLES, binaries):
            worker = UCI(binary, f"{group}-{role}")
            stack.callback(worker.close)
            workers[role] = worker
        for batch in range(0, len(group_positions), 10):
            quiet()
            for key, fen in group_positions[batch:batch + 10]:
                baseline = None
                for repeat in range(repeats):
                    results = {role: worker.checked_search(fen, depth)
                               for role, worker in workers.items()}
                    signature = search_signature(results["base"])
                    if baseline is None:
                        baseline = signature
                    assert signature == baseline == search_signature(results["candidate"]), (
                        key, repeat, results)
                    pairs.append(dict(id=key, repeat=repeat, **results))
            print(f"{group}: {len(pairs)} depth-{depth} paired searches", flush=True)
    (WORK / f"{group}.json").write_text(json.dumps(dict(head=head, pairs=pairs), indent=2) + "\n")


def coverage():
    head = git(REPO, "rev-parse", "HEAD")
    node_counts = set()
    panel_pairs = opening_pairs = 0
    for group in GROUPS:
        depth, repeats = (11, 1) if group == "openings" else (14, 3)
        group_positions = positions(group)
        data = json.loads((WORK / f"{group}.json").read_text())
        assert data["head"] == head
        pairs = data["pairs"]
        assert [(pair["id"], pair["repeat"]) for pair in pairs] == [
            (key, repeat) for key, _ in group_positions for repeat in range(repeats)]
        expected = Counter()
        for _, fen in group_positions:
            expected[f"> position fen {fen}"] += repeats
        for role in ROLES:
            with gzip.open(WORK / f"{group}-{role}.uci.gz", "rt") as transcript:
                commands = Counter(line.rstrip() for line in transcript if line.startswith("> "))
            assert Counter({cmd: n for cmd, n in commands.items() if cmd.startswith("> position ")}) == expected
            assert commands["> ucinewgame"] == commands[f"> go depth {depth}"] == len(pairs)
        for pair in pairs:
            signature = search_signature(pair["base"])
            assert signature == search_signature(pair["candidate"]) and signature[0] == depth and signature[1] > 0
            if depth == 14:
                node_counts.add(signature[1])
        if depth == 14:
            panel_pairs += len(pairs)
        else:
            opening_pairs += len(pairs)
    assert (panel_pairs, opening_pairs, len(node_counts)) == (90, 200, 30)
    print("V identity: 90 depth-14 pairs, 200 depth-11 pairs, one FEN command per search, "
          "30 distinct panel node counts.", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("coverage")
    commands.add_parser("identity").add_argument("group", choices=GROUPS)
    args = parser.parse_args()
    assert len(run.PANEL) == len({p["id"] for p in run.PANEL}) == 30
    assert len(run.SETTINGS) == 15
    if args.command == "identity":
        identity(args.group)
    else:
        coverage()
