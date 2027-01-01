#!/usr/bin/env bash
# Kubona Phase 10B (BLD2-07): Deterministic Blood Performance & Alloc-Budget Check.
# Verifies zero-heap @budget(max_heap_allocs: 0) GGUF tests and runs release-mode
# kubona-science-accel + kubona-analytics benchmarks.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BLOOD="${BLOOD:-$HOME/.local/share/kubona/blood/v0.0.29/blood}"

if [[ ! -x "$BLOOD" ]]; then
  echo "error: blood binary not found at $BLOOD" >&2
  exit 1
fi

cd "$ROOT/platform/blood"
echo "[blood-profile-check] Running release tests for kubona-science-accel & kubona-analytics..."
"$BLOOD" test --release kubona-science-accel kubona-analytics
echo "[blood-profile-check] OK"
