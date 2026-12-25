#!/usr/bin/env python3
"""Capture a CPU profile from W90 or NGP2 UCI searches with the A2 settings.

Run on a Linux AMD64 AVX-512 host with the Go toolchain used for the engine.
Provide the W90 or NGP2 NNUE file and the exact training opening book. The output
directory is created outside the checkout. Review default.pgo and the recorded
inputs and sample counts there before updating the checked-in profile.
"""

import argparse
from contextlib import contextmanager
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import time

ROOT = Path(__file__).resolve().parents[1]
GO = os.environ.get("GO", "/usr/local/go/bin/go")
W90_SHA = "d09caf8f3cdbf564cae380b100560ebbc7da3350eb1516ec4b4c14a9f0482be7"
NGP2_SHA = "a8762b7f0d1e2fe70f2789970c143f1e9c5b847ad8916cba885cb86d216fde1a"
BOOK_SHA = "6c82ae058e9f6acdbf06503681d1bc0e22bbfd55585ea934aac84c7e79ba0090"
# One position from each stratum of lines 1–2000, excluding timing-book FENs.
POSITIONS = (
    15, 45, 79, 109, 141, 172, 203, 234, 266, 297, 329, 359, 391, 422, 453, 484,
    516, 547, 578, 611, 641, 672, 703, 733, 765, 797, 828, 859, 890, 921, 953, 985,
    1017, 1047, 1078, 1111, 1141, 1173, 1204, 1235, 1266, 1297, 1326, 1359, 1390,
    1422, 1452, 1484, 1516, 1547, 1577, 1609, 1641, 1672, 1703, 1734, 1766, 1797,
    1828, 1859, 1890, 1922, 1953, 1984,
)
DEPTH = 15
CAPTURE = """package main

import (
    "os"
    "runtime/pprof"
)

func init() {
    f, err := os.Create(os.Getenv("NGN_CPU_PROFILE"))
    if err != nil {
        panic(err)
    }
    if err := pprof.StartCPUProfile(f); err != nil {
        panic(err)
    }
    code := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
    pprof.StopCPUProfile()
    if err := f.Close(); err != nil {
        panic(err)
    }
    os.Exit(code)
}
"""


def sha256(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def settings(root):
    return dict(line.split("=", 1) for line in
                (root / "profiles/a2-1120.txt").read_text().splitlines())


class UCI:
    def __init__(self, process):
        self.process = process

    def send(self, command):
        self.process.stdin.write(command + "\n")
        self.process.stdin.flush()

    def wait(self, marker):
        lines = []
        for line in self.process.stdout:
            line = line.strip()
            if line.startswith(("info string error", "info string invalid", "info string FEN parse error")):
                raise RuntimeError(line)
            lines.append(line)
            if line == marker or line.startswith(marker + " "):
                return lines
        raise RuntimeError(f"Engine exited before {marker}: {lines[-5:]!r}")

    def option(self, name, value):
        self.send(f"setoption name {name} value {value}")

    def configure(self, net, settings):
        self.send("uci")
        self.wait("uciok")
        self.send("debug on")
        self.option("Threads", 1)
        self.wait("info string threads configured 1 effective 1")
        self.option("Hash", 128)
        self.option("OwnBook", "false")
        if net is not None:
            self.option("EvalFile", net)
            self.option("UseNNUE", "true")
            for name, value in settings.items():
                self.option(name, value)
        self.send("eval")
        diagnostic = self.wait("info string eval backend")[-1]
        backend = diagnostic.split()[4]
        if not (backend.startswith("ngnn") or backend == "ngn-paired-v2"):
            raise RuntimeError(f"Expected an active W90 or NGP2 evaluator: {diagnostic}")
        for name, value in settings.items():
            self.send(f"getoption name {name}")
            actual = self.wait("info string option current:")[-1]
            if actual != f"info string option current: {name} = {value}":
                raise RuntimeError(f"Unexpected option value: {actual}")

    def search(self, position, depth):
        self.send("ucinewgame")
        self.send(position)
        self.send("isready")
        self.wait("readyok")
        start = time.monotonic_ns()
        self.send(f"go depth {depth}")
        lines = self.wait("bestmove")
        elapsed = time.monotonic_ns() - start
        pattern = rf"^info depth {depth} .+? score (cp|mate) (-?\d+) nodes (\d+) "
        rows = re.findall(pattern, "\n".join(lines), re.MULTILINE)
        if not rows or int(rows[-1][2]) == 0 or lines[-1] == "bestmove (none)":
            raise RuntimeError(f"Missing complete depth-{depth} search: {lines[-5:]!r}")
        kind, score, nodes = rows[-1]
        return {"nodes": int(nodes), "score": [kind, int(score)],
                "bestmove": lines[-1].split()[1], "elapsed_ns": elapsed}


@contextmanager
def engine(binary, profile):
    env = dict(os.environ, GOMAXPROCS="2", NGN_CPU_PROFILE=str(profile))
    env.pop("NGN_FORCE_AVX2", None)
    with subprocess.Popen([binary], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                          text=True, env=env, cwd=binary.parent) as process:
        uci = UCI(process)
        try:
            yield uci
            uci.send("quit")
            if process.wait(timeout=30):
                raise RuntimeError(f"Engine exited with status {process.returncode}")
        finally:
            if process.poll() is None:
                process.kill()


def cpu_seconds(pid):
    # utime + stime from /proc; skip comm, which can contain spaces.
    fields = Path(f"/proc/{pid}/stat").read_text().rsplit(")", 1)[1].split()
    return (int(fields[11]) + int(fields[12])) / os.sysconf("SC_CLK_TCK")


def capture(root, output, net, book):
    minimum = 60
    output.mkdir()
    overlay_source = output / "capture.go"
    overlay_source.write_text(CAPTURE)
    overlay = output / "overlay.json"
    overlay.write_text(json.dumps({"Replace": {str(root / "pgo_capture.go"): str(overlay_source)}}))
    binary = output / "ngn"
    env = dict(os.environ, GOAMD64="v3", GOMAXPROCS="2")
    env.pop("GOFLAGS", None)
    command = [GO, "build", "-p", "2", "-pgo=off", "-trimpath",
               "-overlay", str(overlay), "-o", str(binary), "."]
    print("+", *command, flush=True)
    subprocess.run(command, cwd=root, env=env, check=True)
    build = subprocess.check_output([GO, "version", "-m", binary], text=True)
    pgo_entry = next((line for line in build.splitlines() if "\tbuild\t-pgo=" in line), None)
    if "\tbuild\tGOAMD64=v3\n" not in build or pgo_entry is not None:
        raise RuntimeError(f"Unexpected capture build flags:\n{build}")
    profile = output / "capture.pprof"
    search_count = 0
    options = settings(root)
    book_lines = book.read_text().splitlines()
    with (output / "searches.jsonl").open("w", buffering=1) as journal:
        with engine(binary, profile) as uci:
            uci.configure(net, options)
            process = uci.process
            start = cpu_seconds(process.pid)
            while search_count < len(POSITIONS) or cpu_seconds(process.pid) - start < minimum + 6:
                line = POSITIONS[search_count % len(POSITIONS)]
                row = uci.search("position startpos moves " + book_lines[line - 1], DEPTH)
                journal.write(json.dumps(dict(row, line=line)) + "\n")
                search_count += 1

    # Rewrite the executable mapping using its relative name so the profile travels.
    product = output / "default.pgo"
    with product.open("wb") as stream:
        subprocess.run([GO, "tool", "pprof", "-proto", "-symbolize=none", binary.name, profile],
                       cwd=output, stdout=stream, check=True)
    samples = sample_seconds(product)
    if samples < minimum:
        raise RuntimeError(f"Captured only {samples:.3f} CPU seconds, need {minimum}")
    (output / "capture.json").write_text(json.dumps({
        "source": subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=root, text=True).strip(),
        "profile_sha256": sha256(product),
        "binary_sha256": sha256(binary),
        "build": build,
        "build_command": command,
        "net_sha256": sha256(net),
        "book_sha256": sha256(book),
        "options": dict(options, Hash=128, Threads=1, OwnBook=False),
        "mode": "default",
        "depth": DEPTH,
        "cpus": sorted(os.sched_getaffinity(0)),
        "minimum_sample_seconds": minimum,
        "sample_seconds": samples,
        "positions": list(POSITIONS),
        "searches": search_count,
    }, indent=2) + "\n")
    print(f"{samples:.3f} CPU sample seconds from {search_count} searches. SHA-256 {sha256(product)}")
    return product


def sample_seconds(profile):
    raw = subprocess.check_output([GO, "tool", "pprof", "-raw", profile], text=True)
    headers, samples = raw.split("Samples:\n", 1)[1].split("\n", 1)
    if headers.strip() != "samples/count cpu/nanoseconds":
        raise ValueError(f"Unexpected profile sample units: {headers}")
    rows = samples.split("Locations\n", 1)[0].splitlines()
    nanoseconds = sum(int(match[1]) for row in rows
                      if (match := re.match(r"^\s*\d+\s+(\d+):", row)))
    return nanoseconds / 1_000_000_000


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", default=ROOT, type=Path, help="source checkout to build")
    parser.add_argument("--net", required=True, type=Path)
    parser.add_argument("--positions", required=True, type=Path, help="W90 training opening book")
    parser.add_argument("--output-dir", required=True, type=Path)
    args = parser.parse_args()
    root, output = args.source.resolve(), args.output_dir.resolve()
    if output == root or root in output.parents:
        parser.error("put the output outside the source checkout")
    if len(os.sched_getaffinity(0)) != 1:
        parser.error("pin profiling to one CPU with taskset")
    flags = next(line.split(":", 1)[1].split() for line in Path("/proc/cpuinfo").read_text().splitlines()
                 if line.startswith("flags"))
    if not {"avx512f", "avx512bw", "avx512_vnni"}.issubset(flags):
        parser.error("default dispatch requires an AVX-512 VNNI host")
    net, book = args.net.resolve(), args.positions.resolve()
    if sha256(net) not in (W90_SHA, NGP2_SHA) or sha256(book) != BOOK_SHA:
        parser.error("expected the W90 or NGP2 network and the recorded training book")
    capture(root, output, net, book)


if __name__ == "__main__":
    main()
