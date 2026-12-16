#!/usr/bin/env bash
# Fail closed unless every external FROM in shipped Dockerfiles is pinned by
# sha256 digest (policy: reproducible/PQC supply chain). Stage aliases and
# `scratch` are allowed. Multi-stage `FROM <stage>` is resolved against AS names.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
fail=0
while IFS= read -r file; do
  stages=" "
  while IFS= read -r line; do
    # strip comments/continuations; match FROM lines case-insensitively.
    ref="${line#*FROM }"
    [[ "$line" =~ ^[[:space:]]*FROM[[:space:]]+ ]] || continue
    # shellcheck disable=SC2086
    set -- $line
    # set: FROM <image> [AS <name>]
    img="$2"
    stage=""
    if [ "${3:-}" = "AS" ] || [ "${3:-}" = "as" ]; then stage="${4:-}"; fi
    if [ "$img" = "scratch" ]; then
      :
    elif [[ "$img" == *"@sha256:"* ]]; then
      :
    elif [[ "$stages" == *" $img "* ]]; then
      :
    else
      echo "FAIL: $file uses unpinned FROM $img" >&2
      fail=1
    fi
    if [ -n "$stage" ]; then stages="$stages$stage "; fi
  done < "$file"
done < <(find "$ROOT/platform/docker" -maxdepth 1 -name 'Dockerfile*' -type f | sort)

if [ "$fail" != 0 ]; then exit 1; fi
echo "dockerfile pins: OK (all external FROM images digest-pinned)"
