# Quantum chemistry program — frontier audit and implementation plan

**Date:** 2026-12-18 · **Baseline:** `39869a46` (`develop`) + uncommitted BioAlign work
**Status:** **approved 2026-12-18 — execution in progress (Phase 0 contracts + Phase 1 core implemented in working tree; no QPU spend)**
**Companion docs:** [`bio-align.md`](bio-align.md) · [`error-mitigation.md`](error-mitigation.md) · [`ibm-hardware-readiness.md`](ibm-hardware-readiness.md) · [`../../wiki/roadmap.md`](../wiki/roadmap.md)

This page is the durable operator-facing summary of the 2026-12-18 quantum
chemistry research and planning pass. The full dossier (online research, Lacuna
synthesis, code audit, 32-gap register, target architecture, phased plan,
traceability/decision register/threat model, and source register) lives in the
local scratch folder `dev-docs/quantum-chemistry-2026-12-18/`; this page records
the current state, the decisions needed, and the updated implementation plan.

> **Review gate (cleared).** The reviewer approved the scope, assumptions,
> non-goals and decisions **D-01…D-08** (mapping Q-141…Q-148), including the
> **no-QPU-spend rule for C0–C2**, and execution started 2026-12-18. The
> detailed 32-gap traceability matrix, decisions, threat model,
> compatibility/rollout rules and sign-off checklist remain in
> `dev-docs/quantum-chemistry-2026-12-18/08-plan-review-traceability-and-appendix.md`.
> Current implementation status is recorded in §8 below and must not be read as
> completion of every C0–C5 task.

> **Scope note.** The task referenced “the following Report”, but no separate
> report text was attached. This plan is grounded in the current repository,
> in-tree audits/wiki, and external 2025–2026 research retrieved on 2026-12-18.
> The original research pass changed no code; the approved execution pass now
> lands the C0/C1 core listed in §8.

## 1. Executive summary

- **What is real today.** Kubona executes genuine shot-sampled VQE (H₂, LiH,
  BeH₂, H₂O), live PySCF RHF/FCI/CASCI anchors, a bounded generic active-space
  VQE for arbitrary atom/SMILES/XYZ inputs (explicit `ncas`/`nelecas`, ≤12
  active-space qubits), VQE/PES/QAOA/QEC hardware rails with mandate, budget,
  fidelity, settlement and signed receipts, a broad QEM suite (CDR/vnCDR, VD, EV,
  M3, PEA/PEC, SQD S-CORE, QSE, RDM purification, power gate/AUTO), QSE/QKSD
  helpers, QEC rails, and a substantial agent/mission/provenance/claim stack.
- **What is narrow.** Named chemistry experiment kinds are effectively four
  molecules in STO-3G with fixed geometry templates; generic VQE requires manual
  active-space selection and has no generic PES/excited/reaction/geometry path.
  There is no CCSD(T)/DFT/CASSCF/CASPT2/NEVPT2/SHCI/TrimCI/DMRG/AFQMC/PCM/periodic
  classical ladder, no embedding, no periodic materials, no SQD beyond a
  256-determinant S-CORE prototype, no QPE/IQPE/resource estimator, no modern
  MLIP worker, and no Chemistry Studio.
- **Frontier shift (2025–2026).** The field moved to quantum-centric
  supercomputing and sampling-based diagonalization: SQD/SKQD on N₂ and Fe–S up
  to 77 qubits (IBM Heron + Fugaku), 80-qubit surface-reaction SQD, open-shell
  SQD–IEF-PCM, 12,635-atom embedded protein–ligand HQC, 760-molecule SQD
  benchmarks, error-corrected QPE on H₂ (Quantinuum H₂-2, 0.001(13) Ha
  uncertainty still above chemical accuracy), NMR/OTOC and vibrational/AIMD
  workflows, periodic band-gap SQD, and strong classical/ML challengers
  (PySCF 2.15, QDK/Chemistry, OMol25, SHCI/TrimCI). VQE remains useful but is not
  the sole frontier path.
- **The honest economic boundary.** A 2026 preprint estimates classical
  SHCI/TrimCI is cheaper than fault-tolerant resource estimates for six of seven
  benchmark systems even at an assumed $7,000 per whole-QPU hour (FeMoco
  sensitive to assumptions). Kubona must turn `quantum-advantage-realism` into an
  executable classical-challenger/break-even gate.
- **The first-in-history opportunity.** No surveyed platform combines open,
  local-private, MCP-native agent governance; classical-challenger/cost gating;
  modular simulator/QPU execution with QEM/SQD/QSE/QKSD/QEC; a single claim
  grammar across chemistry/materials/QEC/optimization/bio/math; dual-PQC signed
  receipts with reproducible artifacts; and autonomous missions where negative
  results are first-class. That integrated evidence stack is the defensible
  novelty; “first” must remain a testable target until verified.

## 2. Current chemistry capability matrix (code truth)

| Capability | Current state | Limits |
|---|---|---|
| Classical anchors & periodic | Legacy `/api/chemistry/anchor` PySCF RHF+FCI/CASCI; `classical_challenger` runs RHF/ROHF/UHF, DFT allowlist, MP2, CCSD/CCSD(T), CASCI/CASSCF, FCI with convergence/errors/costs/spin diagnostics + IEF-PCM solvent allowlist; k-point PBC lane runs PySCF KRKS/KRHF band gaps on caller cells (`pbc.py`, Gaussian basis; `plane_wave=false`); `plane_wave.py` adds a real plane-wave Kohn-Sham LDA/LSDA band solver (empty-core/Gaussian local pseudopotential plus optional caller-supplied normalized nonlocal Gaussian solid-harmonic separable projectors for angular momentum l=0..3, FFT Hartree + Slater/PZ81 XC, closed-shell or collinear spin polarization, fixed occupations or Fermi-Dirac smearing, k-mesh, cap 192 plane waves) with neutral-cell periodic Ewald total energy and Mermin free energy (`F=E-kBT*S`) | CASPT2/NEVPT2/SHCI/TrimCI/DMRG/AFQMC not installed (refuse); plane-wave l>=4 projectors and a curated materials/pseudopotential database are not implemented, and non-neutral cells report total/free energy null with explicit refusal; challenger is classical evidence (`measured=false`) |
| VQE (simulator) | Named H₂/LiH/BeH₂/H₂O active-space UCCSD (named `layers` now passed as `reps` with validation 1..8 + tests); generic active-space UCCSD for atom/SMILES/XYZ with provenance/artifacts; generic active-space/full-space ADAPT (`ansatz_family=adapt`, bounded pool/time; `full_space=true` closed-shell or open-shell ROHF/UHF sectors) | Generic active-space needs explicit `ncas`/`nelecas`, ≤12 active qubits; generic full-space ADAPT limited to ≤6 spatial orbitals/12 qubits for closed-shell and open-shell (H2/LiH/H2+ verified); named remain STO-3G fixed templates; non-H₂ hardware refuses without explicit anchor/Pauli coefficients |
| Full-space ADAPT | H₂/LiH/BeH₂/H₂O (`uccsd`/`ceo` pools) plus generic caller molecules (closed-shell and open-shell ROHF/UHF)
| PES / excited / reaction / geometry / repeats / dynamics / embedding | Named rails plus generic active-space paths: PES atom template `{r}` with per-point policy hash/provenance/consistency check; generic excited-state deflation (≤8 qubits, active-space sector spectrum); two-endpoint generic reaction (`reactant_*`/`product_*`); geometry optimization accepts atom/SMILES/XYZ (2–6 atoms BFGS); generic repeated VQE with provenance; active-space workbench candidates include MP2 natural orbitals, AVAS, Boys-localized frontier and bounded CASSCF optimization for RHF/ROHF references; harmonic finite-difference RHF/ROHF vibrational analysis (gas phase or IEF-PCM, 2–3 atoms); Born-Oppenheimer NVE/Langevin AIMD with analytic RHF/ROHF gradients (gas phase or IEF-PCM solvent) and adiabatic TDA/TDHF excited-state AIMD (gas phase; 2–3 atoms, ≤16 steps); DMET (closed-shell single-/multi-fragment FCI/CCSD impurity, open-shell single-/multi-fragment exact spin-orbital FCI or generalized spin-orbital CCSD impurity with spin-resolved bath/core, <=20 spin orbitals/<=2048 determinants and democratic Eq. 28 energy; one-shot/self-consistent fragment potentials) plus active-space CCSD embedding and LUCJ SQD prep; gas-phase closed-shell SA-CASSCF FSSH surface hopping with canonical MO/CI gauge, ETF derivative couplings, energy-rescaled hops, optional deterministic multi-trajectory ensembles <=8 and optional Langevin thermostat | Named PES/geometry still one bond coordinate; generic reaction is two supplied endpoints (no path/barrier/relaxation); generic excited-state ansatz can miss states; PCM excited-state/PCM nonadiabatic gradients and open-shell nonadiabatic dynamics are not implemented (PySCF lacks PCM-TDDFT/SA-CASSCF gradients/NACs); nonadiabatic state tracking and nuclear quantum sampling are not implemented; PCM DMET is not implemented; NMR shielding is bounded closed-shell gas-phase GIAO-RHF only; local parallel/HPC-command worker batch plus optional distributed matrix-free Lanczos row-block diagonalization (<=64 determinants) landed, while true multi-node cluster/network transport remains external; no vibrational/dynamics hardware claim |
| Hardware VQE/PES/QAOA/QEC | IBM Heron governed rail, mandate/budget/fidelity/settlement, deferred polling, quota guard, calibration, FakeMarrakesh CI | IBM only; QEM live evidence mostly H₂/2q; R2 strict ≤1.6 mHa is 0.193 mHa open; ZNE invalid on current data |
| QEM/QSE/SQD/Krylov | Offline QEM matrix executes all 11 methods: NONE/ZNE/M3/CDR/VNCDR/VD/EV/PEA/PEC on bounded Aer circuits plus QSE (noisy H2 QWC expectations) and SQD (noisy H2 bitstring counts + S-CORE) on an H2 active-space chemistry benchmark; executable offline QSE/SQD (S-CORE + ExtSQD/TrimSQD/base + optional AI-recovery worker), SKQD circuit sampling, SqDRIFT, McWeeny 1/2-RDM, power gate/AUTO; executable active-space QPE circuit (ncas≤2, n_eval≤12, Gershgorin window, exact unitary synthesis, Aer) | SQD capped at 256 determinants / 8 qubits; QSE ncas≤4; QPE bounded ≤4 system qubits; chemistry QSE/SQD matrix benchmark is H2(STO-3G) energy only; no broad live QPU validation; no LUCJ hardware/frontier advantage claim |
| Krylov | Classical `expm` emulation (active-space ≤64 determinants); circuit Hadamard QKSD for ≤6 qubits/≤8 vectors; non-H₂ heuristic refuses by default | Not part of direct `/api/experiments`/MCP allowed kinds; not a HPC-scale solver |
| Provenance/claims | `ChemistryProblem v1` schema + Python/Go validation; canonical hashes; content-addressed bounded `ArtifactStore` with tenant namespaces, route-level tenant binding from Go auth, and bounded explicit-reference GC; deterministic replay; FCIDUMP/QCSchema round-trips + TREXIO refusal; publication bundle build/verify + operator-only detached Ed25519+ML-DSA-65 signing with ledger event; chemistry `/metrics` counters; campaign protocol-diff fold guard | TREXIO/qcelemental absent → explicit refusal; external publication deposit is human-stage; route-level tenant binding covers chemistry artifact/provenance routes only; artifact retention beyond explicit GC is operator policy |
| MCP / Console | 96 reviewed MCP tools across 9 servers (including 38 science/chemistry tools: NMR shielding, QPE, AIMD with ensemble/Langevin options, PBC DFT, plane-wave DFT with l=0..3 solid-harmonic projectors, parallel/HPC worker batch, publication build/verify, embedding/DMET/CCSD, QML/MLIP, SKQD/SqDRIFT, QEM resources, safety); Chemistry Studio (problem builder, active-space, validated 3D geometry + real PySCF MO grid point-cloud/orbital energy-ladder view, DMET embedding, NMR/vibrational/export, spectrum/SKQD, PES/reaction/QPE/AIMD frontier tab, PBC/plane-wave cell-builder tab with validated cell/k-point/pseudopotential inputs, system-coupled direct-route run titles, chem-bio; decoder provenance/overclaim locks for all chemistry solver kinds) + ExperimentPanel chemistry kinds | Studio visual-regression baselines and manual VoiceOver/NVDA sign-off remain; no hardware/QEM live QPU validation; no first-in-history evidence claim |
| ML / literature / sampler / QEC / bio | Pure-NumPy GraphMLIP + deterministic active learning with leakage refusal; bounded quantum-kernel ridge regression QML option; default-off literature grounding eval + sidecar; sampler atoms include molecules; Stim QEC-chemistry simulation; chem-bio ligand/protein contact + ADMET lead with overclaim lock; rich QEC rails | MLIP/QML are advisory, not frontier-competitive or reference-anchored by default; Lacuna chemistry eval is bounded; no wet-lab/binding claims; QEC-chemistry is simulation only |
| Safety | Shared contract JSON chemistry hazard/action/precursor screen loaded by Python + Go mission/step gates; adversarial OpenQASM/Hamiltonian/claim audit; deterministic harness/safety templates; generic mission dual-use screen, PQC, sandbox, IFC | High-risk operational/acquisition refused; dual-use escalates for human review; no wet-lab automation; adversarial audit is static/offline only |

## 3. Key external findings (2025–2026)

- **SQD / quantum-centric supercomputing is the leading near-term chemistry
  lane:** N₂/[2Fe-2S]/[4Fe-4S] on Heron+Fugaku (77 qubits, *Science Advances* 2025);
  surface-reaction Ext-SQD at 80 qubits (*Scientific Reports* 2026); LASSQD
  (*PNAS* 2026); DMET-SQD (*JCP* 2026); open-shell SQD-IEF-PCM (*arXiv* 2026);
  SQD-AIMD/vibrational (*JACS* 2026); 12,635-atom protein–ligand HQC (*SC26*);
  760-molecule AI-recovery benchmark (*arXiv* 2612.18880, Dec 2026).
- **Error-corrected chemistry exists but is not yet chemically accurate:**
  Quantinuum H₂-2 QPE with [[7,1,3]] color code + Steane QEC achieved
  `E − E_FCI = 0.001(13) Ha` (*PRX Quantum* 2026); uncertainty still above
  1.6 mHa; memory noise dominant.
- **VQE remains valid but needs scoped claims:** adaptive/selected ansätze,
  orbital optimization/embedding, excited-state challenges, and adversarial
  robustness (`VQE-AdvBench`, 2026) are active.
- **QEM is empirical and overhead-limited:** PEC can increase error in small
  benchmarks due to sampling overhead; ZNE can fail under non-unital noise;
  MoSAIC/EMRE aim at overhead; no consensus benchmark. Kubona's QEM suite needs
  a controlled matrix + calibrating gates, not more methods.
- **Cost/advantage realism:** *The Price of Quantum Advantage in Computational
  Chemistry* (2026 preprint) finds classical cheaper in 6/7 systems at
  $7,000/QPU-hr; orbital choice strongly affects trial-state support; no clear
  useful quantum advantage yet (*Utility-scale quantum computational chemistry*,
  2026).
- **Software/interop:** QDK/Chemistry (MIT), PySCF 2.15, QCSchema/TREXIO/BSE,
  `qiskit-addon-sqd`/`qiskit-sqd` 0.15 (renamed Dec 2026), Qiskit Fermions, ffsim,
  QPUBench. Kubona pins Qiskit Nature 0.8.0 and has none of the 2026
  fermionic/SQD ecosystem.
- **Agentic chemistry + safety:** Q-Planner/CASPER/El Agente Quntur/SQD-Agent
  show deterministic DAG + bounded planning and active-space reasoning work;
  OPCW 2026/RAND/ChemGuard-MS/ChemMat-AgentSafetyBench show real dual-use and
  long-horizon agent risks.

## 4. Gap register summary (32 gaps; see local dossier for full evidence)

**P0 (fix before scaling):**
- `QC-G01` General molecule/problem scope beyond 4 named molecules/STO-3G.
- `QC-G02` Active-space selection/orbital optimization/multireference consistency/provenance.
- `QC-G03` Real classical challenger ladder (MP2/CCSD(T)/DFT/CASSCF/CASPT2/NEVPT2/selected-CI etc.); retire heuristic triage.
- `QC-G04` Frontier SQD (Trim/Ext/AI recovery, LUCJ, SKQD, HPC/Go contract parity).
- `QC-G05` Early-FT/hybrid portfolio (QPE/resource, QSE-enabled excited/embedding, periodic, dynamics, QC-AFQMC adapter).
- `QC-G06` QEM benchmark matrix, calibrated power/overhead/claim gates, R2 closure or honest block.
- `QC-G07` Chemistry-level provenance/artifacts/replay.
- `QC-G08` MCP/API/skills gaps for chemistry workflows.
- `QC-G09` Chemistry Studio UI/UX.
- `QC-G10` Chemistry-specific safety/action/adversarial VQE/circuit-backdoor governance.

**P1:** `QC-G11` open-shell/TM/solvation; `QC-G12` periodic materials; `QC-G13`
excited/dynamics/spectroscopy; `QC-G14` embedding; `QC-G15` MLIP/QML/active
learning; `QC-G16` benchmark registry; `QC-G17` QCSchema/TREXIO interop;
`QC-G18` modality/QEC-chemistry; `QC-G19` resource/cost/break-even; `QC-G20`
Qiskit/QDK/ffsim adapter lifecycle; `QC-G21` HPC/distributed diagonalization;
`QC-G22` deterministic agent harness/literature/negative results; `QC-G23`
chem-bio coupling; `QC-G24` publication artifacts.

**P2:** `QC-G25` reporting/a11y/visual regression; `QC-G26` dataset licence/local
store; `QC-G27` Lean chemistry identities; `QC-G28` cross-domain missions;
`QC-G29` mission templates/oversight; `QC-G30` units/precision; `QC-G31`
supply-chain/SBOM/model hashes; `QC-G32` doc/claim drift.

## 5. Updated implementation plan (condensed)

### Phase 0 — Truth, contracts, provenance (2–3 weeks)
- Publish capability matrix; sync README/docs/MCP/skills.
- Fix/verify named UCCSD `layers`; require explicit non-H₂ hardware anchor;
  retire/label advisory triage.
- Security/privacy threat model + refusal/error taxonomy; dependency/licence/
  SBOM register; observability/performance baseline; compatibility/rollout/
  rollback checklist.
- Define `ChemistryProblem v1` + unit/precision module; add chemistry provenance
  fields (`problem_hash`, `active_space_policy_hash`, `environment_hash`,
  `artifact_manifest_hash`); content-addressed chemistry artifacts; deterministic
  replay test; first QCSchema/TREXIO/FCIDUMP export.
- **Exit:** no contradicted claim; replay passes; artifact bundle verifies offline;
  threat model, refusal taxonomy, licence register and rollback checklist approved.

### Phase 1 — General chemistry + classical challenger + active spaces (4–5 weeks)
- Generic paths for VQE/PES/excited/reaction/geometry/repeats with charge/spin/
  basis/XYZ/SMILES and no silent fallback.
- PySCF classical ladder (RHF/ROHF/UHF, DFT, MP2, CCSD/CCSD(T), CASCI/CASSCF,
  CASPT2/NEVPT2/optional SHCI/TrimCI/DMRG/AFQMC adapters) with method/basis/
  convergence/cost/uncertainty; open-shell/PCM hooks (tested or explicit refusal).
- Active-space workbench: MP2 NO/AVAS/localized/CASSCF candidates, diagnostics,
  policy hash, PES/reaction consistency/protocol diff, optional bounded agent
  critic; generic ADAPT.
- New result kinds + Go decode/fold/MCP/console parity; cost baseline.
- **Exit:** arbitrary molecule/open-shell workflows through API+MCP with
  active-space policy and classical challenger.

### Phase 2 — SQD/SKQD, embedding, periodic, dynamics, QPE/resources (6–8 weeks)
- Dependency/integration spike for Qiskit Fermions/ffsim/qiskit-sqd/QDK-Chemistry
  with licence/SBOM review (decide D-04 before edits).
- Frontier SQD adapter (LUCJ CCSD-informed, S-CORE + TrimSQD/ExtSQD, batch/
  merge, optional pinned AI recovery worker) and Go hardware SQD contract.
- SKQD/SqDRIFT governed experiment; generic QSE excited states.
- Embedding/environment lane (DMET minimal, LASSCF/EWF optional, IEF-PCM/solvent
  hooks), periodic model + band-gap lane, SQD-AIMD/vibrational/NMR/nonadiabatic
  prototypes, optional QDK/QC-AFQMC adapter, QPE/resource estimator (classical-
  only, clearly an estimate), HPC/worker interface scaffold.
- **Exit:** SQD chemical accuracy vs active-space reference on N₂ (+open-shell/
  periodic/dynamics case); all new kinds fully contract-tested; HPC/worker
  absent/present fail-closed paths pass.

### Phase 3 — QEM matrix, cost/resource, modality/QEC chemistry (4–6 weeks)
- Fixed QEM benchmark matrix across molecules/ansätze/devices; calibrate power
  gate; pre-dispatch overhead/shot guards; evaluate MoSAIC/EMRE/adaptive only on
  measured uplift; R2 pre-registered attempt or honest blocked status.
- Break-even resource/cost gate v2 (`classical_sufficient`, etc.); explicit
  operator decision on second modality/QEC hardware; QEC-chemistry simulation;
  QEM evidence archive + budget/claim register with negative results preserved.
- **Exit:** published QEM matrix + calibrated gates; R2 closed/blocked; modality
  decision recorded; QEC-chemistry small demo; budget/evidence archive verified.

### Phase 4 — Data/ML, deterministic agents, chem-bio, safety (5–7 weeks)
- Dataset/licence/local-data governance inventory; benchmark registry (tiers 0–2
  + negative controls); QCSchema/TREXIO round-trip.
- Optional pinned MLIP/QML worker + active learning; anchored/advisory only.
- Deterministic chemistry harness (bounded LLM plan → validated DAG → evidence),
  ≥10 chemistry MCP tools + skills, Lacuna chemistry retrieval eval, BioAlign×
  chemistry lead workflow, chemistry-side formalization.
- Chemistry safety gate (hazard/action/precursor + versioned data + human
  escalation) and red-team suite; chemistry mission templates.
- **Exit:** end-to-end governed chemistry mission + independent replay + safety
  tests pass.

### Phase 5 — Chemistry Studio, publication, first-in-history evidence (4–6 weeks)
- Chemistry Studio (problem/active-space builder, 3D/orbital/PES/reaction/SQD/
  QEM views, provenance/claim ladder, comparison/export) with browser/a11y/
  bundle gates; reporting/a11y/visual regression/retention.
- Chemistry publication bundles/RO-Crate/verifier; public benchmark registry
  and capability matrix; cross-domain flagship missions; N-01…N-06 evidence;
  optional Lean chemistry identity pack (or written descope).
- **Exit:** real stack publication + independent reproduction; all “first”
  claims only if verified; P0 gaps closed or waived in writing.

**Rough effort:** ~25–35 person-weeks across one senior full-stack pair, one
quantum-chemistry specialist, and part-time UI/DevOps; Phase 0–2 first (~12–16
weeks) before broad modality/ML expansion. Planning ranges, not commitments;
hardware spend excluded and gated.

## 6. Review decisions D-01…D-08 (recommended defaults; tracked Q-141…Q-148)

1. **D-01 (Q-141) Record standard:** keep Kubona envelope as authority; add
   QCSchema/TREXIO/FCIDUMP export/import + QPUBench-compatible adapter.
2. **D-02 (Q-142) Active space:** deterministic selection/diagnostics default;
   optional bounded LLM critic only proposes; explicit protocol-diff approval.
3. **D-03 (Q-143) Classical ladder:** core PySCF RHF/ROHF/UHF, DFT allowlist, MP2,
   CCSD/CCSD(T), CASCI/CASSCF; CASPT2/NEVPT2/SHCI/TrimCI/DMRG/AFQMC optional
   fail-closed adapters.
4. **D-04 (Q-144) SQD source:** timeboxed spike comparing pinned Apache-2.0
   qiskit-sqd/ffsim/Qiskit Fermions vs extending clean-room SQD; prefer
   upstream-maintained optional integration if licence/SBOM/contract tests pass;
   keep independent math regression tests.
5. **D-05 (Q-145) Second modality:** keep IBM-only live QPU for C0–C2; add
   QEC-chemistry simulator + resource estimator; defer live second provider to
   C3.7 operator decision.
6. **D-06 (Q-146) MLIP/QML:** optional separate worker/sidecar, pinned model hash/
   licence/SBOM, no default network, no Torch in core/bridge; advisory until
   anchored.
7. **D-07 (Q-147) Safety:** chemistry-specific hazard/action/precursor screen +
   human escalation; default-block high-risk operational/acquisition requests;
   coordinate shared policy service with BioAlign R-04; no wet-lab automation.
8. **D-08 (Q-148) Hardware budget:** no live QPU spend in C0–C2 (FakeMarrakesh/
   offline validation); C3 requires pre-registered budget, quota check and
   operator sign-off; R2 attempt only with authorized quota or recorded blocked.

## 7. Immediate next 10 work items (after reviewer sign-off)

1. Approve scope/assumptions/non-goals and decisions D-01…D-08 (and record any
   amendments in the wiki log).
2. Capability matrix + README/MCP/Console/skill reconciliation.
3. Threat model/refusal taxonomy, dependency/licence/SBOM register, observability
   baseline, compatibility/rollback checklist.
4. Fix/verify named UCCSD `layers`; add test.
5. Require explicit non-H₂ hardware anchor; regression test.
6. Label/remove advisory triage/credits claim.
7. Define `ChemistryProblem v1` + shared units/precision module; add chemistry
   provenance fields/artifact hashing (start VQE + SQD).
8. Add deterministic chemistry replay test (H₂/LiH/N₂) and ship one vertical
   generic slice: N₂ PES with explicit active space through API → bridge →
   result fold → ResultsStudio/MCP.
9. Build classical challenger ladder rung 0–2 (RHF/ROHF, DFT, MP2, CCSD/CCSD(T))
   plus open-shell/PCM hooks.
10. Run C2.0 dependency spike and stand up offline SQD benchmark (qiskit-sqd/
    ffsim vs S-CORE) on N₂ against CASCI with deterministic seeds and CI.

## 8. Sources and evidence

Primary external references: 2026 Annual Review beyond-ground-state survey
(arXiv:2509.19709); EFTQC survey (arXiv:2502.02139); 25–100 logical-qubit
perspective (arXiv:2506.19337, JCTC 2025); SQD on Heron+Fugaku (Science Advances
2025, doi:10.1126/sciadv.adu9991); Quantinuum QEC QPE H₂ (PRX Quantum 2026;
arXiv:2505.09133); SQD surface reactions (Scientific Reports 2026), LASSQD
(PNAS 2026), DMET-SQD (JCP 2026), open-shell SQD-IEF-PCM (arXiv:2607.16389),
SQD-AIMD (JACS 2026), protein-ligand HQC (arXiv:2605.01138), periodic band gap
SQD (npj Comput. Mater. 2026); AI-enhanced SQD (arXiv:2612.18880); VQE review
(arXiv:2602.11384); VQE-AdvBench (arXiv:2607.19318); QEM survey (ACM Comput.
Surv. 2025) and WERQSHOP 2025; price of quantum advantage (arXiv:2611.34889);
PySCF 10-year review (arXiv:2603.14155) and PySCF 2.15; QDK/Chemistry
(arXiv:2601.15253, MIT); OMol25 (arXiv:2505.08762); QCSchema/TREXIO/ffsim/
qiskit-sqd/QPUBench docs; agentic chemistry/safety papers (CASPER arXiv:2611.29902;
El Agente Quntur arXiv:2610.38145; Q-Planner ACS Omega 2026; OPCW 2026; RAND
RRA2990-1; ChemGuard-MS arXiv:2611.37991; ChemMat-AgentSafetyBench arXiv:2609.11952).
Full source table, URLs, retrieval notes and Lacuna canonical URLs are in the
local dossier `dev-docs/quantum-chemistry-2026-12-18/sources-and-retrieval.md`.


## 8. Execution status (2026-12-18, approved plan)

No commit/push was requested; all changes remain in the shared working tree
alongside the preserved uncommitted BioAlign/UI work. No live QPU/cloud spend
occurred.

### Landed in this pass (with tests)

- **C0.1 (partial):** capability matrix/docs updated honestly; skill/doc sync
  tracked as remaining.
- **C0.2:** named VQE/excited-state `layers` → UCCSD `reps` (validated 1..8)
  with parameter/depth tests.
- **C0.3:** non-H₂ hardware VQE anchor fail-closed in bridge and Go job
  planner (`hardware_anchor_test.go`).
- **C0.4:** heuristic triage now advisory-only (`advisory_only`, no
  credits/QMA/complexity claim) in Python and Go.
- **C0.5:** `kubona.chemistry.problem/v1` schema, Python validator/normalizer,
  Go `pkg/chemistryproblem` validator, wired into Go experiment validation for
  new chemistry kinds.
- **C0.6/C0.9:** shared constants/units/precision module; provenance
  builder/attacher; result schema/Go decoder validation when
  `provenance_schema` present (legacy fixtures remain readable); H2/named/
  generic VQE, generic PES/repeated/geometry/excited/reaction, active-space
  workbench and challenger attach provenance/artifacts/deterministic hash.
- **C0.7/C0.10:** content-addressed bounded artifact store (tamper/missing/
  path/cap refusal); FCIDUMP export + round-trip FCI validation; QCSchema
  projection export (Bohr conversion); TREXIO explicit refusal when absent;
  Go bearer-gated `/api/chemistry/{export,artifacts/,bundle,cost,protocol-check}`
  handlers + tests.
- **C0.8:** deterministic replay harness with corruption/mismatch refusal
  (`test_chemistry_replay.py`).
- **C0.11–C0.14:** docs added: `chemistry-threat-model.md`,
  `chemistry-dependency-register.md`, `chemistry-observability.md`,
  `chemistry-compatibility-rollback.md`.
- **C1.2:** real PySCF classical challenger ladder (RHF/ROHF/UHF, DFT
  allowlist, MP2, CCSD/CCSD(T), CASCI/CASSCF, FCI), per-method convergence/
  error/cost entries, H2/OH/CH3/O2 tests.
- **C1.1/C1.3 (core):** generic active-space VQE already existed; added generic
  PES (atom template), generic excited-state deflation, generic two-endpoint
  reaction, generic geometry optimization with SMILES/XYZ; bridge server
  dispatch + Go validation/schema decoder updated; tests in
  `test_chemistry_generic_paths.py`.
- **C1.4:** deterministic active-space workbench (MO-basis MP2 natural
  occupations + canonical frontier candidates, diagnostics, policy hash,
  bounded cap; tests on N2/H2O/OH).
- **C1.5:** active-space protocol consistency/diff checker in Python and Go
  (`pkg/chemistryprotocol`), wired into campaign replan fold: unapproved change
  is recorded as `protocol_diff` and blocks silent mixing; matching recorded
  approval allows transition.
- **C1.6:** generic active-space ADAPT-VQE opt-in (`ansatz_family=adapt`) with
  explicit pool/operator/time caps and provenance; no hidden H2 fallback.
- **C1.7:** new kinds `classical_challenger`, `chemistry_active_space`,
  `periodic_band_gap`, and `sqd_offline` wired through experiment kind
  mapping, Go jobs/result decoder/export/fold, result schema, and MCP
  allowlist/catalog (84 MCP tools total).
- **C1.8:** deterministic classical cost + first-pass QPU break-even model
  (`kubona/chemistry/cost.py`) with explicit fixture tests.
- **C1.9:** open-shell ROHF/UHF/CASCI on OH/CH3/O2 with spin-squared and
  spin-contamination diagnostics; IEF-PCM solvent allowlist with unsupported/
  invalid-solvent refusal and explicit gas-phase/IEF-PCM labels.

### Bounded Phase 2/4 slices landed after the C1 core

- **C2.1 (bounded offline first pass):** `sqd_offline` kind runs UCCSD state
  preparation on Qiskit Aer, samples computational-basis bitstrings, and
  diagonalizes with clean-room S-CORE (`kubona/chemistry/sqd_pipeline.py`).
  N2 active-space CASCI test reaches chemical accuracy (≤1.6 mHa) with
  provenance/policy hash; optional `qiskit-addon-sqd`/`ffsim`/Qiskit Fermions
  are reported absent and not required. No hardware path change; not LUCJ
  frontier sampling.
- **C2.7 (toy model):** `periodic_band_gap` exact-diagonalizes a bounded 1D
  extended Hubbard/tight-binding chain (sites 2..6) with interacting charge
  gap + non-interacting tight-binding anchor; explicitly not plane-wave DFT
  or a crystal material calculation.
- **C2.10:** classical-only QPE/VQE/SQD resource estimator
  (`kubona/chemistry/resource_estimator.py`) with explicit formulas and
  assumptions; exposed as MCP `estimate_chemistry_resources`; estimate_only,
  never a runtime measurement.
- **C4.1:** benchmark registry v1 at `benchmarks/chemistry/registry.json` with
  tier-0 H2/OH reference entries and negative controls, validated/executed by
  `kubona/chemistry/benchmark_registry.py` (`test_chemistry_benchmark_registry.py`).
- **C3.6:** deterministic break-even gate v2
  (`kubona.chemistry.cost.break_even_gate_v2`) classifying
  `classical_sufficient|quantum_benchmark_only|quantum_plausible|blocked` from
  explicit costs/evidence flags with assumptions and tests.
- **C4.2 (partial):** FCIDUMP content import (with optional independent FCI
  validation) and QCSchema-projection import back to canonical Angstrom
  geometry; TREXIO remains absent → explicit refusal.
- **C4.9 (gate module + MCP tool):** `kubona/chemistry/safety.py` screens
  requests for hazardous substances, operational/acquisition intent, and
  controlled precursors: blocks high-risk operational/acquisition, escalates
  dual-use hazard topics, allows benign computational chemistry, refuses
  wet-lab automation; exposed as MCP `screen_chemistry_safety`. Mission-stage
  wiring and any chemistry agent harness remain planned.

### Further execution pass (2026-12-18, second continuation)

- **C2.1 frontier subspace selectors:** `kubona/chemistry/sqd_frontier.py` implements bounded **ExtSQD** (first-order CI-to-external determinant coupling expansion) and **TrimSQD** (CI-weight pruning) plus `base` on exact Slater-Condon determinant matrices; `sqd_offline` now accepts `subspace_method` (`score|base|ext|trim`) through bridge server. Tests: ExtSQD from an HF-only count expands to exact H2 FCI; TrimSQD retains the dominant determinant pair; H2 offline integration passes.
- **C2.5 generic offline QSE:** `kubona/chemistry/qse.py` builds exact active-space determinant Hamiltonians, applies a deterministic singles/doubles expansion basis to the ground state, solves the regularized generalized eigenproblem, and reports multi-root energies, exact CASCI spectrum, gaps, and per-root errors (H2 all 4 roots + open-shell OH; bounded ncas≤4). Routed via bridge/Go `/api/chemistry/qse` + MCP `run_chemistry_qse`.
- **C2.6 fragment active-space embedding:** `kubona/chemistry/embedding.py` performs Boys-localized occupied/virtual orbital selection by fragment AO weight, frozen-core CASCI, comparison against same-size canonical CASCI and full-system FCI, and IEF-PCM solvent allowlist (closed-shell v1; open-shell explicitly refused). Routed via `/api/chemistry/embedding` + MCP `run_fragment_embedding`.
- **C2.8 vibrational analysis:** `kubona/chemistry/dynamics.py` computes a harmonic Hessian from analytic RHF/ROHF gradients finite-differenced in Cartesian coordinates, projects rigid-body translation/rotation modes, reports cm⁻¹ frequencies, imaginary modes, gradient/stationarity, and provenance (2–3 atoms, gas phase; no auto-relax). Routed via `/api/chemistry/vibrational` + MCP `run_vibrational_analysis`.
- **C2.3 hardware SQD contract:** Go `HardwareExperimentParams` + parent-binding spec + `hardwareVQEIntent` now carry `sqd_batches`, `sqd_max_subspace_dim`, `sqd_iterations`, `sqd_integrals`, `sqd_basis`, `sqd_charge`, `sqd_spin`, `sqd_atom`; validated fail-closed under `mitigation=SQD` and included in canonical parent binding and idempotency hash (`hardware_sqd_test.go`). No live QPU spend.
- **C2.11 worker interface:** `kubona/chemistry/worker.py` defines versioned `ChemistryWorkerInterface` + bounded local subprocess worker (diagonalizes N2 CASCI active space; caps request bytes/dim; timeout/invalid/absent interpreter fail-closed; core path independent). Tests pass.
- **C3.1/C3.9 offline QEM matrix + archive:** `benchmarks/qem/matrix_v1.json`, `kubona/chemistry/qem_matrix.py`, `scripts/run_qem_matrix.py` execute real noisy density-matrix NONE/ZNE entries across circuits/noise rates/seeds, report raw/mitigated values, errors, CI95, conditioning, failure modes, explicit estimate-only rows for CDR/VNCDR/VD/EV/M3/PEA/PEC/QSE/SQD (marked not executed), archive content-addressed report, and local hash-chained QEM budget/spend register. No QPU spend; no method fabricated as executed.
- **C3.2/C3.3 guards:** `kubona/chemistry/qem_guards.py` implements pre-dispatch shot/RU/USD/power guard and matrix-based power-gate calibration report (does not auto-mutate thresholds; reports insufficient sample count honestly).
- **C3.8 QEC-chemistry simulation:** `kubona/chemistry/qec_chemistry.py` runs Stim bit-flip repetition-code (d=3/5) logical vs physical energy simulation with majority decoding, resource accounting, and provenance; routed via `/api/chemistry/qec` + MCP `run_qec_chemistry`; simulation/hardware=false/claimable=false.
- **C4.0 dataset governance:** `benchmarks/chemistry/datasets.json` + `kubona/chemistry/datasets.py` catalogue QM9/tmQM/OMol25 unapproved/default-off and require verified licence + local hash before access; tier-0 smoke dataset adopted in-repo.
- **C4.3/C4.4 MLIP + active learning:** `kubona/chemistry/mlip.py` wraps pure-NumPy GraphMLIP for advisory screening (no Torch/network), optional external worker off by default fail-closed, and deterministic uncertainty+diversity active-learning loop with leakage refusal, anchoring callable, dataset/model registry hashes; routed via `/api/chemistry/mlip-screen` + MCP `fit_chemistry_mlip`.
- **C4.5/C4.10 deterministic harness + templates:** `kubona/chemistry/harness.py` validates bounded DraftPlans (≤3 stages, closed actions, injection/extra-key/dependency/safety/plan-hash drift refusal) and executes them as a deterministic DAG (handlers for challenger/active-space/SQD/QSE/periodic/cost/export/chem-bio), with versioned mission templates (`chemistry_benchmark`, `active_space_audit`, `qem_benchmark`, `materials_band_gap`, `chem_bio_lead`); routed via `/api/chemistry/harness` + MCP `run_chemistry_harness`.
- **C4.7 chemistry literature grounding:** `kubona/chemistry/literature.py` query builder, default-off sidecar wrapper, canonical URL/ID requirement, and local precision/recall/citation eval rejecting TLDR-only items.
- **C4.8 chem-bio lead integration:** `kubona/chemistry/chembio.py` parses bounded PDB heavy atoms (or mmCIF C-alpha via BioAlign), embeds ligand SMILES via RDKit, computes distance contacts, reuses the bridge ADMET heuristic profile, applies safety screen, and locks binding/activity claims to `not_assessed` with `claimable=false`; routed via `/api/chemistry/chem-bio` + MCP `run_chem_bio_lead`; included in `chem_bio_lead` harness template.
- **C4.9 safety wiring:** chemistry safety terms moved to shared contract `platform/contracts/chemistry-safety-rules-v1.json` loaded by both Python `kubona/chemistry/safety.py` and Go `pkg/safety/chemistry.go`; Go mission/step dual-use screening now applies the chemistry hazard/action/precursor gate (block operational/acquisition, escalate dual-use hazard topics).
- **C5.1/C5.2 Chemistry Studio (first functional slice):** `platform/console/src/components/surfaces/ChemistryStudio.tsx` + `lib/chemistry.ts` add a dedicated Chemistry mode/surface (`?surface=chemistry`, dock/palette/route tests), canonical problem builder with geometry preview, classical challenger/SQD jobs through the governed experiment rail, synchronous QSE/export/vibrational/chem-bio calls, run history + fail-closed claim ladder (rejects overclaimed advisory results), descriptive comparison, provenance hashes, and chem-bio contact/overclaim panel; browser tests cover real calls and overclaim refusal.
- **C5.3 chemistry publication bundle:** `kubona/chemistry/publication.py` builds deterministic RO-Crate-like publication manifest JSON from result + canonical problem (method/basis/active space/anchor/uncertainty/provenance hashes) and `verify_chemistry_publication_bundle` rejects tamper, missing provenance, or advisory-kind claimable=true; signing/deposit stays with the ledger/manuscript pipeline.
- **C5.4/C5.7 docs & capability sync:** README/platform docs and skills updated (84 MCP tools; Chemistry Studio; QEM/QEC/MLIP/harness/chem-bio/safety honest limits); wiki log/overview/roadmap updated. `docs/repo-counts.md`, `wiki-lint --strict`, skill lint and contract-surface checks remain the landing gates.
- **Second continuation additions (2026-12-18):** C2.4 bounded **SqDRIFT** stochastic compilation (`kubona/chemistry/skqd.py`, `/api/chemistry/sqdrift` + MCP `run_sqdrift`; explicit trajectories/steps/seed and exact reference; SKQD circuit sampling still planned). C2.2 optional **SQD AI-recovery worker** protocol in `sqd_pipeline.py` (`KUBONA_CHEMISTRY_SQD_AI_WORKER_CMD`; absent falls back to S-CORE, network_used=true refused, worker energy must preserve/improve S-CORE variational energy, model/method/license provenance recorded; tests absent/present/refusal). C2.9 optional adapter feature detection (`optional_adapters.py`; QDK/AFQMC/TREXIO/qcelemental/upstream SQD absent/unwired fail closed, core requires none). C1.4 optional **AVAS** candidate in active-space workbench when `avas_labels` supplied and result matches target size (mismatch reported honestly). C3.4 **adaptive QEM selector evaluation** (`qem_adaptive.py`) on archived equal-shot NONE/ZNE evidence without peeking at true values; adopts only on measured uplift, records negative results otherwise. C5.2 **ExperimentPanel** now exposes new chemistry kinds (classical_challenger, chemistry_active_space, periodic_band_gap, sqd_offline) with canonical problem inputs, basis/charge/spin/active space/SQD subspace selection, and honest result labels; existing scenario suite passes.
- **C2.9/C2.4(SKQD circuit)/C3.5/C3.7/C5.5/C5.6/C5.8/C5.9 remaining planned/deferred** (see §8 caveats below); FCIDUMP/QCSchema import round-trips and break-even gate v2 remain landed from the previous pass.
- **Third continuation additions (2026-12-19):**
  - **C1.4:** active-space workbench now computes real **Boys-localized frontier** candidates (occupied/virtual Boys localization + localized Fock diagonal ranking, canonicalized coefficient hash) and bounded closed-shell **CASSCF-optimized** candidates on explicit `include_casscf=true` (PySCF CASSCF convergence gate, active natural occupations, deterministic invariants hash); mismatch/non-convergence/open-shell are reported honestly and never substituted. Default recommendation order remains AVAS > MP2-NO > new candidates > canonical frontier.
  - **C2.4 SKQD:** `kubona/chemistry/skqd.py::run_skqd` implements circuit-level Sample-based Krylov QD: Jordan-Wigner active-space operator, Hartree-Fock initial state, Lie-Trotter time evolution at 1–6 explicit times, Aer computational-basis sampling, merged counts and S-CORE subspace diagonalization with exact CASCI anchor. Exposed via `/api/chemistry/skqd` + MCP `run_skqd`; bounded ≤8 qubits/≤512 Pauli terms; no hardware/LUCJ/advantage claim.
  - **C0.11/C0.8/C0.7:** `/metrics` now emits `kubona_chemistry_operations_total{kind,outcome}` counters from every chemistry bridge call; `ArtifactStore` supports validated tenant namespaces (`tenants/<id>`, traversal refused) and bounded explicit-reference GC (`collect_garbage`, dry-run default, age/max-delete caps, symlink/invalid skips); `chemistry_replay` replays recorded active-space/challenger/SQD/SKQD results from the stored canonical problem manifest with strengthened core-field comparison and exposes `/api/chemistry/replay` + MCP `replay_chemistry_result`. Go maps real bridge `ok=false` typed refusals to 404/409 instead of collapsing them to 400.
  - **C4.9 adversarial audit:** `kubona/chemistry/adversarial.py` audits OpenQASM 2.0 ansatz + Pauli Hamiltonian claims: unitary-only QASM parsing (measure/reset/custom/opaque/conditional refused), width/gate/depth bounds, exact spectrum for ≤8 qubits (L1 fallback), impossible energy refusal, classical anchor mismatch refusal, and claimable/measured/hardware consistency checks; exposed via `/api/chemistry/circuit-audit` + MCP `audit_chemistry_circuit`.
  - **CI repair (CI repair commit):** Go result decoder accepts legacy string and list `limitations`; chemistry MCP budget documented at 38 KB with 88 reviewed tools; Ruff cleaned to ≤ baseline; CBOM anchors regenerated; Linux visual baselines refreshed; modal dialogs lazy-loaded to recover the runtime transfer budget (CI-like Docker build verified ~488 KB normal boot); console coupling kept at 50 files / 51 imports.
- **C3.1 extension (2026-12-19):** QEM matrix now also **executes real M3** on the bounded matrix circuits using a Qiskit Aer symmetric readout-bitflip noise model (`p=noise_rate`) with balanced M3 calibration and quasi-probability expectation inversion; `NONE`/`ZNE` remain real density-matrix runs; CDR/VNCDR/VD/EV/PEA/PEC/QSE/SQD remain explicitly `estimate_only_not_executed`. Chemistry Studio also exposes SKQD sampling with displayed CASCI anchor/delta (browser test added).
- **Fourth continuation additions (2026-12-19):**
  - **Route-level artifact tenant binding:** Go `chemistryInternalCall` resolves the authenticated caller via `checkAuth` and injects the tenant as reserved `_kubona_tenant_id` (stripping/overriding any caller-supplied value); operator bearer stays global. Bridge pops/validates the marker and binds `ArtifactStore(tenant_id=...)` across export, artifact get, bundle, replay and all provenance-writing chemistry runners; cross-tenant reads return `artifact_missing` (404), spoofed markers are ignored, traversal markers refused before store access. Go/Python tests added.
  - **Wider executed offline QEM matrix:** CDR, VNCDR, VD and EV now execute real noisy Aer simulations (`_run_cdr`/`_run_vncdr`/`_run_vd`/`_run_ev`), and PEA/PEC execute real readout-bitflip amplification/extrapolation and quasiprobability-sampling cancellation (`_run_pea`/`_run_pec`) with explicit overhead/scales. QSE/SQD rows stay `estimate_only_not_executed` in this single-observable expectation matrix because they are energy-benchmark lanes with their own executable chemistry routes. No hardware/QPU claim.
  - **Executable QPE circuit:** `kubona/chemistry/qpe.py::run_qpe` builds the JW active-space Hamiltonian (ncas<=2, <=4 system qubits), HF state, adaptive Gershgorin phase window (classical certified bound, no anchor shortcut), exact matrix-exponential controlled unitaries (`expm` → `UnitaryGate`), inverse QFT and Aer sampling; reports modal phase/energy, resolution, top outcomes and independent PySCF CASCI anchor (H2 active-space error ~0.41 mHa at n_eval=10). Exposed via `/api/chemistry/qpe` + MCP `run_chemistry_qpe`; simulator-only.
  - **Born-Oppenheimer NVE AIMD:** `dynamics.py::run_aimd` velocity-Verlet integration in atomic units over 2–3 atoms with analytic RHF/ROHF PySCF gradients, deterministic Maxwell-Boltzmann initial velocities, trajectory energies/temperature/forces and total-energy drift; gas-phase only. Exposed via `/api/chemistry/aimd` + MCP `run_chemistry_aimd`.
  - **K-point periodic PBC lane:** `kubona/chemistry/pbc.py::run_pbc_dft` executes real PySCF PBC `KRKS` (LDA/VWN, PBE, B3LYP allowlist) or `KRHF` on a caller cell/k-point mesh (<=6 atoms, <=16 k-points), reporting indirect/direct band gaps per k-point and explicitly `basis_kind=atom_centered_gaussian`, `plane_wave=false` (not plane-wave DFT). Exposed via `/api/chemistry/pbc-dft` + MCP `run_chemistry_pbc_dft`.
  - **DMET/CCSD embedding:** `kubona/chemistry/dmet.py::run_dmet_embedding` implements bounded one-shot DMET (Löwdin basis, environment 1-RDM fractional bath/core modes, core Hartree-Fock potential, exact FCI impurity, H2/Wasser anchors); `run_fragment_embedding` adds opt-in `solver=ccsd` active-space CCSD with frozen environment orbitals. Exposed through `/api/chemistry/embedding` and MCP `run_fragment_embedding` options.
  - **Corrected LUCJ state prep + SQD:** `build_lucj_ansatz` now decomposes each diagonal Jastrow term as `exp(iJ n_p n_q)` including the required one-body `Rz` terms and nearest-neighbor cross-spin couplings (so multi-layer LUCJ can reach correlated H2, exact FCI at reps=2); `run_offline_sqd(state_prep="lucj", lucj_reps=1..3)` optimizes deterministic multi-start BFGS and feeds sampled counts to S-CORE/frontier selectors. Replay dispatch carries the state-prep fields.
  - **Quantum-kernel QML lane:** `fit_and_predict_chem_mlip(model="quantum_kernel")` runs bounded statevector ZZ-feature-map fidelity-kernel ridge regression (<=6 qubits, <=32 train/candidates) with advisory-only outputs, plus optional MCP/API arguments; existing pure-NumPy GraphMLIP default unchanged.
  - **Publication build/verify/sign:** Python `verify_signed_chemistry_publication_bundle` verifies detached dual Ed25519+ML-DSA-65 envelopes bound to bundle hash/domain; Go adds bearer-gated `/api/chemistry/publication/{build,verify,sign}` (sign is operator-bearer-only, self-verifies, seals `chemistry_publication_signed` ledger event declared in `contracts/event-types.json`/KnownEventTypes), plus MCP build/verify tools. External deposit remains human-stage.
  - **MCP surface:** 93 reviewed tools (added `run_chemistry_qpe`, `run_chemistry_aimd`, `run_chemistry_pbc_dft`, `build_chemistry_publication`, `verify_chemistry_publication`; deliberate 38 KB → 42 KB budget raise with documented per-tool composition; no existing description inflated).
  - **Chemistry Studio PES/reaction/frontier view:** adds a `PES · reaction · frontier` tab with fail-closed two-atom legacy-spec builders (`buildLegacyPesSpec` atom `{r}` template; `buildLegacyReactionSpec` reactant/product endpoints), PES polyline SVG/table plus reaction/QPE/AIMD result summaries, and direct bounded QPE/AIMD actions; lib unit and real-browser component tests added (incl. invalid range/distance refusal with no dispatch).
- **Fifth continuation additions (2026-12-19):**
  - **C2.6 DMET/CCSD closure:** `dmet.py` adds restricted CCSD impurity solver via a validated minimal RHF adapter (`_ImpurityMF`) and fragment correlation-potential self-consistency (`dmet_mode="self_consistent"`, bounded least-squares on fragment-block `u`, fail-closed residual/l convergence check; self-consistency capped at <=4 fragment AOs). Both one-shot and self-consistent modes support `impurity_solver="fci"|"ccsd"`; H2O self-consistent FCI/CCSD converged to residual ~1e-15 with energies within <1 mHa of one-shot; provenance/diagnostics include correlation potential and fragment/impurity spin 1-RDMs. Exposed via embedding route and MCP options (`dmet_mode`, `impurity_solver`).
  - **C3.1 all QSE/SQD matrix rows executed:** `run_qem_matrix` now executes QSE and SQD on a bounded H2 active-space STO-3G chemistry benchmark (QSE: real noisy QWC expectation measurements + regularized generalized eigenproblem; SQD: real noisy computational-basis counts + clean-room S-CORE) at every configured noise rate/seed; `estimated_methods` is now empty and all 11 methods produce executed offline-simulation rows (60 rows total with the current config). QSE/SQD rows carry Hartree units, exact CASCI/FCI anchors, error/mHa, raw QSE baseline, and explicit limitations; no hardware/chemical-accuracy claim.
  - **C2.11 HPC/distributed diagonalization worker extension:** `worker.py` adds `ParallelChemistryWorker` (bounded thread-pool dispatch of independent requests to separate local subprocess workers, <=16 requests, <=8 concurrent workers, 8 MiB aggregate cap, order-preserving typed per-request results, failure isolation) and `HpcCommandWorker` (optional command/transport adapter via `KUBONA_CHEMISTRY_HPC_WORKER_CMD`, stdin/stdout versioned JSON, timeout/byte/malformed-response fail-closed). Exposed via `/api/chemistry/worker-batch` + MCP `run_chemistry_worker_batch`; tests cover local parallel batch, bridge dispatch, absent/present/malformed HPC adapter.
  - **C2.7 plane-wave DFT band lane:** `kubona/chemistry/plane_wave.py::run_plane_wave_dft` implements a real plane-wave Kohn-Sham LDA band-structure solver on arbitrary 3x3 cells (<=4 atoms, <=8 centered k-points, cutoff cap 40 Ha, <=192 plane waves per k, <=4096 FFT grid points), with Ashcroft empty-core or Gaussian local pseudopotentials, periodic FFT Hartree potential, Slater exchange + Perdew-Zunger correlation, linear density-mixing SCF, fixed closed-shell occupation, and direct/indirect band gaps; free-electron Gaussian-limit gap matches the analytic 0.5|G_min|^2 to <1e-6 Ha. Total energy/Ewald ion-ion and core corrections are explicitly `total_energy_hartree=null` (not fabricated). Exposed via `/api/chemistry/plane-wave-dft` + MCP `run_chemistry_plane_wave_dft`.
  - **MCP surface:** 95 reviewed tools (added `run_chemistry_worker_batch`, `run_chemistry_plane_wave_dft`; measured 41,062 bytes within the unchanged 42 KB ceiling with 1,946 bytes headroom; no existing description inflated). `/api/chemistry/*` now has 25 bearer-gated routes plus the GET/POST ADMET route (26 patterns).
- **Sixth continuation additions (2026-12-19):**
  - **C2.8 PCM vibrational analysis + PCM AIMD:** `dynamics.py` now resolves `solvent` through the shared IEF-PCM allowlist for both `run_vibrational_analysis` and `run_aimd` (RHF/ROHF analytic PCM gradients via PySCF; explicit `environment_model`, `solvent`, `solvent_eps` and provenance payload). H2O/STO-3G tests verify reaction-field stabilization, frequency shifts, custom dielectric constants, invalid-solvent refusal, deterministic AIMD trajectories, and total-energy drift below 5 mHa over 0.5 fs. No explicit solvent molecules or cavity dynamics claim.
  - **C2.8 adiabatic excited-state AIMD:** `run_aimd` accepts `electronic_state` (1..4) and `excitation_method` (`tda|tdhf`) for closed-shell molecules, using PySCF analytic TDA/TDHF excited-state gradients in velocity-Verlet NVE trajectories (H2/STO-3G TDA/TDHF state-1 tests; deterministic trajectories; energy drift <5 mHa over 0.5 fs); vertical excitation energies and ground-state energies are recorded per step. Gas-phase only (PCM-TDDFT gradients unavailable and explicitly refused); adiabatic selected-root only, no nonadiabatic couplings/hops/state tracking. Exposed through `/api/chemistry/aimd` and MCP `run_chemistry_aimd` options.
  - **C2.7 plane-wave spin-polarized LSDA + Fermi-Dirac smearing:** `plane_wave.py` supports optional collinear `spin` (2S=0..4, parity/2S<=N validated), separate alpha/beta channels, Slater exchange + Perdew-Zunger 1981 spin interpolation for correlation (verified to reduce to the unpolarized functional at ζ=0 and match finite-difference derivatives of its energy density), and per-k spin-channel bands/occupations. One-electron uniform-density H limit matches analytic LSDA effective potentials and same-spin kinetic gap; global `gap_type=spin_channel_minimum` labels cross-spin HOMO/LUMO minima separately from same-spin direct gaps. Optional `smearing_hartree` (0..1 Ha) solves per-channel Fermi levels by bisection for Fermi-Dirac fractional occupations, reports entropy (kB/cell) and metallic null gaps (`gap_type=smeared_metal`) when occupations are fractional, while tiny smearing on gapped systems preserves integer occupations/gap; free energy/total energy/Ewald remain null and no nonlocal pseudopotentials/materials database are claimed.
  - **C2.6 multi-fragment DMET:** `dmet.py` now accepts `fragment_groups`/`fragments` (disjoint complete atom partition, <=4 fragments) alongside legacy single-fragment `fragment_atoms`, supporting closed-shell one-shot and multi-fragment self-consistent correlation potentials per fragment block plus FCI/CCSD impurity solvers. Total energy uses the democratic interacting-bath Eq. (28) energy; H2 partition [[0],[1]] matches full FCI to <1e-7 Ha for FCI/CCSD/self-consistent modes; H2O atomic partition gives correlation improvement over RHF and <15 mHa FCI error, while full partition [[0,1,2]] matches FCI/CCSD limits. Self-consistency remains capped at <=4 AOs per fragment and <=24 parameters; incomplete/overlapping/malformed partitions and cap violations fail closed. Exposed through `/api/chemistry/embedding` and MCP `run_fragment_embedding` (groups embedded in problem; fragment_atoms optional when groups present).
  - **C1.6 generic full-space ADAPT:** `run_vqe`/`run_generic_vqe` accept `full_space=true` with `ansatz_family=adapt` for closed-shell and open-shell ROHF/UHF caller geometries (no explicit `ncas`/`nelecas`), using all spatial orbitals/electrons when `2*ncas <= 12`; H2/LiH (closed-shell) and H2+ (open-shell, 1 electron/2 spatial orbitals) tests verify full-FCI anchors, `active_space.full_space=true`, `selection_method=full_space` provenance, measured-but-not-claimable semantics, and refusals for wrong family, explicit active-space conflict, and >12-qubit H2O.
  - **C2.5/C2.8 GIAO-RHF NMR shielding:** `kubona/chemistry/nmr.py::run_nmr_shielding` computes bounded non-relativistic gas-phase GIAO-RHF nuclear magnetic shielding tensors (ppm) via PySCF GIAO integrals and CPHF response for closed-shell molecules (<=4 atoms, <=20 AOs, charge in [-2,2]); reports raw tensors, isotropic/diamagnetic/paramagnetic isotropic contributions, symmetric principal values/span/anisotropy, and CPHF residual (<1e-5 fail-closed). NH3/STO-3G tensors match PySCF reference values; H2 translation invariance verifies GIAO gauge origin independence. Open-shell/PCM/relativistic/NMR-of-solvent refuses explicitly. Exposed through `/api/chemistry/nmr` and MCP `run_chemistry_nmr`.
- **Superseded remaining note (sixth continuation; see eighth continuation above):** PCM DMET and open-shell CCSD/larger open-shell caps were still open then; open-shell CCSD and 20-spin-orbital/2048-determinant caps landed 2026-12-20, PCM DMET remains. Plane-wave l>0 projectors landed for l=0..3 (l>=4/database remain), FSSH ensembles/Langevin landed (PCM excited gradients/state tracking/nuclear quantum preserve fail-closed refusal), true multi-node network transport remains external, external datasets/tier-2 publication/human deposit/N-01…N-06 evidence remain external/operator, Studio 3D/orbital/PBC&plane-wave views and automated a11y landed (visual baselines/manual sign-off external), and D-05/R2/Lean chemistry identity remain deferred/blocked/descoped.
- **C3.7/C3.5/C5.9 explicit deferral record:** second hardware modalities remain unwired/deferred pending operator decision under D-05; R2 strict `≤1.6 mHa` remains `0.193 mHa` open with **no additional live QPU spend** (offline/blocked record); optional Lean chemistry identity pack is descoped for this pass with trigger to reopen when a chemistry-specific kernel-checked identity is prioritized.
- **MCP catalog now 96 reviewed tools** (all unreviewed verdicts filled); `/api/chemistry/*` has 26 bearer-gated operation/export/artifact/replay/audit/publication/PBC/AIMD/QPE/worker/plane-wave/NMR routes plus the GET/POST ADMET route.
- **Seventh continuation additions (2026-12-19):**
  - **C2.7 plane-wave total energy / Ewald / free energy:** `plane_wave.py` now evaluates the neutral-cell plane-wave Kohn-Sham total energy functional: orbital kinetic energy (fractional occupations included), periodic FFT Hartree energy, Slater/PZ81 LDA/LSDA XC energy, local-pseudopotential external energy (including the finite G=0 core/Gaussian term; empty-core long-range Coulomb handled by the periodic Ewald convention), and an alpha-independent triclinic periodic Ewald ion-ion energy with uniform neutralizing background. Reports `energy_terms_hartree`, `ewald` breakdown, `total_energy_hartree`, and Mermin `free_energy_hartree = E - kBT*S` under Fermi-Dirac smearing. Tests validate Ewald against sc and CsCl Madelung constants and alpha/translation invariance, uniform-density total energy against closed-form terms, H2/CD atom-order symmetry, smearing free-energy relation, and fail-closed `total_energy_refusal` for non-neutral cells. Caller-supplied nonlocal Gaussian separable projectors (`nonlocal_pseudopotential`, <=4 channel entries / <=16 expanded atomic projectors, explicit coefficient/width/angular momentum and optional atom_indices) are supported for l=0..3 real solid harmonics in the plane-wave Hamiltonian and total-energy expectation (`nonlocal_hartree`), validated by the envelope-theorem derivative `dE/dD=E_nonlocal/D`, translation invariance, orthonormality, cap saturation and malformed-input refusals (see eighth continuation). l>=4 projectors, a curated elemental pseudopotential/materials database and cutoff extrapolation remain unimplemented and documented honestly.
  - **C2.6 open-shell DMET:** `dmet.py` supports spin>0 ROHF/UHF references with spin-resolved Löwdin bath/core partitions, frozen spin-dependent core Hartree-Fock potentials and exact spin-orbital FCI or generalized spin-orbital CCSD impurity solvers (fixed N_alpha/N_beta, <=20 spin orbitals, <=2048 determinants; exact CI/CCSD spin-separated 1-RDMs; see eighth continuation). Single- and complete multi-fragment partitions (<=4 fragments) support one-shot and spin-dependent fragment correlation-potential self-consistency (<=4 AOs/fragment, <=24 parameters; fail-closed residual `1e-5`); multi-fragment total energy uses a spin-resolved democratic Eq. (28) expression, and a complete single-group partition matches full FCI to <1e-8 Ha. Tests cover OH one-shot/self-consistent (ROHF & UHF; 6.8 mHa full-FCI delta), H3 fragments (1.4 mHa), O2 spin=2 impurity (336 determinants, 10.8 mHa), H2+ multi-fragment self-consistency (exact FCI), and explicit refusals for open-shell CCSD, solvent DMET and caps.
  - **C5.1/C5.8 Chemistry Studio 3D/orbital view + a11y sweep:** `active_space.py` optionally evaluates a real canonical MO on a bounded Cartesian grid (`include_orbital_grid`, `orbital_grid_dim` 5..11, `orbital_index` default HOMO) via PySCF GTO evaluation, returning normalized amplitudes with max|ψ| factor, grid geometry, energy/occupation and provenance (no synthetic values); `ChemistryStudio.tsx` adds a `3D & orbitals` tab with pure projected-geometry ball-and-stick SVG, rotation/pitch controls, orbital point-cloud rendering with phase legend, canonical orbital energy ladder, and fail-closed validation of malformed orbital payloads (plus invalid index refusal before dispatch); `lib/chemistry.ts` holds tested projection/validation/cloud/ladder helpers. `a11y.spec.ts` audits the Chemistry Studio and 3D tab under WCAG 2.1 A/AA. Visual regression baselines and manual screen-reader sign-off remain external/operator steps.
  - **C2.8 nonadiabatic FSSH surface hopping:** `dynamics.run_aimd(..., surface_hopping=True, n_states=2..3, initial_state=0..n_states-1)` runs a bounded gas-phase closed-shell velocity-Verlet trajectory on analytic SA-CASSCF energies/gradients with a spin-penalty singlet-restricted state-averaged manifold (S^2 verified <1e-3 per state), canonicalized MO/CI gauge (core/virtual/active orbital sign and active-CI determinant transformation so derivative couplings stay phase-continuous across geometries), PySCF derivative couplings with electron-translation factors (orthogonal to uniform translation), a norm-preserving midpoint-exponential electronic propagator (4 substeps), Tully fewest-switches leaving flux and energy-conserving velocity rescaling along the coupling vector (frustrated hops recorded; energy conservation checked). Trajectories report state energies/spin expectations, populations, per-step hop probabilities, hop events, active state and total-energy drift; H2O/STO-3G CAS(2,2) 3-state test covers deterministic replay, positive flux probabilities, provenance, explicit active-space requirement, and fail-closed refusals (PCM, open-shell, invalid states/timestep/temp, CAS dimension cap, non-boolean flag). Exposed through `/api/chemistry/aimd` and MCP `run_chemistry_aimd` (`surface_hopping`, `n_states`, `initial_state`, plus eighth-continuation `n_trajectories`, `thermostat`, `friction_per_fs`). Deterministic FSSH ensembles <=8 and Langevin thermostat landed 2026-12-20; PCM SA-CASSCF gradients/NACs, state tracking and nuclear quantum sampling remain unimplemented/no hardware claim.
  - **C5.2 Console custom chemistry flows + decoder fail-closed coverage:** `lib/chemistry.ts` decoder now requires provenance for all chemistry solver kinds (`chemistry_nmr`, `periodic_pbc_dft`, `plane_wave_dft`, `embedding_offline`, `vibrational_analysis`, `chemistry_sqdrift`, `chemistry_aimd`, `chemistry_qpe`, `qec_chemistry`, etc.) and rejects `claimable=true` for every advisory/offline/classical kind including DMET, NMR, PBC, plane-wave and vibrational outputs. Chemistry Studio wires the previously unused fragment-index field into a bounded one-shot DMET embedding action with pre-dispatch integer validation and energy/full-FCI-delta display, and adds a GIAO-RHF NMR direct action with isotropic-shielding/not-a-shift labelling; browser component/lib tests cover valid flows, validation refusals and overclaim rejection. Plain PBC/plane-wave cell builder UI landed 2026-12-20 (see eighth continuation), with system-coupled direct-route run titles and Playwright a11y audit.
  - **C2.11 distributed matrix-free Lanczos diagonalization:** `worker.py` extends the versioned worker protocol with a `block_matvec_active_space` row-block operation (shared `slater_condon_rows` single source in `mitigation/sqd.py`) and `DistributedChemistryDiagonalizer`: partitions determinant rows across local subprocess workers or the optional HPC command adapter, dispatches distributed `H @ v` products, runs full-reorthogonalized Lanczos with residual validation (`<=1e-6` on partial Krylov budgets, exact span at `dim<=64` by default), and reports eigenvalues/residual/iterations/row-block transport diagnostics. Exposed through existing `/api/chemistry/worker-batch` (`distributed_lanczos=true`, exactly one base request; Go validation + bridge) and MCP `run_chemistry_worker_batch`. Tests verify N2 CASCI parity within 1e-8 Ha, exact full spectrum, HPC adapter path, absent-adapter fail-closed, block validation refusals and bridge dispatch. Genuine multi-node/cluster network transport and shared-filesystem scheduling remain external infrastructure (the HPC command adapter is the deployment boundary).

### Eighth continuation (2026-12-20): open-shell CCSD/caps, l=0..3 projectors, FSSH ensembles + Langevin, open-shell CASSCF, Console periodic builder

- **C2.6 open-shell DMET closure:** `dmet.py` adds a real generalized spin-orbital CCSD impurity solver (UHF-like spin-orbital reference with independent alpha/beta canonical rotations, PySCF `GCCSD`, lambda 1-/2-RDMs mapped back to the impurity spin-orbital basis, spin-resolved democratic Eq. (28) fragment energy, fail-closed convergence/energy/RDM consistency checks) for both single- and multi-fragment open-shell one-shot and self-consistent DMET. Raised bounded caps to <=20 spin orbitals and <=2048 determinants (previously 16/512); H2O+ full partition (735 determinants) reproduces full FCI to <1e-6 Ha when solved by FCI and CCSD within 0.2 mHa; OH/H3/H2+ CCSD tests cover one-shot, self-consistent and multi-fragment democratic energies; >20 spin orbitals (OH/6-31G, 22) and >2048 determinants (O2+, 5400) fail closed. PCM-coupled fragment self-consistency remains unimplemented/refused (see §9).
- **C2.7 higher-angular-momentum plane-wave nonlocal projectors:** `plane_wave.py` extends caller-supplied normalized Gaussian separable projectors to `angular_momentum` l=0..3 using complete normalized real solid-harmonic bases (1/3/5/7 components for s/p/d/f; exact Gaussian moment normalization; 4F polynomial Fourier transform with `(-i sigma^2)^l` phase), still capped at <=16 atomic projectors and explicit coefficient/width bounds. Tests verify orthonormality under the Gaussian metric, Hermiticity/positivity, envelope-theorem derivative, lattice-translation invariance, deterministic repeat, combined s+p+d+f cap saturation and `resource_constraint`, and fail-closed refusals for l>=4/malformed values. A curated elemental pseudopotential/materials database and l>=4 channels remain external/unimplemented.
- **C2.8 FSSH ensembles + Langevin thermostat:** `dynamics.py` adds `n_trajectories` (1..8) for gas-phase closed-shell SA-CASSCF FSSH: deterministic spawned trajectory seeds, aggregate population means/stds, final active-state counts, total accepted/frustrated hops, mean/max-abs energy drift and compact per-trajectory results, with one provenance bundle and explicit finite-ensemble limitations. Adds opt-in `thermostat="langevin"` and `friction_per_fs` (1e-4..10) using an exact Ornstein-Uhlenbeck velocity update with COM-drift removal for ground/excited AIMD and FSSH (including ensembles), while default NVE behavior is unchanged. Tests cover ground/excited/FSSH/ensemble thermostat determinism, provenance, explicit non-conservation limitation and fail-closed validation; FSSH single/trajectory/ensemble output labels distinguish thermostat mode. Exposed through `/api/chemistry/aimd` and MCP `run_chemistry_aimd` (`n_trajectories`, `thermostat`, `friction_per_fs`) within the 42 KB catalog budget.
- **C1.4 open-shell CASSCF candidate:** `active_space.py` `_casscf_candidate` now supports ROHF open-shell references (validated spin/electron parity, ncas<=6/norb<=30), reporting converged energy, active natural occupations (summing to active electrons), optimized active column indices and deterministic invariant hashes; OH/STO-3G CAS(3,3) is verified below ROHF with deterministic replay, and malformed parity refuses. Boys-localized candidate remains closed-shell-only fail-closed.
- **C5.2 Console PBC/plane-wave cell builder + system-coupled titles:** `ChemistryStudio.tsx` adds a `PBC & plane wave` tab with validated 3x3 cell vectors, k-point mesh, Gaussian-basis PBC DFT/HF driver/functional controls and plane-wave atom/cutoff/electron/spin/local-pseudopotential controls (`buildPbcDftProblem`, `buildPlaneWaveDftSpec`, `parsePeriodicCell`, `parseKpointMesh`, `parsePlaneWaveAtoms` in `lib/chemistry.ts`) with pre-dispatch fail-closed validation, result displays (including non-neutral total-energy refusal) and direct-route run titles coupled to the selected system/formula. Browser component/lib tests, Playwright a11y audit for the new tab, and bundle/ratchet checks cover the flows; visual-regression baselines and manual screen-reader sign-off remain external/operator.

### Still to do (do not overclaim)

- C0: structural contracts landed (skill/README/Console inventory sync, `/metrics`
  chemistry counters, tenant-directory artifact isolation/GC, API/MCP replay
  bundle verification and live bridge test). Remaining: independent human
  reproduction/operator review of release evidence (external).
- C1: optional CASPT2/NEVPT2/SHCI/TrimCI/DMRG/AFQMC adapters (absent packages
  fail closed, licence/SBOM review required); generic full-space ADAPT landed for
  closed-shell and open-shell sectors <=12 qubits (larger sectors remain
  fail-closed); Console direct-route flows landed for DMET embedding/NMR/
  active-space/3D orbital view/PBC & plane-wave cell builders with system-coupled
  run titles; Boys localized active-space candidate remains closed-shell-only
  (CASSCF supports RHF/ROHF).
- C2–C5 beyond the bounded slices above remain planned/partial only where marked
  external/operator/evidence below: PCM DMET (open-shell CCSD and raised
  20-spin-orbital/2048-determinant caps landed); caller-supplied l=0..3
  solid-harmonic plane-wave nonlocal projectors landed, while l>=4 projectors
  and a curated materials/pseudopotential database remain external data/blockers;
  gas-phase closed-shell SA-CASSCF FSSH with ensembles <=8 and Langevin
  thermostat landed (PCM/nonadiabatic excited-state gradients, state tracking
  and nuclear quantum sampling remain unimplemented/refused); bounded distributed
  matrix-free Lanczos diagonalization over the local/HPC-command worker protocol
  landed (true multi-node network transport remains external); optional absent
  packages; QEM/R2 live hardware gates (R2 remains 0.193 mHa open with no further
  live QPU spend); approved external datasets, tier-2 public benchmark
  publication, external deposit of signed bundles (operator/human stage; signed
  bundle build/verify landed), Studio visual-regression baselines/manual
  screen-reader sign-off (automated WCAG a11y landed for Studio including the
  PBC/plane-wave tab), and first-in-history N-01…N-06 independent evidence.
  No N-01…N-06 claim is made.

### Verification commands used

```bash
cd platform
.venv/bin/python -m pytest tests/test_chemistry_contract.py   tests/test_chemistry_replay.py tests/test_chemistry_challenger.py   tests/test_chemistry_active_space.py tests/test_chemistry_consistency.py   tests/test_chemistry_cost.py tests/test_chemistry_generic_paths.py \
  tests/test_chemistry_resource_estimator.py tests/test_chemistry_periodic.py \
  tests/test_chemistry_safety.py tests/test_chemistry_benchmark_registry.py \
  tests/test_chemistry_sqd.py -q
.venv/bin/python -m pytest bridge/test_experiments.py -q -k 'generic or excited or reaction or geometry or repeats or pes'
.venv/bin/python -m pytest tests/test_triage.py tests/test_mcp_catalog.py -q
cd core && go test ./pkg/chemistryproblem ./pkg/chemistryprotocol   ./pkg/experimentresult ./pkg/jobs ./pkg/agents ./pkg/api -run '...'
```

## 9. Policy/deferral records (2026-12-18 execution pass)

- **C3.7 second-modality policy (deferred, D-05):** live hardware remains **IBM-only**. Trapped-ion Quantinuum and neutral-atom providers stay unwired/fail-closed: `pytket-quantinuum` is intentionally not pinned to a suite-verified version, neutral-atom `pulser` is not wired, no credentials are provisioned, and no chemistry-specific cost/quota model or live QA suite exists. Reopen only after an operator signs a spend envelope, credentials are provisioned through the vault/lease rail, and the provider passes adapter/calibration/fidelity tests. No second-modality claim is made.
- **C3.5 R2 status (blocked without new spend):** the strict consecutive single-job `≤1.6 mHa` reproduction remains **0.193 mHa open**; the last recorded window left **19 s / 0.384519 RU** (see `wiki/roadmap.md` and `errors`/hardware readiness records). No additional live QPU/cloud spend occurred in this pass; offline QEM evidence is archived with `budget_spend: 0` and any future live attempt requires a pre-registered budget, quota check, and operator sign-off.
- **C5.9 optional Lean chemistry identity pack (descoped this pass):** no kernel-checked chemistry identity was added; Lean 4.34.1/4.36.0 rails are unchanged. Reopen trigger: a prioritized chemistry identity (e.g. Pauli/tapering or symmetry-sector preservation lemma) with a statement corpus, kernel acceptance tests, and an operator-approved scope. Statement-only corpora are never labeled proofs.
- **PCM DMET (fail-closed; open-shell CCSD/caps landed 2026-12-20):** DMET now solves closed-shell FCI/CCSD and open-shell exact spin-orbital FCI or generalized spin-orbital CCSD impurities up to 20 spin orbitals and 2048 determinants; PCM-coupled fragment self-consistency and larger caps are explicitly refused rather than approximated. Reopen PCM DMET only with a validated PCM embedding derivation and independent reference energies within the caps.
- **Plane-wave l>=4 projectors and curated materials database (external data blocker):** normalized Gaussian separable projectors for angular momentum l=0..3 (s/p/d/f real solid harmonics, explicit coefficient/width bounds and <=16 atomic projectors) are implemented; l>=4 angular channels and any elemental pseudopotential/materials table would require operator-approved licensed source data and independent convergence validation. Requests outside l=0..3 or the projector schema fail closed.
- **PCM/nonadiabatic excited-state gradients, state tracking, nuclear quantum sampling (fail-closed; ensembles/Langevin landed 2026-12-20):** PySCF lacks the required PCM-TDDFT/SA-CASSCF gradients/NACs; FSSH now supports deterministic gas-phase closed-shell ensembles <=8 and optional Langevin thermostat with ETF derivative couplings and canonical MO/CI gauge. PCM excited-state/nonadiabatic dynamics, nonadiabatic state tracking across crossings and nuclear quantum/SQD sampling remain refused/not claimed.
- **True multi-node cluster/network transport:** the distributed Lanczos path runs over local worker subprocesses or an operator-supplied HPC command adapter; scheduler integration, remote network/shared-filesystem transport and credentials remain external infrastructure. Absent adapter fails closed as `worker_unavailable`.
- **Console scope residuals:** Chemistry Studio DMET/NMR/active-space/3D orbital/PBC&plane-wave cell-builder flows, system-coupled run titles, decoder provenance/overclaim locks and automated WCAG 2.1 a11y for the Chemistry Studio/3D/PBC tabs landed; visual-regression baseline approval and manual screen-reader sign-off remain operator/external.
- **Optional external dependencies and datasets/evidence:** CASPT2/NEVPT2/SHCI/TrimCI/DMRG/AFQMC, TREXIO, qcelemental, QDK/Chemistry, upstream qiskit-sqd/ffsim/Qiskit Fermions and QC-AFQMC adapters are absent from the pinned environment and fail closed until licensed/SBOM-reviewed pins land; approved external datasets, tier-2 public benchmark publication, human deposit of signed bundles, N-01…N-06 independent evidence, D-05 second hardware modality, R2 strict `≤1.6 mHa` hardware closure (0.193 mHa open; no new QPU spend) and a Lean chemistry identity pack remain external/operator/deferred blockers.
- **2026-12-20 live audit correction (cross-reference):** a real-runtime audit of the live stack and an isolated production-mode stack at HEAD found that the chemistry rail's compute computations pass, but `POST /api/chemistry/protocol-check` and `POST /api/chemistry/mlip-screen` (and their MCP proxies) fail through the real bridge because their result envelopes lack `success`; `sqd_offline` returns `claimable=true` for chemical-accuracy simulations while the Console decoder rejects that overclaim and the publication verifier rejects a bundle the builder had just produced; and 25 chemistry routes are absent from served OpenAPI. These are tracked in the remediation plan as L-03/L-05/L-07 with evidence in [`live-functional-audit-2026-12-20`](../wiki/concepts/live-functional-audit-2026-12-20.md) and [`live-audit-remediation-plan-2026-12-20`](../wiki/concepts/live-audit-remediation-plan-2026-12-20.md). Existing external blockers in §9 above are unchanged; no QPU/cloud spend occurred.

## 2026-12-22 Chemistry Studio publication & QPE UX hardening

- Chemistry Studio renders the `/api/chemistry/qpe` resolution advisor (`resolution_mha`, `accuracy_bound_mha`, `min_n_eval_for_chemical_accuracy`, `meets_chemical_accuracy_resolution`) and shows `accuracy_warning` as a visible warning for bounded fixed `n_eval` runs instead of hiding it behind energy/phase output.
- Publication build/sign is pinned to the latest non-export run carrying `kubona.chemistry.provenance/v1`; selecting a QCSchema/FCIDUMP export projection no longer causes a `missing_provenance` build refusal. When no computational result exists the build is disabled with explicit remediation ("exports and projections are not publications").
- Export cards show the content SHA-256 and provide a content download action. Publication summary displays the derived RO-Crate profile, license, bundle SHA-256, signer kid, and ledger event id. Manuscript publication displays artifact SHA-256s beside downloads, RO-Crate export notices derive the profile from the response (`ro_crate_profile` / `@context`, 1.2), staged deposit manifests include an external-deposit verification checklist (creators/ORCID/license/access/upload type/related identifiers/DOI) while remaining staged-only, and the Publication panel has a local downloaded-artifact verifier that computes SHA-256 in the browser, matches the signed manifest entry, and calls detached-signature verification before reporting `Local artifact verified` (tampered/unlisted files are refused).
- Chemistry QPE remains simulator-only and non-claimable; no QPU or cloud spend is involved.

## 2026-12-23 QPE controls/preflight and chemistry envelope parity

- Chemistry Studio's QPE frontier controls now expose bounded `n_eval` (3–12), optional `target_accuracy_mha` (0.01–1000), `shots` (128–50000) and `seed` with client validation mirrored from the server contract (`lib/chemistry.ts::parseQpeControls`). **Check QPE resolution** sends `preflight:true` to the same `/api/chemistry/qpe` route; the backend returns only the certified Gershgorin phase-window resolution/accuracy estimate, minimum required `n_eval`, and warning (no circuit execution, no energy estimate, `claimable=false`, `evidence_class=qpe_preflight_resolution_estimate`). An explicit under-resolved `n_eval` for a target is warned in preflight and disabled locally (with one-click recommended `n_eval`), while the server still refuses an under-resolved execution request (`preflight` must be false). The default fixed `n_eval=8` warning path remains visible.
- Remaining chemistry routes (`export`, `protocol-check`, `admet`) now include the canonical result-envelope fields (`ok` where applicable, `result_version=experiment-result-v1`, `measured=false`, `hardware=false`, `claimable=false`, `evidence_class`, `limitations`, and `schema_version` for ADMET) alongside existing legacy keys; refusals are left unaltered.
- The guided experiment kind catalog (`/api/experiments/kinds`) now publishes a JSON Schema 2020-12 `result_schema` per kind (core envelope consts, reviewed field types for every expected result field including arrays/objects/numbers/booleans — e.g. `finite_size` is an array, `thermodynamic_limit` an object, `optimized_bond_distance` a number, BioAlign `limitations` an array — `additionalProperties:true`, evidence class) alongside the existing request schema/examples; job-boundary validation remains the shared `experimentresult` decoder.
