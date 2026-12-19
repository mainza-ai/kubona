# Chemistry compatibility, rollout, and rollback checklist (C0.14)

**Date:** 2026-12-18 · **Scope:** chemistry contract additions in C0/C1.

## Compatibility guarantees

1. **Legacy result records stay readable.** `experimentresult.Decode` validates
   provenance hashes only when `provenance_schema` is present; legacy signed
   fixtures without provenance remain decodable (covered by existing
   `result_test.go` fixtures and new fixture tests).
2. **Legacy experiment kinds/fields unchanged.** Named H2/LiH/BeH2/H2O VQE,
   PES, reaction, excited-state and geometry rails keep their existing result
   fields; new fields are additive.
3. **Unknown experiment kinds refuse.** Go `experimentJobType` and the bridge
   dispatcher reject unlisted kinds instead of borrowing a nearby computation;
   MCP `ALLOWED_EXPERIMENT_KINDS` is pinned to Go by
   `tests/test_mcp_agent_workflows.py`.
4. **Old chemistry problem inputs normalize.** `normalize_problem` accepts both
   canonical `kubona.chemistry.problem/v1` documents and legacy flat request
   fields (molecule/atom/smiles/xyz/charge/spin/basis/ncas/nelecas/method).
5. **Absent optional packages fail closed.** TREXIO/qcelemental/CASPT2/etc.
   return explicit refusals; no placeholder file or borrowed number is emitted.
6. **No silent active-space mixing.** Results carrying a different
   `active_space_policy_hash` than a campaign baseline are blocked at fold time
   with a recorded `protocol_diff` until a matching recorded approval exists.

## Rollout checklist for new chemistry slices

- [ ] Contract mirrored in Go (`experimentresult`, `api`), Python
      (`kubona.chemistry`), JSON schema (`platform/contracts/`), MCP allowlist/
      catalog, and console inventory when it surfaces UI.
- [ ] `platform/uv.lock` updated with `pyproject.toml` if dependencies changed
      (`uv lock`), or explicitly unchanged.
- [ ] Tests: positive path + refusal path + backward-compat/legacy fixture +
      tamper/overclaim path.
- [ ] `go test` targeted packages + `pytest` chemistry tests pass.
- [ ] Generated artifacts refreshed and checked:
      `scripts/repo-counts.py --check` (or `--write` then commit),
      `scripts/contract-surfaces-check.sh`, `scripts/wiki-lint.py --strict`
      when wiki touched, catalog regen if MCP tools changed
      (`KUBONA_UPDATE_CATALOG=1 pytest tests/test_mcp_catalog.py`).
- [ ] Docs/skills updated with honest label for planned vs implemented.
- [ ] No QPU spend: C0–C2 paths run offline/FakeMarrakesh only; any hardware
      call requires mandate/allowance/operator approval.

## Rollback procedure

1. **Feature-level rollback (preferred):** revert the slice's commit/PR; new
   result fields/kinds are additive so older code ignores them. For
   contracts/JSON schema, keep old schemas accepting legacy records; do not
   delete stored artifacts (content-addressed store is immutable) — ship a
   reader that refuses recipes from the rolled-back slice with an explicit
   `unsupported_method`/`bad_request`.
2. **Bridge/server mismatch:** Go API validation rejects unknown kinds before
   dispatch; if Go is newer than bridge, experiment submission returns an
   explicit bridge refusal. Roll back the bridge image and Go binary together
   using the same digest pin; the ledger/fixtures stay valid.
3. **Artifact store:** artifacts are immutable and content-addressed; a corrupt
   or incompatible artifact causes `artifact_corrupt`/`replay_mismatch` refusal
   on read, never silent repair. To recover, delete the specific corrupted
   digest only after confirming impact via `GET /api/chemistry/bundle` and
   re-run the originating job to regenerate provenance.
4. **Protocol diff / approval rollback:** because unapproved policy changes are
   blocked at fold time, rolling back an active-space change requires only
   discarding the pending diff/approval state in the campaign revision (never
   mutate previously folded results). Record the reversal in the wiki log.
5. **Config flags:** `KUBONA_CHEMISTRY_ARTIFACT_DIR` remains the only new
   chemistry env knob in C0 (plus existing bridge caps). Removing/restoring it
   does not require schema migration; artifacts placed in a custom directory
   must be copied/restored with the state backup.

## Backward-compat test map

| Compatibility property | Test |
|---|---|
| Legacy result without provenance still decodes | `platform/core/pkg/experimentresult/result_test.go` |
| New chemistry kinds require provenance + honest flags | `result_test.go: TestDecodeAcceptsNewChemistryKindsWithProvenance` |
| Unknown experiment kind refuses | Go `api/experiments.go` validation + bridge closed dispatcher; MCP allowlist test |
| Legacy flat chemistry problem normalizes | `platform/tests/test_chemistry_contract.py` |
| Active-space protocol change blocks/approves as designed | `platform/tests/test_chemistry_consistency.py`, `platform/core/pkg/agents/replan_protocol_test.go`, `platform/core/pkg/chemistryprotocol/protocol_test.go` |
| Artifact tamper/missing/path/cap refusal | `test_chemistry_contract.py` and Go `chemistry_artifacts_test.go` |
