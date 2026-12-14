# Documentation audit — 2026-12-14

Every markdown document was audited: root README, AGENTS, platform READMEs,
24 files under `docs/`, 208 wiki pages, and the six external skills (243 files
total). Numeric claims were compared with `docs/repo-counts.md`; historical
snapshots were kept dated, current-state pages corrected.

## Corrections

- `wiki/index.md`: MCP layer 6/38 → **8/64**; census → 208 pages.
- `wiki/concepts/full-system-test-plan.md`: 179 → **193 routes**.
- `wiki/concepts/platform-architecture-diagram.md` and `audit-topology-map.md`:
  diagram labels → **193 routes / schema 32 / 64 tools**.
- Mission-mode and Wave-C pages: schema 23/29 marked as dated snapshots;
  current schema **32**.
- `leanrea` and REA plans: 6/38 marked as historical; current **8/64**.
- `publication-pipeline.md`: schema 4 marked as that pass; current **32**.
- `skills/kubona-connect/SKILL.md`: OpenAPI 208/245 → **221 paths / 264
  operations**.

The earlier close-out (`390e501c`, `106f4801`) already corrected README,
AGENTS, platform README, docs schema/count prose, skills/agent card, and the
wiki overview/roadmap/remaining-work/implementation-gaps/entity/risks pages,
and added `wiki/concepts/production-completion-and-live-audit-2026-12-13.md`.

## Not stale by design

`wiki/log.md` is append-only; `wiki/sources/*` are dated source records; dated
audits/plans keep their point-in-time numbers, with current pointers where a
reader could otherwise cite them as today's state. The full per-file inventory
lives in `dev-docs/documentation-audit-2026-12-14/INVENTORY.md` (local,
gitignored).

## Verification

`wiki-lint.py --strict` clean at **208 pages**, `skill-lint.py --strict` OK,
`repo-counts.py --check` OK, contract inventory/OpenAPI current, and hosted CI
plus Console E2E green at the pushed SHA.
