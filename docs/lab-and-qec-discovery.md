# Autonomous QEC discovery and multi-agent lab infrastructure

Kubona's QEC discovery rail and multi-agent lab are implemented as four layers
(M1–M4) over the ledger, plus the console surfaces that expose them. This page is
the operator/developer reference for the current behaviour. The design record is
[`wiki/concepts/autonomous-qec-discovery-and-lab-infrastructure.md`](../wiki/concepts/autonomous-qec-discovery-and-lab-infrastructure.md);
the QEM evidence is in [`error-mitigation.md`](error-mitigation.md).

## Layer map

| Layer | Stores | Purpose |
|---|---|---|
| **M1** | `qec_runs`, `campaign_notebook`, `qec_search_checkpoints`, artifacts, `RunManifest` | Authoritative Layer-1 experiment attempts, deterministic `experiment_key`, staged `have_we_tried`, durable search checkpoints, content-addressed artifacts, replay/export/report lint, and air-gapped spool anchoring. |
| **M2** | `context_checkpoint_saved` ledger events | Context engineering: BPE-calibrated token estimation, per-model windows, KV-prefix-cache-safe prompt assembly, verbatim `CONSTRAINTS` protection, three-stage compaction, and a 10-checkpoint clean-context restart drill. |
| **M3** | `lab_claims`, `lab_disputes` | Bitemporal scientific claims and disputes with deterministic write-time contradiction classification, status-filtered retrieval (no superseded/retracted leakage), and feedback-gated Hindsight lesson promotion/retirement. |
| **M4** | `lab_tasks`, `lab_board` (ledger events) | Durable leased multi-agent task queue, typed schema-validated Blackboard envelopes, a bounded coordinator cycle with blinded first-pass review and Scribe digest, and W3C `traceparent` propagation into the bridge. |

The current ledger schema is **37** (the M1–M4 tables below were introduced at schema 22; schema 33 added dual signatures/Merkle transparency and the claim summary; schema 34 added manuscript-artifact at-rest envelope metadata; schema 35 adds optional SLH-DSA archival co-signatures on transparency checkpoints; schema 37 makes `qec_runs.logical_error_rate`/`ci_low`/`ci_high` nullable so non-shot proofs store NULL instead of zero). Ledger migration is fail-closed: a binary
refuses to open a database from a newer schema.

## QEC run store (M1)

`qec_runs` is the single authoritative record for a QEC experiment attempt. A row
captures the code identity (`code_canonical_hash`, family, `n/k/d`), schedule,
noise model and parameters, decoder and parameters, physical error rate, rounds,
basis, software provenance (`git_sha`, dirty-diff hash, env-lock hash, container
digest), seeds, shots, errors, LER with CI, runtime, cost, artifact-manifest hash,
execution/measurement/scientific status, and the deterministic `experiment_key`.

The `experiment_key` is computed from the scientific inputs (code hash, schedule,
noise model, decoder, `p`, rounds, basis), so re-running an identical experiment is
recognisable instead of being silently repeated.

### API

| Route | Class | Behaviour |
|---|---|---|
| `GET/POST /api/qec/runs` | session-scoped | Query attempts or record an immutable attempt. |
| `GET /api/qec/runs/{run_id}` | session-scoped | Fetch one attempt and its provenance. |
| `POST /api/qec/have-we-tried` | session-scoped | Exact → structured near → text deduplication; a text-only hit never sets `already_tried_exact`. |
| `GET/POST /api/qec/notebook` | session-scoped | Typed append-only campaign notebook entries with evidence run IDs. |
| `POST /api/qec/spool/ingest` | bearer | Verify an air-gapped Python JSONL provenance spool hash-chain and anchor its events in the Go ledger. |
| `POST /api/qec/report-lint` | open write | Deterministic report linter: reported LER must match recorded `qec_runs`. |
| `GET/POST /api/qec/claims` | session-scoped | Bitemporal claims with write-time contradiction detection. |
| `GET /api/qec/disputes`, `POST /api/qec/disputes/{id}` | session-scoped | List and resolve disputes; resolving supersedes the losing claim. |

### Replay

```bash
kubonad replay <run_id> --db /absolute/path/to/kubona.db
```

The command opens the ledger read-only, verifies the stored `experiment_key`
against a recomputation from the run inputs, requires seed provenance, and emits
the reproducible replay manifest JSON. Exit codes: `0` verified, `1` missing or
corrupt, `2` usage error. Replay never dispatches a new job.

## Context engineering and restart drill (M2)

The copilot prompt is assembled cache-safely: volatile recalled memory is placed
before the trailing user turn, so the stable prefix is preserved for provider
prefix caching. `CONSTRAINTS` are protected verbatim across compaction. The
compactor uses three stages and writes ledger-validated checkpoints; a checkpoint
that drops a constraint, hallucinates a promotion, or fails validation is refused.

`POST /api/sessions/context/restart-drill` runs a multi-checkpoint clean-context
restart drill against the live `qec_runs` store and seals each validated
checkpoint as a `context_checkpoint_saved` event. This is the recovery path for a
long campaign after a model/context reset.

## Claims and disputes (M3)

Claims are bitemporal (`valid_from`/`valid_to`, `recorded_at`, `superseded_by`,
`version`) and classified at write time: duplicate, corroboration, contradiction,
supersession, or unrelated. Contradictions open a `lab_disputes` row with a
discriminating spec; resolution names the winning claim and supersedes the loser.
Default retrieval excludes superseded/retracted rows, so stale conclusions do not
leak into new plans.

Lesson promotion is feedback-gated: `POST /api/memory/lessons/reconcile` promotes
candidate lessons only after the configured vote/helpful thresholds and retires
harmful lessons. The thresholds are configuration, not hard-coded policy.

## Blackboard and leased tasks (M4)

| Route | Behaviour |
|---|---|
| `GET/POST /api/lab/board` | Read/post typed Blackboard envelopes; the ledger validates the message type, author, target, and evidence before append. |
| `GET/POST /api/lab/tasks` | List/enqueue durable lab tasks (`queued`, `leased`, `completed`, `failed`, `cancelled`). |
| `POST /api/lab/tasks/lease` | Lease, heartbeat, or complete a task with optimistic concurrency and expired-lease reclamation. |
| `POST /api/lab/cycle` | One bounded coordinator cycle: `have_we_tried`, blinded Theory+Simulation first-pass review, leased execution, and Scribe digest. |

The coordinator is config-driven. The default roster is a lean lab; `max_runs`
bounds a cycle to at most 32. The blinded first pass is an equal-budget ablation:
the same task is reviewed without peer visibility, then the Scribe digest seals
the outcome on the ledger. `traceparent` is propagated into the Python bridge gRPC
metadata so a lab cycle can be traced end-to-end.

## Console surfaces

The current console exposes the lab and QEC state directly:

- **Blackboard Lab** — task queue, leases, typed messages, coordinator cycles.
- **QEC Discovery Studio** — `qec_runs`, `have_we_tried`, notebook, claims,
  disputes, claim-scoped G4 circuit-LER and G5 held-out calibration panels, and
  G7 Ed25519 signoff.
- **Lab Claims Studio** — bitemporal claims, disputes, supersession, and status
  filtering.
- **Research Pipeline** — typed graph nodes/edges for sessions, hypotheses, plans,
  jobs, QEC runs, claims, and manuscripts (a real connected graph, not an empty
  node count).
- **Publication** — editable draft metadata, lab-admin WebCrypto Ed25519 signoff,
  authenticated deposit staging, and immutable built/signed manuscripts.
- **Results Studio** — QEC/multi-domain campaign results, settled-job summaries,
  claimable counts, and anchor/uncertainty panels.
- **Copilot** — a compact settled-job context summary so "summarize the QEC and
  chemistry results" is grounded in recorded jobs, not model recall.

## Live-experiment hardening (W1–W4)

The 2026-11-27 live campaign sweep closed 18 findings across the bridge, ledger,
API, and console. The durable behaviours are: lab-admin signoff and deposit auth
instead of raw operator tokens, target-scope handling for multi-domain/QEC
campaigns, claim-scoped QEC LER/held-out panels, typed research-graph provenance,
immutable signed manuscripts with editable drafts, and a settled-jobs context
summary for the copilot.

## Verification

```bash
(cd platform/core && go test ./pkg/ledger ./pkg/llm ./pkg/memory ./pkg/agents ./pkg/api ./cmd/kubonad)
(cd platform && uv run --frozen pytest tests/test_qec_core.py tests/test_qec_phase6.py)
(cd platform/console && pnpm exec tsc --noEmit && pnpm test)
python3 scripts/repo-counts.py --check
python3 scripts/wiki-lint.py --strict
```

The ledger conformance tests assert that every event type is present in
`platform/contracts/event-types.json`, so the Go and Python rails cannot drift.

## Boundaries

- **Unified QEC claimability policy (`kubona.qec.claimability/v1`, 2026-12-22):** Go ledger rows, `/api/qec/runs` rows, and `qecRunCards` all consume one shared projection (`ledger.ProjectQecRunClaimability`). Simulator/algebraic QEC rows are always emitted with `claimable: false`, `hardware: false`, explicit `claim_policy_version`, and consistent evidence-class/limitations text; external imports also carry `quarantine: external_unverified`. Any future hardware-validated projection must bump the policy version rather than flipping the flag silently. The Python result rail mirrors the same version (`kubona/qec/policy.py`, `apply_qec_claim_policy`): all six QEC result kinds force `claimable=false`, `hardware=false`, and emit `claim_policy_version: kubona.qec.claimability/v1` even if a producer supplied `claimable=true`; OpenAPI/TS contract checks and Go/Python tests pin the parity. QEC Discovery Studio labels every row `not claimable` with the policy version, shows resolved `d_proved` vs `d_circ`, and marks DRAT proofs as verified vs `obligation_only` with a proof-obligation download.
- A QEC claim is not created from a raw simulator number alone: it needs a
  recorded `qec_run`, a valid `experiment_key`, and the applicable G0–G7 gates.
- `report-lint` refuses a report whose LER does not match the recorded run, and runs automatically inside manuscript verification (`POST /api/sessions/{sid}/manuscripts/{mid}/verify`) as well as per-row from **QEC Discovery Studio → Lint Run**. When `claims_checked=0` and the backend returns `warnings`, the UI shows `REVIEW WARNINGS` (never an unqualified `PASS`) and renders `ignored_numeric_lines`/warning text.
- Superseded/retracted claims do not appear in default retrieval; open `lab_disputes` block manuscript verification signoff until resolved.
- The Blackboard refuses unsupported message types and ungrounded verdicts.
- Replay is read-only and does not dispatch QPU work. Pass `--artifacts-dir <dir>` to `kubonad replay` to verify the manifest hash and every content-addressed artifact file SHA-256 on disk (failing closed on missing, tampered, or path-traversal entries).

## 2026-12-23 QEC proof workflow and linter diagnostics

- `POST /api/qec/report-lint` now returns `parsed_claims` (line, kind, field, value, raw span, run_id, verified, reason) and `suggestions` (line, text, suggested syntax) alongside violations/warnings. QEC Studio renders parsed claims with verified state and syntax suggestions; unrecognized numeric QEC prose still produces `claims_checked=0` warning state, never an unqualified PASS. Python `lint_report_numbers` mirrors the same fields.
- `POST /api/qec/runs/{run_id}/card` (session write authority) mints a portable `kubona.qec.benchmark_card/v1` with claim policy version, noise/decoder/CI fields, proof metadata from the settled job, `ledger_receipt`/`result_receipt` reference, `card_sha256`, and an Ed25519 signature over `kubona:qec-benchmark-card:v1:<sha>` only when a commissioned reviewer signer (or explicit dev ephemeral signer override outside production) resolves; an unconfigured deployment returns an explicitly unsigned card, never a false signature. QEC Studio row actions expose **Signed card** download.
- `GET /api/qec/runs/proof-tools` (lab read scope) asks the bridge for the optional CaDiCaL/Kissat + drat-trim availability (no solver run, 5s bounded, no secrets). QEC Studio shows the checker readiness badge and, when unavailable, an explicit `obligation_only` remediation line before the opt-in verify action.
- `POST /api/qec/runs/{run_id}/verify-proof` accepts the exported DRAT proof-obligation bundle (bounded size/timeout), requires an authoritative `server_measured` run with a settled job, and binds the submitted bundle to that job's recorded `drat_proof_obligation` (exact `dimacs_cnf`, recorded `d_proved`, and CNF SHA-256) before any solver call; altered/missing obligations and quarantined `external_unverified` rows are refused. It then calls the bridge's optional CaDiCaL/Kissat + drat-trim checker with bounded timeout, returns honest `proof_verified=true|false` + status/proof hash, and seals a hash-chained `qec_drat_proof_verification` provenance record. Absent solver binaries return `solver_unavailable` with `proof_verified=false`; mismatched metadata refuses before bridge execution. Multi-lab anonymous callers hit auth before run lookup.
