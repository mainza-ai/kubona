---
type: catalog
date: 2026-08-16
updated: 2026-12-31
tags: [index]
status: living
---

# Index

Catalog of every page in the wiki (215 pages), updated on every ingest. When answering a
query, read this first to find relevant pages, then drill in.

> **What this wiki is.** The **blueprint** for Kubona — the accumulated insight used to
> shape the platform *before and while* it is implemented. It is not a build log, and the
> state of the code is not the state of the design. Start at [[questions]] for what is
> still unresolved; read [[implementation-gaps]] only for prototype facts.
>
> **Licence:** This living knowledge base and all blueprint specifications are licensed under
> [Creative Commons Attribution 4.0 International (CC-BY-4.0)](https://creativecommons.org/licenses/by/4.0/).
> Platform implementation code is licensed under [Apache-2.0](https://www.apache.org/licenses/LICENSE-2.0).

## The blueprint layers

Not a directory split — a reading map. Any page belongs to one layer; when a new idea
arrives, place it here first and it will find its page.

| Layer | What belongs | Pages | Decidedness |
|---|---|---|---|
| **L0 · Method** | How Kubona is allowed to *know* and *claim*: evidence classes, anchors, credibility, ontology | [[quantum-advantage-realism]], [[evaluation-and-benchmarks]], [[provenance-and-reproducibility]], [[claim-credibility-wavefunctions]], [[epistemic-curvature]], [[fidelity-accounting]], [[forensic-audit-2026]], [[mathematical-physics-anchors]], [[formal-proof-verification-lean-comparator]], [[epistemic-continuum-and-ontology]], [[quantum-triage-engine]] | mostly `adopted` with mathematical grounding |
| **L1 · Control** | The governance rail that makes agent spend survivable | [[cost-governance]], [[spend-mandates-and-delegation]], [[run-scoped-allowance-threat-model]], [[security-and-pqc]], [[post-quantum-cryptography-guide]], [[blood-native-control-plane]], [[secrets-and-workload-isolation]], [[cross-platform-sandbox-hosts]], [[secret-rotation-runbook]], [[user-identity-and-profiles]], [[provider-capability-schema]], [[quantum-cloud-pricing]] | `adopted`, with AP2 mandates anchoring the approval gate |
| **L2 · Compute** | Compilation, providers, mitigation, the machine itself | [[qir-mlir-compilation]], [[agentic-qir-compilation]], [[protocol-strategy]], [[mcp-and-context-flooding]], [[nisq-and-hybrid-orchestration]], [[error-mitigation]], [[hardware-validation-r2-2026-11-25]], [[ibm-heron-hardware-readiness-2026-12-14]], [[circuit-cutting]], [[vqa-vqe]], [[barren-plateau]] + provider entities, [[qiskit-mcp-servers]], [[early-fault-tolerant-quantum-and-subspace-methods]], [[divstep-packing]], [[circuit-codesign-production-readiness]], [[circuit-codesign-followups]], [[circuit-codesign-implementation-plan]], [[bioalign-structural-alignment]] | `adopted` mechanisms, `tracked` vendors, dual-model register allocation |
| **L3 · Research** | Autonomy that compounds: search, meta-search, packs, the discovery loop, memory | [[science-discovery]], [[autonomous-qec-discovery-and-lab-infrastructure]], [[karpathy-autoresearch]], [[meta-search-and-self-evolution]], [[five-ring-research-loop]], [[multi-agent-research-collective]], [[quantum-domain-packs]], [[agentic-memory-and-observability]], [[autonomous-ansatz-optimization]], [[differentiable-quantum-stack]], [[autonomous-mathematical-discovery]], [[frontier-benchmark-saturation]], [[epistemic-information-lifecycle-and-memory]], [[autonomous-manuscript-synthesis-and-peer-review]], [[publication-pipeline]], [[multimodal-mission-control-and-custom-agents]] | `adopted` core research mechanisms |
| **L4 · Surface** | Where a human sees and limits the agent | [[ui-ux-vision]], [[copilot-drawer-layout-audit-2026-11-17]], [[agent-ux-control-plane]], [[workflows-and-agent-authoring]], [[confidentiality-lattice-provenance]], [[scientific-agentic-experience-triad]], [[frontend-backend-ui-ux-audit]], [[feedback-loops-and-notifications]], [[observatory-spatial-representation-layer]], [[runtime-honesty-and-commit-policy]] | `adopted` cognitive cockpit & AX triad |
| **L5 · Ecosystem** | How it gets used, funded, and extended by others | [[agent-resource-economy]], [[x402]], [[cloudflare]], [[aaif]], [[a2a]], [[ap2]], [[integration-topology-and-licence-discipline]], [[openai-math]], [[hugging-face-hub]], [[cloudroom]], [[rea]], [[leanrea]] | 1 `settled` policy; standard delegation, model hub, and payment rails; `reference` agent-room + REA + leanrea prior art |

## Overview & meta

| Page | Summary |
|---|---|
| [[questions]] | **The work-list.** Open questions and design forks — what is known, what is missing, what the answer unblocks. Closed answers live in its Closed table (the single source; this page does not enumerate them). Read first. Every `status: open-question` page must have a row there — enforced by `scripts/wiki-lint.py --strict` (Q-32, closed 2026-10-12; index presence alone is not enough). |
| [[overview]] | Synthesis: what Kubona is, what is decided, and what the prototype has actually answered. |
| [[roadmap]] | Phases 0–6 read as **acceptance criteria**, not progress: gates, dependencies, team loading. |
| [[implementation-gaps]] | Prototype gap register: what the scaffold does vs. what production requires. Code facts only. |
| [[production-completion-and-live-audit-2026-12-13]] | 2026-12-13 close-out (dated): Wave J closed all 13 partial items, Wave K records five open live-audit follow-ups, schema 32 at that date, and the authenticated 22-surface browser sweep (71/71 functional E2E, zero live errors). |
| [[live-functional-audit-2026-12-20]] | 2026-12-20 live functional audit (dated): real HTTP/API/MCP/browser tests on the live compose stack and isolated HEAD stack; findings F-01…F-09 (MCP scopes/expiry, chemistry envelopes, stale deployment, SQD claim policy, local LLM compose gap, OpenAPI, fidelity freshness, eval routing, anonymous console noise). |
| [[live-audit-remediation-plan-2026-12-20]] | 2026-12-20 implementation plan derived from the live audit: L-01…L-11 work packages, acceptance tests, sequencing, and verification gates. |
| [[platform-architecture-diagram]] | Mermaid map of the running platform (services, ports, stores, call paths). Current snapshot 2026-12-20: `227` routes / `303` OpenAPI paths / 362 operations, schema **37**, 9 MCP servers / 96 tools; the Mermaid diagram below was refreshed 2026-12-20. Refresh after any service/port/store change. |
| [[audit-topology-map]] | Deployment topology: current 2026-12-20 correction (227 routes / 303 OpenAPI paths / 362 operations / schema 37 / 9 MCP servers / 96 tools; default services `bridge`/`preflight`/`kubonad`/`mcp`/`console` + opt-in profiles) over the verified 2026-10-29 Compose/UDS snapshot. Refresh after any compose/port/auth change. |
| [[cloudroom-adoption-plan]] | Ordered implementation plan for Cloudroom-mined patterns (S1–S8, all landed 2026-10-17). |
| [[rea-adoption-plan]] | Updated Kubona × REA improvement report + production plan (R0–R6, all landed 2026-10-17). |
| [[rea-conflicts-and-remediation]] | Conflicts vs the REA plan (C1–C6) with remediation decisions and landed slices (2026-10-17). |
| [[leanrea-adoption-plan]] | Kubona × leanrea measurement, report + implementation plan (Phases L-A, L-B, L-C / L1–L5 landed 2026-10-17). |
| [[leanrea-conflicts-and-remediation]] | Conflicts vs the lean plan (LC1–LC10) with decided remediations and landed sequencing (2026-10-17). |
| [[agent-subsystem-consolidation]] | P1-4 design record: inventory, target shape, sequenced migration (Step 1 + Step 2 wire-shape freeze landed 2026-10-17; Steps 3–5 queued). |
| [[remaining-work]] | Execution leftovers with owners: operator deeds, queued programs, conditionals (landed work recorded in place). |
| [[open-backlog-2026-11-15]] | Reconciled open backlog at `ce149481`: P0 truth blockers, P1 missing loops, P2 debt, deliberate deferrals, and phased plan. |
| [[optional-enhancement-plan-2026-11-01]] | Post-production optional plan: API versioning, external alert routing, deeper assistive-technology audit, deferred hardening. |
| [[full-system-test-plan]] | Diagram-complete test plan: per-node batteries basic → complex, LLM-assisted scenarios, entry/exit criteria (`candidate` — awaiting approval). |
| [[full-tree-roadmap]] | Code-read implementation roadmap: verified defects and fixes in Waves 0–2 (all 64 items landed 2026-10-17). |
| [[full-platform-audit-2026-10-12]] | Full completeness audit: 73.0% implemented across 30 scored components, with inventory, evidence tiers, refutations corrected, and remaining work by owner. |
| [[log]] | Append-only chronological changelog. |

## Status legend (frontmatter `status:`)

Describes **how decided** something is — never how finished.

| Value | Meaning | Used by |
|---|---|---|
| `settled` | A decision or standing policy. Treat it as a constraint; changing it needs a new decision and a log entry. | [[integration-topology-and-licence-discipline]], [[quantum-advantage-realism]], [[spend-mandates-and-delegation]], [[cost-governance]], [[epistemic-continuum-and-ontology]], [[divstep-packing]] |
| `adopted` | Understood and relied upon; we would build this way today. Weaker than `settled` — the cost may not be known yet. | core mechanism concepts |
| `open-question` | The insight is incomplete or the fork is undecided. Indexed in [[questions]]. | philosophy pages, autonomy model, discovery layer |
| `candidate` | Proposed for integration or reuse; integration topology not yet committed. | [[openbao]], [[univer]], [[openqasm]], [[model-optimizer]], own repos |
| `tracked` | External landscape (vendor, SDK, standard) observed for change. No position taken. | provider entities, [[x402]], [[aaif]] |
| `reference` | Prior art or another project mined for *method* only. Never load-bearing supply. | [[qbraid]], [[strangeworks]], [[hindsight]], own WIP |
| `source` | An ingested source record. Immutable once written. | the 18 pages under `sources/` |
| `living` | Meta pages that never settle. | overview, roadmap, index, log, questions |

**Census (215 pages = 49 entities · 143 concepts · 18 sources · 5 meta), 2026-12-31:**
`settled` 6 · `adopted` 79 · `open-question` 0 pages · `candidate` 15 · `tracked` 75 ·
`reference` 12 · `source` 18 · `living` 10 (lint-counted). All production-readiness decisions
(Q-49..Q-57) were resolved 2026-10-27; implementation residuals are tracked in
[[production-readiness-audit-2026-10-26]]. No page carries `status: open-question`, so the page
census shows 0. Six `settled` against 78
`adopted` keeps the honest reading: the load-bearing constraints are **chosen**, everything
else remains **understood**. `settled` stays small by rule — each entry needed test
enforcement plus dependents ([[overview]] §Settled constraints); new candidates must meet
the same bar.

**Machine-checkable:** `python3 scripts/wiki-lint.py --strict` enforces this vocabulary, the
canonical `sources` keys, link and index integrity, and the no-`dev-docs`-anchors rule.
Run it after any batch edit; clean (`214 pages`) on 2026-12-24.

## Taxonomy note (Q-03, closed 2026-10-10): no `claim` page type

Q-03 asked whether the wiki needs a `claim {claim, evidence-class, conditions,
falsifier}` type alongside entities/concepts/sources. Decision: **no new type.**
Rationale: every claim-shaped insight filed so far fits an existing concept page
plus a machine-readable counterpart that already exists — the ledger `claim`
record (`ClaimRecord.to_ledger_payload`: rho, verdict, probabilities, evidence
refs, policy digest) and the `ScientificClaim` schema (vocabulary + provenance +
credibility field). A fourth page type would add taxonomy cost (lint rules, index
mapping, author guidance) for no new expressiveness; claims live as concept
sections backed by ledger records, and the falsifier lives in the linked tests.
Revisit only with a concrete claim that fits nowhere.

## Sources (18)

| Page | Source doc | Sources this touched |
|---|---|---|
| [[source-agentic-science-frontier-2026]] | 2025–2026 web research on autonomous science agents, benchmarks, self-driving labs, provenance | [[agentic-science-frontier-2026]] |
| [[source-alien-space-of-science-2026]] | *The Alien Space of Science* (NeurIPS 2026): coherence vs cognitive availability, idea atoms, alien sampling, temporal validation, collapse mode, limits | [[alien-space-of-science]], [[concept-atoms-and-direction-clustering]], [[availability-adjusted-discovery-value]] |
| [[source-lacuna-research-map-2026]] | *Lacuna: A Research Map for Machine Learning*: paper→concept→direction→proposal map, build pipeline, source trails, deep research, benchmarks; **measured quantum coverage** | [[lacuna]], [[research-map-and-directions]], [[lacuna-quantum-coverage-2026-11-29]] |
| [[source-lacuna-research-mcp-2026]] | Lacuna Research MCP: hosted Streamable HTTP, 18 read-only tools, measured latencies/sizes, scope/entity caveats | [[lacuna]], [[mcp-and-context-flooding]] |
| [[source-external-dependencies-2026-11-29]] | Lean 4 submodule/toolchain, live IBM usage, ASB repo/licence, open-source lab benchmarks | [[external-dependencies-audit-2026-11-29]] |
| [[source-lean-4-36-release-2026-11-29]] | Lean 4.36.0 release notes/assets, comparator/check/kernels, Mathlib 4.36 pin, sample corpus and comparator tests | [[lean-4-36-migration-audit-2026-11-29]] |
| [[source-autonomous-science-frontier-2026]] | 2026 autonomy frontier: REE/ASB/SCI-AGENT-EXAM/AIRS/NatureBench/AstaBench, AI Scientist, Co-Scientist, AlphaProof Nexus/h1, IBM advantage, A-Lab, long-horizon safety | [[autonomous-scientific-mission-mode-2026-11-29]] |
| [[source-local-ai-stack-2026]] | Local AI/ML stack 2026: llama.cpp/Ollama/MLX/vLLM, embeddings, LoRA/QLoRA, RLVR, host probe (M3 Max, 128 GB) | [[local-ai-self-reliance]], [[kubona-ml-self-reliance-audit-2026-11-29]] |
| [[source-architecture-paper]] | *The Ultimate AI-Quantum Agentic Platform* — architectural design & integration strategy | MCP, QIR/MLIR, providers, mitigation, eval |
| [[source-gap-analysis-plan]] | *Gap Analysis, Architectural Expansion, and Implementation Plan* — companion plan | Everything; the operational blueprint (+ §13 self-evolution) |
| [[source-cloudflare-economy]] | *Cloudflare, x402, and the Agent Resource Economy* — podcast insights | [[agent-resource-economy]], [[x402]], startup patterns |
| [[source-frontier-repo-audit-2026]] | *Frontier repository audit* — 25 live repos read end-to-end (remote · HEAD · licence · path:line) | Integration classes, licences, prior-art primitives |
| [[source-agent-protocol-landscape-2026]] | *Agent Protocol Landscape & Standards Audit* — 2026 primary-source audit of MCP, A2A, AAIF, AP2, Qiskit MCP | [[protocol-strategy]], [[spend-mandates-and-delegation]], [[mcp-and-context-flooding]] |
| [[source-openai-math-corpus]] | *OpenAI Math Manuscript Collection & Formal Proofs* — 722 manuscripts in 372 families, 162 Lean 4 formalizations, 405 challenges in the pinned checkout (source: 811) | [[autonomous-mathematical-discovery]], [[formal-proof-verification-lean-comparator]], [[mathematical-physics-anchors]], [[openai-math]] |
| [[source-leanrea-investigation-2026]] | *leanrea live-repo investigation* — 8 KB skill + benchmark read end-to-end (remote · HEAD · licence, nothing cloned) | [[leanrea]], [[leanrea-adoption-plan]] |
| [[source-llm-circuit-codesign-2026]] | *LLM-guided quantum circuit co-design* — Gu et al. `arXiv:2610.22367v1` (14pp + SI 29pp, unreproduced) | [[evaluator-guided-circuit-codesign]], [[reversible-co-design-patterns]], [[failure-budget-and-frontier]] |
| [[source-magic-state-cultivation-2026]] | *Magic-state cultivation on Willow* — Google Quantum AI, Science Oct 2026 (tracked vendor result) | [[failure-budget-and-frontier]], [[fidelity-accounting]] |
| [[source-world-labs-atlas-2026]] | *World Labs Atlas / Marble 2 beta docs* — full 23-page live-contract read, Oct 2026 (nothing cloned) | [[observatory-spatial-representation-layer]], [[observatory-lens-audit-2026-10-23]], [[world-labs-atlas]] |

## Entities (49)

| Page | What it is |
|---|---|
| [[kubona]] | The platform itself — scope, posture, naming |
| [[buzz]] | Block/Mainza open-source hive-mind workspace — identities, event log, workflow triggers (design reference) |
| [[hindsight]] | vectorize-io memory sidecar: banks, retain/recall/reflect, budgeted recall over MCP |
| [[lacuna]] | Tiptree research map: papers, concepts, directions, proposals, authors/venues; ML-first with **318 quantum directions**; sidecar integration class |
| [[paperclip]] | paperclipai: four-plane MCP access governance, low-trust presets, task watchdog |
| [[gods-eye-view]] | bilawalsidhu: per-layer policy modules with machine-checked import/package boundaries |
| [[chickensoup]] | Maintainer's own credibility-wavefunction + real-Qiskit VQE repo — own WIP, mined for method and honest-degradation habit |
| [[mainza-consciousness]] | Maintainer's own repo: testable memory lifecycle worth reimplementing, next to Dirichlet-as-quantum theatre; source of the PAT incident |
| [[openqasm]] | OpenQASM 3 ANTLR grammars — the parse contract for agent-authored circuits (grammar-only submodule) |
| [[openbao]] | MPL-2.0 secrets engine, run as a sidecar so the Apache-2.0 core stays unencumbered |
| [[univer]] | Apache-2.0 office engine: formula engine, action recorder, data validation for the console |
| [[model-optimizer]] | NVIDIA: schema-pinned recipe tree (`modelopt_recipes/`) — the pack discipline Kubona copies |
| [[unsloth]] | Local LLM run+train: fast LoRA fine-tuning for the GQE flywheel, personas, private lab models |
| [[qbraid]] | Closed commercial hardware-abstraction platform; design reference, not a dependency |
| [[strangeworks]] | Closed enterprise "unconventional computing" orchestrator |
| [[nvidia-cuda-q]] | GPU-accelerated simulator; open-source components usable as default backend |
| [[aws-braket]] | AWS's managed quantum cloud; access path to IonQ/QuEra + SV1/DM1 simulators; Program Sets |
| [[cloudflare]] | The agent-economy infrastructure vendor (Crawl Control, Monetization Gateway) |
| [[x402]] | Payment rail on HTTP 402; sets a price, agent pays, edge verifies; x402 Foundation |
| [[aaif]] | Agentic AI Foundation: Linux Foundation body stewarding MCP, goose, AGENTS.md |
| [[a2a]] | Agent2Agent protocol: Linux Foundation standard for opaque inter-agent delegation |
| [[ap2]] | Agent Payments Protocol: Google/industry open standard for signed spending mandates |
| [[qiskit-mcp-servers]] | IBM's official MCP server collection for Qiskit and IBM Quantum |
| [[qiskit]] | IBM's SDK; V2 primitives (Sampler/Estimator), transpilation to ISA, runtime |
| [[ibm-quantum-platform]] | IBM Quantum Compute Service live-document hub: guides, instances, Sampler/ISA, limits, calibration, retired QPUs |
| [[pennylane]] | Quantum ML / VQA framework; differentiable circuits, parameter-shift |
| [[microsoft-azure-quantum]] | Q# language + QDK + Resource Estimator; topo/Majorana target |
| [[google-cirq]] | Pulse-level, fine-grained gate control; Google hardware |
| [[dwave]] | Quantum annealing; Ocean SDK; QUBO/CQM; Leap cloud |
| [[ionq]] | Trapped-ion provider; direct API, EQC, ~99.99% 2Q fidelity |
| [[quantinuum]] | Trapped-ion, tket compiler, Helios; highest logical-qubit density |
| [[rigetti]] | Superconducting; pyQuil, Cepheus multi-chip |
| [[neutral-atom-quera-pasqal]] | QuEra/Pasqal/Infleqtion; analog Hamiltonian simulation, Pulser |
| [[xanadu-strawberry-fields]] | Photonic/CV quantum computing |
| [[mitiq]] | Open-source error-mitigation toolkit (ZNE, PEC, CDR) |
| [[qiskit-circuit-knitting]] | Circuit cutting for width/depth-limited hardware |
| [[karpathy-autoresearch]] | Reusable LLM self-improvement loop; Kubona's object-level engine + §13 meta-tier |
| [[qflow-studio]] | Credential-safe quantum evidence-sharing UI precedent |
| [[ibm-quantum-composer]] | Reference circuit-editor UI; bidirectional code↔diagram sync |
| [[arxiv-mcp-quantum]] | Prior-art paper proving MCP-for-quantum is a real, non-dependency field |
| [[mainza-milimo-foundation]] | Existing codebase (Milimo Quantum, Finance Claw, AfrEval) cited as reusable de-risking |
| [[openai-math]] | Adopted submodule (`submodules/math`, Apache-2.0): 372 result families, Lean formalizations, reasoning traces |
| [[lean4]] | Interactive theorem prover and functional language; formal verification engine in `openai/math` |
| [[comparator]] | Automated formal verification challenge harness for Lean 4 enforcing strict axiom integrity |
| [[hugging-face-hub]] | Open-weights repository & API; in-platform GGUF/MLX quantization search and direct air-gapped downloader |
| [[cloudroom]] | Multi-agent workspace & runtime prior art (idempotency, disk hysteresis, loop sleep/drain, session bundle migration) — method reference, never supply |
| [[rea]] | Receipt- and obligation-driven agent runtime (`morluto/rea`) — method reference for envelopes, obligations, coverage, and typed error contracts |
| [[leanrea]] | aicodeking skill: REA results with no MCP server (router + traps + benchmark template) — method reference, never supply |
| [[world-labs-atlas]] | World Labs: spatial intelligence world model, Marble 2 Beta API, sidecar generative lens for the Observatory |

## Concepts (139 total across this table, Overview & meta, and the layer map)

| Page | What it is |
|---|---|
| [[protocol-strategy]] | Decoupling the Capability Core from peripheral edge adapters (MCP, A2A); code mode vs tool calls |
| [[spend-mandates-and-delegation]] | AP2-style signed mandates for QPU spend authorization and A2A inter-agent delegation |
| [[mcp-and-context-flooding]] | Model Context Protocol; Tools/Resources/Prompts; 9 mounted servers / 96 tools; SSE `Last-Event-ID` & code-execution mode |
| [[qir-mlir-compilation]] | Hardware-agnostic intermediate representation: Rust `qir-core` (OpenQASM 2.0/3.0 subset → QIR LLVM/JSON, bundled in `kubonad`) & refused multi-dialect MLIR |
| [[vqa-vqe]] | Variational algorithms: H2/LiH/BeH2/H2O/custom geometry, PES, excited/reaction, SPSA HILO VQE & QAOA on `ibm_fez` |
| [[barren-plateau]] | Vanishing-gradient phenomenon; WBP detection; GQE alternative |
| [[error-mitigation]] | ZNE / PEC / CDR (`ZNEResult` refit, `measured:false` / `claimable:false` invariant, live `ibm_fez` ZNE VQE, batched `hardware_pes`) |
| [[ibm-heron-hardware-readiness-2026-12-14]] | IBM Heron hardware readiness (`IBM-01`–`IBM-20`): register-agnostic `SamplerV2` counts, PAYG/Open active-instance billing & quota guard, deferred polling, `qec_hardware`, zero-spend status/preflight, `FakeMarrakesh` CI (`adopted`) |
| [[circuit-cutting]] | Partitioning large circuits; ILP cut placement; overhead math |
| [[nisq-and-hybrid-orchestration]] | Noisy intermediate-scale reality; Qiskit Serverless / Pilot-Quantum |
| [[cost-governance]] | Pre-flight, budget ceilings, approval gate, burn-rate telemetry |
| [[provenance-and-reproducibility]] | Content-addressed experiment ledger; queryable by agents |
| [[security-and-pqc]] | Security model + 2026-12-16 PQC implementation: hybrid TLS/envelopes, dual signatures/Merkle/SLH-DSA, OAuth ML-DSA-65, per-call auth, audit |
| [[post-quantum-cryptography-guide]] | World-usable PQC implementation guide (docs/crypto/PQC_GUIDE.md): standards, migration playbook, testing/ops runbooks, Kubona lessons (`adopted`) |
| [[provider-capability-schema]] | Data-driven provider onboarding; capability/json contract |
| [[quantum-cloud-pricing]] | Provider pricing models + financial telemetry (per-second, per-shot, AQT, Program Sets) |
| [[agent-resource-economy]] | Attention→resources reframe; 5-layer stack; startup patterns |
| [[agent-ux-control-plane]] | Human oversight: circuit viz, loop inspector, approval console, experiment notebook, labs/workflows view (→ [[ui-ux-vision]] for the full spec) |
| [[evaluation-and-benchmarks]] | Code-gen evals + hardware canary CI + agent-behavior evals |
| [[local-simulation-test-scenarios]] | 10 adopted co-pilot/console scenarios, local-sim only (2026-10-11) |
| [[ui-honesty-audit-2026-10-11]] | Console theater/violations audit + ordered fix list (`tracked`) |
| [[e2e-scenario-audit-2026-11-30]] | Real end-to-end scenario audit: 49 Playwright tests, 26/26 pipeline, 54/54 research, 34 security/QEC/lab checks, 14 resilience checks; P1/P2 findings (`tracked`) |
| [[e2e-remediation-plan-2026-11-30]] | Phased implementation plan for the E2E findings: deployment freshness, empty-reply refusal, agent experiment tool, mission adapters, formal rail, autoresearch runner (`tracked`) |
| [[framework-sdk-audit-2026-11-30]] | Framework/SDK currency audit: Qiskit 2.6.2 main vs the old 1.3.3 runner, Python/Node/Go/Rust/Docker inventory, compatibility blockers, and verified upgrades (`tracked`) |
| [[framework-sdk-modernisation-plan-2026-11-30]] | U1–U16 modernisation plan: runner 1.2.0, Python/Node/Go/Rust/Docker upgrades, TS/ESLint/pnpm/Python-3.15 blockers, freshness gates (`tracked`) |
| [[docker-desktop-e2e-2026-11-30]] | Docker Desktop close-out: 54/54 UI, 54/54 research, 26/26 pipeline after the verifier fix; research/autoresearch root causes, build/RAM/Playwright runner gaps, D1–D11 plan (`tracked`) |
| [[chat-interface-audit-2026-10-11]] | Chat vs SaaS standards + vision gaps + build batches (`tracked`) |
| [[production-agentic-audit-2026-10-11]] | No-tool-use verdict, template-state proof, phased production plan (`tracked`) |
| [[production-completion-audit-2026-10-11]] | B/C/D/E completion verification + phased build plan with checkboxes (`tracked`) |
| [[meta-search-and-self-evolution]] | The §13 second tier above the autoresearch loop: revises *how* Kubona searches; GQE flywheel, stricter safety gate |
| [[science-discovery]] | Kubona as an AI-enhanced science discovery platform: the 7-stage discovery loop, self-experimentation, systematic results |
| [[user-identity-and-profiles]] | Every actor (human or agent) is a keypair identity: profiles, labs, delegable+revocable authority |
| [[workflows-and-agent-authoring]] | User- and agent-created workflows & agents; triggers, gates, registry, safety rail |
| [[science-data-integrations]] | Literature & domain data (arXiv, OpenAlex `external_novelty`, PySCF classical anchors; MPDS/EPO OPS gated) as governed MCP resources |
| [[market-intelligence-capability]] | Gather→curate→store ecosystem intelligence (TQI-model report, 2026-10-11): entity schema, ER, tiered validation, versioned snapshots — `candidate` |
| [[ui-ux-vision]] | Console/UX specification & measured science surfaces (semantic dark/light axes, Spatial Workbench auto-framing, `Cmd+E` drawer, `ResultsStudio` SVG charts, native `<dialog>`, generated console test counts in `docs/repo-counts.md`; manual AT pending) |
| [[design-evolution]] | Comparison: what the paper got right vs. what the plan expanded |
| [[risks]] | Risk register (updated 2026-12-24): supply-chain `orjson`/`diskcache` closures & `Pillow` tracking, PQC, cross-platform sandbox host profile, lab-queue/copilot closures, export routing, calibration & anti-overclaim gates, scrubbed history |
| [[bioalign-structural-alignment]] | BioAlign v2 governed protein C-alpha alignment/search/multimer/local-motif/MSTA (`bioalign-core` Rust accelerator + Python fallback), PAE/pLDDT masking, tenant CAS, opt-in fetch, typed bio conjectures, Table D manuscript gating (`adopted`) |
| [[blood-native-control-plane]] | Blood (`anomalyco/blood` v0.0.29) native control-plane daemon (`kubonad-blood`), AWS-LC PQC `0x11EC` facade, bidirectional Go↔Blood schema-37 SQLite + `flock`, `pkg/verify` formal proofs, QIR/BioAlign/IFC drop-in cores, MCP/TUI/LLM rails, and hardened `compose.blood.yml` overlay (`adopted`) |
| [[quantum-advantage-realism]] | The anti-quantum-washing policy: never claim advantage; backend, classical anchor and interval travel with every artefact |
| [[agentic-science-frontier-2026]] | Frontier research synthesis: what agent-led science can do, Kubona gaps, AG-1…AG-9 plan (`tracked`) |
| [[five-ring-research-loop]] | The outer discovery loop as five rings (Observe → Hypothesise → Compute → Audit → Communicate) plus Ring 0's watchdog discipline |
| [[claim-credibility-wavefunctions]] | Claims as amplitude vectors: credibility scored from source diversity + engagement + priors, collapsed by verification, audited by a tribunal |
| [[epistemic-curvature]] | Curvature of the belief manifold as the signal for where research effort is actually informative |
| [[fidelity-accounting]] | Fidelity budget rail (`EvaluateAdmissionFloorOnly`, live `FidelityGate` sharing, calibration freshness & age checks, pre-QPU refusal) |
| [[autonomous-ansatz-optimization]] | Ansatz genomes searched as data (catalogs, MEW scores, noise-aware selection) by an `ansatz-scout` role |
| [[differentiable-quantum-stack]] | PennyLane as the differentiable engine: workflow, noise, circuit cutting, resource specs — wrapped, never forked |
| [[agentic-qir-compilation]] | QIR/MLIR compilation driven by agents: capability-aware lowering, resource passes, cost from the same compiler |
| [[quantum-domain-packs]] | Domain science as versioned, schema-pinned packs (`kubona.science.lattice.HubbardModel` / `dmrg.py` now implemented; `kubona.*` allowlist) |
| [[multi-agent-research-collective]] | Roles, signed events, trust ladders and watchdogs: how many agents share one research ledger safely |
| [[agentic-memory-and-observability]] | Memory lifecycle (type, decay, consolidation) and the observability that makes agent claims checkable |
| [[confidentiality-lattice-provenance]] | Labels that flow with data: information-flow control as part of the provenance record |
| [[secrets-and-workload-isolation]] | Vault sidecar, scoped tokens, sandboxed workloads — and the credential incidents that taught us why |
| [[cross-platform-sandbox-hosts]] | macOS/Windows Linux VM host profile (Lima/Colima, WSL2) with Docker + gVisor `runsc`; explicit `runc` dev fallback only, host-check script and validation status |
| [[secret-rotation-runbook]] | Secret inventory, rotation order, and verification (procedure only, no values) (`adopted`) |
| [[integration-topology-and-licence-discipline]] | Submodule / sidecar / blueprint / reference + licence rules; submodule is a shipping decision, not a compliment |
| [[forensic-audit-2026]] | Comprehensive forensic code audit and empirical verification matrix across all 89 pages & platform tiers |
| [[full-wiki-audit-2026-10-12]] | Full 113-page read + plan-vs-code audit: hygiene findings, gaps, ranked improvements, G/H/I plan |
| [[deep-implementation-audit-2026-10-12]] | Line-by-line code verification: completed/partial/absent/poor lists with file:line + J/K/L plan |
| [[wiki-current-state-audit-2026-11-18]] | Current-state reconciliation: stale counts/status corrected, 405 challenges, live Lean proof, 166-page census | [[index]], [[overview]], [[remaining-work]] |
| [[full-system-audit-2026-10-26]] | Round-1 live audit findings register: fixed items with pins + open items with evidence (`tracked`) |
| [[audit-remediation-plan]] | Fix plan for open audit findings: Now/Next/Gated sequencing with acceptance tests (`tracked`) |
| [[audit-remediation-todos]] | Sequenced execution list for the remediation plan: Phase-0 decisions, file-anchored slices, pins, landing checklist (`tracked`) |
| [[observatory-lens-audit-2026-10-23]] | Observatory lens deep-dive audit vs live Atlas contract: handover corrections, missed findings, P0–P6 completion plan (`tracked`) |
| [[observatory-plan-gap-audit-2026-10-23]] | Plan-vs-implementation gap audit: phase-gate verdicts, R-01–R-30 remaining work, live-proof ledger (`tracked`) |
| [[quantum-hardware-gaps-2026-10-24]] | QPU provisioning, provider wiring, frontend config gaps G1–G11 with dispositions; R-32/R-33/R-34 proposals (`tracked`) |
| [[production-readiness-audit-2026-10-26]] | Round-2 full-source production audit: 10 P0 blockers (bridge auth, import forgery, sandbox escape, money rail, CI, anchors, comparator, claim theater), claim ledger, phased plan (`tracked`) |
| [[production-readiness-audit-2026-10-26-details]] | Round-2 audit appendix: P2/P3 register by domain, exact coverage and verification log (`tracked`) |
| [[production-readiness-audit-2026-11-18]] | Local-private audit at `d9a0c1ab`: publication pipeline not deployed, single-lab posture contradicted by the ledger, unbuildable manuscripts, caller-attested review; R0–R7 plan (`tracked`) |
| [[preview-gallery-audit-2026-11-29]] | Preview Gallery UI audit **and executed M0–M4 plan**: receipt hydration (claim/jobs/QEC/circuit/formal), read-only gate card, URL-addressable ARIA views, mobile/responsive and test coverage; Q-62…Q-68 answered (`adopted`) |
| [[alien-space-of-science]] | Coherence vs cognitive availability; alien sampling, evidence, limits, ethics (`adopted`) |
| [[concept-atoms-and-direction-clustering]] | Conceptual units → idea atoms/concept elements → directions; representation and provenance (`adopted`) |
| [[research-map-and-directions]] | Served paper→concept→direction→proposal map; interfaces, source trails, deep research, failure modes (`adopted`) |
| [[availability-adjusted-discovery-value]] | Portfolio diversity + temporal recovery + availability; Kubona scorecard and execution-availability extension (`candidate`) |
| [[kubona-alien-sampler]] | In-house Alien sampler on Kubona experiments/data (846 jobs, 23 kinds, 111 hypotheses, 91 QEC runs); dual-track with Lacuna; MVP L3a (`candidate`) |
| [[lacuna-alien-space-integration-audit-2026-11-29]] | Integration audit: sidecar vs nested MCP, quantum coverage correction, every surface/rail matrix, A-01…A-24, L0–L6 plan, Q-69…Q-79 (`tracked`) |
| [[wave-c-correction-2026-12-13]] | Wave C correction register: mission runner/budget/taint/retry/beliefs and the honest open set (`living`) |
| [[frontier-decisions-2026-12-13-b]] | I-13…I-16: deferred register, external currency, scope, reference refresh (`adopted`) |
| [[frontier-scope-decisions-2026-12-13]] | I-01/I-08/I-12 refusals by design: no second provider, retire `ifc-core`, x402 stays disabled (`adopted`) |
| [[lacuna-quantum-coverage-2026-11-29]] | Measured Lacuna quantum coverage: 318 directions, papers/concepts/proposals, precision and entity-resolution caveats (`reference`) |
| [[lacuna-alien-space-page-coverage-2026-11-29]] | Every wiki page with Lacuna/Alien relevance and enhancement note (182 pages listed) (`reference`) |
| [[local-ai-self-reliance]] | Seven-layer local AI strategy: inference, embeddings, tabular ML, adapters, RLVR, data flywheel, registry; scorecard and R0–R7 (`adopted`) |
| [[ml-capability-map]] | 24-row ML/AI capability map: current, target, gap, priority (`tracked`) |
| [[kubona-ml-self-reliance-audit-2026-11-29]] | Measured ML/AI self-reliance audit: 0/9 local roles, lexical embeddings, no training rail, M-01…M-24, R0–R7, Q-83…Q-92 (`tracked`) |
| [[kubona-platform-research-audit-2026-11-29]] | Lacuna-informed platform audit + implementation: PRA-01…PRA-24 implemented end-to-end, live API/CLI + 54/54 scenario test + Playwright, residual limits, Q-93…Q-102 (`tracked`) |
| [[red-team-audit-2026-11-29]] | Full-tree red-team audit: RT-01…RT-12 findings, fixed defects, adversarial checks, Phase D hardening plan (`tracked`) |
| [[workbench-mission-control-audit-2026-12-03]] | Workbench job-count, Mission Control ImportError, blank PDF preview, latent ML/Lacuna imports, oMLX oQ8 default; fixes + G-01…G-14 plan (`tracked`) |
| [[kubona-ultimate-enhancement-plan-2026-12-04]] | Fresh full-core audit at `c3a95a84` + Althea synthesis: verified trust-signal defects, stage map, P0 trust, P1 lifecycle, P2 statistics, P3 closed loop, P4 target/benchmarks, P5 UI redesign, P6 publication (`tracked`) |
| [[autonomous-scientific-mission-mode-2026-11-29]] | Autonomy gap audit: mission control plane, domain readiness, AS-01…AS-20, M0–M5 plan, Q-103…Q-110 (`tracked`) |
| [[mission-mode-honest-limits-2026-11-29]] | Deep dive on proof synthesis, advantage verification, Mission Control, availability portfolio, oversight capacity, external benchmarks; M8–M14 (`tracked`) |
| [[external-dependencies-audit-2026-11-29]] | Lean 4 submodule/toolchain, IBM QPU spend, ASB/lab benchmark submodule/sidecar decisions (`tracked`) |
| [[lean-4-36-migration-audit-2026-11-29]] | Lean 4.36 release/tooling, comparator/check/kernels, Mathlib/openai-math compatibility, sandbox, migration plan L1–L8 (`tracked`) |
| [[performance-engineering-2026-11-18]] | Measured performance audit: HTTP edge, transport, SQLite, bridge, console; PERF-01…PERF-15 plan (`tracked`) |
| [[memory-management-2026-11-18]] | Measured memory audit: agentic Hindsight, Go/Python runtime, simulator peak RSS, retention; MEM-01…MEM-22 plan (`tracked`) |
| [[publication-pipeline]] | Server-owned manuscripts: campaign-composed drafts, signed-receipt evidence, persisted review, byte-reproducible pdfTeX build, hash-bound signoff, staged deposit (`adopted`) |
| [[agentic-science-frontier-2026]] | 2025–2026 agentic-science frontier vs Kubona: hypothesis tournaments, lab-in-the-loop, benchmark reality, provenance standards; AG-1…AG-9 plan (`tracked`) |
| [[autonomous-mathematical-discovery]] | Multi-hour thinking compute search dynamics over open conjectures, counterexample isolation, and proof refactoring |
| [[formal-proof-verification-lean-comparator]] | Axiomatic formal verification ($\rho = 1.0$) vs empirical simulation, anti-cheating axiom sets, and ledger receipts |
| [[mathematical-physics-anchors]] | Analytical ground-truth baselines from `openai/math` (Heisenberg ferromagnet, SK model, Haldane gap, MUB-6) enforcing quantum realism |
| [[frontier-benchmark-saturation]] | Transition from saturated synthetic benchmarks (GSM8K/MATH) to open research problems as autonomous evaluators |
| [[multimodal-mission-control-and-custom-agents]] | LLMs as central mission control, local-first air-gap default, cloud escalation, and declarative custom agent framework |
| [[epistemic-continuum-and-ontology]] | Synthesis of formal deduction (ρ=1.0) and empirical sampling (ρ<1.0), hypothesis tuples, stopping rules, negative certs |
| [[early-fault-tolerant-quantum-and-subspace-methods]] | Post-NISQ quantum Krylov subspace diagonalization, classical shadows, neutral atoms, and bivariate bicycle qLDPC gross codes |
| [[quantum-triage-engine]] | Mathematical triage routing via Family 278 Kohn-Sham representability failure and Family 275 continuum Coulomb QMA-hardness |
| [[core-scientific-capability-gaps]] | Audited 2026-11-09 and synchronized 2026-11-10 (`de3428c`): 19 experiment kinds (`quimb` DMRG at `N=16`, LiH VQE/ZNE/QAOA/spin-chain on `ibm_fez`), chemistry & multi-step discovery on gRPC bridge; `F001` narrowed to `codesign`, math discovery awaiting live literature-novelty calibration |
| [[autonomous-manuscript-synthesis-and-peer-review]] | Bilingual formal Lean 4 AST to modular arXiv LaTeX preprint synthesis and automated 5-dimensional adversarial peer review |
| [[scientific-agentic-experience-triad]] | The AX triad: User ↔ Agent, Agent ↔ Agent tribunal protocol, Agent ↔ Interface (A2UI), and 9 cognitive observatory surfaces |
| [[evaluator-guided-circuit-codesign]] | Evaluator-guided LLM circuit search: TaskSpec + KickmixEvaluator + TQScorer, families, MAP-Elites (`adopted`) |
| [[reversible-co-design-patterns]] | Reusable routing / history-decode / MBU / in-place / integer-fit compiler passes (`adopted`) |
| [[failure-budget-and-frontier]] | Failure-budget design + TQ frontier + domain packs order + magic-state bridge (`adopted`) |
| [[circuit-codesign-ux-plan]] | Backend→frontend inclusive plan: landed slice 1 + queued slices 2-5, threat model (`adopted`) |
| [[epistemic-information-lifecycle-and-memory]] | 4-tier storage (tmpfs, Merkle ledger, HippoRAG GraphRAG, strategy bank), refutation index, and RLVR flywheel |

| [[full-system-test-plan]] | Diagram-complete test plan synced 2026-11-10 (public repo + live IBM runs noted; per-node batteries) (`candidate` — awaiting Phase-2 approval) |
| [[observatory-spatial-representation-layer]] | Spatial representation layer (Surfaces 1 & 9): Two-Tier Atlas beta lens, camera restore, GCS image proxy, `ResultsStudio` SVG `<Chart>` views |
