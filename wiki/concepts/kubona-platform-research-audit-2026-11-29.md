---
type: concept
name: Kubona platform research audit (Lacuna-informed, 2026-11-29)
date: 2026-11-29
updated: 2026-11-29
tags: [audit, research, lacuna, quantum, ml, ai, platform, gaps, plan]
sources: [source-lacuna-research-map-2026, source-lacuna-research-mcp-2026, source-alien-space-of-science-2026, source-local-ai-stack-2026, source-architecture-paper]
status: tracked
---

# Kubona platform research audit (Lacuna-informed, 2026-11-29)

> **What this page is.** A platform-wide audit read through the current research
> frontier. It takes the measured Kubona system — ledger, jobs, quantum rails,
> QEC, discovery campaigns, autoresearch, tribunal, memory, publication,
> governance, console — and crosses it with what Lacuna's quantum/ML/AI map says
> the frontier is learning. The output is a ranked register (**PRA-01…PRA-24**),
> the missing **loops and hooks**, and a phased implementation plan with
> acceptance criteria. It is a design/research artifact; no product code changed
> in this pass beyond the model default already recorded elsewhere.

## Verdict

Kubona is unusually strong at **execution honesty**: measured jobs, exact
anchors, signed receipts, spend mandates, ledger provenance, tenant isolation,
and a working local model. It is still weak at **scientific inference and
self-correction**: calibrated uncertainty, causal attribution, experiment
selection, negative-result learning, judge calibration, artefact reproduction,
and long-horizon agent reliability. The frontier's bottleneck is no longer
"generate more ideas" — it is **ideation-execution alignment, evaluation
validity, and evidence that survives reproduction**.

The highest-value next move is therefore not another surface or another tool
family. It is an **evidence layer** that turns the existing measured execution
into calibrated, reproducible, causally attributed research.

- **Strong today:** 208 OpenAPI paths / 245 operations, 48 Go packages, 1,241
  Go tests, 212 Python test files, 168 console test files / 900 cases, 7 MCP
  servers / 54 tools, ledger schema 22, 846 jobs (798 completed / 47 failed),
  288 claim records, 111 hypotheses, 52 plans, 91 QEC runs, 149 manuscripts,
  9,702 events.
- **Live inference:** **hybrid** — NVIDIA `nemotron-3.5-super-vl-120b-a12b`
  primary for all nine roles (explicit cloud opt-in), oMLX
  `Inkling-2-Mini-MLX-8bit` as the per-role local fallback; local Ollama
  `nomic-embed-text-v2-moe` serves **768-d** embeddings. Cloud and local tests
  both pass; local remains $0.
- **Weakest research layer:** no conformal/calibrated intervals on predictions
  or resource estimates; no Bayesian/active experiment selection; no causal
  experiment graph; no negative-result atom registry; no process-level
  evaluation; no decoder-latency lab; no end-to-end logical-resource estimator;
  no MLIP/GNN surrogate rail; no digital twin; no artefact-reproduction runner;
  judge and long-context behaviour are not measured.

## Hybrid inference posture (2026-11-29)

The operator chose the split the stack was designed for: **cloud NVIDIA for
high-throughput reasoning, local for ML/embeddings/offline**. `KUBONA_LLM_CLOUD=1`
plus the NVIDIA key makes cloud the default; every role carries an oMLX
`Inkling-2-Mini-MLX-8bit` fallback; local Ollama `nomic-embed-text-v2-moe`
serves 768-d embeddings. This is not "cloud everywhere": the local-only
profile remains the air-gap/offline mode, and local ML features keep running
when the reasoning model is cloud.

## Evidence base

- **Lacuna:** 58 targeted searches (46 research directions, 12 generated
  hypotheses), 32 direction contexts, 12 hypothesis contexts, with canonical
  Lacuna URLs cited below. The map is live and read-only; this audit uses it as
  a research index, not as a source of truth about Kubona.
- **Platform:** OpenAPI inventory (208 paths / 245 operations), `platform/core`
  package inventory (48 packages), bridge/MCP/console directory inventory, and
  targeted code probes. Excluding vendored `.venv`/`node_modules`, the probes
  confirm **no Kubona-owned** conformal, causal, active-learning, reward-model,
  contamination, digital-twin, GNN/MLIP, or test-time-compute code.
  `optuna`/`skopt` appear only as transitive dependency code inside `.venv`
  (via `cotengra`); no platform path wires them into experiment selection.
- **Live runtime:** `/api/llm/settings`, `/api/llm/test`, `/api/llm/discover`,
  and the local `:8787` model catalogue.
- **Existing registers:** [[core-scientific-capability-gaps]],
  [[implementation-gaps]], [[agentic-science-frontier-2026]],
  [[kubona-alien-sampler]], [[ml-capability-map]],
  [[evaluation-and-benchmarks]], [[five-ring-research-loop]].

## What the research frontier is saying

| Cluster | Frontier claim that matters to Kubona | Lacuna anchor |
|---|---|---|
| **Discovery loops** | The execution gap, not idea generation, is the bottleneck; closed loops must model feasibility, cost, and physical realisation | [Closed Loop Autonomous Scientific Discovery](https://lacuna.tiptreesystems.com/direction/closed-loop-autonomous-scientific-discovery-5535), [Novelty–Feasibility Tradeoff](https://lacuna.tiptreesystems.com/direction/the-novelty-feasibility-tradeoff-in-automated-scientific-discovery-3241) |
| **Hypothesis generation** | LLM ideation is abundant; falsifiability, prior-work grounding, and post-execution value collapse are the differentiators | [Autonomous Scientific Hypothesis Generation](https://lacuna.tiptreesystems.com/direction/autonomous-scientific-hypothesis-generation-using-large-language-models-11472) |
| **Evaluation validity** | Outcome-only scores hide invalid reasoning; judge bias and contamination are systematic, not noise | [Systematic Biases in LLM Evaluators](https://lacuna.tiptreesystems.com/direction/systematic-biases-in-large-language-model-evaluators-23894), [Process-Oriented Evaluation](https://lacuna.tiptreesystems.com/direction/process-oriented-evaluation-of-language-model-reasoning-25935), [Dynamic Benchmark Generation](https://lacuna.tiptreesystems.com/direction/dynamic-benchmark-generation-for-contamination-resistant-evaluation-19010) |
| **Uncertainty** | Calibrated, distribution-free intervals are the defensible way to expose model/resource uncertainty | [Conformal Prediction](https://lacuna.tiptreesystems.com/direction/conformal-prediction-for-rigorous-uncertainty-quantification-21308), [LLM Uncertainty Calibration](https://lacuna.tiptreesystems.com/direction/uncertainty-calibration-for-large-language-models-27717) |
| **Experiment selection** | Expensive black-box optimisation, decision-aware design, and active intervention beat static grids | [Bayesian Optimisation with Surrogates](https://lacuna.tiptreesystems.com/direction/optimizing-expensive-black-box-functions-with-probabilistic-surrogates-27312), [Decision-Aware Bayesian Experimental Design](https://lacuna.tiptreesystems.com/direction/decision-aware-bayesian-experimental-design-1938) |
| **Causal discovery** | Observational data leaves arrows unresolved; interventions must be chosen for identifiability, not convenience | [Active Intervention Selection](https://lacuna.tiptreesystems.com/direction/active-intervention-selection-for-causal-discovery-10936), [Causal World Models](https://lacuna.tiptreesystems.com/direction/learning-causal-world-models-through-active-intervention-8392) |
| **Agent reliability** | Scaffolding cannot exceed the base model; long-horizon error compounds; memory must be hierarchical | [Base Model Bottleneck](https://lacuna.tiptreesystems.com/direction/the-base-model-bottleneck-in-agentic-systems-17587), [Compounding Errors](https://lacuna.tiptreesystems.com/direction/compounding-errors-in-long-horizon-agent-execution-26796), [Hierarchical Memory](https://lacuna.tiptreesystems.com/direction/hierarchical-memory-architectures-for-long-horizon-agents-20604) |
| **Long context** | 1M tokens does not mean 1M usable tokens; evidence in the middle is lost | [Lost in the Middle](https://lacuna.tiptreesystems.com/direction/why-long-context-language-models-get-lost-in-the-middle-27483) |
| **QEC** | Degeneracy, real-time decoding latency, and resource overhead are first-class design constraints | [Degenerate QEC Decoding](https://lacuna.tiptreesystems.com/direction/decoding-degenerate-quantum-error-correction-codes-14295), [Real-Time Decoding](https://lacuna.tiptreesystems.com/direction/real-time-decoding-for-fault-tolerant-quantum-computing-10503), [QEC Resource Overhead](https://lacuna.tiptreesystems.com/direction/the-resource-overhead-of-quantum-error-correction-25836) |
| **Quantum algorithms** | Barren plateaus, routing, adaptive shot allocation, and hardware noise dominate NISQ outcomes | [Barren Plateaus](https://lacuna.tiptreesystems.com/direction/barren-plateaus-in-variational-quantum-optimization-25846), [Qubit Routing](https://lacuna.tiptreesystems.com/direction/qubit-routing-under-hardware-topology-constraints-25853), [Adaptive Measurement Precision](https://lacuna.tiptreesystems.com/direction/adaptive-measurement-precision-for-variational-quantum-algorithms-6523) |
| **Scientific ML** | Failed experiments are data; symbolic laws are more valuable than black boxes; ML potentials need quantum anchors | [Learning from Failed Experiments](https://lacuna.tiptreesystems.com/direction/learning-from-failed-experiments-in-scientific-machine-learning-23371), [Sparse Symbolic Regression](https://lacuna.tiptreesystems.com/direction/discovering-governing-equations-via-sparse-symbolic-regression-21592), [ML Interatomic Potentials](https://lacuna.tiptreesystems.com/direction/scaling-quantum-accuracy-with-machine-learning-interatomic-potentials-18730) |
| **Reproducibility** | A PDF is not evidence for a computational result; artefact review and provenance-carrying benchmarks are the unit | [Artifact Review](https://lacuna.tiptreesystems.com/direction/verifying-computational-reproducibility-through-artifact-review-21544), [Open Source Artifacts](https://lacuna.tiptreesystems.com/direction/open-source-artifacts-for-scientific-reproducibility-26327) |

## Platform inventory

| Subsystem | What exists | What is missing for research leadership |
|---|---|---|
| **Ledger / evidence** | Append-only events, signed receipts, claim lifecycle, RO-Crate/PROV, replay, bitemporal lab claims | Calibrated intervals as first-class evidence; reproduction verdicts; negative-result atoms |
| **Jobs / execution** | Simulator/QPU/campaign jobs, admission, mandates, settlement, retries, usage settlement | Sequential adaptive sampling; information-gain scheduling; causal intervention plans |
| **Quantum / QEC** | Surface/BB codes, Stim, PyMatching/BP-OSD, distance MILP, resource estimator, QEC runs/claims | Decoder-latency/throughput lab; degenerate-coset evaluation; end-to-end logical resource estimate; biased-noise decoder comparison |
| **Chemistry / physics** | H2/LiH/BeH2/H2O VQE, PES, reactions, excited states, DMRG, lattice dynamics, hardware rails | MLIP/GNN surrogate screening; symbolic law discovery under noise; periodic/open-shell chemistry |
| **Discovery campaigns** | Multi-step plan/run, measured summaries, claim folding, 19 result kinds | Decision-aware experiment selection; portfolio/availability optimisation; cost-aware stopping |
| **Autoresearch / metasearch** | Keep/discard loop, population search, Pareto, watchdog, meta-loop, steer | Bayesian/TPE surrogate; gradient-variance/barren-plateau diagnostics; adaptive shot/precision |
| **Hypotheses / tribunal** | Strict JSON proposer, Elo tournament, novelty, evidence-gated collapse, tribunal roles | Process-level evaluation; judge calibration; feasibility/falsifiability scoring; debate budget/stop rules |
| **Literature / knowledge** | arXiv/OpenAlex/Crossref, flat `literature`, research graph, Lacuna sidecar planned | Literature KG, claim-level provenance, entity resolution, local embeddings/reranker |
| **Memory** | Hindsight vectors, decay, dedupe, temporal validity, int8, recall/retain/retract | Hierarchical consolidation; long-horizon error telemetry; position-aware context assembly |
| **Agents / MCP** | 7 MCP servers/54 tools, custom agents, skills, approvals, autonomy modes | Capability-aware role routing; verifier-ranked test-time compute; artifact-reproduction agent |
| **Console / observatory** | Spatial workbench, Experiment Lab, Preview Gallery, Research Pipeline, Blackboard, Claims Studio | Uncertainty bands; calibration dashboards; reproduction and decoder-latency views |
| **Evaluation** | Brier/ECE decision evals, 13-task benchmark, transcript scores, claim/citation checks | Conformal coverage; blind judge calibration; dynamic/contamination-resistant tasks; long-horizon eval |
| **Publication** | Manuscript build, signoff, citations, completeness, export, comparator attestation | Artifact-review gate; reproduction package; primary-measurement provenance |
| **Governance / cost** | Spend mandates, ceilings, air-gap, tenant isolation, IFC, approvals, receipts | Cross-lab federated claim checking; privacy-preserving provenance; model/data cards |

## Ranked register — PRA-01…PRA-24

**Priority** means: P0 = scientific validity or safe default; P1 = research
throughput/quality; P2 = strategic option. **Effort** is S (days), M (1–2
weeks), L (3+ weeks).

### P0 — Make the evidence layer trustworthy

| ID | Research anchor | Kubona today | Gap → enhancement | Effort |
|---|---|---|---|---|
| **PRA-01** | Conformal prediction (21308); modality-aware conformal hypothesis ([7c5053…](https://lacuna.tiptreesystems.com/hypothesis/uncertainty-that-follows-the-chart-conformal-calibration-by-modality-7c5053195ebbab9f)) | Brier/ECE on decision fixtures; point estimates on energies/costs | Add **split/adaptive conformal intervals** to failure, cost, energy, resource, and claim predictions; report coverage by tenant/domain/modality; refuse claimability when coverage is unvalidated | M |
| **PRA-02** | LLM judge bias (23894); judge calibration hypothesis ([ceb889…](https://lacuna.tiptreesystems.com/hypothesis/calibrating-llm-judges-the-way-smfret-calibrates-dark-states-ceb889f60add71b2)) | Deterministic evals and tribunal/manuscript review; no blind/order-swapped judge calibration | Build a **judge-calibration harness**: blind pairwise, randomized order, rubric anchoring, adversarial label injection, inter-judge agreement, position/sycophancy probes; no single LLM judge as a gate | M |
| **PRA-03** | Adaptive measurement precision (6523) | Fixed shots per job; `target_shots` only for CDR training | Add a **sequential precision controller**: variance/CI target → next shot count, with budget cap and early stop; record every allocation decision | M |
| **PRA-04** | Bayesian optimisation (27312), decision-aware design (1938) | Rule-based discovery planner and random/golden-section autoresearch; `optuna`/`skopt` exist only as transitive `.venv` code | Add a **cost-aware BO/TPE selector** over recorded job parameters, in shadow mode first; promote only when it beats random/golden-section on held-out campaigns | L |
| **PRA-05** | Base-model bottleneck (17587) | 9/9 roles on one local model; per-role overrides exist but are unmeasured | Add **capability-aware role routing**: per-role eval cards, model candidates, fallback chains, and a router that refuses a role-model pair below its threshold | M |
| **PRA-06** | Process-oriented evaluation (25935), test-time compute (9405), verification bottleneck (539) | Outcome-only benchmark; no step-level scoring or candidate selection | Add **process traces + verifier-ranked best-of-N** for hypotheses/plans/code, with pass@k, cost, and rejection reasons; never reward self-reported scores | L |
| **PRA-07** | Lost in the middle (27483) | 1M-token model; compaction and prompt layout exist; no positional recall eval | Add **context-placement policy + needle/recall evals**: evidence at edges, summary-first layout, position-aware retrieval; measure recall by position and context length | S |

### P1 — Close the research loops

| ID | Research anchor | Kubona today | Gap → enhancement | Effort |
|---|---|---|---|---|
| **PRA-08** | Learning from failed experiments (23371) | 47 failed jobs, 243 contested claims, retractions; no first-class negative-result atom | Build a **negative-result registry** with typed failure causes; feed it to the sampler, dataset builder, and planning priors; never discard failed runs | M |
| **PRA-09** | Active intervention selection (10936), causal world models (8392) | No causal graph; campaigns are declarative sequences | Add a **causal experiment graph** over error sources/parameters, with intervention candidates and identifiability estimates; log assumptions and confounders | L |
| **PRA-10** | Knowledge synthesis (26275), iterative RAG (23333), generative triple extraction (22149) | Flat literature retrieval; research graph is event-oriented | Build the **Lacuna sidecar + local KG**: paper/claim/entity edges, claim-level provenance, entity resolution, cache/air-gap policy; require source receipts | L |
| **PRA-11** | Novelty–feasibility tradeoff (3241), hypothesis generation (11472) | Elo + lexical/OpenAlex novelty; no feasibility/falsifiability gate | Add a **three-axis hypothesis gate**: novelty (prior-work), feasibility (provider/budget/calibration), falsifiability (testable prediction); record the post-execution value drop | M |
| **PRA-12** | Multi-agent debate (17147), self-organising collaboration (19570) | Tribunal roles exist; no debate scaling/stop/consensus calibration | Add **structured disagreement**: independent answers, cross-examination, consensus/stop rules, cost budget, and a measured debate-vs-single-agent uplift | M |
| **PRA-13** | Hierarchical memory (20604), compounding errors (26796), log-time consolidation ([a51969…](https://lacuna.tiptreesystems.com/hypothesis/memory-that-blurs-with-age-log-time-consolidation-for-long-horizon-agents-a51969ccf68e5c54)) | Hindsight flat-ish memory with decay; restart drill exists | Add **tiered memory** (episodic/working/semantic/strategic) with log-time consolidation and long-horizon error metrics; checkpoint/restore by stage | L |
| **PRA-14** | Artifact review (21544), open artifacts (26327), signed provenance ([444a54…](https://lacuna.tiptreesystems.com/hypothesis/shape-hiding-signed-provenance-for-agent-runs-in-reproducible-containers-444a54d21941673b)) | RO-Crate/PROV export, replay, signed receipts | Add an **artifact-reproduction runner**: rebuild and re-execute a recorded job/manuscript artifact in a pinned container; record pass/fail and divergence; gate computational claims on it | L |
| **PRA-15** | Dynamic benchmarks (19010), static-to-dynamic (27273), provenance-carrying instances ([747128…](https://lacuna.tiptreesystems.com/hypothesis/provenance-carrying-benchmark-instances-747128420aede7d0)) | Static 13-task benchmark and sha-pinned fixtures | Add **generated, time-held-out benchmark instances** with provenance and exposure tracking; measure contamination and memorization; keep a frozen anchor set | L |
| **PRA-16** | Degenerate decoding (14295), real-time decoding (10503) | Stim + PyMatching/BP-OSD; distance MILP; no latency/throughput or degenerate-coset lab | Add a **QEC decoder lab**: logical error vs distance, decoder p50/p99 latency, throughput, degeneracy/coset ensembles, ML-decoder comparison; no ML decoder promoted without a measured win | M |
| **PRA-17** | QEC resource overhead (25836) | Estimator for neutral-atom/BB codes; not an end-to-end logical algorithm estimate | Add **algorithm → logical → physical** resource estimation including routing, distillation, magic-state factories, and decoder assumptions; report ranges, not one number | L |
| **PRA-18** | Qubit routing (25853), algorithm/hardware alignment (25838) | Qiskit transpilation and hardware admission; routing cost not in discovery objective | Add **topology/routing-aware scoring** to codesign and campaign selection; report SWAP/depth overhead and calibration-aware success probability | M |
| **PRA-19** | Barren plateaus (25846), gradient-free optimisation (17304) | Random mutation/golden section; ansatz transfer has gradient variance | Add **barren-plateau diagnostics**: gradient variance vs depth/qubits, layerwise init, local cost, and a refusal when the landscape is flat; benchmark against current search | M |
| **PRA-20** | Noise mitigation (25875), biased noise (4941), simulation-hardware gap (25862) | ZNE/CDR/VD/M3/PEA/PEC/SQD rails; historical ZNE invalid | Add **mitigation selection by measured model adequacy**: choose ZNE/CDR/VD from calibration and spacing, with biased-noise-aware code/decoder choices; refuse claim when adequacy fails | M |

### P2 — Strategic scientific ML

| ID | Research anchor | Kubona today | Gap → enhancement | Effort |
|---|---|---|---|---|
| **PRA-21** | GNN materials (20905), MLIP (18730), cheap-chemistry ranking ([99e1c5…](https://lacuna.tiptreesystems.com/hypothesis/ranking-atomistic-architectures-on-cheap-quantum-chemistry-99e1c59f0f01a6c8)), partial relaxations ([2b4303…](https://lacuna.tiptreesystems.com/hypothesis/spending-a-quantum-chemistry-budget-on-many-partial-relaxations-instead-of-few-2b4303b5a2b7cbfc)) | STO-3G small molecules; no torch/GNN/MLIP | Add an optional **MLIP/GNN screening worker** trained on DFT anchors; use cheap partial relaxations; never replace the exact anchor or claim chemical accuracy without it | L |
| **PRA-22** | Digital twin synchronisation (15252) | Observatory/fleet calibration snapshots; no live twin state | Add a **calibration/noise twin** per backend: drift detection, predictive maintenance, and experiment-to-twin residual; feed provider selection | L |
| **PRA-23** | Sparse symbolic regression (21592), closed-form distillation (14945), operator library (6045) | Exact rational law discovery; no noise-tolerant sparse regression | Add **symbolic regression with physics-informed metrics**, operator library, noise handling, and holdout/falsifier; label discovered laws as candidate, never theorem | M |
| **PRA-24** | Federated claim checking ([04d01b…](https://lacuna.tiptreesystems.com/hypothesis/cross-silo-claim-checking-for-federated-hypothesis-generation-04d01b7a0dcb3ebf)), signed provenance (444a54…) | Tenant isolation; no cross-lab learning | Add **privacy-preserving cross-lab claim checking**: tenant-scoped relation slices, explicit grants, signed/redacted provenance, no raw-data pooling; fail closed without consent | L |

## Missing loops and hooks

These are the recurring mechanisms the platform does not yet have. Each needs a
trigger, an action, and an evidence artifact — otherwise it is another surface.

| Loop / hook | Trigger | Action | Evidence |
|---|---|---|---|
| **Adaptive precision loop** | CI width above target or budget headroom | Allocate next shots, stop early, or refuse | Allocation log + final interval |
| **Calibration loop** | New prediction/claim or distribution shift | Fit/validate conformal or judge calibration; update coverage card | Coverage report by slice |
| **Experiment-selection loop** | Campaign plan or stalled search | BO/active-learning acquisition over recorded parameters | Shadow recommendation + measured uplift |
| **Causal intervention loop** | Ambiguous causal arrow or confounded result | Choose next intervention for identifiability | DAG + assumptions + intervention record |
| **Negative-result loop** | Job fails, claim contested/retracted, hypothesis collapses | Typed failure atom → prior/dataset/sampler | Failure card + reuse count |
| **Artifact-reproduction hook** | Manuscript/claim signoff | Rebuild/re-execute pinned artifact | Reproduction verdict + divergence |
| **Role-routing eval loop** | Model/role assignment change | Score role eval card; route or refuse | Eval card + routing decision |
| **Drift/twin loop** | Calibration drift or backend change | Update twin, re-rank providers/experiments | Residual + drift alarm |
| **Memory-consolidation loop** | Age/session boundary or context pressure | Consolidate episodic → semantic → strategic | Consolidated memory + provenance |
| **Debate-budget loop** | Tribunal disagreement or high-stakes claim | Allocate debate rounds, stop on consensus/verifier | Debate transcript + uplift |
| **Portfolio loop** | New results/availability/cost change | Rebalance exploration/exploitation across directions | Portfolio state + decision |

## Target architecture

```
                         ┌──────────────────────────────────────────────┐
                         │  Research Control Plane                      │
                         │  portfolio · availability · BO · causal      │
                         └───────────────┬──────────────────────────────┘
                                         │
   ┌───────────────────────┐   ┌─────────▼──────────┐   ┌──────────────────────┐
   │ Knowledge / Literature│   │  Evidence Kernel   │   │ Quantum / Lab Twin   │
   │ Lacuna sidecar · KG   │◄──│ claims · intervals │──►│ decoder lab · QEC    │
   │ entity resolution     │   │ provenance · repro │   │ resource · drift     │
   └───────────┬───────────┘   └─────────┬──────────┘   └──────────┬───────────┘
               │                         │                         │
   ┌───────────▼───────────┐   ┌─────────▼──────────┐   ┌──────────▼───────────┐
   │ Ideation / Tribunal   │   │ Execution / Ledger │   │ Evaluation / Routing │
   │ hypotheses · debate   │   │ jobs · campaigns   │   │ process · judge ·    │
   │ novelty · feasibility │   │ receipts · replay  │   │ conformal · role     │
   └───────────────────────┘   └────────────────────┘   └──────────────────────┘
```

The new components are **services/loops on the existing ledger**, not a new
platform: every interval, reproduction verdict, routing decision, and twin
state is a ledger event with a receipt.

## Implementation plan

### Phase A — Evidence validity (P0, ~2–4 weeks)

1. **PRA-01 conformal service** — interval schema on predictions, energies,
   costs, resource estimates; coverage report; UI bands; refusal when coverage
   is unvalidated. Acceptance: 95% target coverage on held-out slices within
   tolerance; no claim without an interval.
2. **PRA-02 judge calibration** — blind/order-swapped pairwise harness,
   adversarial probes, inter-judge agreement; wire into tribunal/manuscript
   review as a measured signal. Acceptance: bias probes reported; no single
   judge gate.
3. **PRA-03 adaptive precision** — variance-targeted sequential shots with
   budget cap; compare to fixed shots on cost/CI width. Acceptance: equal or
   tighter CI at lower mean shots on replayed jobs.
4. **PRA-04 selector v1** — BO/TPE over recorded job parameters in shadow mode;
   compare to random/golden-section. Acceptance: recommended candidate beats
   baseline on a held-out campaign set before promotion.
5. **PRA-05 role routing** — per-role eval cards and fallback chains; start with
   `copilot`, `codesign`, `critic`, `epistemic-scribe`. Acceptance: every role
   has a card; router refuses below-threshold pairs.
6. **PRA-07 context evals** — needle/recall by position, summary-first layout.
   Acceptance: measured recall improvement at 100k+ tokens without regression.

### Phase B — Research loops (P1, ~4–8 weeks)

- **PRA-06 process eval / best-of-N** for hypotheses, plans, code; verifier
  rewards only.
- **PRA-08 negative-result registry**; backfill 47 failed jobs + 243 contested
  claims.
- **PRA-09 causal experiment graph**; start with QEC/chemistry error sources.
- **PRA-10 Lacuna sidecar + KG**; Track A from the prior audit.
- **PRA-11 novelty/feasibility/falsifiability gate**.
- **PRA-13 tiered memory + long-horizon metrics**.
- **PRA-14 artifact-reproduction runner**; gate computational claims.
- **PRA-15 dynamic benchmark generation**; keep frozen anchors.
- **PRA-16 decoder lab**, **PRA-17 resource estimator**, **PRA-18 routing
  scoring**, **PRA-19 barren-plateau diagnostics**, **PRA-20 mitigation
  selection**.

### Phase C — Strategic ML (P2, ~8–12 weeks)

- **PRA-12 debate budget/consensus**; **PRA-21 MLIP/GNN worker**;
  **PRA-22 lab twin**; **PRA-23 symbolic regression**;
  **PRA-24 federated claim checking**.

## Scorecard

| Axis | v1 metric | Target |
|---|---|---|
| Discovery | verified claims per campaign; cost per verified claim | improve vs 2026-11 baseline |
| Calibration | conformal coverage error; ECE | ≤2 points coverage error; ECE ≤0.05 |
| Reproduction | computational claims with reproduction verdict | 100% before signoff |
| Negative results | failed/contested atoms reused | ≥50% of new plans cite one |
| Novelty | prior-work precision on shortlisted hypotheses | ≥80% with source receipts |
| Feasibility | hypotheses passing availability/cost gate | ≥70% executable |
| Agent | role eval pass; long-horizon success | role-specific thresholds |
| Quantum | decoder p99 latency; logical error; routing overhead | measured, no unanchored claim |
| Cost | $/verified claim; local token share | tracked per campaign |

## Decisions (Q-93…Q-100)

| Q | Decision | Why |
|---|---|---|
| **Q-93** | Adopt **conformal/calibrated intervals as first-class evidence**; no claim without an interval and coverage card | Point estimates hide uncertainty; the frontier treats distribution-free coverage as the defensible standard |
| **Q-94** | Add **BO/active selection in shadow mode**, promote only on measured uplift over random/golden-section | Expensive black-box optimisation is the right frame, but a bad surrogate is worse than the current baseline |
| **Q-95** | Make **negative results first-class atoms** in the ledger, sampler, and datasets | 47 failures + 243 contested claims are the real distribution; success-only learning is biased |
| **Q-96** | Require **blind, order-swapped judge calibration**; never a single LLM judge as a gate | Judge bias is systematic; a calibrated panel is the minimum defensible review |
| **Q-97** | Adopt **role-specific capability routing** with eval cards and fallbacks | One model for 9 roles ignores the base-model bottleneck and role-specific failure modes |
| **Q-98** | Build a **QEC decoder lab** and end-to-end resource estimator; no ML decoder without a measured win | Degeneracy/latency/overhead are design constraints, not afterthoughts |
| **Q-99** | Gate computational claims/manuscripts on an **artifact-reproduction verdict** | A PDF and a log are not evidence; reproduction is the unit of computational trust |
| **Q-100** | Treat MLIP/GNN as an **optional anchored screening worker**, never a replacement for exact chemistry | Surrogates accelerate search; they do not create chemical accuracy claims |

## Implementation record (2026-11-29)

The plan is now executable, not just proposed. The Go evidence kernel lives in
`platform/core/pkg/research` and is served by
`GET /api/research/capabilities` + `POST /api/research/run`; the numerical
worker lives in `platform/kubona/research` with CLI
`python -m kubona.research <command>` (also `kubona research <command>`).

| PRA | Implementation | Evidence |
|---|---|---|
| **01** | Split-conformal quantile/coverage + prediction intervals | `research/conformal.go`; `phase_a_test.go` |
| **02** | Position/label bias, human agreement, fail-closed reliability | `research/judge.go`; `phase_a_test.go` |
| **03** | Variance-targeted shot allocation with budget cap | `research/precision.go`; `phase_a_test.go` |
| **04** | GP-RBF expected-improvement selector + forward shadow backtest/promotion gate (`selector_backtest`) | `research/selector.go`, `selector_backtest.go`; tests + live E2E |
| **05** | Measured role thresholds + live `/api/llm/route` from persisted eval cards | `research/routing.go`, `api/llm_route.go`; `llm_route_test.go` |
| **06** | Step-verified process + best-of-N, wired into tribunal responses | `research/process.go`, `api/tribunal_resume.go`; tests |
| **07** | Head/middle/tail layout + positional recall | `research/context.go`; `phase_a_test.go` |
| **08** | Typed append-only negative-result registry, wired to failed scientific jobs | `research/negatives.go`, `api/memory_writeback.go`; `replan_hook_test.go` |
| **09** | DAG validation + persistent causal store (`causal_save/get/list`) | `research/causal.go`, `research/causal_store.go`; tests + live E2E |
| **10** | Lacuna MCP client (Go + Python), `/api/research/lacuna`, cache/session/air-gap refusal | `pkg/literature/lacuna.go`, `api/literature_http.go`, `kubona/research/lacuna.py`; both test suites |
| **11** | Gate wired into hypothesis generation, rejecting unrunnable/non-falsifiable probes | `research/hypothesis.go`, `hypotheses/gate.go`, `api/hypotheses.go`; tests |
| **12** | Consensus/debate with stop reasons, wired into tribunal consensus summary | `research/debate.go`, `api/tribunal_resume.go`; tests |
| **13** | Persistent Hindsight `tier` + `ConsolidateTiers` + `/api/memory/consolidate` | `memory/hindsight.go`, `api/memory_writeback.go`; lifecycle/API tests |
| **14** | SHA-256 verification + Go Docker executor + Python host runner; live container execution | `research/docker_executor.go`, `kubona/research/reproduce.py`; tests + live E2E |
| **15** | Deterministic generated instances + contamination report | `research/benchmark.go`; `phase_bc_test.go` |
| **16** | Measured surface-code LER/latency via Stim/PyMatching | `kubona/research/qec_lab.py`; `test_research_worker.py` |
| **17** | Logical→physical estimate with routing/distillation/decoder factors | `research/quantum.go`; `phase_bc_test.go` |
| **18** | Coupling-map BFS SWAP/depth overhead | `research/quantum.go`; `phase_bc_test.go` |
| **19** | Parameter-shift gradient-variance diagnostic | `kubona/research/barren_plateau.py`; `test_research_worker.py` |
| **20** | Calibration-driven ZNE/CDR/VD/readout choice | `research/quantum.go`; `phase_bc_test.go` |
| **21** | Random-feature GCN message-passing surrogate + kernel fallback; anchored flag | `kubona/research/gnn_mlip.py`, `mlip.py`; tests + live E2E |
| **22** | Persistent backend twin with previous-snapshot drift (`twin_get`) | `research/twin.go`, `research/twin_store.go`; `phase_bc_test.go` |
| **23** | Sparse symbolic regression with holdout | `kubona/research/symbolic_regression.py`; `test_research_worker.py` |
| **24** | Persistent tenant-scoped grant + hashed claim store, raw text never persisted | `research/federated.go`, `research/federated_store.go`; tests + live E2E |

### Honest residual limits

The plan is implemented end-to-end at the service/API level. The remaining
limits are scoped extensions, not missing PRA mechanisms:

- **PRA-06** process and consensus fields are live in the tribunal response;
  the console has not yet been redesigned around them.
- **PRA-15** generates dynamic instances and contamination reports; an optional
  LLM eval-runner adapter remains.
- **PRA-16** is simulator-only (Stim/PyMatching), never a hardware claim.
- **PRA-21** is a random-feature GCN, not an end-to-end trained potential; it
  remains `anchored:false` until reference energies are attached.

### Full Kubona pipeline test (no skipped stage)

`scripts/kubona_pipeline_e2e.py` walks the real product path in order and
passes **26/26** checks:

session → measured H2 VQE job → campaign fold → LLM hypothesis generation →
shortlist → synthesized plan → approval → execution → claim mint → job evidence
→ claim review → provenance completeness → research graph → experiment export
→ RO-Crate → manuscript build → number verification → completeness → automated
peer review (ACCEPT) → Ed25519 signoff → deposit staging → `deposit_ready` →
PDF artifact/hash download.

### Real-life research scenario test (2026-11-29)

`scripts/research_e2e.py` exercises the rebuilt live stack end to end:

- **53/53 checks passed**, including all 24 PRA operations, persistent causal
  save/get/list, persistent federated claim/grant/check, the Python worker
  commands (including GNN-MLIP and containerized reproduction), a real measured
  spin-chain job, **LLM hypothesis generation**, **LLM chat with tool
  citations**, **LLM tribunal with process/consensus**, live role-route
  refusal, session → retain → tier consolidation, persistent twin save/get,
  negative-result add/list, Lacuna CLI + API search, artifact verification and
  real container execution, cloud primary inference, and the $0 local
  fallback.
- **Full pipeline:** `scripts/kubona_pipeline_e2e.py` passes **26/26** with no
  skipped stage (job → LLM hypotheses → plan → claim → manuscript → deposit).
- **Playwright live suite:** `platform/console/e2e/research-live.spec.ts`
  passes against the same stack; the full Playwright suite passes **37/37 with
  zero skips** when `KUBONA_PERF=1` (including both 100/300-object performance
  tests).
- The test creates a real session, retains a memory, consolidates it through
  Hindsight twice, and verifies persistence through the API.
- Reproduction is verified against a file created inside the running
  `kubonad` container; execution remains disabled unless
  `KUBONA_RESEARCH_REPRO_ENABLE=1` and `KUBONA_RESEARCH_REPRO_IMAGE` are set.

Run it with:

```sh
export KUBONA_API_TOKEN=$(grep '^KUBONA_API_TOKEN=' .env | cut -d= -f2-)
python3 scripts/research_e2e.py
```

## Verification performed

- Live oMLX catalogue contains `Inkling-2-Mini-MLX-8bit`; `/api/llm/test`
  returned `success:true`, `2.3 s`, `41.49 tok/s`, `$0`.
- 58 Lacuna searches + 32 direction contexts + 12 hypothesis contexts; canonical
  URLs cited in the tables.
- Platform inventory: 208 OpenAPI paths / 245 operations; 48 Go packages; 7 MCP
  servers / 54 tools; 168 console test files / 900 cases.
- Code probes confirm absence of Bayes/BO, conformal, causal, active-learning,
  reward-model, contamination, digital-twin, GNN/MLIP, test-time-compute code.
- Existing audit registers re-read for current status; no product behavior was
  changed by this report.

## Related

[[lacuna-alien-space-integration-audit-2026-11-29]] ·
[[lacuna-quantum-coverage-2026-11-29]] ·
[[kubona-alien-sampler]] · [[ml-capability-map]] ·
[[kubona-ml-self-reliance-audit-2026-11-29]] ·
[[core-scientific-capability-gaps]] · [[implementation-gaps]] ·
[[agentic-science-frontier-2026]] · [[evaluation-and-benchmarks]] ·
[[five-ring-research-loop]] · [[autonomous-qec-discovery-and-lab-infrastructure]] ·
[[questions]] · [[roadmap]]
