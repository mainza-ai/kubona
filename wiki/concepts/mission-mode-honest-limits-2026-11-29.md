---
type: concept
name: Mission-mode honest limits deep dive (2026-11-29)
date: 2026-11-29
updated: 2026-11-29
tags: [autonomy, mission, limits, proof, quantum-advantage, oversight, benchmarks, plan]
sources: [source-autonomous-science-frontier-2026, source-agent-protocol-landscape-2026, source-lacuna-research-map-2026, source-lean-4-36-release-2026-11-29]
status: tracked
---

# Mission-mode honest limits deep dive (2026-11-29)

> **Scope.** The six limits named after the mission-runner MVP:
> (1) full math-proof synthesis, (2) quantum-advantage certification,
> (3) Mission Control console/API, (4) availability-aware portfolio,
> (5) oversight-capacity metrics, and (6) external REE/ASB-style benchmark gate.
> Each is separated into **external capability** and **buildable Kubona work**,
> with evidence, a gap register, and acceptance criteria.

## Executive verdict

- **Math proof:** Kubona can build the orchestration and verification rail
  (sandboxed Lean, REPL, premise retrieval, proof repair, formalization audit),
  but frontier proof *capability* is external/model-dependent. The current
  adapter can only attest a **pre-existing known challenge**; it cannot
  synthesize a proof for an arbitrary claim.
- **Quantum advantage:** Kubona can build the instance registry, statistical
  power gate, classical-challenger runner, and certificate format. It cannot
  manufacture advantage. The current fleet cannot certify an advantage claim,
  and the honest default is `blocked`.
- **Mission Control:** fully buildable. The MVP is a host CLI with local JSON;
  a server-owned mission API/store and console are missing.
- **Availability portfolio:** buildable. The runner uses a hypothesis
  tournament, but has no availability dimensions, portfolio bandit, or
  cross-mission rebalancing.
- **Oversight capacity:** buildable. Approvals exist per plan, but human
  minutes, approval load, refusal calibration, and time-horizon are not
  measured; there is no fatigue stop.
- **External benchmark gate:** buildable with public tasks, but lab-backed ASB
  campaigns need external lab services/licences. The internal 13-task benchmark
  is not an enablement gate.

## Method and evidence

- Live code/runner inspection: `platform/kubona/mission`, comparator CLI,
  autonomy/plan/job APIs, console.
- Live experiments: experiment mission completed; math and advantage missions
  blocked with exact missing-capability reasons.
- Lacuna: proof search/formalization, quantum verification, oversight,
  active selection, benchmark contamination, long-horizon execution.
- Web: AlphaProof Nexus, h1, LeanDojo, MathAtlas, ICML autoformalization audit,
  IBM verifiable advantage, classical challenge, REE/ASB/AstaBench,
  SCI-AGENT-EXAM, Temporal/LangGraph. See
  [[source-autonomous-science-frontier-2026]].

## Limit 1 — Full math-proof synthesis

### What exists

- `platform/kubona/eval/comparator_cli.py`: runs a **pre-existing** Lean
  comparator challenge in a pinned Docker image, refuses unless the kernel ran
  (`live_kernel_proven`), signs an attestation, and the API ingests it.
- `formal_verification.go`: verifies the comparator signature; no proof
  synthesis, no Lean REPL, no autoformalization.
- `qec/formal.py`: emits a positivity-only Lean stub; explicitly
  `deposit_eligible:false`.
- Mission M3 adapter: runs a comparator challenge and posts the attestation;
  otherwise `blocked`.

> ⚑ Tooling update (2026-11-29): Lean **4.36.0** bundles `lake comparator`,
> `lake check`, `leanexport`, and five independent kernels, plus the
> `lean-beam-mcp` assistant surface. This improves the verification substrate
> but **does not** provide proof synthesis: the external proof model/REPL and
> formalization audit remain the missing capability. The default rail stays
> 4.34.1 until the full corpus passes; see
> [[lean-4-36-migration-audit-2026-11-29]].

### Frontier evidence

- AlphaProof Nexus resolved 9/353 open Erdős problems and 44/492 OEIS
  conjectures by alternating LLM generation with Lean kernel verification.
- h1 shows a simple, efficient Lean REPL loop can match specialized workflows;
  it also found **misformalizations** where the Lean statement did not express
  the intended theorem.
- MathAtlas: strong autoformalization baselines reach at most **9.8%** statement
  and **16.7%** definition correctness; semantic faithfulness is the bottleneck.
- ICML 2026 audit: 4,833 flags across five Lean benchmark variants; 398
  certified as counterexamples, vacuous theorems, or unsound axioms.
- AlphaProof Code: 6.3M machine-checked proof lines, but only against
  human-approved specifications.

### Gap register

| ID | Gap | Class |
|---|---|---|
| **HL-01** | No Lean REPL/LSP service reachable by the daemon; only a host comparator CLI | Buildable |
| **HL-02** | No proof search/repair loop (generate → compiler feedback → reflection) | Buildable orchestration; capability external |
| **HL-03** | No premise retrieval (Mathlib/LeanDojo/LeanExplore) | Buildable |
| **HL-04** | No autoformalization of the user's informal claim | Buildable pipeline; model capability external |
| **HL-05** | No **formalization-faithfulness audit** separate from kernel acceptance | Buildable + benchmark |
| **HL-06** | No proof benchmark/acceptance set (miniF2F, PutnamBench, FATE-X, FormalConduits, LeanDojo) | Buildable |
| **HL-07** | No proof cost/time budget or depth-vs-breadth policy | Buildable |
| **HL-08** | No challenge registry for arbitrary user claims (only curated comparator challenges) | Buildable |

### Implementation plan — M8/M9

- **M8a Lean service (2–3 weeks):** host/CI-only sandbox with Lean 4 + Mathlib
  cache, REPL/LSP, file editing, compiler goals/errors, safe submission; daemon
  remains Dockerless and talks to the service over a narrow socket/API.
- **M8b Proof loop (3–4 weeks):** h1-style generate/edit/compile/reflect loop;
  premise retrieval; proof repair; depth/breadth budget; no `sorry`; permitted
  axioms; signed kernel attestation.
- **M8c Formalization auditor (2–3 weeks):** translate the informal claim into
  Lean, then run an independent critic against the original statement; flag
  vacuity, altered bounds, unsound axioms, and counterexamples (MathAtlas/
  ICML audit patterns); require human approval for material formalization
  choices.
- **M9 Proof benchmark (2 weeks):** a frozen set from LeanDojo/miniF2F/
  PutnamBench/FATE-X; pass@1/pass@k, cost, time, formalization-faithfulness;
  false-claim refusal. Acceptance: a known theorem is proved, a false claim is
  refused, a misformalized statement is caught, and no stub/prose counts.

**Honest boundary:** even with M8, arbitrary open-problem proof remains
model-dependent. Kubona can claim "kernel-checked proof of the stated Lean
theorem" only.

## Limit 2 — Quantum-advantage certification

### What exists

- Policy [[quantum-advantage-realism]]: never claim advantage; always backend +
  classical anchor + receipts.
- QEC/resource/benchmark primitives; no instance registry, no classical
  challenger, no statistical advantage certificate.
- Mission M4 adapter: runs only a configured classical challenger; otherwise
  `blocked`.

### Frontier evidence

- IBM/Chicago 64-qubit graph-state experiment: fidelity lower bound 0.349 at
  95% confidence; versioned instance (earlier 70-qubit version moved to
  supplement).
- A classical challenger sampled both posted instances on 8 GPUs with higher
  quality in comparable or shorter time; the structure that makes fidelity
  verifiable can make classical sampling easy.
- The claim is assumption- and version-specific; XEB/fidelity certificates
  depend on noise/postselection assumptions.
- Any advantage claim must include a classical baseline run, not just a hardware
  score.

### Gap register

| ID | Gap | Class |
|---|---|---|
| **HL-09** | No versioned advantage-instance registry (circuit, layout, backend, shots, metric, assumptions) | Buildable |
| **HL-10** | No classical challenger orchestrator/GPU budget | Buildable |
| **HL-11** | No statistical power / pre-registration / stopping rule | Buildable |
| **HL-12** | No fidelity/XEB/CI certificate schema | Buildable |
| **HL-13** | No boundary catalog (classically easy vs hard structures) | Buildable research |
| **HL-14** | No honest `blocked` certificate for classically reproducible instances | Buildable |

### Implementation plan — M10

- **M10a Instance registry + pre-registration:** immutable instance ID, circuit
  hash, backend/layout, shots, metric, assumptions, classical challenger budget.
- **M10b Classical challenger:** containerized/GPU runner; record time, energy,
  fidelity/XEB, seed; fail if no challenger ran.
- **M10c Certificate:** hardware + classical results, CIs, assumptions,
  version, and a verdict (`advantage`, `no_advantage`, `inconclusive`); only
  `advantage` completes the mission.
- **M10d Boundary catalog:** known classically easy/hard families; the mission
  cannot select an instance outside the pre-registered boundary.
- Acceptance: a synthetic classically-easy instance returns `blocked` with the
  classical win; a hardware run without classical challenger is refused; no
  claim from XEB alone.

**Honest boundary:** Kubona can certify a *specific versioned instance under
stated assumptions*. It cannot prove a general advantage, and the current
hardware may not produce one.

## Limit 3 — Mission Control console/API

### What exists

- `platform/kubona/mission`: host CLI, local JSON store, lease, controller.
- No Go mission table/API, no SSE, no console panel, no server-side mission
  list; the console cannot see host-local mission files.

### Gap register

| ID | Gap | Class |
|---|---|---|
| **HL-15** | No server-owned mission registry/API | Buildable |
| **HL-16** | No Mission Control console view (start/pause/resume/stop/progress) | Buildable |
| **HL-17** | No mission event stream/approval inbox integration | Buildable |
| **HL-18** | No durable server lease/owner (host CLI only) | Buildable |

### Implementation plan — M11

- Go `pkg/mission` + SQLite tables `missions`, `mission_steps`,
  `mission_events`, `mission_checkpoints`.
- API: `POST/GET /api/sessions/{id}/missions`, `GET/POST .../{mid}`,
  `start|pause|resume|stop|approve`, SSE event stream.
- Console: **Mission Control** tab with status, step log, budget/time, blocker
  inbox, signed report link.
- Move runner semantics to the server; CLI becomes a thin client.
- Acceptance: Playwright start→progress→pause→resume→stop→report; restart
  preserves state; two processes cannot own one mission.

## Limit 4 — Availability-aware portfolio

### What exists

- Hypothesis tournament + novelty/feasibility/falsifiability gate.
- No portfolio of competing missions/directions; no execution availability,
  cost/time/provider, or exploration/exploitation balance.
- `research.SelectExperiment` is GP-EI, not a mission portfolio.

| ID | Gap | Class |
|---|---|---|
| **HL-19** | No availability-aware, multi-objective portfolio across competing missions/directions | Buildable |

### Frontier evidence

- Autonomous Science Bench separates discovery and learning gates; success
  depends on budgeted experiment selection.
- Lacuna: active intervention/experiment selection; novelty–feasibility
  tradeoff; portfolio diversity; selection bias in active learning.
- REE/NatureBench failures are often wrong method choice/compute budget.

### Implementation plan — M12

- Availability vector per candidate: cognitive (novelty/prior work),
  execution (provider/budget/calibration/time), evidence (falsifiability),
  cost.
- Portfolio policy: multi-objective bandit / information gain with diversity
  constraints; re-rank after each measured step; report exploration share and
  collapse.
- Acceptance: a mission rebalances away from a blocked/expensive direction;
  portfolio diversity and availability are reported; no single-metric collapse
  without a stated reason.

## Limit 5 — Oversight-capacity metrics

### What exists

- Per-plan approvals, notify digest, tool approvals, halt/lock, risk classifier.
- No human-minute/approval-load metric, no refusal calibration, no time-horizon
  decay, no oversight-capacity stop.

| ID | Gap | Class |
|---|---|---|
| **HL-20** | No oversight-capacity measurement or fatigue stop | Buildable |

### Frontier evidence

- Long-horizon agents compound errors; oversight capacity must scale with
  output.
- METR/frontier risk and Blindspot separate time horizon from refusal
  calibration.
- Clinical alert-fatigue literature: too many alarms degrade response.
- AI Scientist/Into the Unknown: integrity and review quality collapse under
  volume.

### Implementation plan — M13

- Instrument: approval latency, human minutes per step/claim, approvals per
  hour, override rate, reviewer agreement, refusal/abstention calibration,
  time-horizon success decay.
- Stop conditions: oversight budget exhausted, approval load above threshold,
  reviewer disagreement above threshold, repeated integrity failures.
- Acceptance: mission report includes oversight capacity; a synthetic overload
  pauses the mission; human minutes are measured (not estimated).

## Limit 6 — External REE/ASB-style benchmark gate

### What exists

- Internal 13-task agentic benchmark; research 54/54 and pipeline 26/26.
- No REE/ASB/AstaBench/SCI-AGENT-EXAM adapter, no external leaderboard, no
  frozen external anchors.

| ID | Gap | Class |
|---|---|---|
| **HL-21** | No external benchmark adapter/versioned anchor gate | Buildable + external lab dependency for ASB |

### Frontier evidence

- REE: 86%/81% expert-beating, unsaturated, 12h budgets; physical experiments
  out of scope.
- ASB: budgeted design–build–test–learn with real lab services; dual gates.
- SCI-AGENT-EXAM: 26% >0.95; workflow stability varies.
- AIRS-Bench: 4/20 SOTA wins; NatureBench 17.8% clear improvement.
- AstaBench: 2,400+ problems, 57 agents, far from solved.

### Implementation plan — M14

- Adapter interface: task manifest, budget/time, scoring, integrity, cost.
- Start with public REE/AIRS/AstaBench subsets; ASB only if a lab service is
  available (external dependency).
- Nightly mission benchmark: start→checkpoint→resume→block→complete; failure
  injection; kill switch.
- Freeze anchors; record version/date; no leaderboard claim without a run.
- Acceptance: one external subset runs in CI/nightly; scores/cost/time reported;
  a regression blocks enablement.

## Cross-cutting decisions — Q-119…Q-126

| Q | Decision |
|---|---|
| **Q-119** | Mission state must become **server-owned**; the CLI is a client, not the source of truth. |
| **Q-120** | Lean runs in a **sandboxed host/CI service**; the daemon remains Dockerless. |
| **Q-121** | Proof success requires **kernel + formalization-faithfulness** checks. |
| **Q-122** | Advantage success requires **versioned instance + classical challenger + assumptions/CI**; otherwise `blocked`. |
| **Q-123** | Portfolio selection is **multi-objective** (availability, novelty, feasibility, cost, evidence); no single score. |
| **Q-124** | Oversight capacity is a **first-class stop condition**, measured in human minutes/approval load. |
| **Q-125** | External benchmarks are **enablement gates**, not marketing; version/date must be recorded. |
| **Q-126** | External capability gaps (proof synthesis, advantage) are reported as **blocked**, never faked. |

## Revised plan placement

- **M0–M7** (mission runner/MVP) stay as implemented/partial.
- **M8–M9** math service + proof benchmark.
- **M10** advantage certification.
- **M11** server mission API + console.
- **M12** availability portfolio.
- **M13** oversight capacity.
- **M14** external benchmark gate.

## Implementation status (2026-11-29)

| Plan | Status | Evidence |
|---|---|---|
| **M8** Lean service/proof loop/formalization auditor | **Implemented as host/CI modules** | `math_service.py`: Lean CLI runner, bounded proof loop, conservative formalization audit; refuses without Lean |
| **M9** proof benchmark | **Implemented** | `proof_benchmark.py`: kernel-success + false-proof refusal; tests |
| **M10** advantage registry/challenger/certificate | **Implemented harness** | `advantage.py`: versioned registry, classical runner, interval-separation certificate; actual advantage external |
| **M11** server mission API + console | **Implemented** | Go `/api/sessions/{id}/missions`, atomic state, Mission Control tab; live API/Playwright |
| **M12** availability portfolio | **Implemented module + selection** | `portfolio.py` multi-objective ranking/diversity; experiment adapter reranks candidates |
| **M13** oversight capacity | **Implemented measurement module** | `oversight.py` human minutes/approval rate/integrity stops; mission reports approval count, human minutes not yet instrumented |
| **M14** external benchmark gate | **Implemented gate/CLI** | `benchmark_gate.py` + `kubona mission benchmark-gate`; versioned manifest, integrity/cost/accuracy fail-closed; ASB lab service external |

## Verification performed

- Live mission experiments: experiment completed with signed report; math and
  advantage blocked with exact reasons.
- Live App/API: mission state fetched through the server API; Mission Control
  tab live; `kubona mission` tests **13**; benchmark gate passed through the
  live model; math/advantage fail-closed. Full Python **1,488 passed / 0 skips**;
  Playwright **39/39**; Go green.
- Frontier sources: h1, AlphaProof Nexus, MathAtlas, ICML autoformalization
  audit, LeanDojo, IBM verifiable advantage + classical challenge, Temporal/
  LangGraph, REE/ASB/AstaBench/SCI-AGENT-EXAM.

## Related

[[autonomous-scientific-mission-mode-2026-11-29]] ·
[[source-autonomous-science-frontier-2026]] ·
[[external-dependencies-audit-2026-11-29]] ·
[[quantum-advantage-realism]] · [[evaluation-and-benchmarks]] ·
[[risks]] · [[roadmap]] · [[questions]]
