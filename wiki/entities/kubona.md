---
type: entity
name: Kubona
date: 2026-08-16
updated: 2026-12-17
tags: [kubona, platform]
sources: [source-gap-analysis-plan]
status: adopted
---

# Kubona

**Kubona** — Chitonga (Tonga, Zambia), *ku-bona*, "to see" — is the name of the platform.
The name is the Chitonga infinitive: *ku-* is the Bantu Class-15 infinitive
prefix, *-bona* (Proto-Bantu *-bóna*) the root for seeing, observing,
perceiving. To see is the founding act of
science: observe, measure, record, understand. The platform surfaces quantum phenomena,
runs experiments, and shows their results systematically — so the name carries the mission
(see [[overview]]).

The platform: **the ultimate, completely open-source quantum-computing
toolset for AI agents — and an **AI-enhanced science discovery platform**: multi-user
labs, user/agent-created workflows & agents, and autonomous experiments with systematic,
reproducible results (see [[science-discovery]]) — unifying [[qiskit]], [[pennylane]], [[microsoft-azure-quantum|Q#]],
[[google-cirq]], and the major quantum cloud providers behind a single, agent-native
[[mcp-and-context-flooding|MCP]] interface (source-gap-analysis-plan).

> ⚑ **Current state (2026-12-17, `471c1457` on `origin/develop` and `origin/main`; documentation/wiki audit refresh follows):**
> ledger schema **36**; generated counts live in `docs/repo-counts.md` (**200**
> HTTP route patterns, **234** OpenAPI paths / **280** operations, **60** Go
> packages / **1,553** Go tests, **269** Python test files (+10 bridge), **235**
> console test files / **1,318** cases, **36** Rust tests, **9** MCP servers /
> **69** tools, **211** wiki pages). Hosted CI `49986085194` and Console E2E
> `49986085261` are green on `main` at `471c1457`; `develop` runs `49984342741` /
> `49984342891` are also green, and live `kubona-prod` was verified healthy at
> `471c1457` on existing volumes with hybrid `.kbenv` backups and ML-DSA-65
> OAuth issuance + legacy EdDSA dual-verify verified. The 170-item production
> program is fully closed (Wave K K-06..K-10 closed 2026-12-16) and the
> PQC/security program is complete; public guide:
> [`docs/crypto/PQC_GUIDE.md`](../../docs/crypto/PQC_GUIDE.md) and
> [[post-quantum-cryptography-guide]]. Cross-platform sandbox posture: Linux
> host/VM (Lima/Colima on macOS, dedicated WSL2 on Windows) with Docker Engine +
> gVisor `runsc`; Docker Desktop direct is explicit development `runc` fallback
> only (no gVisor boundary); `scripts/sandbox-host-check.sh` checks host runtime
> and optional hardened smoke, verified in the macOS Lima VM and host fallback;
> Windows/WSL2 awaits Windows-user validation/reports. See
> [[cross-platform-sandbox-hosts]], `docs/local-deployment.md`, and
> `docs/testing.md` for the path-based Python fast/slow lane split. Earlier
> dated blocks below are historical snapshots.
>
> ⚑ **Previous state (2026-12-16, `994ebf84` on `origin/develop`):** ledger
> schema **35**; generated counts were 200 HTTP route patterns, 234 OpenAPI
> paths / 280 operations, 60 Go packages / 1,543 tests, 269 Python (+10 bridge)
> test files, 235 console test files / 1,315 cases, 36 Rust tests, 9 MCP servers
> / 69 tools, 210 wiki pages. Hosted CI (`49883522439`) and Console E2E
> (`49883522461`) were green on `develop` at `994ebf84`; live `kubona-prod` was
> deployed at `994ebf84` with hybrid `.kbenv` backups and ML-DSA-65 OAuth
> issuance + legacy EdDSA dual-verify verified. Historical.

## Settled v1 Scope & Negative Scope Boundary (Ruling 2026-10-26, Q-01)

Kubona v1 is the production agent-native platform for **Quantum Circuit Co-Design, Ground-Anchored Molecular Chemistry, Combinatorial Optimization, and 3D Generative Observation**.

- **v1 Executable Hardware Backends (5):**
  1. `local-simulator`: Ideal Aer statevector and shot-sampling simulation.
  2. `qiskit-aer-simulator`: Noisy density-matrix and Clifford gate execution via Qiskit Aer.
  3. `ibm-qiskit`: Real IBM Quantum Qiskit Runtime (`SamplerV2`), non-blocking deferred job handles, status polling, and hardware job recall.
  4. `quantinuum`: Real trapped-ion execution via `pytket` and `qnexus`, non-blocking polling, bitstring normalization.
  5. `dwave-annealing`: Exact/SA local solver and Leap Hybrid Sampler adapter.

- **v1 Science Modalities (4):**
  1. *Molecular Quantum Chemistry:* Ground-state VQE, active orbital space selection, dissociation curves (PES), and classical RHF/FCI anchors via PySCF.
  2. *Combinatorial Optimization:* Exact and heuristic QUBO / Ising formulations, MaxCut, graph partitioning.
  3. *Circuit Co-Design & QIR Compilation:* OpenQASM 2.0/3.0 lowering, Stim Clifford probes, PyZX spider fusion, Pauli propagation, full-radius Reed-Solomon decoding.
  4. *Spatial Observatory & 3D Synthesis:* Gaussian splat rendering, depth-map extraction, and World Labs Atlas RGBD/Chisel synthesis.

> ⚑ **Implementation update (2026-11-10, `119749e`):** As shipped today on
> the local-private Compose stack, molecular chemistry and condensed-matter
> simulation cover all **19** `experiment-result-v1` kinds: caller-supplied
> closed-shell STO-3G VQE, multidimensional RHF/STO-3G BFGS
> `geometry_optimization`, `vqe_repeats`, `H2`/`LiH`/`BeH2`/`H2O` active-space
> `excited_state` & atomization `reaction`, 1D `spin_chain`
> (`tfim`/`heisenberg`/`xxz`), open-boundary `quimb` MPS/DMRG
> (`thermodynamic_limit`), exact 2D TFIM quench (`lattice_dynamics`), finite-scope
> `conjecture` law discovery (with opt-in OpenAlex lookup), calibration-aware
> `hardware_pes`, and multi-step `DiscoveryProtocol` pipelines. Also note the
> repository posture below is superseded (`Q-27`, `2026-10-26`): `github.com/mainza-ai/kubona`
> is **public**, `dev-docs/` / `.obsidian/` history and `Co-Authored-By`
> `noreply` trailers were excised, and all stale `dependabot/*` branches were
> removed (`2026-11-10`).

- **v1 Negative Scope (What v1 is NOT):**
  1. Kubona v1 does **not** ship execution support for `rigetti`, `ionq`, `aws-braket`, `neutral-atom-quera-pasqal`, or `xanadu-strawberry-fields`. These backends are catalogued with `dispatch_ready: false` and fail-closed with actionable refusal reasons until v2 drivers land.
  2. Kubona v1 does **not** support periodic boundary materials simulation or dynamic crystal spectroscopy (deferred to v2).
  3. Kubona v1 does **not** perform autonomous in-loop LLM weight training (`unsloth` GQE flywheel is deferred to v2).
  4. Kubona v1 is **not a multi-tenant cloud SaaS with federated OIDC** (external IdP and OAuth are deferred to Phase 4; local Ed25519 tenant lab keys and bearer cookies govern v1).

## Posture

- Greenfield build, licensed **Apache-2.0**.
- **Public since 2026-10-26** (Q-27 closed; `private:false` in the GitHub API). The
  repository was private by decision while the blueprint was being designed; the
  contributor-legibility condition was met, Apache-2.0 was honored at publication,
  and the historical `dev-docs/` + `.obsidian/` residue was excised. The
  pre-flip posture is retained in the correction below as history.

> ⚑ Correction (2026-10-26): this page previously carried "public repo from Phase 0" as a live rule with an
> ⚑ *Conflict* block, because the Phase-0 gate passed weeks ago and the repository stayed
> private — which read as drift. The operator stated the intent, and it was never
> "public when tests pass": the trigger is **direction legible enough to onboard strangers**,
> which the blueprint achieved with the closure of Section A (Q-01). The repo is now public
> (2026-10-26); Apache-2.0 was honored and the history scrub is complete. See
> [[implementation-gaps]] and [[risks]].

- Closed platforms ([[qbraid]], [[strangeworks]]) are design references and *optional,
  swappable* interop connectors — **never** load-bearing dependencies.
- Defensible product = the **agentic control/governance layer** (cost governance,
  provenance, per-call auth, routing) nobody else has shipped; the hardware-abstraction
  foundation underneath it must be genuinely open source.

## Architecture at a glance

> ⚑ Prototype reality (2026-11-28, `develop` working tree): `platform/core`
> (`kubonad`, **48** Go packages, **179** HTTP route patterns, **1237** Go tests,
> ledger schema **22**, M1–M4 QEC/lab rail) + `platform/console` (Next.js 16 /
> React 19, console inventory **217** contracts/schemas / **247** modeled
> functions / **18** client-only / **0** unmodeled, **168** test files / **900**
> cases) + `platform/bridge` &
> `platform/kubona` (**7** MCP servers / **54** tools, **212** Python test files,
> Frontier QEM suite) + Rust `qir-core` / `ifc-core` (**34** tests). See
> [[autonomous-qec-discovery-and-lab-infrastructure]] and
> [[hardware-validation-r2-2026-11-25]].

> ⚑ ML/AI self-reliance (2026-11-29): at audit start the deployment ran
> **0/9 roles local**, lexical-hash embeddings, and no training/dataset/
> registry/eval rail; GQE is an n-gram stand-in. **R1a landed:** the default is
> oMLX/MLX on macOS, Ollama/llama.cpp on Windows/Linux (Strata fallback,
> explicit env wins), and the live deployment runs a **hybrid** profile: NVIDIA cloud primary for the
> nine reasoning roles when opted in, oMLX `Inkling-2-Mini-MLX-8bit` as the
> local fallback, and local Ollama **768-d** embeddings. Neural embeddings (R1b), tabular models, LoRA/QLoRA adapters,
> RLVR, and lifecycle/scorecard remain
> ([[kubona-ml-self-reliance-audit-2026-11-29]], [[local-ai-self-reliance]]).

> ⚑ Platform research audit (2026-11-29): a Lacuna-informed audit of the whole
> platform opened **PRA-01…PRA-24**. Kubona is strong at measured execution,
> signed receipts, spend/tenant governance, and live local inference
> (Inkling-2 Mini 8-bit, 1M context, 9/9 roles). The missing layer is scientific
> inference: conformal uncertainty, causal experiment graphs, Bayesian/active
> selection, negative-result atoms, judge calibration, role capability routing,
> artifact reproduction, and a QEC decoder/resource lab. Phase A is the
> evidence-validity slice ([[kubona-platform-research-audit-2026-11-29]]).

> ⚑ Literature & availability (2026-11-29): [[lacuna]] is adopted as a
> **sidecar** map (hosted, read-only, MIT adapter/terms) for papers, concept
> elements, directions, and proposals — measured **318 quantum directions** and
> 2,961 QEC papers, with uneven precision/entity resolution. In parallel,
> [[kubona-alien-sampler]] starts an in-house Alien-style sampler on Kubona's own
> measured data (**846 jobs**, 23 job types, 111 hypotheses, 91 QEC runs),
> extending availability with execution feasibility. The dual-track plan and
> Q-69…Q-82 are in
> [[lacuna-alien-space-integration-audit-2026-11-29]].

> ⚑ Prototype reality (2026-11-18, `fe31d1af` + live Lean proof):
> `platform/core` (`kubonad`, **48** Go packages, **156** HTTP route patterns,
> **1142** Go tests, ledger schema **15**, agentic oversight with reviewer
> edits, one-time tool approvals, notification digest, and a persisted risk
> taxonomy) + `platform/console` (Next.js 16 / React 19, **191 modeled / 16
> client-only / 0 unmodeled** contracts across **166** OpenAPI paths / **165**
> schemas, **159** test files / **850** cases, palette **0**, coupling **50/51**,
> forms **44/195**) + `platform/bridge` & `platform/kubona` (**6** MCP servers /
> **38** tools, **188** Python test files, 13-task agentic benchmark at **11/13**,
> Lean comparator live kernel proof) + Rust `qir-core` / `ifc-core` (**32**
> tests). Older snapshots below are historical.

> ⚑ Prototype reality (2026-11-11, `docs/repo-counts.md`):
> `platform/core` (`kubonad` Go orchestrator, `37` packages, `141` HTTP routes including session-scoped `GET/PUT /api/workbench/view` viewport persistence, `/api/v1` alias parity, SQLite + hash-chained ledger, campaign-scoped `replan.go` filtering) + `platform/console` (Next.js 16 / React 19, `144` modeled / `14` client-only / `0` unmodeled contracts across `131` OpenAPI paths and `123` schemas, warm-graphite / light-paper semantic token axes at `14` lint-baseline occurrences, folded Spatial Workbench + Web Worker DAG, non-blocking `Cmd+E` Experiment Lab drawer, direct `SpatialCanvas` molecule view) + `platform/bridge` & `platform/kubona` (Python gRPC UDS bridge, **6** mounted MCP servers with **38** tools in `_mount.py` / `mcp-catalog.json`, PySCF / Qiskit Aer / `quimb` DMRG / `19` `experiment-result-v1` kinds) + Rust `qir-core` (OpenQASM 2.0/3.0 subset → QIR LLVM/JSON CLI at `/usr/local/bin/qir-core`) & `ifc-core` (`32` total Rust tests). Dispatchable QPU backends in v1 follow `dispatch_ready` scoping (`local`, `aer`, `ibm`, `quantinuum`, `dwave`); planned providers fail closed.

> ⚑ Prototype reality (2026-11-10, `119749e` / `de3428c`, `docs/repo-counts.md`):
> `platform/core` (`kubonad` Go orchestrator, `37` packages, `140` HTTP routes, `/api/v1` alias parity, SQLite + hash-chained ledger) + `platform/console` (Next.js 16 / React 19, `142` modeled / `14` client-only / `0` unmodeled contracts across `130` OpenAPI paths) + `platform/bridge` & `platform/kubona` (Python gRPC UDS bridge, **6** mounted MCP servers with **38** tools in `_mount.py` / `mcp-catalog.json`, PySCF / Qiskit Aer / `quimb` DMRG / `19` `experiment-result-v1` kinds) + Rust `qir-core` (OpenQASM 2.0/3.0 subset → QIR LLVM/JSON CLI at `/usr/local/bin/qir-core`) & `ifc-core` (`32` total Rust tests). Dispatchable QPU backends in v1 follow `dispatch_ready` scoping (`local`, `aer`, `ibm`, `quantinuum`, `dwave`); planned providers fail closed.

- **Federated MCP servers:** compiler · execution · cost-governance · eval/provenance,
  behind an MCP Gateway (OAuth 2.1, PQC-hybrid transport, identity-aware per-call RBAC).
- **Compilation:** [[qir-mlir-compilation]] via a Rust core (WASM edge, PyO3 bindings).
- **Session model:** `job_id` threaded through every call; state rebuilt from the
  provenance ledger.
- **Providers catalogued (10, closed vocabulary):** local simulator · Qiskit Aer ·
  IBM · Rigetti · Quantinuum · D-Wave · QuEra/Pasqal · Xanadu · IonQ · AWS Braket
  — onboarded as [[provider-capability-schema|data, not code]]; Azure and Google
  remain paper targets, not catalogued backends.
- **Control plane:** TypeScript/Next.js [[agent-ux-control-plane|read/approve-only console]] (Dart/Flutter retired Q-22).

## Monetization (future)

- [[x402]] payment rail on the cost-governance server (below the human approval
  threshold); algorithm library metering; provider agent-readiness audits — all
  sequenced after a working product.

## Costs & risks

Four-language production stack (Go/TS/Python/Rust); Dart retired. Export-control exposure from
autonomous cross-border routing; MCP credential compromise → runaway spend (mitigated by
[[cost-governance]] being Phase-1 non-optional).
See [[overview]] and [[roadmap]].