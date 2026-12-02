---
type: concept
name: Kubona Alien Sampler (in-house, experiments/data)
date: 2026-11-29
updated: 2026-12-02
tags: [program, sampler, alien-space, experiments, ledger, ml, availability, evaluation]
sources: [source-alien-space-of-science-2026, source-lacuna-research-map-2026]
status: adopted
---

# Kubona Alien Sampler (in-house, experiments/data)

**Thesis.** Build Kubona's **own** Alien-style sampler in parallel with consuming
Lacuna's map/proposals, trained first on **Kubona's own experimental data** —
jobs, results, plans, claims, failures, QEC runs, memories, manuscripts — rather
than waiting for a literature corpus. The external map ([[lacuna]]) provides
navigation, baselines, and cross-domain seeds; the in-house sampler provides
directions grounded in what Kubona can actually run and has actually measured.

This is the **dual-track** decision: Track A = consume Lacuna; Track B = own
sampler. Neither blocks the other; they share the evaluation harness and the
hypothesis/plan rail.

> ⚑ Update (2026-12-02, Wave 6 `2d415a1e`): Both tracks now ship and are
> verified live (`$0.00` QPU spend). **Track A:** default-off read-only Lacuna
> sidecar (`KUBONA_LACUNA_ENABLED=0`, `Q-70`) with query redaction, 24h SQLite
> TTL cache, circuit breaker, quantum-domain reranker (`platform/kubona/literature/lacuna.py`),
> and 10 `literature:read` MCP tools (`platform/kubona/mcp/servers/literature.py`).
> **Track B:** per-tenant (`Q-81`) Experiment Atom extractor over jobs/QEC/claims
> (including failed/contested records) + PPMI coherence + $A_{\text{cog}}$ /
> $A_{\text{exec}}$ + $F_\beta$ triple sampler + Vendi diversity monitor +
> temporal holdout (`platform/kubona/sampler/`), wired to `POST /api/sampler/propose`
> and `ResearchMapPanel.tsx` (verified live: 19 atoms, Vendi diversity `4.41`,
> one-click Mission Draft promotion). See `docs/autonomous-missions-and-alien-sampler.md`.

## Why Kubona's own data is a legitimate corpus

Kubona's ledger is not a chat log. It records typed experiments, parameters,
results, anchors, claims, failures, and provenance. A live snapshot of the
local-private deployment (2026-11-29) contains:

| Object | Count | What it contributes |
|---|---:|---|
| Sessions / campaign states | 182 / 182 | campaign contexts |
| Jobs | **846** (798 completed, **47 failed**, 1 cancelled) | experiment atoms + outcomes + negative results |
| Job types | **23** | protocol/mechanism vocabulary (25 declared kinds) |
| Experiment plans | 52 | pre-registered intent + spec patches + risk |
| Hypotheses | 111 (55 diagnostic, 15 LLM, 41 manual; 42 shortlisted) | proposal history and tournament outcomes |
| Claim records | 288 (243 contested, 29 asserted, 16 verified) | evidence/uncertainty; contested is the norm |
| Lab claims | 23 (7 accepted, 7 contested, 2 executed, 7 superseded) | bitemporal, conditions-bound claims |
| QEC runs | 91 | authoritative QEC evidence (LER, CI, code, decoder) |
| Hindsight memories | 66 | lessons, including negative/retracted knowledge |
| Manuscripts | 149 | synthesized narratives/claims |
| Ledger events | 9,702 | hash-chained audit trail |
| Tenants | 80 with jobs / 10 with hypotheses | availability units + privacy boundary |

**Honest limit:** 846 jobs is small for a learned model. Start narrow (QEC or
VQE), use literature atoms to augment, report corpus size/uncertainty, and do
not claim a frontier sampler from a cold start.

## Representation: experiment atoms

An **experiment atom** is the smallest reusable, auditable unit of an
experiment or its result:

| Atom kind | Example | Source |
|---|---|---|
| Protocol/mechanism | “interleaved syndrome extraction”, “BP+LSD decoding”, “Givens 1-CZ ansatz” | job spec/params |
| Condition | “p=0.003, SI1000, 2 rounds”, “R=0.7414 Å, STO-3G” | job spec |
| Metric | “circuit-level LER”, “Δ vs FCI”, “approximation ratio” | result schema |
| Outcome | “LER 0.059 [0.046, 0.075]”, “Δ 41.0 mHa”, “failed: optimizer diverged” | result/claim |
| Limitation | “calibration stale”, “full-space status”, “noise model mismatch” | result/claim/manuscript |
| Intervention | `spec_patch` from a plan | plan |

Atoms are **not claims**: a claim is a result assertion with conditions and
evidence; an atom is a reusable mechanism/condition/limitation. Keep the type
distinction ([[concept-atoms-and-direction-clustering]]).

**Atomization pipeline (MVP):** extract from `jobs.params_json`/`result_json`,
`experiment_plans.spec_json`/`result_json`/`spec_basis_json`,
`lab_claims` (subject/predicate/conditions), `claim_records` (statement),
`hindsight_memories` (lessons), and manuscript sections; canonicalize with a
closed vocabulary per domain; assign atom IDs with provenance to the job/plan/
claim/run; store negative outcomes as first-class atoms.

## Coherence and availability

- **Coherence (experiment):** does a combination of atoms form a plausible,
  runnable experiment? Start with co-occurrence/association statistics over
  campaigns and plans (PPMI/conditional probability), then a small
  autoregressive or set model over atom tokens. Train on *completed and failed*
  experiments; failures inform plausibility boundaries.
- **Cognitive availability (lab/agent):** which labs/agents are positioned to
  propose the combination? Build repertoires from each tenant's jobs, plans,
  claims, and hypotheses; score candidate atom sets against repertoires
  (dual-encoder or similarity over atom sets, median top-m labs). This is a
  **lab-relative** availability, not a global one.
- **Execution availability:** can the lab actually run it? Use Kubona's provider
  registry, price/rate card, calibration snapshots, budget ceilings, and job
  history to score required backends/budgets/shots. This is the axis no external
  map has ([[availability-adjusted-discovery-value]]).
- **Unavailability** = low cognitive + low execution availability. A direction
  that is cognitively rare but execution-cheap is the **actionable alien** region.

**Privacy:** cross-tenant aggregation is not automatic. The sampler must run
per-lab by default; cross-lab learning needs explicit tenant grants or a
documented aggregation boundary (Q-81). Never leak another lab's unpublished
results into proposals or scores.

## Sampling and integration

1. Generate candidate atom sets (bounded, e.g., 3–5 atoms) from the domain
   vocabulary; rank by \(F_\beta=(1-\beta)z_C+\beta z_U\) plus feasibility.
2. Decode the selected set into a **falsifiable hypothesis** (statement,
   rationale, falsifier) and a **typed plan spec patch**; attach atom IDs,
   coherence, cognitive/execution availability, and source trail.
3. Route through Kubona's existing rail: `hypotheses` (`source="alien"`),
   tournament, plan, risk classifier, budget/approval, ledger.
4. **Tractability critique before compute**: compute estimate, data
   availability, known hardness, calibration freshness, expected information
   gain. Reject infeasible proposals before spending.
5. **Diversity pressure + collapse monitor** in loops: track Vendi/effective
   atoms, repeated pairs, near-duplicates, motif concentration, and
   availability distribution; halt or re-seed when the loop collapses.

## Evaluation (Kubona-native + external baseline)

| Axis | How |
|---|---|
| Coherence | blind review + measured run success (does the experiment run and produce a valid result?) |
| Availability | lab-relative repertoire score + execution-feasibility score |
| Diversity | Vendi/effective atoms, repeated pairs, near-duplicate rate, triple overlap |
| Quality | human/LLM blind rating calibrated against experts; downstream run outcome |
| Temporal | train on pre-cutoff campaigns, predict held-out campaign topics/plans (recovery vs chance) |
| Cost | compute/$ per proposal, human minutes, run cost |
| Grounding | every atom → job/plan/claim/run source trail |
| Baseline | Lacuna-derived proposals and frontier LLM proposals on the same rubric |

## Dual-track relationship to Lacuna

| | Track A: Lacuna | Track B: Kubona sampler |
|---|---|---|
| Corpus | ML-first map with **318 quantum directions**, papers/concepts/proposals | Kubona ledger: 846 jobs, 23 kinds, 111 hypotheses, 91 QEC runs, claims |
| Strength | breadth, papers, directions, source trails | measured, runnable, lab-specific, negative results, execution feasibility |
| Weakness | uneven precision/entity resolution; ML-calibrated coherence; no execution data | small corpus; selection bias; tenant privacy |
| Role | navigation, seeds, external baseline, cross-domain ideas | frontier directions grounded in what Kubona can run |
| Cadence | consume now (L1) | MVP in parallel (L3a), scale later (L3b) |

The two tracks share: atom schema, source-trail receipts, evaluation harness,
hypothesis/plan rail, and the availability-adjusted discovery score. A Lacuna
direction can seed a Kubona atom set; a Kubona result can be a new atom in the
map.

## MVP slice (start now, after L0)

- Pick **one domain** (QEC is recommended: 91 runs, 23 lab claims, rich job
  results; VQE is the alternative).
- Atomize that domain's jobs/plans/claims/memories; build the provenance table.
- Coherence baseline: co-occurrence over 91 QEC runs + 111 hypotheses.
- Availability: lab repertoires + execution feasibility from provider/budget.
- Sampler: enumerate/rank 3-atom combinations; decode 10 proposals; route 3 to
  plans; measure whether they run and what they cost.
- Report diversity, source completeness, and human review; compare to 10 Lacuna
  proposals on the same rubric.
- **Do not** train a large model until the atom schema and evaluation are stable.

## Risks

- **Small-corpus overfit**: 846 jobs is not 16k papers; use holdout/uncertainty.
- **Selection bias**: completed jobs overrepresent what worked; failed jobs and
  retracted claims must be atoms.
- **Privacy**: per-lab default; grants for cross-lab.
- **Reward hacking**: samplers optimize a score; keep human/ledger gates.
- **False coherence**: co-occurrence is not causality; label it.
- **Execution gap**: a coherent proposal may be infeasible; tractability
  critique is mandatory.
- **Dual-use**: low availability ≠ safe (Q-76).

## Status

`candidate`. The dual-track decision is recommended by
[[lacuna-alien-space-integration-audit-2026-11-29]]; Q-72/Q-80/Q-81 gate the
MVP. The quantum-specific instantiation is [[quantum-alien-space]].

## Related

[[alien-space-of-science]] · [[concept-atoms-and-direction-clustering]] ·
[[availability-adjusted-discovery-value]] · [[quantum-alien-space]] ·
[[kubona-ml-self-reliance-audit-2026-11-29]] · [[local-ai-self-reliance]] ·
[[lacuna]] · [[source-alien-space-of-science-2026]] ·
[[lacuna-alien-space-integration-audit-2026-11-29]]
