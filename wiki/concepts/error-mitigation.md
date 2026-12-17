---
type: concept
name: Quantum Error Mitigation
date: 2026-08-16
updated: 2026-12-17
tags: [error-mitigation, noise]
sources: [source-architecture-paper, source-gap-analysis-plan]
status: adopted
---

# Quantum Error Mitigation (QEM)

Software techniques to extract accurate signals from NISQ noise without full error
correction (source-architecture-paper). Delivered via [[mitiq]] as a compiler-level wrapper.

| Technique | Mechanism | Operational cost |
|---|---|---|
| **ZNE** | Unitary folding amplifies noise; measure at scaled noise levels; extrapolate to zero-noise (e.g. Richardson) | Multiple depth multipliers → more QPU time + extrapolation variance |
| **PEC** | Express ideal unitary as quasi-probability combo of known noisy ops; sample + classically re-weight | Exponentially more shots for statistical precision |
| **CDR** | Train a regression on near-Clifford (classically simulable) circuits mapping noisy→exact output; apply to non-Clifford cases | Upfront classical simulation + training |

## Kubona angle

Mitigation choice is a **per-backend optimization problem**, not a default — which is why the
[[karpathy-autoresearch]] engine runs a mitigation-strategy harness
(mutable = ZNE fold factors / PEC budget / CDR set size; metric = distance from a
classically-computable noiseless reference). ZNE ships first (Phase 1) as the best
value-to-effort ratio. Budget overruns from mitigation shot amplification are caught by
[[cost-governance]].

## Re-fittable records (built 2026-10-11)

`ZNEResult` archives per-scale values with shots + seed provenance, and
`refit()` re-estimates from the *same* shots under Richardson / linear /
exponential — no new execution. Estimator spread is reported, not hidden;
unknown extrapolators refuse, and exponential refuses signed data (log-fit
needs positive values) rather than inventing a number. Same shots,
multiple estimators, zero new spend.

## Deferred with reason: syndrome pipelines

Syndrome archiving (records, decoders, postprocessing estimators) waits for
a real QEC run to consume it — building the pipeline with no producer
would be speculative scaffolding. The re-fit discipline above is the
down payment: when syndromes arrive, they land in records shaped like this.

## Assessed, operator-gated: commercial suppression wrapper (2026-10-11)

Vendor suppression API studied (docs): `execute`/`iterate` over abstract
circuits with QASM input, `validate` compatibility checks, Qiskit-Function
path on Premium/Flex plans. Integration verdict:

- **Conflict rule (binding):** the wrapper does its own transpilation —
  never pre-transpile before it, and never stack it with ZNE on the same
  run without measuring the interaction. Double compilation and double
  suppression are both silent budget burns.
- **Gated on:** vendor account + API key (vault-leased, M2M-style — never
  interactive), IBM Premium/Flex entitlement, third-party client dep
  approval. Nothing in the API is exercisable credential-free (even
  `validate` needs an account), so no code ships until the credentials
  exist — a stub would be untestable theater.

## Hardware ZNE status (2026-11-10, prototype register)

- **No silent ZNE claimability (`A-03`):** `docs/production-audit-2026-11-09.md`
  enforces that extrapolated ZNE estimates are always marked `measured:false`,
  `claimable:false`, and `chemical_accuracy:false` even when the Richardson fit
  lands within 1.6 mHa of the PySCF anchor.
- **No ambiguous loop + mitigation requests (`A-15`):** `HardwareLaunchPanel.tsx`
  exposes explicit VQE ZNE controls, and both Go admission (`hardware_experiment.go`)
  and Console UI explicitly refuse requesting closed-loop optimization and ZNE
  mitigation simultaneously.
- **Live IBM hardware ZNE & batched PES:** A governed ZNE VQE run executed on
  IBM `ibm_fez` (`5f0064eb`, Open Plan `$0.00`, `docs/live-qpu-2026-11-09.md`).
  `hardware_pes` (one QPU batch across source PES points with optional per-point
  ZNE and per-point FCI comparisons) is implemented and covered in Go/Console
  tests, awaiting its first live QPU run.

## R2 axis audit and fail-closed ZNE (2026-11-25, prototype register)

The Phase-4B hardware result tightened the H₂ ZNE interval from ±38 to ±11 mHa but still
missed chemical accuracy (2.743 mHa) and did not separate from raw. The offline audit
found the cause was the **x-axis**, not the asymptote: odd integer scales used global
all-gate folding while even/fractional scales used local 2Q-only folding, so the nominal
`[1,2,3,4]` mapped to total-gate ratios `[1.0,1.2,3.0,1.6]`. Full evidence and the
difference-CI/shot-floor tables are on [[hardware-validation-r2-2026-11-25]].

Since `a2640825` the prototype uses one barrier-protected **all-gate local** folding
mechanism, records the measured total-gate and calibration-weighted error scale per
circuit, refuses a non-increasing/duplicate axis before dispatch, retains per-scale
histograms, and reports model spread, lack-of-fit, and the raw-minus-ZNE difference CI.
G6 fails closed on an invalid axis, inadequate model, overlapping difference CI, or
`|Δ| > 1.6 mHa`.

The corrected axis was exercised on hardware on 2026-11-26 (three 5-scale, 8192-shot
jobs on `ibm_kingston` and `ibm_fez`). The axis was valid in every run, but ZNE is
still not achieved: points were 7.365, 0.483, and 5.595 mHa; every run failed model
adequacy (χ²_red 1.53–4.81) or the paired difference CI. Two identical `ibm_fez` runs
on the same calibration differed by **5.112 mHa**. The fixed-asymptote model is the
blocker: the non-identity expectations do not decay to zero (non-unital noise), and a
free asymptote is unidentifiable over this noise range. More ZNE shots cannot fix it;
the residual floor is ~2.5 mHa per scale.

## Phase-6 CDR and the Frontier QEM suite (2026-11-26/28)

Four same-batch **QWC + live 4×4 asymmetric readout + Bonet-Monroig `Z2` + ODR CDR**
jobs ran on `ibm_fez` (`C1`–`C4`) and consumed the remaining budget, leaving
**0.384519 RU / 19 s**:

| Run | CDR signed Δ (mHa) | 95% CI | χ²_red (p) | Diff vs raw | G6 |
|---|---:|---:|---:|---:|---|
| C1 | **−0.195** | ±5.981 | 1.147 (0.322) | 6.4σ | 6/6, 40/40 |
| C2 | **−5.554** | ±5.660 | 0.426 (0.935) | 7.9σ | 5/6, 38/40 |
| C3 | **−1.182** | ±3.381 | 1.232 (0.264) | 12.1σ | 6/6, 40/40 |
| C4 | **−1.793** | ±3.086 | 0.828 (0.602) | 12.8σ | 5/6, 38/40 |

`C3+C4` pool to **`|Δ| = 1.515 ± 2.280 mHa`**, `C3`/`C4` agree to `0.610 mHa`
(`0.26σ`), and all four runs show zero inter-run heterogeneity (`Cochran Q = 2.09`,
`df = 3`). **Estimator adequacy, raw separation, and run-to-run consistency are
solved and reproduced 4/4 times.** Strict consecutive single-job `≤ 1.6 mHa`
reproduction remains **0.193 mHa** open (`C4`).

The Frontier QEM suite landed in `4313fc66` (`platform/kubona/mitigation/`): 1-CZ
Givens + `ParityMapper`/`Z2Symmetries` tapering + LUCJ; Compile-Once ISA Virtual-`RZ`
CDR with CPTP contractive slope, `per_group`, and `vnCDR`; general `N`-qubit
Transversal `VD + M3`; `EV + M3`; matrix-free `M3` + `CVaR` QAOA; `NoiseLearnerV3`
SPL `PEA`/`PEC`; `SQD` (S-CORE), `QSE`, and McWeeny 1-RDM/2-RDM purification;
universal QWC; and the Pre-Dispatch Power Gate with `mitigation="AUTO"`. Offline
20-seed realistic Heron non-unital stress: Givens + ISA-RZ CDR cleared single-job
chemical accuracy on **18/20 (90%)** seeds (`mean |Δ| = 0.818 mHa` vs `14.294 mHa`
raw), and `VD + M3` suppressed deep 13-CX error **11.6×** (`+38.6 → +3.33 mHa`).

**Current claim state (updated 2026-12-17):** R2 is not achieved; strict
consecutive single-job `≤ 1.6 mHa` reproduction remains **0.193 mHa** open. The
2026-12-14 zero-spend live status probe confirmed **15 s / 0.326929 RU** remaining
(the `0.384519 RU / 19 s` figure above is the 2026-11-29 historical balance), and
no further QPU spend is authorized. The 2026-12-14 IBM Heron readiness program
(`IBM-01`–`IBM-20`) added Frontier QEM hardware-rail wiring, `qec_hardware`,
zero-spend status/preflight, and the 6-test `FakeMarrakesh` CI suite; see
[[ibm-heron-hardware-readiness-2026-12-14]] and `docs/error-mitigation.md`. The pre-registered next-cycle command is
`scripts/run_peer_reviewed_experiment.py --mode hardware --mitigation cdr --ansatz givens --target-shots 131072,98304 --shots 8192`.
Full evidence: [[hardware-validation-r2-2026-11-25]] and
[`docs/error-mitigation.md`](../../docs/error-mitigation.md).

Related: [[mitiq]] · [[barren-plateau]] · [[circuit-cutting]] · [[nisq-and-hybrid-orchestration]] · [[hardware-validation-r2-2026-11-25]]