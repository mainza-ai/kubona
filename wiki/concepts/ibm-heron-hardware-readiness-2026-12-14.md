---
type: concept
name: IBM Heron Hardware Readiness (2026-12-14)
date: 2026-12-14
updated: 2026-12-14
tags: [hardware, ibm-heron, qiskit-runtime, qem, qec, billing, preflight]
sources: [source-architecture-paper, source-gap-analysis-plan]
status: adopted
---

# IBM Heron Hardware Readiness (2026-12-14)

**Prototype & design record.** Summarizes the five-wave IBM Quantum Heron hardware readiness program (`IBM-01`–`IBM-20`) landed on [`mainza-ai/kubona`](https://github.com/mainza-ai/kubona) (`41fa6a00`..`151f6710`, 2026-12-14) and verified strictly at **`$0.00` live QPU spend** against Qiskit's 156-qubit `FakeMarrakesh` backend and live read-only IBM Quantum Cloud status APIs.

Operator reference: `docs/ibm-hardware-readiness.md`. Historical hardware runs: [[hardware-validation-r2-2026-11-25]].

## What changed across the stack (`IBM-01`–`IBM-20`)

1. **Qiskit Runtime v2 safety & accurate billing (Wave 1):**
   - Added `_extract_pub_counts` (`platform/kubona/providers/qiskit_provider.py`) supporting `.meas`, `creg c[n]`, multi-register `pub_result.join_data()`, or any BitArray field — fixing a real post-billing crash on OpenQASM 2 circuits returning `.c`.
   - Upgraded `_detect_plan(service)` to match `service.active_instance()` / `KUBONA_IBM_QISKIT_INSTANCE` CRN against `service.instances()` across both single-circuit and `submit_batch` paths, with `$1.60/s` PAYG billing fallback (`IBM_PAYG_LIST_USD_PER_SEC`) so paid instances never silently log `$0.00`.
   - Enforced `opts.max_execution_time` and free `service.usage()` `IBM_QUOTA_EXCEEDED` pre-spend checks inside `submit_batch`; added zero-spend `dry_run=True` ISA preflight, paid-plan-only `use_session=True` guard with `finally` cleanup, read-only `account_status()`, and SPL `PEC_OVERHEAD_EXCEEDED` NoiseLearner usage/job-ID preservation (`platform/kubona/mitigation/spl_noise.py`, `platform/bridge/experiments.py`).
2. **Deferred execution, live status & calibration hot-reload (Wave 2):**
   - Non-blocking deferred hardware execution (`platform/core/pkg/jobs/jobs.go`): pins `VendorRef`, persists `JOB_STATUS_RUNNING`, frees the Runner worker slot immediately, and settles via `pollDeferredHardwareJob` (`15s → 60s` backoff).
   - Replaced `sync.Once` in `platform/core/pkg/fidelity/accounting.go` with `sync.RWMutex` + `UpdateContractDevice`, wired into `POST /api/fleet/calibration/refresh`.
   - Added `GET /api/quantum/ibm/status`, `POST /api/experiments/hardware/preflight`, and `POST /api/experiments/qec/hardware{/prepare}`.
3. **Workloads, allowances, multi-tier rate cards & OpenBao (Wave 3):**
   - Unlocked `N2`, custom PySCF molecules, and full-space ADAPT-VQE on `hardware_experiment` (refusing `reset` gates); enabled Frontier QEM (`CDR`, `VNCDR`, `VD`, `EV`, `M3`, `CVAR`, `AUTO`) across PES, Spin-Chain, and QAOA; added `qec_hardware` with exact 95% Wilson CI; enabled `run_allowance_id` admission parity on all hardware routes; derived deterministic per-`(session_id, source_job_id)` seeds when omitted.
   - Added multi-tier IBM QPU pricing (`open: $0/s` 600s/mo; `payg`/`flex`/`standard: $1.60/s`) in `platform/contracts/rate-cards.json` and `rates.QPUPriceForPlan`; recognized `KUBONA_OPENBAO_ADDR` (`openbao_brokered`) and kept `live_verified: false` prior to live probe.
4. **Observatory Console cockpit (Wave 4):**
   - Fixed `QuantumDispatch` mitigation enums (`VD_M3`/`EV_M3` → `VD`/`EV` + `M3`) and wired `mitigation` + `enforce_power_gate` through Estimate, Dispatch, quote fingerprint, and Go `/api/quantum/jobs`.
   - Upgraded `HardwareLaunchPanel` with the live IBM Quantum status strip (plan/quota badges, clickable 156-qubit Heron backend pills with live queue depths, `$0` calibration refresh), `ISA Preflight ($0)`, per-workload QEM filtering, 1-click Heron Frontier Preset, in-flight `Cancel & reconcile`, and Empirical Deposit Readiness badges.
   - Added **Governed Heron QEC Hardware Launch** to `QecDiscoveryStudio` (`Pre-Flight` tab).
5. **156-qubit `FakeMarrakesh` hardware-in-the-loop CI suite (Wave 5):**
   - Added `platform/tests/test_ibm_heron_fakemarrakesh_e2e.py` (6 zero-spend E2E tests against Qiskit's real 156-qubit `FakeMarrakesh()` backend), running on every push in CI.

## Verification evidence (`151f6710`, `$0.00` live QPU spend)

- **Hosted GitHub Actions CI green on both `develop` and `main` at `151f6710`:**
  - `CI` (`ci.yml`): `develop` run `49394024318` (success), `main` run `49394032632` (success) — including Ruff hold-the-line (`375/375`), Python fast-lane with `FakeMarrakesh` E2E, Go `-race`, Rust, DCO, and Console coverage (`statements 75.82%`, `branches 70.02%`, `functions 71.91%`, `lines 78.78%`).
  - `Console E2E` (`console-e2e.yml`): `develop` run `49394024341` (success), `main` run `49394032550` (success) — including all 18 refreshed Linux `*-390-dark.png` mobile visual baselines.
- **Live zero-spend read-only probe on `kubona-prod` (`41fa6a00`):**
  - `GET /api/quantum/ibm/status` returned live IBM Cloud status (`plan: "open"`, `usage_consumed_seconds: 585`, `usage_remaining_seconds: 15`, `0.327 RU`, and operational 156-qubit Heron backends `ibm_fez q=0`, `ibm_marrakesh q=2`, `ibm_kingston q=4`) with zero QPU spend.
  - Authenticated live browser check verified `0` console errors, `0` HTTP 4xx/5xx errors, live IBM status strip & queue pills, dry-run Estimate (`$0.000000`), and `Prepare QEC binding`.

## Honest residual status & reconciled QPU spend history

- **Actual vendor dollars spent across all recorded repo runs: `$0.00` (IBM Open Plan `pricing_type=free`).** The earlier `$3.20` figure on 2026-10-28 (`ibm_marrakesh`, 2 s) was a pre-plan-detection list-price ledger settlement rather than a paid IBM invoice; paid-tier invoice evidence remains operator-owned ([[ibm-quantum-platform]], [[remaining-work]]).
- **Historical Open Plan usage:** `13 s` on 2026-10-28 (`ibm_marrakesh`), `2 s` on 2026-10-29 (`ibm_fez`, `20 s / 600 s` through 10-30), 5 science-rail acceptance runs on 2026-11-09 (`ibm_fez`), `1.4 RU` on 2026-11-25 (Phase-4B ZNE), and on the 2026-11-26 10 RU / 600 s rolling window: `3.799795 RU` (corrected-axis ZNE `K1`/`F1`/`F2`) + `1.375 RU` / `83 s` (`C1`/`C2`) + `1.533 RU` / `92 s` (`C3`/`C4`), leaving `19 s / 0.384519 RU` on 2026-11-29 (`581 / 600 s`) and **`15 s / 0.326929 RU`** on the 2026-12-14 rolling window (`585 / 600 s`, `2026-11-16..2026-12-14`, `$0.00` spent since 2026-11-26).
- **Open hardware evidence gates:** Strict consecutive single-job `≤ 1.6 mHa` H₂ reproduction on live Heron hardware remains `0.193 mHa` open until the next QPU budget window ([[hardware-validation-r2-2026-11-25]]), and live QPU execution of `VD`/`EV`/`PEA`/`PEC`/`SQD`/`QSE`/`qec_hardware` awaits next-cycle or paid-plan budget.
- See [[ibm-quantum-platform]], [[error-mitigation]], [[cost-governance]], [[fidelity-accounting]], and [[remaining-work]] for related design invariants.
