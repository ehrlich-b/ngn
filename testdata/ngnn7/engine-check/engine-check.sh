#!/usr/bin/env bash
set -euo pipefail

checks=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
proof=${NGNN7_PROOF_DIR:?}
work=${NGNN7_WORK_DIR:?}
python=${NGNN7_PYTHON:?}
export PYTHONPATH="$PWD:$proof"
export NGNN7_SMOKE_NET="$proof/smoke-h16.nnue"
export NGNN7_SMOKE_EVALS="$work/smoke-evals.json"

case "$1" in
  reference)
    "$python" -B "$proof/refeval.py"
    cp "$proof/smoke-evals.json" "$NGNN7_SMOKE_EVALS"
    ;;
  default)
    go test -p 2 -short -count=1 -v -run '^TestNGNN7' ./engine
    ;;
  purego)
    go test -p 2 -tags purego -short -count=1 -v -run '^TestNGNN7(ExactParity|LongWalk)$' ./engine
    ;;
  engine)
    go vet -p 2 ./engine/...
    bash "${NGNN7_QUIET_RUN:?}" go test -p 2 -short -count=1 ./engine/...
    ;;
  random-net)
    "$python" -B -m trainer.make_random_net --format 7 --hidden 768 --buckets 8 \
      --kb-map "$proof/v-map.json" --seed 20261122 \
      --out "$work/timing-h768.nnue" --evals "$work/timing-h768-evals.json"
    printf '%s  %s\n' \
      5e868783bd767788b5303f1447ff10d06b0d8b0c81494d2194b258a5b952043a \
      "$work/timing-h768.nnue" | sha256sum -c
    sha256sum "$work/timing-h768.nnue"
    ;;
  identity|coverage)
    exec python3 -B "$checks/measure.py" "$@"
    ;;
  *)
    printf 'Unknown NGNN7 check: %s\n' "$1" >&2
    exit 2
    ;;
esac
