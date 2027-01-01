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

# Run Phase 1 differential fuzz & real-crystal (1mbo vs 1ash) Blood vs Rust benchmark
platform/.venv/bin/python scripts/blood-core-bench.py

# Run Phase 6 visual intelligence, WGSL/MSL shaders, 4D FFV1 cinema & Kitty TUI gate
./scripts/blood-visual-check.sh

# Run Phase 5 P3 audit readiness bundle (CBOM, 233/233 routes, formal SMT, fuzz, cdylib, 1024 SSE)
./scripts/blood-p3-audit-bundle.sh

# Run hardened kubonad-blood alongside Kubona's Python scientific bridge via Compose overlay
docker compose --env-file .env \
  -f platform/docker/compose.prod.yml \
  -f platform/docker/compose.blood.yml up --build -d kubonad-blood bridge
```

## Workspace Packages (30 Packages)

| Package | Phase | Role | Capabilities / FFI |
| :--- | :---: | :--- | :--- |
| `kubona-canonical` | 0 | Strict canonical JSON (`NaN`/`Inf` fail-closed, lexicographic keys, raw UTF-8) matching `platform/contracts/evidence-vectors.json` | Pure Blood (`caps: []`) |
| `kubona-grammar` | 0 | Fail-closed validator for `kubona.chemistry.problem/v1` and BioAlign v2 epistemic invariants (`claimable=false`, `experimental_validation="not_assessed"`) | Pure Blood (`caps: []`) |
| `kubona-research` | 4 | Complete `PRA-01`–`PRA-24` research catalog, double-computed replay-verified `kubona.pra.receipt/v1` sealing, BioAlign Table D wet-lab overclaim linter, and typed biological conjecture builder | Pure Blood (`caps: []`) |
| `kubona-ucan` | 0 | UCAN 1.0 IPFS DAG-CBOR codec (`0xfb` float64 canonical encoding, CIDv1 SHA-256 roundtrip) | Pure Blood (`caps: []`) |
| `kubona-proto` | 0 | `bproto --grpc` generated protobuf/gRPC types from immutable `platform/bridge/proto/kubona.proto` | Pure Blood (`caps: []`) |
| `kubona-sqlite` | 0 | Hardened `sqlite3` C FFI + POSIX `flock(<db>.lock)` compatible with Go `kubonad` schema-37 DBs | `allow_ffi: true` (`kubona_sql_*`), `.Fs` |
| `kubona-crypto` | 0 | Single crypto facade over 100% public `OPENSSL_EXPORT` AWS-LC `v5.19.0-1` (`X25519+ML-KEM-768`, `ML-DSA-65`, dual `Ed25519+ML-DSA-65`, `X25519MLKEM768` TLS 1.3 `0x11EC`, sealed `enc:v2` `0600` keyring, `.kbenv` backup envelopes), indexed in `kubona-cbom.cdx.json` & enforced by `scripts/crypto-import-lint.py` | `allow_ffi: true` (`kubona_pqc_*`), `.Fs`, `.Random` |
| `kubona-archivalsign` | 0/3 | Isolated FIPS 205 `SLH-DSA-SHA2-128s` archival checkpoint/release co-signing rail over OpenSSL `3.5+` (fail-closed if unavailable) | `.Env`, `.Fs`, `.Process` |
| `kubona-ledger` | 3 | Bidirectional Go-compatible schema-37 single-writer ledger (`flock`, hash chain, schema-33 dual-signed events + Merkle checkpoints, schema-34 `manuscript_artifacts`, nullable `qec_runs` `NULL` invariant, `VACUUM INTO`; verified across `1,000 + 1,000` Go↔Blood soak) | `.Fs`, `.Random`, SQLite + AWS-LC FFI |
| `kubona-jobs` | 4 | Schema-37 durable job queue (`sessions`, `jobs`, `loops`), fail-closed state machine, and `jobs_identity_immutable`/`jobs_outcome_unknown_nodelete` trigger parity | `.Fs`, `.Random`, SQLite FFI |
| `kubona-auth` | 3 | RFC 9964 `ML-DSA-65` + legacy `EdDSA` dual-verify JWTs, constant-time `kbt_` agent principal verification, UCAN 1.0 delegation + tenant/scope attenuation, 5-role tenant RBAC, fail-closed OpenBao KV-v2 lease client, public-read vs edge-auth-write policy | `.Clock`, `.Fs`, `.Net`, `.Process`, `.Random`, `.Scheduler`, AWS-LC FFI |
| `kubona-bridge-client` | 0/3 | Reusable `0600` UDS-exclusive HTTP/2 gRPC client library (`H2Conn` + `std.sys.Unix`) covering **all 20/20 `kubona.proto` RPCs** including live server-streaming `StreamExperiment` (CI proto-drift guarded) | `.Clock`, `.Fs`, `.Net`, `.Process`, `.Random`, `.Scheduler` |
| `kubona-bridge-cli` | 0/3 | Standalone CLI smoke wrapper for `kubona-bridge-client` (unary PySCF anchor + `--stream` live `StreamExperiment`) | `.Clock`, `.Env`, `.Fs`, `.Net`, `.Process`, `.Random`, `.Scheduler`, `.Stdio`, `.Tty` |
| `kubona-llm` | 0/2 | Multi-provider cloud & local LLM client (`OpenCodeGo`, `OpenAI`, `Anthropic`, `Gemini`, `OpenRouter`, `LocalOpenAICompat`) with live `text/event-stream` SSE streaming, `reasoning_content` separation, and `pkg/decimal` cost accounting | `.Clock`, `.Fs`, `.Net`, `.Process`, `.Random`, `.Scheduler`, `tls.awslc` |
| `kubona-llm-cli` | 0/2 | Standalone CLI wrapper verifying OpenCode Go unary and `--stream` SSE completions against `kubona-grammar` (`chemistry-problem-v1.schema.json`) | `.Clock`, `.Env`, `.Fs`, `.Net`, `.Process`, `.Random`, `.Scheduler`, `.Stdio`, `.Tty`, FFI |
| `kubona-ifc-core` | 1 | Pure Blood deterministic information-flow taint lattice (9/9 Rust `ifc-core` test parity) | Pure Blood (`caps: []`) |
| `kubona-qir-core` | 1 | Pure Blood QASM 2/3 → QIR BaseProfile LLVM IR compiler library (`caps: []`) | Pure Blood (`caps: []`) |
| `kubona-qir-cli` | 1 | Standalone drop-in CLI for `KUBONA_CORE_ENGINE=blood` / `KUBONA_QIR_CORE` (100 random circuits + 10k-gate stress fuzz exact match, `1.20x` Rust speed) | `.Env`, `.Fs`, `.Stdio` |
| `kubona-bioalign-core` | 1 | Pure Blood BioAlign v2 structural alignment library (`caps: []`, Kabsch, lDDT-Cα, Dali S, 2M CP, hinge DP, motif, 3Di) | Pure Blood (`caps: []`) |
| `kubona-bioalign-cli` | 1 | Standalone drop-in CLI for `KUBONA_CORE_ENGINE=blood` / `KUBONA_BIOALIGN_BIN` (`1mbo.cif` vs `1ash.cif` parity `<= 1e-6`, `1.00x` Rust speed, 25/25 `test_bioalign.py`) | `.Env`, `.Stdio` |
| `kubona-verify` | 1 | Exhaustive `pkg/verify` formal proofs (all 4 models: `Q-59` budget hold & ceiling, keyring custody irreversibility, UCAN tenant isolation & attenuation monotonicity, Go/Blood single-writer `flock` mutual exclusion & hash chain) + `SimDisk`/`SimFs` power-loss crash-consistency property tests | Test-only (`caps: []`) |
| `kubona-analytics` | 5–6 | Pure-Blood Apache Parquet (`pkg/parquet`, preserving schema-36/37 NULL QEC metrics), deterministic Mermaid SVG 1.1 / ASCII provenance DAGs (`pkg/mermaid`), zero-browser 300/600-DPI analytic AA SVG→PNG figure rasterizer (`pkg/svg` + `pkg/image`), native `pkg/pdf` structural preflight, `pkg/bibtex`, and step/memory-bounded Lua 5.1 sandbox (`pkg/lua`) | Pure Blood (`caps: []`) |
| `kubona-visual` | 6 | 4 scientific WGSL shaders (`orbital_density`, `epistemic_orb`, `qec_ler_terrain` NULL-masked, `bioalign_contact`) compiling to WebGPU WGSL + macOS Metal 3.x MSL + deterministic CPU PNG (`pkg/shader` + `pkg/image`), WCAG 2.1 AA/AAA contrast (`pkg/color`), OpenPBR 1.0 catalog (`pkg/materials`), and analytic-gradient noise (`pkg/noise`) | Pure Blood (`caps: []`) |
| `kubona-scene` | 6 | `anomalyco/bleed`-style bidirectional Human + AI MCP visual scene graph (canonical SHA-256 `evidence_id`, camera, shader overrides, QIR wire-cuts, BioAlign residue focus, annotations, deterministic PNG snapshot) | Pure Blood (`caps: []`) |
| `kubona-cinema` | 6 | `anomalyco/bloodshot`-style 4D Flight Recorder cinema (`pkg/timeline`, `pkg/motion`, `pkg/ffv1` lossless RGBA8 video, `pkg/image` PNG/GIF89a contact strips) + opt-in muted-by-default deterministic WAV convergence sonification | Pure Blood (`caps: []`) |
| `kubona-studio` | 6 | Optional `< 2 MB` (`1.5 MB` arm64) native GPU desktop scientific workstation (`pkg/ui` + `pkg/ui/kit` + `motion.REFLOW`) targeting macOS Metal & Linux Vulkan (`wgpu-native`) with headless `ui.Window.headless(.Dark)` CI verification | `.Clock`, `.Env`, `.Fs`, `.Stdio`, `ui` |
| `kubona-wasm` | 5 | Wasm32 (`wasm32-unknown-unknown --emit cdylib`) browser compute module (`191 KB` `kubona_compute.wasm`) exporting QIR, BioAlign v2 TM-score, canonical JSON, and IFC checks, wired into the Observatory Console via `platform/console/src/lib/blood-wasm.ts` | Pure Blood (`caps: []`, `ffi: kubona_wasm_*`) |
| `kubona-mcp` | 2/5/6 | Native Blood MCP stdio JSON-RPC gateway (`pkg/mcp`) exposing **113 tools** (17 native Blood tools incl. 7 `bleed`-style live visual canvas/cinema tools + all 96 reviewed Python catalog tools from `platform/contracts/mcp-catalog.json` proxied over `0600` UDS with optional schema-37 audit logging) | `.Clock`, `.Env`, `.Fs`, `.Net`, `.Process`, `.Random`, `.Scheduler`, `.Stdio`, AWS-LC + SQLite FFI |
| `kubona-tui` | 2/6 | HPC SSH Flight Recorder (`pkg/tui`) with interactive panels, `--url <base_url>` live HTTP telemetry, `--snapshot` headless CI mode, live PQC `0x11EC` probe, and inline **Kitty Graphics Protocol** (`--graphics=kitty`) + ANSI TrueColor half-block (`--graphics=braille`) shader rendering | `.Clock`, `.Env`, `.Fs`, `.Net`, `.Process`, `.Random`, `.Scheduler`, `.Stdio`, `.Tty`, AWS-LC FFI |
| `kubona-api` | 4–5 | **`kubonad-blood` v1.0.0** native HTTP/SSE control-plane daemon (`pkg/http`, **233/233 (100.0%) native Go route patterns** across 284 method+path registrations, enforced by `scripts/blood-route-parity.py --strict`, plus opt-in `KUBONA_GO_UPSTREAM_URL` Strangler fallback) with lock-free atomic rate limiter (`429 Retry-After`), fail-closed non-loopback plaintext guard, per-route body caps, security headers, CycloneDX 1.7 CBOM policy, dual-signed checkpoints, `PRA-01`–`PRA-24`, 5-persona Collective Tribunal, Dynamic Campaign Synthesizer & notebooks, auth sessions, tenants & lab members (`lower(pubkey_hex)` unique index), UCAN/tenant grants, x402 `402` challenge, dual `Ed25519+ML-DSA-65` mandates, Standard Webhooks v1a Ed25519 verification, Co-Design/QEC `NULL`-preserving routes, BioAlign CAS/fetch/conjectures/Table D lint, Prometheus `/metrics`, `/api/openapi.json`, `/.well-known/agent.json`, `/llms.txt`, `/api/wasm/kubona_compute.wasm`, UDS Python scientific solvers, OpenCode Go autonomous research, Parquet/Mermaid/Lua analytics | `.Clock`, `.Env`, `.Fs`, `.Net`, `.Process`, `.Random`, `.Scheduler`, `.Stdio`, `.Tty`, FFI |

## Engineering Bar

- **Trap-free production code:** Use checked arithmetic and `.get(i)?` on untrusted indices; deploy binaries with `RLIMIT_CORE=0` and `BLOOD_RT_SCRUB=1`.
- **No unaudited crypto:** Never import `tls.Unaudited` or `pkg/http` keyed-BLAKE3 signed cookies; all cryptographic operations route through `kubona-crypto` (enforced by `scripts/blood-crypto-audit.sh`).
- **Bidirectional storage parity:** `TestGoBloodSchema37BidirectionalHandoff` and `TestGoBloodSchema37CrossOpenSoak1000Plus1000` verify Go `kubonad` and Blood `kubonad-blood` share schema-37 SQLite files seamlessly across 2,000 mixed writes (`PRAGMA integrity_check = ok`, `PRAGMA foreign_key_check` clean, SQL `NULL` QEC metrics preserved).
- **Zero scientific regression:** Python scientific solvers (`PySCF`, `Qiskit`, `Stim`, `RDKit`, `BioAlign`, `IBM Heron`) and `Lean 4` containers remain behind versioned contracts verified on every CI run.
