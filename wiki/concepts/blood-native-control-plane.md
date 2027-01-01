---
type: concept
name: Blood Native Control Plane & Compute Kernel
date: 2026-12-31
updated: 2027-01-01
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

1. **Public `OPENSSL_EXPORT` AWS-LC PQC facade only (`platform/blood/kubona-crypto/` + `kubona-archivalsign/`):**
   Wraps AWS-LC `v5.19.0-1` using 100% public exported APIs for TLS 1.3 `X25519MLKEM768`
   (`0x11EC`), RFC 9935 ML-KEM-768 hybrid envelopes, `.kbenv` backup envelopes, sealed
   `enc:v2` `0600` keyring custody, RFC 9964 ML-DSA-65 signatures, and schema-33 dual
   `Ed25519+ML-DSA-65` signing. Archival FIPS 205 `SLH-DSA-SHA2-128s` co-signing lives in
   isolated `kubona-archivalsign` (`OpenSSL 3.5+`). Blood's unaudited `tls.Unaudited` and
   `pkg/http` keyed-BLAKE3 signed cookies are forbidden by `scripts/crypto-import-lint.py`
   (0 violations), `scripts/blood-crypto-audit.sh`, and CI.
2. **Bidirectional Go ↔ Blood schema-37 SQLite compatibility (`kubona-sqlite`, `kubona-ledger`, `kubona-jobs`):**
   Pure-Blood `pkg/bsqlite` rejects `auto_vacuum=INCREMENTAL` and expression indexes on Go
   schema-37 databases; Kubona therefore binds system `libsqlite3` via a narrow C FFI shim
   paired with POSIX `flock(<db>.lock)` single-writer discipline. Go `kubonad` and Blood
   `kubonad-blood` share schema-37 databases losslessly (`ledger_events`, schema-33
   `ledger_event_signatures`, `transparency_leaves`, `transparency_checkpoints`, schema-34
   `manuscript_artifacts`, nullable schema-36/37 `qec_runs`, `sessions`, `jobs`, `loops`, and
   `jobs_identity_immutable`/`jobs_outcome_unknown_nodelete` triggers), verified by
   `TestGoBloodSchema37BidirectionalHandoff` and `TestGoBloodSchema37CrossOpenSoak1000Plus1000`
   (1,000 Go + 1,000 Blood mixed writes) in `platform/core/pkg/ledger/blood_handoff_test.go`.
3. **Byte-exact provenance, epistemic & UCAN codecs (`kubona-canonical`, `kubona-grammar`, `kubona-ucan`, `kubona-research`):**
   `kubona-canonical` (`caps: []`) enforces fail-closed `NaN`/`Inf` rejection, lexicographic
   key ordering, and raw UTF-8 matching `platform/contracts/evidence-vectors.json`.
   `kubona-grammar` (`caps: []`) validates `kubona.chemistry.problem/v1` and BioAlign v2
   epistemic invariants fail-closed. `kubona-ucan` (`caps: []`) preserves IEEE-754 float64
   (`0xfb`) for IPFS DAG-CBOR UCAN 1.0 CIDv1 parity. `kubona-research` (`caps: []`) encodes
   `PRA-01`–`PRA-24`, double-computed replay-verified `kubona.pra.receipt/v1` sealing,
   Table D wet-lab overclaim linting, and typed BioAlign conjectures.
4. **Trap-free production discipline & hardened deployment:**
   Because uncaught Blood traps abort the process (`exit 101`), production binaries deploy
   non-root (UID `1000`), `--read-only`, `--cap-drop ALL`, `no-new-privileges`, `RLIMIT_CORE=0`,
   and `BLOOD_RT_SCRUB=1` (`platform/docker/Dockerfile.kubonad-blood`,
   `platform/docker/compose.blood.yml`).
5. **Formal verification & crash-consistency proofs (`kubona-verify`):**
   All 4 exhaustive `pkg/verify` state-machine models are proven (`Q-59` budget holds,
   keyring custody irreversibility, UCAN tenant isolation & attenuation monotonicity, and
   Go/Blood single-writer `flock` mutual exclusion & hash chain), alongside `SimDisk`/`SimFs`
   power-loss crash-consistency property tests.

## Phased implementation status (Phases 0–5 implemented & dual-rail verified)

Live workspace package and test counts are tracked automatically in `docs/repo-counts.md`
(`scripts/repo-counts.py --check`). All engineering deliverables across Phases 0–5 live in
`platform/blood/` (26 packages):

- **Phase 0–1 (Deterministic cores, PQC & contracts):** `kubona-canonical`, `kubona-grammar`,
  `kubona-ucan`, `kubona-proto`, `kubona-sqlite`, `kubona-crypto`, `kubona-archivalsign`,
  `kubona-verify`, `kubona-ifc-core`, `kubona-qir-core`/`kubona-qir-cli`, and
  `kubona-bioalign-core`/`kubona-bioalign-cli` behind unified `KUBONA_CORE_ENGINE=blood|rust|python`.
  `scripts/blood-core-bench.py` verifies 100 random circuits + 10,000-gate stress QIR fuzz
  exact parity (Blood `1.20x` Rust speed) and real `1mbo.cif` vs `1ash.cif` BioAlign v2
  numerical parity (`<= 1e-6`, Blood `1.00x` Rust speed).
- **Phase 2 (AI edge & operator TUI):** `kubona-llm`/`kubona-llm-cli` (6 BYOK/local providers
  including OpenCode Go `deepseek-v4.1-flash`, live `text/event-stream` SSE streaming, and
  `pkg/decimal` cost accounting), `kubona-mcp` (10 native Blood tools + all 96 reviewed Python
  catalog tools = 106 stdio JSON-RPC tools with `0600` UDS proxy), and `kubona-tui` (interactive
  HPC SSH flight recorder with live `--url` HTTP telemetry + `0x11EC` probe).
- **Phase 3–4 (Control plane, research & 100% route parity):** `kubona-ledger`, `kubona-jobs`,
  `kubona-auth` (RFC 9964 `ML-DSA-65` + legacy `EdDSA` dual-verify, UCAN 1.0, RBAC, fail-closed
  OpenBao KV-v2 client), `kubona-research` (`PRA-01`–`PRA-24`, 5-persona Collective Tribunal,
  Dynamic Campaign Synthesizer, Section-13 human-gated metasearch), `kubona-bridge-client`/`cli`
  (all 20/20 `kubona.proto` RPCs + live server-streaming `StreamExperiment` over `0600` UDS),
  and `kubona-api` (`kubonad-blood` v1.0.0: **233/233 = 100.0% native Go route patterns** across
  284 method+path registrations, verified fail-closed by `scripts/blood-route-parity.py --strict`
  and standalone Go-off smoke in `scripts/blood-parity-check.sh`).
- **Phase 5 (Cutover drill, hardening, P3 audit bundle & Blood-native differentiators):**
  Dual-rail shadow replay + timed atomic cutover (`0.16 s` Go→Blood) and instant rollback
  (`0.16 s` Blood→Go) on a shared schema-37 DB (`scripts/blood-shadow-diff.py`), lock-free
  atomic sliding-window rate limiter (`429 Retry-After: 60`), fail-closed non-loopback
  plaintext guard, **1,024/1,024 concurrent SSE streams** (`0.45 s`, `2,278 streams/s`,
  `p95=57.0 ms` via `scripts/blood-sse-load-bench.py`), native `--emit cdylib` in-process
  Python `ctypes` parity (`326.1 KiB`, `0.0014 ms/call` via `scripts/blood-cdylib-check.py`),
  hardened gVisor `runsc` container verification in the macOS Lima VM, pure-Blood Apache
  Parquet + Mermaid SVG 1.1 + bounded Lua 5.1 (`kubona-analytics`), Wasm32 browser compute
  (`kubona-wasm` → `191 KB` `kubona_compute.wasm`, wired into `BioAlignStudio.tsx` via
  `GET /api/wasm/kubona_compute.wasm` with `0.0 KiB` bundle growth), RFC 8032 / NIST SP 800-38D
  / NIST FIPS 203 AWS-LC facade vectors, repeatable P3 audit evidence bundle
  (`scripts/blood-p3-audit-bundle.sh`), and upstream Blood C2SP/Wycheproof 53-suite replay
  (`C2SP/wycheproof@cb2308fa`: `15,068` vectors passed, `0` failed).
- **Phase 6 (Visual intelligence, GPU shaders, 4D cinema & multi-surface interfaces — `VIS-01`–`VIS-08`):**
  Added 4 pure-Blood/native visual packages (`kubona-visual`, `kubona-scene`, `kubona-cinema`,
  `kubona-studio`, bringing `platform/blood/` to 30 packages): 4 scientific WGSL shaders
  (`orbital_density`, `epistemic_orb`, `NULL`-masked Cividis `qec_ler_terrain`,
  `bioalign_contact`) compiling to WebGPU WGSL + macOS Metal 3.x MSL + deterministic CPU PNG
  with WCAG 2.1 AA contrast checking (`pkg/color`), zero-browser Mermaid→SVG→PNG figure
  rasterization (`pkg/svg` + `pkg/image`) + native `pkg/pdf` structural preflight + `pkg/bibtex`,
  `anomalyco/bleed`-style bidirectional Human/AI MCP live scene graph (`kubona-mcp` expanded
  `106 → 113` tools + `/api/visual/scene/stream`), `anomalyco/bloodshot`-style lossless FFV1
  RGBA8 & PNG/GIF89a 4D Flight Recorder cinema (`pkg/timeline` + `pkg/ffv1`), lazy Console
  WebGPU/CPU integration (`BloodShaderViewport.tsx` + `blood-visual.ts` with `0.0 KiB`
  first-load bundle growth), `kubona-tui` v2 inline Kitty Graphics Protocol APC + TrueColor
  half-block SSH rendering, optional `1.5 MB` native Metal/Vulkan `kubona-studio` workstation
  verified via `ui.Window.headless(.Dark)`, and muted-by-default WAV convergence sonification,
  gated in CI by `scripts/blood-visual-check.sh`.
- **Remaining external non-code gates before Go/Rust retirement:** Windows WSL2 host
  validation on a Windows machine (`REM-08` 3/4 hosts verified: macOS native, Linux x86_64 CI,
  and macOS Lima gVisor `runsc` VM) and the 14-day wall-clock green hosted CI soak + operator
  cutover signoff (`REM-11`) before retiring `platform/core/` Go and `platform/crates/` Rust.
