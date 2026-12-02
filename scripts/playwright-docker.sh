#!/usr/bin/env bash
# Run Console Playwright E2E suite against a running local Compose stack (D3).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
CONSOLE_DIR="$ROOT/platform/console"
API_URL="${KUBONA_API_URL:-http://127.0.0.1:8080}"
CONSOLE_URL="${KUBONA_CONSOLE_URL:-http://127.0.0.1:3000}"

if ! curl -fsS --max-time 5 "${API_URL}/api/health" >/dev/null 2>&1; then
  echo "playwright-docker: kubonad health check failed at ${API_URL}/api/health" >&2
  exit 1
fi
if ! curl -fsS --max-time 5 "${CONSOLE_URL}" >/dev/null 2>&1; then
  echo "playwright-docker: console check failed at ${CONSOLE_URL}" >&2
  exit 1
fi

echo "playwright-docker: running Playwright against console=${CONSOLE_URL} api=${API_URL}"
cd "$CONSOLE_DIR"
export PLAYWRIGHT_BASE_URL="$CONSOLE_URL"
export KUBONA_E2E_API_URL="$API_URL"
exec pnpm exec playwright test "$@"
