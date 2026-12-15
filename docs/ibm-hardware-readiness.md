# IBM Quantum Heron Hardware Readiness

This document describes the **current** IBM Quantum Heron (`ibm_fez`, `ibm_marrakesh`, `ibm_kingston`) hardware execution, governance, error-mitigation, and pre-flight architecture shipped across Python (`qiskit 2.6.2`, `qiskit-ibm-runtime 0.52.1`), Go (`kubonad`), and the Next.js Observatory Console.

For the 2026-11-25/26 empirical R2 hardware runs (ZNE axis audit and same-batch CDR runs `C1`–`C4`), see [`wiki/concepts/hardware-validation-r2-2026-11-25.md`](../wiki/concepts/hardware-validation-r2-2026-11-25.md) and [`wiki/concepts/ibm-heron-hardware-readiness-2026-12-14.md`](../wiki/concepts/ibm-heron-hardware-readiness-2026-12-14.md).

## Zero-spend pre-flight & live fleet inspection (`$0.00`)

Before authorizing any QPU spend, operators and agents can inspect live IBM Quantum posture and transpile candidate circuits at zero cost:

| Endpoint | Auth | Behaviour |
|---|---|---|
| `GET /api/quantum/ibm/status` | Public read | Queries `QiskitProvider.account_status()` via the bridge: reports `credential_state` (`live_verified` / `credentialless` / `error`), matched `plan` (`open` / `payg` / `flex` / `standard`), `is_free_plan`, `per_second_usd`, live `service.usage()` (`usage_consumed_seconds`, `usage_limit_seconds`, `usage_remaining_seconds`), and operational 156-qubit Heron backends sorted by queue depth (`pending_jobs`). |
| `POST /api/experiments/hardware/preflight` | Session-scoped | Transpiles either direct `qasm` or a completed `source_job_id` circuit against the target backend with `submit_batch(..., dry_run=True)`: returns `isa_two_qubit_gates`, `isa_depth`, `physical_layout`, `estimated_seconds`, `estimated_usd`, and `actual_usd: 0.0` without creating any vendor job. |
| `POST /api/fleet/calibration/refresh` | Operator / session | Fetches live backend calibration properties and hot-reloads the in-memory Go fidelity contract via `fidelity.UpdateContractDevice(profile)` (guarded by `sync.RWMutex`), immediately updating `StaleCalibrations` and admission checks without restarting `kubonad`. |

## Qiskit Runtime v2 safety & billing invariants

Implemented in `platform/kubona/providers/qiskit_provider.py` and `platform/kubona/mitigation/spl_noise.py`:

- **Register-agnostic PUB count extraction (`_extract_pub_counts`):** Supports `.meas`, OpenQASM 2 `creg c[n]`, multi-register QEC syndrome+data layouts via `pub_result.join_data()`, or any custom BitArray field — eliminating post-billing `AttributeError` failures on non-`meas` circuits.
- **Active-instance plan matching & PAYG billing fallback:** `_detect_plan(service)` matches `service.active_instance()` / `KUBONA_IBM_QISKIT_INSTANCE` against `service.instances()` on both single-circuit and `submit_batch` paths. When a paid plan (`payg`, `flex`, `standard`) is active while the static rate card defaults to Open Plan, `_actual_usd()` falls back to the reviewed IBM Pay-As-You-Go list rate (`$1.60/s`) rather than logging `$0.00`.
- **Pre-spend quota guard & execution time cap:** `submit_batch` sets `opts.max_execution_time` (`KUBONA_IBM_MAX_EXECUTION_SECONDS`, clamped `[1, 10800]`, default `600 s`) and calls free `service.usage()` before dispatch, failing closed with `IBM_QUOTA_EXCEEDED` when remaining quota is below estimated job duration.
- **Job Mode default & paid-only Session guard:** Open Plan and free instances strictly use Job Mode (`use_session=True` fails closed before submission). On paid plans, `use_session=True` opens a bounded `Session` and closes it unconditionally in `finally`.
- **SPL NoiseLearner usage preservation:** When `PEC` aborts with `PEC_OVERHEAD_EXCEEDED`, `run_estimator_spl_mitigation` and `_run_vqe_hardware_spl` preserve `noise_learner_job_id`, `hardware_job_id`, `usage_seconds`, and `actual_usd` so spent NoiseLearner runtime is settled accurately in the ledger.

## Governed Go execution rail & workloads

Implemented in `platform/core/pkg/jobs/jobs.go`, `platform/core/pkg/jobs/hardware_experiment.go`, and `platform/core/pkg/api/experiments.go`:

- **Non-blocking deferred hardware dispatch:** When a bridge hardware submission returns `deferred: true` with `hardware_job_id`, `Runner` pins `VendorRef`, persists `JOB_STATUS_RUNNING`, releases the worker goroutine immediately, and tracks settlement asynchronously in `pollDeferredHardwareJob` with `15 s → 60 s` exponential backoff.
- **Governed QEC hardware rail (`qec_hardware`):** `POST /api/experiments/qec/hardware/prepare` and `POST /api/experiments/qec/hardware` compile/execute syndrome-extraction circuits on Heron backends via `run_qec_hardware`, returning empirical logical error rate, exact 95% Wilson CI, and `calibration_snapshot_id`.
- **Unlocked molecules & Frontier QEM matrix:** `hardware_experiment` accepts `N2`, custom PySCF molecules, and full-space ADAPT-VQE results (requiring non-empty `molecule`, `pauli_coefficients`, and unitary `ansatz_qasm` without `reset`). Frontier QEM validation covers:
  - `hardware_experiment` (VQE): `NONE`, `AUTO`, `CDR`, `VNCDR`, `VD`, `EV`, `M3`, `SQD`, `QSE`, `PEA`, `PEC`, `ZNE`.
  - `hardware_pes` & `spin_chain_hardware`: `NONE`, `AUTO`, `CDR`, `VNCDR`, `VD`, `EV`, `M3`, `ZNE`.
  - `qaoa_hardware`: `NONE`, `AUTO`, `M3`, `CVAR`, `ZNE`.
- **Run-allowance & deterministic seed parity:** All hardware launch routes (`vqe`, `pes`, `spin-chain`, `qaoa`, `qec`) accept either a signed `mandate_ref` or a governed `run_allowance_id`. Omitted `seed` derives a deterministic positive 31-bit seed from `sha256(session_id + ":" + source_job_id)`.
- **OpenBao credential posture:** `/api/quantum/backends` recognizes both direct `KUBONA_IBM_QISKIT_TOKEN` and OpenBao-brokered `KUBONA_OPENBAO_ADDR` (`credential_state: "openbao_brokered"`), keeping `live_verified: false` until a live status probe confirms connectivity.

## Observatory Console cockpit

- **`HardwareLaunchPanel` (`Experiment & Discovery Lab`):** Displays the live IBM Quantum status strip (plan badge, remaining quota badge, clickable 156-qubit Heron backend pills with live queue depths, `$0` **Refresh cal** button), **ISA Preflight ($0)** button, per-workload filtered Frontier QEM selector, 1-click **Heron Frontier Preset (AUTO + QWC + Live Cal)**, in-flight **Cancel & reconcile**, and **Empirical Deposit Readiness** badges (`Hardware ID pinned`, `Cal snapshot attached`, `Uncertainty CI recorded`) on completed hardware jobs.
- **`QuantumDispatch` (`Hardware QPU`):** Wires `mitigation` (`AUTO`, `NONE`, `CDR`, `VNCDR`, `VD`, `EV`, `M3`, `ZNE`) and `enforce_power_gate` into dry-run Estimate, Dispatch, quote staleness fingerprint, and Go `/api/quantum/jobs` strict validation.
- **`QecDiscoveryStudio` (`Pre-Flight` tab):** Provides the governed **Governed Heron QEC Hardware Launch** card (`ISA Preflight ($0)`, `Prepare QEC binding`, `Sign & Launch QEC Hardware`).

## Zero-spend hardware-in-the-loop CI verification

`platform/tests/test_ibm_heron_fakemarrakesh_e2e.py` executes 6 E2E tests directly against Qiskit's real 156-qubit `FakeMarrakesh()` heavy-hex backend at `$0.00` live QPU spend:

```bash
uv run --directory platform/bridge pytest ../tests/test_ibm_heron_fakemarrakesh_e2e.py -vv
```

The suite verifies non-`meas` & multi-register `SamplerV2` BitArray extraction, multi-instance PAYG vs. Open Plan billing, `IBM_QUOTA_EXCEEDED` refusal + `dry_run=True` + Open Plan `Session` refusal, `run_qec_hardware` Wilson CI on `FakeMarrakesh`, SPL `PEC_OVERHEAD_EXCEEDED` NoiseLearner usage preservation, and deferred submit → async `poll_hardware_job` count merging.

## Recorded IBM QPU spend & quota ledger (through 2026-12-14)

All recorded live IBM Quantum jobs in this repository executed on the **IBM Open Plan (`pricing_type=free`, `$0.00` actual vendor dollars)**; no live QPU jobs have been dispatched since 2026-11-26:

| Date | Backends | Workload / Job IDs | Usage / Quota | Actual Vendor USD | Outcome / Notes |
|---|---|---|---|---:|---|
| 2026-10-28 | `ibm_marrakesh` | Bell validation (`dbgva40te5oc738j0ui0`, 2 s) + readout-anomaly replay (`dbh4sspq260s73buh8o0`, 3 s) | `13 s` total | `$0.00` *(Open Plan)* | Earlier `$3.20` ledger entry was a pre-plan-detection list-price estimate (2 s × `$1.60/s`), not a paid invoice; paid-tier invoice evidence remains operator-owned. |
| 2026-10-29 | `ibm_fez` | Governed probe (`dbha28pq260s73busu70`) | `2 s` DONE (`20 s / 600 s` through 10-30) | `$0.00` | Cancel reconciliation path subsequently hardened to settle measured vendor usage. |
| 2026-11-09 | `ibm_fez` | 5 science-rail workloads (SPSA HILO VQE `da0b1703`, ZNE VQE `5f0064eb`, LiH `1b6bb0ec`, HILO QAOA `7014cd0c`, TFIM `spin_chain_hardware` `1ad0e5fb`) | Open Plan window | `$0.00` | Full mandate, live calibration, and signed receipt path proven; all `claimable:false`. |
| 2026-11-25 | `ibm_fez` | Phase-4B H₂ ZNE subset | `1.4 RU` (prior window exhausted) | `$0.00` | R2 ZNE not achieved; uncovered mixed global/local folding axis defect. |
| 2026-11-26 | `ibm_kingston`, `ibm_fez` | Corrected-axis ZNE (`K1`, `F1`, `F2`) + 4 same-batch CDR runs (`C1` `dc42qqanj2vs73dj9vv0`, `C2` `dc42sleq4uuc73a7vo1g`, `C3` `dc43a05hdvas73bott6g`, `C4` `dc43bi6q4uuc73a80r50`) | `3.799795 RU` (ZNE) + `1.375 RU` (`83 s`, C1–C2) + `1.533 RU` (`92 s`, C3–C4); `581 / 600 s` (`19 s / 0.384519 RU` left on 11-29) | `$0.00` | CDR solved model adequacy (`4/4`, `χ²_red ≤ 1.23`) and raw separation (`6.4–12.8σ`); `C1`/`C3` passed 40/40; strict consecutive `≤ 1.6 mHa` remains `0.193 mHa` open (`C4 = −1.793 mHa`). |
| 2026-12-14 | `ibm_fez`, `ibm_marrakesh`, `ibm_kingston` | Zero-spend live `/api/quantum/ibm/status` probe + `FakeMarrakesh` CI | `0 s` spent; rolling window `2026-11-16..2026-12-14` shows **`585 / 600 s`** (`9.673071 / 10 RU`) consumed, **`15 s / 0.326929 RU`** remaining | `$0.00` | Quota guard (`IBM_QUOTA_EXCEEDED`) now blocks dispatch before spend when remaining seconds fall below estimated runtime. |
