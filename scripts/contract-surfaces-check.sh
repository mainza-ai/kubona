#!/bin/sh
# E-16: one per-push gate for every generated contract surface, not only
# OpenAPI/inventory/repo-counts. Run from the repo root.
set -eu
python3 scripts/skill-lint.py --strict
python3 scripts/console-contract-inventory.py --check
node scripts/console-openapi.mjs --check
python3 scripts/generate-chemistry-claim-policy.py --check
python3 scripts/repo-counts.py --check
python3 scripts/wiki-lint.py --strict
cd platform/core
go test ./pkg/ledger ./pkg/api -run 'TestEventTypes|TestErrorRegistry|TestErrorCatalog|TestSkills' -count=1
