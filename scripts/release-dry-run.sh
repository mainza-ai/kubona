#!/usr/bin/env bash
# Local release dry run: proves the tree is clean enough and the three prod
# images build, without tagging, pushing, or signing anything.
set -euo pipefail

if ! git diff --quiet || ! git diff --cached --quiet; then
  echo "release dry-run refused: working tree is dirty (commit/stash first)" >&2
  exit 1
fi
# Ignore untracked junk inside submodules (e.g. macOS .DS_Store) but still
# refuse superproject modifications and tracked submodule changes.
if [ -n "$(git status --porcelain --ignore-submodules=untracked)" ]; then
  echo "release dry-run refused: untracked files present" >&2
  git status --short --ignore-submodules=untracked >&2
  exit 1
fi

echo "== structural gates =="
python3 scripts/repo-counts.py --check
python3 scripts/wiki-lint.py --strict
bash scripts/secret-scan.sh
python3 scripts/cbom/generate_cbom.py --check
python3 scripts/crypto-import-lint.py
python3 scripts/crypto-policy-pack.py --check
scripts/check-dockerfile-pins.sh
scripts/pqc-tls-negotiation-check.sh
POSTGRES_PASSWORD=release-dry-run docker compose -f platform/docker/compose.prod.yml --profile backup --profile openbao config -q
docker compose -f platform/docker/docker-compose.vault.yml config -q
POSTGRES_PASSWORD=release-dry-run docker compose -f platform/docker/docker-compose.hindsight.yml config -q
echo "compose config: ok"
if [ -n "${KUBONA_RELEASE_TAG:-}" ]; then
  git verify-tag "$KUBONA_RELEASE_TAG"
  echo "release tag signature: ok ($KUBONA_RELEASE_TAG)"
fi

echo "== build prod images =="
KUBONA_COMMIT="${KUBONA_COMMIT:-$(git rev-parse HEAD)}" \
KUBONA_VERSION="${KUBONA_VERSION:-dev}" \
KUBONA_BUILT_AT="${KUBONA_BUILT_AT:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}" \
  docker compose -f platform/docker/compose.prod.yml build

echo "== images (no push/sign) =="
for img in kubona/kubonad:prod kubona/console:prod kubona/bridge:prod kubona/mcp:prod; do
  docker image inspect "$img" --format '{{.RepoTags}} {{.Id}} {{.Created}}'
done
if [ "${SKIP_IMAGE_LABEL_CHECK:-0}" != "1" ]; then
  scripts/check-image-labels.sh kubona/kubonad:prod kubona/console:prod kubona/bridge:prod kubona/mcp:prod
fi

echo "release dry-run: ok — nothing tagged, pushed, or signed"
