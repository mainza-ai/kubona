---
type: concept
date: 2026-08-16
updated: 2026-12-17
tags: [kubona, production, gaps, lean4, migration]
sources: [source-gap-analysis-plan, source-lean-4-36-release-2026-11-29]
status: tracked
---

# Prototype Gap Register (production vs. scaffold)

> **What this page is.** The honest register of what the [[overview|prototype]] does vs.
> what production requires. It is a *code* register, not a design register: it answers
> "what does the scaffold already do", never "what should Kubona be". Design questions
> live in [[questions]]. This page exists so a skeleton/engine implementation is never
> mistaken for a deployable one, and so each gap is closed with evidence, not intent.

> ⚑ **State correction (2026-12-17):** the production-completion program closed
> the 13 partial gaps this page used to reflect (Wave J), and the five Wave K
> follow-ups are also closed: the lab worker registers `qec_schedule_rank` /
> `review_followup` executors with dead-letter refusal and per-type queue health
> (K-06/K-07), the copilot has forced final-answer + “Retry final answer” (K-08),
> the authenticated live sweep runs in hosted Console E2E (K-09), and visual
> pixel baselines are CI-Linux authority (K-10). Current state at `471c1457`:
> **200** HTTP routes, **234** OpenAPI paths / **280** operations, **60** Go
> packages / **1,553** tests, **269** Python test files (+10 bridge), **235**
> console test files / **1,318** cases, **36** Rust tests, **9** MCP servers /
> **69** tools, **211** wiki pages, ledger schema **36**. The PQC/security program
> and documentation/wiki refresh landed 2026-12-16/17 (see
> [[post-quantum-cryptography-guide]], `docs/crypto/PQC_GUIDE.md`, and
> [[cross-platform-sandbox-hosts]]). Hosted CI `49986085194` and Console E2E
> `49986085261` are green on `main` at `471c1457` (develop `49984342741` /
> `49984342891` also green); live `kubona-prod` was verified healthy at
> `471c1457`. Full historical record:
> [[production-completion-and-live-audit-2026-12-13]]. Historical sections and
> dated rows below remain landing snapshots; current locations live in
> `platform/docker/compose.prod.yml` and the operator guides in `docs/`.

## Status legend
- 🟢 **Closed (M0)** — structural, cheap-now fixes landed.
- 🟠 **Open + required before real deployment** — the "we'd redo it later" items.
- 🔵 **Deferred by design** — matches the plan's own "functional product first" sequencing.
- 🔴 **Regressed / failing now** — verified broken at the stated date; not a future concern.

## Forensic Audit (2026-10-04 historical snapshot): Codebase Reality vs. Blueprint

> **Historical note (updated 2026-10-17):** The numbered findings below record the state of
> the tree at the 2026-10-04 forensic baseline (see [[forensic-audit-2026]]) before Phases
> 1–6, Waves 0–2, Cloudroom S1–S8, REA R0–R6, leanrea L1–L5, M0–M6, and A1–A4 landed. See
> the `## ML/AI self-reliance (2026-11-29)

The ML self-reliance audit opened **M-01…M-24**; the full capability map,
evidence, and R0–R7 plan are in
[[kubona-ml-self-reliance-audit-2026-11-29]]. The load-bearing gaps:

- **M-01/M-02/M-03** — cloud-first role routing (0/9 local), lexical-hash
  embeddings by default, and no tabular ML despite 846 labeled jobs.
- **M-08/M-10/M-11/M-12** — no adapter training, dataset builder/versioning,
  model registry, or model eval harness.
- **M-07/M-09** — GQE is an n-gram stand-in and no RLVR trainer exists.
- **M-22/M-23** — no model-behavior safety eval or cross-tenant training policy.

The R0–R7 program builds the learning layer on top of the existing inference
router and ledger; see [[local-ai-self-reliance]] and [[ml-capability-map]].

## Literature map & availability (2026-11-29)

The Lacuna/Alien Space audit opened **A-01…A-28**; the full register, surface
matrix, and plan are in
[[lacuna-alien-space-integration-audit-2026-11-29]]. The load-bearing gaps:

- **A-01/A-02/A-03** — no literature map/directions, no availability axis, no
  concept/atom layer; literature is flat arXiv/OpenAlex keyword search and
  novelty is lexical containment.
- **A-04/A-05** — no external-retrieval policy/air-gap gate and no external MCP
  federation; the gateway mounts only local servers.
- **A-16/A-22/A-23** — Lacuna's quantum layer is substantial (318 directions,
  2,961 QEC papers) but retrieval precision and author/venue/institution
  resolution are unreliable; domain filtering/reranking is mandatory.
- **A-25/A-26/A-27/A-28** — Kubona has no experiment-atom representation,
  lab-relative/execution availability, cross-tenant sampler privacy policy, or
  first-class negative-result atoms; its 846-job ledger is the sampler corpus.
- **A-06/A-07/A-08/A-12** — no portfolio diversity/collapse monitoring, temporal
  validation, page-level source trails, or map-grounded peer review.

Track A (Lacuna sidecar) and Track B (in-house sampler, L3a) start in parallel;
see [[kubona-alien-sampler]].

## Platform research audit (2026-11-29)

The Lacuna-informed platform audit opened **PRA-01…PRA-24** and closed
**Q-93…Q-100**; the full crosswalk is in
[[kubona-platform-research-audit-2026-11-29]]. The load-bearing gaps are:

- **Evidence validity** — no conformal/calibrated intervals on predictions,
  energies, costs, or resource estimates; judge bias and long-context recall
  are unmeasured.
- **Selection and causality** — no wired Bayesian/active experiment selection
  (libraries exist only as transitive `.venv` code), no causal experiment graph,
  and no negative-result atom registry.
- **Agent reliability** — 9/9 roles share one model; no per-role capability
  cards, process-level evaluation, verifier-ranked test-time compute, or
  long-horizon error telemetry.
- **Quantum depth** — no decoder-latency/throughput lab, no end-to-end logical
  resource estimate, and no routing-aware objective in code/campaign selection.
- **Reproducibility** — RO-Crate/PROV exists, but no artifact-reproduction
  runner or dynamic, contamination-resistant benchmark.
- **Scientific ML** — no MLIP/GNN screening, symbolic regression under noise, or
  calibration/noise twin.

Phase A (2–4 weeks) is the evidence-validity slice; Phase B closes the research
loops; Phase C is strategic scientific ML.

> ⚑ Implementation update (2026-11-29): the PRA program is now a working
> evidence kernel, not a backlog. Go `pkg/research` serves the operations
> through `/api/research/{capabilities,run}`; Python `kubona.research` covers
> the five numerical operations. Production wiring includes eval-card role
> routing (`/api/llm/route`), failed-job negative atoms, the Go Lacuna sidecar
> (`/api/research/lacuna`), Hindsight tier consolidation
> (`/api/memory/consolidate`), persistent twin state, and the sandboxed Docker
> reproduction executor. `scripts/research_e2e.py` passes **54/54** live checks; the live Playwright
> research suite passes and full Playwright is 38/38 with zero skips. Remaining
> limits are scoped extensions: PRA-04 shadow promotion, PRA-06 console
> redesign, and PRA-15 eval-runner wiring. Evidence:
> [[kubona-platform-research-audit-2026-11-29]] §Implementation record.

## Critical (structural)` table below for current verified status.

A systematic audit on 2026-10-04 revealed that over 90% of what was documented in the blueprint across the
89 wiki pages, the 7 Observatory Surfaces, and 25 audited dev-docs repositories was at that time either
unimplemented, stubbed, or disguised behind static UI facades:

1. **The 7 Observatory Surfaces (at 2026-10-04 baseline):**
   - Surface 1 (Spatial Living Lab): No infinite zoomable canvas, no React Flow node graph, no post-QIR universal glyphs, no ghost circuits.
   - Surface 2 (4D Flight Recorder): Was reduced to a plain static HTML table; lacked interactive scrub bar, parameter trajectory animation, and counterfactual branching.
   - Surface 3 (Epistemic Manifold): Rendered static placeholder cards rather than dynamic SVG/Canvas wavefunction rings ($\alpha|\text{corr}\rangle + \beta|\text{cont}\rangle + \gamma|\text{unver}\rangle$) or stagnation telemetry ($\kappa$).
   - Surface 4 (Autonomy Cockpit & AP2): Unsigned JSON payload without Ed25519 cryptographic spend mandate verification.
   - Surfaces 5, 6, 7 (Fleet Radar, Cognitive LLM Mesh, Results Studio): Completely absent from the frontend.
2. **Multi-Agent Research Collective (at 2026-10-04 baseline):**
   - The 5 distinct specialist personas (`epistemic-scribe`, `ansatz-scout`, `device-auditor`, `disconfirmation-officer`, `human-reviewer`) with declarative `role.yaml` capability grants and keypair identities were unbuilt.
3. **The Five-Ring Research Loop (at 2026-10-04 baseline):**
   - Ring 0 (Reflex): Lacked automated re-scoping and snapshot recovery.
   - Ring 1 (Epistemic): Uncollapsed claims were not blocked from being asserted in agent outputs.
   - Ring 3 (Methodological): No fidelity accounting, no device noise profiles ($T_2 \le 2T_1$), and no Clifford stabilizer probes.
   - Ring 4 (Reflexive): No Karpathy Autoresearch harness runners or §13 meta-search evolution flywheel.
4. **Security, Confidentiality & Isolation (at 2026-10-04 baseline):**
   - Buzz IFC `can_flow_to` reader-set lattice was missing from queries.
   - OpenBao secrets vault with dynamic single-use leases was unintegrated.
   - Code execution was unsandboxed on the host instead of container-isolated.

## The 6-Phase Master Implementation Plan

- **Phase 1: Architecture Core, Governance & Isolation:** Ed25519 AP2 spend mandate engine in Go, Buzz IFC reader-set lattice in Rust/Go, Paperclip 4-plane MCP access gateway with `low_trust_review`, and OpenBao secrets vault sidecar.
- **Phase 2: Quantum Physics Engines, Real Anchors & Data Grounding:** PySCF numerical electronic structure solver (RHF, CISD, FCI), hardware noise profiles ($T_2 \le 2T_1$) with `stim` Clifford probes ($\le 64$ shots), PennyLane `qcut` KaHyPar circuit cutting, and live arXiv/OpenAlex connectors.
- **Phase 3: Multi-Agent Collective & Closed Rings 0-1:** 5 specialized agent personas with declarative `role.yaml`, Ring 0 supervisor with automated re-scoping, Ring 1 assertion gating with epistemic curvature ($\kappa$, drift, refusal ratio), and Hindsight tripartite memory banks.
- **Phase 4: Autoresearch Engine, Fidelity Accounting & Rings 3-4:** Karpathy Autoresearch 4-part harness registry, autonomous ansatz genome search with cheap pre-checks, Ring 3 fidelity accounting gate (predict $\to$ probe $\to$ admit/downgrade/refuse), and §13 meta-search self-evolution engine.
- **Phase 5: The Seven Core Observatory Surfaces (Next.js 16 + TypeScript):** Surface 1 (Spatial Canvas via React Flow), Surface 2 (4D Scrubbable Flight Recorder), Surface 3 (Dynamic Wavefunction Rings), Surface 4 (Cryptographic Mandate Cockpit), Surface 5 (Fleet Radar & ITAR Shield), Surface 6 (Cognitive Mesh & Air-Gap Switch), Surface 7 (Citable Results Studio).
- **Phase 6: Multi-Tenant Sandboxing, Production CI & Zero-Placeholder Verification:** Docker workload container isolation, unified multi-language CI pipeline, automated end-to-end campaign tests, and zero-placeholder audit across the codebase.

## Science-capability additions (2026-11-09)

- 🟢 **Physics simulation engine exists.** `kubona.science.lattice` provides
  exact 1D TFIM/Heisenberg/XXZ anchors, observables, Pauli export, and a real
  Fermi-Hubbard anchor; the materials pack resolves. The `spin_chain` job is
  shot-measured through bridge/Go/console. VQE is not yet ground-state
  accurate on the critical 6-site TFIM (exact `-7.7274`, measured `-5.9992`);
  the exact-state mode is labeled separately. See
  [[core-scientific-capability-gaps]] (SC-01/SC-02).
- 🟢 **A math discovery engine exists.** `science/conjecture.py` performs exact
  rational polynomial/recurrence discovery with a holdout and falsifier; the
  `conjecture_run` job is recorded as a conjecture, never a theorem or claim.
  It does not solve open corpus problems.
- 🟠 **Chemistry portfolio is still narrow.** H2/LiH/BeH2/H2O active-space VQE
  is real; general molecules, excited states, reaction paths, and geometry
  optimization remain absent.
- 🟠 **Discovery campaign still uses a toy harness.** It does not choose and
  sequence the real VQE/PES/spin-chain/conjecture jobs end-to-end.

> ⚑ **Science, audit & UX update (2026-11-10, `de3428c` / `119749e`):**
> - 🟢 **Chemistry & physics expansion closed within STO-3G / finite-size bounds:**
>   caller-supplied closed-shell STO-3G VQE, multidimensional RHF/STO-3G BFGS
>   `geometry_optimization`, `vqe_repeats` variance, `H2`/`LiH`/`BeH2`/`H2O`
>   active-space `excited_state` & atomization `reaction`, `quimb` open-boundary
>   MPS/DMRG (`thermodynamic_limit` with `TNLinearOperator` `N>=12` fix), exact
>   2D TFIM quench (`lattice_dynamics`), calibration-aware `hardware_pes`,
>   reviewed rate-card pricing preview, and live `ibm_fez` Open Plan execution
>   of HILO SPSA VQE, ZNE VQE, LiH, QAOA, and `spin_chain_hardware` (honest
>   `claimable:false` limits; `docs/live-qpu-2026-11-09.md`). Remaining breadth
>   limits: SMILES, open-shell/charged generic chemistry, reaction networks,
>   anisotropic XXZ thermodynamic limit, QPU accuracy, and live `hardware_pes`
>   run.
> - 🟢 **Multi-step Discovery Protocol & 19-kind schema closure:**
>   `POST /api/discovery/{plan,run}` plans and sequences 1–5 real governed jobs
>   (`then` / `->` / `;`) across all supported molecules and experiment kinds; all
>   19 kinds in `experiment-result-v1.schema.json` decode in Go (`pkg/experimentresult`),
>   fold into `CampaignExperiment` (including negative failed-job folds and
>   `result_receipts`), and export with Ed25519 signatures via
>   `/api/sessions/{id}/experiment-export`. Legacy `discovery/campaign.py`
>   stays isolated from measured science.
> - 🟢 **Governance, sandbox & Console UI closure (`de3428c`):** `api.Server` and
>   `jobs.Runner` share one live `FidelityGate` calibration pointer, terminal
>   settlement hooks wire across all completion/failure paths,
>   `sandbox/docker.go` fails closed without `kubona-quantum-runner:1.2.0` (no
>   bare `python:3.*-slim` fallback), `ledger/obligation.go` locks all DB calls,
>   `Dockerfile.kubonad` bundles compiled Rust `qir-core`
>   (`/usr/local/bin/qir-core`), and the Console adds the `Cmd+E` **Experiment &
>   Discovery Lab** modal, `ResultsStudio` SVG `<Chart>` series plots, native
>   `<dialog>` dismissal, `startViewTransition`, and IME guards (`142` modeled /
>   `14` client-only / `0` unmodeled contracts; **2026-11-18: 191 modeled / 16
>   client-only / 0 unmodeled across 166 paths / 165 schemas**). Live `kubona-live`
>   Docker stack
>   running healthy on `127.0.0.1:8080` / `:3000`.

## Critical (structural)

| Gap | Status | What's real / what's missing |
|---|---|---|
| **Persistent state root (data-loss)** | 🟢 M0 | Route through `kubona/config.py` (`state_root()`) — default `~/.kubona`. |
| **Prod auth & Ed25519 operator sessions (A1–A4)** | 🟢 landed 2026-10-17 | Unified `checkAuth` in Go core (`pkg/api/edge_auth.go`, `auth_session.go`): accepts `kubona_session` `httpOnly` + `SameSite=Lax` cookies minted via Ed25519 challenge-response against the lab's registered `admin_pubkey_hex` (with `csrfAllowed` Origin check on unsafe methods and old-key admin-action invalidation on `SetAdminKey` (existing cookie sessions persist until logout/expiry or `/api/auth/revoke`)), or constant-time `KUBONA_API_TOKEN` bearer for CLI/CI callers. Console mounts `AuthPanel.tsx` in `LabsView.tsx`. |
| **Deployment entrypoint** | 🟢 M0 | `kubona serve` / `kubona doctor` package entrypoints + `kubonad` Go daemon with the production compose stack (`platform/docker/compose.prod.yml`; the old `docker-compose.yml` path was stale). |
| **CI / release-gate** | 🟢 green | Single verdict `release_gate()` in `canary.py`, verified in hosted Actions (`ci.yml` + `docker-smoke`). |
| **Python dependency lock** | 🟢 landed 2026-11-16; protobuf 7 on 2026-11-17 | `platform/uv.lock` is committed and is the single resolved set for local runs, CI, nightly, and the bridge image. CI's `uv-lock` job runs `uv lock --check`; Python jobs use `uv sync --locked`. Verified locally with the fast suite, bridge suite, and bridge-image build; hosted CI is authoritative on push. The current bridge pins are protobuf 7.36.2 with regenerated 7.35.1 gencode and RDKit 2026.09.3. The hardened sandbox runner keeps its own pinned runtime stack, not the project environment. |
| **Pillar 1: Workload Container Sandbox** | 🟢 verified | Fail-closed Docker runner in production with `--read-only`, `--network=none`, `--cap-drop=ALL`, unprivileged user, and memory clamps (`platform/core/pkg/sandbox/docker.go`). Linux runner images under gVisor `runsc` (`sandboxd` sidecar); macOS/Windows use a Linux VM host (Lima/Colima, WSL2) with Docker Engine + `runsc`; direct Docker Desktop `runc` is explicit development fallback only (no gVisor boundary). See [[cross-platform-sandbox-hosts]]. |
| **Pillar 2: OpenBao Secrets Vault Sidecar** | 🟢 verified | AppRole token exchange, dynamic leased QPU credentials, and automatic lease revocation (`platform/core/pkg/vault/client.go`). Production opt-in profile `openbao` in `platform/docker/compose.prod.yml` (PebbleDB, AppRole, KV-v2, loopback `:8200`); `docker-compose.vault.yml` is the legacy dev-only manifest. See `docs/openbao-production.md`. |
| **Pillar 3: Post-Quantum Spend Mandates** | 🟢 landed 2026-12-16 | `HybridSpendMandate` v2 uses a versioned hybrid X25519+ML-KEM-768 envelope with dual-signed inner mandate and sealed recipient key migration (legacy v0 still readable); Go/Python spend mandates and browser custody emit dual Ed25519+ML-DSA-65 metadata; live keyring/rotation and recipient registry `/api/mandates/pqc-key` + `/api/mandates/pqc-verify` verified. |
| **Pillar 4: Tripartite Vector Memory** | 🟢 verified | Tenant-scoped Hindsight SQLite memory with neural local embeddings (768-d, int8 quantized with lexical fallback), cosine similarity search, auto-reindex-on-model-change, and automated memory injection for Tribunal Turns 1 & 2 (`platform/core/pkg/memory/hindsight.go`). |
| **Pillar 5: Autoresearch Pareto & Git Branches** | 🟢 verified | Multi-objective Pareto frontier engine (`platform/core/pkg/metasearch/pareto.go`) and Git Counterfactual Branch Manager (`platform/core/pkg/autoresearch/branch_manager.go`) managing ephemeral branches and signed fast-forwards. |
| **Pillar 6: Rust QIR LLVM Lowering Core** | 🟢 verified | QIR AST to LLVM IR lowering module (`platform/crates/qir-core/src/codegen.rs`) emitting BaseProfile text IR with full QIS runtime declarations and `--json` CLI output. |
| **Pillar 7: A2A Protocol & x402 Payment Rails** | 🟡 gated/dormant | JSON-RPC 2.0 A2A server (`platform/core/pkg/agents/a2a.go`) with capability cards and task delegation. Public submit requires an operator token and is disabled in production unless `KUBONA_A2A_ENABLED=1` (Q-53); x402 is dormant/disabled by default. Do not read this as a live payment rail. |
| **Pillar 8: Observatory Cockpit & SSE Streaming** | 🟢 verified | Server-Sent Events (SSE) streaming endpoint (`/api/events/stream`) and spatial canvas layout persistence (`/api/canvas/layout`). The older `useTelemetry` hook was retired 2026-10-20; the console reads the events stream directly. |
| **x402 fail-closed** | 🟢 M0 | Rejects proofs unless real verifier injected; reboot-refusal check on persisted nonces (`pkg/cost/payment.go`). |
| **Chat/Copilot & Env-Driven LLM Routing (M0–M6)** | 🟢 landed 2026-10-17 | Zero hardcoded model IDs in Go/Python/TS (`pkg/llm/config.go`, `kubona/mesh/model_router.py`); env-driven selection (`KUBONA_LLM_PROVIDER`, `*_MODEL`), live 4-turn tribunal debate pipeline with PySCF classical anchor injection, and DSML tool-call fallback toggle. |
| **Circuit Cutting & Knitting** | 🟢 verified | Genuine PennyLane & QPD circuit cutting decomposing circuits into valid subcircuits with preserved gates and measurements in `platform/bridge/executor.py`. |
| **Local Classical-Quantum Testing Gate** | 🟢 verified | Verified in `scripts/verify_real_world_e2e.py`: PySCF ab-initio RHF/FCI, Qiskit Aer simulation, Clifford canary probes ($\le 64$ shots), Meyer-Wallach entanglement $Q=1.000000$. |
| **Hybrid LLM Configuration Plane** | 🟢 verified | Settings view in Next.js console (`/llm` and `/settings/llm`) with Sovereign Air-Gap switch, local port radar sweep (oMLX 8787, Ollama 11434, LM Studio 1234, Strata 47831, API 8080), and Go Core `/api/llm/settings` persistence. Platform-aware local default with Strata fallback; cloud BYOK opt-in. |
| **Loop Supervisor Persistence** | 🟢 verified | Go Core WAL SQLite audit ledger (`platform/core/pkg/ledger/ledger.go`), event stream, and live job submission/status. |
| **Classical Chemistry Anchors** | 🟢 verified | Live PySCF STO-3G exact RHF and FCI calculation on molecular geometries ($H_2$ -1.137270 Ha, $LiH$ -7.882392 Ha) with strictly negative correlation energies. |
| **TypeScript/Go Core Migration** | 🟢 verified | Production stack: Next.js 16 console (`127.0.0.1:3000`), Go Core daemon `kubonad` (`127.0.0.1:8080`), Python bridge over internal UDS `/run/kubona/bridge.sock` (loopback `:50051` TCP is dev/CI only), and local/opt-in cloud LLM providers. |
| **Gap M-1: Memory Lifecycle & LRU Eviction** | 🟢 verified | Hard capacity limits (500 items/bank, 250k tokens) with importance-weighted LRU eviction and SQLite WAL synchronization (`platform/core/pkg/memory/hindsight.go#L238-L278`). |
| **Gap M-2: IFC Multi-Tenant Scoping** | 🟢 verified | Multi-tenant boundary checks and Buzz IFC `ReaderSet.CanFlowTo` lattice flow rules across semantic memory recall (`platform/core/pkg/memory/hindsight.go#L322-L385`). |
| **Gap M-3: Quantum Simulation RAM Pre-Flight Bounds Clamp** | 🟢 verified | Theoretical RAM scaling checks clamping exact statevector at 28 qubits (4.29 GB) and Aer at 30 qubits, automatically degrading to PennyLane KaHyPar wire-cutting (`platform/bridge/executor.py#L77-L140`). |
| **Gap M-4: Autonomous Epistemic Reflection Daemon** | 🟢 verified | 5-discard stagnation hook automatically triggers LLM/heuristic diagnosis consolidating failed mutations into `BankMentalModels` (`platform/core/pkg/autoresearch/engine.go#L400-L455`). |
| **Gap M-5: Buzz RFC 8032 Per-Event Signatures** | 🟢 verified | SHA-256 parent hash chaining combined with RFC 8032 Ed25519 per-event attestations, tampering detection, and verification (`platform/core/pkg/ledger/ledger.go#L112-L215`). |
| **Gap M-6: Enterprise PostgreSQL + pgvector Profile** | 🟡 dormant by design | Separate dormant Compose file (`platform/docker/docker-compose.hindsight.yml`, not a prod profile or wired to the live recall path) and HNSW cosine index schema (`platform/docker/sql/init_hindsight.sql`). Live recall is SQLite Hindsight; activation needs operator PG + driver/wiring (Q-34). |
| **Gap M-7: Distributed Session Leases** | 🟡 dormant by design | PostgreSQL advisory-lock helpers remain in dormant `platform/core/pkg/memory/postgres.go`; the live memory path uses SQLite Hindsight and does not construct PostgresStore. |
| **Gap M-8: GQE Checkpoint Pipeline** | 🟡 spec only | LoRA weight delta distribution manifest and architecture specification for Qwen2.5-Coder base model (`platform/models/adapters/manifest.json`); no artifact/checkpoint is shipped and GQE remains an n-gram stand-in. |
| **Campaign Pre-Population & Element Parsing Fix** | 🟢 verified | Fresh vs Baseline discovery mode, element symbol whitelist in `SpatialCanvas.tsx`, and session deletion lifecycle (`platform/core/pkg/session/session.go`, `platform/console/src/components/modals/NewCampaignModal.tsx`). |
| **Elimination of UI Hardcoded Mocks** | 🟢 verified | All 8 surfaces dynamically wired to live session state (`CampaignState`), OpenQASM 2.0 multi-qubit visualizer, dynamic milestones, and centralized `API_BASE` (`platform/console/src/lib/api.ts`). |
| **Spend idempotency & reservation safety (S1 + Waves 0–2)** | 🟢 landed 2026-10-17 | Content-bound `idempotency_key` across all 4 spend mutations (`jobs`, `launch`, `tribunal`, `autoresearch-start` — replay=cached, mutated-body=409), persistent `spend_reservations` table with crash-recovery reconciliation, and `/api/tenants/refund` primitive (`full-tree-roadmap`). |
| **Disk guard with hysteresis (S2)** | 🟢 landed 2026-10-17 | `platform/core/pkg/disk/` poller (WARN 2 GB / BLOCK 1 GB / RESUME 1.5 GB, env-overridable, `0<block<resume<warn` enforced at boot) watching DB dir + HF models dir via `statfs` (minimum wins); BLOCK 503s `storage_blocked` on all new-work entries (spend mutations, chat writes, loop starts) with `Retry-After`, freezes `SubmitJob` defense-in-depth; reads/health/recovery stay; `/api/ready` 200/503 probe + health disk fields; transitions sealed as ledger events. No process killing (needs cgroup work). |
| **Loop sleep + drain + mid-run budget (S3)** | 🟢 landed 2026-10-17 | `loops` table finally has a writer (`SaveLoopState` + `harness_id/last_activity/drain/reserved_amount` cols; `ReconcileLoopsOnBoot` sleeps non-terminal rows — proven live: 20+1 rows). Engines: `sleeping` status, activity clock, `SetDrained` latch (Step refuses), `SetBudgetCheck` hook pausing on mid-run breach (never abort). API: `sleep`/`wake` (S1-keyed replay)/`drain` actions + `SweepIdleLoops` (10 min, 60 s poll) + sweeper goroutine in `kubonad`. Chat/tribunal deliberately excluded (no harness held — sleeping them would be theater). |
| **Vault lease session/tenant binding (S4)** | 🟢 landed 2026-10-17 | Portable `session_id` + `tenant_id` + `scope` binding on vault leases plus `/api/vault/leases/revoke` and canary test coverage. |
| **Session migration + delete cascade (S5 + S5b)** | 🟢 landed 2026-10-17 | `POST /api/sessions/export|import` with manifest v1 (per-section digests across 9 sections including `python_ledger`, 64 MB / 50-version / 256 KB caps, validation-before-replay, ONE `session_imported` record, event IDs preserved). `DeleteSession` refuses live/non-terminal/reserved work, else cascades all 9 tables (receipt survives). `ledger.CanonicalHash` unified (I1). |
| **Redaction by construction & shared event taxonomy (S6 + R1a)** | 🟢 landed 2026-10-17 | `sandbox.BoundOutput` (16 KiB, UTF-8-safe, flagged) at the harness-parse choke (incl. failure reasons); job results refuse above 1 MB (`result_too_large`); 188 shared `platform/contracts/event-types.json` types (2026-11-18) enforced at
Go and Python append chokes + cross-rail conformance tests. |
| **Queue ops reframed + shipped (S7)** | 🟢 landed 2026-10-17 | No prompt queue exists (synchronous model) — shipped the real gaps: `POST /api/jobs/{id}/cancel` (CAS unwind, terminal replay, ungated by disk by design) + rewrite CAS/session-404/disk-gate. Steer N/A documented (no background turn). |
| **Console context + progress + operator visibility (S8 + S8a + U0–U3 + D1–D2)** | 🟢 landed 2026-10-17 | `GET /api/sessions/context` (measured transcript vs BudgetHistory caps — no vendor window) + composer readout + pressure-gated overflow card + `JobProgress` in-flight polling + `OperatorBar` disk/drain/loops/bundle controls + runtime `/api/config` + digest-pinned Docker production stack (`platform/docker/`). |
| **REA contracts & leanrea skill/catalog (R0–R6, C1–C6, L1–L5)** | 🟢 landed 2026-10-17 | Cross-rail `EvidenceEnvelope` vectors, obligation close rules in
`pkg/agents/obligation.go` (`AttemptClose`), coverage declarations
(`CoverageMap`), bounded tribunal context + provenance markers, the
**67-code** `platform/contracts/error-catalog.csv` + `/api/capabilities`,
5-dimension transcript rubric, `skills/kubona/SKILL.md` (≤12 KB), `bench/`
harness, and the **38-tool** `platform/contracts/mcp-catalog.json` (2026-11-18). |

## Medium

| Gap | Status | Note |
|---|---|---|
| Structured observability/metrics/audit export | 🟢 partial | Gateway audit persists to a JSONL export (restart-safe). Go has structured JSON request/panic logs, request IDs, panic recovery, Prometheus text metrics (`/metrics`, bearer-gated), and W3C `traceparent` propagation. External OTel export/collector remains. |
| Perf-regression guards (G12) | 🟢 | tests/test_perf_guard.py guards the lower + local-simulator hot paths against accidental O(exponential) regressions (passed in ~0.1s). |
| Volume eval corpora (QuantumKatas/HumanEval/PennyLang) | 🟢 landed 2026-10-10 | Katas transcribed (16 tasks at 1.0) + HumanEval 136 golden with 15 named exclusions via the loader; PennyLang refused-named under Q-26 (licence). Loader + licence gate + provenance quarantine all enforced. |
| GQE transformer (Unsloth) training | 🔵 | n-gram stand-in today; drop-in `propose` replacement on a GPU host. |
| Full circuit knitting | 🟡 partial | LOOC-Z single-CNOT wire cut now additionally reconstructs the **full post-cut target distribution** (`cut_histogram`, exact Z-diagonal, verified against uncut — strictly more informative than a single ⟨Z⟩). Honest scope: a single-CNOT cut reaches one target qubit, so multi-qubit-gate/product-Z cuts still need the full QPD/Qiskit-CKT integration (documented; that is the remaining piece). |
| Perf/load baselines | 🟢 guards landed | tests/test_perf_guard.py guards the lower + local-simulator hot paths (passed in ~0.1s). Full loop load/chaos tests remain open. |
| Session-attribution fallback (G7) | 🟢 closed 2026-10-12 | `ensureSession` used to adopt the most-recent session (or mint silently) for unknown/missing ids — unattributed spend and cross-session content writes. Now: spend entries (jobs, launch, tribunal, autoresearch) `requireSession` (404 missing/unknown); chat writes 404 unknown / mint fresh on empty; reads 404 unknown without adopting (epistemics keeps most-recent for the console global view — read-only, bearer-gated). `TestSessionAttributionStrictness` + live 404/201 matrix both directions. |

## Deferred by design (correct, per plan)
- x402 activation on a real rail (Phase 5+), meta-loop auto-apply (§13.5, Phase 5+), Unsloth personas (Phase 6), real third-party provider PR, third-party security review execution.

## Blueprint integrity (the wiki is the deliverable, so it is linted)

| Gap | Severity | Where |
|---|---|---|
| The blueprint accumulated **build language** for months — phase gates written as "implemented", `status` values encoding finish state. The failure mode where a blueprint quietly becomes a changelog | high (fixed 2026-09-27) | reframed in [[overview]] / [[roadmap]] / [[index]]; vocabulary defined in `AGENTS.md` |
| `scripts/wiki-lint.py` existed and exited 0, but **nothing ran it** | medium → closed 2026-09-27 | wired into `ci.yml` as a *Wiki structural lint* step in the `python-tests` job — deliberately added only after the release-gate fix above, because a step added to a pipeline that already fails 17/17 adds no signal. The check is text-only over `wiki/**`, so it needs neither `dev-docs/` nor the Rust toolchain on the runner |
| `AGENTS.md` drifted from the wiki it governs (stale page counts, an outdated repo-status rule, inline-cite keys that no longer matched source pages) | medium (fixed 2026-09-27) | schema now states purpose, vocabulary, exemptions, and the two-register rule |

The lint is deliberately narrow: it checks **structural** invariants — traceability, link
integrity, classification, index coverage — not prose quality or whether a decision is
*correct*. Those stay human judgement. What a script can guarantee is that a decision is
findable, linked, and traceable to a source, which is the property that makes a blueprint
accumulate instead of rot.

## Doc-overstatement corrections (see also [[overview]] / [[roadmap]])
- "canary CI gates releases" → **CI was absent**; now scaffolded (M0), first hosted run pending.
- "OAuth-shaped token issuance" → issuer existed but was **not wired**; now the production default with aud/nbf.
- "9 providers" → 2 execute; the rest are capability entries.
- "QIR (Rust core)" in Platform P1 → Rust core exists but was **off the compiler path**; integration is an open gap.

## Red-team audit (2026-11-29)

The full-tree red-team audit opened **RT-01…RT-12**. Critical/high fixes:
`/goal` command shadowing, caller-controlled negative-registry path,
reproduction output/cap verification. Medium fixes: deterministic causal
ordering, finite twin metrics, research coverage/dispatch, PRA-04 shadow
promotion, PRA-15 eval runner. Remaining Phase D items are dead-code cleanup,
stub labeling for Lean/payment/vendor placeholders, ≥75% research coverage,
optional-SDK suite execution, and a read-only Research Evidence console panel.
Evidence: [[red-team-audit-2026-11-29]].

## Autonomous scientific mission mode (2026-11-29)

The autonomy audit opened **AS-01…AS-20**: no durable mission object, no
continuous controller, no mission budget/time caps, no checkpoint/lease, no
math-proof synthesis, no quantum-advantage boundary adapter, no mission report
or console. Existing autonomy is bounded stage/plan/loop control, not a goal
pursuit. Plan **M0–M5** in
[[autonomous-scientific-mission-mode-2026-11-29]]. Frontier evidence adds
integrity, dual discovery/learning gates, formalization audit, classical
challenger, novelty class, oversight capacity, and external benchmarks as
mission acceptance criteria ([[source-autonomous-science-frontier-2026]]).

## Mission-mode honest limits (2026-11-29)

Deep dive **HL-01…HL-21** separates external capability gaps (Lean proof
synthesis, quantum advantage) from buildable Kubona work (server mission
API/console, availability portfolio, oversight metrics, external benchmark
adapter). Plan **M8–M14**. Evidence:
[[mission-mode-honest-limits-2026-11-29]].

## External dependencies (2026-11-29)

**D1–D6**: sync the stale `submodules/math` (openai/math, Apache-2.0) while
keeping Lean 4.34.1 compiler/image; gate QPU on next-cycle/paid spend (19 s
remain); adopt ASB (`Open-SSI/autonomous-science-bench`, Apache-2.0) as pinned
`submodules/asb` + `asb-lab` sidecar; MADSci/ARES MIT optional sidecars;
Uni-Lab GPL/proprietary excluded; benchmark data licence-tagged. Evidence:
[[external-dependencies-audit-2026-11-29]].

## Lean 4.36 migration (2026-11-29)

Lean **4.36.0** is the latest stable release and the audited migration target
(4.37.0-rc1 is a release candidate). It bundles `lake comparator`,
`lake check`, `leanexport`, five independent kernels, and `lean-beam-mcp`, so
the archived comparator/`lean4export` build can be retired. It is **not** a
drop-in bump: `openai/math` still pins 4.34.1 and Mathlib 4.34.1; the full
405-file corpus is measured at **405 pass / 0 exclusions** with 18 minimal
patches. The inner sandbox changed from `landrun` to `bwrap`; source-mode
bwrap is verified on a Linux userns host (Colima Ubuntu 24.04.4), while Docker
Desktop still needs export replay. The 4.36 dependency overlay (Mathlib
`fc4f59e` + core pins) reaches 18,303 jobs and the OAI source, with
`RadialMoments` remaining. Gaps **G-36-01…G-36-17**; plan **L1–L8**. Default
remains 4.34.1 until the remaining OAI source port closes.
Evidence:
[[lean-4-36-migration-audit-2026-11-29]] and
`docs/lean-4.36-migration-runbook-2026-11-29.md`.
