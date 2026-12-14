# Comprehensive implementation audit — 2026-12-13

**Subject:** the 145-item production-completion program
(`dev-docs/production-completion-plan-2026-12-12/`), its 13 items recorded as
partial, and the implementation behind every console surface, API rail, and
worker the plan claims.

**Baseline audited:** `782d80e9` on `develop` = `main` (CI 23/23 and Console
E2E green at that SHA). No QPU was dispatched; vendor-backed jobs remain 118.

**Verdict:** the 132 `[x]` items hold up: their acceptance tests exist and pass,
and the full gates are green. The 13 `[~]` items are not acceptable as a final
state. Each one has a concrete, code-level gap — not a documentation gap — and
several of those gaps are user-visible or scientifically material. This report
records every gap, the evidence, and the remediation wave (`J-01`…`J-15`) that
closes it. The companion `IMPLEMENTATION-PLAN` is updated so `[~]` can only
become `[x]` through the listed acceptance test.

## Method

1. Read every `[~]` appendix row and its acceptance criteria in `PLAN.md`.
2. Inspected the implementation named by that row (console component, Go
   handler, Python bridge) and its tests.
3. Ran the full local gates at the baseline: Go, Rust, Python, console node +
   browser + visual + runtime budget, ratchets, and production build.
4. Searched production code for placeholder/stub/unwired paths; separated
   generated code and honest fail-closed states from missing functionality.
5. Wrote a failing acceptance test first for every remediation slice, then the
   implementation, then the regression evidence.

## Findings — the 13 partial items

| ID | Finding (code-level) | Severity | Remediation |
|---|---|---|---|
| B-02 | `_run_vqe_hardware_cdr` gates live readout calibration on `num_qubits <= 4`; the scalable M3 calibrator is never used for n>4 in this path. ISA-locked CDR circuits are submitted without `already_transpiled=True`, so the provider may re-transpile the frozen template. | High (hardware correctness/cost) | J-01 |
| C-10 | `lab_tasks` is a durable leased queue, but no daemon worker consumes it. Only the blackboard coordinator leases and executes synchronously; tasks enqueued through the API (e.g. `review_followup`) sit forever. | High (durability lie) | J-03 |
| F-05 | `claimSummary` is collected in the UI and cleared after create but never sent or persisted. The gate strip renders G0–G5 and G7 with no G6 badge. Gate 4–6 pickers list only memory-sim jobs; persisted `qecRuns` and a manual job id are not selectable. | Medium | J-04 |
| F-06 | Truth-table builder is single-output (`outputs: [nIn]`, one bit per row). Pack promotion anchor/proof fields are free text, not pickers over resolved ledger hashes. | Medium | J-05 |
| F-09 | Evidence picker lists settled QEC runs only; other settled jobs (VQE/chemistry/codesign) cannot be attached. Conditions are a raw JSON field, not domain-adaptive. | Medium | J-06 |
| F-10 | EIG candidates are hard-coded in the component (`sim_calibration_residual: 0.002`, inline candidate list). Protocol Diff / Confirmatory Check use free-text noise/decoder/shots rather than a settled-run selector; Decoder and Shots share one field. Verdict output is a raw JSON `<pre>`. | High (scientific validity) | J-07 |
| F-13 | Research graph uses a bespoke layered SVG, not the proof DAG worker; QEC tab embeds the studio without a plan-method/spec editor; Lab Knowledge is read-only even though the acceptance requires create/retract (the server is deliberately GET-only today). | Medium | J-08 |
| F-15 | 2D canvas is two-atom only (the component says so) and defaults unknown targets to H2. No multi-atom geometry from XYZ/SMILES, so H2O/LiH/BeH2 are not rendered as real molecules. | High (visual truth) | J-09 |
| F-16 | Ball-and-stick geometry is a five-molecule switch with H2 fallback; no generic XYZ/SMILES geometry. There is no non-chemistry 3D mode: a QEC campaign renders the H2 Morse terrain. | High (wrong-domain display) | J-10 |
| F-18 | Latest-per-persona toggle exists, but there is no round selector and no expandable turn; resume has no rebuttal input. | Low | J-11 |
| F-22 | Harness selector and presets exist, but there is no circuit preview. Caller jurisdictions/export class are hard-coded defaults (`US, UK, EU, CA, DE` / `allied`) instead of server-provided policy values. | Medium | J-12 |
| F-23 | `catalog_not_wired` is only a badge; selecting it as the default has no confirmation. Canary cards are structured, so the raw-JSON concern is already closed. | Medium | J-13 |
| F-24 | Queue chart and table use `filteredBackends`, but the tier/continuum cards ignore the sovereign filter, and missing values are bare `—` rather than semantic N/A badges. | Low | J-14 |

## Cross-cutting findings

| Finding | Evidence | Disposition |
|---|---|---|
| Skills settings crashed the surface error boundary on a drifted catalogue (`{}` from the E2E mock). | Closed in `456555dc`: `fetchSkills` now validates arrays/limits and fails closed; three unit tests pin it; the H-02 test asserts the installed list. | Closed |
| Visual baselines had drifted from the caption-line-height token. | Closed in `456555dc`/`3b55feba` with CI-Linux artifacts; 66/66 local. | Closed |
| Normal-boot transfer was 123 B over the 480 KiB ceiling. | Closed in `3b55feba` with a lossless logo optimisation (21.9 KB → 17.1 KB); normal boot 486,953 B. | Closed |
| Mission Control E2E still expected the pre-C-04 "not committed" placeholder. | Closed in `3b55feba`: asserts the committed `$1.00` ceiling. | Closed |
| Generated coverage reports were linted by CI (`--max-warnings=0`). | Closed in `66f64b0c`. | Closed |
| Plan/AGENTS prose still says 13 items are partial and older counts. | This report and the plan update make the remaining state explicit; counts are generated. | This wave |
| No background consumer for the durable lab queue. | See C-10. | J-03 |

## Remediation wave J

Each item is implemented test-first, with the acceptance test named in the
master plan. No ratchet baseline, coverage floor, or contract check is loosened.

| ID | Change | Acceptance |
|---|---|---|
| J-01 | M3 readout mitigation for 5–10 qubit CDR batches; pass `already_transpiled=True` for ISA-locked CDR circuits; carry M3 metadata in the receipt. | Python tests: n=5 CDR batch includes M3 calibration and mitigates counts; ISA batch call asserts the flag; n>10 fails closed with a reason. |
| J-03 | Daemon `LabTaskWorker` leases queued tasks with heartbeat, executes registered task types, fails unsupported types with a durable reason; `/api/ops` exposes worker health. | Go tests: enqueue → worker completes; expired lease reclaimed; unsupported type marked failed; no double execution. |
| J-04 | `summary` on discovery claims (schema 32) with API/UI wiring; G6 badge; Gate 4–6 options include `qecRuns` and a manual id field. | Go/console tests: create with summary round-trips; G6 renders; manual id is accepted and validated. |
| J-05 | Multi-output truth table (inputs × outputs grid, per-output bit rows); anchor/proof pickers over resolved ledger runs, manual override retained. | Console tests: 2-in/2-out table serializes `outputs:[2,3]`; pickers list valid runs and submit their ids. |
| J-06 | Evidence picker over all settled jobs; domain-adaptive condition fields (QEC vs chemistry) that compile to the same payload. | Console tests: a settled VQE job is attachable; switching domain changes fields but yields the same conditions object. |
| J-07 | EIG candidates derived from settled session runs and their residuals; settled-run selector for protocol diff/confirmatory; separate decoder and shots; structured verdict card. | Console tests: candidates come from run data (no literals), run selection fills the spec, verdict renders labeled checks not JSON. |
| J-08 | Research graph uses the proof-DAG worker with pan/zoom for every node; QEC plan method + editable spec; Lab Knowledge create/retract API + UI. | Console/Go tests: >36 nodes render; knowledge create then retract round-trips; QEC spec persists. |
| J-09 | Shared molecule geometry: built-ins, XYZ parser, RDKit-derived SMILES geometry through ADMET, explicit refusal for unknown non-chemical targets. | Console tests: H2O 3 atoms ~104.5°; XYZ 4 atoms; unknown target refuses. |
| J-10 | Ball-and-stick from shared geometry; QEC campaigns render a LER-over-(p,d) terrain from settled runs; measured PES markers retained. | Console tests: QEC mode builds the LER surface; molecule mode uses shared geometry. |
| J-11 | Round selector, expandable turns, rebuttal input on resume. | Console tests: transcript of two rounds filters by round; turn expands; rebuttal submits. |
| J-12 | Circuit preview via the shared renderer; server-provided jurisdiction/export defaults in quantum settings. | Console tests: preview renders; defaults come from the settings payload, not literals. |
| J-13 | Confirmation before selecting `catalog_not_wired`; structured canary cards retained. | Console test: selecting catalog backend prompts and only confirms on accept. |
| J-14 | Sovereign toggle filters continuum cards and table identically; semantic N/A badges. | Console test: toggle changes both card counts and rows; N/A badge for missing queue. |
| J-15 | Full gate + report/plan update; partials converted only when their acceptance is green. | CI 23/23 + Console E2E on develop and main. |

## Definition of done for this wave

- Every `[~]` row becomes `[x]` only after its acceptance test is in the repo,
  red before the fix and green after.
- No item is closed by weakening a test or deleting an assertion.
- The full local gates and both hosted workflows are green at the final SHA.
- The report records measured outcomes; residual limitations, if any, are
  stated as limitations rather than hidden as partials.

## Remediation outcome (same day)

Every finding above is closed by code with a red-first acceptance test, not by
re-labeling the item. Commits: `236aa438` (Go/schema), `7f2a590b` (Python
bridge), `c17ef235` (console/contracts), `e66a83e1` (Ruff + CI-generated
baselines).

| Finding | Acceptance evidence |
|---|---|
| B-02 / J-01–J-02 | n=5 CDR integration test calibrates M3 (2 circuits), mitigates each QWC group, records `readout_mode=m3`, and asserts `already_transpiled=True`; >10 qubits selects the stated vendor-TREX fallback; `execution_time_ms > 0` and claimability basis pinned. |
| C-10 / J-03 | `pkg/labworker` executes a review follow-up, heartbeats through a handler longer than the lease, marks unsupported types failed, and `/api/ops/lab-worker` reports completed/failed/queue depth. |
| F-05 / J-04 | Claim summary round-trips through schema 32 and the API; G6 badge renders; Gate 4–6 options include persisted `qecRuns` and five manual id fields. |
| F-06 / J-05 | A 2-input/2-output table serializes `outputs:[2,3]` and renders the grid; promotion selects resolved ledger runs and posts their ids. |
| F-09 / J-06 | A settled `vqe_run` attaches through the picker (canonical `completed` fix); chemistry fields compile to one conditions object with no QEC keys. |
| F-10 / J-07 | Candidate count/residual are derived from frontier/runs; EIG posts derived candidates; protocol selection fills the spec; the verdict renders labeled `verdict`/`e_value` fields, not JSON. |
| F-13 / J-08 | A 40-node graph renders through the shared DAG layout; QEC plan defaults carry `code_family/distance` (no H2); knowledge create→retract round-trips with a foreign-tenant 404. |
| F-15 / J-09 | H2O renders 3 atoms at 104.5°; XYZ parses 3 atoms/2 bonds; unknown/QEC targets refuse and never substitute H2. |
| F-16 / J-10 | The QEC observatory renders the measured LER-over-(p,d) terrain and an honest empty state; ball-and-stick uses the shared geometry. |
| F-18 / J-11 | Round filter scopes the transcript, long turns expand, and resume posts the rebuttal in the prompt. |
| F-22 / J-12 | The circuit preview renders; jurisdictions/export class come from the settings payload end-to-end. |
| F-23 / J-13 | Selecting `catalog_not_wired` opens a typed confirmation; cancel leaves the selection unchanged. |
| F-24 / J-14 | The sovereign filter changes tier counts and rows together; unreported queue depth renders an N/A badge. |

**Verification:** schema 32 restore drill clean (`sessions=425 jobs=1161
events=14932 claims=413`, identical backup/restore sha256); CI 23/23 on
`49191598546` and Console E2E green on `49191598558` at `e66a83e1`; Go full
suite green; console 435 node / 863 browser; runtime budget 3/3; Ruff
hold-the-line green. After the follow-up live audit, the master plan reads **165 `[x]`, 5 `[ ]`, 0 `[~]`** (170 items); the five opens are Wave K (K-06…K-10) recorded in the implementation plan and [[production-completion-and-live-audit-2026-12-13]] in the wiki.
