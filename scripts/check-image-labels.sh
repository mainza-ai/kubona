#!/usr/bin/env bash
# Assert built images carry image-provenance OCI labels (title, version,
# revision, created, source). Fails closed on missing/empty/unknown revision.
#
# Usage: scripts/check-image-labels.sh [image ...]
# Default images: prod kubonad/console/bridge/mcp.
set -euo pipefail

if [ "$#" -eq 0 ]; then
  set -- kubona/kubonad:prod kubona/console:prod kubona/bridge:prod kubona/mcp:prod
fi

fail=0
for img in "$@"; do
  if ! docker image inspect "$img" >/dev/null 2>&1; then
    echo "FAIL: image not found: $img" >&2
    fail=1
    continue
  fi
  for label in org.opencontainers.image.title org.opencontainers.image.version org.opencontainers.image.revision org.opencontainers.image.created org.opencontainers.image.source; do
    value="$(docker image inspect "$img" --format "{{index .Config.Labels \"$label\"}}" 2>/dev/null || true)"
    if [ -z "$value" ] || [ "$value" = "unknown" ] || [ "$value" = "<no value>" ]; then
      echo "FAIL: $img missing/unknown $label (got '${value:-<empty>}')" >&2
      fail=1
    fi
  done
  if [ "$fail" = 0 ]; then
    echo "OK: $img labels present (revision=$(docker image inspect "$img" --format '{{index .Config.Labels "org.opencontainers.image.revision"}}'))"
  fi
done
exit "$fail"
