# Chemistry observability and performance baseline (C0.13)

**Date:** 2026-12-18 · **Scope:** local-private chemistry rails (C0/C1).

## Posture

- **No external telemetry.** Chemistry paths make no telemetry/network calls.
  Local logs and `/metrics` only; request bodies/geometries/SMILES are not
  logged (see [`chemistry-threat-model.md`](chemistry-threat-model.md)).
- **Honest counters only.** JSON result envelopes include measured wall time
  (`execution_time_ms`) and per-method `wall_seconds`/`cpu_seconds`; no
  synthetic progress or invented timing.

## Bounds and caps (v1)

| Resource | Cap | Enforcement |
|---|---|---|
| Chemistry request body (Go API) | 2 MiB | `maxChemistryArtifactRequestBytes` in `chemistry_artifacts.go` |
| Artifact object | 4 MiB per object | `MAX_ARTIFACT_BYTES` in `kubona/chemistry/artifacts.py` |
| Artifact bundle | 64 entries / 16 MiB total | bridge `chemistry_artifact_bundle` |
| Atom geometry string | 2000 chars | `MAX_ATOM_STRING_CHARS` + Go validation |
| SMILES | 512 chars | `MAX_SMILES_CHARS` |
| XYZ | 20000 chars | `MAX_XYZ_CHARS` |
| Generic active-space VQE | ≤12 active qubits, ≤14 spatial orbitals, ≤4 UCCSD reps | `run_generic_vqe` |
| Generic excited-state | ≤8 qubits, explicit ncas/nelecas | `run_generic_excited_state` |
| ADAPT | `max_ops` ≤24, time limit env `KUBONA_ADAPT_TIME_LIMIT_S` (default 120 s generic path) | `AdaptConfig` |
| Classical challenger | MP2/CCSD ≤30 orbitals, FCI ≤8, CAS ≤12 | `challenger.py` |
| PES points | 2..21 | `run_pes` |
| Repeats | 2..5 | `run_repeated_vqe` |
| Geometry relaxation | 2..6 atoms, `max_geometry_steps` 1..300 | `_relax_geometry_hf` |

## Baseline timing observations (local macOS, venv Python 3.11, no QPU spend)

Recorded from targeted test runs on 2026-12-18 (single local process; times are
illustrative baseline, not SLAs):

- H2 STO-3G VQE (2 qubits, 1 layer, 256 shots, 10–20 iters): ~0.2–0.5 s.
- N2 STO-3G active-space VQE/excited-state (4 active qubits, 128 shots, 20
  iterations): seconds to tens of seconds depending on ansatz/measurement
  grouping; keep these out of the fast lane if repeated.
- Classical challenger H2 (RHF/MP2/CCSD/CCSD(T)/DFT/FCI): ~0.1–0.5 s total.
- Open-shell OH/O2/CH3 challenger (ROHF/UHF/MP2/CASCI small): <1 s each.
- FCIDUMP round-trip validation H2 (export + parse + FCI): <0.5 s.
- Artifact store put/get/verify + provenance attach (H2 VQE): dominated by VQE.
- Go API handler tests (fake bridge): <10 ms per request.

## Observability surfaces

- Go `/metrics` (bearer-gated) already exposes ledger job/manuscript/hypothesis
  gauges and science-stage/cost counters. Chemistry-specific operations are
  observable through:
  - ledger job records for experiment kinds (`classical_challenger`,
    `chemistry_active_space`, and chemistry `vqe`/`pes`/etc.),
  - experiment result envelopes (`provenance_schema`, `deterministic_result_sha256`,
    `execution_time_ms`, per-method CPU/wall/cost),
  - bounded Go API error codes (`not_found`, `request_conflict`,
    `bad_request`, `bridge_unavailable`) that distinguish artifact refusal,
    protocol-diff block, and bridge outage.
- Bridge worker concurrency is bounded by `KUBONA_BRIDGE_MAX_WORKERS` (default
  16) and `KUBONA_BRIDGE_MAX_COMPUTE` admission control; chemistry jobs run in
  the same bounded compute pool (no unbounded subprocess spawning).
- No payload-bearing metrics: counts and hashes only.

## Operational checks

- Watch `/metrics` ledger job status counts for failed chemistry jobs
  (`jobs` gauge by status) and HTTP error rate on `/api/chemistry/*`.
- Artifact store size can be checked locally (`du -sh` on
  `KUBONA_CHEMISTRY_ARTIFACT_DIR`); retention/GC policy is a documented gap to
  add with the C4.1 benchmark archive/retention work.
- Slow-test lane: keep heavy many-shot optimizer tests in the existing
  path-based slow shard convention (`tests/test_codesign_slice*.py` is the
  current example); new chemistry tests use tiny molecules (H2/OH/CH3/N2
  minimal active space) and low shot counts for the fast lane.
