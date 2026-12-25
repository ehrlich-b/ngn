"""Record wall time and peak RSS for each row and stop after a failed check."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time

row, *command = sys.argv[1:]
tmp = Path(os.environ["TMPDIR"])
session = tmp / "readiness-session"
if row == "A1":
    tmp.mkdir(parents=True, exist_ok=True)
    work = Path(tempfile.mkdtemp(prefix="readiness-", dir=tmp))
    session.write_text(str(work) + "\n")
else:
    work = Path(session.read_text().strip())

failure = work / "failed"
if failure.exists():
    print(f"{row} skipped after {failure.read_text().strip()} failed", flush=True)
    sys.exit(1)

env = dict(os.environ, NGNN7_WORK_DIR=str(work))
start = time.monotonic()
child = subprocess.Popen(["bash", env["NGNN7_QUIET_RUN"], *command], env=env)
_, status, usage = os.wait4(child.pid, 0)
child.returncode = os.waitstatus_to_exitcode(status)
elapsed = time.monotonic() - start
passed = child.returncode == 0 and elapsed < 600
result = dict(id=row, exit_code=child.returncode, elapsed_seconds=elapsed,
              peak_rss_kib=usage.ru_maxrss, under_600_seconds=elapsed < 600)
print(json.dumps(result), flush=True)
if not passed:
    failure.write_text(row + "\n")
    sys.exit(child.returncode or 1)
