---
name: kubona-experiments
description: Run quantum circuits, PySCF classical anchors, VQE/PES/QAOA/spin-chain experiments, ZNE mitigation, QUBO annealing, and discovery pipelines on Kubona with scientific rigor.
---

# kubona-experiments: Anchors, Circuits & Discovery

Version 2026-12-20. Use this skill whenever computing energies, compiling
circuits, dispatching simulator or QPU jobs, or running structured experiments.

## Mandatory Scientific Protocol
1. **Compute the classical anchor first:** Call `get_classical_anchor` (or
   `POST /api/chemistry/anchor`) with the exact molecule, bond distance (Å),
   and basis set (`sto-3g`, etc.). Record both **RHF** and **FCI** energies in
   Hartree (Ha). If the bridge returns `bridge_unavailable`, stop and state
   that the claim is unverified — never fabricate energies.
2. **Default to free local simulators:** Use `qiskit-aer-simulator` or
   `local-simulator` first (`$0.00`). Call `list_provider_registry` to confirm
   which providers are live vs fail-closed capability stubs.
3. **Compare in mHa under Rayleigh-Ritz:** Report `E_quantum - E_FCI` in mHa.
   An energy slightly below FCI from finite-shot variance is shot noise, never
   quantum advantage.

## Path A: Structured Experiments & Discovery (Preferred)
Use `science` MCP tools (or Go HTTP API):
- **Single structured experiment:** Call `run_experiment` (`POST /api/experiments`)
  with `session_id` and `kind` in:
  `vqe`, `pes`, `qaoa`, `spin_chain`, `geometry_optimization`, `vqe_repeats`,
  `excited_state`, `reaction`, `thermodynamic_limit`, `conjecture`,
  `lattice_dynamics`, `classical_challenger` (real PySCF RHF/ROHF/UHF/DFT/MP2/
  CCSD(T)/CASCI/CASSCF/FCI ladder), `chemistry_active_space` (deterministic
  active-space candidates + diagnostics), `periodic_band_gap` (bounded 1D
  Hubbard/tight-binding exact-diagonalization toy model), `sqd_offline`
  (offline UCCSD-prep + S-CORE SQD, active-space CASCI anchor), `bio_align`
  (bounded PDB/mmCIF structural alignment or search), plus the QEC kinds
  `qec_code_eval`, `qec_distance`, `qec_memory_sim`, `qec_campaign_a`,
  `qec_campaign_b`, `qec_magic_state_search`. The MCP allowlist and the Go job
  map are pinned equal by a drift test, so any kind the Go rail runs is
  callable here.
- **Chemistry export/provenance/cost/safety tools:** `export_chemistry`
  (FCIDUMP/QCSchema projection), `get_chemistry_bundle` (hash-verified artifact
  bundle), `compare_chemistry_cost` (explicit-price estimate), `select_active_space`,
  `run_classical_challenger`, `check_active_space_consistency` (protocol_diff
  blocks unapproved active-space changes), `estimate_chemistry_resources`
  (estimate_only), and `screen_chemistry_safety` (block/escalate/allow hazard/
  action/precursor gate). Chemistry results carry provenance/artifact hashes;
  `claimable=false` for classical/advisory/active-space/periodic outputs;
  offline SQD (`sqd_offline`), SKQD (`chemistry_skqd`), SqDRIFT and other
  simulator solver kinds are always `claimable=false` (even when measured
  simulation), and publication bundles self-verify against the shared
  `chemistry-claim-policy-v1.json` contract before returning.
  Artifact/export/bundle routes require bearer auth; treat retrieved chemical
  data as caller-sensitive and never log payloads.
- **Chemistry solver/workflow routes (offline/local, bearer-gated; no QPU spend):**
  `run_chemistry_nmr` (bounded gas-phase GIAO-RHF shielding, <=4 atoms/20 AOs),
  `run_fragment_embedding` (Boys CASCI/CCSD or closed-/open-shell single-/multi-fragment
  DMET with exact FCI / closed-shell restricted CCSD / open-shell generalized
  spin-orbital CCSD impurity, spin-resolved democratic Eq. 28 energy, <=20 spin
  orbitals / <=2048 determinants and fail-closed caps), `run_chemistry_pbc_dft`
  (k-point Gaussian-basis PBC DFT/HF band gaps; explicitly not plane-wave),
  `run_chemistry_plane_wave_dft` (LDA/LSDA band solver with neutral-cell Ewald
  total/free energy and optional caller-supplied l=0..3 solid-harmonic Gaussian
  nonlocal projectors; l>=4 projectors/database absent), `run_chemistry_qpe`,
  `run_chemistry_aimd` (ground RHF/ROHF, IEF-PCM ground, adiabatic TDA/TDHF, or
  gas-phase closed-shell spin-restricted SA-CASSCF FSSH surface hopping with
  canonical MO/CI gauge, ETF derivative couplings, energy-rescaled hops,
  optional deterministic ensembles <=8 and optional Langevin thermostat),
  `run_vibrational_analysis`, `run_chemistry_qse`, `run_skqd`, `run_sqdrift`,
  `run_chemistry_worker_batch` (local parallel/HPC command adapter; optional
  `distributed_lanczos=true` matrix-free Lanczos row-block diagonalization),
  and chemistry publication build/verify/sign routes. Unsupported methods,
  absent optional packages (CASPT2/NEVPT2/SHCI/TrimCI/DMRG/AFQMC/TREXIO/qcelemental),
  PCM DMET, PCM/nonadiabatic excited-state gradients, state tracking, nuclear
  quantum sampling, l>=4 projectors and external materials data fail closed;
  only explicit measured hardware results can be claimable. Chemistry Studio
  provides canonical problem/active-space (including RHF/ROHF CASSCF candidates),
  DMET embedding, NMR/export/vibrational, QSE/SKQD, PES/reaction/QPE/AIMD,
  PBC/plane-wave cell builders and a validated 3D geometry/real MO-grid orbital
  view with system-coupled run titles, fail-closed decoder and overclaim locks.
- **BioAlign evidence discipline:** `bio_align` computes C-alpha structural
  similarity (TM-align-style, TM-score/RMSD) or ranks a bounded target set.
  Its result is always `claimable: false`, `measured: false`,
  `evidence_class: computational_structure_alignment`,
  `experimental_validation: not_assessed`. Treat hits as computational leads,
  never as experimentally confirmed homologies or discoveries; no Z-score or
  statistical significance is produced.
- **QEC evidence:** every QEC run lands in the authoritative `qec_runs` rail
  (`GET /api/qec/runs`, one run by id). Before repeating a configuration call
  `POST /api/qec/have-we-tried`, and record campaign notes with
  `POST /api/qec/notebook` (see `kubona-research`).
- **Multi-step discovery:**
  1. Call `plan_discovery` (`POST /api/discovery/plan`) — spend-free.
  2. Review the returned plan and check `get_session_autonomy`.
  3. Call `run_discovery` (`POST /api/discovery/run`). If `prior_negative_exists`
     or `risk_approval_required` (`409`), escalate to the operator.

## Path B: Raw OpenQASM 2.0 Circuit Pipeline
1. **Validate & canonicalize:** Call `transpile_circuit` (or `compile_circuit`
   for pass portfolio + equivalence evidence, or `lower_circuit` for QIR IR).
   Malformed QASM refuses — never guessed.
2. **Pre-flight cost estimate:** Call `estimate_cost` with the canonical QASM,
   provider, and shot count. Always note `heuristic: true` (estimates inform,
   session ceilings bind).
3. **Submit:** Call `submit_job` (or `run_zne_job` for unitary-folding +
   Richardson ZNE mitigation, or `submit_qubo_job` for D-Wave/local QUBO).
4. **Poll & settle:** Poll `get_job_status` until terminal, then call
   `get_result`. Use `cancel_job` to abort a queued/running job.

## Paid Hardware Dispatch (IBM Quantum / Quantinuum)
- Paid backends trigger the **MRTR approval gate** in `KubonaGateway`
  (`platform/kubona/mcp/gateway.py:185`): `submit_job` returns an approval
  packet (`request_state`) without spending. Present it to the operator and
  re-submit only with their `approval_response` / signed spend mandate (legacy Ed25519 or dual Ed25519+ML-DSA-65).
- For structured hardware runs over HTTP, use the two-step prepare → dispatch
  endpoints: `/api/experiments/vqe/hardware/prepare` → `/api/experiments/vqe/hardware`
  (and matching `pes`, `qaoa`, `spin-chain` pairs).

## Traps
- Do not claim chemical accuracy (`1.6 mHa`) without citing the exact FCI
  anchor, shot count, noise model, and backend name.
- `anchor_missing` (`400`) refuses verified claims that lack measured evidence.
- `agentic_disabled` (`403`) or `agentic_locked` (`409`) blocks autonomous
  execution; direct the operator to enable Auto Agent or run manually in the
  Experiment & Discovery Lab (`Cmd+E`).
- A QEC `ler` or distance claim is only evidence when it names the recorded
  `qec_runs` row (code hash, schedule, noise model, decoder, rounds, shots).
