"""Orchestration invariants; no engine, trainer, NumPy or PyTorch needed."""

import contextlib
import io
import json
import os
from pathlib import Path
import signal
import subprocess
import tempfile
import unittest
from unittest import mock

from scripts import genloop as g
from scripts import datagen_audit as audit


class GenerationTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)

    def shard(self, name, count, status="interrupted"):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(bytes(32 * count))
        g.atomic_json(str(path) + ".json", {
            "format": "NGNP1", "closed": True, "status": status,
            "positions": count, "bytes": 32 * count, "sha256": g.sha256(path)})
        return path

    def test_atomic_manifest_and_resumable_options(self):
        m = g.Manifest(self.root)
        self.assertTrue(m.begin("datagen", {"positions": 20}, False))
        m.finish("interrupted")
        m = g.Manifest(self.root)
        with self.assertRaisesRegex(ValueError, "--resume"):
            m.begin("datagen", {"positions": 20}, False)
        with self.assertRaisesRegex(ValueError, "changed"):
            m.begin("datagen", {"positions": 21}, True)
        self.assertTrue(m.begin("datagen", {"positions": 20}, True))
        m.finish()
        self.assertFalse(g.Manifest(self.root).begin("datagen", {"positions": 20}, False))
        self.assertEqual(g.read_json(m.path)["stages"]["datagen"]["status"], "complete")
        self.assertFalse(m.path.with_suffix(".json.tmp").exists())

    def test_completed_stage_and_step_artifacts_cannot_change(self):
        shard = self.shard("a.ngnp", 2)
        m = g.Manifest(self.root)
        m.begin("train", {}, False)
        m.state["steps"]["fit"] = {"status": "complete", "artifacts": [g.identity(shard)]}
        m.finish()
        shard.write_bytes(bytes(96))
        with self.assertRaisesRegex(ValueError, "Changed artifact"):
            g.Manifest(self.root).begin("train", {}, True)

    def test_completed_training_rechecks_its_upstream_shards(self):
        shard = self.shard("a.ngnp", 3)
        split_path = self.root / "split.json"
        g.atomic_json(split_path, {"training": [g.identity(shard)], "validation": []})
        m = g.Manifest(self.root)
        m.begin("train", {}, False)
        m.state["split"] = g.identity(split_path)
        m.finish()
        shard.write_bytes(b"changed" + bytes(89))
        with self.assertRaisesRegex(ValueError, "Changed artifact"):
            g.Manifest(self.root).begin("train", {}, True)

    def test_resume_refuses_a_live_recorded_child(self):
        m = g.Manifest(self.root)
        m.begin("gate", {}, False)
        m.state["attempts"].append({"pid": 1})
        m.finish("failed")
        with mock.patch.object(g.Path, "exists", return_value=True):
            with self.assertRaisesRegex(ValueError, "still exists"):
                m.begin("gate", {}, True)

    def test_generation_lock_excludes_other_stages(self):
        with g.generation_lock(self.root):
            with self.assertRaisesRegex(ValueError, "Another stage"):
                with g.generation_lock(self.root):
                    pass

    def test_target_sums_all_runs_and_floors_partial_record(self):
        self.shard("run1/a.ngnp", 3)
        path = self.shard("run2/b.ngnp", 7)
        with path.open("ab") as stream:
            stream.write(b"partial")
        self.assertEqual(g.records(self.root), 10)
        self.assertEqual(g.stop_reason(10, 10, 1, 0, {"wsl": 9, "c": 9}, 6), "target")
        self.assertEqual(g.stop_reason(11, 10, 1, 0, {"wsl": 9, "c": 9}, 6), "target")
        self.assertIsNone(g.stop_reason(9, 10, 1, 0, {"wsl": 9, "c": 9}, 6))
        with self.assertRaisesRegex(ValueError, "corrupt"):
            g.closed_shards(self.root)

    def test_disk_priority_and_time_target_distinction(self):
        self.assertEqual(g.stop_reason(20, 10, 60, 60, {"wsl": 9, "c": 5}, 6), "disk-low")
        self.assertEqual(g.stop_reason(0, 0, 60, 60, {"wsl": 9, "c": 9}, 6), "time-limit")
        self.assertEqual(g.stop_reason(1, 10, 60, 60, {"wsl": 9, "c": 9}, 6), "time-limit")
        self.assertIsNone(g.stop_reason(1, 10, 59, 60, {"wsl": 6, "c": 6}, 6))

    def test_distinct_target_counts_side_to_move_but_not_labels(self):
        first = bytearray(32)
        second = bytearray(first)
        second[24], second[26], second[28] = 3, 2, 53
        third = bytearray(second)
        third[27] = 1
        root = self.root / "data"
        for path, raw in [(root / "a.ngnp", first + second), (root / "resume/b.ngnp", third)]:
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(raw)
            g.atomic_json(str(path) + ".json", {"format": "NGNP1", "closed": True, "status": "interrupted",
                          "positions": len(raw) // 32, "bytes": len(raw), "sha256": g.sha256(path)})
        manifest = g.Manifest(self.root)
        manifest.begin("datagen", {}, False)
        args = g.parser().parse_args(["datagen", "--generation", str(self.root), "--positions", "2",
                                      "--distinct-boards", "--stop-at-epoch", "1"])
        g.datagen(manifest, args)
        self.assertEqual((manifest.state["positions"], manifest.state["distinct_boards"]), (3, 2))
        self.assertEqual(manifest.state["stop"], "target")
        self.assertEqual(len(manifest.state["sidecars"]), 2)
        args.positions = 3
        with self.assertRaisesRegex(ValueError, "deadline already passed"):
            g.datagen(manifest, args)

    def test_distinct_counter_ignores_live_partial_tail(self):
        path = self.shard("live.ngnp", 1)
        counter = g.BoardCounter()
        self.assertEqual(counter.update(self.root), 1)
        with path.open("ab") as stream:
            stream.write(b"\x01")
        self.assertEqual((counter.update(self.root), counter.records), (1, 1))
        with path.open("ab") as stream:
            stream.write(bytes(31))
        self.assertEqual((counter.update(self.root), counter.records), (2, 2))
        path.write_bytes(bytes(32))
        with self.assertRaisesRegex(ValueError, "truncated"):
            counter.update(self.root)

    def test_deadline_caps_poll_and_counts_boards_written_on_close(self):
        manifest = g.Manifest(self.root)
        manifest.begin("datagen", {}, False)
        args = g.parser().parse_args(["datagen", "--generation", str(self.root), "--workers", "1", "--positions", "2",
                                      "--distinct-boards", "--stop-at-epoch", "11", "--poll-seconds", "60"])
        now = 10
        child = mock.Mock(pid=120, returncode=None)
        child.poll.side_effect = lambda: child.returncode

        def wait(timeout):
            nonlocal now
            if not child.send_signal.called:
                now = 11
                raise subprocess.TimeoutExpired("driver", timeout)
            shard = self.shard("data/closed.ngnp", 2)
            payload = bytearray(shard.read_bytes())
            payload[32 + 27] = 1  # Same board with the opposite side to move.
            shard.write_bytes(payload)
            sidecar = Path(str(shard) + ".json")
            g.atomic_json(sidecar, {**g.read_json(sidecar), "sha256": g.sha256(shard)})
            child.returncode = 0
            return 0

        child.wait.side_effect = wait
        with mock.patch.object(g.time, "time", side_effect=lambda: now), \
                mock.patch.object(g, "disk_free", return_value={"wsl": 8 * g.GIB, "windows_c": 8 * g.GIB}), \
                mock.patch.object(g.subprocess, "Popen", return_value=child):
            g.datagen(manifest, args)

        self.assertEqual(child.wait.call_args_list, [mock.call(timeout=1), mock.call(timeout=30)])
        child.send_signal.assert_called_once_with(signal.SIGTERM)
        state = g.read_json(manifest.path)["stages"]["datagen"]
        self.assertEqual(state["progress"]["distinct_boards"], 0)
        self.assertEqual(state["distinct_boards"], 2)
        self.assertEqual(state["status"], "complete")
        self.assertEqual(state["stop"], "deadline")
        self.assertEqual(len(state["sidecars"]), 1)

    def test_shutdown_times_out_once_then_kills_and_reaps_driver(self):
        manifest = g.Manifest(self.root)
        manifest.begin("datagen", {}, False)
        self.shard("data/already-written.ngnp", 1)
        args = g.parser().parse_args(["datagen", "--generation", str(self.root), "--workers", "1", "--positions", "2"])
        child = mock.Mock(pid=120, returncode=None)
        child.poll.return_value = None
        child.wait.side_effect = [subprocess.TimeoutExpired("driver", 30), -signal.SIGKILL]

        def killpg(_pid, sig):
            child.returncode = -sig

        with mock.patch.object(g, "disk_free", side_effect=[{"wsl": 8 * g.GIB}, {"wsl": 0}]), \
                mock.patch.object(g.subprocess, "Popen", return_value=child), \
                mock.patch.object(g.os, "killpg", side_effect=killpg) as kill_group:
            with self.assertRaisesRegex(RuntimeError, "exceeded orderly shutdown deadline"):
                g.datagen(manifest, args)

        child.send_signal.assert_called_once_with(signal.SIGTERM)
        kill_group.assert_called_once_with(child.pid, signal.SIGKILL)
        self.assertEqual(child.wait.call_args_list, [mock.call(timeout=30), mock.call()])
        attempt, = g.read_json(manifest.path)["stages"]["datagen"]["attempts"]
        self.assertNotIn("pid", attempt)
        self.assertEqual(attempt["returncode"], -signal.SIGKILL)

    def test_worker_is_pinned_inside_caller_mask(self):
        binary = self.root / "probe"
        binary.write_text("#!/usr/bin/env python3\nimport os\nprint(sorted(os.sched_getaffinity(0)), os.environ['GOMAXPROCS'])\n")
        binary.chmod(0o755)
        cpu = min(os.sched_getaffinity(0))
        out = self.root / "driver"
        command = ["bash", str(g.REPO / "scripts/datagen_run.sh"), "-out", str(out), "-bin", str(binary)]
        subprocess.run([*command, "-workers", "1", "-cpus", str(cpu)], check=True, capture_output=True)
        log, = out.glob("run-*/worker-0.log")
        self.assertEqual(log.read_text().strip(), f"[{cpu}] 1")
        duplicate = subprocess.run([*command, "-workers", "2", "-cpus", f"{cpu},{cpu}"], capture_output=True)
        self.assertNotEqual(duplicate.returncode, 0)
        self.assertEqual(len(list(out.glob("run-*"))), 1)

    def test_price_needs_enough_distinct_boards_after_excluding_pricing(self):
        stats = {"distinct_per_core_hour": 104167, "distinct_boards": 500000, "payload_bytes": 16000000,
                 "bytes_per_core_hour": 3200000}
        report = audit.pricing(stats, 6, 7 * 3600, 104167, 5000000)
        self.assertFalse(report["proceed"])
        self.assertEqual(report["estimated_payload_at_target_bytes"], 160000000)
        stats["distinct_per_core_hour"] = 120000
        self.assertTrue(audit.pricing(stats, 6, 7 * 3600, 104167, 5000000)["proceed"])

    def test_stratified_sample_and_mates_in_audit(self):
        path = self.shard("labels.ngnp", 4)
        meta = g.read_json(str(path) + ".json")
        winning = bytearray(32)
        winning[24], winning[26], winning[28] = 30, 2, 80
        path.write_bytes(bytes(96) + winning)
        g.atomic_json(str(path) + ".json", {**meta, "sha256": g.sha256(path)})
        sample_path, scores = self.root / "sample", self.root / "scored.jsonl"
        info = audit.sample(self.root, sample_path, 2, 123)
        self.assertEqual([row["sample"] for row in info["strata"].values()], [1, 1])
        scores.write_text('{"white_score": 12, "mate": false, "nodes": 50000}\n'
                          '{"white_score": 31000, "mate": true, "nodes": 900}\n')
        report = audit.audit(sample_path, scores, 50000)["overall"]
        self.assertEqual(report["sign_agreement"], 0.5)
        self.assertEqual(report["result_sign_agreement"], 0.5)
        self.assertEqual(report["deep_minus_stored_cp_nonmate"]["mean"], 12)
        self.assertEqual(report["deep_mates"], 1)

    def test_closed_signal_shards_accepted_unclosed_or_error_refused(self):
        shard = self.shard("a.ngnp", 3)
        self.assertEqual(g.closed_shards(self.root), [g.identity(shard)])
        sidecar = Path(str(shard) + ".json")
        meta = g.read_json(sidecar)
        for key, value in [("closed", False), ("status", "error"), ("sha256", "bad")]:
            g.atomic_json(sidecar, {**meta, key: value})
            with self.assertRaisesRegex(ValueError, "corrupt"):
                g.closed_shards(self.root)

    def test_split_is_disjoint_deterministic_and_keeps_shards_whole(self):
        items = [g.identity(self.shard(f"{i}.ngnp", i)) for i in range(5)]
        first = g.split_shards(items, 0.25, 17)
        self.assertEqual(first, g.split_shards(items, 0.25, 17))
        self.assertEqual(len(first["validation"]), 1)
        self.assertFalse({x["path"] for x in first["validation"]} & {x["path"] for x in first["training"]})
        self.assertEqual(sum(x["bytes"] for rows in first.values() for x in rows), 320)
        with self.assertRaisesRegex(ValueError, "two nonempty"):
            g.split_shards(items[:2], 0.1, 1)

    def test_parity_record_decode_and_sampling(self):
        # Owned two-king NGNP1 record: white e1, black e8, black STM.
        raw = bytearray(32)
        raw[:8] = ((1 << 4) | (1 << 60)).to_bytes(8, "little")
        raw[8], raw[27] = 5 | (11 << 4), 1
        path = self.root / "kings.ngnp"
        path.write_bytes(raw * 20)
        fens = g.parity_fens([g.identity(path)])
        self.assertEqual(len(fens), 20)
        self.assertEqual(fens[0], "4k3/8/8/8/8/8/8/4K3 b - - 0 1")

    def test_paired_gate_tally_operational_errors_and_incomplete_pairs(self):
        log = ("Games: 8   W-D-L: 2-4-2\n"
               "Pentanomial [LL 1  LD 0  {LW,DD} 2  WD 0  WW 1] over 4 pairs\n"
               "Flag-outs (lost on time): new 0, base 0  of 8 games\n")
        result = g.gate_result(log, 8)
        self.assertEqual(result["paired_elo"], 0)
        self.assertLess(result["paired_ci95"][0], 0)
        self.assertGreater(result["paired_ci95"][1], 0)
        for bad in [log + "WATCHDOG", log + "illegal-move", log + "no-move", log + log,
                    log.replace("over 4", "over 3"), log.replace("base 0", "base 1"),
                    log.replace("2-4-2", "3-4-1")]:
            with self.assertRaises(ValueError):
                g.gate_result(bad, 8)

    def test_dry_run_has_no_writes_or_subprocesses_for_every_stage(self):
        for stage, options in [("datagen", ["--positions", "10"]), ("train", []),
                               ("gate", ["--openings", "/missing/openings", "--candidate-net", "/missing/net"])]:
            root = self.root / stage
            with mock.patch.object(g.subprocess, "Popen", side_effect=AssertionError("process")), \
                    mock.patch.object(g.subprocess, "run", side_effect=AssertionError("process")), \
                    contextlib.redirect_stdout(io.StringIO()) as output:
                self.assertEqual(g.main([stage, "--generation", str(root), "--dry-run", *options]), 0)
            self.assertFalse(root.exists())
            self.assertEqual(json.loads(output.getvalue())["stage"], stage)

    def test_venv_python_path_keeps_its_symlink(self):
        target = self.root / "system-python"
        target.touch()
        interpreter = self.root / "venv/bin/python"
        interpreter.parent.mkdir(parents=True)
        interpreter.symlink_to(target)
        with contextlib.redirect_stdout(io.StringIO()) as output:
            g.main(["train", "--generation", str(self.root / "generation"),
                    "--python", str(interpreter), "--dry-run"])
        self.assertEqual(json.loads(output.getvalue())["options"]["python"], str(interpreter))


if __name__ == "__main__":
    unittest.main()
