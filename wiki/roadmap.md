---
type: roadmap
date: 2026-08-16
updated: 2026-12-20
tags: [kubona, plan, lean4]
sources: [source-gap-analysis-plan, source-openai-math-corpus, source-lean-4-36-release-2026-11-29]
status: living
---

# Roadmap — Kubona Phases & Acceptance Gates

> ## How to read this page (current: 2026-12-20)
> **These are acceptance criteria for the blueprint, not a progress bar.** A phase gate
> marked *proven* means a prototype test exercises that mechanism and passes — most of
> them on simulators, a weaker evidence class than the gate text demands. Current
> blueprint census: **211 pages**, `settled` 6 · `adopted` 77 · `candidate` 15 ·
> `tracked` 73 · `reference` 12 · `source` 18 · `living` 10, **0 `open-question`**
> ([[index]] §status legend). Read it as *decidedness*, never as completion.
>
> **Prototype state (2026-12-20, live-audit remediation L-01…L-11):**
> generated counts in `docs/repo-counts.md` (**227** HTTP route patterns,
> **303** OpenAPI paths / **362** operations, **62** Go packages / **1,618**
> Go tests, **317** Python + **10** bridge test files, **239** console test
> files / **1,366** cases, **36** Rust tests, **9** MCP servers / **96** tools,
> **213** wiki pages, ledger schema **37**). Production MCP service scopes and
> background token rotation, real-bridge chemistry envelopes, shared offline
> claim policy/publication self-check, host-alias local LLM discovery/doctor,
> full OpenAPI route coverage, fidelity freshness/alias honesty, typed
> `needs_evaluation` routing, and quiet anonymous local-private Console are
> implemented with real-path tests ([[live-audit-remediation-plan-2026-12-20]]).
> The PQC/security program and 170-item production-completion program remain
> closed; the live Compose deployment still needs the L-04 preserve/archive →
> deploy green `develop` commit → `local-deployment-check.sh --expect-single-lab`
> step. Remaining external residuals are operator-owned R2 hardware
> (`0.193 mHa` open, no spend), D-05 second modality, external datasets/
> publication evidence, true multi-node transport, PCM/nonadiabatic/state-
> tracking/nuclear-quantum features, and manual/visual a11y evidence. See
> [[security-and-pqc]], [[post-quantum-cryptography-guide]],
> `docs/crypto/PQC_GUIDE.md`, [[ibm-heron-hardware-readiness-2026-12-14]],
> and [[production-completion-and-live-audit-2026-12-13]].
>
> ⚑ Cross-platform & test-lane note (2026-12-17): the sandbox isolation
> boundary is documented and checked across hosts — Linux native or a Linux VM
> (Lima/Colima on macOS, WSL2 on Windows) with Docker Engine + gVisor `runsc`;
> Docker Desktop direct is explicit development `runc` fallback only. See
> [[cross-platform-sandbox-hosts]], `docs/local-deployment.md`, and
> `scripts/sandbox-host-check.sh`. Python exhaustive paper-scale tests are split
> by path in CI and documented in `docs/testing.md`; heavy tests use lazy
> `b.iter_ops()` rather than per-trajectory `b.emit()`.
>
> **Previous snapshot (2026-12-16, `994ebf84` on `develop`):** **200** route
> patterns / **234** OpenAPI paths / **280** operations, **60** Go packages /
> **1,543** Go tests, **269** Python + **10** bridge test files, **235** console
> test files / **1,315** cases, **36** Rust tests, **9** MCP servers / **69**
> tools, **210** wiki pages, ledger schema **35**; closed PQC program and same
> release dry-run/gVisor smoke; `main` was still at `687b5889`. Historical.
>
> **Historical note.** The 2026-08/09 phase-status blocks below (including the
> “159 Python + 3 Rust tests”, “1 settled against 25 adopted”, and “CI never green”
> statements) are records of the Python-scaffold era, not current state. The repo is
> public since 2026-10-26; the hosted gate has been green since 2026-09-27 and at every
> recorded release gate since. The 2026-10-17/2026-10-26 updates below are also dated
> snapshots.
>
> ⚑ Plan update (2026-12-04): the fresh audit at `c3a95a84` found the biggest
> problem is not a missing feature but client-settable trust signals, plus an
> absent copilot lifecycle, missing statistical safeguards, and a toy science
> target. The successor plan is [[kubona-ultimate-enhancement-plan-2026-12-04]]
> (P0 trust → P1 lifecycle/reliability → P2 prereg/FDR/baseline/novelty → P3
> EIG/beliefs/review→tasks/taste → P4 real target + external benchmarks → P5
> provenance-first UI → P6 paper mission/publication → P7 safety/ops). That plan
> landed through 2026-12-13; at that date the five Wave K follow-ups from the
> live audit were open, and K-06..K-10 closed 2026-12-16. Read this roadmap as
> historical sequencing.
>
> ⚑ **Live functional audit and remediation plan (2026-12-20):** the real-runtime audit of the running
> Compose stack and fresh isolated HEAD found core science/console rails working but production MCP
> gateway tool authorization/token rotation broken, two chemistry routes failing at the real bridge
> envelope, offline SQD claimability inconsistent with Console/publication verifiers, stale polluted
> live deployment (`39869a46`, `multi_lab` vs declared single-lab), Compose local-LLM reachability gap,
> 25 chemistry routes missing from OpenAPI, stale-calibration fidelity ADMIT, missing eval routing
> bootstrap, and anonymous local-private browser 401 noise. See [[live-functional-audit-2026-12-20]]
> and the sequenced L-01…L-11 work packages in [[live-audit-remediation-plan-2026-12-20]]; no QPU/cloud
> spend and existing external blockers unchanged.

> ⚑ **Quantum chemistry frontier plan update (2026-12-18; refined for review):**
> a code audit plus online/Lacuna research (dossier
> `dev-docs/quantum-chemistry-2026-12-18/`, durable summary
> [`docs/quantum-chemistry-program.md`](../docs/quantum-chemistry-program.md))
> found the chemistry rail is real but narrow: four named molecules for
> VQE/PES/excited/reaction/geometry, manual active spaces in generic VQE, a
> 256-determinant S-CORE SQD prototype, mostly H₂-scale QEM evidence (R2 still
> 0.193 mHa open), IBM-only live hardware, no chemistry-level provenance/
> QCSchema/TREXIO artifacts, and no Chemistry Studio. The frontier moved to
> SQD/SKQD quantum-centric supercomputing, embedding/active-space automation,
> early-FT/QEC chemistry, periodic materials and dynamics, with strong classical/
> ML challengers. The refined six-phase plan (C0–C5) adds: chemistry contracts/
> provenance/replay; general molecule/PES/excited/reaction/geometry paths +
> classical challenger ladder + active-space workbench; frontier SQD/SKQD/
> embedding/environment/periodic/dynamics/resource estimation; QEM benchmark
> matrix + break-even cost gate + modality/QEC-chemistry decision; chemistry
> data/ML/deterministic agent harness/safety; Chemistry Studio + publication +
> public benchmark/capability matrix. Review gate: scope/non-goals and decisions
> **D-01…D-08** (Q-141…Q-148) were **approved 2026-12-18** with no live QPU
> spend in C0–C2; execution is in progress in the working tree (C0 contracts +
> C1 core landed; partial C2/C4 slices: offline SQD N2 active-space test,
> periodic toy-model `periodic_band_gap`, resource estimator, benchmark
> registry, chemistry safety screen; further bounded C2–C4 pass adds ExtSQD/
> TrimSQD, offline QSE multi-root, fragment embedding, vibrational Hessian,
> QEC-chemistry simulation, worker protocol, offline QEM matrix/archive/guards,
> dataset register, MLIP active learning, bounded harness/templates, chem-bio
> lead, shared chemistry safety contract wired into Go missions, hardware SQD
> parent fields, 84 MCP tools). Full traceability/threat-model/rollback/
> readiness appendix is local dossier `08`; implemented-vs-remaining state is
> `docs/quantum-chemistry-program.md` §8. **2026-12-19 fifth continuation:**
> self-consistent DMET with FCI/CCSD impurity, all 11 QEM matrix methods executed
> (QSE/SQD on an H2 active-space benchmark), bounded parallel/HPC-command worker
> batch, and a bounded plane-wave Kohn-Sham LDA band-structure solver (95 MCP
> tools; plane-wave total energy/Ewald explicitly null). Subsequent slices add
> IEF-PCM vibrational/AIMD support, adiabatic TDA/TDHF excited-state AIMD,
> GIAO-RHF NMR shielding, neutral-cell plane-wave Ewald total/free energy,
> open-shell single-/multi-fragment DMET, and a validated 3D geometry/real
> MO-grid orbital view in Chemistry Studio plus gas-phase SA-CASSCF FSSH surface
> hopping plus opening full-space ADAPT to bounded open-shell sectors
> plus caller-supplied s-wave nonlocal plane-wave projectors (96 MCP tools).
> plus bounded distributed matrix-free Lanczos worker diagonalization (96 MCP
> tools). **2026-12-20 continuation:** open-shell generalized spin-orbital CCSD
> DMET impurities with raised <=20 spin-orbital / <=2048-determinant caps,
> l=0..3 solid-harmonic plane-wave projectors, deterministic FSSH ensembles <=8
> and Langevin thermostat, open-shell RHF/ROHF CASSCF active-space candidates,
> and Chemistry Studio PBC/plane-wave cell builders with system-coupled run
> titles (96 MCP tools). PCM DMET, PCM/nonadiabatic excited-state gradients,
> state tracking, nuclear quantum sampling, l>=4 projectors/materials data and
> external evidence remain fail-closed/external. No “first-in-history” claim is made
> until its evidence gates pass. Read this block as an addition to
> the existing phases, not a repeal of [[quantum-advantage-realism]] or the
> P0–P6 gates below.

The working implementation plan for Kubona. Phase content, exit criteria, and team shape
trace to §§7–8 of [[source-gap-analysis-plan]], with the §11.5 (autoresearch engine) and
§12.7 (x402) roadmap revisions folded in. **Task ordering, dependency chains, gate
structure, and tracking mechanics below are maintainer synthesis** derived from those
sections. Total ~30 weeks to Phase 4 release-readiness; Phase 5+ is continuous scale +
business-model work, and **Phase 6 (Weeks 37+) adds the Science Discovery & Collaboration
layer** (maintainer synthesis).

## How to use this page

- Every phase ends in an **exit criterion = go/no-go gate**. Do not start the next phase
  until the gate is met; record the result (pass / fail + reason) in [[log]].
- This page stays mirrored to the source plan; when the source's plan changes, update this
  page and log the change.
- Details live on the linked pages ([[cost-governance]], [[qir-mlir-compilation]],
  [[karpathy-autoresearch]], …); this page is the sequencing, not the design.

## Sequencing principles (why the phases are ordered this way)

1. **Functional product first** (§9) — build a working core before process, governance, or
   monetization. This single rule drives every "deferred by design" line below.
2. **Cheap now, expensive later** (§4.7, §12.7) — three designed-in-early, deferred
   activations: PQC transport swappability (design P0 → harden P3), x402-compatible payment
   interface (design P1 → activate P5), plugin provider trait (architecture P0 → new
   providers P2).
3. **Open-first, no closed dependencies** (§2.10) — Apache-2.0 from day one; open-source
   components only; [[qbraid]]/[[strangeworks]] are references, never load-bearing.
4. **De-risk with existing assets** (§8) — Milimo Quantum's HAL/agent-mesh and Finance
   Claw's two-stage approval de-risk P0–P1 — *but* those claims are single-source and must
   be validated against the real codebases first ([[mainza-milimo-foundation]]).
5. **Cost governance is non-optional rail** (§2.5) — exists from Phase 1, never deferred.

## Phase gates at a glance

| Gate | When | Verdict asked (from the source's exit criteria) |
|---|---|---|
| **P0 gate** | Week 4 | Simulator job end-to-end via MCP with a provenance record written, open-source deps only |
| **P1 gate** | Week 10 | VQE loop runs on a real QPU with budget enforced + every step provenance-logged |
| **P2 gate** | Week 16 | A human watches *and interrupts* an in-flight multi-hour hybrid loop from the console |
| **P3 gate** | Week 22 | Third-party gateway security review passes; canary CI caught a real regression in staging |
| **P4 gate** | Week 30 | Public repo + documented plugin API; third-party provider integration merged; Search Mode beats a hand-designed baseline (in simulation) |
| **P5 gate** | 31+ | Multi-tenant scale + monetization rail live (business-model exploration, §12.7) |
| **P6 gate** *(synthesis)* | 37+ | A lab runs the full discovery loop — literature ground → experiment → structured report → archived library entry — using user- and agent-created workflows, every claim tracing to a ledger record or citation |

> ⚑ Gate-status readout (2026-10-29, in-repo evidence only — nothing here upgrades the 2026-08/09 simulator-era blocks above):
>
> | Gate | Verdict | Evidence (in-repo) |
> |---|---|---|
> | P0 simulator+MCP+provenance | **PASSED** (simulator class) | Gate test green end-to-end over stdio MCP, 13 tests ([[log]] 2026-08-16 impl). |
> | P1 VQE on real QPU, budget+provenance | **PARTIAL** | Proven: budget-enforced, mandate-gated, provenance-logged real-QPU execution — Bell on `ibm_marrakesh` 2026-10-28 ([[ibm-quantum-platform]]) and governed-rail Bell to `ibm_fez` with estimate→settle reconciliation 2026-10-29 ([[production-readiness-audit-2026-10-26]] Phase 8). Missing: no VQE loop has run on a QPU — do **not** read this gate as passed. |
> | P2 human watch+interrupt from console | **PARTIAL** | Proven: watch/interrupt over MCP in simulation ([[log]] 2026-08-17); cancel wired through the console dispatch surface with vendor recall, hermetic ([[quantum-hardware-gaps-2026-10-24]] R-33). Missing: no recorded interruption of a multi-hour hybrid loop by a human from the console. |
> | P3 third-party review + staging canary catch | **OPEN** | Mechanism exists (review package, canary with injected-regression proof, [[log]] 2026-09-29). Missing: Round-2/3 were independent in-repo audits, not third-party-human review; no real provider-side regression caught in staging is recorded. |
> | P4 public repo + outside provider + Search Mode | **PARTIAL** | Proven: repo public (Q-27 closed 2026-10-26; "now-public" [[log]] 2026-10-23); Search Mode beat a hand-designed baseline in simulation, simulator-era ([[log]] 2026-08-17); SDK conformance suite built as the Q-24-C gate artifact ([[log]] 2026-10-10). Missing: no merged outside/third-party provider ("no true external sidecar"); no library entry through the full simulator→approval→hardware pipeline; no correctness-harness staging catch recorded. |
> | P5 multi-tenant scale + monetization live | **OPEN** | Tenant-scoped ledger + per-tenant sharding landed ([[production-readiness-audit-2026-10-26]] Phase 7); x402 dormant by decision (Q-23, Q-53). Missing: multi-tenant deployment proof and a live monetization rail. |
> | P6 lab runs the full discovery loop | **PARTIAL** | The real chemistry/QAOA/spin-chain/excited/reaction rail folds measured jobs; `/api/discovery/run` plans and sequences bounded real jobs; exact finite-scope conjecture jobs exist; and a governed spin-chain hardware parent executed on `ibm_fez` (negative accuracy result, not claimable). Missing: the old simulator-era `DiscoveryCampaign` is still a toy harness; no recorded lab run of ground→real experiment→report→archive with every claim ledger-traced; hardware spin-chain accuracy and general-molecule chemistry remain open. See [[core-scientific-capability-gaps]]. |
>
> Post-audit modern leg: the classical-anchor half is now live PySCF (Q-55; [[production-readiness-audit-2026-10-26]] P0-8) and real-QPU Bell execution with budget settlement is proven (P1 row); a VQE-vs-FCI Ring-1 claim-collapse run is not recorded. CI is green under branch protection (runs `40455512876`, `40467016495`, `40803947946` in [[log]] and the audit execution record).
>
> ⚑ Gate-status update (2026-11-10, `119749e` / `de3428c`):
> - **P1 (QPU execution + budget + provenance):** Upgraded evidence — `docs/live-qpu-2026-11-09.md` records completed governed `ibm_fez` runs for **4-iteration SPSA hardware-in-the-loop VQE** (`da0b1703`, 9 QPU batches, `-1.1254 Ha`, `11.9 mHa` delta), **ZNE VQE** (`5f0064eb`), **active-space LiH** (`1b6bb0ec`), **HILO QAOA** (`7014cd0c`), and **`spin_chain_hardware`** (`1ad0e5fb`, TFIM `n=3`, `-2.278125` vs `-3.00902212`). Budget holds, live calibration freshness, and signed receipts executed end-to-end on Open Plan (`$0.00`); `claimable:false` holds honestly because shot/hardware noise exceeds the 1.6 mHa chemical-accuracy gate. `hardware_pes` is implemented and tested, awaiting its first live QPU run. Still `PARTIAL` pending chemical-accuracy QPU acceptance (and paid-tier invoice if desired). **2026-11-25 R2 audit:** the Phase-4B ZNE interval tightened to ±11 mHa but the point stayed 2.743 mHa and the raw/ZNE difference CI overlapped; the scale axis mixed global and local folding. The prototype now enforces a single all-gate axis, per-scale retention, and fail-closed adequacy/difference gates ([[hardware-validation-r2-2026-11-25]]). The prior 1.4 RU window was consumed; the corrected axis then ran on hardware (2026-11-26, 3.799795 RU): axis valid, but ZNE points were 7.365 / 0.483 / 5.595 mHa, the model was inadequate, the paired difference CIs overlapped, and two identical `ibm_fez` runs differed by 5.112 mHa. R2 remains `PARTIAL`/not achieved by ZNE. A same-batch **QWC + live 4×4 readout + `Z2` + ODR CDR** pilot then ran four times on `ibm_fez` (`C1`–`C4`): model adequacy (`χ²_red = 0.426–1.232`) and raw separation (`6.4–12.8σ`) are solved and reproduced, `C1`/`C3` passed 40/40, and `C3+C4` pool to `|Δ| = 1.515 ± 2.280 mHa`; strict consecutive single-job `≤ 1.6 mHa` reproduction remains `0.193 mHa` open. **0.384519 RU / 19 s remain**; no further QPU spend this period. The Frontier QEM suite (Givens/LUCJ, ISA-RZ CDR/vnCDR, VD/EV+M3, M3+CVaR, NoiseLearnerV3 PEA/PEC, SQD/QSE, 1/2-RDM purification, Power Gate/AUTO) is landed and offline-validated (18/20 Heron seeds; VD 11.6× deep-error suppression).
> - **P2 / Human Console surface:** Expanded through the **Experiment & Discovery Lab** modal (`Cmd+E` / `Ctrl+E`), `HardwareLaunchPanel`, `DiscoveryProtocolPanel`, `ResultsStudio` SVG series `<Chart>` plots and pre-claim reports, native `<dialog>` dismissal, `startViewTransition`, IME guards, and SSE invalidation across **142 modeled / 14 client-only / 0 unmodeled** contracts (`121` schemas, `130` OpenAPI paths).
> - **P6 (Science Discovery & Collaboration):** All **25** `experiment-result-v1` kinds decode and fold into campaign state (`pkg/experimentresult`, `replan.go`), including multidimensional RHF/STO-3G BFGS `geometry_optimization`, `vqe_repeats`, `LiH`/`BeH2`/`H2O` active-space `excited_state` & atomization `reaction`, `quimb` `thermodynamic_limit` DMRG (verified through `N=16`), 2D TFIM quench `lattice_dynamics`, the six QEC kinds (`qec_code_eval`, `qec_distance`, `qec_memory_sim`, `qec_campaign_a/b`, `qec_magic_state_search`), opt-in OpenAlex external novelty check (`external_novelty`), Ed25519 `/api/sessions/{id}/experiment-export`, and multi-step `DiscoveryProtocol` (`then` / `->` / `;`). The M1–M4 lab rail adds authoritative `qec_runs`, `have_we_tried`, notebook, claims/disputes, Blackboard/leased tasks, and `kubonad replay` ([[autonomous-qec-discovery-and-lab-infrastructure]]). Remains `PARTIAL` until general chemistry (SMILES/open-shell/reaction networks), live QPU accuracy, and manual VoiceOver/NVDA sign-off close.
> - **P3 (`OPEN`), P4 (`PARTIAL`), P5 (`OPEN`):** Unchanged — still require external third-party security review, a merged third-party provider sidecar, and a live monetization rail respectively. Current counts live in `docs/repo-counts.md` (`140` HTTP routes, `37` Go pkgs / `862` Go tests, `183` Python test files, `120` console files / `610` cases, `32` Rust tests, `6` MCP servers / `38` tools, `156` wiki pages).

> ⚑ Gate-status update (2026-11-18):
> - **Counts & contracts:** `docs/repo-counts.md` records **156** HTTP route
>   patterns, **48** Go packages (**1142** Go tests), **188** Python test files,
>   **159** console test files (**850** cases), **32** Rust tests, **6** MCP
>   servers (**38** tools), and **166** wiki pages; the console inventory is
>   **191 modeled / 16 client-only / 0 unmodeled** across **166** OpenAPI paths /
>   **165** schemas. Ledger schema is **15**.
> - **Agentic benchmark:** 13 tasks at **11/13 pass@1** (HVA-6 0.0027 Ha; QAOA
>   p2/p3 0.899/0.948; H2 chemical accuracy 0.640 mHa; 8/6-site HEA TFIM still
>   fail). The oversight follow-ups (reviewer edits, rejection feedback,
>   one-time tool approvals, digest notifications, risk taxonomy) are landed.
> - **Formal verification:** a live Lean kernel proof ran
>   (`ThreeStateSupercritical`, `live_kernel_proven`, 0 `sorryAx`) and the signed
>   attestation was accepted by the API (event 780); see
>   `docs/lean-comparator-runbook-2026-11-18.md`.
> - **Still open:** P3 third-party review, P4 merged outside provider, P5 live
>   monetization, and the P6 general-chemistry/hardware-accuracy residuals from
>   the table above. The 2026-11-10 counts in this section are historical.

> ⚑ Gate-status update (2026-11-28, `develop` working tree):
> - **Counts & contracts:** `docs/repo-counts.md` records **179** HTTP route
>   patterns, **208** OpenAPI paths (**245** operations), **48** Go packages
>   (**1237** Go test functions), **212** Python test files, **168** console test
>   files (**900** cases), **34** Rust tests, **7** MCP servers (**54** tools),
>   and **188** wiki pages. Ledger schema is **22** (M1 `qec_runs`, M2 context
>   checkpoints, M3 `lab_claims`/`lab_disputes`, M4 `lab_tasks`/Blackboard).
> - **QEC/lab rail:** authoritative `qec_runs` with deterministic `experiment_key`,
>   staged `have_we_tried`, notebook, CAS search checkpoints, content-addressed
>   artifacts, `kubonad replay`, air-gapped spool anchoring; bitemporal
>   claims/disputes with write-time contradiction detection; durable leased
>   `lab_tasks` and typed Blackboard envelopes with blinded coordinator cycles.
>   Console: **Blackboard Lab**, **QEC Discovery Studio**, **Lab Claims Studio**,
>   typed **Research Pipeline** graph, lab-admin WebCrypto manuscript signoff.
> - **QEM:** ZNE remains invalid on this hardware. Four CDR runs solved model
>   adequacy and raw separation (`χ²_red = 0.426–1.232`, `6.4–12.8σ`), `C1`/`C3`
>   passed 40/40; strict single-job `≤ 1.6 mHa` reproduction is `0.193 mHa` open.
>   **0.384519 RU / 19 s remain.** The Frontier QEM suite is landed and
>   offline-validated (18/20 Heron seeds; VD 11.6×).
> - **Still open:** P3 third-party review, P4 merged outside provider, P5 live
>   monetization, general-chemistry residuals, live hardware validation of
>   PEC/VD/EV/SQD/QSE, and manual VoiceOver/NVDA sign-off.

> ⚑ Gate-status update (2026-11-29, literature map & availability program):
> - **New work-list:** Section H opened **Q-69…Q-82** for the Lacuna Research
>   MCP / Alien Space program; L0–L6 are the acceptance criteria. No product code
>   has landed yet.
> - **Track A (external map):** sidecar connector to Lacuna's public API with a
>   Kubona `literature` MCP server, cache, air-gap refusal, source receipts, and
>   domain filtering. Lacuna's live map has **318 quantum directions**, 2,961
>   QEC papers, quantum concepts/proposals — ML-first but not ML-only — with
>   uneven retrieval precision and author/venue resolution.
> - **Track B (in-house sampler):** start an Alien-style sampler on Kubona's own
>   measured data in parallel (846 jobs, 23 job types, 111 hypotheses, 52 plans,
>   288 claims, 91 QEC runs), extending availability with **execution
>   feasibility** (provider/budget/calibration). MVP = one domain (QEC), 10
>   proposals, 3 runnable plans, shared evaluation with Lacuna.
> - **Gate:** no literature-derived proposal may bypass measured-claim, budget,
>   risk, or ledger gates; cross-tenant sampler data requires explicit grants.
>   See [[lacuna-alien-space-integration-audit-2026-11-29]] and
>   [[kubona-alien-sampler]].
>
> ⚑ Gate-status update (2026-11-29, ML/AI self-reliance): the platform has local
> inference plumbing but not yet the full learning lifecycle. **R0–R7** are the
> acceptance criteria: local-first roles + neural embeddings (R1),
> dataset/eval/registry spine (R2), tabular failure/cost/risk models (R3),
> embeddings/reranker (R4), LoRA/QLoRA adapters (R5), verifier-grounded RLVR
> (R6), lifecycle/scorecard (R7). **R1a/R1b landed:** platform-aware local
> defaults, local 768-d embeddings, and a live **hybrid** profile — NVIDIA
> cloud primary for the nine reasoning roles when `KUBONA_LLM_CLOUD=1`, oMLX
> `Inkling-2-Mini-MLX-8bit` local fallback, local-only profile preserved. Still
> open: training/eval/registry rail. Host can run Ollama/MLX (M3 Max/128 GB).
> Q-83…Q-92 answered in
> [[kubona-ml-self-reliance-audit-2026-11-29]].

> ⚑ Gate-status update (2026-11-29, Lacuna platform research audit): the
> platform-wide audit opened **PRA-01…PRA-24** and closed **Q-93…Q-100**.
> Phase A acceptance (P0, 2–4 weeks): conformal intervals as first-class
> evidence, blind/order-swapped judge calibration, adaptive shot allocation,
> BO/active selection in shadow mode, role-specific capability cards, and
> lost-in-the-middle context evals. Phase B adds negative-result atoms, causal
> experiment graphs, the Lacuna sidecar/KG, novelty–feasibility–falsifiability
> gates, tiered memory, artifact reproduction, dynamic benchmarks, and the QEC
> decoder/resource lab. Phase C adds debate budgets, MLIP/GNN screening, a
> calibration twin, symbolic regression, and federated claim checking. Full
> register/plan: [[kubona-platform-research-audit-2026-11-29]].

> ⚑ Implementation update (2026-11-29, PRA program): **PRA-01…PRA-24 are
> implemented end-to-end.** Go `pkg/research` + `GET /api/research/capabilities`
> and `POST /api/research/run` cover the evidence operations; Python
> `kubona.research` covers the five numerical operations. Production wiring now
> includes `/api/llm/route` from persisted eval cards, the failed-job negative
> registry hook, `/api/research/lacuna` (Go sidecar + air-gap refusal),
> Hindsight tier consolidation + `/api/memory/consolidate`, persistent twin
> state, and the sandboxed Docker reproduction executor. The live scenario
> harness `scripts/research_e2e.py` passes **54/54** checks against the rebuilt
> stack, including all 24 PRA operations and live local inference. Residuals
> are scoped extensions (PRA-04 shadow promotion, PRA-06 chat/tribunal UI,
> durable causal/federated stores), not missing mechanisms.

> ⚑ Gate-status update (2026-11-29, red-team audit): **RT-01…RT-12** recorded in
> [[red-team-audit-2026-11-29]]. Critical/high findings fixed: `/goal` command
> collision, arbitrary negative-registry path write, reproduction output/cap
> verification. Medium fixes: nondeterministic causal order, non-finite twin
> metrics, uncovered dispatch branches, PRA-04 shadow promotion, PRA-15 eval
> runner, and the read-only Research Evidence console surface. **Phase D
> hardening** is closed. Research-kernel coverage is **78.6%**, and every
> previously skipped Python test has now been executed.

> ⚑ Gate-status update (2026-11-29, autonomous mission mode): Kubona has
> bounded autonomy rails but no durable mission controller. **AS-01…AS-20** and
> **M0–M5** define the missing control plane: mission contract/store, continuous
> controller, experiment/QEC/math/advantage adapters, signed reports, console,
> and long-horizon eval. Math proof requires kernel-checked proof; quantum
> advantage requires a classical anchor + boundary benchmark or returns
> `blocked`. No mission code landed; report/plan:
> [[autonomous-scientific-mission-mode-2026-11-29]]. Frontier hardening adds
> dual discovery/learning gates, integrity verification, formalization audit,
> classical challenger, novelty class, oversight capacity, and external
> REE/ASB/SCI-AGENT-EXAM-style enablement benchmarks.

> ⚑ Gate-status update (2026-11-29, mission honest limits): **HL-01…HL-21**
> and **M8–M14** define the remaining work: host/CI Lean service + formalization
> auditor, versioned advantage instance + classical challenger, server mission
> API/console, availability portfolio, oversight-capacity metrics, and external
> REE/ASB-style benchmark gate. Report:
> [[mission-mode-honest-limits-2026-11-29]].

> ⚑ Gate-status update (2026-11-29, external dependencies): **D1–D6** —
> sync `submodules/math` (stale Oct 6 vs upstream Nov 25), keep Lean 4.34.1
> compiler/image as the default (the 4.36 path is sequenced as **L1–L8**), gate
> QPU work on next-cycle/paid budget (19 s remain), add **ASB** as pinned
> `submodules/asb` + `asb-lab` replay/twin sidecar, and admit only MIT/Apache
> lab frameworks (MADSci/ARES sidecars; Uni-Lab GPL/proprietary excluded).
> Report: [[external-dependencies-audit-2026-11-29]].

> ⚑ Gate-status update (2026-11-29, Lean 4.36): **L1–L8** — Lean 4.36.0 is the
> latest stable release and the migration target (4.37.0-rc1 is a release
> candidate). The archived comparator is replaced by in-core
> `lake comparator`/`lake check` with five bundled kernels; 4.36 also bundles
> `lean-beam-mcp`. The corpus is **measured at 405/405 with 0 documented
> exclusions** and 18 patches; `openai/math` still pins 4.34.1 and the full
> `OAI.*` solution build is not run; the sandbox changed from `landrun` to
> `bwrap`. Keep 4.34.1 default; the opt-in 4.36 image, overlay, comparator
> adapter, export replay, Lean Beam, env rollback, and drift check are
> implemented. Report: [[lean-4-36-migration-audit-2026-11-29]]; runbook:
> `docs/lean-4.36-migration-runbook-2026-11-29.md`.

## Current state (2026-12-17)

The 170-item production-completion program is fully closed (**170 `[x]`,
0 `[ ]`, 0 `[~]`**: Wave J closed the 13 partial items and Wave K
K-06..K-10 closed 2026-12-16). Ledger schema is **37**. The 2026-12-13
authenticated live browser audit passed 71/71 functional E2E, 22/22 surface/tab
URLs with zero console/API errors, and 3/3 perf tests. Counts are generated in
`docs/repo-counts.md`; code/CI snapshot `471c1457` is green on `develop` and
`main` (CI `49986085194`, Console E2E `49986085261` on main; develop
`49984342741` / `49984342891`); live `kubona-prod` was verified healthy. See
[[production-completion-and-live-audit-2026-12-13]], [[remaining-work]], and
[[cross-platform-sandbox-hosts]].

## Phase 0 — Foundations (Weeks 1–4) → gate P0

> **Status (2026-08-16):** skeleton committed under `platform/` — four MCP servers
> (compiler/execution/cost/provenance, MCP stdio), gateway (auth + swappable transport,
> audit), provider trait + pure-numpy local simulator + 3 capability-schema entries,
> content-addressed hash-chained ledger, cost pre-flight, QASM2-subset IR. **P0 gate test
> green end-to-end over stdio MCP** (`platform/tests/test_phase0_gate.py`, 13 tests).
> Apache-2.0 LICENSE added. OAuth 2.1 interface stubbed (dev auth); real IdP wiring,
> Qiskit adapter, and the streamable-HTTP gateway remain.

Ordered execution (dependencies within the phase):

1. **Apache-2.0 license + public repo** — one-time decision, cheap now, expensive later (§7).
   *(Status 2026-08-16: repo created privately at github.com/mainza-ai/kubona; kept private
   until a working core exists — per maintainer decision. Flips public at the Phase-0 gate:
   simulator job end-to-end via MCP with a provenance record.)*
   > ⚑ Correction (2026-09-29): that flip condition is superseded. The Phase-0 gate passed and the
   > repo did **not** go public — [[questions]] Q-25 ruled the timing turns on the blueprint
   > becoming contributor-legible, not on a gate passing. The Apache-2.0 decision stands; only the
   > trigger moved. See [[kubona]] §Posture.
2. **Federated MCP server skeleton** — compiler / execution / cost-governance /
   eval-provenance, stub tool schemas ([[mcp-and-context-flooding]]).
3. **OAuth 2.1 on the gateway**; transport layer designed **swappable from day one**
   (PQC itself deferred to Phase 3 — cryptographic agility, not a retrofit).
4. **Provider abstraction as a plugin trait** — Kubona's own open-source interface with the
   first two implementations: Qiskit (IBM) and local/GPU simulator ([[nvidia-cuda-q|CUDA-Q]]
   open components). Trait from day one so later providers are pure additions, not core
   rewrites.
5. **[[provider-capability-schema]]** with 2–3 initial entries (IBM via Qiskit, local GPU
   simulator, +1).

**Gate P0:** agent submits a simulator job end-to-end through the MCP chain and gets results
back with a provenance record written, **using only open-source dependencies**.

## Phase 1 — Core execution + cost governance (Weeks 5–10) → gate P1

> **Status (2026-08-16):** implemented under `platform/` — session abstraction
> (persistent, budget-ceilinged), cost-governance service (hard ceilings, two-stage
> REVIEW→HOLD→APPROVED gate, burn-rate telemetry), x402-compatible payment interface
> (quote/verify; free tier live, x402 stub), ZNE mitigation (noise-aware backend +
> Richardson extrapolation), QIR lowering (Python reference + Rust `qir-core` crate,
> cargo-tested), compiler `lower_circuit` tool. **P1 gate test green** — budget-enforced
> VQE loop with step-level provenance + paid approval flow (28 tests total). Real-QPU
> execution still awaits provider credentials; the full mechanism is proven on the
> simulator chain.

- `job_id` session abstraction threaded through every call (§4.3).
- [[cost-governance]] service: mandatory simulator pre-flight, hard budget ceilings,
  two-stage approval gate, real-time burn-rate telemetry.
- Design the cost-gov payment interface **x402-compatible from day one** (§12.7 — cheap now,
  expensive to retrofit; same logic as PQC in Phase 0).
- [[qir-mlir-compilation]] lowering for OpenQASM 3.0 + Qiskit-generated circuits (Rust core).
- [[mitiq]] integration, **ZNE first** (highest value-to-effort of the three techniques).

**Gate P1:** a VQE loop runs end-to-end on a real QPU via direct provider SDK integration,
budget ceiling enforced, every step provenance-logged.

## Phase 2 — Multi-provider + control plane (Weeks 11–16) → gate P2

> **Status (2026-08-16):** implemented under `platform/` — 3 new provider capability
> entries (quantinuum/rigetti/neutral-atom) with optional-dep plugins (registry = 7,
> incl. executable `qiskit-aer-simulator` for credential-free Qiskit testing per
> maintainer direction — open-source first);
> LOCC wire cutting for Z-diagonal expectations (numerically verified vs uncut);
> identity groundwork (Ed25519 keys, owner-delegated authority, instant cascade
> revocation); loop supervisor + `control` MCP server (watch/pause/kill); LangGraph
> shim with a reference VQE StateGraph; Dart console scaffold (models + gateway
> client + two priority surface contracts — widgets require a Flutter machine).
> **P2 gate test green** — watch + interrupt an in-flight loop over MCP; console now
> includes a read/approve-only REST API + a **building Flutter web app** (Cost &
> Approvals, Live Loops) — Flutter SDK installed (Homebrew); 52 Python tests + 1
> widget test + `flutter build web` all green.

- Add [[quantinuum]] (pytket), [[rigetti]] (pyQuil), [[neutral-atom-quera-pasqal]] (Pulser)
  as direct, open-source SDK integrations — validating the P0 plugin trait.
- [[circuit-cutting]] (Qiskit Circuit Knitting Toolbox) for width/depth-constrained circuits.
- Dart/Flutter console, highest-priority surfaces first (§5.3): cost/approval console +
  circuit visualizer; **provenance browser + fleet-status views follow in Phase 3**.
- Compatibility shim for ≥1 orchestration framework — LangGraph recommended (long-running
  stateful graphs map cleanly onto the VQE session model).
- **Identity groundwork** *(synthesis)*: keypair identities for users and agents + owner-
  delegated authority beneath the OAuth/PQC layer ([[user-identity-and-profiles]]) —
  scaffolding for the Phase-6 collaboration layer.

**Gate P2:** a human operator can watch and interrupt an in-flight multi-hour hybrid loop
from the Dart console.

## Phase 3 — Security hardening + provenance depth (Weeks 17–22) → gate P3

> **Status (2026-08-16):** implemented under `platform/` — hybrid PQC transport
> (X25519+ML-KEM768, HKDF-combined, AES-GCM; tested), per-call identity-aware
> authorization (fine-grained scopes, live delegation revocation; tested),
> immutable ledger audit of every gateway call, hardware-canary CI module
> (CLI + ledger + regression-catch test), provenance server as MCP resource
> (`provenance://records`, `provenance://best` aggregation), console REST
> `/api/provenance` + `/api/fleet`, Flutter web console now 4 tabs (builds),
> `platform/docs/security-review.md` package for the third-party review. **65 Python tests
> + 1 widget test green.** Real OAuth 2.1 IdP + gateway-wire ML-KEM + third-party
> review execution remain (hardening/deployment + human gate).

- Hybrid [[security-and-pqc]] transport (ML-KEM) on the gateway — the Phase-0
  swappability pays off.
- Per-call identity-aware authorization (replacing coarse RBAC roles).
- Hardware-canary CI — nightly regression against every connected backend.
- [[provenance-and-reproducibility]] server queryable as an **MCP resource**
  ("what worked best historically" queries).
- Console: provenance/experiment browser + provider/fleet status views (the Phase-2
  follow-ons).

**Gate P3:** third-party security review of the gateway passes; canary CI caught at least
one real provider-side regression **in staging** before it reaches an agent.

## Phase 4 — Evaluation, autoresearch engine, release prep (Weeks 23–30) → gate P4

> **Status (2026-08-16):** implemented under `platform/` — the four-part harness
> contract + Orchestrator (keep-or-discard, write-scope, simulator-only,
> coarse-to-fine search); three harnesses ship (VQE ansatz, mitigation/ZNE,
> correctness-regression which now **gates the canary/release**); **Search Mode
> beats a hand-designed baseline** (tested) and files to the library; GQE as the
> 4th harness (n-gram proposal; Unsloth transformer is the production path);
> provenance-backed algorithm library (simulator → cost-approved → library
> pipeline tested); **§13 meta-loop** (propose-only, shadow-tested, human-gated);
> eval corpus (bell/ghz3/qft2 invariants) + agent-behavior evals (budget,
> simulator-first, WBP-response); provider-registration SDK +
> `platform/docs/contribution-governance.md`. **84 Python tests + widget test green.**
> Remaining Phase-4 gate items: human review (evals done: QuantumKatas 13 at 1.0, HumanEval 136 golden + 15 excluded-named, harness live-proven, PennyLang refused-named under Q-26 — 2026-10-10),
> a first graded sidecar provider (SDK conformance suite built 2026-10-10: 9 checks, fail-closed grading — the Q-24 gate artifact), and the human review — plus the P4
> stretch (GQE retraining pipeline via Unsloth) once a GPU/cloud host exists.
>
> ⚑ Q-24 decision (2026-10-10, **operator chose C**): the gate
> demands a merged outside PR with zero contributors and one maintainer. Four
> ways out — **A.** narrow the gate (an outside *identity*, e.g. a contracted
> reviewer or second operator identity, counts as outside eyes instead of a
> community); **B.** grow the team plan (recruit 1–2 external provider
> reviewers before Phase 4); **C.** vendor-maintained providers — third-party
> code lives in sidecar repos, core reviews only the registration interface,
> and the SDK conformance suite becomes the gate artifact (consistent with the
> settled sidecar discipline in
> [[integration-topology-and-licence-discipline]]); **D.** defer (drop the
> outside-PR requirement to Phase 6). **Recommendation: C**, with A as
> fallback — the only option that works with a one-maintainer team and
> strengthens the supply-chain boundary instead of weakening the gate. Chose C: vendor-maintained sidecars; SDK conformance suite is the gate artifact.

- Eval corpora: QuantumKatas + Qiskit HumanEval + PennyLang; **agent-behavior evals**
  (budget compliance, simulator-first compliance, WBP-detection response)
  ([[evaluation-and-benchmarks]]).
- Build the [[karpathy-autoresearch]] **general engine first** (§11.5): pluggable harness
  interface + orchestrator, shipping with **three harnesses** — VQE ansatz search ·
  mitigation-strategy search · correctness-regression. **QAOA and compilation-pass search
  follow once the engine has proven out** (not in the first ship).
- **Kubona Search Mode** (§11.4): the autonomous ansatz-search MVP, simulator-only by
  default; validates the sandboxed-write-scope pattern before GQE lands.
- **GQE circuit optimization as the 4th harness** (v2) — same four-part contract, not a
  separate system; retraining runs on [[unsloth]] (2× faster LoRA, fits Apple
  Silicon/consumer GPUs) so the §13.3 flywheel stays affordable *(synthesis)*.
- Correctness-regression harness wired into the Phase-3 canary CI — **gates releases**.
- Plugin/provider-registration SDK for third-party backend contributions + contribution
  governance doc for the tool-surface security boundary.
- **Stretch goal — meta-level loop (§13):** a scheduled reflection job that **proposes**
  (never auto-applies) proposal-strategy and harness-registry changes for human review —
  the [[meta-search-and-self-evolution]] tier that makes the engine self-evolving. Gated on
  the object-level engine shipping first (a meta-loop with nothing to reflect on is
  premature); auto-application of meta-changes is Phase 5+.

**Gate P4 (three criteria):** public repo with documented plugin API; ≥1 third-party
provider integration merged (validates the extensibility model); Search Mode produced ≥1
ansatz beating a hand-designed baseline on a benchmark problem, entirely in simulation.
**Plus two §11.5 additions:** the correctness harness has caught ≥1 real regression in
staging; the algorithm library has ≥1 entry through the full **simulator → cost-governance-
approved → real-hardware-validated** pipeline.

## Phase 5 — Scale + breadth (Weeks 31+) → gate P5, then continuous

> **Status (2026-08-16):** implemented under `platform/` — breadth providers
> (xanadu photonic + dwave-annealing with a credential-free QUBO solver);
> jurisdiction/export-control routing enforcement (§2.9); multi-tenant scale
> (tenant-scoped ledger + session stores, atomic+locked chain-safe appends);
> x402 activation + algorithm-library metering (free summary + sub-threshold
> microtransaction, ledger-as-payment-proof); meta-loop auto-application gated
> by safety period + shadow-mode win (§13.5). **96 Python tests green.**
> Remaining: real photonic/ocean credentials + SDK wiring, x402 off-ledger
> crypto verification on a real rail, multi-tenant horizontal deployments, and
> the human business-model sign-off.

- [[xanadu-strawberry-fields]] photonic/CV integration; [[dwave]] Ocean SDK deepening.
- Export-control/jurisdiction enforcement at the routing layer (§2.9; the
  [[provider-capability-schema]] jurisdiction field becomes load-bearing).
  **Wired 2026-10-10:** `kubona.proto` source reconstructed (was
  generated-only) + `caller_jurisdictions` / `caller_export_class` /
  `export_reviewed` on `CircuitExecutionRequest`; Go admission refuses
  undeclared QPU jobs and the HTTP surface forwards declarations; the
  bridge executor runs `route()` before any hardware plugin call —
  INELIGIBLE or undeclared returns immediately, never degrades into
  simulation, zero spend attempt. Split documented: Go enforces presence,
  Python enforces semantics (schemas live there).
- Horizontal scaling of the provenance ledger + cost-governance for multi-tenant/enterprise.
  **Cumulative spend shipped 2026-10-10** ([[spend-mandates-and-delegation]]): atomic reserve-at-admission, release-on-terminal-failure, migration-covered; session limits recorded as remaining.
  **Shipped 2026-10-10 (single-writer scale-out):** `VerifyChain`
  (linkage + hash + signature audit, per-session or global),
  `OpenLedgerReadOnly` (WAL read-replica handle; writes fail, missing
  file fails instead of creating), and `kubonad verify --db` (exit 0
  clean / 1 with fault list) — proven on a live daemon DB. A hash chain
  has one writer per chain, period: multi-writer is not on the table.
  Per-tenant DB sharding (matches tenant:=lab) is the coherent next step
  but changes audit semantics (today's chain interleaves tenants), so it
  needs operator sign-off first — recorded, not unilaterally built.
- Activate [[x402]] for sub-threshold transactions and algorithm-library metering (§12.7).
- Auto-application of meta-loop changes via the shadow-mode staged rollout (§13.5) — only
  after the Phase-4 propose-and-review tier has run safely.

**Gate P5:** multi-tenant scale + first live monetization rail; thereafter the roadmap
becomes business-model exploration (agent-readiness audits, library metering), not core
build.

## Phase 6 — Science Discovery & Collaboration (Weeks 37+) *(maintainer synthesis)* → gate P6

> **Status (2026-08-16):** implemented under `platform/` — workflow engine (YAML
> DSL, gates, agent-created-requires-approval, ledger-recorded, library),
> agent registry/personas with no-escalation creation, experiment notebook/
> results studio (structured, claim-traceable reports), governed scholarly
> integrations (arXiv/OpenAlex + offline mock, license/freshness provenance),
> and the **full discovery loop — the Phase-6 gate test passes end-to-end** (a
> tenant-scoped lab runs ground → experiment → report → library archive, every
> claim tracing to a ledger record or citation). **105 Python tests green.**
> Remaining Phase-6 items: unsloth-trained personas on a GPU/cloud host, and
> the workflows view (needs a production-serving decision for the Python
> console_api or a Go workflow registry). **Literature live-wiring done
> 2026-10-10:** `GET /api/literature` → bridge `GroundLiterature` (live
> arXiv/OpenAlex with offline fallback) → Literature tab in ResultsStudio.
> Fixed en route: hardcoded `publication_year=2026`, `citation_count=10`,
> `cached=True` now pass through real values (arXiv year parsed from
> `<published>`, citations 0 = no data; OpenAlex year + cited_by_count).
> Notebook exists (ResultsStudio + Living Notebook tab +
> `/api/results/notebooks`); **Labs view built 2026-10-10** (labs with
> ceiling/spent/autonomy + per-lab sessions, `GET /api/tenants` added).

The human/AI science layer on top of the Phase-0–5 quantum core. Everything here is
scaffolded earlier (identity in P2, engine + meta-loop in P4) and shipped only after a
working, governed core.

- **Profiles & labs:** multi-user identities, lab/team communities with scoped state
  ([[user-identity-and-profiles]]).
- **Workflow & agent authoring:** versioned YAML workflows with triggers + approval gates;
  agent registry with personas & delegated authority; agent-created agents under the §13.4
  safety rail ([[workflows-and-agent-authoring]]).
- **Experiment notebook & results studio:** the two new control-plane surfaces
  ([[agent-ux-control-plane]]) — structured, citable, reproduction-ready reports over the
  provenance ledger ([[science-discovery]]).
- **Scholarly & data integrations:** Tier-1 first (arXiv, OpenAlex), Tier-2 domain data
  (materials, biodiversity) as governed MCP resources ([[science-data-integrations]]).
- **Full discovery loop:** the platform runs autonomous experiment campaigns — literature
  ground → hypothesis → experiment → analysis → report → library → meta-learn —
  inside the existing cost/capability gates.
- **Formal verification & mathematical discovery anchors:** [[openai-math]] integrated as
  adopted submodule (`submodules/math`, Apache-2.0, 372 families; 405 challenges
  measured 2026-11-18); [[lean4]] / [[comparator]] formal verification evaluator with a
  live kernel proof run and API-accepted attestation (2026-11-18); exact analytical baselines ([[mathematical-physics-anchors]])
  grounding quantum discovery campaigns with $\rho = 1.0$ epistemic certainty.
- **Personas & fine-tuned domain models** via [[unsloth]] (private, local; ties to the
  Milimo Apple-Silicon HAL, [[mainza-milimo-foundation]]).

## Deferred by design (until a working product exists)

- Fit-for-governance process and formal contribution governance (P4 is *targeted* only if
  outsiders appear), x402 activation, provider agent-readiness-audit offering —
  all sequenced after a working product ("functional product first", §9).
- Generative/agent-materialized UI (MCP Apps / A2UI) → v2+, not for core surfaces.

## Critical path & cross-phase dependencies (maintainer synthesis)

The chain that must not slip — and the debt that must not be left unpaid:

1. **P0 plugin trait + P1 QIR/MLIR (Rust core)** → everything downstream assumes the
   provider abstraction and compiler core. Rust is the highest-leverage hire (§8).
2. **P1 cost-gov + x402-compatible interface** → unblocks P5 monetization.
3. **P0 provenance record → P3 ledger-as-MCP-resource → P4 algorithm library** —
   the compounding asset; never let earlier phases drop the record.
4. **P3 canary CI → P4 correctness harness wiring** (release gate) — the §11.5 exit
   additions depend on P3 being real.
5. **P4 Search Mode → GQE harness** — write-scope pattern must be validated first.

## Team loading (§8)

> ⚑ Architectural Standardization (2026-10-04): The production engineering stack is standardized on
> **Go (Backend Orchestrator)** + **TypeScript/Next.js (Frontend UI)** + **Python (Quantum/Data Bridge)** +
> **Rust (Compiler Kernel)**, retiring Dart/Flutter.

| Role | Phases | Notes |
|---|---|---|
| Go systems engineer (Orchestrator/Agent engine) | 0–5 | Core backend: lightweight goroutines/channels for 1000s of agent loops, state engine, Docker/K8s sandbox lifecycle |
| TypeScript / Next.js frontend engineer | 1–5 | Control plane: React Flow / xyflow node workflow builder, Yjs multiplayer presence, deep DOM paper/math viz |
| Python quantum & data bridge engineer | 0–5 | Direct Qiskit/PennyLane/PySCF/Cirq/Pulser bindings via gRPC microservices |
| Rust systems engineer (compiler/QIR core) | 0–5 | High-performance QIR lowering, OpenQASM AST parsing, PyO3/IPC bindings |
| Security reviewer (contract) | 3 | PQC + MCP + AP2 mandate threat-model review |

**Stack rationale:** Dart/Flutter falls short for deep DOM scientific paper selection, WebGL molecular embedding (Mol*),
and node-based visual workflow canvases (React Flow). Go handles concurrent autonomous agent loops with minimal memory
overhead and manages sandbox infrastructure natively.

## Performance acceptance (2026-11-18)

Performance is an acceptance criterion, not an afterthought. The measured audit
and the `PERF-01…PERF-15` slices are in
[[performance-engineering-2026-11-18]]; the executable plan is
`docs/active-implementation-todos.md` §Performance. Gates:

- **Attributable latency:** `/debug/pprof` (bearer-only) and Go benchmarks exist
  before any further hot-path tuning; the session-list p99 is explained by a
  named phase, not a guess.
- **Transport floor:** large JSON carries `Content-Length`, negotiates gzip for
  bodies over 1 KiB, and does not regress the p99.
- **Scale floor:** every list query used by a console surface has a covering
  index and a 100k-row benchmark at or under 0.2 ms.
- **Compute floor:** simulator method is chosen from circuit shape, chemistry
  anchors are cached, and the chosen transpile level is recorded with the
  circuit.
- **Regression gate:** `scripts/perf-gate.sh` runs in CI and fails on a >20%
  regression in the named benchmarks.

## Memory acceptance (2026-11-18)

Memory is bounded per tenant today; the missing property is a **global**
budget and a **measured** lifetime. The audit and `MEM-01…MEM-22` slices are in
[[memory-management-2026-11-18]]; the executable plan is
`docs/active-implementation-todos.md` §Memory. Gates:

- **Bounded:** a global item/byte budget with startup trim and fair-share
  eviction; no tenant can grow the store without bound.
- **Observable:** Go heap/GC/RSS/cgroup and bridge RSS are on `/metrics`
  before any further memory tuning; a heap profile is available behind bearer.
- **Safe compute:** every simulator gets `max_memory_mb` from a cgroup-derived
  budget; a width that cannot fit is refused before allocation, not OOM-killed.
- **Durable context:** long sessions compact and offload reversibly; the full
  transcript stays in the ledger, and a 100-turn session keeps its facts.
- **Retention:** events, messages, jobs, and tombstones have a stated lifetime;
  vacuum reclaims free pages; referenced evidence is never reaped.

## Schedule risks to watch

- Managing gRPC IPC contracts between the Go orchestrator and Python quantum runtimes.
- Provider queue times/availability during P1–P3 hardware work — off-peak scheduling and
  Sessions ([[quantum-cloud-pricing]]).
- Single-source Milimo reuse claims may not survive validation — plan P0–P1 as if they
  might not.
- CUDA-Q open components depend on NVIDIA's OSS posture — keep the plugin trait honest so
  the dependency stays swappable.

## Living-plan mechanics

- Mirrored to [[source-gap-analysis-plan]] §§7–9, 11.5, 12.7; when that source changes,
  update this page and note it in [[log]].
- Phase transitions are recorded in [[log]] as `roadmap | gate P<n> <pass|fail> — <reason>`.
- This page stays `status: living`; [[log]] is append-only.

## Post-Audit Modern Implementation Roadmap (2026-10-04)

Following the forensic gap audit of the 25 source repositories in `dev-docs/`, the roadmap
prioritizes eliminating all shims and establishing local verification before cloud hardware:

### The Local Classical-Quantum Testing Gate (Precondition to Cloud Hardware)
Before any job is dispatched to paid cloud QPUs (IBM, Quantinuum, QuEra, D-Wave):
1. **Classical Anchor Verification:** Calculate exact ground state and dissociation curves using ab-initio
   Restricted Hartree-Fock (RHF) and Full Configuration Interaction (FCI) via PySCF.
2. **Local Simulation & Transpilation:** Execute circuits on `qiskit_aer.AerSimulator` and `Statevector`,
   evaluating Meyer-Wallach expressibility $Q$, 2-qubit gate depth, and Clifford fidelity probes.
3. **Graph-Partitioned Wire Cutting:** Partition circuits exceeding local qubit capacities using PennyLane
   `qcut` and KaHyPar graph partitioning, reconstructing distributions via Quasi-Probability Decomposition (QPD).
4. **Ring 1 Claim Collapse:** Verify whether energy errors fall within chemical accuracy ($|E_{\text{VQE}} - E_{\text{FCI}}| \le 1.6\text{ mHa}$)
   and assert claims only when corroborated ($P_{\text{corr}} \ge 0.75$).

### The Hybrid LLM Configuration Plane
A unified settings engine in Go and Next.js (`pkg/llm/config.go`, `/api/llm/settings`) manages:
- **Local Engines:** Automatic zero-config discovery across local ports (`8787` oMLX, `11434` Ollama, `1234` LM Studio, `8000`/`8081` vLLM/llama.cpp) with zero hardcoded model IDs in code.
- **Cloud Providers:** Environment- and settings-driven endpoints and API keys (`KUBONA_LLM_PROVIDER`, `*_MODEL`) for NVIDIA NIM, OpenCode, Anthropic, and OpenAI.
- **Sovereign Air-Gap Switch:** Physical toggle in the control plane that severs external egress and enforces 100% local inference.
- **Agent Persona Routing:** Assigning distinct discovered or configured models to individual roles (`lead_theorist`, `ansatz_architect`, `quantum_Hardware_auditor`, `adversarial_skeptic`, `epistemic_scribe`).

---

*Phase content and exit criteria trace to the source; gates, ordering, critical path, and
tracking conventions are maintainer synthesis, kept deliberately explicit so they can be
disagreed with and revised.*
