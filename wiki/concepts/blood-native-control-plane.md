---
type: concept
name: Blood Native Control Plane & Compute Kernel
date: 2026-12-31
updated: 2026-12-31
tags: [blood, control-plane, pqc, sqlite, formal-verification, kubona]
sources: [source-architecture-paper, source-gap-analysis-plan]
status: adopted
---

# Blood Native Control Plane & Compute Kernel

**Design thesis.** Kubona adopts **Blood** ([`anomalyco/blood`](https://github.com/anomalyco/blood),
pinned `v0.0.29`, SHA-256 verified via `scripts/install-blood.sh`) as its native
control-plane daemon (`kubonad-blood`), cryptographic facade, MCP stdio gateway, cloud/hybrid
LLM router, HPC flight recorder, and deterministic compute engine — while keeping Python
scientific solvers (`PySCF`, `Qiskit`, `Stim`, `RDKit`, `BioAlign`, `PennyLane`, `quimb`),
the Next.js 16 Observatory Console, and Lean 4 formal-verification containers strictly behind
versioned contracts ([[integration-topology-and-licence-discipline]], [[security-and-pqc]],
[[bioalign-structural-alignment]]).

## Architectural boundaries & non-negotiable invariants

1. **Public `OPENSSL_EXPORT` AWS-LC PQC facade only (`platform/blood/kubona-crypto/`):**
   Wraps AWS-LC `v5.19.0-1` using 100% public exported APIs for TLS 1.3 `X25519MLKEM768`
   (`0x11EC`), RFC 9935 ML-KEM-768 hybrid envelopes, and RFC 9964 ML-DSA-65 signatures;
   archival `SLH-DSA-SHA2-128s` co-signing stays on the isolated OpenSSL `3.5+` rail.
   Blood's unaudited `tls.Unaudited` and `pkg/http` keyed-BLAKE3 signed cookies are forbidden
   by CI policy lint (`scripts/blood-parity-check.sh` and `.github/workflows/ci.yml`).
2. **Bidirectional Go ↔ Blood schema-37 SQLite compatibility (`kubona-sqlite`, `kubona-ledger`, `kubona-jobs`):**
   Pure-Blood `pkg/bsqlite` rejects `auto_vacuum=INCREMENTAL` and expression indexes on Go
   schema-37 databases; Kubona therefore binds system `libsqlite3` via a narrow C FFI shim
   paired with POSIX `flock(<db>.lock)` single-writer discipline. Go `kubonad` and Blood
   `kubonad-blood` share schema-37 databases losslessly (`ledger_events`, `transparency_leaves`,
   nullable schema-36/37 `qec_runs`, `sessions`, `jobs`, `loops`, and the fail-closed
   `jobs_outcome_unknown_nodelete` trigger), proven by
   `TestGoBloodSchema37BidirectionalHandoff` in `platform/core/pkg/ledger/blood_handoff_test.go`.
3. **Byte-exact provenance & UCAN codecs (`kubona-canonical`, `kubona-ucan`):**
   `kubona-canonical` (`caps: []`) enforces fail-closed `NaN`/`Inf` rejection, lexicographic
   key ordering, and raw UTF-8 matching `platform/contracts/evidence-vectors.json`.
   `kubona-ucan` (`caps: []`) preserves IEEE-754 float64 (`0xfb`) for IPFS DAG-CBOR UCAN 1.0
   CIDv1 parity (avoiding `pkg/cbor` float16 narrowing).
4. **Trap-free production discipline & hardened deployment:**
   Because uncaught Blood traps abort the process (`exit 101`), production binaries deploy
   non-root (UID `1000`), `--read-only`, `--cap-drop ALL`, `no-new-privileges`, `RLIMIT_CORE=0`,
   and `BLOOD_RT_SCRUB=1` (`platform/docker/Dockerfile.kubonad-blood`,
   `platform/docker/compose.blood.yml`).
5. **Formal verification & crash-consistency proofs (`kubona-verify`):**
   Exhaustive `pkg/verify` state-machine proofs verify `Q-59` budget holds and keyring custody
   irreversibility; `SimDisk`/`SimFs` property tests exercise randomized power-loss schedules.

## Phased implementation status (prototype & dual-rail verification)

Live workspace package and test counts are tracked automatically in `docs/repo-counts.md`
(`scripts/repo-counts.py --check`). Current verified capabilities in `platform/blood/`:

- **Phase 0–1 (Deterministic cores & contracts):** `kubona-canonical`, `kubona-ucan`,
  `kubona-proto`, `kubona-sqlite`, `kubona-crypto`, `kubona-verify`, `kubona-ifc-core`,
  `kubona-qir-core`/`kubona-qir-cli` (drop-in `KUBONA_QIR_CORE`, 6/6 `test_qir.py` parity),
  and `kubona-bioalign-core`/`kubona-bioalign-cli` (drop-in `KUBONA_BIOALIGN_BIN`, 25/25
  `test_bioalign.py` parity).
- **Phase 2 (AI edge & operator TUI):** `kubona-llm`/`kubona-llm-cli` (OpenCode Go cloud
  inference + `pkg/decimal` cost accounting), `kubona-mcp` (stdio JSON-RPC gateway), and
  `kubona-tui` (`< 3 MB` HPC SSH flight recorder).
- **Phase 3–4 (Control plane & autonomous research):** `kubona-ledger`, `kubona-jobs`,
  `kubona-auth`, `kubona-bridge-client`/`kubona-bridge-cli` (`0600` UDS HTTP/2 gRPC to
  Python `platform/bridge/server.py`), and `kubona-api` (`kubonad-blood` HTTP/SSE daemon +
  hardened multi-arch container + `compose.blood.yml` overlay).
- **Phase 5 (Cutover drill & Blood-native scientific differentiators):** Dual-rail shadow
  replay + timed atomic cutover (`0.17 s` Go→Blood) and instant rollback (`0.16 s` Blood→Go)
  on a shared schema-37 DB (`scripts/blood-shadow-diff.py`), pure-Blood Apache Parquet
  columnar export preserving schema-36/37 `NULL` QEC metrics + deterministic Mermaid SVG 1.1
  provenance DAGs + bounded Lua 5.1 scientific post-processing (`kubona-analytics`), and
  Wasm32 browser compute module (`kubona-wasm` → `kubona_compute.wasm`). Remaining production
  cutover gates: full 378-operation OpenAPI/Console parity soak and 14-day green CI before
  Go/Rust retirement.
