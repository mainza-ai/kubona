#!/usr/bin/env bash
# Cross-platform sandbox-host readiness check for Kubona.
#
# Verifies that the local Docker daemon exposes the requested runtime
# (gVisor `runsc` by default; `runc` only for the explicit development
# fallback) and optionally runs a hardened one-shot smoke container.
#
# Usage:
#   scripts/sandbox-host-check.sh [--mode runsc|runc] [--smoke] [--image IMAGE]
#
# Secrets: none. Network: none during smoke (`--network none`).
# Exit codes: 0 ready; 1 runtime/image/smoke unavailable; 2 usage/Docker down.
set -euo pipefail

MODE="runsc"
SMOKE=0
IMAGE="${KUBONA_SANDBOX_IMAGE:-kubona-quantum-runner:1.2.0}"

usage() {
  cat <<'EOF'
usage: scripts/sandbox-host-check.sh [options]

  --mode runsc|runc   Runtime to require (default: runsc, the production rail)
  --smoke             Also run a hardened --network none --read-only container
  --image NAME        Runner image used with --smoke (default: kubona-quantum-runner:1.2.0)
  -h, --help          Show this help

`runc` is the weaker development fallback only: sandboxd also requires
KUBONA_SANDBOX_RUNTIME=runc and KUBONA_SANDBOX_ALLOW_RUNC=1.
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --mode)
      [ "$#" -ge 2 ] || { echo "sandbox-host-check: --mode needs a value" >&2; exit 2; }
      MODE="$2"; shift 2 ;;
    --mode=*) MODE="${1#*=}"; shift ;;
    --smoke) SMOKE=1; shift ;;
    --image)
      [ "$#" -ge 2 ] || { echo "sandbox-host-check: --image needs a value" >&2; exit 2; }
      IMAGE="$2"; shift 2 ;;
    --image=*) IMAGE="${1#*=}"; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "sandbox-host-check: unknown argument: $1" >&2; usage >&2; exit 2 ;;
  esac
done

case "$MODE" in
  runsc|runc) ;;
  *) echo "sandbox-host-check: --mode must be runsc or runc (got '$MODE')" >&2; exit 2 ;;
esac

OS="$(uname -s 2>/dev/null || echo unknown)"
WSL=0
WSL_LABEL=""
if [ -r /proc/version ] && grep -qiE 'microsoft|wsl' /proc/version 2>/dev/null; then
  WSL=1
  WSL_LABEL=",wsl"
fi

say() { printf 'sandbox-host-check: %s\n' "$*"; }

print_remediation() {
  if [ "$OS" = "Darwin" ]; then
    cat >&2 <<'EOF'
sandbox-host-check: macOS next steps:
  1. Supported gVisor profile: run Kubona inside a Lima/Colima Linux VM with
     Docker Engine and gVisor `runsc` installed in the VM, then run Compose
     there (see docs/local-deployment.md#cross-platform-hosts-macos--windows).
  2. Rootless Docker + runsc needs a runtime wrapper that calls
     `/usr/local/bin/runsc --ignore-cgroups "$@"` (gVisor issue #11543);
     rootful Docker inside the VM can use plain `runsc install`.
  3. Docker Desktop directly does not expose a supported persisted custom
     runtime. For an explicit development-only fallback use `--mode runc`
     with KUBONA_SANDBOX_RUNTIME=runc and KUBONA_SANDBOX_ALLOW_RUNC=1.
EOF
  elif [ "$WSL" = "1" ] || [ "$OS" = "MINGW64_NT" ] || [ "$OS" = "MSYS_NT" ]; then
    cat >&2 <<'EOF'
sandbox-host-check: Windows/WSL next steps:
  1. Supported gVisor profile: use a dedicated WSL2 Linux distribution with
     Docker Engine + Compose installed inside it, install gVisor `runsc`,
     register it with `/etc/docker/daemon.json` (`sudo runsc install`) and
     restart Docker; run Kubona Compose inside that WSL2 distro.
  2. Docker Desktop's managed engine does not support persisted custom
     runtimes in a user WSL distro (docker/desktop-feedback#364). For an
     explicit development-only fallback on Linux containers use `--mode runc`
     with KUBONA_SANDBOX_RUNTIME=runc and KUBONA_SANDBOX_ALLOW_RUNC=1.
EOF
  else
    cat >&2 <<'EOF'
sandbox-host-check: Linux next steps:
  1. Install gVisor `runsc` (e.g. the gVisor apt repository), register the
     Docker runtime (`sudo runsc install`), restart Docker, and confirm
     `docker info --format '{{json .Runtimes}}'` lists "runsc".
  2. Validate the complete sandboxd rail with scripts/gvisor-host-smoke.sh
     (CI runs it in the `gvisor-host-smoke` job).
  3. If the daemon only advertises runc, this host is in the explicit
     development fallback class. Use `--mode runc` only with
     KUBONA_SANDBOX_RUNTIME=runc and KUBONA_SANDBOX_ALLOW_RUNC=1.
EOF
  fi
}

if ! command -v docker >/dev/null 2>&1; then
  say "Docker CLI not found" >&2
  print_remediation
  exit 2
fi

RUNTIMES_JSON="$(docker info --format '{{json .Runtimes}}' 2>/dev/null || true)"
if [ -z "$RUNTIMES_JSON" ]; then
  say "Docker daemon unreachable" >&2
  print_remediation
  exit 2
fi

AVAILABLE="$(printf '%s' "$RUNTIMES_JSON" | python3 -c '
import json, sys
try:
    data = json.load(sys.stdin)
except Exception:
    sys.exit(0)
print(",".join(sorted(k for k in data if isinstance(k, str))))
' 2>/dev/null || true)"

has_runtime() {
  printf '%s' "$AVAILABLE" | tr ',' '\n' | grep -qx "$1"
}

if ! has_runtime "$MODE"; then
  say "runtime '$MODE' not advertised by Docker (available: ${AVAILABLE:-none})" >&2
  print_remediation
  exit 1
fi

if [ "$SMOKE" = "1" ]; then
  if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
    say "runner image '$IMAGE' is not present (no implicit pull)" >&2
    say "  build: docker build -f platform/docker/Dockerfile.quantum-runner -t $IMAGE platform" >&2
    exit 1
  fi
  if [ "$MODE" = "runc" ]; then
    say "WARNING: runc is the weaker development fallback (no gVisor kernel boundary)" >&2
  fi
  SMOKE_OUT="$(docker run --rm --runtime "$MODE" --network=none --read-only \
    --cap-drop ALL --security-opt no-new-privileges --pids-limit 128 \
    --memory 1g --cpus 1.0 --user 1000:1000 \
    --tmpfs /tmp:rw,noexec,nosuid,size=64m,mode=1777 \
    --entrypoint /bin/sh "$IMAGE" -c 'test -w /tmp && printf kubona-sandbox-smoke-ok' 2>&1)" || {
      say "hardened smoke FAILED with runtime '$MODE' on image '$IMAGE':" >&2
      printf '%s\n' "$SMOKE_OUT" | tail -20 >&2
      print_remediation
      exit 1
    }
  case "$SMOKE_OUT" in
    *kubona-sandbox-smoke-ok*) ;;
    *) say "smoke produced unexpected output: $SMOKE_OUT" >&2; exit 1 ;;
  esac
fi

if [ "$MODE" = "runc" ]; then
  say "OK (development fallback runtime=runc; NOT gVisor isolation; smoke=${SMOKE})"
else
  say "OK (gVisor runtime=runsc; smoke=${SMOKE}; os=${OS}${WSL_LABEL})"
fi
