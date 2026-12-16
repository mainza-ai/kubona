#!/usr/bin/env bash
# Build and verify the opt-in Lean 4.36 comparator/proof sandbox (L1).
#
# The default rail remains kubona-lean:4.34.1 (scripts/build-lean-sandbox.sh).
# This script builds platform/docker/Dockerfile.lean436 from the official
# checksummed Lean 4.36.0 release tarball and verifies the bundled comparator
# stack before any corpus run.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
IMAGE="${KUBONA_LEAN436_IMAGE:-kubona-lean:4.36.0}"
DOCKERFILE="${KUBONA_LEAN436_DOCKERFILE:-$ROOT/platform/docker/Dockerfile.lean436}"
VERSION="4.36.0"

if ! command -v docker >/dev/null 2>&1; then
  echo "build-lean-sandbox-436: docker is required" >&2
  exit 1
fi
if [ ! -f "$DOCKERFILE" ]; then
  echo "build-lean-sandbox-436: missing Dockerfile $DOCKERFILE" >&2
  exit 1
fi
if ! grep -q "^ARG LEAN_VERSION=${VERSION}$" "$DOCKERFILE"; then
  echo "build-lean-sandbox-436: $DOCKERFILE does not pin LEAN_VERSION=${VERSION}" >&2
  exit 1
fi

COMMIT="$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)"
BUILT_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
echo "build-lean-sandbox-436: building $IMAGE from $DOCKERFILE"
docker build -f "$DOCKERFILE" --build-arg "LEAN_VERSION=$VERSION" \
  --build-arg "COMMIT=$COMMIT" --build-arg "BUILT_AT=$BUILT_AT" \
  -t "$IMAGE" "$ROOT"
echo "build-lean-sandbox-436: built $IMAGE"

INSTALLED="$(docker run --rm --entrypoint lean "$IMAGE" --version)"
echo "build-lean-sandbox-436: $INSTALLED"
case "$INSTALLED" in
  *"version $VERSION,"*|*"version $VERSION "*) ;;
  *) echo "build-lean-sandbox-436: image reports '$INSTALLED', expected $VERSION" >&2; exit 1 ;;
esac

docker run --rm --entrypoint lake "$IMAGE" --version >/dev/null
docker run --rm --entrypoint lake "$IMAGE" comparator --help >/dev/null
docker run --rm --entrypoint lake "$IMAGE" check --help >/dev/null
docker run --rm --entrypoint /opt/lean/bin/lean-beam-mcp "$IMAGE" --version >/dev/null
echo "build-lean-sandbox-436: comparator, check, leanexport, and lean-beam-mcp present"
echo "Next: scripts/prepare-lean-436-corpus.py --out /tmp/kubona-lean436-corpus"
