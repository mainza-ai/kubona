---
type: catalog
name: Open Questions & Design Forks
date: 2026-09-27
updated: 2026-12-18
tags: [index, questions, blueprint]
sources: [source-gap-analysis-plan, source-architecture-paper, source-frontier-repo-audit-2026, source-agent-protocol-landscape-2026, source-lean-4-36-release-2026-11-29]
status: living
---

# Open Questions & Design Forks

> **This is the work-list for the blueprint.** A page with `status: open-question`
> means the *insight* is incomplete — something here is not yet understood or not yet
> decided. Answering a question is what promotes a page to `adopted` or `settled`;
> writing code does not. Nothing below is a task to implement — it is a thing to
> **understand or choose** before implementation becomes meaningful.
>
> **Rank** = what the answer unblocks. **P0** changes the shape of the platform;
> **P1** changes a subsystem; **P2** can wait without causing rework.

## A · Meta: what is the prototype for?

All Section A questions are settled: `platform/` tripartite role closed 2026-10-04; v1 scope boundary and negative exclusions closed 2026-10-26 (see `[[kubona]]` and `## Closed` below).

## B · Method & epistemics (the differentiator, least grounded)

All Section B questions are settled: memory/flight-recorder placement, QIR single-dialect scope, refuted-genome transfer priors, dual-model divstep packing, and unified single-tape autodiff closed 2026-10-26 (see `## Closed` below).

## C · Governance & the trust boundary

All Section C questions are settled: 3-seam IFC lattice enforcement with fail-closed unmodelable label refusal and gVisor/runsc workload containment closed 2026-10-26 (see `## Closed` below).

## D · Science discovery (closed via Q-17, Q-18, Q-19, Q-20)

All initial science-discovery forks are recorded in `## Closed` below (Q-17, Q-18, Q-19, Q-20).

## E · Surface, ecosystem, operations

All Section E questions are settled: Q-27 history scrub executed 2026-10-26 (see `## Closed` below).

## F · Production-readiness (opened 2026-10-26, resolved 2026-10-27)

All production-readiness decisions are resolved; the answer for each question is
in the Closed table. Implementation residuals are tracked in
[[production-readiness-audit-2026-10-26]] §Execution record.

## G · Console surface audits (opened and resolved 2026-11-29)

The Preview Gallery audit opened Q-62…Q-68; all were answered the same day
during the implementation program. The answers are in the Closed table below
and the evidence is on [[preview-gallery-audit-2026-11-29]].

## H · Literature map & alien ideation (opened and answered 2026-11-29)

All fourteen questions (Q-69…Q-82) were answered in the same pass; the
decisions are in the Closed table and the evidence/plan is in
[[lacuna-alien-space-integration-audit-2026-11-29]] and
[[lacuna-quantum-coverage-2026-11-29]].

## I · ML/AI self-reliance (opened and answered 2026-11-29)

Q-83…Q-92 answered the local-first posture, model portfolio, data governance,
fine-tuning, runtime, compute, evaluation, flywheel, scorecard, and licence
choices. Evidence/plan: [[kubona-ml-self-reliance-audit-2026-11-29]].

## J · Research-informed platform enhancements (opened and answered 2026-11-29)

The platform-wide Lacuna audit opened Q-93…Q-100 on calibrated evidence,
experiment selection, negative results, judge calibration, role routing, QEC
measurement, artifact reproduction, and anchored ML surrogates. All are closed
in the table below; the full register and phased plan are in
[[kubona-platform-research-audit-2026-11-29]].

## K · Hybrid inference posture (opened and answered 2026-11-29)

Q-101 closes the operator's cloud-vs-local question: use NVIDIA cloud as the
primary reasoning provider when explicitly opted in, and keep the local stack
for embeddings, ML features, offline/air-gap work, and per-role fallback.
Evidence: [[kubona-platform-research-audit-2026-11-29]] and
[[kubona-ml-self-reliance-audit-2026-11-29]].

## L · Red-team hardening (opened and answered 2026-11-29)

The full-tree red-team audit opened **Q-102** on adopting the RT-01…RT-12
remediation and Phase D hardening gate. It is closed below; evidence is in
[[red-team-audit-2026-11-29]].

## M · Autonomous scientific mission mode (opened and answered 2026-11-29)

Q-103…Q-118 define the mission object, bounded “until achieved” semantics,
human gates, math-proof/formalization evidence, quantum-advantage challenger,
signed completion, integrity, novelty class, oversight capacity, multi-agent
tournament, and depth/breadth budget. Evidence and plan:
[[autonomous-scientific-mission-mode-2026-11-29]].

## N · Mission-mode honest limits (opened and answered 2026-11-29)

Q-119…Q-126 close the six limits: server-owned mission state, sandboxed Lean,
formalization faithfulness, advantage certification, multi-objective portfolio,
oversight-capacity stops, external benchmark gates, and honest blocked
reporting. Evidence/plan: [[mission-mode-honest-limits-2026-11-29]].

## O · External dependencies (opened and answered 2026-11-29)

Q-127…Q-132 close Lean 4 submodule/toolchain, IBM QPU spend, ASB submodule/sidecar,
optional lab frameworks, and benchmark-data licensing. Evidence:
[[external-dependencies-audit-2026-11-29]].

## P · Lean 4.36 migration (opened and answered 2026-11-29)

Q-133…Q-140 close the 4.36 target, the comparator transition, Mathlib/corpus
compatibility, the bwrap sandbox, Lean Beam, rollback, and the acceptance gate.
Evidence: [[lean-4-36-migration-audit-2026-11-29]].

## Q · Quantum chemistry frontier (opened and answered 2026-12-18)

Research, code audit and the approved six-phase plan are summarized in
[`docs/quantum-chemistry-program.md`](../docs/quantum-chemistry-program.md) and
the local dossier `dev-docs/quantum-chemistry-2026-12-18/`. The operator
approved scope/assumptions/non-goals and decisions **D-01…D-08** (Q-141…Q-148)
on 2026-12-18; execution is in progress with no live QPU spend. The decisions
obey [[quantum-advantage-realism]] and
[[integration-topology-and-licence-discipline]].

## Closed

| # | Closed | Answer (one line) | Where it landed |
|---|---|---|---|
| **Q-148** | 2026-12-18 | **D-08:** no live QPU spend in C0–C2 (FakeMarrakesh/offline); C3 requires pre-registered budget, quota check and operator sign-off. | [quantum-chemistry-program.md](../docs/quantum-chemistry-program.md) §6·§8 |
| **Q-147** | 2026-12-18 | **D-07:** chemistry hazard/action/precursor safety gate + human escalation; no wet-lab automation; coordinate with BioAlign R-04. Gate module + MCP tool landed; mission-stage wiring pending. | [chemistry-threat-model.md](../docs/chemistry-threat-model.md), `kubona/chemistry/safety.py` |
| **Q-146** | 2026-12-18 | **D-06:** MLIP/QML optional sidecar only, pinned model hash/licence/SBOM, no default network, no Torch in core/bridge, advisory until anchored. | [chemistry-dependency-register.md](../docs/chemistry-dependency-register.md) |
| **Q-145** | 2026-12-18 | **D-05:** IBM-only live QPU for C0–C2; add QEC-chemistry simulator + resource estimator; defer live second provider to C3.7. | `kubona/chemistry/resource_estimator.py`, [quantum-chemistry-program.md](../docs/quantum-chemistry-program.md) |
| **Q-144** | 2026-12-18 | **D-04:** keep clean-room S-CORE/math regression tests; optional upstream `qiskit-sqd`/`ffsim`/Qiskit Fermions adapter only after timeboxed licence/SBOM/version review; they are absent and fail closed. | `kubona/chemistry/sqd_pipeline.py`, `kubona/mitigation/sqd.py` |
| **Q-143** | 2026-12-18 | **D-03:** core PySCF challenger ladder RHF/ROHF/UHF, DFT allowlist, MP2, CCSD/CCSD(T), CASCI/CASSCF (landed); CASPT2/NEVPT2/SHCI/TrimCI/DMRG/AFQMC optional fail-closed adapters. | `kubona/chemistry/challenger.py` |
| **Q-142** | 2026-12-18 | **D-02:** deterministic active-space selection/diagnostics by default; optional bounded LLM critic only proposes; unapproved policy change emits `protocol_diff` and blocks fold. | `kubona/chemistry/active_space.py`, `consistency.py`, `pkg/chemistryprotocol` |
| **Q-141** | 2026-12-18 | **D-01:** Kubona envelope remains canonical; add QCSchema/TREXIO/FCIDUMP export/import + QPUBench-compatible adapter. FCIDUMP/QCSchema export + artifact store landed; TREXIO absent refuses; import/round-trip remains C4.2. | `kubona/chemistry/export.py`, [chemistry-dependency-register.md](../docs/chemistry-dependency-register.md) |

| # | Closed | Answer (one line) | Where it landed |
|---|---|---|---|
| **Q-140** | 2026-11-29 | **Acceptance** requires 405/405 corpus (or accepted exclusions), all five kernels, `sorry`/wrong-statement rejection, hardened export replay, full test gate, and a tested rollback. Current: **405/405, 0 exclusions**. | [[lean-4-36-migration-audit-2026-11-29]] §Acceptance |
| **Q-139** | 2026-11-29 | **Rollback** is first-class: keep the 4.34.1 image/submodule and an env-selectable rail until 4.36 is green. | [[lean-4-36-migration-audit-2026-11-29]] §Rollback |
| **Q-138** | 2026-11-29 | **Lean Beam is an optional assistant sidecar**, not the verification boundary; its probes are not an OS sandbox. | [[lean-4-36-migration-audit-2026-11-29]] §Options |
| **Q-137** | 2026-11-29 | Use **two-stage verification** for the hardened Docker rail: build/export contained, replay the export with the trusted kernel; source-mode `bwrap` runs on Linux userns. | [[lean-4-36-migration-audit-2026-11-29]] §L4 |
| **Q-136** | 2026-11-29 | **Do not switch the default** until the full 405-challenge corpus and comparator gate pass. Measured **405/405**; the OAI solution build is not yet done. | [[lean-4-36-migration-audit-2026-11-29]] §Acceptance |
| **Q-135** | 2026-11-29 | **Mathlib `fc4f59e` (4.36.0)** is the first dependency pin; `openai/math` must be forked/overlaid because upstream is 4.34.1. | [[lean-4-36-migration-audit-2026-11-29]] §L2 |
| **Q-134** | 2026-11-29 | The **archived comparator is retired**; use in-core `lake comparator` / `lake check` with the bundled kernels. | [[lean-4-36-migration-audit-2026-11-29]] §Decisions |
| **Q-133** | 2026-11-29 | **Lean 4.36.0 is the migration target**; 4.37.0-rc1 is a release candidate and is not adopted. | [[lean-4-36-migration-audit-2026-11-29]] §Decisions |
| **Q-100** | 2026-11-29 | Treat **MLIP/GNN as an optional anchored screening worker**, never a replacement for exact chemistry. | [[kubona-platform-research-audit-2026-11-29]] §PRA-21 |
| **Q-99** | 2026-11-29 | Gate computational claims/manuscripts on an **artifact-reproduction verdict** in a pinned environment. | [[kubona-platform-research-audit-2026-11-29]] §PRA-14 |
| **Q-98** | 2026-11-29 | Build a **QEC decoder lab** and end-to-end resource estimator; no ML decoder without a measured win over PyMatching/BP-OSD. | [[kubona-platform-research-audit-2026-11-29]] §PRA-16/17 |
| **Q-97** | 2026-11-29 | Adopt **role-specific capability routing** with eval cards and fallback chains; one model for all roles is not acceptable. | [[kubona-platform-research-audit-2026-11-29]] §PRA-05 |
| **Q-96** | 2026-11-29 | Require **blind, order-swapped judge calibration**; never a single LLM judge as a gate. | [[kubona-platform-research-audit-2026-11-29]] §PRA-02 |
| **Q-95** | 2026-11-29 | Make **negative results first-class atoms** in the ledger, sampler, and datasets. | [[kubona-platform-research-audit-2026-11-29]] §PRA-08 |
| **Q-94** | 2026-11-29 | Add **BO/active selection in shadow mode**; promote only on measured uplift over random/golden-section. | [[kubona-platform-research-audit-2026-11-29]] §PRA-04 |
| **Q-132** | 2026-11-29 | Benchmark data keeps **licence/provenance per task**; no silent relicensing of CC-BY/CC-BY-SA/ODC-By content. | [[external-dependencies-audit-2026-11-29]] §Decisions |
| **Q-131** | 2026-11-29 | MADSci/ARES are optional **MIT sidecars**; Uni-Lab-OS is **not submodule-compatible** (GPL + proprietary drivers). | [[external-dependencies-audit-2026-11-29]] §Other options |
| **Q-130** | 2026-11-29 | Adopt **ASB** as pinned `submodules/asb` + `asb-lab` sidecar (replay/twin first). | [[external-dependencies-audit-2026-11-29]] §ASB |
| **Q-129** | 2026-11-29 | QPU experiments require **next-cycle or paid spend** with pre-registered seconds/claims; 19 s remaining is insufficient. | [[external-dependencies-audit-2026-11-29]] §QPU |
| **Q-128** | 2026-11-29 | ~~Keep comparator/toolchain at **4.34.1** until upstream comparator support.~~ **Superseded by Q-133/Q-134:** comparator support exists in 4.36; keep 4.34.1 only until the corpus gate passes. | [[external-dependencies-audit-2026-11-29]] §Lean; [[lean-4-36-migration-audit-2026-11-29]] |
| **Q-127** | 2026-11-29 | **Lean 4 compiler is not a submodule**; use `lean-toolchain` + pinned image. `submodules/math` is the formalization corpus and must be synced separately. | [[external-dependencies-audit-2026-11-29]] §Lean |
| **Q-126** | 2026-11-29 | External capability gaps (proof synthesis, advantage) are reported as **blocked**, never faked. | [[mission-mode-honest-limits-2026-11-29]] §Decisions |
| **Q-125** | 2026-11-29 | External benchmarks are **enablement gates**, not marketing; version/date must be recorded. | [[mission-mode-honest-limits-2026-11-29]] §Limit 6 |
| **Q-124** | 2026-11-29 | Oversight capacity is a **first-class stop condition**, measured in human minutes/approval load. | [[mission-mode-honest-limits-2026-11-29]] §Limit 5 |
| **Q-123** | 2026-11-29 | Portfolio selection is **multi-objective** (availability, novelty, feasibility, cost, evidence); no single score. | [[mission-mode-honest-limits-2026-11-29]] §Limit 4 |
| **Q-122** | 2026-11-29 | Advantage success requires **versioned instance + classical challenger + assumptions/CI**; otherwise `blocked`. | [[mission-mode-honest-limits-2026-11-29]] §Limit 2 |
| **Q-121** | 2026-11-29 | Proof success requires **kernel + formalization-faithfulness** checks. | [[mission-mode-honest-limits-2026-11-29]] §Limit 1 |
| **Q-120** | 2026-11-29 | Lean runs in a **sandboxed host/CI service**; the daemon remains Dockerless. | [[mission-mode-honest-limits-2026-11-29]] §Limit 1 |
| **Q-119** | 2026-11-29 | Mission state must become **server-owned**; the CLI is a client, not the source of truth. | [[mission-mode-honest-limits-2026-11-29]] §Limit 3 |
| **Q-118** | 2026-11-29 | Make **depth-vs-breadth budget allocation** a controller decision with an explicit, measured trade-off. | [[autonomous-scientific-mission-mode-2026-11-29]] §M1 |
| **Q-117** | 2026-11-29 | Use a **multi-agent hypothesis tournament** (generate/reflect/rank/evolve/proximity/meta-review) with bounded budget. | [[autonomous-scientific-mission-mode-2026-11-29]] §M5 |
| **Q-116** | 2026-11-29 | Mission safety reports **oversight capacity** and time-horizon/refusal calibration. | [[autonomous-scientific-mission-mode-2026-11-29]] §M6 |
| **Q-115** | 2026-11-29 | Lab/report claims must state **novelty class** and verification budget. | [[autonomous-scientific-mission-mode-2026-11-29]] §M7 |
| **Q-114** | 2026-11-29 | Advantage missions require a **classical challenger**, versioned instance, assumptions and statistical power. | [[autonomous-scientific-mission-mode-2026-11-29]] §M4 |
| **Q-113** | 2026-11-29 | Math missions require a **formalization auditor** in addition to Lean kernel acceptance. | [[autonomous-scientific-mission-mode-2026-11-29]] §M3 |
| **Q-112** | 2026-11-29 | Require an **integrity gate**: every claimed action/result resolves to recorded evidence; unbacked claims fail. | [[autonomous-scientific-mission-mode-2026-11-29]] §M0 |
| **Q-111** | 2026-11-29 | Adopt **external iterative-research benchmarks** (REE/ASB/SCI-AGENT-EXAM/AIRS) as enablement gates. | [[source-autonomous-science-frontier-2026]] |
| **Q-110** | 2026-11-29 | Enable autonomy only after a **long-horizon mission benchmark** and live kill-switch test. | [[autonomous-scientific-mission-mode-2026-11-29]] §M5 |
| **Q-109** | 2026-11-29 | Mission control is **server-owned**; the console only controls/observes it. | [[autonomous-scientific-mission-mode-2026-11-29]] §Target architecture |
| **Q-108** | 2026-11-29 | Mission completion requires a **signed evidence bundle**; prose synthesis is never success. | [[autonomous-scientific-mission-mode-2026-11-29]] §Safety invariants |
| **Q-107** | 2026-11-29 | Quantum-advantage missions require a **classical anchor + boundary benchmark**; otherwise `blocked`. | [[autonomous-scientific-mission-mode-2026-11-29]] §M4 |
| **Q-106** | 2026-11-29 | Math success requires a **kernel-checked proof**; signed comparator attestation alone is not proof. | [[autonomous-scientific-mission-mode-2026-11-29]] §M3 |
| **Q-105** | 2026-11-29 | High-risk plans and budget/risk gates remain **human-approved** in every mission mode. | [[autonomous-scientific-mission-mode-2026-11-29]] §Safety invariants |
| **Q-104** | 2026-11-29 | “Until achieved” is **bounded autonomy**: success evidence, budget, deadline, step cap, or honest blocker. | [[autonomous-scientific-mission-mode-2026-11-29]] §Safety invariants |
| **Q-103** | 2026-11-29 | A mission is a **first-class durable server object**, not a chat loop. | [[autonomous-scientific-mission-mode-2026-11-29]] §Mission object |
| **Q-102** | 2026-11-29 | Adopt **RT-01…RT-12** as a standing gate: fix critical/high findings before new features; Phase D tracks cleanup, stub truth, coverage, optional-SDK suites, and the Research Evidence console panel. | [[red-team-audit-2026-11-29]] §Remaining plan |
| **Q-101** | 2026-11-29 | **Hybrid inference:** NVIDIA cloud is the primary reasoning provider when `KUBONA_LLM_CLOUD=1`; oMLX/Ollama remain per-role fallback, local embeddings/ML, and the offline/air-gap profile. | [[kubona-platform-research-audit-2026-11-29]] §Hybrid |

| **Q-122** | 2026-12-13 | **I-13:** the deferred-program batch is reconciled (keep-conditional / track / retire); each conditional names its trigger. | [[frontier-decisions-2026-12-13-b]] |
| **Q-123** | 2026-12-13 | **I-14:** `submodules/math` stays an untracked stale mirror; Lean 4.34.1 stays default with 4.36.0 opt-in. | [[frontier-decisions-2026-12-13-b]] |
| **Q-124** | 2026-12-13 | **I-15:** ML self-reliance, mission mode and research frontier are in scope; unlisted work is out until added. | [[frontier-decisions-2026-12-13-b]] |
| **Q-125** | 2026-12-13 | **I-16:** Wave-I references were re-checked (arXiv 2507.00254 for I-05; mid-circuit mitigation superseded by exact QPD for D-08). | [[frontier-decisions-2026-12-13-b]] |

| **Q-119** | 2026-12-13 | **I-01:** no second quantum provider; every non-IBM vendor stays `catalog_not_wired` and is labelled as such. | [[frontier-scope-decisions-2026-12-13]] |
| **Q-120** | 2026-12-13 | **I-08:** retire `ifc-core` as a shipping dependency; `pkg/ifc` is the single integrity lattice. | [[frontier-scope-decisions-2026-12-13]] |
| **Q-121** | 2026-12-13 | **I-12:** x402 payments remain disabled; no UI or A2A default offers settlement. | [[frontier-scope-decisions-2026-12-13]] |
| **Q-93** | 2026-11-29 | Adopt **conformal/calibrated intervals as first-class evidence**; no claim without an interval and coverage card. | [[kubona-platform-research-audit-2026-11-29]] §PRA-01 |
| **Q-58** | 2026-11-12 | Console palette re-derived from Kubona-owned parameters (no relicensing): generator + WCAG/CVD gate, drift-checked in CI; reference project no longer named in code. | [[runtime-honesty-and-commit-policy]] §1 |
| **Q-59** | 2026-11-12 | Jobs with unknown vendor outcome get `OUTCOME_UNKNOWN`: non-terminal, non-live, reservation kept, never auto-retried, blocks deletion; exits only on vendor evidence or a signed evidence-stating operator resolution. | [[runtime-honesty-and-commit-policy]] §2 |
| **Q-60** | 2026-11-12 | Run-scoped allowances adopted (bounded, signed, expiring, auto-suspending; tainted turns excluded); implementation gated on review of the written threat argument. | [[runtime-honesty-and-commit-policy]] §3 |
| **Q-68** | 2026-11-29 | Manual **Quantum Dispatch** keeps its explicit in-form AP2 signer (human-priced, arbitrary program) and shares the same fail-closed predicates; automatic pulses and the gallery authorize only at the Action Gate. Unify only if a priced dispatch intent can be handed to the gate without inventing a campaign. | [[preview-gallery-audit-2026-11-29]] §Decisions |
| **Q-67** | 2026-11-29 | One user-facing name: **Preview Gallery** (nav, H2, palette, ⌘8); "Surface 9" and "Agent-to-User" removed from the UI, retained only as design-history tags. | [[preview-gallery-audit-2026-11-29]] §M0 |
| **Q-66** | 2026-11-29 | Gallery receipts are **campaign/session scoped only**; no lab-wide cross-campaign list in v1. | [[preview-gallery-audit-2026-11-29]] §M1 |
| **Q-65** | 2026-11-29 | Shadow tomography and manifold geometry stay **honest empty states with CTAs**; no Go endpoint is invented before a measured shadow/geometry backend exists (the Python `console_api` shadows route remains unserved). | [[preview-gallery-audit-2026-11-29]] §M2 |
| **Q-64** | 2026-11-29 | No QIR is served: the circuit widget is **"Compiled Quantum Circuit (OpenQASM)"**, derives T-count from recorded QASM statements, and keeps a labelled QIR path for a future served payload. | [[preview-gallery-audit-2026-11-29]] §M1 |
| **Q-63** | 2026-11-29 | Receipt hydration is a **client-side join** over `/api/jobs`, `/formal-verifications`, and `/api/qec/runs`; no new server projection, failed reads degrade to empty, polling refreshes visible surfaces. | [[preview-gallery-audit-2026-11-29]] §M1 |
| **Q-62** | 2026-11-29 | The gallery is **read-only for spend**: its card reports the proposal and gate decision and routes to the Action Gate; it never signs. The gate remains the single friction point for automatic pulses. | [[preview-gallery-audit-2026-11-29]] §M0 |
| **Q-92** | 2026-11-29 | Prefer **Apache-2.0/MIT** bases and datasets (Qwen3, Nomic, BGE-M3, MiniLM, PEFT, MLX); review Gemma/Llama terms before shipping derivatives. | [[kubona-ml-self-reliance-audit-2026-11-29]] §R0 |
| **Q-91** | 2026-11-29 | Adopt a **self-reliance scorecard**: roles local, neural embeddings, models in registry, measured uplift, cloud tokens avoided, offline pass. | [[kubona-ml-self-reliance-audit-2026-11-29]] §R7 |
| **Q-90** | 2026-11-29 | Use the **ledger/autoresearch flywheel**, but rewards come from measured verifiers only; no self-reported scores; diversity/collapse monitors and human gates. | [[kubona-ml-self-reliance-audit-2026-11-29]] §R6 |
| **Q-89** | 2026-11-29 | **No model without a held-out eval, regression set, blind pairwise comparison, model card, and rollback**; base+prompt baseline is mandatory. | [[kubona-ml-self-reliance-audit-2026-11-29]] §R2 |
| **Q-88** | 2026-11-29 | Put training in a **separate optional ML worker** (CPU in container, MLX host-native, optional GPU); no Torch/Transformers in core/bridge; explicit caps. | [[kubona-ml-self-reliance-audit-2026-11-29]] §Architecture |
| **Q-87** | 2026-11-29 | Default local runtime: **OMLX/Ollama/llama.cpp OpenAI-compatible** servers; MLX for Apple silicon; vLLM optional for GPU serving; no new mandatory core runtime. | [[source-local-ai-stack-2026]] |
| **Q-86** | 2026-11-29 | **LoRA/QLoRA adapters**, not full fine-tunes; prompt/RAG baseline first; ship only on measured uplift; base-bound, versioned, merge→quantize. | [[kubona-ml-self-reliance-audit-2026-11-29]] §R5 |
| **Q-85** | 2026-11-29 | Training data is **tenant-scoped and provenance-linked**; per-lab default, explicit grants for cross-lab, PII/secret scan, dataset hash + model card. | [[kubona-ml-self-reliance-audit-2026-11-29]] §R0 |
| **Q-84** | 2026-11-29 | Build **tabular first** (failure/cost/risk), then neural embeddings, then adapters, then GQE/RLVR; no frontier-LLM training. | [[kubona-ml-self-reliance-audit-2026-11-29]] §R3–R6 |
| **Q-83** | 2026-11-29 | **Local-first by default** for bounded roles; cloud is an explicit, metered teacher/fallback; the air-gap profile must work offline. | [[kubona-ml-self-reliance-audit-2026-11-29]] §R1 |
| **Q-82** | 2026-11-29 | Make the **Lacuna-vs-Kubona-sampler comparison a standing blinded benchmark** from the MVP (same rubric, diversity/quality/cost). | [[lacuna-alien-space-integration-audit-2026-11-29]] §L3a |
| **Q-81** | 2026-11-29 | Sampler training is **per-lab by default**; cross-lab only with explicit tenant grants; no aggregate/federated sharing without a written boundary. | [[kubona-alien-sampler]] §Privacy |
| **Q-80** | 2026-11-29 | MVP sampler corpus includes **completed + failed + cancelled + contested + retracted**, typed; negative results are first-class atoms. | [[kubona-alien-sampler]] §Representation |
| **Q-79** | 2026-11-29 | Gate Lacuna quantum retrieval with **domain precision@k targets, author identity from paper lists/OpenAlex, venue keys from paper records, and reported benchmark/resource coverage**; fail closed on mismatch. | [[lacuna-quantum-coverage-2026-11-29]] |
| **Q-78** | 2026-11-29 | Run **both** temporal validations: Lacuna pre-cutoff replay and Kubona ledger pre-cutoff campaign prediction. | [[lacuna-alien-space-integration-audit-2026-11-29]] §L4 |
| **Q-77** | 2026-11-29 | Start the quantum corpus with **QEC + VQE** seeds now; expand subfields only after the atom/eval spine is stable. | [[quantum-alien-space]] |
| **Q-76** | 2026-11-29 | Dual-use screening = **risk classifier + direction-level ethics review + pre-execution screen**; low availability is not a safety signal. | [[lacuna-alien-space-integration-audit-2026-11-29]] §L3a |
| **Q-75** | 2026-11-29 | Research Map lives as a **new proofs tab** plus embedded map context in Results Studio/Preview Gallery. | [[lacuna-alien-space-integration-audit-2026-11-29]] §L5 |
| **Q-74** | 2026-11-29 | Adopt **availability-adjusted discovery value + portfolio diversity** as official evaluation axes, with uncertainty and v1 targets. | [[availability-adjusted-discovery-value]] |
| **Q-73** | 2026-11-29 | Availability is **cognitive + execution/lab feasibility** (provider/budget/calibration), not cognitive only. | [[availability-adjusted-discovery-value]] §Execution |
| **Q-72** | 2026-11-29 | Do **both**: consume Lacuna's quantum-relevant proposals (labelled ML-calibrated) and build Kubona's own sampler (L3a, parallel). | [[kubona-alien-sampler]] |
| **Q-71** | 2026-11-29 | Use Lacuna's **quantum layer** (318 directions, 2,961 QEC papers, concepts) as the seed/navigation map, plus a Kubona corpus; do not wait for a perfect map. | [[lacuna-quantum-coverage-2026-11-29]] |
| **Q-70** | 2026-11-29 | Hosted retrieval is **default-off opt-in** with air-gap refusal and query redaction; local single-lab deployments may opt in explicitly. | [[lacuna-alien-space-integration-audit-2026-11-29]] §L0 |
| **Q-69** | 2026-11-29 | Integrate via a **Kubona `literature` MCP server over Lacuna's public API** (sidecar, cache, policy, source receipts); generic external-MCP federation is a separate program; do not nest the hosted MCP. | [[lacuna-alien-space-integration-audit-2026-11-29]] §Integration |
| **Q-61** | 2026-11-12 | Settings commit friction follows consequence: only device presentation saves instantly; egress/spend/reproducibility need a staged Save; loosening safety confirms; revisioned settings writes are a P0 precondition. | [[runtime-honesty-and-commit-policy]] §4 |
| **Q-50** | 2026-10-27 | Go SQLite is the single money authority for API/human/quantum dispatch; Python mirrors it; ledger v2 moves to integer micro-USD. | [[production-readiness-audit-2026-10-26]] |
| **Q-51** | 2026-10-27 | Auto-refund pre-vendor failures, keep post-vendor charges, operator-only partials; Go uses the vendor-pin state. | [[production-readiness-audit-2026-10-26]] |
| **Q-56** | 2026-10-27 | Cookie sessions are identity; the admin Ed25519 key is optional signing material; no baked bearer. Non-extractable WebCrypto custody landed 2026-10-28; a passkey ceremony is an optional upgrade. | [[production-readiness-audit-2026-10-26]] |
| **Q-49** | 2026-10-27 | Bridge stays on the private compose network with a shared token + HMAC session assertion; mTLS is deferred until an off-host topology exists. | [[production-readiness-audit-2026-10-26]] |
| **Q-52** | 2026-10-27 | Session import is operator-only and HMAC-signed; production refuses unsigned manifests, forged links, unknown types, and impossible spend. | [[production-readiness-audit-2026-10-26]] |
| **Q-53** | 2026-10-27 | A2A/x402 is disabled in production by default (`KUBONA_A2A_ENABLED=1` opts in); the self-signed local challenge is not a settlement rail. | [[production-readiness-audit-2026-10-26]] |
| **Q-54** | 2026-10-27 | Container isolation is mandatory in production (Docker; runsc optional); numpy/scipy remain allowed inside the container. | [[production-readiness-audit-2026-10-26]] |
| **Q-55** | 2026-10-27 | Live PySCF is authoritative and geometry-correct for anchors; a fixed table may only be a fallback where a live solver exists. | [[production-readiness-audit-2026-10-26]] |
| **Q-57** | 2026-10-27 | Production defaults to multi-lab auth reads; `KUBONA_SINGLE_LAB=1` explicitly declares the single-lab quickstart. | [[production-readiness-audit-2026-10-26]] |
| **Q-42** | 2026-10-26 | Go Orchestrator provides unified cold-audit flight recorder API (`GET /api/campaigns/{id}/flight-recorder`) returning terminal verdict, realized spend, and halt reasons in <200ms with React `FlightRecorderCard` console card; Rust `qir-core` retains compilation engine role. | [[agentic-memory-and-observability]] |
| **Q-43** | 2026-10-26 | Refused heavy multi-dialect MLIR compilation; adopted single Kubona QIR dialect lowered directly to native Rust `qir-core` with OpenQASM 3.0 parsing and LLVM IR bitcode generation. | [[agentic-qir-compilation]] |
| **Q-44** | 2026-10-26 | 4-tier failure taxonomy (`FailureClass`) with global intrinsic refutation blacklists and device-scoped $T_2$/topology hardware transfer priors implemented in `RefutedGenomeLibrary`. | [[autonomous-ansatz-optimization]] |
| **Q-45** | 2026-10-26 | Centralized single-tape autodiff via Python Bridge `DifferentiableQuantumTape` using PennyLane `default.mixed` for joint analytical parameter-shift gradient computation of $\nabla_\theta$ and $\nabla_\phi$. | [[differentiable-quantum-stack]] |
| **Q-46** | 2026-10-26 | Dual-model register allocation: `safe_288` (288-bit registers, 0.000% overflow guarantee) for production and `paper_256` (256-bit registers with tripwire failure budget accounting) for research reproduction. | [[divstep-packing]] |
| **Q-47** | 2026-10-26 | 3-seam IFC enforcement (query filtering, sub-DAG export join, admission egress) with strict fail-closed refusal (`deny-all`) for unmodelable policy prose and licenses. | [[confidentiality-lattice-provenance]] |
| **Q-48** | 2026-10-26 | gVisor `runsc` container sandbox runtime with dropped capabilities, process group `killpg` on timeout/cancellation, and 0600 Unix Domain Socket IPC attestation. | [[secrets-and-workload-isolation]] |
| **Q-27** | 2026-10-26 | Git history scrub executed via `git filter-repo --path dev-docs --path .obsidian --invert-paths --force`; 0 residual objects across all branches, `credential.helper=store` dropped, rewritten history pushed, and branch ruleset re-enabled. | [[risks]], [[kubona]] |
| **Q-01** | 2026-10-04 | `platform/` is the production tripartite implementation: Go Orchestrator (`platform/core`) handles multi-agent tribunals, loops, concurrency, and SQLite persistence; TypeScript/Next.js (`platform/console`) provides the 8 dynamic observatory surfaces and WebCrypto Ed25519 signing; Python bridge (`platform/bridge`) handles PySCF ab-initio quantum chemistry, Qiskit Aer, and QPD circuit cutting via gRPC. Settled 2026-10-26: v1 scope explicitly bounds to 5 executable backends (local, Aer, IBM, Quantinuum, D-Wave) and 4 core modalities (expanded to 25 `experiment-result-v1` kinds by 2026-11-28, including custom STO-3G/BFGS geometry, `quimb` DMRG, 2D TFIM dynamics, exact finite-prefix conjecture discovery, and the six QEC kinds (`qec_code_eval`, `qec_distance`, `qec_memory_sim`, `qec_campaign_a/b`, `qec_magic_state_search`)); unwired providers, periodic crystals, and unsloth weight retraining remain deferred to v2. | [[overview]], [[roadmap]], [[implementation-gaps]], [[kubona]] |
| **Q-38** | 2026-10-26 | Unified single-book session budget ceiling ($150 default) with sub-category spend tagging (`media_atlas` vs `quantum_qpu`); no separate media quota subsystem. | [[observatory-plan-gap-audit-2026-10-23]] |
| **Q-39** | 2026-10-26 | Looking is free for cached views ($0.00 when `depth_asset_id` or manifest view exists for session); fresh synthesis/chisel bills $0.50. | [[observatory-plan-gap-audit-2026-10-23]] |
| **Q-40** | 2026-10-26 | Session-level Ed25519 mandate with high-watermark escalation (jobs > $10.00 or external jurisdiction require single-job mandate card; subcircuits execute under session ceiling). | [[quantum-hardware-gaps-2026-10-24]], [[cost-governance]] |
| **Q-41** | 2026-10-26 | Automatic 100% spend release on system failure; discretionary refunds require Tenant Admin Ed25519 signature within 72h window; partials permitted bounded by reserved amount. | [[quantum-hardware-gaps-2026-10-24]] |
| **Q-06** | 2026-10-08 | Mathematics: Epistemic curvature is formalized via the Riemannian Fisher–Rao information metric tensor $g_{\mu\nu}(\vec{\theta})$ and Ricci curvature tensor $R_{\mu\nu}$, driving autonomous curiosity along epistemic geodesics toward regions of maximal informational entropy reduction. | [[epistemic-curvature]] |
| **Q-15** | 2026-10-04 | Cost pre-flight error & execution protection enforces a 4-tier fallback hierarchy (Local Simulator -> Cloud Aer -> Qiskit Runtime/Braket -> Neutral Atom), capped at a $150 hard ceiling with automatic abort upon estimate divergence. | [[cost-governance]], [[spend-mandates-and-delegation]] |
| **Q-16** | 2026-10-04 | Local LLMs (oMLX port 8787) and simulators run air-gapped without API keys; external provider credentials are strictly isolated via OpenBao sidecar / scoped environment injection, never committed to git or exposed to agents. | [[openbao]], [[integration-topology-and-licence-discipline]] |
| **Q-18** | 2026-10-08 | Experiment is formalized as a typed hypothesis tuple $\mathcal{H}$, compiled through a 5-stage pipeline, bounded by a Fisher information stopping rule ($\mathbb{E}[\mathcal{I}_{\text{Fisher}}] \le \lambda_{\text{AP2}} \cdot \frac{d\text{Cost}}{d\text{Step}}$), with negative results stored as first-class cryptographic refutation certificates. | [[epistemic-continuum-and-ontology]], [[epistemic-information-lifecycle-and-memory]] |
| **Q-21** | 2026-10-04 | First sanctioned runs execute credential-free on local Qiskit Aer density matrix simulator and PySCF FCI classical anchor; real QPU hardware execution is gated behind human AP2 cryptographic mandate cards signed via WebCrypto. | [[quantum-cloud-pricing]], [[quantum-advantage-realism]] |
| **Q-22** | 2026-10-04 | Human surface and orchestrator standardized on **TypeScript (Next.js/React) + Go**: TypeScript delivers React Flow node canvases, Yjs multiplayer presence, and deep DOM paper selection; Go delivers lightweight concurrency (goroutines/channels) for thousands of agent loops and container orchestration; Python handles Quantum/AI runtimes via gRPC. Dart/Flutter prototype scaffold retired. | [[ui-ux-vision]], [[protocol-strategy]] |
| **Q-25** | 2026-09-29 | *(Superseded 2026-10-26 by Q-27: repository flipped **public**.)* Privacy is a **decision, not drift**: the repo stays private while the blueprint is being designed, because a public repo without a settled direction invites contributions the project cannot direct — so the flip is gated on the blueprint becoming *contributor-legible* (Q-01 plus enough of the method layer to say what to build first), not on Phase 0 and not on a date. Apache-2.0 at publication stands. | [[kubona]] §Posture; residual history work → Q-27 |
| **Q-10** | 2026-10-09 | Autonomy ladder is **L0 observe/suggest → L1 simulator-only (default) → L2 capped-QPU (mandate per job) → L3 program envelope**, enforced live at every dispatch entry with ledger-sealed admin-signed grants/revocations (no cached grants). | [[cost-governance]] |
| **Q-12** | 2026-10-09 | Delegation chain rules: scopes narrow only (server-resolved, never client-claimed), depth cap 2, revocation propagates (revoked parents spawn nothing, in-flight runs fence), tenant revocation aborts the lab's jobs; execution runs in per-tenant `a2a-delegation-<tenant>` sessions. | [[spend-mandates-and-delegation]] |
| **Q-13** | 2026-10-09 | Tenant := **lab** (billing/credential/ceiling boundary; operator ruling); admin is the lab operator's Ed25519 key (challenge-response `kubona_session` cookie landed in A1–A4, 2026-10-17), local keypairs first with IdP deferred to Phase 4; human lab membership is Phase-4 work, agents are never tenants. | [[user-identity-and-profiles]] |
| **Q-29** | 2026-10-09 | Target **MCP spec 2026-07-28** (venv already on SDK 2.3.0); tasks-extension opportunistic with polling normative, MRTR for approvals; A2A adapter first, enforcement in Go core rail only. | [[mcp-and-context-flooding]] |
| **Q-30** | 2026-10-09 | Posture: **encapsulate** vendor MCP suites as downstream provider plugins beneath the governance plane (vault-leased creds, admission gate, anchored results); raw agent→vendor paths refused by design. | [[qiskit-mcp-servers]] |
| **Q-11** | 2026-10-09 | Burden-scaled approval packets: full schema (cost bound + budget left, blast radius, reversibility, evidence, alternatives, expiry, single-use nonce) via MRTR elicitation retry in the gateway plus ApprovalPacketCard in the console approve flow; risk-tiered prompting rules. | [[cost-governance]] |
| **Q-28** | 2026-10-09 | No namespace move: coupling measured one-directional (edge → core); contract enforced mechanically by Go + Python architectural fitness tests in CI. | [[protocol-strategy]] |
| **Q-24** | 2026-10-10 | Operator chose C: vendor-maintained sidecar providers; SDK conformance suite is the Phase-4 gate artifact. | [[roadmap]] |
| **Q-23** | 2026-10-10 | Dormant by design: x402 machinery exists but settlement is local-only and unstaffed; activation needs a Phase-5 staffing + chain decision recorded here. | [[agent-resource-economy]] |
| **Q-17** | 2026-10-10 | CORE, not v2: loop runs green + 3 surfaces exist; every discovery page assigned CORE-SURFACED / CORE-ENGINE / VISION in place, no file moves. | [[science-discovery]] |
| **Q-26** | 2026-10-10 | Licence-clean only (_meta licence gate, fail-closed with per-file reasons); good answer = declared invariant satisfied on simulator, no LLM judging. | [[evaluation-and-benchmarks]] |
| **Q-19** | 2026-10-10 | Per-source fetch/cache/quote/redistribute table verified against primary TOUs; arXiv 3s throttle + export host + polite-pool mailto enforced in fetchers; licenses flow into ledger records. | [[science-data-integrations]] |
| **Q-20** | 2026-10-10 | Manifest kubona-pack/v1 (semver, anchor-required, capabilities, evidence reqs); Ed25519 owner signatures; kubona.*-only generator allowlist; registry-file revocation. | [[quantum-domain-packs]] |
| **Q-31** | 2026-10-10 | Containerized lake under memory/swap/CPU/PID caps + timeouts, pinned toolchain image, AST fallback with reason; proof failures never mask as AST passes. | [[lean4]] |
| **Q-14** | 2026-10-10 | Yes where measurable: canary verifies declared qubits + calibration against live plugin reports within tolerance; mismatch fails the canary; unmeasurable reads unknown, never pass. | [[provider-capability-schema]] |
| **Q-02** | 2026-10-10 | Five load-bearing constraints marked `settled` with written rationale (licence, advantage-realism, mandates, cost-governance, continuum); criterion: test-enforced + depended upon. | [[overview]] |
| **Q-03** | 2026-10-10 | No new `claim` page type: claims live as concept sections backed by ledger claim records + ScientificClaim schema; taxonomy cost exceeds benefit. | [[index]] |
| **Q-07** | 2026-10-10 | Kept distinct, not merged: money-gate vs result-repair vs publishability-prediction; fidelity refusal now enforced in both admission paths. | [[fidelity-accounting]] |
| **Q-09** | 2026-10-10 | Mutable set = §13 write scope only, enforced by a versioned registry checked at propose time; widening needs a trusted admin signature, and compiler/MCP/security/ledger are unwidenable by any signer. | [[meta-search-and-self-evolution]] |
| **Q-04** | 2026-10-10 | Allowed vocabulary: 12 permitted reporting verbs, banned hype terms, required qualifiers (anchor, provenance, falsification criteria), credibility field {rho, tier, refs}; enforced fail-closed in `ScientificClaim`. | [[quantum-advantage-realism]] |
| **Q-05** | 2026-10-10 | Operational: 3-state axes, `ClaimCredibilityWavefunction.evaluate` over evidence signals, `ClaimRecord` ledger payloads, rho-gated assertion; worked H2 VQE example with real anchor numbers green. | [[claim-credibility-wavefunctions]] |
| **Q-08** | 2026-10-10 | Not competitors but axes: five rings = architecture, discovery 7-stage = lifecycle traversal, §11/§13 = Ring-2/Ring-4 engines; new loops must state traversed rings. | [[five-ring-research-loop]] |
| **Q-33** | 2026-10-12 | Mutator, not removal: `POST /api/tenants/status` flips active ↔ suspended; suspension freezes spend-affecting actions while the admin keeps reactivation + key rotation; enforced in `verifyAdmin`, live-proven both directions. | [[user-identity-and-profiles]] |
| **Q-34** | 2026-10-12 | Dormant by design (x402 precedent): pgvector sidecar is complete but constructed by nothing; labelled in-code with activation criteria; `TestPostgresStoreDormantContract` pins unconfigured + fail-closed. | [[agentic-memory-and-observability]] |
| **Q-35** | 2026-10-12 | Premise was stale — already exposed: `POST /api/a2a/v1` serves external JSON-RPC (card, status, x402-gated submit) on the same ledger-bound executor and tenant rules; proven live, claim corrected, no transport work. | [[a2a]] |
| **Q-32** | 2026-10-12 | Lint taught the rule: `status: open-question` requires a row in A–E (index presence insufficient); enforced in `scripts/wiki-lint.py --strict`, negative-tested; rule recorded on [[index]], which no longer enumerates closed rows (Closed table is the single source). | [[index]] |
| **Q-36** | 2026-10-23 | `dev_inspect` for beta (operator ruling; account-level retention control + training opt-out pending operator check); production gets its own review with purge wiring (P1). | [[observatory-lens-audit-2026-10-23]] §6 |
| **Q-37** | 2026-10-23 | Yes: cover-cropped exact-1280×720 canvas snapshot rides inline base64 to a project asset, then an assetId frame ref; missing/unreadable capture still fail-closes. Landed + mock-tested, zero live spend. | [[observatory-lens-audit-2026-10-23]] §5 |

> **Execution follow-ups (closed 2026-12-16, not design questions):** the five
> Wave K items from the 2026-12-13 live audit — queue executor coverage (K-06),
> per-type worker health (K-07), copilot retry-final-answer (K-08), hosted live
> sweep (K-09), and CI-only visual baselines (K-10) — all closed; see
> [[remaining-work]] for the closure record and residual operator/hardware
> items. They were implementation leftovers with acceptance tests, not forks in
> the blueprint.

## Reading order for a new session

1. **This page** — find the question you can actually answer today.
2. [[overview]] for the synthesis; [[roadmap]] for phases read as *acceptance criteria*, not progress.
3. [[integration-topology-and-licence-discipline]] and [[quantum-advantage-realism]] — the two standing policies.
4. The page for your question. Open [[implementation-gaps]] only when the question is about the prototype.

## When a question closes

1. Write the answer **on the concept page it belongs to**, not here.
2. Flip that page `status: open-question → adopted` — or `settled` if it is now a constraint others must obey.
3. Move the row to a `## Closed` section here with date + one-line answer + link.
4. Append `## [YYYY-MM-DD] question | Q-NN — <one line>` to [[log]].

