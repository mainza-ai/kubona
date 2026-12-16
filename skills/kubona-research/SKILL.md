---
name: kubona-research
description: Orchestrate Kubona's agentic science lifecycle — hypotheses, Elo tournaments, research graphs, the PRA evidence kernel, QEC/lab rails, missions, literature, memory, manuscript verification, RO-Crate/PROV, and Lean 4 proofs.
---

# kubona-research: Hypotheses, Evidence, Missions & Proofs

Version 2026-12-16. Use this skill for multi-turn scientific campaigns that
propose hypotheses, accumulate evidence, verify manuscripts, and export
reproducible publication bundles.

## 1. Hypotheses & Elo Tournaments
- List existing hypotheses: `list_hypotheses` (`GET /api/sessions/{sessionId}/hypotheses`).
- Propose a candidate: `propose_hypothesis` (`POST /api/sessions/{sessionId}/hypotheses`)
  with a falsifiable `statement` and `rationale`.
- Rank candidates: `POST /api/sessions/{sessionId}/hypotheses/tournament`.
- **Evidence-gated collapse:** Collapsing a hypothesis
  (`POST /api/sessions/{sessionId}/hypotheses/{id}/collapse`) requires a
  completed accepted plan or verified claim — otherwise it refuses with `409`
  `hypothesis_not_evidenced`.
- **Shortlist before planning:** Planning from an unshortlisted hypothesis
  refuses with `409` `hypothesis_not_shortlisted`.

## 2. Resumable Research Graph & Lab Knowledge
- Call `get_research_graph` (`GET /api/sessions/{sessionId}/research-graph`)
  with `since_seq=0` initially, then pass the returned cursor to resume
  incrementally within the byte budget.
- Check tenant negative results before repeating failed setups via
  `GET /api/sessions/{sessionId}/lab-knowledge{qs}`. Repeating a known
  negative result fails closed with `409` `prior_negative_exists` unless
  explicitly acknowledged or revised.

## 3. Research-Evidence Kernel (PRA-01…PRA-24)
Pure, network-free evidence primitives for validity and decision quality.
They never execute an experiment, spend money, or write the ledger, so they
are safe to call before a campaign and between jobs.

- **Catalogue:** `GET /api/research/capabilities` (public read) is the
  authoritative list. `go` carries the 24 PRA entries (id, name, phase, and
  status `go`/`python`); `python` lists the ids executed by the worker. Read
  it instead of hardcoding a subset.
- **Dispatch:** `POST /api/research/run` with
  `{"kind": "<op>", "payload": {...}}` (bearer required, payload ≤ 1 MiB).
  Unknown kinds and bad payloads return `400`; a Python-worker failure
  returns `external_worker` with the kind — never a fabricated success.
- **Representative kinds:**
  - Validity: `conformal` (split-conformal intervals), `judge` (judge
    calibration/bias), `precision` (adaptive shot allocation).
  - Design: `selector` / `selector_backtest` (GP-EI), `mitigation`
    (model-adequacy-driven choice), `routing` / `routing_cost`,
    `resources` (logical-to-physical QEC overhead).
  - Epistemics: `hypothesis` (novelty/feasibility/falsifiability gate),
    `debate` (bounded consensus rounds), `process` / `best_of_n`
    (step-verified traces), `context` (placement), `recall` / `memory`
    (tiered consolidation).
  - Knowledge: `negatives_add` / `negatives_list`, `causal` /
    `causal_save` / `causal_get` / `causal_list`,
    `federated_add_claim` / `federated_grant` / `federated_check`,
    `twin` / `twin_get` (calibration twin).
  - Reproducibility: `reproduce`, `reproduce_run`, `benchmark`.
  - Python worker: `qec_lab`, `barren_plateau`, `symbolic_regression`,
    `mlip`, `lacuna`.
- **Storage is server-owned.** Persistent ops (negatives, causal, federated,
  twin) write under the server state directory; never pass a filesystem path.
- **Boundary:** a computed interval, calibration, or selection score is
  *method* evidence, not a measured result. Pair it with the settling job and
  its classical anchor before reporting a scientific claim.

## 4. QEC Discovery & Multi-Agent Lab (M1–M4)
Session-scoped evidence rails. Pass `session_id`; unscoped cross-tenant reads
refuse.

- **Authoritative runs:** `GET /api/qec/runs` (filters: `session_id`,
  `campaign_id`, `code_canonical_hash`, `code_family`, `schedule_id`,
  `noise_model`, `decoder`, `execution_status`, `measurement_status`,
  `scientific_outcome`, `experiment_key`, `p` range, `q`, `limit`),
  `GET /api/qec/runs/{run_id}`, and `POST /api/qec/runs` to record one.
- **Dedupe before repeating:** `POST /api/qec/have-we-tried` runs staged
  exact → structured near → text matching over recorded runs.
- **Notebook:** `GET/POST /api/qec/notebook` (append-only typed entries;
  `campaign_id` is required for reads).
- **Claims & disputes:** `GET/POST /api/qec/claims` (bitemporal claims with
  write-time contradiction detection), `GET /api/qec/disputes`,
  `POST /api/qec/disputes/{id}` to resolve and supersede the losing claim.
- **Air-gapped provenance:** `POST /api/qec/spool/ingest` verifies a Python
  JSONL hash-chain and anchors its events (bearer).
- **Report lint:** `POST /api/qec/report-lint` deterministically checks
  reported LER values against recorded runs before publication.
- **Multi-agent lab:** `GET/POST /api/lab/board` (typed Blackboard
  envelopes), `GET/POST /api/lab/tasks`, `POST /api/lab/tasks/lease`
  (lease/heartbeat/complete with optimistic concurrency), and
  `POST /api/lab/cycle` (one bounded blinded coordinator cycle).
- QEC experiment kinds themselves are launched with `run_experiment`; see
  `kubona-experiments`. A reported `ler`, distance, or threshold is evidence
  only when it names the `qec_runs` row and its execution details.

## 5. Missions (Durable Autonomous Campaigns)
A mission is a durable, budgeted objective plus a signed report — not a chat
turn. The controller is bounded by budget, time, step count, and no-progress
checks, and math/advantage domains fail closed without an external verifier
or classical challenger.

- **Read the durable view:** `GET /api/sessions/{sessionId}/missions` and
  `GET /api/sessions/{sessionId}/missions/{mission_id}`. These are
  server-owned documents; do not invent mission state from a transcript.
- **Publish a mission document:** `POST /api/sessions/{sessionId}/missions`
  with `{"mission": {...}}`; `mission_id` must match `mis_…`, and
  `session_id`, `objective`, and the embedded document must agree.
- **Run one:** `python -m kubona.mission start --objective "…" --domain
  experiment|qec|math|advantage|ml --success verified_claim --budget 5
  --max-steps 5 --deadline 3600`, then `status`, `list`, `stop`, `resume`,
  or `benchmark-gate --manifest …`.
- Missions pass through the same session autonomy, admission, and budget
  gates. The signed report is the evidence; a mission that cannot prove its
  success criterion reports blocked, never success.

## 6. Literature (Lacuna Sidecar)
- `POST /api/research/lacuna` with `{"query": "…", "search_type":
  "paper|cluster|author|…", "limit": 5}` (bearer; `limit` caps at 20).
  Refused with `403` while the sovereign air-gap is on; `503`
  `bridge_unavailable` when the sidecar is unreachable.
- `GET /api/literature` is the public, bridge-backed search with offline-cache
  fallback (fails soft).
- Cite the canonical Lacuna URL returned by the rail. Never attach a citation
  the tool did not return, and never treat a literature result as a
  measurement.

## 7. Persistent Scientific Memory
- **Recall before proposing:** Call `recall_memory` (`GET /api/memory/recall`)
  with `session_id`, `query`, and optional `bank` (`world-facts`, etc.).
- **Retain only measured facts:** Call `retain_memory` (`POST /api/memory/retain`)
  only for verified observations (cite job/record IDs in `content`).
- **Consolidate tiers:** `POST /api/memory/consolidate` promotes or retires
  episodic/semantic/strategic memories under the feedback gate.
- **Retract superseded claims:** Operators retract stale memories via
  `POST /api/memory/retract`.

## 8. Provenance Ledger (`provenance` server)
- `write_record` appends a content-addressed record to the hash-chained ledger.
- `query_records` reads tenant-scoped records. Absence of rows under
  `requester=None` only reflects public rows — always pass the session/tenant.

## 9. Manuscripts, Numeric/Citation Verification & RO-Crate Export
1. Draft from a session with a campaign projection (`POST /api/sessions/{sessionId}/manuscripts`;
   fails with `409` `campaign_missing` if no experiment ran).
2. **Verify before signoff:** Call `verify_manuscript`
   (`POST /api/sessions/{sessionId}/manuscripts/{id}/verify`). Fabricated
   numbers or dead citations block signoff with `409`
   `evidence_verification_failed`.
3. Resolve all open annotations (`409` `annotations_open`), obtain an `ACCEPT`
   review (`409` `review_not_accepted`), build (`POST .../build`), and record
   operator signoff (`POST .../signoff`; Ed25519 legacy or dual Ed25519+ML-DSA-65) before deposit staging.
4. Export reproducible RO-Crate 1.1 + W3C PROV-JSON + CRediT bundles via
   `GET /api/sessions/{sessionId}/manuscripts/{id}/export` or
   `GET /api/sessions/{sessionId}/experiment-export`.

## 10. Machine-Checked Proofs (Lean 4 Comparator)
- Only kernel-accepted Lean 4 solutions (0 `sorryAx`, signed by the pinned
  comparator key) are attested as `live_kernel_proven`. Unconfigured hosts
  refuse with `503` `comparator_unconfigured`.
