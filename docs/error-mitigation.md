# Zero-noise extrapolation (ZNE): axis and claim gates

This page describes the **current** ZNE behaviour in the bridge and the peer-review
harness. It is an operator/developer reference, not a results log. For the 2026-11-25
hardware finding and its evidence, see
[`wiki/concepts/hardware-validation-r2-2026-11-25.md`](../wiki/concepts/hardware-validation-r2-2026-11-25.md).

## What a ZNE run does

1. The base ansatz is transpiled and measured once per Pauli term at scale 1.
2. For each requested scale `> 1`, the bridge folds gates with barrier-protected
   **local all-gate** folding (`_fold_local_all`). Both single-qubit and two-qubit
   gates participate. Global all-gate folding (`_fold_unitary`) remains available only
   as an explicit legacy helper and must never be mixed with local folding in one fit.
3. Each folded circuit records its measured axis metadata:
   `requested`, `actual_total_ratio`, `logical_1q`, `logical_2q`, `total_gates`, and
   `weighted_error_scale` (calibration-weighted, including readout).
4. The fit runs on the measured axis. The result reports the point, interval, model
   spread, `chi2_reduced`, dof, lack-of-fit p-value, per-term diagnostics, and the
   raw-minus-ZNE difference CI.

## Hard invariants

- **One mechanism per fit.** A local fit may not contain a globally folded circuit.
- **Strictly increasing total gates.** Scales that round to the same total-gate ratio,
  or that produce a non-increasing ratio, are refused **before dispatch**. Choose a
  scale set that is representable on the circuit (small circuits cannot realize every
  fractional scale).
- **Measured x, not nominal x.** The fit uses `actual_total_ratio`; the nominal
  requested scale is provenance only.
- **Archive enough to replay.** `counts_by_scale` retains every per-scale, per-term
  histogram. The supplement stages it as `<job>_by_scale.json` (or `.json.gz` above the
  gzip threshold) with a SHA-256 manifest entry.
- **No silent claimability.** A ZNE value is an extrapolation: `measured:false`,
  `claimable:false`, and `chemical_accuracy:false` unless every gate below passes.

## Result fields

| Field | Meaning |
|---|---|
| `fold_axis` | Per-scale `requested`, `actual_total_ratio`, 1Q/2Q/total gates, `weighted_error_scale` |
| `axis_valid` | Strictly increasing measured axis and one folding mechanism |
| `model_points` / `model_spread_ha` | Alternative estimator points and their spread |
| `chi2_reduced` / `lack_of_fit_p` | Fit adequacy; `chi2_red > 1.5` fails the adequacy gate |
| `model_adequate` | `axis_valid`, `chi2_red ≤ 1.5`, and model spread within the interval |
| `baseline_energy` / `baseline_uncertainty` | Scale-1 baseline from the same batch |
| `difference_ha` / `difference_ci95_ha` | Raw/ZNE difference and its 95% interval |
| `difference_significant` | `abs(difference) > difference_ci95_ha` |
| `per_term` / `per_term_energy` | Per-term ZNE diagnostic (identity term constant) |
| `counts_by_scale` | Per-scale, per-term histograms (supplement artifact) |

## Peer-review gates (G6)

The harness records these checks and fails closed rather than reporting a chemical-accuracy
result:

- `pillar1_h2_vqe_hw_zne_axis_valid` — measured axis is monotonic and single-mechanism.
- `pillar1_h2_vqe_hw_zne_model_adequate` — `chi2_red ≤ 1.5` and model spread within the interval.
- `pillar1_h2_vqe_hw_zne_difference_ci` — the raw/ZNE difference CI excludes zero.
- `pillar1_h2_vqe_hw_zne_chemical_accuracy` — `|Δ_ZNE| ≤ 1.6 mHa`.

The legacy `pillar1_h2_vqe_hw_zne_kandala2019` check (ZNE better than raw) remains, but it is
not sufficient on its own.

## Offline verification

The simulator rail exercises the same result shape without QPU spend:

```bash
python3 scripts/run_peer_reviewed_experiment.py \
  --mode simulator --tfim-zne \
  --report-out /tmp/simulator_zne.json
```

Inspect `fold_axis`, `axis_valid`, `model_adequate`, `difference_ci95_mha`, and
`difference_significant` before scheduling hardware. A hardware run additionally requires
a fresh calibration, a valid layout (`layout_quality.suspicious == false`), and a spend
mandate that covers the full folded batch.

## Hardware status

The corrected all-gate axis was exercised on hardware on 2026-11-26: three 5-scale,
8192-shot jobs on `ibm_kingston` (layout `[149, 150]`) and `ibm_fez` (layout
`[142, 143]`) consumed **3.799795 RU** and left 6.200205 RU. R2 was **not achieved**
by ZNE: points were 7.365, 0.483, and 5.595 mHa; every run failed model adequacy or
the paired difference CI. Four same-batch **QWC + live 4×4 readout + `Z2` + ODR CDR**
jobs then consumed the remaining budget and left **0.384519 RU / 19 s**. CDR solved
model adequacy and raw separation on all four runs (`χ²_red = 0.426–1.232`,
`6.4–12.8σ`), with `C1` and `C3` at 40/40; strict consecutive single-job `≤ 1.6 mHa`
reproduction remains `0.193 mHa` open (`C4 = −1.793 ± 3.086 mHa`).

**2026-12-14 hardware readiness update (`$0.00` spend):** Frontier QEM strategies (`CDR`, `VNCDR`, `VD`, `EV`, `M3`, `CVAR`, `AUTO`) are now unlocked across PES, Spin-Chain, and QAOA hardware rails in addition to VQE; `QuantumDispatch` and `HardwareLaunchPanel` wire `mitigation` and `enforce_power_gate` end-to-end; SPL `PEC_OVERHEAD_EXCEEDED` preserves NoiseLearner usage and job IDs; and `platform/tests/test_ibm_heron_fakemarrakesh_e2e.py` verifies the full Runtime v2 rail against 156-qubit `FakeMarrakesh` in CI. See [`docs/ibm-hardware-readiness.md`](ibm-hardware-readiness.md).

> ⚑ Correction (2026-11-26 raw-count audit): the post-run audit confirmed that
> (1) `_fold_local_all` tail-slicing caused `logical_2q` to jump `2 → 4` at `s = 1.5`
> (`1.40×` total) and stay `4` at `s = 2.0`, creating a `+5.8–7.0 mHa` kink that
> inflated `χ²_red`; (2) raw `⟨IZ⟩`/`⟨ZI⟩` expectations were `+0.93..+0.96`
> (weighted term energy `c_IZ ⟨IZ⟩ ≈ −0.38 Ha`); (3) the `F1`/`F2` `5.112 mHa` ZNE
> spread (`0.74σ`) and `4.362 mHa` raw spread (`0.89σ`) were shot-noise-consistent,
> while the 8192-shot scale-1 baselines agreed to `0.665 mHa` (`0.20σ`); and
> (4) `baseline_energy` already included diagonal TREX readout mitigation (`~11 mHa`
> below true unmitigated raw). `_fold_local_all` now folds 1Q/2Q proportionally with
> a duplicate-2Q/divergence guard, ZNE receipts separate unmitigated raw vs.
> TREX-mitigated baselines, and the next hardware spend is a same-batch ODR CDR +
> live 4×4 readout calibration + `Z2` symmetry verification pilot with QWC grouping
> and per-PUB shot allocation under the same G6 gates.

### Phase-6 CDR pilot & c-optimal reproduction (2026-11-26, `ibm_fez`)

Four governed same-batch CDR jobs ran on `ibm_fez` (layout `[142, 143]`, `$0.00` Open
Plan; **`0.384519 RU / 19 s` remain**):

- **Baseline CDR (`44806e0f`, `83 s / 1.375 RU` each):**
  - **C1 (`dc42qqanj2vs73dj9vv0`) — 40/40 PASS (6/6 G6):** `raw +17.789` → `RO +7.422` → `Z2 sym +3.960` → **`CDR −0.195 ± 5.981 mHa`** (`χ²_red = 1.147`, `p = 0.322`, diff vs raw `−17.983 ± 5.487 mHa`, `6.4σ`).
  - **C2 (`dc42sleq4uuc73a7vo1g`) — 38/40 (5/6 G6):** `raw +15.073` → `RO +4.224` → `Z2 sym +1.315` → **`CDR −5.554 ± 5.660 mHa`** (`χ²_red = 0.426`, `p = 0.935`, diff vs raw `−20.627 ± 5.144 mHa`, `7.9σ`).
- **C-optimal + statevector Neyman CDR (`61a56d8e`, `92 s / 1.533 RU` each, `fit_se` halved to `1.23–1.41 mHa`):**
  - **C3 (`dc43a05hdvas73bott6g`) — 40/40 PASS (6/6 G6):** `raw +16.305` → `RO +6.999` → `Z2 sym +3.843` → **`CDR −1.182 ± 3.381 mHa`** (`χ²_red = 1.232`, `p = 0.264`, diff vs raw `−17.487 ± 2.836 mHa`, `12.1σ`).
  - **C4 (`dc43bi6q4uuc73a80r50`) — 38/40 (5/6 G6; `0.193 mHa` over `1.6`):** `raw +14.475` → `RO +5.655` → `Z2 sym +1.722` → **`CDR −1.793 ± 3.086 mHa`** (`χ²_red = 0.828`, `p = 0.602`, diff vs raw `−16.267 ± 2.498 mHa`, `12.8σ`).
- **Verdict:** All 4 runs passed model adequacy (`χ²_red = 0.43–1.23`), readout
  conditioning (`cond = 1.027–1.035`), and strong paired raw separation (`6.4–12.8σ`)
  with zero inter-run heterogeneity (`Cochran Q = 2.09`, `df = 3`). `C1` and `C3`
  passed all 40/40 checks, and `C3+C4` agree to `0.610 mHa` (`0.26σ`) with pooled
  `|Δ| = 1.515 ± 2.280 mHa`, while strict consecutive single-job `≤ 1.6 mHa` reproduction
  remains open by `0.193 mHa` (4-run pooled offset `−1.869 ± 1.994 mHa` below FCI).
  Post-run `opt_level=3` inspection localized that offset to `cz=2 → 1` collapse on
  two upper-span training circuits and `sx=11 → 4` simplification; `lock_cdr_native_slots`
  plus a fail-closed 2Q transpilation parity guard enforced identical native `(cz, sx)`
  slots across target and training circuits, and was superseded on 2026-11-26 by
  **Compile-Once ISA Virtual-`RZ` CDR** below (zero gate bloat, exact 4-way parity).

## Frontier Quantum Error Mitigation Suite (2026-11-26 upgrade)

Following the forensic autopsy of the `C1`–`C4` raw hardware bitstrings (which proved
`99.6%` of post-`Z2` residual bias came from the dead Layer 1 of `layers=2` HEA
injecting excess `|11⟩` through Layer 2 `CX(0,1)`, compounded by `opt_level=2`
idle-slot leakage and `±1.65 mHa` shot-power ceilings), Kubona's mitigation package
(`platform/kubona/mitigation/`) was upgraded across every problem regime:

| Method | Module | Regime & Mechanism |
|---|---|---|
| **Givens 1-CZ + Parity/`Z2` Tapering + LUCJ** | `ansatz.py` | 1-CZ / 4-SX / depth-7 symmetry-preserving H₂ ansatz, `ParityMapper` + `Z2Symmetries` qubit reduction, and particle-conserving LUCJ for heavy-hex SQD. |
| **Compile-Once ISA Virtual-`RZ` CDR, Per-Group CDR & `vnCDR`** | `cdr.py` | Compiles the target circuit once to Heron `{cz, sx, x, rz}` and varies only 0-ns virtual `RZ` angles (100% 4-way parity, zero depth bloat), enforces CPTP contractive slope (`a ≤ 1.0`), supports orthogonal per-QWC-group fits (`cdr_mode="per_group"`), and multi-scale `vnCDR`. ISA-locked CDR batches are submitted with `already_transpiled=True` so the provider cannot re-transpile the frozen template. |
| **Transversal Virtual Distillation (`VD`) + `M3`** | `virtual_distillation.py` | General `N`-qubit ancilla-free `2n`-qubit `B^(2) = CH(b,a)CX(a,b)` (1-CX `qelib1.inc` decomposition) with same-batch `M3` readout mitigation and fail-closed purity floor (`min_purity = 0.40`). Suppresses deep-circuit non-unital error by `> 8×`. |
| **Echo Verification (`EV`) + `M3`** | `echo_verification.py` | `n+1`-qubit Loschmidt echo purification (`U -> ctrl-P -> U†`) with same-batch `M3` readout mitigation and fail-closed echo fidelity floor (`0.05`). |
| **Matrix-Free `M3` Readout + `CVaR` QAOA** | `readout_m3.py` | `O(1)` balanced 2-circuit (or `n+1` independent) scalable readout mitigation for `n = 1..32` qubits wired into QAOA (`live_readout_cal=True`, `cvar_alpha`), `VD`, `EV`, and CDR for 5–10 qubits. The CDR path uses the full 2^n assignment matrix at n≤4, M3 at 5–10, and states the vendor diagonal-TREX fallback above 10. |
| **IBM Runtime `NoiseLearnerV3` SPL `PEA` & `PEC`** | `spl_noise.py` | Open-Plan Job-Mode (`mode=backend`, never `Session`) Sparse Pauli-Lindblad noise learning + client-side `Estimator` `PEA`/`PEC` with fail-closed `PEC_OVERHEAD_EXCEEDED` guard before Estimator dispatch. |
| **`SQD` (S-CORE), `QSE`, & `1-RDM`/`2-RDM` Purification** | `sqd.py`, `qse.py`, `rdm_purification.py` | Self-consistent configuration recovery (`S-CORE`) + exact Slater-Condon diagonalization, deduplicated QWC Quantum Subspace Expansion, McWeeny `3D² − 2D³` 1-RDM purification, and alternating D/Q-condition N-representable 2-RDM projection. |
| **Pre-Dispatch Statistical Power Gate & Advisor** | `power_gate.py` | Predicts `SE`, bias ceiling, `P(2× consecutive pass)`, and RU cost before dispatch; `mitigation="AUTO"` routes shallow 1-CZ H₂ to `Givens + ISA-RZ CDR`, deep low-`n` circuits to `VD + M3`, large chemistry (`n ≥ 8`) to `LUCJ + SQD`, and QAOA to `M3 + CVaR`. |

**Offline Heron non-unital stress benchmark (2026-11-26, `$0.00` QPU spend):**
- **Givens 1-CZ + live 4×4 readout + `Z2` + Compile-Once ISA-RZ CDR** (`depth=7, 1 CZ, 4 SX`):
  cleared chemical accuracy (`≤ 1.6 mHa`) with `model_adequate` and `difference_significant`
  on **18/20 (90%)** independent realistic Heron non-unital (`T1/T2 + 2Q depol + 0.8%/1.5%`
  asymmetric readout) seeds (`mean |Δ| = 0.818 mHa` vs `14.294 mHa` raw — **17.5×** reduction).
- **Deep 13-CX noisy Heron circuit + Transversal `VD + M3`**: crushed `+38.6 mHa` raw
  non-unital error down to **`+3.33 mHa`** (**11.6×** reduction).
- Universal QWC Pauli grouping (dropping `II...I`) is now enabled across raw VQE, VQE-loop,
  ZNE, hardware PES, and spin-chain hardware paths.
- Hardware dispatch for the next Open Plan cycle is pre-registered as follows
  (`0.384519 RU / 19 s` was the 2026-11-29 balance; the 2026-12-14 zero-spend
  status probe confirmed `15 s / 0.326929 RU` remaining, and **no further QPU
  spend** is authorized):
  `scripts/run_peer_reviewed_experiment.py --mode hardware --mitigation cdr --ansatz givens --target-shots 131072,98304 --shots 8192`.
