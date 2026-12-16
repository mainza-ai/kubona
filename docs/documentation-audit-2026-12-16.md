# Documentation audit — 2026-12-16

Full documentation, README, wiki, skill, security-doc, and public-guide refresh
at `994ebf84` (`origin/develop`). Scope: root README, AGENTS, CONTRIBUTING,
SECURITY, all files under `docs/` (including a new public PQC guide),
`platform/README.md`, platform sub-docs/READMEs, the six external skills, and
all 210 wiki pages. Generated counts were compared with `docs/repo-counts.md`
(`scripts/repo-counts.py --check`); historical/dated records were labelled
rather than rewritten as current facts.

## New public artifact

- **`docs/crypto/PQC_GUIDE.md`** — world-usable post-quantum cryptography
  implementation guide distilled from the 2026 research package and Kubona's
  production rollout: 2026 threat/timeline context (HNDL, NIST IR 8547,
  EO 14412/OMB M-26-15, UK NCSC, 2026 module-lattice results), standards and
  parameter-size tables (FIPS 203/204/205, SP 800-227, RFC 10024/9954/9964/9881/
  10073/10082, draft composite JOSE), decision matrix, reference architecture
  (facade, metadata, hybrid TLS/envelopes, dual signatures + Merkle/witness +
  SLH-DSA, agent credentials, key custody), phased migration playbook,
  testing/CI matrix, operations/incident runbooks, pitfalls, Kubona case study
  with honest limits, reusable templates, and primary + research citations.
- **`wiki/concepts/post-quantum-cryptography-guide.md`** (`adopted`) added to
  [[index]] L1 layer map and concept catalog, linked from [[security-and-pqc]],
  [[overview]], [[roadmap]], [[implementation-gaps]], [[remaining-work]],
  [[risks]], [[secret-rotation-runbook]], [[secrets-and-workload-isolation]],
  [[provenance-and-reproducibility]], and [[spend-mandates-and-delegation]].

## Corrections applied

### Root docs / skills

- `README.md`: ledger schema 33 → **35**; MCP **9 servers / 69 tools**
  (`crypto_audit` added to the server list); expanded cryptography section
  (hybrid TLS/envelopes, dual signatures/Merkle/witness/SLH-DSA, RFC 9964
  ML-DSA-65 OAuth + legacy EdDSA dual-verify, opaque `kbt_` tokens); added
  PQC guide/policy links; schema history 16–35; wiki page count 202 → **210**.
- `AGENTS.md`: current state date 2026-12-16, ledger schema 35 with migration
  meanings, PQC/security summary, documentation/wiki entry, generated-counts
  authority reminder.
- `CONTRIBUTING.md`: stale "5 servers, 29 tools over stdio" → **9 servers / 69
  tools** unified stdio + Streamable HTTP; crypto discipline + policy/guide
  links. `SECURITY.md`: policy/guide/CBOM pointers and current crypto posture.
- `skills/*/SKILL.md` (6 skills): version 2026-12-16; `kubona` and
  `kubona-connect` counts → **69 tools / 9 servers**, OpenAPI **234 paths / 280
  operations**; production static-token break-glass, OAuth ML-DSA dual-verify,
  crypto audit server, dual-signed mandate/signoff wording updated; all pass
  `scripts/skill-lint.py --strict`.
- `bench/BENCHMARK.md`: dated 2026-10-17 baseline annotated with current
  9-server/69-tool surface and rerun note.

### Operator / engineering docs

- `docs/README.md`: added PQC guide, provider TLS matrix, benchmarks baseline,
  circuit-codesign guide, and this audit record; image-budget description
  includes slim MCP image.
- `docs/autonomous-missions-and-alien-sampler.md`: current schema 32 → 35.
- `docs/lab-and-qec-discovery.md`: current schema 34 → **35** with correct
  33/34/35 migration descriptions (dual signatures/Merkle; artifact envelope
  metadata; optional SLH-DSA checkpoint co-signatures).
- `docs/backup-restore.md`: hybrid `.kbenv` documented as preferred/current
  live format, legacy classical `age` as migration/decrypt compatibility;
  health/verify-decrypt examples for both formats; no claim that age alone is
  PQ-safe.
- `docs/rate-cards.md`: bootstrap snapshot labelled card v2 effective
  2026-12-14; removed expired "before 2026-11-11" deadline; stale/missing
  runtime card refusal wording made evergreen.
- `docs/local-deployment.md`: rate-card section updated to card v2 effective
  2026-12-14, 30-day window, shipped `/contracts/rate-cards.json` compose
  default, production operator-card requirement.
- `docs/release.md`: dry-run/release build **four** images (`kubonad`, `console`,
  `bridge`, slim `mcp`); repository PQ release secrets noted as configured
  (2026-12-16) with `main` release tag not cut on the develop-only branch.
- `docs/image-size-budget.md`: measured sizes refreshed from `994ebf84`
  release dry-run (kubonad 298 MB, console 451 MB, bridge 4.27 GB, mcp 2.02 GB).
- `docs/crypto/README.md`: PQC guide + missing crypto docs listed; policy link.
- `docs/crypto/CRYPTO_POLICY.md`: version **1.0 (adopted)**, public guide/
  threat-analysis reference instead of ignored `dev-docs/` path, internal target
  table marked adopted/landed status; machine-readable
  `platform/contracts/crypto-policy.v1.json` regenerated.
- `docs/crypto/provider-boundary.md`: Atlas prompt preview/edit row updated from
  pending to DONE (editable preview landed and covered by component test).
- `docs/crypto/webauthn-evaluation.md`: browser custody wording updated for
  feature-detected ML-DSA-65 WebCrypto + Ed25519-compatible fallback.
- `platform/README.md`: rewritten from a stale phase narrative (four MCP
  servers, Flutter console, obsolete phase claims) to current topology, layout,
  quickstart, 9/69 MCP surface, security/PQC posture, CI gates, and doc map.
- `platform/docs/security-review.md`: re-baselined 2026-12-16 with current
  implemented controls (18 rows), updated review checklist, and honest known
  gaps (third-party review pending, composite JOSE/COSE deferred, provider TLS
  classical-only origins, Python 3.11 group getter, selective ledger at-rest
  encryption, uneven browser ML-DSA availability, no FIPS/CC claim).
- `platform/docs/contribution-governance.md`: status deferred → implemented
  provider SDK/conformance; crypto provider boundary added to review scope.
- `platform/console/README.md`: gates (`tsc`, coverage), layout note on
  `lib/crypto` + lazy readiness modules, production token refusal.
- `platform/lean436/README.md`: removed "pending full sequential confirmation"
  — corpus is **405/405, 0 exclusions** as recorded in the results doc.
- `docs/repo-counts.md`: regenerated via `scripts/repo-counts.py --write`
  (wiki pages 210).
- **Generated agent discovery text fixed in code:** `platform/core/pkg/api/discovery_wellknown.go`
  served a stale hard-coded `/llms.txt` line "(8 servers / 64 tools)". It now
  derives the counts from `platform/contracts/mcp-catalog.json` (no literal
  fallback) and `discovery_wellknown_test.go` asserts `/llms.txt` matches the
  live catalog (`9 servers / 69 tools`). This removes a stale documentation
  source outside Markdown as well.
- `scripts/cbom/kubona-cbom.cdx.json`: regenerated source fingerprint via
  `scripts/cbom/generate_cbom.py` (40 assets/275 anchors still validate).

### Wiki

- Living/current pages refreshed at `994ebf84` on `origin/develop`: [[overview]]
  (2026-12-16 current-state block superseding older dated counts; 69 tools),
  [[roadmap]] (210 pages/76 adopted; current counts, CI `49883522439` + E2E
  `49883522461`, dev-only `main` untouched, live deploy), [[index]] (210 pages =
  49 entities · 138 concepts · 18 sources · 5 meta; adopted 76; counts table &
  concept heading; new guide entry), [[kubona]] (current schema/counts/PQC +
  Wave K closed), [[platform-architecture-diagram]] and [[audit-topology-map]]
  (200 routes / 234 OpenAPI paths / 280 operations / 60 Go packages / 1,543
  tests / 235 console files / 1,315 cases / 9 servers / 69 tools / schema 35;
  TLS/OpenBao/witness surfaces; current labels), [[mcp-and-context-flooding]]
  (9 servers / 69 tools, crypto_audit + literature), [[security-and-pqc]]
  (full 2026-12-16 implementation + limits, supersedes early plain-HTTP
  decision), [[implementation-gaps]] (top correction; Wave K closed; PQC
  Pillar 3 updated from partial to landed), [[remaining-work]] (Wave K
  K-06…K-10 closed with evidence; operator/hardware/P3 residuals remain),
  [[risks]] (lab-queue/copilot rows closed; PQC/2026-lattice/provider-TLS
  rows added), [[provenance-and-reproducibility]] (dual signatures/Merkle/
  witness/SLH-DSA), [[spend-mandates-and-delegation]] (HybridSpendMandate v2,
  UCAN envelopes, opaque principals), [[secret-rotation-runbook]] (keyring,
  sealed `enc:v2`, OAuth ML-DSA/Ed25519, HMAC, PQC/backup/archival keys,
  OpenBao leases), [[secrets-and-workload-isolation]] (OpenBao/TLS/envelopes/
  leases/gVisor), [[publication-pipeline]] / [[autonomous-qec-discovery-and-lab-infrastructure]]
  / [[autonomous-scientific-mission-mode-2026-11-29]] / [[full-system-test-plan]]
  / [[wave-c-correction-2026-12-13]] current-schema/route references corrected;
  [[production-completion-and-live-audit-2026-12-13]] marked as dated record;
  [[leanrea-adoption-plan]] and [[rea-adoption-plan]] stale "current 8/64"
  corrected to 9/69; dated 38-tool snapshot annotated in [[remaining-work]].
- Appended chronological entry to `wiki/log.md`
  (`## [2026-12-16] cleanup | documentation refresh, public PQC guide, and wiki sync`).

## Not stale by design

- `wiki/log.md` is append-only; `wiki/sources/*` are dated source records;
  dated audits/plans/runbooks keep point-in-time numbers and are labelled as
  historical snapshots with current pointers where needed.
- `raw/` is immutable and was not edited.
- `dev-docs/` remains gitignored local scratch and is never committed.

## Verification

- `python3 scripts/wiki-lint.py --strict` → clean, **210 pages** (adopted=76,
  candidate=15, living=10, reference=12, settled=6, source=18, tracked=73).
- `python3 scripts/skill-lint.py --strict` → OK (6 skills against live contracts).
- `python3 scripts/repo-counts.py --check` → OK; `scripts/repo-counts.py --write`
  regenerated `docs/repo-counts.md` at 210 wiki pages.
- `python3 scripts/crypto-policy-pack.py --check` → OK after policy/pack update.
- `python3 scripts/cbom/generate_cbom.py --check` → up to date (40 assets);
  `platform/.venv/bin/python scripts/cbom/validate_cbom.py` → VALID CycloneDX
  1.7 CBOM (40 assets, 275 anchors); source fingerprint refreshed after doc edits.
- `python3 scripts/crypto-import-lint.py` → OK (0 rules, 0 baselined pairs,
  0 new); `bash scripts/secret-scan.sh` → clean; `git diff --check` → clean.
- Relative Markdown link check across all tracked `.md` files → 0 broken local
  links after adding this record.
- `bash scripts/contract-surfaces-check.sh` → skill/contract inventory/OpenAPI/
  repo-counts/wiki/Go contract tests clean.
- `go test ./pkg/api -run TestWellKnownAgentAndLLMsTxt -count=1` → pass
  (catalog-derived `/llms.txt` surface count).
