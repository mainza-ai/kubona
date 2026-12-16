#!/usr/bin/env bash
# Report prod image sizes and fail when a hard budget is exceeded.
# Budgets documented in docs/image-size-budget.md.
set -euo pipefail

declare -a SPECS=(
  "kubona/kubonad:prod:536870912"
  "kubona/console:prod:786432000"
  "kubona/bridge:prod:5368709120"
  "kubona/mcp:prod:2684354560"
)
fail=0
printf '%-28s %12s %12s\n' IMAGE SIZE_BYTES BUDGET_BYTES
for spec in "${SPECS[@]}"; do
  img="${spec%:*}"
  budget="${spec##*:}"
  if ! size="$(docker image inspect "$img" --format '{{.Size}}' 2>/dev/null)"; then
    echo "FAIL: image missing: $img" >&2
    fail=1
    continue
  fi
  printf '%-28s %12s %12s\n' "$img" "$size" "$budget"
  if [ "$size" -gt "$budget" ]; then
    echo "FAIL: $img size $size exceeds budget $budget (see docs/image-size-budget.md)" >&2
    fail=1
  fi
done
exit "$fail"
