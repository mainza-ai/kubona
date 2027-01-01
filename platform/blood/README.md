# Kubona Blood Native Kernel (`platform/blood/`)

This workspace implements Kubona's phased adoption of **Blood** (`anomalyco/blood`, pinned `v0.0.29`) as Kubona's native control plane, cryptographic facade, MCP gateway, LLM router, and deterministic compute engine — while keeping all existing Python scientific discovery solvers, Next.js Observatory Console surfaces, and Lean 4 formal-verification containers strictly intact behind frozen contracts.

## Quickstart

```bash
# Install SHA-256 verified Blood v0.0.29 toolchain (idempotent)
BLOOD="$(./scripts/install-blood.sh --print-bin)"

# Type-check and run all unit, PQC, SQLite, formal verify, and crash-consistency tests
(cd platform/blood && "$BLOOD" check && "$BLOOD" test)

# Run full cross-language dual-rail parity & Go<->Blood schema-37 handoff gate
./scripts/blood-parity-check.sh

# Include live OpenCode Go cloud LLM schema verification (requires OPENCODE_API_KEY)
./scripts/blood-parity-check.sh --cloud-llm

# Run hardened kubonad-blood alongside Kubona's Python scientific bridge via Compose overlay
docker compose --env-file .env \
  -f platform/docker/compose.prod.yml \
  -f platform/docker/compose.blood.yml up --build -d kubonad-blood bridge
```

## Workspace Packages (23 Packages)

| Package | Phase | Role | Capabilities / FFI |
| :--- | :---: | :--- | :--- |
| `kubona-canonical` | 0 | Strict canonical JSON (`NaN`/`Inf` fail-closed, lexicographic keys, raw UTF-8) matching `platform/contracts/evidence-vectors.json` | Pure Blood (`caps: []`) |
| `kubona-ucan` | 0 | UCAN 1.0 IPFS DAG-CBOR codec (`0xfb` float64 canonical encoding, CIDv1 SHA-256 roundtrip) | Pure Blood (`caps: []`) |
| `kubona-proto` | 0 | `bproto --grpc` generated protobuf/gRPC types from immutable `platform/bridge/proto/kubona.proto` | Pure Blood (`caps: []`) |
| `kubona-sqlite` | 0 | Hardened `sqlite3` C FFI + POSIX `flock(<db>.lock)` compatible with Go `kubonad` schema-37 DBs | `allow_ffi: true` (`kubona_sql_*`), `.Fs` |
| `kubona-crypto` | 0 | Single crypto facade over 100% public `OPENSSL_EXPORT` AWS-LC `v5.19.0-1` (`X25519+ML-KEM-768`, `ML-DSA-65`, `X25519MLKEM768` TLS 1.3 `0x11EC`) + OpenSSL `3.5+` `SLH-DSA-SHA2-128s` archival rail | `allow_ffi: true` (`kubona_pqc_*`) |
| `kubona-ledger` | 3 | Bidirectional Go-compatible schema-37 single-writer ledger (`flock`, hash chain, RFC 6962 / Kubona Merkle transparency matching `crypto-vectors.json`, nullable `qec_runs` `NULL` invariant, `VACUUM INTO`) | `.Fs`, `.Random`, SQLite + AWS-LC FFI |
| `kubona-jobs` | 4 | Schema-37 durable job queue (`sessions`, `jobs`, `loops`), fail-closed state machine, and `jobs_outcome_unknown_nodelete` trigger enforcement | `.Fs`, `.Random`, SQLite FFI |
| `kubona-auth` | 3 | RFC 9964 ML-DSA-65 JWS/JWT verification (fail-closed `alg`), constant-time `kbt_` agent principal verification, UCAN 1.0 DAG-CBOR, public-read vs edge-auth-write policy | `.Fs`, `.Random`, AWS-LC FFI |
| `kubona-bridge-client` | 0/3 | Reusable `0600` UDS-exclusive HTTP/2 gRPC client library (`H2Conn` + `std.sys.Unix`) supporting 10 RPCs including server-streaming `StreamExperiment`, `ExecuteCircuit`, `EvaluateMolecularADMET`, `MitigateCircuit`, `RunCanary`, `ComputeClassicalAnchor`, `RunExperiment`, `EvaluateWavefunction`, `GroundLiterature`, and `ComposeManuscript` | `.Clock`, `.Fs`, `.Net`, `.Process`, `.Random`, `.Scheduler` |
| `kubona-bridge-cli` | 0/3 | Standalone CLI smoke wrapper for `kubona-bridge-client` | `.Clock`, `.Env`, `.Fs`, `.Net`, `.Process`, `.Random`, `.Scheduler`, `.Stdio`, `.Tty` |
| `kubona-llm` | 0/2 | Reusable cloud OpenCode Go (`deepseek-v4.1-flash`, `x-opencode-session`) / BYOK HTTPS client library with `reasoning_content` separation and `pkg/decimal` cost accounting | `.Clock`, `.Fs`, `.Net`, `.Process`, `.Random`, `.Scheduler`, `tls.awslc` |
| `kubona-llm-cli` | 0/2 | Standalone CLI wrapper verifying OpenCode Go against `chemistry-problem-v1.schema.json` | `.Clock`, `.Env`, `.Fs`, `.Net`, `.Process`, `.Random`, `.Scheduler`, `.Stdio`, `.Tty`, FFI |
| `kubona-ifc-core` | 1 | Pure Blood deterministic information-flow taint lattice (9/9 Rust `ifc-core` test parity) | Pure Blood (`caps: []`) |
| `kubona-qir-core` | 1 | Pure Blood QASM 2/3 → QIR BaseProfile LLVM IR compiler library (`caps: []`) | Pure Blood (`caps: []`) |
| `kubona-qir-cli` | 1 | Standalone drop-in CLI for `KUBONA_QIR_CORE` (294 KB release binary, 6/6 `test_qir.py` parity) | `.Env`, `.Fs`, `.Stdio` |
| `kubona-bioalign-core` | 1 | Pure Blood BioAlign v2 structural alignment library (`caps: []`, Kabsch, lDDT-Cα, Dali S, 2M CP, hinge DP, motif, 3Di) | Pure Blood (`caps: []`) |
| `kubona-bioalign-cli` | 1 | Standalone drop-in CLI for `KUBONA_BIOALIGN_BIN` (343 KB release binary, 25/25 `test_bioalign.py` parity in 0.48 s) | `.Env`, `.Stdio` |
| `kubona-verify` | 1 | Exhaustive `pkg/verify` formal proofs (all 4 models: `Q-59` budget hold & ceiling, keyring custody irreversibility, UCAN tenant isolation & attenuation monotonicity, Go/Blood single-writer `flock` mutual exclusion & hash chain) + `SimDisk`/`SimFs` power-loss crash-consistency property tests | Test-only (`caps: []`) |
| `kubona-analytics` | 5 | Pure-Blood Apache Parquet (`pkg/parquet`, preserving schema-36/37 NULL QEC metrics), deterministic Mermaid SVG 1.1 / ASCII provenance DAGs (`pkg/mermaid`), and step/memory-bounded Lua 5.1 post-processing sandbox (`pkg/lua`) | Pure Blood (`caps: []`) |
| `kubona-wasm` | 5 | Wasm32 (`wasm32-unknown-unknown --emit cdylib`) browser compute module (`191 KB` `kubona_compute.wasm`) exporting QIR, BioAlign v2 TM-score, canonical JSON, and IFC checks, wired into the Observatory Console via `platform/console/src/lib/blood-wasm.ts` | Pure Blood (`caps: []`, `ffi: kubona_wasm_*`) |
| `kubona-mcp` | 2/5 | Native Blood MCP stdio JSON-RPC gateway (`pkg/mcp`) exposing 10 schema-validated scientific & governance tools | `.Env`, `.Fs`, `.Random`, `.Stdio`, AWS-LC FFI |
| `kubona-tui` | 2 | `< 3 MB` HPC SSH Flight Recorder (`pkg/tui`) with interactive panels, `--snapshot` headless CI mode, and live PQC `0x11EC` probe | `.Env`, `.Fs`, `.Random`, `.Stdio`, `.Tty`, AWS-LC FFI |
| `kubona-api` | 4–5 | **`kubonad-blood`** native HTTP/SSE control-plane daemon (`pkg/http`, 32 routes) serving health/ready/integrity, CycloneDX 1.7 CBOM policy, MCP capabilities, SSE stream, IFC, events, sessions, jobs, loops, QIR, BioAlign v2 + SHA-256 structure CAS, UDS PySCF anchor, RDKit ADMET, Qiskit/simulator circuit execution, IBM status & preflight, canary, nullable QEC runs, OpenCode Go LLM, autonomous `/api/research/run`, Apache Parquet export, Mermaid SVG provenance, and bounded Lua 5.1 scripts | `.Clock`, `.Env`, `.Fs`, `.Net`, `.Process`, `.Random`, `.Scheduler`, `.Stdio`, `.Tty`, FFI |

## Engineering Bar

- **Trap-free production code:** Use checked arithmetic and `.get(i)?` on untrusted indices; deploy binaries with `RLIMIT_CORE=0` and `BLOOD_RT_SCRUB=1`.
- **No unaudited crypto:** Never import `tls.Unaudited` or `pkg/http` keyed-BLAKE3 signed cookies; all cryptographic operations route through `kubona-crypto`.
- **Bidirectional storage parity:** `TestGoBloodSchema37BidirectionalHandoff` verifies Go `kubonad` and Blood `kubonad-blood` share schema-37 SQLite files seamlessly (`PRAGMA integrity_check = ok`, `PRAGMA foreign_key_check` clean, SQL `NULL` QEC metrics preserved).
- **Zero scientific regression:** Python scientific solvers (`PySCF`, `Qiskit`, `Stim`, `RDKit`, `BioAlign`, `IBM Heron`) and `Lean 4` containers remain behind versioned contracts verified on every CI run.
