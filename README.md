<div align="center">

<img src="assets/milimo_kubona_logo.png" alt="Kubona Logo" width="140" />

# Kubona

### *See, observe, discover — then know.*

**An open-source quantum-computing and AI-enhanced scientific discovery platform for autonomous agents and human operators.**

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache%202.0-blue.svg" alt="License" /></a>
  <a href="https://creativecommons.org/licenses/by/4.0/"><img src="https://img.shields.io/badge/Docs-CC--BY--4.0-orange.svg" alt="Documentation License" /></a>
  <a href="platform/kubona/"><img src="https://img.shields.io/badge/Python-Runtime%20%26%20Bridge-3776AB?logo=python&logoColor=white" alt="Python" /></a>
  <a href="platform/core/"><img src="https://img.shields.io/badge/Go-Orchestrator-00ADD8?logo=go&logoColor=white" alt="Go" /></a>
  <a href="platform/crates/"><img src="https://img.shields.io/badge/Rust-QIR%20%C2%B7%20IFC%20%C2%B7%20BioAlign-DEA584?logo=rust&logoColor=white" alt="Rust" /></a>
  <a href="platform/console/"><img src="https://img.shields.io/badge/Next.js-Sovereign%20Console-3178C6?logo=typescript&logoColor=white" alt="TypeScript" /></a>
  <a href="wiki/"><img src="https://img.shields.io/badge/Blueprint-Living%20Wiki-purple?logo=obsidian&logoColor=white" alt="Wiki" /></a>
  <a href="https://www.youtube.com/watch?v=64Cn9nG3wZc"><img src="https://img.shields.io/badge/YouTube-Live%20Flagship%20Demo-FF0000?logo=youtube&logoColor=white" alt="Watch Live Demo on YouTube" /></a>
  <a href="https://www.linkedin.com/in/mainza-kangombe-6214295"><img src="https://img.shields.io/badge/Author-Mainza%20Kangombe-0A66C2?logo=linkedin&logoColor=white" alt="Author" /></a>
</p>

</div>

---

**Kubona** (from Chitonga *ku-bona*, *"to see, observe, perceive"*) is an open-source, local-first quantum computing and scientific discovery platform built around a single rule: **no claim without a classical or formal anchor, no execution without a budget hold, and no result without a cryptographic receipt.**

**Long-Term Vision:** Kubona's ultimate goal is to serve as a universal control plane capable of handling **any type of quantum problem possible** — spanning quantum chemistry, materials, condensed-matter physics, combinatorial optimization, fault-tolerant quantum error correction (QEC), quantum simulation, quantum ML, cryptography, and emerging fault-tolerant workloads — across **every hardware modality** (superconducting, trapped-ion, neutral-atom, photonic, and annealing) on top of one shared governance, verification, and provenance kernel.

It pairs a sovereign Go orchestrator and hash-chained SQLite WAL provenance ledger (schema 37) with a Python quantum/chemistry/QEC compute bridge (`PySCF`, `Qiskit`, `Stim`, `quimb`), a zero-dependency Rust core (`qir-core`, `ifc-core`, `bioalign-core`), a **9-server MCP tool layer (96 tools**; unified `stdio` + standard Streamable HTTP `/mcp` with profiles, Resources, and Prompts), external AI agent skills (`skills/kubona*`), and a Next.js 3D operator console (including BioAlign Studio and Chemistry Studio with PES/reaction/QPE/AIMD frontier views).

> [!NOTE]
> **Early-Stage Foundation & Active Development:** Kubona is an early-stage (`v0`) foundation — not a finished suite — built rapidly and compounding every week. The current chemistry, condensed-matter, MaxCut QAOA, qLDPC QEC, and Lean 4 workloads serve as real, end-to-end, hardware-validated proof points for the underlying architecture as we expand toward universal quantum problem and modality coverage. Follow phased milestones in [`wiki/roadmap.md`](wiki/roadmap.md) and [`wiki/log.md`](wiki/log.md).

> [!IMPORTANT]
> **Deployment Target — Local-Private Production:** Kubona is engineered for single-host local-private operation (`127.0.0.1` bindings for API `:8080` and Console `:3000`, Unix Domain Socket bridge transport, Ed25519 mandate/session signing, and fail-closed budget/fidelity gates). All simulators, classical anchors, and local LLMs run offline at `$0.00`; cloud QPU dispatch and cloud LLMs (BYOK) are explicit opt-ins. See [`docs/local-deployment.md`](docs/local-deployment.md).

> **Status:** generated counts live in [`docs/repo-counts.md`](docs/repo-counts.md); run the gates below on the exact commit. Hosted CI is the authority for a pushed commit — do not cite a green state from a local run. The 2026-12-13 authenticated live browser audit is recorded in [`docs/live-e2e-audit-2026-12-13.md`](docs/live-e2e-audit-2026-12-13.md); the production-completion close-out (13 partials closed, schema 32 at that date) is in [`docs/comprehensive-implementation-audit-2026-12-13.md`](docs/comprehensive-implementation-audit-2026-12-13.md). Current security posture and the public migration guide are in [`docs/crypto/CRYPTO_POLICY.md`](docs/crypto/CRYPTO_POLICY.md) and [`docs/crypto/PQC_GUIDE.md`](docs/crypto/PQC_GUIDE.md).

---

## Live Flagship Discovery Demo (YouTube)

<div align="center">
  <a href="https://www.youtube.com/watch?v=64Cn9nG3wZc">
    <img src="https://img.youtube.com/vi/64Cn9nG3wZc/hqdefault.jpg" alt="Watch the Kubona Live Flagship Discovery Experiment on YouTube" width="720" style="border-radius: 8px;" />
  </a>
  <p><strong><a href="https://www.youtube.com/watch?v=64Cn9nG3wZc">▶ Watch the full end-to-end flagship run on YouTube</a></strong><br />
  <em>Live local-private run ($0.00 QPU spend): claimable H₂ chemical accuracy, Bethe-ansatz DMRG, Bravyi BB [[72,12,6]] exact MILP proof, rotated-surface threshold suppression, 10 PRA kernels, 4-Agent Epistemic Tribunal, Sovereign Copilot (15/15 verified claims), adversarial fabrication guard, and compiled Technical White Paper PDF + RO-Crate 1.1 export.</em></p>
</div>

---

## Architecture Overview

<div align="center">
  <a href="assets/misc/Kubona_Platform_Overview_Infographic.png">
    <img src="assets/misc/Kubona_Platform_Overview_Infographic.png" alt="Kubona Platform Architecture and Overview Infographic" width="100%" style="border-radius: 8px;" />
  </a>
</div>

- **Executive Presentation Deck (PDF):** [`assets/misc/Kubona_Quantum_AI_Discovery_Platform.pdf`](assets/misc/Kubona_Quantum_AI_Discovery_Platform.pdf)
- **Living Blueprint & Audit Trail:** [`wiki/overview.md`](wiki/overview.md) · [`wiki/roadmap.md`](wiki/roadmap.md) · [`docs/repo-counts.md`](docs/repo-counts.md)
- **Operator documentation:** [`docs/README.md`](docs/README.md) · [`docs/local-deployment.md`](docs/local-deployment.md) · [`docs/testing.md`](docs/testing.md) · [`docs/crypto/PQC_GUIDE.md`](docs/crypto/PQC_GUIDE.md) · [`docs/crypto/CRYPTO_POLICY.md`](docs/crypto/CRYPTO_POLICY.md) · [`docs/ibm-hardware-readiness.md`](docs/ibm-hardware-readiness.md) · [`docs/autonomous-missions-and-alien-sampler.md`](docs/autonomous-missions-and-alien-sampler.md) · [`docs/bio-align.md`](docs/bio-align.md) · [`docs/quantum-chemistry-program.md`](docs/quantum-chemistry-program.md) · [`docs/backup-restore.md`](docs/backup-restore.md) · [`docs/release.md`](docs/release.md)

---

## Sovereign Observatory Console — Dark Graphite Workbench

<div align="center">
  <a href="assets/screenshots/kubona_ui_screen_2.png">
    <img src="assets/screenshots/kubona_ui_screen_2.png" alt="Kubona Sovereign Console — Dark Graphite Workbench Canvas, Energy Trajectory, and Copilot" width="100%" />
  </a>
  <p><em>Dark Graphite theme: Focused Energy trajectory chart comparing VQE iterations against the FCI anchor, node toolbar controls, and live local Copilot response.</em></p>
</div>

---

## Current Capabilities by Category

### 1. Quantum Chemistry, Lattice Physics & Many-Body Simulation

- **Ab Initio & Variational Chemistry:** Run shot-sampled `VQE` (1–4 UCCSD `layers` with `ansatz_depth` and `two_qubit_gate_count`, optional generic active-space/full-space ADAPT for closed- or open-shell caller geometries within the 12-qubit cap) alongside live `PySCF` reference baselines; generic atom/SMILES/XYZ paths for VQE, PES, excited-state deflation, two-endpoint reaction, geometry optimization and repeated VQE; a classical challenger ladder (`classical_challenger`: RHF/ROHF/UHF, DFT allowlist, MP2, CCSD/CCSD(T), CASCI/CASSCF, FCI with spin diagnostics + IEF-PCM solvent allowlist); deterministic active-space candidates (`chemistry_active_space`, MP2 natural orbitals + canonical frontier, policy hash/protocol-diff guard, optional real MO-grid 3D orbital view in Chemistry Studio); offline SQD (`sqd_offline`: UCCSD or opt-in LUCJ prep + S-CORE/frontier selectors, active-space CASCI anchor); embedding (`embedding`: Boys CASCI/CCSD or opt-in closed-shell/open-shell single-/multi-fragment DMET with FCI/CCSD impurity; Chemistry Studio DMET embedding flow); executable bounded QPE circuit (`run_qpe`, Gershgorin phase window, exact unitary synthesis, Aer); gas-phase Born-Oppenheimer NVE AIMD (`run_aimd`, analytic RHF/ROHF gradients, optional gas-phase closed-shell SA-CASSCF FSSH surface hopping with derivative couplings/ETFs and energy-conserving hops); k-point periodic PBC DFT/HF (`run_pbc_dft`, explicitly Gaussian-basis, not plane-wave); quantum-kernel QML screening option; bounded periodic toy-model band gaps (`periodic_band_gap`, 1D Hubbard/tight-binding exact diagonalization, explicitly non-DFT) and plane-wave LDA/LSDA band/total-energy lane with optional caller-supplied s-wave nonlocal projectors; chemistry provenance/artifact hashes, replay harness, FCIDUMP/QCSchema exports, cost/resource estimators, benchmark registry, bounded parallel/HPC worker batch with optional distributed matrix-free Lanczos diagonalization, open-shell generalized spin-orbital CCSD DMET impurity up to 20 spin orbitals/2048 determinants, plane-wave nonlocal Gaussian solid-harmonic projectors l=0..3, deterministic FSSH ensembles <=8 and optional Langevin thermostat, RHF/ROHF CASSCF active-space candidates, and Chemistry Studio PBC/plane-wave cell builders with system-coupled run titles; and hazard/action/precursor safety screen. Named molecules remain `H₂`, `LiH`, `BeH₂`, `H₂O` in STO-3G; no live QPU spend is added by these offline paths.
- **Potential Energy Surfaces & Geometry Optimization:** Execute bond-distance `PES` scans (simulator and governed per-point `hardware_pes`), `BFGS` equilibrium geometry optimization, multi-seed statistical `VQE` repeats, overlap-deflated excited states, reactant-to-product reaction energies ($\Delta E$), and RDKit ADMET/PAINS candidate triage.
- **Condensed-Matter & Tensor Networks:** Simulate 1D Heisenberg, anisotropic `XXZ` ($\Delta$), and `TFIM` spin chains (`COBYLA` + multi-start `L-BFGS-B`), compute `quimb` `MPS`/`DMRG` finite-size scaling to the thermodynamic limit ($1/N \to 0$, e.g., Bethe-ansatz `XXZ`), and evolve exact 2D `TFIM` quench dynamics (up to 100 time steps with `loschmidt_echo` and `zz_correlator_mean`) via sparse Krylov `expm_multiply`.
- **Combinatorial, Subspace & Frontier Error-Mitigation Workflows:** Run MaxCut `QAOA` (with scalable matrix-free **M3** readout mitigation and **CVaR** tail aggregation), Quantum Krylov & **Quantum Subspace Expansion (`QSE`)**, **Sample-based Quantum Diagonalization (`SQD` with S-CORE)** + particle-conserving **LUCJ**, compact **1-CZ Givens** & `ParityMapper`/`Z2Symmetries`-tapered chemistry ansätze, **Compile-Once ISA Virtual-`RZ` Clifford Data Regression (`CDR`, `per_group`, `vnCDR`)** with CPTP contractive slope bounds, general `N`-qubit **Transversal Virtual Distillation (`VD`) + M3** and **Echo Verification (`EV`) + M3**, IBM Runtime **`NoiseLearnerV3` Sparse Pauli-Lindblad `PEA` & `PEC`** (Open-Plan Job Mode), **McWeeny 1-RDM & N-representable 2-RDM purification**, universal QWC Pauli grouping, and exact finite-scope mathematical conjecture verification.
- **Fail-Closed Error-Mitigation Claim Gates & Statistical Power Gate (`ZNE`, `CDR`, `VD`, `EV`, `PEA`, `PEC`, `QSE`, `SQD`, `AUTO`):**
  - *Pre-Dispatch Statistical Power Gate & Autonomous Advisor:* predicts shot+fit `SE`, residual bias ceiling, consecutive 2-job pass probability `P(2×)`, and RU cost before dispatch; `mitigation="AUTO"` selects the physics-optimal `(ansatz, readout, gate_mitigation)` stack across shallow chemistry (`Givens 1-CZ + ISA-RZ CDR`), deep low-qubit circuits (`VD + M3`), large chemistry (`LUCJ + SQD`), and QAOA (`M3 + CVaR`).
  - *ISA-RZ CDR & ZNE:* Compile-Once ISA Virtual-`RZ` CDR guarantees 100% 4-way `(depth, 2Q, 1Q, schedule)` parity with zero gate bloat, CPTP slope contractivity (`a ≤ 1.0`), Birge-scaled EIV/Deming regression, live `2^n × 2^n` asymmetric readout calibration (`cond(M) < 50`), Bonet-Monroig `Z2` symmetry projection, and 4-layer same-batch ablation archival (`Raw → Readout → Z2 → CDR`). Stratified proportional ZNE refuses non-increasing, duplicate-2Q, or `>20%` divergent axes before dispatch.
  - Chemical accuracy is asserted only when `|Δ| ≤ 1.6 mHa`, `χ²_red ≤ 1.5`, `model_adequate` holds on a clean layout, **and** the paired difference CI excludes zero; otherwise the claim fails closed (`measured:false, claimable:false`). See [`docs/error-mitigation.md`](docs/error-mitigation.md) and [`wiki/concepts/hardware-validation-r2-2026-11-25.md`](wiki/concepts/hardware-validation-r2-2026-11-25.md).

### 2. Autonomous Discovery, Research Pipeline & Epistemic Governance

- **Closed-Loop Research Campaigns & Server-Owned Autonomous Missions (Schema 37):** Plan, dispatch, evaluate, and automatically replan multi-step scientific campaigns (`then` / `->` / `;` via `/api/discovery/{plan,run}`), or run durable SQLite-leased autonomous missions (`/api/sessions/{sid}/missions/{mid}/{start,step,checkpoint,pause,resume,approve,stop,events,report}`) across canonical domains (`experiment`, `qec`, `math`, `advantage`, `ml`) with mandatory `novelty_class`, fail-closed dual-use screening, ESTRA workspace checkpoint branching/re-anchoring, Fold/Unfold step cards, Blame-Before-Repair failure routing, real measured `human_minutes` + oversight fatigue auto-pause, and Ed25519-signed reports. See [`docs/autonomous-missions-and-alien-sampler.md`](docs/autonomous-missions-and-alien-sampler.md).
- **Experiment Atoms, Kubona Alien Sampler & Default-Off Lacuna Sidecar:** Decompose per-tenant QEC, VQE, failed-run, and claim ledgers into typed **Experiment Atoms** (strict tenant isolation) and sample coherent, under-explored, locally executable triples via an Althea-inspired $F_\beta$ objective (`PPMI` coherence, per-lab cognitive & execution availability, greedy **Vendi Score** diversity regularization, temporal holdout harness) at `POST /api/sampler/propose`, paired with a default-off (`KUBONA_LACUNA_ENABLED=0`) read-only Lacuna sidecar with query redaction, 24h SQLite TTL caching, circuit breaker, and quantum-domain reranking.
- **Kubona ML Self-Reliance Spine (Pure NumPy):** Tenant-isolated, secret-redacted, content-addressed temporal datasets (`platform/kubona/ml/datasets.py`), eval-gated `ModelRegistry` with SHA-256 verification and rollback (`registry.py`), calibrated advisory tabular predictors with Brier/ECE gates (`predictors.py`), classical/PySCF-anchored `GNN-MLIP` (`gnn_mlip.py`), an eval-gated autoregressive sequence circuit proposer in `GQEHarness` (`gqe.py`), unblocked `ml` mission steps, and automatic Hindsight embedding reindex-on-model-change (`hindsight.go`).
- **Hypotheses, Pre-Registered Plans & Knowledge Registry:** Generate evidence-grounded hypotheses, run Elo tournaments, shortlist candidates, author `$0`-capable pre-registered experimental plans, track causal lineage in a byte-budgeted Research Graph (typed session → hypothesis → plan → job → QEC run → claim → manuscript nodes/edges), and gate repeated negative results via the tenant-scoped Lab Knowledge registry.
- **QEC Discovery & Multi-Agent Lab (M1–M4):** Authoritative `qec_runs` with deterministic `experiment_key`, staged `have_we_tried`, append-only notebook, CAS search checkpoints, content-addressed artifacts, `kubonad replay --artifacts-dir` (verifying manifest + on-disk artifact SHA-256 hashes), and air-gapped spool anchoring (M1); BPE-calibrated context budgets, cache-safe prompt assembly, verbatim `CONSTRAINTS`, three-stage compaction with ledger-validated checkpoints, and a 10-checkpoint clean-context restart drill (M2); bitemporal `lab_claims`/`lab_disputes` with write-time contradiction detection and feedback-gated lesson promotion/retirement (M3); durable leased `lab_tasks` plus typed schema-validated Blackboard envelopes with blinded coordinator cycles and W3C trace propagation (M4). See [`docs/lab-and-qec-discovery.md`](docs/lab-and-qec-discovery.md).
- **Context-Engineered Long Campaigns:** Token budgets are model-aware, recalled memory sits before the trailing user turn for prefix-cache safety, and compaction preserves `CONSTRAINTS`; a checkpoint that drops a constraint or promotes an unevidenced claim is refused.
- **Session Autonomy & Operator Oversight:** Per-session agentic mode (`agentic_enabled`) with stage autonomy policies (`suggest` / `approve` / `notify` / `act`), operator halt/unlock, policy history & rollback, action receipts with undo, per-tenant agentic defaults, and `/api/ops/science` telemetry.
- **Machine-Enforced Claim Taxonomy:** Every experimental outcome is graded against its classical reference anchor (`verified`, `supported`, `plausible`, `speculative`, or `refuted`) under the Rayleigh-Ritz variational principle — never claiming quantum advantage from sub-FCI shot noise or by assertion.
- **Governed BioAlign v2 Structural Alignment & Conjecture Discipline:** A bounded, deterministic clean-room C-alpha structural alignment and search rail (`bio_align`, up to 10 MiB/structure, 32 MiB/run, 2,500 aa/chain, and 64 targets) powered by the zero-dependency Rust `bioalign-core` accelerator with deterministic Python fallback (`KUBONA_BIOALIGN_FORCE_PYTHON=1`). Supports rigid, flexible multi-domain hinge, `2M` circular permutation, local 3D active-site motif, transform-seeded quaternary multimer (`mmTM`), and progressive medoid `MSTA` modes alongside AlphaFold/Boltz PAE domain segmentation, pLDDT Viterbi masking, `lDDT-Cα`, Dali contact score `S`, chirality/coiled-coil diagnostics, 3Di prefiltering, tenant-scoped gzip CAS (`/api/bio/structures`), fail-closed air-gap-gated opt-in RCSB/AFDB fetch (`/api/bio/fetch`, disabled unless `KUBONA_BIO_ALLOW_FETCH=1`), typed biological conjectures (`/api/bio/conjectures` with wet-lab attestation and biosecurity screening), BioAlign manuscript Table D + wet-lab overclaim blocking, and an opt-in isolated external engine recipe (`platform/docker/Dockerfile.bioalign-engines`). Always fails closed on claim promotion: `measured=false`, `claimable=false`, `experimental_validation=not_assessed`, no fabricated Z-score. See [`docs/bio-align.md`](docs/bio-align.md).
- **Persistent Scientific Memory:** Tenant-scoped associative memory with semantic + lexical recall, automatic pre-turn recall, decay/consolidation, temporal supersession, dedupe, live operator retraction (`POST /api/memory/retract`), and an operator-exportable temporal graph.
- **Runtime Skills & Recorded Decision Evals:** Operator and seed `SKILL.md` instructions are advertised to the copilot by name/description only and read on demand through a read-only tool, with closed loader faults shown in Settings. Sha-pinned copilot decision fixtures produce Brier/ECE reports, surfaced in the model picker; an opt-in gate can require an evaluated model before a copilot change.

### 3. Cryptographic Provenance, Publication & Spend Settlement

- **Post-Quantum Cryptography, Policy & CBOM:** adopted [`docs/crypto/CRYPTO_POLICY.md`](docs/crypto/CRYPTO_POLICY.md), the public [`docs/crypto/PQC_GUIDE.md`](docs/crypto/PQC_GUIDE.md), and the tracked CycloneDX 1.7 CBOM (`scripts/cbom/kubona-cbom.cdx.json`) with CI CBOM/import-lint/policy gates. New transport uses hybrid TLS 1.3 (`X25519MLKEM768`) and hybrid X25519+ML-KEM-768 envelopes; provenance carries dual Ed25519+ML-DSA-65 signatures with Merkle transparency checkpoints, optional external witness, and SLH-DSA archival co-signatures. OAuth JWTs support RFC 9964 ML-DSA-65 (via vetted `jwskate` + `PyJWT`) with dual-verify legacy EdDSA; opaque owner-bound `kbt_` agent tokens remain the primary agent rail.
- **Signed, Hash-Chained Receipts:** Every run, peer review, and lifecycle action seals into an Ed25519-signed, SHA-256 hash-chained SQLite WAL ledger with SHA-256-prefixed claim/review IDs and fail-closed `AdminAction` replay protection.
- **Server-Owned Branded Publications & RO-Crate Export:** Compose multi-format publications (`academic_preprint`, `white_paper`, `discovery_dossier`, `technical_report`) with the Milimo/Kubona logo, multi-author ORCID & CRediT roles, optional narrative `section_overrides`, 9–12 evidence-hydrated sections, deterministic 300-DPI auto-generated PNG figures (`auto_figures: true`), clean macro-free HTML5 Reader (`paper.html`) + `paper.md`, automated numeric, Crossref citation, open `lab_disputes`, atomic-claim, and QEC `report-lint` verification (`POST /verify`), reproducible pdfTeX builds (`-no-shell-escape`), formal or empirical Zenodo deposit staging (`{"track": "empirical"}` after operator signoff), and complete **RO-Crate 1.2 + FAIR Signposting + W3C PROV-JSON + CRediT** bundles (`GET /api/sessions/{id}/manuscripts/{mid}/export`). Drafts remain editable (with explicit confirmation delete and opt-in `resync_template` rebuild); built/signed manuscripts are immutable, and signoff/deposit accept an authenticated lab-admin WebCrypto Ed25519 signature as well as the operator bearer.
- **Pre-Dispatch Fidelity & Calibration Gate:** Evaluates hardware `T₁`/`T₂`, two-qubit gate error, ZNE scale-folded circuit depth, closed-set known hardware backends, and calibration freshness (<24h) before admission, stamping deterministic `calibration_snapshot_id` (`cal_<sha256[:12]>`) and measured QPU `usage_seconds` onto every settled hardware workload.
- **Governed Spend Ledger:** Enforces operator-signed WebCrypto Ed25519 mandates, pre-execution budget holds, and measured QPU runtime settlement for IBM Quantum, with credential-gated Quantinuum dispatch and local/simulator runtimes. IonQ, AWS Braket, Rigetti, and neutral-atom providers are catalogued capability rows that **fail closed** until a reviewed adapter lands.
- **Machine-Checked Proofs (Lean 4.36 opt-in prover rail):** all **405/405** pre-registered challenge statements elaborate (statement-only, not `OAI.*` solution proofs) on Lean **4.36.0** + Mathlib `fc4f59e` with **18 minimal patches**. The production default remains **4.34.1** (archived comparator + lean4export + landrun) until the OAI solution tree closes; the opt-in 4.36 rail (`kubona-lean:4.36.0` + `platform/kubona/mission/lean_prover.py`) provides sandboxed AXLE-style `verify_proof`, `sorry2lemma`, `merge_proofs`, comparator bundle export, Sparse PPR `PremiseGraphIndex` + `GuidanceMemory`, `audit_formalization_deep`, and an expanded sorry-free `platform/lean/KubonaLibrary/QecCore.lean` (GF(2) CSS orthogonality, Hamming weight, DRAT contradiction). Only a kernel-accepted solution is attested as `live_kernel_proven`. See [`docs/lean-4.36-migration-runbook-2026-11-29.md`](docs/lean-4.36-migration-runbook-2026-11-29.md) and [`docs/autonomous-missions-and-alien-sampler.md`](docs/autonomous-missions-and-alien-sampler.md).

### 4. Polyglot Core, MCP-Native Architecture & External Agent Skills

- **9-Server MCP Surface (96 Tools; Unified `stdio` + Standard Streamable HTTP `/mcp`):** Dedicated Model Context Protocol servers (`execution`, `compiler`, `cost`, `provenance`, `control`, `science`, `world`, `crypto_audit`, and default-off read-only `literature`) exposed over standard MCP Streamable HTTP (`http://127.0.0.1:8123/mcp?profile=science|read-only|governance|ops|world|all`), unified `stdio` (`python -m kubona.run serve-mcp`), and legacy `/rpc` (including X25519+ML-KEM hybrid envelopes). Ships with server `instructions`, read-only MCP Resources (`kubona://skills`, `kubona://skills/{name}`, `kubona://contracts/error-catalog`, `kubona://contracts/mcp-catalog`, `kubona://contracts/experiment-kinds`, `kubona://contracts/rate-cards`), and 5 guided MCP Prompts.
- **External AI Agent Skills & Runtime Discovery:** A modular 6-skill suite under [`skills/`](skills/) (`kubona` router, `kubona-connect`, `kubona-experiments`, `kubona-governance`, `kubona-research`, `kubona-ops`) verified in CI by `scripts/skill-lint.py --strict`, installable into Claude Code / Cursor / Codex / Antigravity via `scripts/install-skills.sh <host>`, and paired with `python -m kubona.run mcp-config` plus live `kubonad` discovery endpoints (`GET /api/openapi.json`, `GET /api/capabilities`, `GET /api/research/capabilities`, `GET /.well-known/agent.json`, `GET /llms.txt`).
- **Go + Rust + Python Execution Stack:** Go orchestrator (`kubonad`), hardened zero-dependency Rust crates `qir-core` (OpenQASM 2/3 to QIR LLVM IR lowering with opaque-pointer support and bounded input/register limits), `ifc-core` (information-flow confidentiality lattice), and `bioalign-core` (rigid/flexible/circular-permutation/local-motif structural alignment accelerator), and Linux-container execution sandboxes isolated with Docker + gVisor `runsc` (on macOS/Windows, run the Compose stack in a Linux VM such as Lima/Colima or WSL2; a rootless Docker wrapper using `runsc --ignore-cgroups` is documented for rootless Lima).

### 5. The Sovereign Observatory Console

- **Real-Time 3D Workbench & Full Oversight Surfaces:** Interactive Three.js molecular, orbital, proof-DAG, and hardware QPU visualizations paired with live Server-Sent Events (`SSE`) replay (`Last-Event-ID`), **BioAlign Studio** (primary Bio mode: fast jump-ahead mmCIF/PDB parser, Specimen File Cards, `.pdb/.cif/.gz` & PAE `.json` uploads, linked Cα Structure Loom ↔ alignment residue mosaic ↔ evidence ledger, flexible/CP/multimer/motif/MSTA controls, chirality/coiled-coil alerts, Superposed PDB/FASTA/RO-Crate exports, typed bio conjectures, Discovery Ladder, and strict computational-only gates), **Results Studio** (charts, QEC/multi-domain results, settled-job summaries, **Research Pipeline**, and **Publication** workflow with multi-author ORCID/CRediT, narrative overrides, HTML5/PDF preview, verification, and RO-Crate/PROV export), **Mission Control** (server-owned Start / Run Step / Checkpoint / Pause / Resume / Approve / Stop lifecycle, Blame-Before-Repair badges, ESTRA checkpoints), **Research Evidence & Alien Sampler** (`ResearchMapPanel`, Lacuna policy card, Experiment Atoms, Vendi diversity, one-click Mission Draft promotion), **Blackboard Lab** (task leases, typed messages, coordinator cycles), **QEC Discovery Studio** (`qec_runs`, per-row `Lint Run`, `have_we_tried`, notebook, claims, disputes, G4/G5/G7 panels), **Lab Claims Studio** (bitemporal claims/disputes/supersession), **Epistemic Tribunal** (with PRA-06/PRA-12 process traces), **Autonomy Cockpit** (stage policy, operator halt/rollback, anomaly acknowledgment, action receipts/undo, science telemetry), **Experiment & Discovery Lab** (`Cmd+E` / `Ctrl+E`), keyless first-run lab bootstrap, and an **Attention Director** presence dial (`Hands` / `Eyes` / `Ear` / `Away`) with ambient laboratory sound **muted by default**.

### 6. Performance & Memory Engineering

- **Measured transport and storage:** JSON responses carry `Content-Length` and negotiate gzip (pooled compressor); SSE fans one per-session ledger poll out to every client; schema 16–37 add ordering indexes, QEC/lab/mission/atom tables, dual-signature metadata, Merkle transparency leaves/checkpoints, at-rest envelope metadata, nullable non-shot QEC LER/CI, and normalized `qec_runs` metadata; the SQLite pool is bounded and WAL is set once per database.
- **Measured compute policy:** every Aer simulator gets a cgroup-derived `max_memory_mb` and a budget-derived qubit ceiling (27q on the 4 GiB bridge); wide shallow circuits use MPS; chemistry anchors are LRU-cached; transpile level is configurable; the bridge caps glibc arenas/BLAS threads and trims after jobs.
- **Bounded agentic memory:** global item/byte budget with fair-share eviction, decay + consolidation, automatic pre-turn recall, two-phase MemRL strategic-failure recall (`use_memrl=1`), automatic embedding reindex-on-model-change (`ReindexStaleEmbeddings`), deterministic extractive compaction, dedupe, temporal validity/supersession, int8 vectors (4× smaller), embedding cache, and a tenant-scoped temporal graph export.
- **Observable by default:** `/metrics` exposes Go heap/GC/RSS, cgroup limits, bridge RSS (freshness-checked), and memory-store counts; bearer-only `/debug/pprof` is opt-in via `KUBONA_PPROF=1`; `scripts/perf-gate.sh` and a CI `performance-gate` job guard the named benchmarks.

---

## Governed Experiment Matrix

All 26 `experiment-result-v1` kinds execute through the governed Go job rail; the matrix below shows the principal capability families (16 rows, not one row per kind). Each result validates against [`platform/contracts/experiment-result-v1.schema.json`](platform/contracts/experiment-result-v1.schema.json), folds into campaign state, and renders in the Console's **Experiment & Discovery Lab** and **Results Studio**:

| Capability | Kind | Measurement | Classical Anchor |
| --- | --- | --- | --- |
| **Molecular VQE** | `vqe` (`vqe_run`) | Shot-sampled Pauli expectation energy (`hardware_efficient`, `givens` 1-CZ, `uccsd`, `ParityMapper`+`Z2` tapering) | Live PySCF RHF / CASCI / FCI |
| **Hardware VQE & QEM** | `vqe_hardware` | Single-batch QPU execution with universal QWC & `ZNE` / `ISA-RZ CDR` / `Per-Group CDR` / `vnCDR` / `VD+M3` / `EV+M3` / `NoiseLearnerV3 PEA & PEC` / `QSE` / `SQD` / `AUTO` | Live PySCF FCI + pre-dispatch Statistical Power Gate |
| **Geometry Optimization** | `geometry_optimization` | VQE at classically relaxed bond geometry | Curated scan or caller-geometry RHF/STO-3G BFGS + FCI |
| **Repeated VQE** | `vqe_repeats` | Multi-seed mean energy, shot σ, and between-run SE | Full FCI at identical geometry |
| **Potential-Energy Scan** | `pes` (`vqe_pes`) | Bond-distance energy curve across geometry grid | Per-point live RHF & FCI |
| **Hardware PES** | `hardware_pes` | Single QPU batch across source PES geometries (universal QWC) | Per-point FCI anchors (optional ZNE) |
| **Excited State** | `excited_state` | Ground + overlap-deflated first excited state (`H2`, `LiH`, `BeH2`, `H2O`) | Exact active-space spectrum |
| **Reaction Energy** | `reaction` | Reactant-to-product ΔE (`H2`, `LiH`, `BeH2`, `H2O`) | Active-space endpoint + exact atomic FCI |
| **1D Spin Chain** | `spin_chain` | Variational energy, magnetization, and gap (`heisenberg`, `xxz`, `tfim`; universal QWC on hardware) | Exact diagonalization (`COBYLA` + multi-start `L-BFGS-B`) |
| **DMRG Scaling** | `thermodynamic_limit` | Finite-size MPS/DMRG energy per site & $1/N$ extrapolation | Bethe/Pfeuty analytic limit (`heisenberg`/`tfim`) |
| **2D Quench Dynamics** | `lattice_dynamics` | Exact finite-size 2D TFIM $\langle Z \rangle(t)$ trajectory | Sparse Krylov `expm_multiply` time evolution |
| **MaxCut QAOA** | `qaoa` (`qaoa_run`) | Shot-sampled cut value, approximation ratio, scalable `M3` readout mitigation & `CVaR` tail aggregation | Exact brute-force MaxCut |
| **Math Conjecture** | `conjecture` | Exact symbolic/rational search + holdout verification | Finite-scope holdout certificate + known-law registry |
| **Protein Structure Alignment** | `bio_align` | Bounded PDB/mmCIF C-alpha alignment/search/multimer/local-motif/MSTA via Rust `bioalign-core` + Python fallback (TM-score, `lDDT-Cα`, Dali `S`, RMSD, coverage, flexible hinge, `2M` CP, PAE domains, pLDDT masking, chirality/coiled-coil checks) | Input C-alpha coordinates; computational evidence only (`claimable=false`, no Z-score or experimental-discovery claim) |
| **QEC Code Discovery** | `qec_code_eval`, `qec_distance`, `qec_memory_sim`, `qec_campaign_a`, `qec_campaign_b`, `qec_magic_state_search` | qLDPC/stabilizer evaluation, exact MILP distance, Stim memory LER, MAP-Elites evolution, magic-state verification | GF(2)/MILP, BP+OSD/LSD, exact stabilizer verifier |
| **Discovery Protocol** | `/api/discovery/{plan,run}` | 1–5 sequential governed jobs (`then` / `->` / `;` pipelines) | Deterministic planner + ledger-linked job summaries |

### Frontier Quantum Error Mitigation Suite (`platform/kubona/mitigation/`)

| Method | Module | Regime & Mechanism |
| --- | --- | --- |
| **Givens 1-CZ, Z₂ Tapering & LUCJ** | [`ansatz.py`](platform/kubona/mitigation/ansatz.py) | 1-CZ / 4-SX / depth-7 symmetry-preserving H₂ ansatz, `ParityMapper` + `Z2Symmetries` qubit reduction, and particle-conserving LUCJ for heavy-hex SQD. |
| **Compile-Once ISA Virtual-`RZ` CDR, Per-Group CDR & `vnCDR`** | [`cdr.py`](platform/kubona/mitigation/cdr.py) | Compiles once to native `{cz, sx, x, rz}` and varies only 0-ns virtual `RZ` angles (100% 4-way parity, zero depth bloat), CPTP contractive slope (`a ≤ 1.0`), per-QWC-group fits, and multi-scale `vnCDR`. |
| **Transversal Virtual Distillation (`VD`) + `M3`** | [`virtual_distillation.py`](platform/kubona/mitigation/virtual_distillation.py) | General $N$-qubit ancilla-free $2n$-qubit $B^{(2)}$ with same-batch `M3` readout mitigation and fail-closed purity floor (`min_purity = 0.40`). |
| **Echo Verification (`EV`) + `M3`** | [`echo_verification.py`](platform/kubona/mitigation/echo_verification.py) | $n+1$-qubit Loschmidt echo purification (`U → ctrl-P → U†`) with same-batch `M3` readout mitigation and fail-closed echo floor (`0.05`). |
| **Matrix-Free `M3` Readout + `CVaR` QAOA** | [`readout_m3.py`](platform/kubona/mitigation/readout_m3.py) | $O(1)$ balanced 2-circuit (or $n+1$ independent) readout calibration for `n = 1..32` qubits wired into QAOA (`live_readout_cal`, `cvar_alpha`), `VD`, and `EV`. |
| **IBM Runtime `NoiseLearnerV3` SPL `PEA` & `PEC`** | [`spl_noise.py`](platform/kubona/mitigation/spl_noise.py) | Open-Plan Job-Mode (`mode=backend`, never `Session`) Sparse Pauli-Lindblad noise learning + client-side `Estimator` `PEA`/`PEC` with fail-closed `PEC_OVERHEAD_EXCEEDED` guard before dispatch. |
| **`SQD` (S-CORE), `QSE`, & `1-RDM`/`2-RDM` Purification** | [`sqd.py`](platform/kubona/mitigation/sqd.py), [`qse.py`](platform/kubona/mitigation/qse.py), [`rdm_purification.py`](platform/kubona/mitigation/rdm_purification.py) | Self-consistent configuration recovery (`S-CORE`) + Slater-Condon diagonalization, deduplicated QWC Quantum Subspace Expansion, McWeeny 1-RDM (`3D² − 2D³`), and alternating D/Q-condition N-representable 2-RDM projection. |
| **Statistical Power Gate & Autonomous Advisor** | [`power_gate.py`](platform/kubona/mitigation/power_gate.py) | Pre-dispatch `SE`, residual bias, `P(2× consecutive pass)`, and RU cost estimator; `mitigation="AUTO"` routes each workload to its physics-optimal stack. |

---

## System Topology

| Path | Layer | Role |
| --- | --- | --- |
| [`platform/core/`](platform/core/) | **Go Orchestrator (`:8080`)** | HTTP/SSE API, hash-chained provenance ledger, job admission & fidelity gates, campaign replanning, flight recorder, and Docker/`runsc` sandbox runner. |
| [`platform/bridge/`](platform/bridge/) | **Quantum Bridge (`UDS / gRPC`)** | PySCF, Qiskit Aer, PennyLane, and `quimb` compute service over `unix:///run/kubona/bridge.sock` for chemistry anchors, lattice solvers, and QPU dispatch. |
| [`platform/crates/`](platform/crates/) | **Rust Core** | Zero-dependency `qir-core` (OpenQASM 2/3 to QIR LLVM IR lowering), `ifc-core` (information-flow confidentiality lattice), and `bioalign-core` (protein C-alpha rigid/flexible/CP/motif structural alignment accelerator). |
| [`platform/kubona/`](platform/kubona/) | **Python Runtime, QEM, ML, Sampler & MCP** | Frontier QEM engine (`mitigation/`: Givens/LUCJ/Z₂ tapering, ISA-RZ CDR/`vnCDR`, `VD`+`M3`, `EV`+`M3`, `M3`, `NoiseLearnerV3` `PEA`/`PEC`, `SQD`, `QSE`, 1/2-RDM purification, Power Gate), **9 MCP servers (96 tools**; unified `stdio` + Streamable HTTP `/mcp` with profiles, Resources & Prompts: `execution`, `compiler`, `cost`, `provenance`, `control`, `science`, `world`, `crypto_audit`, `literature`), per-tenant Experiment Atoms & $F_\beta$ Alien Sampler (`sampler/`), pure-NumPy ML Self-Reliance Spine (`ml/`), and sandboxed Lean 4.36 prover service (`mission/lean_prover.py`). |
| [`platform/console/`](platform/console/) | **Sovereign Console (`:3000`)** | Next.js operator workbench with Spatial Canvas (3D Observatory), Results Studio, Experiment & Discovery Lab (`Cmd+E`), Epistemic Tribunal, Flight Recorder, and WebCrypto Ed25519 signing. |
| [`platform/contracts/`](platform/contracts/) | **Shared Contracts** | JSON schemas (`experiment-result-v1`, OpenAPI, console contract inventory), error catalog, rate cards, and device calibration profiles. |
| [`wiki/`](wiki/) | **Blueprint Wiki** | Cross-linked design, entity, and audit pages (live page count in [`docs/repo-counts.md`](docs/repo-counts.md)) validated in CI by `scripts/wiki-lint.py --strict`. |

---

## Quickstart: Local-Private Docker Stack (Recommended)

**Prerequisites:** Docker Compose v2, Go 1.27+, Node 24 LTS + pnpm 11, Python 3.11 + `uv` 0.13.10+ (native development); the Docker path carries its own toolchain.

**Current SDK rails:** Qiskit **2.6.2**, Qiskit Aer **0.18.4**, Qiskit IBM Runtime **0.53.0** (`samplomatic 0.22.0` / `meteorjson 3.13.0`, zero `orjson`), PennyLane **0.45.1**, LangGraph **1.3.6**, DiskCache **5.6.4**, Node **24 LTS**, React 19.3.1 / Next 16.4.6, Go **1.27.5**, Rust edition **2024**, Python **3.11.18**, and Lean **4.34.1** as the production default with **4.36.0** opt-in. The hardened autoresearch runner is `kubona-quantum-runner:1.2.0` (Qiskit 2.6.2, Runtime 0.53.0). The full inventory, measured blockers (TypeScript 7, ESLint 10, pnpm 12, Python 3.15, quimb 1.16), and upgrade plan are in [`wiki/concepts/framework-sdk-audit-2026-11-30.md`](wiki/concepts/framework-sdk-audit-2026-11-30.md) and [`wiki/concepts/framework-sdk-modernisation-plan-2026-11-30.md`](wiki/concepts/framework-sdk-modernisation-plan-2026-11-30.md).

The production stack binds strictly to `127.0.0.1:8080` (API), `127.0.0.1:3000` (Console), and `127.0.0.1:8123` (MCP Streamable HTTP gateway), communicating with the Python bridge over an internal Unix Domain Socket volume.

**Cross-platform sandbox host:** gVisor `runsc` is Linux-only, so the supported isolation profile runs this Compose stack inside a Linux VM: **Lima/Colima** on macOS and a dedicated **WSL2** Linux distribution on Windows, each with Docker Engine + Compose + `runsc`. Docker Desktop direct use without a Linux VM with `runsc` is an explicit development fallback only (`runc`, no gVisor kernel boundary). Check a host or VM with `scripts/sandbox-host-check.sh --smoke`; the Windows/WSL2 path is documented for community validation and issues are welcome. See [`docs/local-deployment.md`](docs/local-deployment.md#cross-platform-hosts-macos--windows).

```bash
# 1. Configure environment & keys
cp .env.example .env
chmod 600 .env
# Populate KUBONA_API_TOKEN and KUBONA_SECRET_KEY in .env (e.g. openssl rand -hex 32)
# Optional: generate a reviewer mandate key via (cd platform/core && go run ./cmd/kubonad keygen)

# 2. Build and start preflight, bridge, kubonad, console, backup loop, and MCP HTTP gateway
docker compose --env-file .env -f platform/docker/compose.prod.yml up --build -d

# 3. Verify health, readiness, and loopback-only exposure
curl -fsS http://127.0.0.1:8080/api/health
curl -fsS http://127.0.0.1:8080/api/ready
scripts/local-deployment-check.sh

# 4. Create the locked Python environment and run the deployment doctor
cd platform
uv sync --locked --extra dev --extra qiskit --extra chemistry --extra qec
.venv/bin/python -m kubona.run doctor --env-file ../.env
```

Open **`http://localhost:3000`** in your browser. Press **`Cmd+E`** (`Ctrl+E`) or click **Experiment Lab** in the top bar to launch single experiments, multi-step discovery protocols, or governed QPU runs.

### Connect External AI Agents (MCP, Skills & Discovery)

```bash
# Generate copy-pasteable MCP client config (Claude Code, Cursor, Codex, Antigravity)
platform/.venv/bin/python -m kubona.run mcp-config --client claude-code --transport http --profile science

# Install Kubona's 6 external agent skills into your host
scripts/install-skills.sh claude   # or: cursor | codex | antigravity | project

# Runtime HTTP/A2A discovery endpoints on kubonad (:8080)
curl -fsS http://127.0.0.1:8080/llms.txt
curl -fsS http://127.0.0.1:8080/.well-known/agent.json
curl -fsS http://127.0.0.1:8080/api/openapi.json | head -c 200
curl -fsS http://127.0.0.1:8080/api/capabilities | head -c 200
curl -fsS http://127.0.0.1:8080/api/research/capabilities | head -c 200
```

---

## Quickstart: Native Development ($0.00 / Zero-QPU)

Python dependencies are locked in [`platform/uv.lock`](platform/uv.lock); use
`uv sync --locked` rather than `pip install -e`. After editing
`platform/pyproject.toml`, run `uv lock` and commit both files.

```bash
# 0. Create the locked Python environment (uv 0.13.10+)
cd platform
uv sync --locked --extra dev --extra qiskit --extra chemistry --extra qec
cd ..

# 1. Start the Python Quantum Bridge (Unix socket or localhost:50051)
cd platform/bridge
../.venv/bin/python server.py

# 2. Start the Go Orchestrator (:8080)
cd platform/core
go run ./cmd/kubonad --port 8080

# 3. Install and start the Next.js Sovereign Console (:3000)
cd platform/console
pnpm install --frozen-lockfile
pnpm dev --port 3000
```

### Example API Calls

```bash
# Run an XXZ spin-chain experiment with anisotropy Δ = 1.5
curl -fsS -X POST http://127.0.0.1:8080/api/experiments \
  -H "Authorization: Bearer $KUBONA_API_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"session_id":"<session-id>","spec":{"kind":"spin_chain","model":"xxz","n_sites":4,"coupling":1.0,"anisotropy":1.5,"field":0.4,"layers":3,"shots":8192},"budget_usd":1}'

# Plan and execute a multi-step discovery protocol
curl -fsS -X POST http://127.0.0.1:8080/api/discovery/plan \
  -H "Content-Type: application/json" \
  -d '{"goal":"optimize LiH geometry then run PES scan then check excited state"}'
```

---

## Verification & Quality Gates

```bash
# Go Orchestrator unit & integration suite
cd platform/core && go test ./...

# Rust native QIR compiler, IFC lattice, and BioAlign v2 accelerator
cargo test --manifest-path platform/crates/qir-core/Cargo.toml
cargo test --manifest-path platform/crates/ifc-core/Cargo.toml
cargo test --manifest-path platform/crates/bioalign-core/Cargo.toml

# Python runtime, bridge, frontier QEM Heron stress suite, DMRG, and scientific solvers
# (full serial run includes exhaustive paper-scale slices; see docs/testing.md)
(cd platform && uv sync --locked --extra dev --extra qiskit --extra chemistry --extra qec && .venv/bin/python -m pytest bridge/ tests/)

# Fast lane (same exclusion as CI; skips exhaustive test_codesign_slice*.py slow shards)
(cd platform && KUBONA_STATE_DIR="$(mktemp -d)" .venv/bin/python -m pytest -q -rs --ignore-glob='*/test_codesign_slice*.py' --durations=20)

# Peer-reviewed end-to-end simulator pre-flight ($0.00 / zero QPU spend)
python3 scripts/run_peer_reviewed_experiment.py --mode simulator --mitigation cdr --ansatz givens --report-out /tmp/sim_preflight.json

# Console TypeScript, ESLint, Vitest, and OpenAPI/contract gates
cd platform/console && pnpm exec tsc --noEmit && pnpm lint && pnpm test
pnpm test:browser   # real-Chromium component tests (once: pnpm exec playwright install chromium)
python3 scripts/console-contract-inventory.py --check
node scripts/console-openapi.mjs --check
node scripts/console-scale-lint.mjs       # role-named radius/type only
node scripts/console-color-utility-lint.mjs
python3 scripts/repo-counts.py --check

# Performance/memory regression gate (Go benchmarks, memory lifecycle,
# simulator policy, console bundle budgets)
bash scripts/perf-gate.sh

# Strict wiki blueprint lint
python3 scripts/wiki-lint.py --strict
```

> **Slow Python tail:** `test_codesign_slice*.py` files are intentionally
> exhaustive pure-Python simulations; CI runs them in path-based slow shards
> (`python-slow-a`…`python-slow-e`) and slice 60 in nightly. Local `pytest tests/`
> runs them serially and can take tens of minutes; a long quiet test is not a
> hang. See [`docs/testing.md`](docs/testing.md).

### Hardware evidence status (2026-11-28; quota/readiness through 2026-12-14)

> Historical hardware evidence below. Current quota/readiness status is in
> [`docs/ibm-hardware-readiness.md`](docs/ibm-hardware-readiness.md) and
> `AGENTS.md` (2026-12-14 zero-spend status: `15 s / 0.327 RU` remaining;
> no further QPU spend authorized; R2 remains `0.193 mHa` open).

- **All-gate ZNE (`ibm_kingston` `[149, 150]`, `ibm_fez` `[142, 143]`; `3.799795 RU`):** Three 5-scale, 8192-shot jobs yielded ZNE deltas of **7.365 mHa (±6.924)**, **0.483 mHa (±9.111)**, and **5.595 mHa (±10.028)** — every run failed model adequacy or the paired difference CI. A post-run raw-count audit localized the `s = 1.5` kink to `_fold_local_all` tail-slicing (which jumped `logical_2q` `2 → 4` at `s = 1.5` and held `4` at `s = 2.0`), confirmed that 8192-shot `ibm_fez` scale-1 baselines agreed to `0.665 mHa` (`0.20σ`), and separated raw vs. diagonal-TREX baselines. The folder now uses stratified proportional 1Q/2Q folding with duplicate-2Q/divergence refusal; **no further ZNE shots** were dispatched.
- **Phase-6 Same-Batch CDR (`ibm_fez` `[142, 143]`, Open Plan `$0.00`; `0.384519 RU / 19 s` remained at the 2026-11-29 close):** Four full same-batch **QWC + live 4×4 readout + `Z2` symmetry + ODR CDR** runs completed:
  - *Baseline (`44806e0f`, `83 s / 1.375 RU` each):* **`C1`** (`dc42qqanj2vs73dj9vv0`) passed **40/40** (`−0.195 ± 5.981 mHa`, `χ²_red = 1.147`, `p = 0.322`, `6.4σ` vs. raw); **`C2`** (`dc42sleq4uuc73a7vo1g`) passed 38/40 (`−5.554 ± 5.660 mHa`, `χ²_red = 0.426`, `p = 0.935`, `7.9σ` vs. raw).
  - *C-optimal + statevector QWC Neyman (`61a56d8e`, `92 s / 1.533 RU` each, halving `fit_se` to `1.23–1.41 mHa`):* **`C3`** (`dc43a05hdvas73bott6g`) passed **40/40** (`−1.182 ± 3.381 mHa`, `χ²_red = 1.232`, `p = 0.264`, `12.1σ` vs. raw); **`C4`** (`dc43bi6q4uuc73a80r50`) passed 38/40 (`−1.793 ± 3.086 mHa`, `χ²_red = 0.828`, `p = 0.602`, `12.8σ` vs. raw — `0.193 mHa` outside `1.6 mHa`).
- **Forensic R2 autopsy & Frontier QEM upgrade (`4313fc66`, `$0.00` QPU spend):** Model adequacy (`4/4`) and raw separation (`6.4–12.8σ`) are solved and reproduced with zero inter-run heterogeneity (`Cochran Q = 2.09`, `df = 3`, `p = 0.55`). `C3` and `C4` agree to `0.610 mHa` (`0.26σ`) with pooled `|Δ| = 1.515 ± 2.280 mHa` (4-run pooled `−1.869 ± 1.994 mHa`), while strict consecutive single-job `≤ 1.6 mHa` reproduction (R2) remains `0.193 mHa` open. Deeper forensic bitstring decomposition of `C1`–`C4` proved `99.6%` (`+2.699 / +2.710 mHa`) of post-`Z2` residual bias originated from the dead Layer 1 of `layers=2` HEA propagating excess `|11⟩` through Layer 2 `CX(0,1)`, compounded by `opt_level=2` idle-slot leakage on `train_00..08`, `+64%` depth bloat from `lock_cdr_native_slots`, and `46.6%` consecutive-pass power at `SE = 1.65 mHa`. Commit `4313fc66` landed the full Frontier QEM suite (1-CZ Givens ansatz, Compile-Once ISA Virtual-`RZ` CDR with CPTP contractive slope, Transversal `VD + M3`, `EV + M3`, Matrix-Free `M3` + `CVaR` QAOA, `NoiseLearnerV3` SPL `PEA`/`PEC`, `SQD` S-CORE, `QSE`, 1/2-RDM purification, universal QWC, and the Pre-Dispatch Power Gate & `AUTO` Advisor). In offline 20-seed realistic Heron non-unital stress testing (`T1/T2 + 2Q depol + 0.8%/1.5%` asymmetric readout), **Givens 1-CZ + ISA-RZ CDR** (`depth=7, 1 CZ, 4 SX`) cleared single-job chemical accuracy on **18/20 (90%)** seeds (`mean |Δ| = 0.818 mHa` vs `14.294 mHa` raw — **17.5×** reduction), and **Transversal `VD + M3`** suppressed deep 13-CX non-unital error **11.6×** (`+38.6 → +3.33 mHa`). Pre-registered next-cycle hardware command: `python3 scripts/run_peer_reviewed_experiment.py --mode hardware --mitigation cdr --ansatz givens --target-shots 131072,98304 --shots 8192`. Full evidence: [`docs/error-mitigation.md`](docs/error-mitigation.md) and [`wiki/concepts/hardware-validation-r2-2026-11-25.md`](wiki/concepts/hardware-validation-r2-2026-11-25.md).

### Operations: memory, retention, and profiling

```bash
# Build the CLI once (from the repo root)
(cd platform/core && go build -o kubonad ./cmd/kubonad)
CLI=./platform/core/kubonad

# One-time incremental auto-vacuum migration (takes a verified snapshot first)
$CLI vacuum --db "$HOME/.kubona/kubona.db"

# Backup, SHA-256 verification, and scratch restore drill
$CLI backup --db "$HOME/.kubona/kubona.db" --out /tmp/kubona.db.backup
KUBONAD_BIN="$CLI" scripts/backup-restore-check.sh /tmp/kubona.db.backup

# Memory pressure / pgvector readiness, temporal graph, outcome feedback
$CLI memory-status --db "$HOME/.kubona/kubona.db" --json
$CLI memory-graph --db "$HOME/.kubona/kubona.db" --tenant default
$CLI memory-feedback --db "$HOME/.kubona/kubona.db" --id <memory-id> --useful

# Bearer-only profiler (never enabled in the default stack)
KUBONA_PPROF=1 $CLI --db "$HOME/.kubona/kubona.db" --port 8080
```

---

## Author & License

- **Author:** Mainza Kangombe — Founder & Lead Architect, Milimo Quantum ([LinkedIn](https://www.linkedin.com/in/mainza-kangombe-6214295) · [@mainza-ai](https://github.com/mainza-ai))
- **Software License:** [Apache License 2.0](LICENSE) (see [`NOTICE`](NOTICE) and [`CONTRIBUTING.md`](CONTRIBUTING.md))
- **Documentation & Wiki License:** [Creative Commons Attribution 4.0 International (CC-BY-4.0)](https://creativecommons.org/licenses/by/4.0/)
