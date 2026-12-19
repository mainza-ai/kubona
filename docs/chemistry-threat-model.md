# Chemistry threat model and refusal taxonomy (C0.11)

**Date:** 2026-12-18 · **Scope:** Kubona molecular chemistry rails, chemistry
artifact store, bridge internal chemistry handlers, Go `/api/chemistry/*`
routes, MCP chemistry tools, and campaign folds.

This is the chemistry-specific companion to [`SECURITY.md`](../SECURITY.md).
It records the threat analysis for the C0 contracts and the stable refusal
vocabulary returned by the Python chemistry modules and mapped by the Go API.

## Assets and trust boundaries

| Asset | Where it lives | Boundary |
|---|---|---|
| Caller geometries / SMILES / XYZ / canonical problems | request body → Python bridge (`kubona.chemistry.problem`, `geometry`) | untrusted text input, bounded and parsed fail-closed |
| Chemistry artifacts (problem, Hamiltonian, spectra, export files) | content-addressed store under `KUBONA_CHEMISTRY_ARTIFACT_DIR` (default `~/.kubona/chemistry/artifacts`, mode `0700`) | integrity-verified on every read; digest-only paths |
| Result provenance and hashes | experiment result JSON + ledger receipts | hashes must be recomputed from canonical bytes; callers never supply a hash that is trusted without verification |
| Classical/quantum compute resources | bridge subprocess (`pyscf`, Qiskit Aer, local CPU); QPU paths require separate mandate/allowance gates | local-first; no QPU spend on C0–C2 paths; no hidden network |
| MCP tools | `kubona/mcp/servers/science.py` → core HTTP API | bearer auth in core; profile/scopes enforced in gateway |
| Model/agent plans | future chemistry harness / MCP calls | never a source of numeric evidence without a measured/computed result record |

## Threat table

| ID | Threat | Attack path | Control (test/code) | Residual risk |
|---|---|---|---|---|
| TH-C1 | Malformed geometry/SMILES/XYZ parser abuse (path injection, huge input, NaNs) | caller submits oversized or non-finite geometry; SMILES triggers expensive RDKit embedding | length caps in `problem.py` (`MAX_ATOM_STRING_CHARS`, `MAX_SMILES_CHARS`, `MAX_XYZ_CHARS`), finite/parity validation, explicit format allowlist; tests in `test_chemistry_contract.py` | exotic RDKit parser CVEs remain dependency-patch responsibility |
| TH-C2 | Solver escape / arbitrary Python | SMILES or functional name treated as code | closed maps and allowlists (basis, DFT functionals, solvent names, methods); no `eval`/shell; RDKit scaffold only | optional future MLIP sidecars must be separately pinned |
| TH-C3 | Artifact tampering or substitution | modify bytes under content hash; path traversal via manifest sha; oversized response | `ArtifactStore` derives path only from 64-hex sha, validates content hash + size, refuses missing/corrupt; `normalize_manifest` sorts/dedups and bounds entries; tests in `test_chemistry_contract.py` and Go API handler test | local filesystem attacker with write access to store directory is out of scope (same-host trust boundary) |
| TH-C4 | Unbounded artifact storage / DoS | caller requests giant FCIDUMP/QCSchema export or bundles many entries | 4 MiB per-artifact cap in Python, 16 MiB bundle cap, 64-entry manifest cap, 2 MiB request-body cap in Go; bundle hash verification refuses corrupt/missing | total store growth across many jobs is bounded only by disk gate/ops monitoring |
| TH-C5 | Cross-tenant/cross-user artifact disclosure | one caller fetches another's content hash via public route | Go retrieval/export/bundle routes are bearer-gated (`/api/chemistry/artifacts/`, `/export`, `/bundle`); content-addressed hashes are not enumerable without knowing the 64-hex digest; MCP tools require operator/session token | store itself is not tenant-partitioned by directory yet; deployments sharing one host state dir share the store (documented gap, next hardening step) |
| TH-C6 | Secret or chemical-content leakage in logs/telemetry | logging full spec/geometry or artifact payload; outbound telemetry | new chemistry paths do not log request bodies; errors surface bounded messages; no external telemetry; docs/observability require counts not payloads | existing bridge generic log lines must be reviewed when adding new debug logging |
| TH-C7 | Forged provenance / result overclaim | caller sets `provenance_schema`, fake `claimable:true`, missing anchor, or altered active-space policy | `experimentresult.Decode` validates hash shape, `claimable=false`/`measured=false`/`hardware=false` for challenger and active-space workbench; `provenance` recomputed from canonical problem; campaign fold blocks unapproved policy changes; tests in `result_test.go`, `replan_protocol_test.go`, `test_chemistry_consistency.py` | local caller who can write ledger directly is outside HTTP threat model; ledger append is bearer-gated |
| TH-C8 | Unsafe chemistry / dual-use request escalation | adversarial mission/agent asks for synthesis/precursor/energetics details | C0–C2 chemistry rails compute only energies/spectra/exports and refuse unsupported inputs; chemistry-specific hazard/action/precursor classifier is scheduled for C4.9 and MUST land before agentic chemistry missions expose free-form chemistry planning; no wet-lab automation | current generic mission dual-use screen is not chemistry-specific; do not enable autonomous synthesis workflows before C4.9 |
| TH-C9 | Resource exhaustion through solver complexity | large active spaces / many SCF calls / ADAPT loops | explicit caps: active space ≤12 qubits in generic VQE, excited state ≤8 qubits, challenger orbital caps (MP2/CCSD ≤30, FCI ≤8, CAS ≤12), ADAPT max_ops/time_limit, PES ≤21 points, repeats 2..5, body/artifact caps; tests assert refusals | CPU time remains bounded only by per-job budget/timeout and bridge worker concurrency |
| TH-C10 | Silent fallback to wrong molecule/active space | unsupported named molecule silently substituted or active-space policy changed between PES points | no fallback in `problem.py`/`chemistry.py`; unsupported geometry/method refuses; `check_active_space_consistency` emits `protocol_diff` and blocks mixing without recorded approval; Go fold blocks and records diff | approval records are currently campaign-state JSON; operator UI/approval flow for them is planned |
| TH-C11 | MCP tool confused-deputy | external agent calls chemistry exports/artifact bundle without scope | tools mounted through gateway with explicit policy scopes (`science:read` vs `science:execute`), bearer required, profile filtering; `test_mcp_catalog.py`/`test_mcp_agent_workflows.py` | external agent holding an operator token has operator authority by design |

## Stable refusal taxonomy (chemistry error codes)

Defined in `platform/kubona/chemistry/constants.py` (`CHEMISTRY_ERROR_CODES`),
returned as `error_code` on chemistry module refusals, and mapped by the Go API
to catalogued HTTP error codes:

| Chemistry code | Meaning | Go API mapping |
|---|---|---|
| `unsupported_input` | Unsupported geometry/molecule format, solvent, periodic/cell input, or bounds | `bad_request` (400) |
| `invalid_problem` | Schema/validation/type/range failure (bad JSON, non-finite numbers, malformed manifest) | `bad_request` (400) |
| `unsupported_method` | Requested method/exporter not implemented (e.g. TREXIO absent, unsupported ansatz) | `bad_request` (400) |
| `unsupported_basis` | Basis not in v1 allowlist | `bad_request` (400) |
| `unsupported_periodic` | Periodic/crystal chemistry not implemented in this phase | `bad_request` (400) |
| `unsupported_active_space` | Missing/out-of-bounds active space or selection target | `bad_request` (400) |
| `missing_anchor` | Required classical anchor absent or uncomputable | `bad_request` (400) |
| `artifact_corrupt` | Stored artifact failed content hash or size verification | `request_conflict` (409) |
| `artifact_missing` | Referenced digest not present | `not_found` (404) |
| `replay_mismatch` | Replayed result or manifest hash did not match recorded reference | `request_conflict` (409) |
| `numerical_error` | Solver returned non-finite or non-converged output | returned in result; API validation refuses where applicable |
| `protocol_diff_unapproved` | Active-space policy changed without matching recorded approval | check endpoint returns `ok:false` with `protocol_diff`; campaign fold blocks with explicit diff |

Display/UI or HTTP clients must not treat an `ok:false` protocol-check
envelope as success. Unknown error codes are never fabricated: tests in
`test_chemistry_contract.py` pin `ProblemValidationError`/`ArtifactError` code
vocabulary against `CHEMISTRY_ERROR_CODES`.

## Privacy and logging rules

- Do not log full caller geometries, SMILES, artifact contents, or tokens at
  info level. Errors may name the field and bounded reason.
- Chemistry tool outputs carry hashes and bounded summaries; full content is
  available only from the authenticated artifact/export routes or bundle tool.
- No outbound telemetry is added by chemistry features; network access remains
  limited to existing explicit provider/Lacuna gates.
