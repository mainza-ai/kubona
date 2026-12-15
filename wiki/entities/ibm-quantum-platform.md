---
type: entity
name: IBM Quantum Platform
date: 2026-10-28
updated: 2026-12-14
tags: [provider, ibm, quantum, cloud, sdk]
sources: [source-architecture-paper, source-gap-analysis-plan]
status: tracked
---

# IBM Quantum Platform

IBM's cloud control plane and compute service for its QPU fleet, plus the Qiskit SDK and the
`qiskit-ibm-runtime` client. Kubona's `ibm-qiskit` provider targets
**IBM Quantum Compute Service** (formerly Qiskit Runtime). This page is the **live-document
hub**: facts here are a snapshot, and the linked IBM pages are authoritative.

## Canonical live documentation

Agents must re-check these links before asserting current IBM behavior, prices, backend names,
or limits. Do not hard-code a backend name, qubit count, gate set, or price from memory.

| Topic | Live URL |
|---|---|
| Guide index | https://quantum.cloud.ibm.com/docs/en/guides |
| Compute services overview | https://quantum.cloud.ibm.com/docs/en/guides/compute-services |
| Install the Compute client | https://quantum.cloud.ibm.com/docs/en/guides/install-qiskit-runtime |
| Initialize account / instances | https://quantum.cloud.ibm.com/docs/en/guides/initialize-account |
| Instance management | https://quantum.cloud.ibm.com/docs/en/guides/instances |
| Sampler quickstart | https://quantum.cloud.ibm.com/docs/en/guides/get-started-with-sampler |
| Sampler options | https://quantum.cloud.ibm.com/docs/en/guides/sampler-options |
| Transpilation / ISA | https://quantum.cloud.ibm.com/docs/en/guides/transpile |
| Job limits | https://quantum.cloud.ibm.com/docs/en/guides/job-limits |
| Maximum execution time | https://quantum.cloud.ibm.com/docs/en/guides/max-execution-time |
| Usage / cost | https://quantum.cloud.ibm.com/docs/en/guides/estimate-job-run-time · https://quantum.cloud.ibm.com/docs/en/guides/manage-cost |
| Monitor / cancel a job | https://quantum.cloud.ibm.com/docs/en/guides/monitor-job |
| QPU details / calibration | https://quantum.cloud.ibm.com/docs/en/guides/qpu-information · https://quantum.cloud.ibm.com/docs/en/guides/calibration-jobs |
| Retired QPUs | https://quantum.cloud.ibm.com/docs/en/guides/retired-qpus |
| Local testing mode | https://quantum.cloud.ibm.com/docs/en/guides/local-testing-mode |
| Error registry | https://quantum.cloud.ibm.com/docs/en/errors |

## Kubona integration snapshot (2026-10-28)

Provenance: live reads through `qiskit-ibm-runtime==0.50.0`; **no QPU job or spend** was
submitted. Re-verify before dispatch.

- Channel: `ibm_quantum_platform` (the legacy `ibm_quantum` channel is retired).
- Backend: `ibm_fez`, 156q Heron r2. `ibm_brisbane` is retired (2025-11-03). The provider
  falls back to `least_busy(operational=True, simulator=False)` if a contract name retires.
- Instance: the Open Plan `open-instance` CRN is supplied via
  `KUBONA_IBM_QISKIT_INSTANCE` (gitignored `.env`), avoiding auto-selection.
- Calibration: refreshed from `backend.properties()`; the single source is
  `platform/contracts/fidelity-devices.json` (T1/T2/errors/`calibrated_at`). Do not reuse
  numbers from this page after the timestamp goes stale.
- Rate card: `platform/kubona/schema/providers/ibm-qiskit.json` (per-second, provenance
  fields). Treat vendor pricing pages as authoritative.
- Execution safety: local ISA transpilation before Sampler; `max_execution_time` default
  600 s; local checks for 10M executions, 5M two-qubit gates, backend capacity, 1M shots.
- Open Plan: 10 QPU minutes per 28-day rolling window.

## First live validation (2026-10-28)

- Job `dbgva40te5oc738j0ui0`, backend `ibm_marrakesh`, 100 shots, reported QPU usage
  **2 seconds** (operator cap: 120 s; set via `KUBONA_IBM_MAX_EXECUTION_SECONDS`).
- Counts: `11:52, 10:44, 00:3, 01:1`.
- **Verdict: hardware path works, but this is not a clean Bell result.** The queue,
  transpilation, submission, execution, and result return are proven; the observed
  distribution is far from ideal (ideal ISA simulation: `00/11`). Qubit 1's readout error was
  ~15.7% at job time, but that alone does not explain 44% `10`; investigate layout/calibration
  before any fidelity claim. An earlier `ibm_fez` submission was canceled while queued with
  0 usage.
- No advantage or fidelity claim is made from this run. Total QPU spend through the
  2026-10-28 anomaly replay: **13 seconds** (operator cap raised to five minutes for that
  replay; 4 s earlier + 3 s Bell + 3 s `|11>` + 3 s layout-guarded Bell).

## Platform-governed dispatch (verified 2026-10-28)

The Go → Python-bridge → IBM path ran end-to-end. It is **not** a direct provider call:
the Go `/api/quantum/jobs` route enforces session/tenant/mandate/settlement before the
bridge calls the provider.

Sequence (bearer = `KUBONA_API_TOKEN`):

1. `POST /api/tenants` → create the lab; `POST /api/tenants/admin-key` (bearer) bootstraps
   its Ed25519 admin key.
2. `POST /api/sessions` (bearer, `tenant_id`, budget) → session id.
3. `job_hash = sha256("kubona-job-v1\ncircuit_run\n" + session_id + "\n" + qasm)`.
4. Sign the tenant-admin envelope over `mandate_sign` params
   `{job_hash, max_budget_usd, ttl_seconds}`; `POST /api/mandates/sign` mints the reviewer
   mandate. The params hash is Go `json.Marshal` bytes — integer-valued budgets must be
   encoded as integers (`5`, not `5.0`) or the envelope hash differs.
5. `POST /api/quantum/jobs` with `session_id`, `qasm`, `provider=ibm-qiskit`, `shots`,
   a unique `idempotency_key`, and `mandate_ref` = the signed mandate JSON.
6. Poll `GET /api/quantum/jobs/<id>`; the Go row is attributed from its own record, not
   the bridge response.

Prerequisites uncovered during the run: disable the Sovereign Air-Gap through
`/api/llm/settings` for a deliberate hardware dispatch; the bridge must receive the IBM
token/instance/backend/max-execution env (compose now passes them); and a hardware
mandate must be used even though a dry run succeeds without one.

## Live science-rail QPU acceptance (2026-11-09)

Full measured record in `docs/live-qpu-2026-11-09.md` (executed on a fresh
`kubona-live` Docker volume against Open Plan `ibm_fez`, `$0.00` free tier,
live calibration refresh via `POST /api/fleet/calibration/refresh` returning
`ibm_heron` / `calibrated_at 2026-11-09T10:02:32+00:00`):

- **Hardware-in-the-loop SPSA VQE (`H2`, `da0b1703`):** 4 SPSA iterations /
  9 QPU batches at 256 shots → `-1.1253618969 Ha` (`11.9083 mHa` delta vs FCI
  `-1.1372701747 Ha`, shot uncertainty `12.1102 mHa`, `claimable:false`, signed
  `result_receipt` present).
- **Molecular VQE with ZNE (`H2`, `5f0064eb`):** unitary folding at `[1,3,5]`
  (`dbos2u44148s739th03g`, 256 shots) → unmitigated `-1.144570 Ha`, mitigated
  `-1.144174 Ha` (`mitigated_measured:false`, `claimable:false`).
- **Active-space LiH measurement (`1b6bb0ec` / `dbot5544148s739tj9ug`):**
  `-7.7506964352 Ha` (`131.6659 mHa` delta vs `-7.8823622868 Ha`, `claimable:false`).
- **Hardware-in-the-loop QAOA (`7014cd0c`):** 8-node graph, 3 COBYLA iterations /
  4 batches → cut `5.953125` vs exact `10`, ratio `0.5953125`.
- **Spin-chain hardware (`spin_chain_hardware`, `1ad0e5fb` / `dbp4io44148s739tu8mg`):**
  TFIM `n=3`, 128 shots → `-2.278125` vs exact `-3.00902212`, `claimable:false`.
  Exact-state QASM with `reset` inside gate bodies is rejected fail-closed
  before admission. Hardware results retain `calibration_age_hours` and
  `calibration_fresh` from the shared `FidelityGate`, withholding claimability on
  stale snapshots. `hardware_pes` is implemented and tested, awaiting its first
  live QPU run.

**Observed run:** governed job `6631e996179d48bb` → IBM `dbh02i9t9uhs73c93fk0`,
`ibm_marrakesh`, 100 shots, **2 s usage**, counts `00:52, 11:40, 10:6, 01:2` (a noisy
Bell; no fidelity claim). The pre-dispatch estimate was `$8.000568` (5.000 s billed at
the $1.60/s card); the session/tenant books were reserved at that estimate.

**Gap found and fixed in code (2026-10-28):** completion previously kept the full estimate
reservation. The provider now returns `usage_seconds` and `actual_usd`; the Go completion
path CAS-settles `reserved - actual` back to tenant+session (full release when measured
usage is zero), and the job row records the measured amount. Covered by a Go test; the
already-created validation session was not retroactively adjusted.

**Anomaly investigation — root cause found 2026-10-28.** The direct-run circuit and the
governed QASM produce the same ISA, so conversion is not the cause. A controlled replay on
`ibm_marrakesh` (3 QPU seconds, 2000 shots) passed through the default pass-manager layout
`q0→0, q1→1` and produced `00:1024, 01:610, 10:22, 11:344` for a Bell circuit; a `|11>`
preparation on the same pair produced `01:1295, 11:656, 00:35, 10:14`, while `|00>` was
`00:2000/2000`. That is a physical-qubit readout/preparation failure on the pair, not gate
conversion: the backend's live calibration put **q1's readout error at 0.157** (q0 was
0.0032). The earlier direct run's 44% `|10>` is the same failure seen through a different
logical order (the old job did not record its layout). No fidelity claim is made.

The provider now selects a low-error connected physical subgraph from live
readout/edge calibration instead of trusting the topology-only default. Retranspiling the
same Bell circuit selected physical **86/87** (readout 0.0049/0.0029), layout recorded in
the result, and job `dbh4sspq260s73buh8o0` returned
`00:1001, 01:34, 10:29, 11:936` (96.85% `00/11`) in 3 QPU seconds. This validates the
layout guard, not a full device-fidelity claim.

## Second governed probe (2026-10-29)

Governed job `39b5e6b832cd4ae3` → IBM `dbha28pq260s73busu70`, backend
`ibm_fez` (least_busy resolution), 100-shot Bell. Pre-dispatch estimate
$8.000568 held on both rails (Go reservation + Python mirror); the probe
caught one real cross-language bug first — Go minted fractional-expiry
mandates the Python rail correctly refused — fixed at the mint
(whole-second canonical), pinned both rails, rebuilt, re-fired cleanly.
Vendor evidence reports the job `DONE` with 2 QPU seconds; the local row
remains `cancelled/$0.00` as historical metadata (not rewritten). The
customary `$0.00` settlement stands because the instance is Open Plan/free,
not because nothing ran. The cancel path now queries vendor status and
settles measured usage (regression-tested). Calibrated-subgraph guard
recorded physical 146/147, max readout 0.29% — no Marrakesh-class anomaly.
No fidelity claim.

## 2026-11-25/26 R2 ZNE audit, CDR pilot & 2026-12-14 Heron hardware readiness

- **SDK currency (verified in `kubona-prod-bridge-1`, 2026-12-14):** `qiskit==2.6.2`,
  `qiskit-ibm-runtime==0.52.1`, `qiskit-aer==0.18.4`.
- **Recorded QPU spend summary (all recorded runs on Open Plan `pricing_type=free`, `$0.00` actual vendor dollars; the earlier `$3.20` figure on 2026-10-28 was a pre-plan-detection list-price ledger settlement, not a paid invoice):**
  - **2026-10-28 (`ibm_marrakesh`):** `13 s` total across initial validation (`dbgva40te5oc738j0ui0`, 2 s) and readout-anomaly replay (`dbh4sspq260s73buh8o0`, 3 s).
  - **2026-10-29 (`ibm_fez`):** `dbha28pq260s73busu70` (2 s DONE; `20 s / 600 s` consumed through 2026-10-30).
  - **2026-11-09 (`ibm_fez`):** Five live science-rail acceptance workloads (`da0b1703`, `5f0064eb`, `1b6bb0ec`, `7014cd0c`, `1ad0e5fb`; all `claimable:false`, `$0.00` settled).
  - **2026-11-25 (`ibm_fez`):** Phase-4B ZNE subset consumed remaining `1.4 RU` of the prior window; R2 ZNE not achieved (mixed global/local folding axis defect).
  - **2026-11-26 (`ibm_kingston` & `ibm_fez`, new 10 RU / 600 s rolling window):** Corrected-axis ZNE (`K1`, `F1`, `F2`) consumed **`3.799795 RU`** (still inadequate); four same-batch `QWC + live 4×4 readout + Z2 + ODR CDR` runs on `ibm_fez` (`C1` `dc42qqanj2vs73dj9vv0`, `C2` `dc42sleq4uuc73a7vo1g` = `83 s / 1.375 RU`; `C3` `dc43a05hdvas73bott6g`, `C4` `dc43bi6q4uuc73a80r50` = `92 s / 1.533 RU`) achieved 4/4 model adequacy and 6.4–12.8σ raw separation (`C1`/`C3` 40/40; strict consecutive `≤ 1.6 mHa` remains `0.193 mHa` open), leaving `0.384519 RU / 19 s` on 2026-11-29 (`581 / 600 s`). Full record: [[hardware-validation-r2-2026-11-25]].
  - **2026-12-14 live read-only status probe (`$0.00` spend):** `GET /api/quantum/ibm/status` reported rolling window `2026-11-16T19:11:08Z .. 2026-12-14T19:11:08Z` with **`585 / 600 s`** (`9.673071 / 10 RU`) consumed and **`15 s / 0.326929 RU`** remaining across operational 156-qubit Heron backends `ibm_fez`, `ibm_marrakesh`, and `ibm_kingston`.
- **2026-12-14 Hardware Readiness (`IBM-01`–`IBM-20`; `41fa6a00`..`151f6710`):** Register-agnostic `SamplerV2` BitArray extraction (`_extract_pub_counts` + `join_data()`), active-instance plan matching with `$1.60/s` PAYG fallback, `submit_batch` `max_execution_time` + free `service.usage()` `IBM_QUOTA_EXCEEDED` guard, paid-only `Session` guard, SPL `PEC_OVERHEAD_EXCEEDED` usage preservation, deferred non-blocking polling, in-memory calibration hot-reload, zero-spend `/api/quantum/ibm/status` & `/api/experiments/hardware/preflight`, governed `qec_hardware`, multi-tier rate cards (`QPUPriceForPlan`), OpenBao brokered posture, and the 6-test 156-qubit `FakeMarrakesh` CI suite. Full record: [[ibm-heron-hardware-readiness-2026-12-14]] and `docs/ibm-hardware-readiness.md`.

## Agent rules

1. Read the linked IBM page before quoting a limit, price, backend, or API shape.
2. Resolve backends at runtime (`service.backends`/`least_busy`); never assume the name in a
   cached contract still exists.
3. Transpile to the backend's ISA locally; Sampler rejects non-ISA circuits.
4. Set an explicit instance and `max_execution_time`; never rely on the 3-hour service cap.
5. After any hardware result, record the backend, job id, usage, and calibration timestamp in
   the ledger. No advantage claim without a classical anchor.

Related: [[qiskit]] · [[qiskit-mcp-servers]] · [[ibm-quantum-composer]] ·
[[quantum-cloud-pricing]] · [[quantum-advantage-realism]] ·
[[hardware-validation-r2-2026-11-25]] · [[ibm-heron-hardware-readiness-2026-12-14]] ·
[[production-readiness-audit-2026-10-26]]
