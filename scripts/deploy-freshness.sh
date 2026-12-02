#!/usr/bin/env bash
# Verify running Kubona deployment matches current git HEAD commit (E2E-00).
# Fails closed on stale containers so E2E never audits an outdated build.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
EXPECTED_COMMIT="${KUBONA_EXPECTED_COMMIT:-$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)}"
API_URL="${KUBONA_API_URL:-http://localhost:8080}"

if [[ "$EXPECTED_COMMIT" == "unknown" ]]; then
  echo "deploy-freshness: could not resolve git HEAD" >&2
  exit 1
fi

HEALTH_JSON="$(curl -fsS --max-time 5 "${API_URL}/api/health" 2>/dev/null || true)"
if [[ -z "$HEALTH_JSON" ]]; then
  echo "deploy-freshness: ${API_URL}/api/health unreachable" >&2
  exit 1
fi

LIVE_COMMIT="$(python3 -c '
import json, sys
try:
    d = json.loads(sys.argv[1])
    print(d.get("commit") or d.get("git_commit") or d.get("build_commit") or "")
except Exception:
    print("")
' "$HEALTH_JSON")"

if [[ -z "$LIVE_COMMIT" ]] && command -v docker >/dev/null 2>&1; then
  LIVE_COMMIT="$(docker inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$(docker ps -q --filter name=kubonad | head -n 1)" 2>/dev/null || true)"
fi

LIVE_SHORT="${LIVE_COMMIT:0:${#EXPECTED_COMMIT}}"
if [[ -z "$LIVE_SHORT" ]]; then
  echo "deploy-freshness: live deployment reported no commit SHA (expected ${EXPECTED_COMMIT})" >&2
  exit 1
fi

if [[ "$LIVE_SHORT" != "$EXPECTED_COMMIT" ]]; then
  echo "deploy-freshness: STALE DEPLOY — live=${LIVE_SHORT} != HEAD=${EXPECTED_COMMIT}" >&2
  exit 1
fi

echo "deploy-freshness: ok (live=${LIVE_SHORT} matches HEAD=${EXPECTED_COMMIT})"
