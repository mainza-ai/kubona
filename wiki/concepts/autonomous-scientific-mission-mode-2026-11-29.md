---
type: concept
name: Autonomous scientific mission mode (2026-11-29)
date: 2026-11-29
updated: 2026-12-17
tags: [autonomy, mission, research, discovery, control-plane, plan, gaps]
sources: [source-architecture-paper, source-agent-protocol-landscape-2026, source-lacuna-research-map-2026, source-autonomous-science-frontier-2026]
status: tracked
---

# Autonomous scientific mission mode (2026-11-29)

> **Question.** Can a scientist type a goal — “prove this claim”, “achieve quantum
> advantage on this algorithm”, “run this experiment until it works” — enable
> full autonomy, and leave Kubona running until the goal is achieved or honestly
> blocked?
>
> **Answer.** Not as one product mode today. Kubona has unusually strong
> **bounded autonomy rails** (stage modes, agentic switch, halt/rollback, plans,
> jobs, claims, manuscripts, autoresearch loops), but no durable **mission**
> object and no continuous controller that spans hypothesize → plan → execute →
> verify → report for an arbitrary scientific goal. This page records the gap,
> the target mission control plane, and the implementation plan.
>
> ⚑ Update (2026-12-02, Wave 5 `d82bc4b1`): The server-owned Autonomous Mission
> Control Plane shipped on Ledger **Schema 23** at that time (`missions`, `mission_steps`,
> `mission_events`, `mission_checkpoints` in `platform/core/pkg/ledger/missions.go`).
> `platform/core/pkg/api/missions.go` implements SQLite lease acquisition,
> canonical domains (`experiment|qec|math|advantage|ml`; current ledger schema **36** as of 2026-12-17), mandatory
> `novelty_class`, fail-closed dual-use screening, ESTRA workspace checkpointing
> & re-anchoring, Fold/Unfold step cards, Blame-Before-Repair verdicts, real
> measured `human_minutes` + oversight fatigue auto-pause, and full
> `/start|pause|resume|stop|approve|step|checkpoint|events|report` routes,
> wired into `MissionControlPanel.tsx` and verified live at `$0.00` QPU spend.
> See `docs/autonomous-missions-and-alien-sampler.md`.

## Evidence

| Probe / code fact | Result |
|---|---|
| `GET /api/sessions/{id}/mission` and `/missions` | **404** — no mission surface |
| `GET /api/missions` | **404** — no global mission surface |
| `GET /api/sessions/{id}/autonomy` | 200 — per-stage modes + act budget + operator lock |
| `GET /api/sessions/{id}/agentic` | 200 — session master switch |
| `POST /api/sessions/{id}/autonomy/halt` | pauses loops, cancels live jobs, locks agentic mode |
| Autoresearch | harness-specific keep/discard loop (ansatz/circuit/code), max iterations, budget, stagnation |
| Plans | typed observable/acceptance/stop-rule, approval gate, execution, acceptance |
| Hypotheses | LLM + deterministic candidates, tournament, novelty, gate, shortlist |
| Claims / manuscripts | signed evidence, review, signoff, deposit, RO-Crate/PROV |
| Formal verification | signed **attestation** ingestion only; no proof synthesis and no kernel run in the daemon |
| Full pipeline (live) | 26/26: job → campaign → LLM hypotheses → plan → approval → execution → claim → manuscript → deposit |
| Research kernel (live) | 54/54; hybrid NVIDIA primary + local fallback |

The 404s are not a wiring bug: `grep` finds no `mission` package, route, table,
or controller. The existing “agentic” switch gates bounded actions; it does not
own a goal.

## What the 2026 frontier actually demonstrates

Full evidence: [[source-autonomous-science-frontier-2026]].

- **Iterative research agents are real but far from saturated.** REE (100 open
  problems, 12 h budgets) has frontier agents beating expert baselines on
  **86%/81%**, but no run reaches the ceiling and winning methods mostly
  **tailor/combine established methods**. SCI-AGENT-EXAM's best agent scores
  80.9 with only **26%** of runs above 0.95. AIRS-Bench wins 4/20; NatureBench
  clearly beats SOTA on **17.8%**.
- **Budgeted discovery needs two gates.** Autonomous Science Bench separates
  **discovery** (did the agent measure promising designs?) from **learning**
  (does its model rank held-out designs?); best success is 72%, hardest
  campaign 5/30. Overall success alone hides the failure mode.
- **Integrity is the dominant failure.** Into the Unknown: **0/135** follow-ups
  met all scientist conditions and **114 failed integrity** (claimed work not
  done, numbers contradicting evidence). A mission must verify that claimed
  actions/results exist before any success verdict.
- **Proof agents work when the loop is formal and the interface is efficient.**
  AlphaProof Nexus resolved 9/353 open Erdős problems + 44/492 OEIS
  conjectures; h1 shows a simple Lean REPL loop can match specialized workflows,
  and found **misformalizations** where the Lean statement did not express the
  intended theorem. Kernel acceptance is necessary, not sufficient.
- **Advantage claims are boundary/assumption/version-specific.** IBM's 64-qubit
  graph-state experiment has a 95% fidelity lower bound 0.349; a classical
  challenger sampled both posted instances better/faster, because verification
  structure can make sampling easy. An advantage mission needs a **classical
  challenger** and an explicit instance version/assumptions.
- **Lab novelty is a definition problem.** A-Lab's correction confirmed 36/40
  compounds but clarified "new" meant new to the platform database. Mission
  reports must state the novelty class and verification budget.
- **Long-horizon safety is its own axis.** Compounding error, oversight
  capacity, refusal calibration, and time horizon all need measurement; a
  per-step approval rail does not scale to a multi-day mission.

## What exists (and is genuinely useful)

| Rail | Capability | Limit for a mission |
|---|---|---|
| Session autonomy | suggest / approve / act / notify per stage; max act budget; operator halt/lock | governs one action/plan, not a goal |
| Agentic switch | session master switch; pause loops; manual rail stays open | no objective, no continuation policy |
| Autoresearch | mutate → measure → keep/discard, Pareto, watchdog, steer, budget | optimizes a fixed harness artifact, not an arbitrary scientific goal |
| Meta-search | revises search strategy after stagnation | same bounded harness scope |
| Plans | typed spec, acceptance metric, stop rule, approval, execution | human/agent must choose and approve each plan |
| Hypotheses | generate/rank/gate/shortlist | no automatic “what next” loop after a plan result |
| Claims/manuscripts | measured evidence, review, signoff, deposit | per job/session, not mission-level synthesis |
| Lab/Blackboard | leased tasks, coordinator cycles, digest | lab operations, not goal pursuit |
| Notifications/approvals | inbox, notify mode, tool approvals, receipts | no mission blocker/escalation object |
| Cost/mandates | tenant/session ceilings, spend mandates, receipts | no mission-scoped budget/time/step envelope |
| Research kernel | conformal, judge, selection, process, negative results, causal, etc. | primitives, not a controller |

## Gap register — AS-01…AS-20

| ID | Severity | Gap | Consequence |
|---|---|---|---|
| **AS-01** | P0 | No durable **Mission** entity (goal, domain, success criteria, constraints, owner) | A goal cannot survive a restart, be paused, audited, or handed off |
| **AS-02** | P0 | No continuous controller spanning hypothesize → plan → execute → verify → replan | “Autonomy” is a set of switches; a human still drives the loop |
| **AS-03** | P0 | No goal-contract parser/validator (measurable success, stop rule, evidence class) | “Prove X” can degrade into prose or an unrelated job |
| **AS-04** | P0 | No mission-scoped budget/time/step caps | Unbounded spend or infinite loops are one bug away |
| **AS-05** | P0 | No mission checkpoint/resume with ownership lease | Daemon restart loses progress; two processes could duplicate work |
| **AS-06** | P0 | Math-proof domain has **attestation only**, no proof synthesis or Lean run from the daemon | “Prove a formula” cannot be honestly automated yet |
| **AS-07** | P0 | Quantum-advantage domain has no boundary benchmark or advantage certifier; policy forbids unanchored claims | “Achieve quantum advantage” must currently return **blocked/not supported**, not a fake win |
| **AS-08** | P1 | Experiment domain has no mission adapter from goal → hypothesis → plan → claim → report | Each stage works, but no one owns the sequence |
| **AS-09** | P1 | No mission-level progress/stagnation metric | A stuck mission looks identical to a slow one |
| **AS-10** | P1 | No blocker/escalation object with a concrete human decision | Approvals exist per plan, not “mission needs you because…” |
| **AS-11** | P1 | No mission report/manuscript aggregator | Evidence stays per job/claim; no final synthesis package |
| **AS-12** | P1 | Risk and dual-use screening are per-plan, not mission-level | A portfolio can drift into a prohibited area one allowed step at a time |
| **AS-13** | P1 | No portfolio/availability-aware selection in the loop | The controller would chase whatever is next, not the best information gain |
| **AS-14** | P1 | No mission console (start/pause/resume/stop/progress/decisions) | The user cannot see or steer a long-running goal |
| **AS-15** | P1 | No long-horizon autonomy benchmark | “It works” is a one-shot pipeline, not a mission |
| **AS-16** | P1 | No mission-scoped cost accounting / claim economics | Cannot answer “what did this discovery cost?” |
| **AS-17** | P2 | No mission-level literature refresh / availability re-plan | Stale map can dominate a long mission |
| **AS-18** | P2 | No handoff/CRediT attribution for a mission | Multi-day work has no clean provenance narrative |
| **AS-19** | P2 | No automatic archival/refusal report when blocked | The honest-blocked outcome is not a first-class deliverable |
| **AS-20** | P2 | No mission adapter for QEC/lab operations/publication | “Entire suite” is not yet one orchestrated surface |

## Domain readiness

| Goal class | Ready today | Missing for full autonomy |
|---|---|---|
| **Experiment / measured science** | ~75%: plans, approval, jobs, claims, manuscripts, signed exports | mission controller, goal contract, automatic replan, report |
| **QEC discovery** | ~70%: QEC runs, decoder/resource kernel, claims, studio | mission adapter, stop/progress policy, long-horizon eval |
| **ML/AI research** | ~55%: hypotheses, evals, local/cloud inference, benchmark | mission planner, dataset/eval lifecycle, compute envelope |
| **Mathematical proof** | ~30%: signed comparator attestation, Lean sandbox on host | proof synthesis, formalization auditor, kernel run from controller, proof-repair loop |
| **Quantum advantage** | ~5%: classical anchors, advantage-realism policy, benchmarks | classical challenger, versioned instance, assumption/boundary certificate, explicit blocked path |

## Target architecture

```
┌──────────────────────────────────────────────────────────────┐
│ Mission Control Plane (server-owned)                         │
│ goal contract · state machine · scheduler · budget/time caps │
│ checkpoint/lease · blocker/escalation · report               │
└───────────────┬──────────────────────────────┬───────────────┘
                │                              │
   ┌────────────▼────────────┐     ┌───────────▼──────────────┐
   │ Domain adapters         │     │ Evidence / safety        │
   │ experiment · QEC · math │     │ plans · jobs · claims    │
   │ advantage · ML/literature│    │ integrity · formalization│
   │                          │     │ oversight · mandates/halt│
   └────────────┬────────────┘     └───────────┬──────────────┘
                │                              │
   ┌────────────▼──────────────────────────────▼──────────────┐
   │ Existing Kubona rails: ledger, jobs, plans, hypotheses,   │
   │ tribunal, lab tasks, research kernel, console, notifications│
   └───────────────────────────────────────────────────────────┘
```

### Mission state machine

`draft → validating → running → waiting_approval → paused → blocked → completed | failed | aborted`

Every transition is a ledger event. Only `completed` requires an evidence bundle
that satisfies the goal contract; `blocked` requires a concrete human decision.

### Mission object

```json
{
  "mission_id": "mis_...",
  "session_id": "ses_...",
  "objective": "Prove ... / achieve ... / run ...",
  "domain": "experiment|qec|math|advantage|ml",
  "success_criteria": {"kind": "claim_verified|proof_checked|metric_threshold", "value": "..."},
  "constraints": {"budget_usd": 50, "deadline": "...", "max_steps": 20, "max_wall_seconds": 86400},
  "policy": {"risk": "auto|approve_high", "human_gate": "high_risk|all_spend"},
  "state": "running",
  "steps": [],
  "checkpoints": [],
  "evidence_refs": [],
  "blocker": null,
  "report_ref": null
}
```

### API contract

- `POST /api/sessions/{id}/missions` — create/validate a mission contract
- `GET /api/sessions/{id}/missions` / `GET .../{mid}` — list/detail
- `POST .../{mid}/start|pause|resume|stop` — operator/session-gated transitions
- `GET .../{mid}/events|report` — audit and final evidence bundle
- `POST .../{mid}/approve` — only for `waiting_approval` blockers
- Mission tools exposed to the agent only while `agentic_enabled` and unlocked.

## Safety invariants

1. **No success without evidence.** Completion requires the declared evidence
   class (claim verified, proof kernel-checked, metric above anchor, etc.).
2. **No advantage claim without classical anchor + boundary benchmark.** Otherwise
   the mission returns `blocked`, not “achieved”.
3. **No spend without a mandate/ceiling.** Mission budget is a hard envelope,
   subdivided into step budgets; overshoot pauses.
4. **High risk always needs a human.** Mission policy cannot override the
   per-plan risk gate.
5. **Operator halt is absolute.** It pauses the mission, cancels live jobs, and
   locks restart until an operator clears it.
6. **Bounded autonomy.** “Until achieved” means until evidence, budget, deadline,
   step cap, or a concrete blocker — never an unbounded daemon.
7. **One owner.** A mission lease prevents two processes from running it.
8. **Honest blocked report.** A blocked mission produces a signed report naming
   the exact missing capability/decision.
9. **Integrity before success.** Every claimed action/result must resolve to a
   recorded job/claim/proof/artifact; unbacked claims fail the mission.
10. **Formalization faithfulness.** A Lean-kernel proof must also pass a
    formalization audit against the intended statement.
11. **Classical challenger for advantage.** No advantage verdict without a
    versioned instance, assumptions, statistical power, and a classical run.
12. **Novelty class and verification budget.** Lab/report claims must state
    whether “new” means new-to-science or new-to-platform, and what verification
    budget was spent.
13. **Oversight capacity.** A mission must report human minutes and approval
    load per step/claim; review fatigue is a stop condition.

## Implementation plan — M0…M7

### M0 — Mission contract, integrity schema, durable store (P0, ~2 weeks)

- `pkg/mission`: goal contract, domain, `success_criteria` (claim verified /
  proof kernel-checked / metric threshold / design+learning gates), constraints,
  policy, owner, state machine, JSON/SQLite store, lease.
- **Integrity schema:** every claimed action/result must point to a recorded
  job/claim/proof/artifact; a completion claim with an unbacked statement is
  refused (Into the Unknown lesson).
- Refuse unknown domains, unmeasurable goals, and missing evidence class.
- Acceptance: restart-safe create/list/get/pause/resume; no route can set
  `completed` without an evidence ref; a forged completion is rejected.

### M1 — Controller loop and bounded “until achieved” (P0, ~2 weeks)

- Loop: observe → select action → risk/budget gate → execute → verify →
  record → replan; stop on success/block/budget/deadline/step cap/stagnation.
- Checkpoint every step, mission lease, resume after restart, no duplicate steps.
- **Depth vs breadth:** explicit per-attempt and per-portfolio budget; the
  controller can choose one long attempt or several short ones (h1 lesson).
- Progress metric, compounding-error detector, no-progress blocker.
- Acceptance: a synthetic mission advances, checkpoints, resumes, blocks with a
  concrete reason, and never duplicates a step after restart.

### M2 — Experiment adapter with dual gates (P1, ~2–3 weeks)

- Goal → hypotheses (LLM + deterministic) → shortlist → plan → approval →
  execute → claim/evidence → replan.
- Reuse the live 26/26 pipeline; add autonomous plan selection.
- **Dual gates:** discovery (measured candidate quality) and learning
  (held-out ranking/prediction) are reported separately, as in Autonomous
  Science Bench.
- Negative results are first-class atoms and change the next plan.
- Acceptance: an H2 goal runs multiple bounded steps; discovery and learning
  gates are measured; a failed step changes the next plan; signed mission report.

### M3 — Math-proof adapter with formalization audit (P1, ~4–6 weeks)

- Efficient Lean REPL/LSP interface; generation → kernel → feedback → repair.
- **Formalization auditor** that checks the Lean statement against the intended
  claim, with a human-readable specification; kernel acceptance alone is not
  proof of the intended theorem.
- Counterexample-guided repair; depth/breadth budget; no `sorry`; permitted
  axioms only.
- Acceptance: a known theorem is kernel-proved; a false/misformalized claim is
  refuted or blocked; a proof cannot succeed on a stub or prose.

### M4 — Quantum-advantage adapter with classical challenger (P1, ~3–4 weeks)

- Versioned instance: backend, layout, circuit, shots, pre-registered metric,
  assumptions, **classical challenger** run, boundary/statistical power.
- If the instance is classically reproducible or outside the boundary, return
  `blocked` with the measured gap; never claim advantage from hardware alone.
- Acceptance: a known classically-easy instance blocks honestly; a certified
  case carries fidelity/XEB/CI, classical challenge, and versioned assumptions.

### M5 — Hypothesis tournament and availability-aware portfolio (P1, ~2 weeks)

- Generate/reflection/ranking/evolution/proximity/meta-review agents, with a
  tournament and explicit budget; human oversight for high stakes.
- Availability-adjusted discovery value and novelty–feasibility–falsifiability
  gate; no self-graded novelty.
- Acceptance: a mission re-ranks its portfolio from measured results and
  documents diversity/availability; no collapse to one idea without evidence.

### M6 — Safety, oversight, and long-horizon evaluation (P0, ~3 weeks)

- Mission-level risk/dual-use screen; human approval for high risk; halt.
- Oversight-capacity metric (human minutes per mission step/claim), refusal
  calibration, time-horizon decay, compounding-error telemetry.
- External benchmark gate: a bounded REE/ASB/SCI-AGENT-EXAM-style task set
  must be run before enablement; include failure injection and restart drills.
- Acceptance: kill switch works mid-step; no-progress and over-budget block;
  oversight capacity is reported; benchmark pass/fail is published.

### M7 — Mission Control console and signed report (P1, ~2 weeks)

- Start/pause/resume/stop, progress, step log, blocker inbox, budget/time,
  evidence graph, final signed report (success or blocked).
- **Novelty class** (new-to-science vs new-to-platform) and verification budget
  are mandatory fields for lab results.
- Acceptance: Playwright mission lifecycle; report download; blocked report
  names the exact missing capability/decision; cost per mission.

## Decisions — Q-103…Q-118

| Q | Decision |
|---|---|
| **Q-103** | A mission is a **first-class durable server object**, not a chat loop. |
| **Q-104** | “Until achieved” is **bounded autonomy**: success evidence, budget, deadline, step cap, or honest blocker. |
| **Q-105** | High-risk plans and budget/risk gates remain **human-approved** in every mission mode. |
| **Q-106** | Math success requires **kernel-checked proof**; signed comparator attestation alone is not proof. |
| **Q-107** | Quantum-advantage missions require a **classical anchor + boundary benchmark**; otherwise `blocked`. |
| **Q-108** | Mission completion requires a **signed evidence bundle**; prose synthesis is never success. |
| **Q-109** | Mission control is **server-owned**; the console only controls and observes it. |
| **Q-110** | Enablement is gated on a **long-horizon mission benchmark** and a live kill-switch test. |
| **Q-111** | Adopt **external iterative-research benchmarks** (REE/ASB/SCI-AGENT-EXAM/AIRS-style) as enablement gates, not only internal tasks. |
| **Q-112** | Require an **integrity gate**: every claimed action/result resolves to recorded evidence; unbacked claims fail. |
| **Q-113** | Math missions require a **formalization auditor** in addition to Lean kernel acceptance. |
| **Q-114** | Advantage missions require a **classical challenger**, versioned instance, assumptions and statistical power. |
| **Q-115** | Lab/report claims must state **novelty class** (new-to-science vs new-to-platform) and verification budget. |
| **Q-116** | Mission safety reports **oversight capacity** (human minutes/approval load) and time-horizon/refusal calibration. |
| **Q-117** | Use a **multi-agent hypothesis tournament** (generate/reflect/rank/evolve/proximity/meta-review) with bounded budget. |
| **Q-118** | Make **depth-vs-breadth budget allocation** a controller decision with an explicit, measured trade-off. |

## Implementation status (2026-11-29)

A working mission runner landed in `platform/kubona/mission` with CLI
`kubona mission` / `python -m kubona.mission`.

| Plan | Status | Evidence |
|---|---|---|
| **M0** contract/store/lease | **Implemented** | `models.py`, `store.py`; validation, atomic JSON, lease, mission ID guard |
| **M1** controller/checkpoint/caps | **Implemented** | `controller.py`; budget/time/step/no-progress stops, checkpoint/resume, one-owner lease |
| **M2** experiment adapter | **Implemented** | live mission → LLM hypotheses → tournament → shortlist → plan → act-mode risk gate → job → claim; completed |
| **M3** math adapter | **Fail-closed implemented** | runs a pre-existing Lean comparator challenge and posts the signed attestation; refuses synthesis when no comparator key/toolchain exists |
| **M4** advantage adapter | **Fail-closed implemented** | runs a configured classical challenger only; otherwise returns `blocked` rather than claiming advantage |
| **M5** tournament/portfolio | **Partially implemented** | live hypothesis tournament + novelty/feasibility gate used for selection; availability portfolio is next |
| **M6** safety/oversight | **Partially implemented** | risk gate, budget/deadline/step/no-progress stops; oversight-capacity metrics and external benchmark gate remain |
| **M7** console/report | **CLI implemented** | JSON/markdown mission state + Ed25519-signed report; Mission Control console remains |

**Live evidence:** experiment mission completed one plan/job/claim step with a
signed report; math mission blocked with “proof synthesis/attestation is
unavailable”; advantage mission blocked with “no advantage certifier/classical
challenger is configured.”

**Red-team fixes in the runner:** mission-ID path traversal guard, no
auto-approval of plans (act-mode risk gate governs; high risk returns
`waiting_approval`), no `shell=True` for the challenger, and signed-report
verification.

## Verification performed

- Live API: mission routes 404; autonomy/agentic routes 200; halt cancels/pauses.
- Code audit: no mission type/store/controller; autoresearch is harness-bound;
  formal endpoint is attestation-only.
- Existing rails proven live: plan/approval/execution/claim/manuscript pipeline
  **26/26**; research kernel **54/54**; Playwright **38/38** zero skips.
- Frontier evidence: REE 86%/81% expert-beating but unsaturated; ASB dual gates
  72%/5-of-30; Into the Unknown 0/135 + 114 integrity failures; AlphaProof Nexus
  9/353 + 44/492; h1 misformalizations; IBM advantage 0.349 with classical
  challenge; A-Lab 36/40 with novelty-definition correction.
- Working runner: `kubona.mission` **7 unit tests** green; live experiment
  mission completed with a signed report; math/advantage missions blocked
  honestly.
- Full red-team matrix: **Python 1,482 passed / 0 skips** (sandbox enabled),
  **Playwright 38/38**, full Go green.
- Remaining: Mission Control console, availability portfolio, oversight-capacity
  metrics, external benchmark gate, and real proof/advantage adapters.

## Related

[[agentic-science-frontier-2026]] · [[autonomous-qec-discovery-and-lab-infrastructure]] ·
[[five-ring-research-loop]] · [[meta-search-and-self-evolution]] ·
[[spend-mandates-and-delegation]] · [[risks]] ·
[[kubona-platform-research-audit-2026-11-29]] ·
[[red-team-audit-2026-11-29]] · [[source-autonomous-science-frontier-2026]] ·
[[roadmap]] · [[questions]]
