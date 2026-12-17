---
type: concept
name: Autonomous QEC Discovery & Multi-Agent Lab Infrastructure
date: 2026-11-28
updated: 2026-12-17
tags: [qec, lab, discovery, blackboard, claims, context, ledger, console]
sources: [source-architecture-paper, source-gap-analysis-plan, source-agentic-science-frontier-2026]
status: adopted
---

# Autonomous QEC Discovery & Multi-Agent Lab Infrastructure

**Prototype register.** The M1–M4 layers and the Q1–Q5 console surfaces are
implemented and tested in `platform/`. This page records what the design now
enforces; the operator reference is
[`docs/lab-and-qec-discovery.md`](../../docs/lab-and-qec-discovery.md). The QEM
evidence that consumes these records is on
[[hardware-validation-r2-2026-11-25]]; the claim discipline is
[[claim-credibility-wavefunctions]] and [[quantum-advantage-realism]].

## Why this layer exists

A discovery campaign is not a chat transcript. It is a sequence of **attempts**,
**claims**, **disputes**, **tasks**, and **decisions** that must survive a model
restart and be replayable without the model. The M1–M4 layers make that state
durable in the Go ledger and expose it to the console; the Python bridge produces
the scientific payloads. The design follows the multi-agent lab and discovery
blueprint in [[source-gap-analysis-plan]] and the autonomous-science frontier
survey (source-agentic-science-frontier-2026).

## M1 — authoritative experiment attempts

`qec_runs` (introduced at ledger schema **20**; current schema **36**) is the single Layer-1 record for a QEC attempt:
code canonical hash, family, `n/k/d`, schedule, noise model and parameters,
decoder and parameters, `p`, rounds, basis, software provenance (git SHA, dirty
diff, env lock, container digest), seeds, shots/errors, LER with CI, runtime/cost,
artifact-manifest hash, and execution/measurement/scientific status.

The **deterministic `experiment_key`** is recomputed from the scientific inputs, so
an identical attempt is recognisable. `POST /api/qec/have-we-tried` performs a
staged exact → structured near → text search; a text-only hit never sets
`already_tried_exact`. `campaign_notebook` is append-only and typed;
`qec_search_checkpoints` uses compare-and-swap versions for MAP-Elites/Island
search state; artifacts are content-addressed with a `RunManifest`. The
`kubonad replay <run_id>` CLI opens the ledger read-only, verifies the
`experiment_key` and seed provenance, and emits the replay manifest — it never
dispatches work. Air-gapped Python JSONL spools are hash-chain-verified before
their events are anchored in the Go ledger.

## M2 — context that survives a restart

The copilot prompt is assembled cache-safely: volatile recalled memory is placed
before the trailing user turn so the stable prefix survives provider prefix
caching. Token estimation is BPE-calibrated rather than `len/4`; each model has
its own context window; `CONSTRAINTS` are protected verbatim. Compaction is
three-stage and writes ledger-validated checkpoints; a checkpoint that drops a
constraint or promotes a claim without evidence is refused.
`POST /api/sessions/context/restart-drill` runs a clean-context restart drill and
seals validated checkpoints as `context_checkpoint_saved` events.

## M3 — bitemporal claims and disputes

`lab_claims` and `lab_disputes` (schema **21**) are the Layer-2 scientific
memory. Claims are bitemporal (`valid_from`/`valid_to`, `recorded_at`,
`superseded_by`, `version`) with value/CI/shots/evidence-run IDs, polarity, and a
lineage hash. Writes are classified deterministically as duplicate, corroboration,
contradiction, supersession, or unrelated; a contradiction opens a dispute with a
discriminating spec. Resolution names the winning claim and supersedes the loser.
Default retrieval excludes superseded/retracted rows, so stale conclusions do not
leak into the next plan. Lesson promotion is feedback-gated through
`POST /api/memory/lessons/reconcile`, which promotes candidates only after the
configured vote/helpful thresholds and retires harmful lessons.

## M4 — Blackboard and leased lab tasks

`lab_tasks` and the typed Blackboard (schema **22**) make multi-agent work
durable. `lab_tasks` is a leased queue with heartbeat, optimistic concurrency,
expiry reclamation, attempt counts, and priority. `lab_board` accepts only
schema-validated envelopes (decision, observation, question, lesson-candidate,
objection, verdict) and refuses unsupported types or ungrounded verdicts before
append. `POST /api/lab/cycle` runs one bounded coordinator cycle:
`have_we_tried` → blinded Theory+Simulation first-pass review → leased execution →
Scribe digest. The default roster is a lean lab; `max_runs` is capped at 32.
`traceparent` propagates into the bridge gRPC metadata, so the cycle is traceable
end to end.

## Q1–Q5 — console surfaces

The ledger is only useful if an operator can see it. The console now exposes:

- **Blackboard Lab** — task queue, leases, typed messages, coordinator cycles.
- **QEC Discovery Studio** — `qec_runs`, `have_we_tried`, notebook, claims,
  disputes, claim-scoped G4 circuit-LER and G5 held-out calibration, and G7
  Ed25519 signoff.
- **Lab Claims Studio** — bitemporal claims, disputes, supersession, status
  filtering.
- **Research Pipeline** — typed graph nodes/edges for session, hypothesis, plan,
  job, QEC run, claim, and manuscript (a connected graph, not an empty count).
- **Publication** — editable drafts, lab-admin WebCrypto Ed25519 signoff,
  authenticated deposit staging, immutable built/signed manuscripts.
- **Results Studio** — QEC/multi-domain results, settled-job summaries, claimable
  counts, anchor/uncertainty panels.
- **Copilot** — a compact settled-job context summary, so "summarize the QEC and
  chemistry results" is grounded in recorded jobs.

## W1–W4 live hardening

The 2026-11-27 live campaign sweep closed 18 findings across bridge, ledger, API,
and console. Durable behaviours: lab-admin signoff and deposit auth instead of raw
operator tokens, multi-domain/QEC target-scope handling, claim-scoped QEC
LER/held-out panels, typed research-graph provenance, immutable signed manuscripts
with editable drafts, and the copilot settled-jobs context summary.

## Boundaries

- A QEC claim requires a recorded `qec_run`, a valid `experiment_key`, and the
  applicable G0–G7 gates; a raw simulator number is not a claim.
- `report-lint` refuses a report whose LER does not match the recorded run.
- Superseded/retracted claims do not appear in default retrieval.
- The Blackboard refuses unsupported message types and ungrounded verdicts.
- Replay is read-only; it does not dispatch QPU work.
- The M1–M4 infrastructure is adopted; the *scientific* claims it stores remain
  `tracked` until their own gates pass.

## Reading

- [[hardware-validation-r2-2026-11-25]] — QEM evidence that consumes these records.
- [[error-mitigation]] — ZNE/CDR/VD/EV/PEC/SQD/QSE suite and claim gates.
- [[science-discovery]] — the five-ring discovery model.
- [[claim-credibility-wavefunctions]] — claim credibility and evidence classes.
- [[provenance-and-reproducibility]] — ledger and replay discipline.
- [[agentic-memory-and-observability]] — memory, compaction, and hindsight.
