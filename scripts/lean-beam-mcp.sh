#!/usr/bin/env bash
# Optional Lean Beam MCP sidecar (L5).
#
# Lean Beam ships inside the opt-in Lean 4.36 image. This wrapper runs the MCP
# server over stdio against the current directory. It is an assistant surface:
# Beam probes are not an OS sandbox and must never become the verification
# boundary (use the comparator/export rail for proofs).
#
# OpenCode example (add to opencode.json under mcp.servers):
#   "lean-beam": {
#     "type": "local",
#     "command": ["./scripts/lean-beam-mcp.sh"],
#     "enabled": false
#   }
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
IMAGE="${KUBONA_LEAN436_IMAGE:-kubona-lean:4.36.0}"

if ! command -v docker >/dev/null 2>&1; then
  echo "lean-beam-mcp: docker is required" >&2
  exit 1
fi
if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
  echo "lean-beam-mcp: image $IMAGE is absent; run scripts/build-lean-sandbox-436.sh" >&2
  exit 1
fi

USER_SPEC="${KUBONA_SANDBOX_USER:-$(id -u):$(id -g)}"

exec docker run --rm -i \
  --read-only \
  --network none \
  --cap-drop ALL \
  --user "$USER_SPEC" \
  --memory "${KUBONA_LEAN_BEAM_MEMORY:-4g}" \
  --memory-swap "${KUBONA_LEAN_BEAM_MEMORY:-4g}" \
  --cpus "${KUBONA_LEAN_BEAM_CPUS:-2.0}" \
  --pids-limit 256 \
  --tmpfs /tmp \
  -e HOME=/tmp \
  -v "$PWD:/workspace:rw" \
  -w /workspace \
  --entrypoint /opt/lean/bin/lean-beam-mcp \
  "$IMAGE" "$@"
