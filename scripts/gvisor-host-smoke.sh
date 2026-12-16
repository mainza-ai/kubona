#!/usr/bin/env bash
# Host smoke for the real sandboxd sidecar under gVisor runsc.
#
# Requires a Linux host with Docker advertising the `runsc` runtime, a built
# kubonad binary (KUBONAD_BIN), and the pinned runner image
# (kubona-quantum-runner:1.2.0 by default). Proves /health is capability-aware
# and /v1/run executes a real numpy/scipy/Qiskit workload under runsc with
# write try/network blocked and no leftover container.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
KUBONAD_BIN="${KUBONAD_BIN:-${ROOT}/platform/core/kubonad}"
IMAGE="${KUBONA_SANDBOX_IMAGE:-kubona-quantum-runner:1.2.0}"
RUNTIME="${KUBONA_SANDBOX_RUNTIME:-runsc}"

if [ "$RUNTIME" != "runsc" ]; then
  echo "gvisor-host-smoke: only --runtime runsc is accepted" >&2
  exit 1
fi
if [ ! -x "$KUBONAD_BIN" ]; then
  echo "gvisor-host-smoke: kubonad binary not executable: $KUBONAD_BIN" >&2
  exit 1
fi
for bin in docker curl python3; do
  command -v "$bin" >/dev/null 2>&1 || { echo "gvisor-host-smoke: missing $bin" >&2; exit 1; }
done

if ! docker info --format '{{json .Runtimes}}' 2>/dev/null | grep -q '"runsc"'; then
  echo "gvisor-host-smoke: Docker daemon does not advertise the runsc runtime" >&2
  echo "  install gVisor (apt runsc / runsc install) and restart Docker" >&2
  exit 1
fi
if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
  echo "gvisor-host-smoke: runner image $IMAGE is not present" >&2
  echo "  build: docker build -f platform/docker/Dockerfile.quantum-runner -t $IMAGE platform" >&2
  exit 1
fi

D="$(mktemp -d "${TMPDIR:-/tmp}/kubona-gvisor-smoke.XXXXXX")"
SOCKET="$D/sandbox.sock"
SCRATCH="$D/scratch"
mkdir -p "$SCRATCH" "$D/sock"
chmod 700 "$SCRATCH"
PID=""
cleanup() {
  if [ -n "$PID" ]; then
    kill "$PID" 2>/dev/null || true
    wait "$PID" 2>/dev/null || true
  fi
  rm -rf "$D"
}
trap cleanup EXIT

BEFORE_SANDBOX_CONTAINERS="$(docker ps -a --format '{{.Names}}' 2>/dev/null | grep '^kubona-sandbox-' || true)"
"$KUBONAD_BIN" sandboxd \
  --socket "$SOCKET" --image "$IMAGE" --runtime "$RUNTIME" \
  --scratch "$SCRATCH" --max-concurrent 2 >"$D/sandboxd.log" 2>&1 &
PID=$!

HEALTH=""
for _ in $(seq 1 30); do
  if HEALTH="$(curl -fsS --max-time 2 --unix-socket "$SOCKET" http://localhost/health 2>/dev/null)"; then
    break
  fi
  if ! kill -0 "$PID" 2>/dev/null; then
    echo "gvisor-host-smoke: sandboxd exited before becoming healthy" >&2
    cat "$D/sandboxd.log" >&2
    exit 1
  fi
  sleep 0.5
done
if [ -z "$HEALTH" ]; then
  echo "gvisor-host-smoke: sandboxd /health did not answer" >&2
  cat "$D/sandboxd.log" >&2
  exit 1
fi
python3 - "$HEALTH" "$IMAGE" <<'PY'
import json, sys
h = json.loads(sys.argv[1])
if not h.get("available") or h.get("runtime") != "runsc" or h.get("image") != sys.argv[2]:
    raise SystemExit(f"unexpected sandboxd health: {h!r}")
print(f"gvisor-host-smoke: health ok runtime={h['runtime']} image={h['image']}")
PY

python3 - "$D/req.json" <<'PY'
import json, sys
benchmark = """import math, socket
import numpy, scipy.linalg, qiskit
try:
    socket.create_connection(("1.1.1.1", 53), timeout=2)
    net = "UNEXPECTED_NETWORK"
except OSError:
    net = "NETWORK_BLOCKED"
print(f"GOLDEN={math.sqrt(16.0)},{numpy.pi:.5f},{scipy.linalg.norm([3.0, 4.0])} qiskit={qiskit.__version__} {net}")
"""
with open(sys.argv[1], "w") as f:
    json.dump({"benchmark": benchmark, "timeout_seconds": 60}, f)
PY

RUN_JSON="$(curl -fsS --max-time 120 --unix-socket "$SOCKET" \
  -H 'Content-Type: application/json' --data-binary "@$D/req.json" \
  http://localhost/v1/run)"
printf '%s\n' "$RUN_JSON" >"$D/run.json"
python3 - "$D/run.json" <<'PY'
import json, sys
r = json.load(open(sys.argv[1]))
stdout = r.get("stdout", "")
tag = r.get("isolation_tag", "")
if r.get("exit_code") != 0 or not r.get("sandboxed") or not tag.startswith("runsc:"):
    raise SystemExit(f"sandboxd run failed: {r!r}")
if "GOLDEN=4.0,3.14159,5.0" not in stdout or "NETWORK_BLOCKED" not in stdout:
    raise SystemExit(f"unexpected sandbox output: {stdout!r} stderr={r.get('stderr')!r}")
print(f"gvisor-host-smoke: run ok {stdout.strip()} isolation={tag}")
PY

AFTER_SANDBOX_CONTAINERS="$(docker ps -a --format '{{.Names}}' 2>/dev/null | grep '^kubona-sandbox-' || true)"
if [ "$BEFORE_SANDBOX_CONTAINERS" != "$AFTER_SANDBOX_CONTAINERS" ]; then
  echo "gvisor-host-smoke: leftover sandbox container(s) after run" >&2
  printf '%s\n' "$AFTER_SANDBOX_CONTAINERS" >&2
  exit 1
fi
echo "gvisor-host-smoke: OK (runsc sandboxd /health + /v1/run, no leftover containers)"
