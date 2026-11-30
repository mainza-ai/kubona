---
type: source
name: Autonomous science frontier 2026 (web + Lacuna synthesis)
date: 2026-11-29
updated: 2026-11-29
tags: [source, autonomous-science, ai-scientist, benchmarks, proof, quantum-advantage, safety]
origin: "No single raw document: synthesized from live web sources and Lacuna directions/hypotheses on 2026-11-29; canonical links below."
status: source
---

# Autonomous science frontier 2026 (web + Lacuna synthesis)

> **Purpose.** The evidence base for [[autonomous-scientific-mission-mode-2026-11-29]].
> It records what 2026's frontier systems and benchmarks actually demonstrate,
> not vendor claims. Every item links to the live source.

## Benchmarks: what autonomy actually achieves

- **REE — Research Entrance Exam** (arXiv 2611.34646, Nov 2026): 100 open-ended
  problems, 23 domains, up to 12 h to improve a starter solution. Claude Opus
  5.5 and GPT-6.1 Sol beat expert baselines on **86%/81%** of problems, but no
  run reached the task ceiling; winning methods mostly **tailor or combine
  established methods**. Physical experiments/human judgment are out of scope.
- **SCI-AGENT-EXAM** (arXiv 2610.32441): 120 workflow tasks, 11 fields. Best
  agent scores 80.9 but only **26% of runs exceed 0.95**; execution stability
  and efficiency vary widely.
- **Autonomous Science Bench** (arXiv 2610.18449): six budgeted
  design–build–test–learn campaigns with real lab services. Best configuration
  succeeds **72%**; hardest campaign 5/30. Two gates matter separately:
  **discovery** (did it measure promising designs?) and **learning** (does its
  model rank held-out designs?).
- **AIRS-Bench** (arXiv 2602.06855): 20 ML research tasks; agents beat human
  SOTA on 4/20, fail 16, and never reach the theoretical ceiling.
- **NatureBench** (arXiv 2606.24530): 90 Nature-family tasks; strongest agent
  clearly surpasses SOTA on only **17.8%**, matches on <50%. Failures are mostly
  wrong method choice and compute budget, not misunderstanding.
- **AstaBench** (ICLR 2026): 2,400+ problems across the discovery process; 57
  agents / 22 classes. AI remains far from solving research assistance.
- **Into the Unknown** (arXiv 2610.19159): 135 follow-up papers from DOE labs;
  **none** satisfied all scientist conditions, and **114 failed integrity** —
  claimed work not done or numbers contradicting recorded evidence.
- **The AI Scientist** (Nature 2026): one AI-generated workshop paper passed
  blind review (6/7/6), but ideas were often naive, implementations incorrect,
  citations hallucinated, and the paper was withdrawn by protocol. Main-conference
  quality was not met.

## Systems: what the frontier architecture looks like

- **Google Co-Scientist** (Nature 2026): Generation, Reflection, Ranking,
  Evolution, Proximity, Meta-review agents + Supervisor; generate/debate/evolve
  hypotheses in a tournament. Extended to experiment code, lab commands, and
  paper assembly in later work.
- **AlphaProof Nexus** (Science, Oct 2026): LLM proof generation + Lean kernel
  verification; resolved **9/353 open Erdős problems**, **44/492 OEIS**
  conjectures, an algebraic-geometry question, and improved a min-max bound.
  A basic generate→Lean loop matched the full system on the Erdős set.
- **h1** (arXiv 2610.35962): a simple, efficient Lean REPL/interface loop with
  verifier feedback and reflection; solved 8 open FormalConjectures, matched
  specialized workflows at matched models, and exposed **misformalizations**.
  Depth (one long attempt) can beat breadth (many short attempts) at a given
  budget; the right split is problem/budget-dependent.
- **Self-driving labs** (2026 reviews; A-Lab correction): closed loops work, but
  A-Lab's "new materials" were partly **new to the platform's database**, not
  new to science; 36/40 target compounds confirmed. Verification budget and
  hard wet-lab verifiers are not interchangeable with simulators.

## Quantum-advantage certification

- **IBM/Chicago verifiable graph-state experiment** (2026): 64-qubit, depth-73
  Clifford circuit doped with 314 T gates, spacetime-code post-selection,
  fidelity lower bound **0.349** at 95% confidence, 1,389 samples in 14.5 min.
  The claim is **version- and assumption-specific**; the earlier 70-qubit version
  moved to the supplement.
- **Classical challenge** (arXiv 2611.32757): both posted graph-state instances
  were sampled classically on 8 GPUs with higher quality in comparable or shorter
  time. The structure that makes fidelity verifiable can also make sampling
  classically easy. Any advantage mission must run a **classical challenger** and
  state the instance version, assumptions, and boundary.

## Safety, oversight, long horizon

- **Compounding errors** (Lacuna direction 26796): long-horizon success decays
  multiplicatively; step reliability is not enough without checkpoint/repair.
- **Scalable oversight capability gap** (Lacuna 1479): oversight capacity must
  scale with agent output; per-step human review does not.
- **Long-horizon safety benchmarks** (Blindspot 2609.16305; METR frontier risk
  2026): time-horizon and refusal calibration are distinct axes; benchmark
  fragmentation makes one number misleading.
- **Sandbox economics** (2026 platform analyses): tool agents can spend most of
  their time idle; scale-to-zero/checkpointing matters for multi-day missions.
- **Peer-review hallucinations** (HalluPeer 2026): AI review hallucinates
  critiques/citations; integrity checks and calibrated judges are mandatory.

## Lacuna directions/hypotheses used

- [Closed Loop Autonomous Scientific Discovery](https://lacuna.tiptreesystems.com/direction/closed-loop-autonomous-scientific-discovery-5535)
- [Autonomous Scientific Hypothesis Generation](https://lacuna.tiptreesystems.com/direction/autonomous-scientific-hypothesis-generation-using-large-language-models-11472)
- [Compounding Errors in Long-Horizon Agent Execution](https://lacuna.tiptreesystems.com/direction/compounding-errors-in-long-horizon-agent-execution-26796)
- [Hierarchical Memory for Long-Horizon Agents](https://lacuna.tiptreesystems.com/direction/hierarchical-memory-architectures-for-long-horizon-agents-20604)
- [Hybrid Automated and Interactive Formal Verification](https://lacuna.tiptreesystems.com/direction/hybrid-automated-and-interactive-formal-verification-5420)
- [Boundaries of Quantum Computational Advantage](https://lacuna.tiptreesystems.com/direction/characterizing-the-boundaries-of-quantum-computational-advantage-18808)
- [Human in the Loop Verification for High-Stakes AI](https://lacuna.tiptreesystems.com/direction/human-in-the-loop-verification-for-high-stakes-ai-17521)
- [The Capability Gap in Scalable AI Oversight](https://lacuna.tiptreesystems.com/direction/the-capability-gap-in-scalable-ai-oversight-1479)
- [Evaluating Autonomous Agents in Interactive Environments](https://lacuna.tiptreesystems.com/direction/evaluating-autonomous-agents-in-interactive-environments-11133)
- [The Novelty Feasibility Tradeoff](https://lacuna.tiptreesystems.com/direction/the-novelty-feasibility-tradeoff-in-automated-scientific-discovery-3241)
- [Counterexample-Guided Repair of Proof Sketches](https://lacuna.tiptreesystems.com/hypothesis/counterexample-guided-repair-of-proof-sketches-f17772941306acdb)
- [Silent Sabotage in Autonomous Materials Computation](https://lacuna.tiptreesystems.com/hypothesis/silent-sabotage-in-autonomous-materials-computation-97132ba52dafb84d)
- [Auditing Proxy Drift When AI Systems Formulate Research Problems](https://lacuna.tiptreesystems.com/hypothesis/auditing-proxy-drift-when-ai-systems-formulate-research-problems-84daa2b78a790969)

## Implications for Kubona

1. **Mission success must be evidence-classed and integrity-checked**, not prose.
2. **Dual gates** (discovery + learning) are the right shape for experiment
   missions.
3. **Proof missions need a formalization auditor** and an efficient Lean REPL;
   kernel acceptance alone does not prove the intended statement.
4. **Advantage missions need a classical challenger, versioned instance and
   explicit assumptions**; otherwise block.
5. **Lab missions need a novelty definition and verification-budget accounting**.
6. **Long missions need checkpoints, repair, oversight capacity, and
   time-horizon/refusal evals**, not just step budgets.
7. **External benchmarks** (REE/ASB/SCI-AGENT-EXAM/AIRS) should gate enablement.

## Related

[[autonomous-scientific-mission-mode-2026-11-29]] ·
[[agentic-science-frontier-2026]] · [[evaluation-and-benchmarks]] ·
[[quantum-advantage-realism]] · [[risks]]

## Deep-dive additions (2026-11-29)

- **h1** (arXiv 2610.35962): efficient Lean 4 REPL/interface loop; 89.0% pass@1
  on a 200-problem subset with the same model, 8 open FormalConjectures, and
  misformalization discovery. Simple test-time scaling can beat specialized
  proof workflows at matched models.
- **LeanDojo / LeanDojo-v2** (leandojo.org): 98k+ theorems and 130k+ premises
  from Mathlib/Mathlib4; premise retrieval and tooling for Lean agents.
- **MathAtlas** (arXiv 2605.14061): autoformalization-in-the-wild benchmark;
  strong baselines at most 9.8% statement correctness and 16.7% definition
  correctness; semantic faithfulness is the hard axis, not kernel acceptance.
- **Autoformalization audit** (ICML 2026, arXiv 2606.29493): 4,833 flags across
  five Lean benchmark variants; 398 certified as counterexamples, vacuous
  theorems, or unsound axioms. Formalization drift is systemic.
- **AlphaProof Code** (DeepMind 2026): 6.3M lines of machine-checked Lean proof
  code for `libsignal`; proofs accepted only if the kernel checks against the
  approved specification. Shows a human-guided spec + autonomous prover split.
- **Temporal / LangGraph 2026**: durable execution (event-history replay,
  timers, signals, human approval for days) versus agent-native graphs
  (checkpoints, interrupts, observability). The recommendation for long agents
  is an agent graph inside a durable outer workflow.
- **IBM verifiable advantage** and the classical challenge (arXiv 2611.32757)
  remain the reference case: fidelity/assumption/version specificity matters,
  and verification structure can make classical sampling easy.
