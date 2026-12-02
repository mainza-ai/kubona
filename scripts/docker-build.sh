#!/usr/bin/env bash
# macOS Docker Desktop & Linux safe image builder (D1).
# Avoids BuildKit credential-helper stalls on macOS Docker Desktop by defaulting
# to DOCKER_BUILDKIT=0 with an isolated empty DOCKER_CONFIG when needed, and
# stamps KUBONA_COMMIT / org.opencontainers.image.revision onto built images.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
COMPOSE_FILE="${KUBONA_COMPOSE_FILE:-$ROOT/platform/docker/compose.prod.yml}"
COMMIT="$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)"
export KUBONA_COMMIT="${KUBONA_COMMIT:-$COMMIT}"

if ! command -v docker >/dev/null 2>&1; then
  echo "docker-build: docker CLI is required" >&2
  exit 1
fi

if [[ "${KUBONA_FORCE_BUILDKIT:-0}" != "1" && "$(uname -s)" == "Darwin" ]]; then
  export DOCKER_BUILDKIT=0
  export COMPOSE_DOCKER_CLI_BUILD=0
  if [[ -z "${DOCKER_CONFIG:-}" ]]; then
    TMP_DOCKER_CFG="$(mktemp -d "${TMPDIR:-/tmp}/kubona-docker-cfg.XXXXXX")"
    trap 'rm -rf "$TMP_DOCKER_CFG"' EXIT
    printf '{}\n' >"$TMP_DOCKER_CFG/config.json"
    export DOCKER_CONFIG="$TMP_DOCKER_CFG"
  fi
fi

SERVICES=("$@")
if [[ "${#SERVICES[@]}" -eq 0 ]]; then
  SERVICES=(kubonad bridge console)
fi

echo "docker-build: building (${SERVICES[*]}) at commit=${KUBONA_COMMIT} (DOCKER_BUILDKIT=${DOCKER_BUILDKIT:-1})"
exec docker compose -f "$COMPOSE_FILE" build --build-arg "COMMIT=${KUBONA_COMMIT}" "${SERVICES[@]}"
