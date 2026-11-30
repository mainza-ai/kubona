---
type: concept
name: Autonomous scientific mission mode (2026-11-29)
date: 2026-11-29
updated: 2026-11-29
tags: [autonomy, mission, research, discovery, control-plane, plan, gaps]
sources: [source-architecture-paper, source-agent-protocol-landscape-2026, source-lacuna-research-map-2026]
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
| **Mathematical proof** | ~25%: signed comparator attestation, Lean sandbox on host | proof synthesis, kernel run from controller, proof-repair loop |
| **Quantum advantage** | ~10%: classical anchors, advantage-realism policy, benchmarks | advantage-boundary adapter, statistical power, explicit non-claim/blocked path |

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
   │ advantage · ML/literature│    │ risk · mandates · halt   │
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

## Implementation plan — M0…M5

### M0 — Mission contract and durable store (P0, ~1–2 weeks)

- `pkg/mission`: types, state machine, validation, JSON/SQLite store, lease.
- Goal parser: typed `success_criteria` for experiment/QEC/math/advantage.
- Refuse unknown domains and unmeasurable goals.
- Acceptance: create/list/get/pause/resume; restart preserves state; no route
  can set `completed` without an evidence ref.

### M1 — Controller loop (P0, ~2 weeks)

- Loop: observe → select action → risk/budget gate → execute → verify →
  record → replan; stop on success/block/budget/time/step cap/stagnation.
- Checkpoint every step; lease renewal; resume after restart.
- Progress metric and no-progress detector.
- Acceptance: a synthetic mission advances, checkpoints, resumes, and blocks
  with a concrete reason; no duplicate steps after restart.

### M2 — Experiment adapter (P1, ~2–3 weeks)

- Goal → hypotheses (LLM + deterministic) → shortlist → plan → approval →
  execute → claim/evidence → replan.
- Reuse the live 26/26 pipeline; add automatic plan selection and report.
- Acceptance: an H2 goal runs multiple bounded steps and produces a signed
  mission report; a failed step becomes a negative atom and changes the next plan.

### M3 — Math-proof adapter (P1, ~3–5 weeks)

- Proof synthesis in the sandbox (Lean), kernel run, proof repair loop.
- Only a kernel-checked proof marks success; comparator attestation alone is
  `not_proved`.
- Acceptance: a known theorem is proved and a false claim is refuted/blocked;
  no success from prose or a stub.

### M4 — Quantum-advantage adapter (P1, ~3–4 weeks)

- Classical anchor + advantage-boundary benchmark + statistical power.
- If the instance is outside the certifiable boundary, return `blocked` with the
  measured gap; never invent advantage.
- Acceptance: a known non-advantage case blocks honestly; a certified case
  carries backend, shots, anchors, and CIs.

### M5 — Console, oversight, long-horizon eval (P1, ~2–3 weeks)

- Mission Control surface: start/pause/resume/stop, progress, step log,
  blocker inbox, report.
- Mission benchmark (multi-step, budgeted, failure-injected).
- Acceptance: Playwright mission lifecycle; kill switch; no-progress block;
  report download; cost per mission.

## Decisions — Q-103…Q-110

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

## Verification performed

- Live API: mission routes 404; autonomy/agentic routes 200; halt cancels/pauses.
- Code audit: no mission type/store/controller; autoresearch is harness-bound;
  formal endpoint is attestation-only.
- Existing rails proven live: plan/approval/execution/claim/manuscript pipeline
  **26/26**; research kernel **54/54**; Playwright **38/38** zero skips.
- The report is a design/gap artifact; no mission code landed in this pass.

## Related

[[agentic-science-frontier-2026]] · [[autonomous-qec-discovery-and-lab-infrastructure]] ·
[[five-ring-research-loop]] · [[meta-search-and-self-evolution]] ·
[[spend-mandates-and-delegation]] · [[risks]] ·
[[kubona-platform-research-audit-2026-11-29]] ·
[[red-team-audit-2026-11-29]] · [[roadmap]] · [[questions]]
