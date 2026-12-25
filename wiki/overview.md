---
type: overview
date: 2026-08-16
updated: 2026-12-24
tags: [kubona, synthesis, lean4]
sources: [source-architecture-paper, source-gap-analysis-plan, source-cloudflare-economy,
  source-frontier-repo-audit-2026, source-agent-protocol-landscape-2026, source-openai-math-corpus,
  source-leanrea-investigation-2026, source-lean-4-36-release-2026-11-29]
status: living
---

# Kubona — Overview

> **The blueprint, not the build log.** This wiki exists so that Kubona can be *shaped*
> correctly before and while it is built: insights gathered, options compared, decisions
> recorded with their cost. Everything here must trace to a source; last ingest is noted
> in [[log]]. Unsettled items live in [[questions]] — that page, not the code, is the
> work-list. The wiki's job is to make this a compounding artifact, not a re-derived answer.
>
> Code may exist without the design being decided. Where a statement below is really a
> fact about the prototype rather than a design position, it says so.

> ⚑ Update (2026-12-20): **live functional audit (independent of the chemistry continuation).**
> A real-runtime audit of the live Compose stack and a fresh isolated production-mode stack at
> `b5362388` found that core scientific rails pass (26/26 pipeline, 22/22 guided experiment kinds, real
> NVIDIA cloud chat/copilot, 22-surface authenticated browser sweep clean, WCAG 2 A/AA clean, 96 MCP
> tools listed) but the production MCP gateway cannot authorize tool calls with default service scopes
> and its 24h token is not rotated while running (live token expired 35.4h); two chemistry routes
> (`protocol-check`, `mlip-screen`) fail through the real bridge envelope; offline SQD claimability
> contradicts Console/publication verification; the live Compose stack is 39 commits behind and its
> ledger is polluted into `multi_lab` despite `KUBONA_SINGLE_LAB=1`; and Compose cannot reach the
> running host local LLM. Full evidence and severity register: [[live-functional-audit-2026-12-20]].
> Implementation work packages L-01…L-11: [[live-audit-remediation-plan-2026-12-20]]. No QPU/cloud
> compute spend occurred; existing external blockers remain unchanged.
> ⚑ Update (2026-12-20, remediation pass): L-01…L-11 implementation is
> landing on `develop` — MCP service scopes/rotation, real-bridge chemistry
> envelope handling, unified offline claim policy + publication self-check,
> host-alias local LLM transport + per-probe discovery/doctor diagnostics,
> complete route OpenAPI coverage gate, stale-calibration fidelity refusal and
> alias resolution, typed `needs_evaluation` routing with bounded live eval,
> and quiet anonymous local-private Console. Current generated counts:
> **227** route patterns, **303** OpenAPI paths / **362** operations, **62**
> Go packages / **1,618** Go tests, **317** Python + **10** bridge test files,
> **239** console test files / **1,366** cases, **36** Rust tests, **9** MCP
> servers / **96** tools, **213** wiki pages, ledger schema **37**. L-04 live
> deployment reconciliation remains the operator/live action tracked in the
> plan; no QPU/cloud spend occurred and external blockers are unchanged.

> ⚑ Update (2026-12-20): **quantum chemistry frontier continuation (current pass).**
> `origin/develop` adds production-grade slices: open-shell generalized
> spin-orbital CCSD DMET impurities (one-shot/self-consistent single- and
> multi-fragment democratic Eq. 28 energies) with raised caps <=20 spin
> orbitals / <=2048 determinants; caller-supplied normalized plane-wave
> nonlocal Gaussian solid-harmonic projectors for l=0..3 (s/p/d/f, envelope
> theorem/orthonormality/translation tests); deterministic FSSH ensembles <=8
> and exact Ornstein-Uhlenbeck Langevin thermostat options for ground/excited
> AIMD and FSSH; open-shell ROHF CASSCF active-space candidates; and a validated
> Chemistry Studio PBC & plane-wave cell-builder tab with system-coupled run
> titles and WCAG audit. Generated counts live in `docs/repo-counts.md` (96
> reviewed MCP tools). Remaining items are external/operator/evidence blockers
> recorded in `docs/quantum-chemistry-program.md` §8–9: PCM DMET, PCM/polarizable
> excited-state gradients/state tracking/nuclear quantum sampling, l>=4
> plane-wave projectors and curated materials database (licensed external data),
> true multi-node network transport, absent optional packages
> (CASPT2/NEVPT2/SHCI/TrimCI/DMRG/AFQMC/TREXIO/qcelemental), approved external
> datasets/tier-2 publication/human deposit/N-01…N-06 evidence, Studio visual
> baselines/manual screen-reader sign-off, D-05 second modality, R2 0.193 mHa
> open with no spend, and Lean chemistry pack. No “first-in-history” claim is
> made. The 2026-12-19/18 snapshots below are historical.

> ⚑ Update (2026-12-19): **quantum chemistry frontier execution (current pass).**
> `origin/develop` now carries production-grade implementations for the
> non-external frontier slices: IEF-PCM vibrational analysis and ground/adiabatic
> TDA/TDHF excited-state NVE AIMD; bounded closed-shell/open-shell single- and
> multi-fragment DMET (FCI/closed-shell CCSD impurity, spin-dependent
> self-consistency, democratic Eq. 28); GIAO-RHF NMR shielding (MCP surface 96
> tools); caller-supplied s-wave nonlocal plane-wave projectors plus neutral-cell
> Ewald total energy and Mermin free energy; generic open-shell full-space
> ADAPT-VQE within the 12-qubit cap; gas-phase closed-shell SA-CASSCF FSSH
> surface hopping with canonical MO/CI gauge, ETF derivative couplings and
> energy-rescaled hops; bounded distributed matrix-free Lanczos row-block
> diagonalization over the versioned worker/HPC-command protocol; and Chemistry
> Studio DMET/NMR flows, validated 3D geometry/real MO-grid orbital view,
> fail-closed decoder overclaim/provenance coverage and WCAG audit. The generated
> counts live in `docs/repo-counts.md` (211 wiki pages, 96 reviewed MCP tools).
> Remaining items are explicitly external/operator/evidence blockers recorded in
> `docs/quantum-chemistry-program.md` §8–9 (PCM DMET/open-shell CCSD/larger
> caps, l>0 projectors/materials database, PCM nonadiabatic/ensembles, true
> multi-node transport, absent optional packages, external datasets/tier-2
> publication/human deposit/N-01…N-06 evidence, Studio visual baselines/manual
> screen-reader sign-off, D-05 modality, R2 0.193 mHa open with no spend, Lean
> chemistry pack). No “first-in-history” claim is made. The 2026-12-18 audit
> snapshot below is historical.

> ⚑ Update (2026-12-18): **quantum chemistry frontier audit + updated plan.**
> The current chemistry rail is real but narrow: shot-sampled VQE/PES/excited/
> reaction/geometry for four named molecules (H₂, LiH, BeH₂, H₂O) in STO-3G,
> bounded generic active-space VQE (≤12 qubits), a 256-determinant S-CORE SQD
> prototype, mostly H₂-scale QEM evidence (R2 strict ≤1.6 mHa remains 0.193 mHa
> open), IBM-only live hardware, signed job results without chemistry-level
> input/active-space/integral provenance or QCSchema/TREXIO export, no Chemistry
> Studio, and no chemistry-specific safety gate. The 2025–2026 literature moved
> to SQD/SKQD quantum-centric supercomputing, embedding/active-space automation,
> early-FT/QEC chemistry, periodic materials, dynamics/spectroscopy, and strong
> classical/ML challengers. The durable summary and six-phase plan (C0–C5) are in
> [`docs/quantum-chemistry-program.md`](../docs/quantum-chemistry-program.md);
> decisions D-01…D-08 (Q-141…Q-148) were **approved 2026-12-18** with the
> no-QPU-spend rule for C0–C2, and execution is in progress (working tree, no
> commit/push): landed C0 contracts (ChemistryProblem v1, units/constants,
> provenance/artifact store, replay harness, FCIDUMP/QCSchema exports,
> threat-model/dependency/observability/compatibility docs, bearer-gated
> chemistry artifact/export/bundle/cost/protocol-check API + MCP tools) and C1
> core (classical challenger ladder, generic excited/reaction/PES/geometry
> paths, deterministic active-space workbench + Go protocol-diff fold guard,
> generic active-space ADAPT, open-shell/PCM diagnostics, cost model). Bounded
> C2/C4 slices also landed: offline SQD (UCCSD prep + S-CORE, N2 active-space
> CASCI anchor), periodic 1D Hubbard/tight-binding exact-diagonalization
> `periodic_band_gap` kind, classical resource estimator, benchmark registry
> v1, and chemistry safety screen; plus a further bounded C2–C4 execution pass:
> ExtSQD/TrimSQD subspace selectors, offline active-space QSE multi-root spectra,
> fragment-localized Boys embedding CASCI, harmonic finite-difference vibrational
> analysis, Stim QEC-chemistry repetition-code simulation, versioned bounded
> chemistry worker protocol, offline QEM matrix/archive/budget register/guards,
> dataset licence register, MLIP screening + deterministic active learning,
> bounded DraftPlan harness + 5 mission templates, chem-bio contact + heuristic
> ADMET lead with overclaim lock, shared Python/Go chemistry safety contract
> wired into Go mission screening, hardware SQD parent fields, 84 MCP tools.
> C2–C5 frontiers (SKQD/SqDRIFT, DMET/CCSD embedding, plane-wave periodic,
> full executed QEM matrix, R2 hardware, Chemistry Studio/publication/first-in-
> history) remain planned; Chemistry Studio (functional first slice with
> canonical problem builder, QSE/export/vibrational/chem-bio actions,
> fail-closed claim ladder, provenance and comparison) and the chemistry
> publication bundle/verifier also landed. See `docs/quantum-chemistry-program.md`
> §8 for exact implemented vs remaining status. No “first-in-history” claim is made until the plan's evidence gates
> pass. The 2026-12-17 update follows.

> ⚑ Update (2026-12-17): **current state — cross-platform sandbox host profile +
> pytest slow-tail fix.** On `origin/develop` and `origin/main` at `471c1457`
> (documentation/wiki audit refresh follows), ledger schema is **37**; generated
> counts live in `docs/repo-counts.md` (**200** HTTP route patterns, **234**
> OpenAPI paths / **280** operations, **60** Go packages / **1,553** Go tests,
> **269** Python + **10** bridge test files, **235** console test files / **1,318**
> cases, **36** Rust tests, **9** MCP servers / **69** tools, **211** wiki pages).
> Hosted CI `49986085194` and Console E2E `49986085261` are green on `main` at
> `471c1457`; `develop` runs `49984342741` / `49984342891` are also green, and
> live `kubona-prod` was verified healthy on existing volumes. The macOS/Windows
> sandbox isolation profile is a Linux VM (Lima/Colima on macOS, dedicated WSL2
> on Windows) with Docker Engine + gVisor `runsc`; Docker Desktop direct is
> explicit development `runc` fallback only with no gVisor boundary.
> `scripts/sandbox-host-check.sh` checks host runtimes/remediation and optional
> hardened smoke; verified in the macOS Lima VM (`runsc` smoke) and host `runc`
> fallback, while Windows/WSL2 awaits Windows-user validation/reports. The
> exhaustive Python `test_codesign_slice*` tail was root-caused to repeated eager
> `b.emit()` op-list allocation in `test_eea_circuit_harvested` (198.06 s -> 98.06 s
> after lazy `b.iter_ops()` in 10 test files; 39 passed in 312.45 s), and test-lane
> expectations are documented in `docs/testing.md`. New concept:
> [[cross-platform-sandbox-hosts]]. The 170-item production program is fully
> closed (Wave K K-06..K-10 closed 2026-12-16) and the PQC/security program is
> complete; public guide: [`docs/crypto/PQC_GUIDE.md`](../docs/crypto/PQC_GUIDE.md)
> ([[post-quantum-cryptography-guide]]). Earlier dated blocks below are
> historical snapshots, not current facts.
>
> ⚑ Previous update (2026-12-16): the production hardening and PQC program is
> complete on `develop` at `994ebf84`; ledger schema was **35** (33 dual
> signatures + Merkle transparency, 34 manuscript artifact at-rest envelope
> metadata, 35 optional SLH-DSA archival checkpoint co-signatures). Generated
> counts at that snapshot: **200** HTTP route patterns, **234** OpenAPI paths /
> **280** operations, **60** Go packages / **1,543** Go tests, **269** Python
> test files (+10 bridge), **235** console test files / **1,315** cases,
> **36** Rust tests, **9** MCP servers / **69** tools, **210** wiki pages.
> Hosted CI run `49883522439` and Console E2E `49883522461` were green at
> `994ebf84` on `origin/develop`; live `kubona-prod` was deployed at `994ebf84`
> on existing volumes with hybrid `.kbenv` backups and ML-DSA-65 OAuth issuance
> + legacy EdDSA dual-verify verified. Documentation was refreshed for that
> state with the public PQC guide, adopted policy, docs index, and root
> `README.md` / `AGENTS.md` synchronized.

## What Kubona is

Kubona — Chitonga (Tonga, Zambia), *ku-bona*, "to see" — is the name for an **open-source, MCP-native
quantum-computing platform for autonomous AI agents** — a toolset that lets an LLM agent author, optimize, and
execute quantum algorithms across a federation of hardware providers
(IBM, IonQ, Quantinuum, Rigetti, D-Wave, Azure, Google, QuEra/Pasqal, Xanadu, and more)
behind a single agent interface (source-gap-analysis-plan). The core ambition: turn
quantum processors from isolated scientific instruments into co-processors that an
AI agent can navigate directly (architecture-paper). Kubona is also an **AI-enhanced
science discovery platform**: multi-user labs, user- and agent-created workflows and
agents, and the ability to conduct its own experiments and return organized,
reproducible results — see [[science-discovery]].

The name is the Chitonga infinitive *ku-bona*: *ku-* is the Bantu Class-15
infinitive prefix, *-bona* (Proto-Bantu *-bóna*) the root for seeing,
observing, perceiving. The platform is held to it literally — a claim the
system surfaces must trace to something observed (a measured result, a
ledger receipt, a cited anchor), never to an assertion.

> ⚑ Update (2026-10-30): the production bar is now stated for the actual
> product: **fully functional for a local private deployment**, not a public
> SaaS. The compose stack publishes only `127.0.0.1:8080`/`:3000`, runs
> read-only with dropped caps, and the checked-in
> `scripts/local-deployment-check.sh` refuses a public listener. Cloud egress
> is limited to QPU dispatch (bridge) and opt-in cloud LLM (BYOK, Go core).
> C5b added the governed `POST /api/codesign/rerun` (session-scoped,
> idempotent, estimate-only BYOK; local providers free). B4 keeps diagnostics
> local by default (no telemetry; Sentry/OTLP opt-in). Runbook:
> `docs/local-deployment.md`; evidence and residual operator items:
> [[remaining-work]] and [[audit-topology-map]].
>
> ⚑ Update (2026-12-02): Waves 1–9 (`4816fa34`..`526b9101`) landed the
> server-owned Autonomous Mission Control Plane on Ledger Schema **23**
> (SQLite leases, dual-use screen, ESTRA checkpoints, Fold/Unfold step cards,
> Blame-Before-Repair, measured `human_minutes` + fatigue pause), the
> default-off read-only Lacuna sidecar (`KUBONA_LACUNA_ENABLED=0`, 10
> `literature:read` MCP tools → **9 MCP servers / 69 tools**), per-tenant
> Experiment Atoms & Kubona's own $F_\beta$ + Vendi-diversity Alien Sampler
> (`ResearchMapPanel.tsx`), the pure-NumPy Kubona ML Self-Reliance Spine
> (Datasets, eval-gated Model Registry + rollback, calibrated advisory
> predictors, anchored GNN-MLIP, eval-gated GQE sequence proposer, Hindsight
> auto-reindex), the opt-in sandboxed Lean 4.36 prover service (`sorry2lemma`,
> `merge_proofs`, Sparse PPR premise search, `KubonaLibrary/QecCore.lean` while
> production default stays `4.34.1`), and `kubonad replay --artifacts-dir`.
> See `docs/autonomous-missions-and-alien-sampler.md` and `docs/repo-counts.md`.

> ⚑ Update (2026-12-13): the **170-item production-completion program** is
> closed or explicitly deferred. Wave J closed all **13 partial items** with
> code and acceptance tests (M3 CDR/ISA, durable lab worker, claim summary
> schema **33**, gate pickers, multi-output truth tables, settled-job evidence,
> measured EIG, shared DAG/QEC specs/Lab Knowledge writes, multi-atom geometry
> and QEC LER terrain, tribunal rounds, circuit preview/server defaults, catalog
> confirmation, fleet N/A cards). A first authenticated live browser audit on
> the real compose stack passed **71/71 functional E2E**, **22/22** surface/tab
> URLs with zero page/console/4xx/5xx errors, and **3/3** perf tests; it found
> and fixed the streaming-copilot fallback, proposal target display, and
> unscoped deep-link reads. The plan is **165 `[x]`, 5 `[ ]`** — Wave K K-06…K-10
> cover queue-executor coverage, per-type worker health, copilot retry, hosted
> live sweep, and CI-only visual baselines. Current generated counts:
> **193** routes, **221** OpenAPI paths / **264** operations, **55** Go packages
> / **1,445** Go tests, **252** Python test files, **227** console test files /
> **1,267** cases, **36** Rust tests, **8** MCP servers / **64** tools, **208**
> wiki pages; ledger schema **35**. Full record:
> [[production-completion-and-live-audit-2026-12-13]].
>
> ⚑ Update (2026-12-14, `151f6710`): two major verification and hardening milestones
> landed on `develop` and `main` (both hosted push gates green: `ci.yml` runs
> `49394024318`/`49394032632`, `console-e2e.yml` runs `49394024341`/`49394032550`).
> First, the flagship live browser post-fix audit (`5e53a3c5`) closed 22 UI/science/
> mobile findings and refreshed all 18 Linux `*-390-dark.png` mobile visual baselines
> (`151f6710`). Second, the 5-wave **IBM Quantum Heron Hardware Readiness** program
> (`IBM-01`–`IBM-20`; `41fa6a00`..`151f6710`) hardened Qiskit Runtime v2 (`_extract_pub_counts`
> multi-register `join_data()`, active-instance PAYG `$1.60/s` vs Open `$0/s` billing,
> `max_execution_time`, `service.usage()` `IBM_QUOTA_EXCEEDED` pre-spend guard, paid-only
> Session guard, SPL `PEC_OVERHEAD_EXCEEDED` usage preservation), added deferred
> non-blocking hardware polling, in-memory calibration hot-reload (`UpdateContractDevice`),
> zero-spend `GET /api/quantum/ibm/status` and `POST /api/experiments/hardware/preflight`,
> governed `qec_hardware` with exact 95% Wilson CI, unlocked `N2`/custom/full-space VQE
> and PES/Spin/QAOA Frontier QEM, added `run_allowance_id` parity, multi-tier IBM QPU
> rate cards, OpenBao brokered credential posture, Console Hardware QPU cockpit & QEC
> launch controls, and a 6-test 156-qubit `FakeMarrakesh` hardware-in-the-loop CI suite
> (`$0.00` live QPU spend). README (`aeac0c91`) now explicitly states Kubona's early-stage
> (`v0`) foundation posture alongside its universal long-term goal of handling any quantum
> problem across every hardware modality. Current counts live in `docs/repo-counts.md`
> (updated 2026-12-16: 200 routes, 234 OpenAPI paths / 280 operations, 60 Go packages /
> 1,543 tests, 269 Python + 10 bridge test files, 235 console files / 1,315 cases,
> 36 Rust tests, 9 MCP servers / 69 tools, 210 wiki pages, ledger schema 35). Full record:
> [[ibm-heron-hardware-readiness-2026-12-14]] and `docs/ibm-hardware-readiness.md`.

## The eighteen sources ingested

| Source | What it provides |
|---|---|
| [[source-architecture-paper]] | Theoretical foundation: polyglot stack, [[mcp-and-context-flooding]], [[qir-mlir-compilation]], provider/mitigation/eval survey |
| [[source-gap-analysis-plan]] | Buildable plan: gaps, prior art, federated architecture, phases 0–5, [[karpathy-autoresearch]] engine, x402 monetization |
| [[source-cloudflare-economy]] | The agent resource economy: why Kubona's outputs are monetizable, [[x402]] rail, startup patterns |
| [[source-frontier-repo-audit-2026]] | 25 live repos read end-to-end (remote · HEAD · licence · `path:line`): [[integration-topology-and-licence-discipline]], [[quantum-advantage-realism]], prior-art primitives for memory, governance and packs |
| [[source-agent-protocol-landscape-2026]] | 2026 standards audit: MCP 2026-07-28 & SDK 2.x, AAIF, A2A delegation, AP2 mandates, Qiskit MCP servers, [[protocol-strategy]] |
| [[source-openai-math-corpus]] | 722 manuscripts in 372 families, 162 Lean 4 formalizations, 405 Comparator challenges in the pinned checkout (source document says 811; see [[comparator]]): [[autonomous-mathematical-discovery]], [[formal-proof-verification-lean-comparator]], [[mathematical-physics-anchors]] |
| [[source-leanrea-investigation-2026]] | Live investigation of `aicodeking/leanrea` (`09ba4aa`, MIT): router + traps skill (`skills/kubona/SKILL.md`), benchmark harness (`bench/`), and 29-tool MCP catalog discipline ([[leanrea]], [[leanrea-adoption-plan]]) |
| [[source-llm-circuit-codesign-2026]] | Gu et al. `arXiv:2610.22367v1` (15 Oct 2026, unreproduced): evaluator-guided LLM search, kickmix validity, TQ-cost, routing/history-decode/failure-budget, 7 wins + divsteps: [[evaluator-guided-circuit-codesign]], [[reversible-co-design-patterns]], [[failure-budget-and-frontier]] |
| [[source-magic-state-cultivation-2026]] | Google Willow cultivation (Science Oct 2026, tracked): `~40×` cut, `99.99%` T-fidelity, d3-color→d5-surface graft; magic-state economics for costing |
| [[source-agentic-science-frontier-2026]] | Agentic-science frontier research: benchmark design, autonomy ladders, oversight modes, and the AG-1…AG-24 program |
| [[source-world-labs-atlas-2026]] | World Labs Atlas: image-to-3D/splat generation, posed-image cameras, and the offline asset rails |
| [[source-alien-space-of-science-2026]] | Coherence vs cognitive availability; idea atoms; alien sampling; temporal recovery, portfolio diversity, collapse mode, limits | [[alien-space-of-science]], [[availability-adjusted-discovery-value]], [[kubona-alien-sampler]] |
| [[source-lacuna-research-map-2026]] | Papers → concepts → directions → proposals, source trails, deep research, benchmarks; **318 quantum directions** measured | [[lacuna]], [[research-map-and-directions]], [[lacuna-quantum-coverage-2026-11-29]] |
| [[source-lacuna-research-mcp-2026]] | Hosted read-only MCP (18 tools), measured latencies/sizes, scope/entity caveats | [[lacuna]], [[mcp-and-context-flooding]] |
| [[source-local-ai-stack-2026]] | Local inference/embeddings/fine-tuning/RLVR research + host probe; self-reliance feasibility | [[local-ai-self-reliance]], [[kubona-ml-self-reliance-audit-2026-11-29]] |

## The synthesis (current best understanding)

1. **Build the open layer first.** Kubona's defensible contribution is a fully
   open-source (Apache-2.0) hardware-abstraction + governance layer. Closed platforms
   ([[qbraid]], [[strangeworks]]) are design references and optional interop targets,
   never load-bearing dependencies (source-gap-analysis-plan). The genuinely novel piece
   is the **agentic control/governance layer** — nobody has shipped agent-facing cost
   governance, provenance, or per-call auth for quantum hardware yet.

2. **The architecture decouples peripheral protocols from a Capability Core** — [[protocol-strategy]]:
   the core houses hardware cost governance, provider federation, QIR compilation, and the
   provenance ledger. External access is provided via thin edge adapters: [[mcp-and-context-flooding|MCP]]
   (2026-07-28 stateless core; 9 servers / 96 tools over unified `stdio` and standard Streamable HTTP
   `POST /mcp?profile=...` with server `instructions`, `kubona://` Resources, and workflow Prompts,
   paired with 6 CI-verified external skills under `skills/kubona*`), [[a2a|A2A]] for inter-agent
   delegation (advertised at `/.well-known/agent.json`, alongside `/api/openapi.json` and `/llms.txt`),
   and [[ap2|AP2]] signed mandates for hardware spend authorization. In code-execution mode, agents
   write Python/Rust scripts against the Capability Core inside a sandbox, reducing token overhead by
   up to 98.7%.

3. **Cost governance and provenance are non-optional rail, not add-ons.** A single
   mis-configured VQE run can burn thousands of dollars in minutes. Mandatory simulator
   pre-flight, hard budget ceilings, a two-stage approval gate, immutable audit ledger:
   these are Phase-0/1 features (source-gap-analysis-plan).

4. **The algorithm library is the compounding asset.** The [[karpathy-autoresearch]]
   harness engine autonomously searches ansätze, mitigation configs, and compilation
   passes, accumulating a provenance-backed library of validated configurations — which
   doubles as Kubona's monetizable resource under the [[agent-resource-economy]] thesis
   (source-cloudflare-economy). A planned **meta-level tier** (§13 of the gap-analysis plan)
   closes the flywheel: the library becomes training data that periodically retrains GQE,
   and the improved model becomes the next ansatz-search proposal strategy — under a
   stricter safety tier (versioned/reversible changes, shadow-mode rollout, capability-level
   sign-off beyond the dollar gate, no write access to platform code). See
   [[meta-search-and-self-evolution]].

5. **The production architecture standardizes on Go + TypeScript/Next.js + Python + Rust:**
   The human-facing surface is a read/approve-only control plane implemented in **TypeScript + React/Next.js**
   (with node-based workflow canvases via React Flow, multiplayer presence via Yjs, and deep DOM paper selection),
   talking via WebSockets/gRPC-Web to a high-throughput **Go Backend Orchestrator** (managing thousands of concurrent
   agent loops via goroutines/channels and container sandbox lifecycles). Heavy quantum execution (Qiskit, PennyLane,
   PySCF) runs in dedicated **Python gRPC microservices**, while high-performance compilation runs in a **Rust core**.
   See [[ui-ux-vision]], [[protocol-strategy]], and [[agent-ux-control-plane]].

6. **Kubona is also a science discovery platform.** The same governance rail that makes
   hardware spend safe makes literature grounding, experiment design, and structured
   reporting safe: keypair identities for every actor ([[user-identity-and-profiles]]),
   user/agent-created workflows & agents behind versioned, approval-gated authoring
   ([[workflows-and-agent-authoring]]), scholarly/data integrations as governed MCP
   resources ([[science-data-integrations]]), and an experiment notebook that turns every
   run into an organized, citable result ([[science-discovery]]). The [[karpathy-autoresearch]]
   engine already gives the platform the ability to run autonomous experiment campaigns;
   Phase 6 assembles the collaboration layer on top ([[roadmap]]).

7. **Nothing enters the tree on vibes.** The frontier audit forced an explicit licence/integration
   discipline: submodule / sidecar / blueprint / reference, with **"submodule" a shipping decision,
   not a compliment** — reading a repo yields a citation plus an independent implementation, not a
   dependency ([[integration-topology-and-licence-discipline]]). The audit's real subject is
   *third-party* code: the three unlicensed repos it found are the maintainer's own unfinished WIP,
   which is insight material rather than a licence problem. MPL-2.0's file-level copyleft is
   cleanly compatible with an Apache-2.0 container as long as its files stay distinct.

8. **Cognitive Mesh, Sovereign Air-Gap, and Local-First Quantum Validation:**
   The multi-agent research collective operates across a hybrid LLM fabric configured through an environment- and
   settings-driven plane (`KUBONA_LLM_PROVIDER`, `*_MODEL`, `/api/llm/settings`, with zero hardcoded model IDs in
   code): local inference engines (oMLX on port 8787, Ollama on 11434, LM Studio on 1234) alongside cloud frontier
   providers (NVIDIA NIM, OpenCode, Anthropic, OpenAI). A Sovereign Air-Gap hardware toggle guarantees zero outbound
   network egress. Every quantum algorithm and ansatz must pass a strict **local classical-quantum testing gate**
   (classical ab-initio PySCF RHF/FCI anchors, Qiskit Aer simulation, Clifford canary probes, and Meyer-Wallach
   expressibility checks) before any paid QPU dispatch. See [[ui-ux-vision]], [[fidelity-accounting]], and
   [[implementation-gaps]].
   Paired with [[quantum-advantage-realism]]: the platform records the backend that actually ran,
   always computes a classical anchor, and never claims advantage.

9. **Autonomous Mathematical Discovery and Formal Verification Anchors:**
   The sixth source, [[source-openai-math-corpus]], provides 372 result families, 162 [[lean4]] formalizations,
   and 405 [[comparator]] challenges in the pinned checkout (the source document
   records 811; measured 2026-11-18) integrated as an adopted submodule ([[openai-math]], `submodules/math`,
   Apache-2.0). Mathematical physics proofs (Heisenberg ferromagnet spontaneous magnetization, QAOA optimality on
   the SK spin glass, Haldane gap, MUB dimension 6) establish exact analytical anchors for quantum simulation
   ([[mathematical-physics-anchors]]), while formal proof verification provides an epistemic confidence $\rho = 1.0$
   pathway for autonomous scientific exploration ([[autonomous-mathematical-discovery]],
   [[formal-proof-verification-lean-comparator]], [[frontier-benchmark-saturation]]).

10. **The Epistemic Continuum, Quantum Triage, and Post-NISQ Krylov Methods:**
    Scientific truth is modeled along an **Epistemic Continuum** parameterized by confidence $\rho \in [0, 1]$,
    synthesizing formal machine proof ($\rho = 1.0$) with certified classical bounds ($\rho \to 1.0^-$) and
    stochastic QPU execution ($\rho < 0.90$) ([[epistemic-continuum-and-ontology]]). The platform navigates the
    demise of heuristic NISQ VQE by pivoting to **Quantum Krylov Subspace Diagonalization (QKSD)**, classical
    shadow tomography, reconfigurable neutral-atom arrays (Harvard/QuEra 48 logical qubits), and high-rate
    bivariate bicycle qLDPC gross codes (IBM \[144, 12, 12\]) ([[early-fault-tolerant-quantum-and-subspace-methods]]).
    The automated [[quantum-triage-engine]] uses Family 278 (provable Kohn–Sham representability failure) and
    Family 275 (continuum Coulomb QMA-hardness) to mathematically route only multi-reference, strongly correlated
    systems to paid QPUs, preventing wasteful quantum-washing.

11. **Bilingual Manuscript Synthesis, Verified Peer Review, and Knowledge Lifecycle:**
    Scientific discoveries are synthesized into both machine-checked Lean 4 code and publication-grade modular
    arXiv LaTeX preprints, graded by an automated adversarial peer-review tribunal across mathematical rigor,
    novelty, empirical grounding, axiomatic hygiene, and reproducibility ([[autonomous-manuscript-synthesis-and-peer-review]]).
    High-throughput scientific data is governed by a **4-tier storage architecture** (Tier 0 transient tmpfs,
    Tier 1 Merkle DAG ledger, Tier 2 HippoRAG GraphRAG associative network, Tier 3 reflective strategy bank)
    with first-class negative certificates and an RLVR verifiable flywheel ([[epistemic-information-lifecycle-and-memory]]).

12. **The Scientific Agentic Experience (AX) Triad and Multimodal Mission Control:**
    A comprehensive 3-axis interaction architecture: User $\leftrightarrow$ Agent (calibrated friction Ed25519 cards,
    flight recorder scrubbing, counterfactual forking), Agent $\leftrightarrow$ Agent (Epistemic Tribunal Protocol with
    quorum voting), and Agent $\leftrightarrow$ Interface (A2UI generative scientific widgets) across nine core
    observatory surfaces ([[scientific-agentic-experience-triad]]). Local-first multimodal mission control operates
    with 0 outbound bytes by default while permitting cryptographically budgeted cloud escalations, complemented
    by an in-platform model explorer and direct streaming downloader via [[hugging-face-hub]]
    ([[multimodal-mission-control-and-custom-agents]]).

13. **Literature maps and cognitive availability are the missing epistemic axis:**
    Kubona can prove what it ran, but not whether a direction is *cognitively
    available* to the field. The Alien Space decomposition (coherence vs
    community-relative availability), Lacuna's source-linked paper→concept→
    direction map (ML-first but with **318 quantum directions**), and a Kubona
    in-house sampler on its own experiments/data form a dual-track program:
    consume the external map (Track A) and build the measured, runnable,
    lab-relative sampler (Track B) in parallel. Execution availability — can a
    lab actually run it? — is the extension no current map measures
    ([[alien-space-of-science]], [[research-map-and-directions]],
    [[kubona-alien-sampler]], [[lacuna-quantum-coverage-2026-11-29]]).

14. **Self-reliance requires a learning layer, not just local inference:**
    At audit start Kubona had **0/9 roles local**, lexical-hash embeddings, no
    training/dataset/registry/eval rail, and an n-gram GQE stand-in. **R1a has
    since landed:** oMLX/MLX is the macOS default (Ollama/llama.cpp on
    Windows/Linux, explicit env wins), the deployment runs **9/9 roles on
    oMLX/Inkling-2 Mini 8-bit** (1M context, 41.49 tok/s) with
    `POST /api/llm/test` at **0 USD**, and the host runs Ollama/MLX (M3 Max/128
    GB; 768-d embeddings). oQ4e and Ternary-Bonsai (27B) are measured
    fallbacks. The remaining R0/R1b–R7 program builds
    neural embeddings, dataset/eval/registry, tabular failure/cost/risk models,
    LoRA/QLoRA adapters, verifier-grounded RLVR, and lifecycle/scorecard
    ([[kubona-ml-self-reliance-audit-2026-11-29]],
    [[local-ai-self-reliance]], [[ml-capability-map]]).

15. **The next frontier is evidence validity, not more surfaces:** a
    platform-wide Lacuna audit found Kubona strong at measured execution and
    governance, but missing calibrated uncertainty, causal attribution,
    decision-aware experiment selection, negative-result learning, judge
    calibration, artifact reproduction, and long-horizon reliability. The
    research frontier's bottleneck is the **ideation–execution gap** and
    evaluation validity. The **PRA-01…PRA-24** plan now has working primitives:
    a Go evidence kernel (`pkg/research`, served at `/api/research/*`) and a
    Python science worker (`kubona.research`) cover conformal intervals, judge
    calibration, adaptive precision, GP-EI selection, role routing, process
    evaluation, negative-result storage, causal graphs, the Lacuna client,
    hypothesis gates, debate budgets, tiered memory, artifact verification,
    dynamic benchmarks, QEC decoder/resource/routing/mitigation, barren
    plateaus, MLIP screening, calibration twins, symbolic regression, and
    federated claim checks. The production wiring is live too: eval-card role
    routing, failed-job negative atoms, the Go Lacuna sidecar, Hindsight tier
    consolidation, persistent twin state, and the sandboxed reproduction
    executor. `scripts/research_e2e.py` passes **54/54** live checks
    ([[kubona-platform-research-audit-2026-11-29]]).

16. **Red-team hardening is now a standing gate:** the full-tree audit found
    and fixed a command-shadowing bug, an arbitrary-file-write path, a
    reproduction executor that did not verify output, nondeterministic causal
    ordering, non-finite twin metrics, and the missing Research Evidence
    surface. The remaining Phase D items are stub-truth labels, coverage depth,
    and optional SDKs, not missing PRA mechanisms
    ([[red-team-audit-2026-11-29]]).

17. **Full autonomy needs a mission controller, not another switch:** Kubona
    has stage modes, an agentic switch, halt/rollback, plans, jobs, claims, and
    harness-bound autoresearch loops, but no durable goal object or continuous
    hypothesize→plan→execute→verify loop. Math proof is attestation-only and
    quantum advantage must block without a boundary benchmark. The M0–M5 plan
    builds the server-owned mission control plane. The 2026 frontier adds four
    hard requirements: integrity checks against fabricated work, dual
    discovery/learning gates, formalization audits and classical challengers,
    and long-horizon oversight capacity
    ([[autonomous-scientific-mission-mode-2026-11-29]],
    [[source-autonomous-science-frontier-2026]]).

18. **Mission autonomy’s honest limits are now explicit:** proof synthesis and
    advantage certification are external capabilities; Mission Control,
    availability portfolio, oversight metrics, and external benchmark gates are
    buildable but not yet productized. The mission runner blocks rather than
    fakes these outcomes
    ([[mission-mode-honest-limits-2026-11-29]]).

19. **External dependencies are now explicit:** Lean 4 is vendored as the
    `openai/math` submodule plus a pinned `lean-toolchain`/image (not the Lean
    compiler as a submodule); IBM has only **19 s** left this Open Plan period;
    and ASB (`Open-SSI/autonomous-science-bench`, Apache-2.0) is the best
    pinned submodule + sidecar lab benchmark. No GPL/proprietary lab stack is
    admitted into core
    ([[external-dependencies-audit-2026-11-29]]).

20. **Lean 4.36 is the migration target, not yet the default:** 4.36.0
    (2026-11-16) is the latest stable release and replaces the archived
    comparator with in-core `lake comparator`/`lake check` plus five bundled
    kernels; it also bundles `lean-beam-mcp`. The corpus is measured at
    **405 pass / 0 exclusions** with 18 patches; the inner sandbox changed from
    `landrun` to `bwrap`, and source-mode bwrap is verified on a real Linux
    userns host (Colima Ubuntu 24.04.4). The 4.36 dependency overlay
    (Mathlib `fc4f59e` + core pins) reaches 18,303 jobs and the OAI source,
    with `RadialMoments` still failing; the full `lake build OAI` attempt
    reached 171,722 jobs with 8,440 failures, dominated by missing Mathlib
    `.olean.server`/`.ir` artifacts plus source-level 4.36 `Set`/API changes.
    The default stays 4.34.1 until the remaining OAI source port and full
    OAI build close ([[lean-4-36-migration-audit-2026-11-29]];
    `docs/lean-4.36-migration-runbook-2026-11-29.md`).

- **Provenance hygiene (2026-09-27):** the `ghp_…` PAT in a gitignored clone's remote URL is
  **verified dead** (401), but the same sweep found a *live* `gho_…` token sitting in plaintext in
  `~/.git-credentials` because `credential.helper=store` is set globally — an operator-machine
  problem, not a repo problem, and the one secret still open
  ([[risks]], [[secrets-and-workload-isolation]]). One folder cited as external prior art turned out
  to be a clone of Kubona's own repository ([[source-frontier-repo-audit-2026]]). The clone folder is scratch and gets deleted; claims must
  resolve to a live URL + SHA + `path:line`. Own repos with no `LICENSE` are **not** on this list:
  insight mining needs no grant, and the only check is at release time.
> ⚑ Science-capability audit (2026-11-09): the executable science spine is
> now chemistry/QAOA/physics (H2/LiH/BeH2/H2O VQE, PES, QAOA, H2 deflation
> excited states, H2 reaction energy, spin-chain VQE/exact readout, PySCF
> anchors, Aer shots, and governed QPU parent rails). `kubona.science.lattice`
> resolves, exact finite-scope law discovery is live as `conjecture_run`, and
> `/api/discovery/plan|run` sequences bounded real experiment jobs. Remaining
> gaps are breadth and external validation: live hardware spin-chain
> acceptance, general-molecule excited/reaction workflows, conjecture novelty
> boundaries, and launch UI. See [[core-scientific-capability-gaps]] and
> `docs/core-scientific-capabilities-2026-11-09.md`.
>
> ⚑ Implementation update (2026-11-10, `119749e` / `de3428c`): several of those
> gaps have since closed in the shipped platform:
> - **Canonical 19-kind result envelope:** all 19 `kind` variants in
>   `platform/contracts/experiment-result-v1.schema.json` decode and validate in
>   Go (`pkg/experimentresult`, `TestSchemaKindEnumMatchesDecoder`), fold into
>   `CampaignExperiment` state (including failed jobs as negative records and
>   `result_receipts`), and export with Ed25519 signatures via
>   `/api/sessions/{id}/experiment-export`.
> - **Expanded chemistry & condensed-matter engines:** caller-supplied
>   closed-shell STO-3G `vqe` and multidimensional RHF/STO-3G BFGS
>   `geometry_optimization`, `vqe_repeats` variance, `H2`/`LiH`/`BeH2`/`H2O`
>   active-space `excited_state` and atomization `reaction`, 1D `spin_chain`
>   (`tfim`, `heisenberg`, `xxz` with anisotropy and multi-start `L-BFGS-B`),
>   `quimb` open-boundary MPS/DMRG `thermodynamic_limit` (including the
>   `TNLinearOperator` fix verified through `N=16`), exact 2D TFIM
>   `lattice_dynamics` quench (`expm_multiply`), calibration-aware
>   `hardware_pes` with reviewed rate-card pricing preview, opt-in OpenAlex
>   novelty lookup (`external_novelty`), and multi-step `DiscoveryProtocol`
>   (`then` / `->` / `;`, 1–5 governed jobs across all molecules and kinds).
> - **Live IBM `ibm_fez` acceptance (`docs/live-qpu-2026-11-09.md`, Open Plan `$0.00`):**
>   4-iteration SPSA hardware-in-the-loop VQE (`da0b1703`, `-1.1254 Ha`,
>   `claimable:false`), ZNE VQE (`5f0064eb`), active-space LiH (`1b6bb0ec`),
>   HILO QAOA (`7014cd0c`), and `spin_chain_hardware` (`1ad0e5fb`, TFIM `n=3`,
>   `-2.278125` vs exact `-3.00902212`, `claimable:false`) all completed with
>   live calibration refresh and signed receipts; hardware chemical accuracy
>   and live `hardware_pes` execution remain open.
> - **Production hardening & Observatory Console UX:** `api.Server` and
>   `jobs.Runner` share one live `FidelityGate`, settlement hooks wire across
>   `AdoptExternalJob` / `SyncQuantumBridgeJobStatus` / `executeJob`, sandbox
>   execution refuses without `kubona-quantum-runner:1.2.0` (no `python:3.*-slim`
>   fallback), `ledger/obligation.go` locks all DB calls, and the Console adds
>   the **Experiment & Discovery Lab** modal (`Cmd+E` / `Ctrl+E`), `ResultsStudio`
>   linear series SVG charts & pre-claim report tables, native `<dialog>`
>   top-layer dismissing, `startViewTransition`, and IME guards. The local-private
>   `kubona-live` Docker Compose stack (`kubonad :8080`, `console :3000`, `bridge`
>   UDS) runs healthy on `127.0.0.1`, and repository history/dependabot hygiene is
>   clean (`Co-Authored-By` `noreply` trailers excised, stale `dependabot/*`
>   branches deleted).

## Where the blueprint is unsettled

The full ledger of undecided and under-understood items is [[questions]] —
Sections A–G are settled; **Sections H/I answered 24 questions (Q-69…Q-92)**
for the literature-map/Alien-Space and ML self-reliance programs (mechanically
enforced: any `status: open-question` page without a questions row fails
`wiki-lint --strict`). Four tensions are worth naming here because they are
strategic rather than technical:

- **Open-source vs. qBraid's 34-device lead.** Kubona deliberately starts with 2–3
  providers and differentiates on the agentic governance layer. Is that enough? See
  [[risks]] for the full register, and [[questions]] Q-21 for the provider choice.
- **Export control / jurisdiction** across autonomous cross-border job routing — scoped
  to Phase 5, still unresolved at the level of *who is liable*, not which API is called.
- **Core vs. v2 for science discovery.** Roughly 40% of the concept pages describe the
  discovery platform; roughly one phase and no human surface does. That mismatch is
  [[questions]] Q-17 (closed 2026-10-10 as CORE, not v2; v1 scope boundary settled 2026-10-26 in [[kubona]]).
- **Local self-reliance vs frontier capability.** Local-first inference/learning
  protects sovereignty and offline science; cloud teachers give frontier quality.
  The R0–R7 program keeps local as the default and cloud as an explicit teacher
  ([[kubona-ml-self-reliance-audit-2026-11-29]]).

## Settled constraints (Q-02, closed 2026-10-10)

Five load-bearing commitments, each enforced by tests and depended on by other
subsystems — changing any of them needs a new decision and a log entry:

1. [[integration-topology-and-licence-discipline]] — submodule/sidecar/blueprint/reference topology; nothing unlicensed crosses into the core.
2. [[quantum-advantage-realism]] — never claim advantage; every artefact carries backend, classical anchor, and receipts (enforced: claim grammar validators, tribunal attestation rules).
3. [[spend-mandates-and-delegation]] — no spend without a verified mandate; sub-mandates bounded; revocation propagates (enforced at every dispatch entry).
4. [[cost-governance]] — ceilings, pre-flight, and the L0–L3 ladder with live grant/revoke checks (enforced in Go admission and Python preflight).
5. [[epistemic-continuum-and-ontology]] — tier thresholds and the collapse gate (enforced in both epistemics implementations with tests).

Criterion used: *settled = invariant enforced by tests + depended on by other subsystems*.
Everything else stays `adopted` deliberately — understood, not yet chosen.

> ⚑ Correction: this page previously listed *"six-language stack risk
> (Rust/TS/Dart/Py/JS/±Go)"* as live. Verified 2026-09-27: the prototype contains
> Python (141 files), Rust (2 sources) and Dart (12 files) only — the `.ts/.js` files in
> the tree are venv and Flutter build artefacts. The stack collapsed to three without a
> decision being recorded, which is a win the wiki never claimed. Recorded here so the
> reversal stays visible.
>
> ⚑ Resolution (2026-10-08): Superseded by concrete implementation. The prototype
> has expanded to include the Go 1.24 core orchestrator (`platform/core/`, 24 packages,
> 58 tests) and the Next.js 16 / TypeScript 5.8+ console (`platform/console/`, 9 observatory
> surfaces), concretely realizing the production tripartite architecture described in §5.

- **Mainza/Milimo reuse claims** — repo-level verified 2026-08-16 ([[mainza-milimo-foundation]]:
  milimoquantum, MilimoClaw, afreval are public and match the headline claims); code-level
  specifics still need inspection before lifting patterns.
- **User/agent-created workflows widen the trust surface** — how much autonomy do
  agent-created agents get, and who approves capability changes? See the §13.4-style safety
  rail in [[workflows-and-agent-authoring]].
- **Science-data licensing/TOU** — fetched literature and datasets must carry license flags
  and citation provenance ([[science-data-integrations]]); which sources are free enough
  for autonomous ingestion?

## How design moved from paper to plan

See [[design-evolution]] — the full §10 "what changed" table (4→11+ providers, RBAC→OAuth
+PQC, monolith→federated MCP, heuristic→hard cost governance, no provenance→content-addressed
ledger, code-gen evals only→canary CI + behavior evals).

## Blueprint status & prototype evidence

**Two registers, kept apart deliberately.** This wiki is the **blueprint**: insights,
options, and decisions that shape Kubona. `platform/` is a **prototype scaffold** written
*before* most of the insights here were ingested. Its passing tests are evidence about
mechanisms — what is easy, what is hard, what a real SDK actually demands — and are *not*
evidence that a design decision has been made. [[questions]] Q-01 asks what the
prototype's role should be; until that is answered, no phase gate here counts as a
blueprint milestone.

**Status census (current, 2026-12-24).** **214 pages**: `settled` 6 ·
`adopted` 78 · `candidate` 15 · `tracked` 75 · `reference` 12 · `source` 18 ·
`living` 10 · `open-question` 0 (`49` entities · `142` concepts · `18` sources ·
`5` meta). Vocabulary: [[index]] §status legend. Read it as *decidedness*, never
as completion. Counts are generated; see [[index]] and `docs/repo-counts.md`.

> ⚑ Historical census (2026-12-17): 211 pages — `settled` 6 · `adopted` 77 ·
> `candidate` 15 · `tracked` 73 · `reference` 12 · `source` 18 · `living` 10 ·
> `open-question` 0 (`49` entities · `139` concepts · `18` sources · `5` meta).

> ⚑ Historical census (2026-10-29): 154 pages — `settled` 6 · `adopted` 62 ·
> `open-question` 0 · `candidate` 13 · `tracked` 47 · `reference` 9 ·
> `source` 10 · `living` 7. Kept as a dated snapshot.
>
> ⚑ Census update (2026-11-18, `scripts/wiki-lint.py --strict`): **168 pages** —
> `settled` 6 · `adopted` 65 · `candidate` 13 · `tracked` 56 · `reference` 9 ·
> `source` 11 · `living` 8 · `open-question` 0 (`48` entities · `104` concepts ·
> `11` sources · `5` meta).

> ⚑ Performance posture (2026-11-18): a measured audit found the Go edge fast
> where the path is simple (`/api/health` 24–32k req/s at c=20, 1.9 ms p99) and
> unmeasured where it is not (`/api/sessions` 1.3–1.7k req/s, 161 ms p99, with
> no pprof or Go benchmark to attribute it). The mechanical gaps (no Go-API
> compression, chunked large JSON, missing session ordering indexes, unbounded
> SQLite pool), the fixed compute strategy (statevector only, no chemistry
> cache, transpile level 1), and the console's disabled compiler/PPR features
> are tracked as PERF-01…PERF-15 in [[performance-engineering-2026-11-18]].
>
> ⚑ Memory posture (2026-11-18): the agentic store has real tenant/IFC
> isolation and bounded banks, but **no global budget** (50k memories = 97.3
> MiB live heap, all tenants loaded at boot), the advertised decay never runs,
> and the compute bridge's 28-qubit cap peaks at **4,172 MiB on a 4 GiB
> container** while Aer's memory ceiling defaults to host RAM. Memory is
> tracked as MEM-01…MEM-22 in [[memory-management-2026-11-18]], sharing
> PERF-01/02/05/08/12.

> ⚑ Census update (2026-11-10, `scripts/wiki-lint.py --strict`): **156 pages** —
> `settled` 6 · `adopted` 62 · `open-question` 0 · `candidate` 13 · `tracked` 49 ·
> `reference` 9 · `source` 10 · `living` 7 (`48` entities · `93` concepts · `10`
> sources · `5` meta).

### What the prototype has empirically answered

`platform/` — Python tests across 178 files (`pytest platform/tests/`; exact case count generated in `docs/repo-counts.md`) + bridge
contract suites + 34 Go packages (test-func count generated in `docs/repo-counts.md`; `go test ./...`, vet clean) +
console test cases across 74 Vitest files (generated in `docs/repo-counts.md`) + Rust `qir-core` (20 tests) and `ifc-core`
(9 tests), all green locally and in CI as of 2026-10-29. Live counts are generated
in `docs/repo-counts.md`; this paragraph is a dated snapshot.
(see [[full-platform-audit-2026-10-12]], [[remaining-work]], and the Round-2/3
production-readiness audits).
Each phase below had a gate test, and each passes **on simulators** — plus two
governed live-QPU Bell runs (`ibm_marrakesh` 2026-10-26, `ibm_fez` 2026-10-29)
with estimate→reserve→settle measured end to end (see [[ibm-quantum-platform]]).

> ⚑ Snapshot update (2026-11-20, `0fdba803` / `853a476e`, `docs/production-audit-2026-11-20.md`):
> Completed the 6-phase local-private production hardening audit.
> `docs/repo-counts.md` records **156** HTTP route patterns, **48** Go packages
> (**1167** Go test functions), **189** Python test files (**7** bridge files),
> **160** console test files (**852** source cases; **304** Node + **549**
> Chromium Vitest runtime), **34** Rust tests (`qir-core` + `ifc-core`), **6**
> MCP servers (**38** tools; stdio + Streamable HTTP `:8123`), and **168** wiki
> pages. Console contracts stand at **220 modeled / 16 client-only / 0
> unmodeled** (`188` OpenAPI paths, `191` schemas). Added HTTP RO-Crate 1.1 +
> W3C PROV-JSON + CRediT manuscript export, full Console `AG-1..24` / Publication
> parity (`ResearchPipelinePanel`, `OversightGovernancePanel`, `PublicationPanel`
> verify/export, live `MemoryPanel` retraction, `LabOpsPanel` tenant agentic
> default, restart-orphan `sleeping` loop settlement), muted-by-default Attention
> Director audio, `useDismissiblePopover` outside-click/`Escape` dismissal,
> Pauli endianness / active-space Fock projection / Rayleigh-Ritz variational
> enforcement, and hardened `qir-core` / DR / CI gates. Verified with an 18/18
> live rebuilt stack E2E run (local Strata offline during run) and relaunched
> `compose.prod.yml` with all 5 containers healthy.

> ⚑ Snapshot update (2026-11-25, R2 ZNE audit; commits `96a3ca2f` / `a2640825`):
> Phase-4B hardware validation tightened the H₂ ZNE interval from ±38 to ±11 mHa
> but **did not achieve R2**: the point is 2.743 mHa, the raw/ZNE difference CI is
> ±12.965 mHa, and the improvement (7.256 mHa) is not separated. The offline audit
> found the scale axis mixed global all-gate folding with local 2Q-only folding
> (nominal `[1,2,3,4]` → total-gate ratios `[1.0,1.2,3.0,1.6]`), so the fit was not
> on a noise coordinate; more shots alone leave a ±6.96 mHa lack-of-fit floor. The
> prototype now uses one all-gate local mechanism, records the measured axis, keeps
> per-scale histograms, and fails closed on an invalid axis, inadequate model,
> overlapping difference CI, or `|Δ| > 1.6 mHa`. Full record:
> [[hardware-validation-r2-2026-11-25]]. The prior 1.4 RU window was consumed by
> this subset. That axis has since run on hardware; see the 2026-11-26 update.
> The old 2.743 mHa result remains historical, not a valid claim.

> ⚑ Snapshot update (2026-11-28, autonomous QEC/lab + live hardening): the
> M1–M4 lab infrastructure and Q1–Q5 console surfaces are landed (ledger schema
> **22**): authoritative `qec_runs` with deterministic `experiment_key`, staged
> `have_we_tried`, notebook, CAS search checkpoints, content-addressed artifacts,
> `kubonad replay`, and spool anchoring (M1); BPE-calibrated context budgets,
> cache-safe prompt assembly, three-stage compaction, and a 10-checkpoint restart
> drill (M2); bitemporal `lab_claims`/`lab_disputes` with write-time contradiction
> detection and feedback-gated lesson promotion/retirement (M3); durable leased
> `lab_tasks` and typed Blackboard envelopes with blinded coordinator cycles (M4).
> The console exposes **Blackboard Lab**, **QEC Discovery Studio**, **Lab Claims
> Studio**, typed **Research Pipeline** nodes/edges, and lab-admin WebCrypto
> manuscript signoff. The 2026-11-27 live sweep closed 18 W1–W4 findings across
> bridge, ledger, API, and console. QEM state: ZNE remains invalid; four CDR runs
> solved model adequacy and raw separation (`χ²_red 0.426–1.232`, `6.4–12.8σ`),
> `C1`/`C3` passed 40/40, and strict single-job `≤ 1.6 mHa` reproduction is
> **0.193 mHa** open. **0.384519 RU / 19 s remain**; no further QPU spend this
> period. Full records: [[autonomous-qec-discovery-and-lab-infrastructure]],
> [[hardware-validation-r2-2026-11-25]], `docs/lab-and-qec-discovery.md`.

> ⚑ Snapshot update (2026-11-26, R2 corrected-axis hardware run; 3.799795 RU):
> the all-gate axis is valid on `ibm_kingston` and `ibm_fez`, but **R2 is still
> not achieved**. Three 5-scale, 8192-shot ZNE jobs gave 7.365 mHa (±6.924),
> 0.483 mHa (±9.111), and 5.595 mHa (±10.028); every run failed model adequacy
> or the paired difference CI, and two identical `ibm_fez` runs differed by
> **5.112 mHa**. The 0.483 mHa point was not reproducible and is not a claim:
> the fixed-asymptote model is statistically inadequate (χ²_red 3.68/4.81;
> lack-of-fit p 0.012/0.0024), the non-identity expectations do not decay to
> zero, and the point moves by up to 11 mHa between total-gate and
> calibration-weighted axes. The model residual, not shot noise, is the floor.
> **6.200205 RU / 369 s remain; no further ZNE shots.** Next: a calibrated
> non-unital noise-model/PEC or CDR pilot with the same claim gates. Full
> record: [[hardware-validation-r2-2026-11-25]].

> ⚑ Snapshot update (2026-11-18, `fe31d1af` + live Lean proof):
> `docs/repo-counts.md` records **156** HTTP route patterns, **48** Go packages
> (**1166** Go test functions), **189** Python test files (7 bridge files),
> **159** console test files (**850** cases), **32** Rust tests, **6** MCP
> servers (**38** tools; stdio + Streamable HTTP gateway), and **168** wiki
> pages. Console contracts stand at **191 modeled / 16 client-only / 0
> unmodeled** (`166` OpenAPI paths, `165` schemas, `190` operations). Ledger
> schema was **16** at that snapshot (now **36** as of 2026-12-17; see the current update above). The agentic benchmark
> runs **13 tasks at 11/13 pass@1** (HVA-6 solves the 8-site TFIM to 0.0027 Ha;
> QAOA p2/p3 reach 0.899/0.948; H2 chemical accuracy passes at 0.640 mHa; the
> 8/6-site HEA TFIM tasks remain failures). The Lean comparator ran a live
> kernel proof (`ThreeStateSupercritical`, `live_kernel_proven`, API-accepted
> attestation). Console ratchets: raw palette **0**, raw buttons **368**, forms
> **44/195**, coupling **50/51**; `transition-all` and arbitrary motion values
> are zero-tolerance. Re-verify the gate on the exact pushed commit before
> citing “green”.

> ⚑ Snapshot update (2026-11-14, `develop` working tree): `docs/repo-counts.md`
> records **154** HTTP routes, **41** Go packages (**1032** Go test functions),
> **185** Python test files, **152** console test files (**809** test cases),
> **32** Rust tests, **6** MCP servers (**38** tools), and **160** wiki pages.
> Console contracts stand at **173 modeled / 14 client-only / 0 unmodeled**
> (`149` schemas, `151` OpenAPI paths). The raw-palette debt baseline is **0**
> after the role-named scale/colour migration; `transition-all` is
> zero-tolerance in CSS and source. New rails: runtime skills
> (`SKILL.md`, body-free prompt, `load_skill` sections), recorded decision
> evals (`kubonad eval-llm`, Brier/ECE, ModelPicker status, opt-in gate), and
> real-Chromium component tests. Re-verify the gate on the exact pushed commit
> before citing “green”; hosted CI remains tied to that commit.

> ⚑ Snapshot update (2026-11-11): `docs/repo-counts.md` records **141** HTTP
> routes, **37** Go packages (**868** Go test functions), **183** Python test
> files, **127** console test files (**667** test cases), **32** Rust tests,
> **6** MCP servers (**38** tools), and **156** wiki pages. The console
> contract inventory stands at **144 modeled / 14 client-only / 0 unmodeled**
> (`123` schemas, `131` OpenAPI paths), adding session-scoped `GET/PUT
> /api/workbench/view` viewport persistence (`pkg/api/server.go`,
> `route_policy.go`) and campaign-scoped replan filtering (`pkg/agents/replan.go`).
> The Console ships warm-graphite (`Dark graphite`) and `Light paper` themes
> plus contrast, density, and reduced-motion axes (`console-token-lint.mjs`
> down to a `14`-occurrence baseline), Spatial Workbench card folding and Web
> Worker DAG layout (`proof-dag.worker.ts`), a non-blocking **Experiment &
> Discovery Lab** right drawer (`Cmd+E`), direct `SpatialCanvas` molecule
> object views, in-Arena `Hardware QPU` views, queued `pendingRefresh` SSE
> invalidation, mount-only auth/config boot, and mobile `390×844` drawer
> ergonomics. Verified locally against `kubona-live` (Docker Compose +
> Playwright); hosted CI status stays tied to the pushed commit.

> ⚑ Snapshot update (2026-11-10, `119749e`): `docs/repo-counts.md` now records
> **140** HTTP routes, **37** Go packages (**862** Go test functions), **183**
> Python test files, **120** console test files (**610** test cases), **32**
> Rust tests, **6** MCP servers (**38** tools), and **156** wiki pages. The
> console contract inventory stands at **142 modeled / 14 client-only / 0
> unmodeled** (`121` schemas, `130` OpenAPI paths). Live IBM `ibm_fez`
> runs on `2026-11-09` (`docs/live-qpu-2026-11-09.md`) added SPSA HILO VQE, ZNE
> VQE, active-space LiH, HILO QAOA, and `spin_chain_hardware` (honest
> `claimable:false` limits; Open Plan `$0.00`).

> ⚑ Correction (2026-10-30): the operator confirms the first **paid** QPU run
> on 2026-10-28. The 2026-10-29 `ibm_fez` entry above remains the free-plan
> probe that was cancelled and settled to `$0.00`; attach the paid run's
> deployment ledger/run id before quoting its backend or cost.

> ⚑ Correction: the 2026-10-08 text here read "213 Python + 58 Go + 3 Rust +
> 1 Flutter test". The Flutter/Dart stack was retired 2026-10-04 (stack
> ruling, [[roadmap]]); the counts grew as the Go core became the load-bearing
> implementation (84 routes, single `kubonad` binary).
>
> > ⚑ Correction (2026-10-17, C6 + A1): 71 → 76 → 84. New since the earlier count:
> > `sessions/context|export|import`, `vault/leases/revoke`,
> > `jobs/{id}/cancel`, the S8 console-support routes, `/api/capabilities`,
> > `/api/tenants/refund`, and the 6 Ed25519 session-auth routes
> > (`/api/auth/challenge|login|logout|whoami|sessions|revoke`). Counts are
> > prose and prose rots — recount with
> > `rg -o 'HandleFunc\("[^"]*"' platform/core/pkg/api/server.go | sort -u | wc -l`.

- **P0** federated MCP servers + gateway + provider trait + local simulator + capability
  schema + Apache-2.0 → the four-server split is workable over stdio MCP.
- **P1** sessions + cost governance + x402-compatible payments + ZNE + Rust `qir-core` →
  a budget ceiling genuinely stops a runaway VQE loop rather than merely logging it.
- **P2** 8 capability-schema entries (a phantom no-plugin `cuda-q` entry was removed),
  wire cutting, identity/delegation, loop supervisor + control server, LangGraph shim,
  4-tab Flutter console → a loop can be watched and interrupted over MCP.
- **P3** hybrid PQC transport (X25519+ML-KEM768), per-call identity-aware auth, immutable
  ledger audit, canary CI, provenance-as-resource → tampering is rejected on the wire.
- **P4** autoresearch engine (four-part harness contract), Search Mode beating a
  hand-designed baseline, GQE 4th harness, algorithm library, §13 meta-loop, behaviour
  evals, provider-registration SDK → the compounding-asset idea runs as code.
- **P5** xanadu + dwave breadth, export-control routing, multi-tenant scale, x402 +
  library metering, meta-loop auto-apply (staged).
- **P6** workflow engine, agent registry/personas (no escalation), experiment notebook,
  scholarly integrations, full discovery loop → a tenant-scoped lab completes
  ground→experiment→report→archive with every claim traced to a ledger or citation.

> ⚑ Update (2026-10-23, [[observatory-lens-audit-2026-10-23]]): the
> Observatory lens (Surface 1/9 AX triad) has since landed P0–P6 as
> prototype fact — Tier-1 walkable lab (Morse terrain, pavilion,
> Attention Director, ambient audio), Vault pre-registration with
> surprise scoring, seven `world.*` MCP tools (catalog 29→36 tools),
> and the opt-in Atlas sidecar (snapshot posing, depth-conditioned
> chisel with a live warp-route consumption proof, v1a webhooks,
> reservation ledger). Live-verified against the beta API: pose, chisel
> and generate succeed; text-to-image is in sustained upstream outage
> (0/4, `TRANSIENT_UPSTREAM`). Current suites: Go `pkg/api` full green,
> console 48 files / 229 tests green, `tsc` + eslint clean, wiki lint
> clean (149 pages). Browser-run P1 end-to-end and burn-dashboard
> numbers remain operator-side.

### What no prototype test can answer

> ⚑ Update (2026-10-29): three of these have since been answered — a **real QPU run**
> (governed Bell runs on `ibm_marrakesh` 2026-10-26 and `ibm_fez` 2026-10-29 with
> full spend governance; see [[ibm-quantum-platform]]), a **public repo** (visibility
> flipped 2026-10-26, Q-27 closed; dependabot hygiene complete), and a **green release
> gate** (21 enforced checks, branch protection, runs on record in the audit page).
> What remains genuinely outside tests: a **third-party-human security review**
> (Round-2/3 audits were independent but in-repo, not third-party), **business
> sign-off** on monetization (P5), and the **human surface** at production scale.
> The release gate that was decorative in September has been green and enforced
> since 2026-10-28 (runs `40777490046`, `40786519756`, `40803947946`).

> ⚑ Correction (2026-10-29): the passage below is retained verbatim as the
> pre-October record. Superseded since: the **real QPU run**, the **public repo**,
> and the **never-passed CI** claims (see Update box above); the **private by
> decision** posture (repo is public since 2026-10-26, Q-27). Still open as
> written: third-party-human review, business sign-off, human surface at scale,
> volume eval corpora, real payment rail, GQE retraining on a GPU host.

These need a human, a wallet, or the outside world — which is why the roadmap's remaining
work is not "finishing the code": a **real QPU run** (P1/P2 gates say *real QPU*); a
**third-party security review** (P3); a **public repo plus a merged outside PR** (P4 — which the Q-25 ruling now also defers, since it
cannot be satisfied while the repository is private by decision);
**business sign-off** on monetization (P5); and the **human surface**, whose spec is the
observatory surfaces ([[agent-ux-control-plane]]) and whose build is the Next.js console
(P6, [[questions]] Q-22). Also outstanding: volume eval
corpora, a real payment rail, GQE retraining on a GPU host, and a `ci.yml` push pipeline that
had **never passed** (17 recorded runs, every one a failure) while `scripts/ci.sh` ran green
locally — the release gate the roadmap treats as load-bearing was decorative on the machine that
ships code. It went green for the first time on 2026-09-29: the gate's pass/fail rule existed in
two files and had silently diverged, and one function (`release_gate()`) now decides
([[implementation-gaps]]). **M0 closures landed:** single non-`/tmp` state root,
fail-closed production auth, `kubona serve`/`doctor` entrypoints, x402 fail-closed unless
a real verifier is injected. Full register: [[implementation-gaps]].

> ⚑ Correction (2026-10-26, Q-27 closed): the repo posture below is superseded —
> `github.com/mainza-ai/kubona` is **public** (GitHub API `private:false`). The
> flip conditions named here were met: Q-01 answered, blueprint contributor-legible
> (0 open questions, mechanically enforced). Apache-2.0 at publication was
> honored; historical residue (`dev-docs/`, `.obsidian/`) was excised via
> `git filter-repo` on 2026-10-26 with history rewritten. Retained verbatim as
> the pre-flip record:
>
> **Repo posture.** `github.com/mainza-ai/kubona`, **private by decision**: the operator keeps it
> closed while the blueprint is still being designed, because a public repo without a settled
> direction attracts contributions the project cannot direct. The flip is therefore gated on the
> blueprint becoming *contributor-legible* — Q-01 answered (what `platform/` is for) plus enough
> of the method layer to say what to build first — not on a date and not on Phase 0, which passed
> weeks ago. Apache-2.0 at publication remains committed; historical repository residue
> (`dev-docs/`, `.obsidian/`) has been completely excised via `git filter-repo` and rewritten
> history pushed to origin ([[questions]] Q-27, [[risks]]).

> ⚑ State update (2026-11-30, framework/SDK currency): the application Python
> rail is on **Qiskit 2.6.2** (latest); the only 1.3.3 pin was the frozen
> `kubona-quantum-runner:1.1.0` autoresearch sandbox. The runner is now
> **1.2.0** (Qiskit 2.6.2, aer 0.18.4, runtime 0.52.1) and the harness/live loop
> were revalidated. Main Python patch pins, `uv` 0.13.10, Node 24 LTS, console
> dev-dep patches, Go x/crypto, Rust 2024, Python 3.11.18, Debian trixie, and
> the QEC runner were updated; CI uv/Node pins follow. TypeScript 7, ESLint 10,
> pnpm 12, Python 3.15, and quimb 1.16 are tracked blockers with measured
> upstream constraints. The Qiskit HumanEval corpus is not wired to the
> code-execution runner (missing adapter) and its evidence is 1.1.0. Report
> [[framework-sdk-audit-2026-11-30]], plan
> [[framework-sdk-modernisation-plan-2026-11-30]]. No QPU spend; no push.


## 2026-12-20 implementation round (E-01…E-24)

- Authoritative MCP↔Go plane (E-01/E-02): MCP cost/execution/control/provenance delegate to kubonad over HTTP when `KUBONA_MCP_PLANE=go`; local in-process fallback requires explicit `KUBONA_MCP_PLANE=local`; all tool results normalize to `{ok, data|error, meta}` with structuredContent and MCP `isError:true` for failures; `kubona://health` publishes profiles/scopes/dependencies/sidecar availability and the protocol compatibility matrix (`docs/mcp-protocol-compatibility.md`).
- Publication standards (E-04/E-05/E-06): Chemistry and manuscript exports use RO-Crate **1.2** with license/author/ORCID/cite-as/checksums + FAIR Signposting Link headers; dry-run Zenodo/DataCite validation and opt-in sandbox adapter with idempotent draft→uploading→uploaded→published ledger state; detached Ed25519+ML-DSA-65 artifact manifests (`main.pdf.sig` / `verify-signature`) and explicit build/sign response semantics.
- Contract consistency (E-07/E-08/E-10/E-11): `/api/experiments/kinds` catalog (22 guided kinds, schemas/examples/cost/claimability), top-level result-envelope projection on job views, QEC uniform evidence fields + DRAT proof-obligation truthfulness + report-lint warnings/threshold checks/benchmark cards, research capabilities detail, mission/lab lifecycle schemas + stale-lease recovery + QEC import quarantine metadata (`KUBONA_ALLOW_EXTERNAL_QEC_RUNS=1`).
- Experience/tooling (E-12/E-13/E-14/E-15/E-16/E-17/E-18/E-22): hardened disposable scenario scripts, literature offline fixture/cache discovery + dynamic 10-tool count, QIR preview/version refusal honesty, backup verified-vs-configured + contract/artifact env diagnostics, theme/mobile/reduced-motion a11y axes, real browser Chemistry publication + signed artifact verify flow, MCP 2025-11-25/2026-07-28 dual-era compatibility/polling tasks evaluation, provider health + NVIDIA alias reconciliation in `/api/llm/settings`.

## 2026-12-23..24 BioAlign v2 & supply-chain hardening

- **BioAlign v2 (`bioalign-core` + full structural-biology governance):** Landed the zero-dependency Rust `platform/crates/bioalign-core` accelerator (with deterministic Python fallback), 5 modes (`align`, `search`, `multimer`, `local_motif`, `msta`), flexible multi-domain hinge and `2M` circular permutation DP, AlphaFold/Boltz PAE domain segmentation, `lDDT-Cα`/Dali `S`/chirality/coiled-coil diagnostics, 3Di prefiltering, tenant-scoped gzip CAS (`/api/bio/structures`), air-gap-gated opt-in RCSB/AFDB fetch (`/api/bio/fetch`), typed biological conjectures (`/api/bio/conjectures`), pure-BioAlign Table D manuscript composition + wet-lab overclaim lint, fast jump-ahead mmCIF Console UI, and opt-in `Dockerfile.bioalign-engines` ([[bioalign-structural-alignment]], `docs/bio-align.md`).
- **Supply-chain & vulnerability closures:** Upgraded `qiskit-ibm-runtime 0.52.1 → 0.53.0` (`samplomatic 0.22.0`), `langgraph 1.2.24 → 1.3.6` (`langgraph-sdk 0.4.17`, `langsmith 0.18.3`), `diskcache 5.6.3 → 5.6.4`, and `Dockerfile.quantum-runner`, migrating completely off `orjson` to `meteorjson 3.13.0`. Retired `.trivyignore` to **0 active CVE ignores**, pruned 5 resolved exceptions from `platform/contracts/dependency-audit-exceptions.json`, and closed all 4 `orjson` Dependabot alerts on `main` (`#22/#24/#25/#26` fixed; `#27` `Pillow 13.0.0` `PIL.ImageMath` dismissed `not_used` with bounded `2027-03-15` CI expiry gate; see [[risks]]). Live repository counts remain authoritative in `docs/repo-counts.md`.
