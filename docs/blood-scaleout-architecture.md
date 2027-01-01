# Kubona × Blood Optional Scale-Out & Experimental Architecture (`BLD2-08`)

Kubona's default deployment remains **single-node local-private** (SQLite schema 37 + `flock` + local CAS + hybrid `X25519MLKEM768` TLS 1.3 + `Ed25519+ML-DSA-65` + optional `SLH-DSA-SHA2-128s`). This document specifies the optional multi-node Blood packages available in the pinned Blood `v0.0.29` standard ecosystem (`anomalyco/blood@c82a466`) for future multi-lab deployments without altering local-private defaults:

| Scale-Out Layer | Blood Package | Capabilities | Posture & Gate |
| --- | --- | --- | --- |
| Multi-node SQLite -> Postgres ledger | `pkg/pg` | `[.Clock, .Fs, .Net, .Random, .Scheduler]` | Optional enterprise backend; schema-37 parity requires identical `evidence_id` hash-chain and nullable `qec_runs` columns. |
| Object-store artifact & Zenodo/PDB CAS | `pkg/s3` | `[.Clock, .Fs, .Net, .Random]` | Optional S3-compatible CAS for large mmCIF cohorts, Parquet exports, and RO-Crate 1.1 bundles; every object remains content-addressed by SHA-256. |
| Low-latency HTTP/3 & QUIC transport | `pkg/quic` | `[.Clock, .Net, .Random, .Scheduler]` | Optional transport behind hybrid `X25519MLKEM768` TLS 1.3 termination (`docs/crypto/CRYPTO_POLICY.md`); never bypasses edge auth or PQC policy. |
| Polynomial commitments / BLS aggregation | `pkg/kzg`, `pkg/bls` | `[]` | **Experimental / non-PQC only.** BLS12-381 pairings are quantum-vulnerable (Shor's algorithm) and MUST NOT replace `Ed25519+ML-DSA-65` or `SLH-DSA` custody signatures in `docs/crypto/CRYPTO_POLICY.md`. |

## Non-Negotiable Production Invariants

1. **Local-private remains default (`$0.00` mandatory infra).** No feature in `kubonad-blood` may require Postgres, S3, or QUIC to boot or pass CI.
2. **Crypto-policy supremacy.** Any transport or signing primitive MUST comply with `docs/crypto/CRYPTO_POLICY.md` and pass `./scripts/blood-crypto-audit.sh` + CycloneDX 1.7 CBOM checks.
3. **Zero-copy & linear safety.** Control-plane spend holds, hardware mandates, mission leases, and manuscript custody remain enforced by Blood `linear struct` typestates (`platform/blood/kubona-jobs/src/typestate.blood`) and `pkg/verify` linearizability/conformance/mutation proofs (`platform/blood/kubona-verify/src/deep_verify_tests.blood`).
