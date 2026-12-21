---
type: concept
name: Audit Topology & Live Verification Map
date: 2026-10-21
updated: 2026-12-20
tags: [architecture, diagram, deployment, verification, audit]
sources: [source-architecture-paper, source-gap-analysis-plan, source-llm-circuit-codesign-2026]
status: living
---

# Audit Topology & Live Verification Map

> ⚑ **Correction (2026-12-20, live-audit remediation):** current edge is
> **225** route patterns / **299** OpenAPI paths / **357** operations on
> ledger schema **37**, with **9** MCP servers / **96** tools (including
> `crypto_audit` and default-off `literature`), **62** Go packages / **1,597**
> Go tests, **313** Python + **10** bridge test files, **239** console files /
> **1,365** cases, and **36** Rust tests. Production MCP uses explicit
> least-privilege service scopes with background token rotation; the gateway
> is reachable in Compose with the loopback Host alias and per-probe discovery
> diagnostics. The live Compose deployment still needs the L-04 preserve/
> deploy/check step; see [[live-audit-remediation-plan-2026-12-20]].
>
> **Previous correction (2026-12-17, `471c1457` on `origin/develop` and
> `origin/main`):** edge was **200** route patterns / **234** OpenAPI
> paths / **362** operations on ledger schema **37**, with **9** MCP servers /
> **69** tools (including `crypto_audit` and default-off `literature`), **60**
> Go packages / **1,553** Go tests, **269** Python + **10** bridge test files,
> **235** console files / **1,318** cases, and **36** Rust tests. Default
> compose services are `bridge`, `preflight`, `kubonad`, `mcp`, and `console`;
> opt-in profiles are `backup`, `qec-worker`, `sandbox`, `tls-proxy`, and
> `openbao`, with `compose.sandbox.yml` as the sandbox overlay and the dormant
> pgvector sidecar in the separate `docker-compose.hindsight.yml`. The Mermaid
> topology below was refreshed **2026-12-17**. Hosted CI `49986085194` and
> Console E2E `49986085261` are green on `main`; develop `49984342741` /
> `49984342891` are green at the same commit; live `kubona-prod` was verified
> healthy at `471c1457` on existing volumes with hybrid `.kbenv` backups and
> ML-DSA-65 OAuth issuance verified. The authenticated 2026-12-13 live audit passed
> 71/71 functional E2E and 22/22 surface probes. See
> [[production-completion-and-live-audit-2026-12-13]] and
> [[post-quantum-cryptography-guide]].
>
> ⚑ **Cross-platform sandbox note (2026-12-17):** the opt-in `sandbox` profile
> needs a Linux host/VM advertising gVisor `runsc` (Lima/Colima Linux VM on
> macOS; dedicated WSL2 distro on Windows). Docker Desktop direct is explicit
> development `runc` fallback only and has no gVisor kernel boundary;
> `scripts/sandbox-host-check.sh` reports runtime availability and OS-specific
> remediation. See [[cross-platform-sandbox-hosts]].
>
> **Previous correction (2026-12-16, `994ebf84` on `origin/develop`):** the
> edge was **200** route patterns / **234** OpenAPI paths / **280** operations
> on ledger schema **35**, with **9** MCP servers / **69** tools. Compose added
> optional `openbao`, `backup` (hybrid `.kbenv` default in live), `tls-proxy`
> (Caddy TLS 1.3), `sandbox`, `qec-worker`, and Hindsight profiles. Hosted CI
> `49883522439` and Console E2E `49883522461` were green at `994ebf84`;
> live `kubona-prod` (kubonad/bridge/console/mcp/backup) was healthy on
> existing volumes with hybrid backups and ML-DSA-65 OAuth issuance verified.

> **What this page is.** The deployment topology as *verified live* on
> 2026-10-29 — which process listens where, which rail executes which
> language, what the browser can and cannot reach, and where the audit
> proved failure. Companion to [[platform-architecture-diagram]] (the
> design-side map, current snapshot 2026-12-17): this page records the *wiring
> as probed*, including the gaps. Refresh duty: re-verify after any
> compose/Dockerfile/port/auth change — a stale map is worse than none.
> Evidence class: live `curl` against the compose stack and isolated local
> rails (`--db /tmp/…`, host bridge + UDS socket), plus the 2026-10-29
> governed live-QPU probe (estimate→reserve→cancel→settle, ledger-sealed).
>
> **Update (2026-11-29):** the Mermaid topology was refreshed for the M1–M4
> QEC/lab stores (`qec_runs`, `lab_claims`/`lab_disputes`, `lab_tasks`/Blackboard,
> checkpoints), the current console surfaces, and the bridge QEM/Stim rail. A
> pre-existing parse error in the local-dev edge label (unquoted parentheses) was
> fixed; both wiki Mermaid blocks now render under `@mermaid-js/mermaid-cli` 12.2.0.

> **Update (2026-11-28):** `kubonad` serves **179** route patterns (**206**
> OpenAPI paths, **245** operations) on ledger schema **22**; the edge adds the
> QEC discovery rail (`/api/qec/runs`, `/have-we-tried`, `/notebook`,
> `/spool/ingest`, `/report-lint`, `/claims`, `/disputes`) and the multi-agent
> lab (`/api/lab/board`, `/api/lab/tasks`, `/api/lab/tasks/lease`,
> `/api/lab/cycle`, `/api/sessions/context/restart-drill`,
> `/api/memory/lessons/reconcile`). No new ports or compose services; the
> topology below remains the verified deployment wiring.

> **Update (2026-11-18):** `kubonad` serves **156** route patterns; console
> contracts are **191** modeled / **16** client-only / **0** unmodeled across
> **166** OpenAPI paths / **165** schemas; raw-palette debt is **0** and the
> ledger schema was **15** at that snapshot (now **36** as of 2026-12-17). The edge adds the oversight rail (`/approvals`,
> `/tool-approvals`, `/receipts`, `/agentic/digest`,
> `/autonomy/history|rollback`, `/tenants/agentic-default`) and the derived
> notification inbox. The Lean comparator is **not a compose service**: it runs
> on demand in the pinned sandbox and its signed attestation is POSTed to
> `/api/sessions/{id}/formal-verifications` (live proof: event 780, 2026-11-18;
> see `docs/lean-comparator-runbook-2026-11-18.md`).
>
> **Update (2026-11-11, `kubona-live` Compose stack; historical):**
> - **Edge & Contracts:** `kubonad` serves **141** HTTP routes (adding
>   session-scoped `GET/PUT /api/workbench/view` viewport persistence and
>   campaign-scoped `replan.go` filtering); Console contract coverage stands at
>   **144** modeled / **14** client-only / **0** unmodeled (`131` OpenAPI paths,
>   `123` schemas), with `console-token-lint.mjs` held at **14** baseline
>   occurrences across `Dark graphite` / `Light paper` themes.
> - **Console UX & Live Verification:** Rebuilt `kubona-live` passed visual and
>   Playwright E2E verification (`runtime-budget.spec.ts`, `stream-invalidation.spec.ts`,
>   `a11y.spec.ts`, `workbench-a11y.spec.ts`, `console.spec.ts`), confirming
>   non-blocking `Experiment & Discovery Lab` drawer (`Cmd+E`), direct
>   `SpatialCanvas` molecule view, SSE `pendingRefresh` queuing, and mobile
>   `390×844` overlay inspector ergonomics.
>
> **Update (2026-11-10, `kubona-live` Compose stack @ `de3428c` / `119749e`):**
> - **Live services verified `(healthy)`:** `kubona-live-bridge-1` (`UDS`),
>   `kubona-live-kubonad-1` (`127.0.0.1:8080`, `140` HTTP routes, compiled
>   `qir-core` bundled at `/usr/local/bin/qir-core`), and `kubona-live-console-1`
>   (`127.0.0.1:3000`, `142` modeled / `14` client-only / `0` unmodeled
>   contracts).
> - **Fresh `kubona-state` volume:** preflight exits 0; live `spin_chain` and
>   `thermodynamic_limit` DMRG jobs (`N=16`, `chi=32`, fixed `TNLinearOperator`)
>   completed in compose with `experiment-result-v1` schemas and signed/hash-chained
>   `result_receipt` records (`2026-11-10`).
> - **`F-006` superseded:** `/api/fidelity` (`server.go:handleFidelity`) routes
>   through `EvaluateAdmissionFloorOnly` with `probe_run:false` (no hardcoded
>   0.94 probe), and `api.Server` now shares its live `FidelityGate` pointer
>   with `jobs.Runner` so `POST /api/fleet/calibration/refresh` updates job
>   admission directly (`de3428c`).
> - **Live IBM `ibm_fez` acceptance (`docs/live-qpu-2026-11-09.md`):** SPSA HILO
>   VQE, ZNE VQE, active-space LiH, HILO QAOA, and `spin_chain_hardware`
>   completed end-to-end on Open Plan (`$0.00`) over the fresh volume;
>   `claimable:false` holds honestly.
>
> ⚑ Update (2026-10-30, local-first production): the supported compose is
> loopback-only (`127.0.0.1:8080` / `127.0.0.1:3000`), read-only services with
> dropped caps, and the checked-in `scripts/local-deployment-check.sh` proves
> no public listener. Live proof: stack up on a fresh volume, health/ready/
> console green, check exit 0. The console/bridge/kubonad are container-
> internal `0.0.0.0`; the host binding is the boundary. C5b added a
> session-scoped `POST /api/codesign/rerun` (BYOK estimate, no QPU-cap debit,
> sealed `trial`), and the bridge gained a stateless `spec` op. B4 remains
> local diagnostics by default: no telemetry leaves the host; Sentry/OTLP
> are opt-in only.

```mermaid
flowchart TB
    subgraph BROWSER["Operator machine (browser)"]
        UI["console :3000<br/>Next.js 16 / React 19<br/>sessions, workbench, oversight surfaces"]
        AGENT["External AI agents<br/>MCP Streamable HTTP :8123<br/>stdio or legacy /rpc"]
    end

    subgraph TLS["Optional tls-proxy profile (Caddy)"]
        CADDY["Loopback TLS 1.3 only<br/>:8443 API · :3443 Console · :8444 MCP<br/>X25519MLKEM768 · operator certs"]
    end

    subgraph DOCKER["compose.prod.yml — kubona-prod (default services)"]
        CONSOLE["console :3000<br/>127.0.0.1:3000 static Next.js bundle<br/>no secrets baked"]
        KUBONAD["kubonad :8080<br/>127.0.0.1:8080 · 227 routes · schema 37<br/>bearer/session/OAuth/opaque token auth<br/>jobs · governance · research · QEC/lab · missions<br/>ledger · transparency · dual signatures"]
        BRIDGE["bridge UDS only<br/>unix:///run/kubona/bridge.sock<br/>no TCP listener in production<br/>Qiskit 2.6.2 / Aer 0.18.4 / Runtime 0.52.1<br/>PySCF · PennyLane · Stim · RDKit · quimb · QEM"]
        MCPGATE["mcp :8123<br/>127.0.0.1:8123 slim kubona/mcp:prod<br/>9 servers / 96 tools · rotating scoped token<br/>/mcp profiles + legacy /rpc"]
        PREFLIGHT["preflight one-shot<br/>ledger chain/schema + backup + CBOM gate<br/>must exit 0 before kubonad"]
        STATE["kubona-state volume<br/>kubona.db SQLite WAL schema 37<br/>tokens/principals · sealed keys"]
        BACKUPVOL["kubona-backups volume<br/>hybrid .kbenv verified backups"]
        SOCKVOL["bridge-sock and sandbox-sock volumes<br/>UDS IPC only"]
    end

    subgraph OPT["Optional profiles / external rails"]
        BACKUP["backup profile<br/>kubonad backup-loop"]
        OPENBAO["openbao profile :8200<br/>PebbleDB · AppRole · KV-v2 leases"]
        QECW["qec-worker profile<br/>kubona/qec-runner:prod network-none job"]
        SANDBOX["sandbox profile or compose.sandbox.yml<br/>sandboxd broker -> Docker socket<br/>gVisor runsc kubona-quantum-runner:1.2.0<br/>Linux host/VM on macOS/Windows"]
        LEAN["Lean sandbox outside compose<br/>default kubona-lean:4.34.1 comparator<br/>opt-in 4.36.0 comparator/check prover"]
        WITNESS["optional external witness<br/>kubonad witness serve"]
        PG["dormant pgvector sidecar<br/>docker-compose.hindsight.yml :5432"]
    end

    subgraph EXT["External egress (explicit opt-in)"]
        LOCAL["Local host engines via host.docker.internal<br/>oMLX :8787 · Ollama :11434 · LM Studio :1234 · Strata :47831"]
        CLOUD["HTTPS egress<br/>IBM Quantum / Quantinuum QPU · BYOK cloud LLM<br/>Atlas · OpenAlex/Lacuna · Hugging Face · Zenodo · webhooks"]
    end

    UI -->|HTTP/SSE loopback :8080| KUBONAD
    UI -->|same-origin config| CONSOLE
    AGENT -->|MCP Streamable HTTP :8123| MCPGATE
    CADDY -.->|tls-proxy profile| KUBONAD
    CADDY -.->|tls-proxy profile| CONSOLE
    CADDY -.->|tls-proxy profile| MCPGATE
    CONSOLE -->|NEXT_PUBLIC_API_URL loopback :8080| KUBONAD
    MCPGATE -->|Go API with owner-bound service token| KUBONAD
    MCPGATE -->|reads agent token store| STATE
    KUBONAD -->|gRPC over UDS| BRIDGE
    KUBONAD --> STATE
    BRIDGE --> STATE
    PREFLIGHT --> STATE
    PREFLIGHT --> BACKUPVOL
    PREFLIGHT -->|exit 0 gates boot| KUBONAD
    BACKUP -->|profile backup| STATE
    BACKUP -->|profile backup| BACKUPVOL
    KUBONAD --> SOCKVOL
    BRIDGE --> SOCKVOL
    KUBONAD -.->|secret leases| OPENBAO
    BRIDGE -.->|secret leases| OPENBAO
    KUBONAD -.->|sandbox UDS| SANDBOX
    KUBONAD -.->|local LLM/embedding calls| LOCAL
    KUBONAD -.->|cloud LLM / Atlas / webhooks| CLOUD
    BRIDGE -.->|QPU dispatch| CLOUD
    LEAN -.->|signed attestation /api| KUBONAD
    WITNESS -.->|checkpoint consistency| KUBONAD
    PG -.->|not wired; separate compose| KUBONAD
```

The Lean comparator runs outside this compose topology (Docker/Lima/WSL2/Linux,
one-shot, `--network none`; default `kubona-lean:4.34.1`, opt-in 4.36.0); it
enters only as a signed attestation through
`/api/sessions/{id}/formal-verifications`. The sandboxd broker runs only under
the opt-in `sandbox` profile or the `compose.sandbox.yml` overlay, requires a
Linux host/VM with gVisor `runsc` for the production boundary, and reports the
explicit weaker `runc` development fallback honestly.

## What the arrows proved (2026-10-29, live QPU probe + UDS cutover)

- **kubonad → bridge (UDS):** compose runs the bridge with NO TCP socket —
  `KUBONA_BRIDGE_SOCKET=/run/kubona/bridge.sock` on a shared volume, TCP
  refused in `KUBONA_ENV=production`, kubonad dials the same socket
  (`--bridge` flag removed; env takes precedence over the localhost
  default). Proven live both directions: UDS boot + `channel_ready` OK,
  TCP-in-prod refuses fail-closed.
- **Governed live QPU run (2026-10-29):** 100-shot Bell via `ibm_fez`
  (least_busy): tenant → admin → session ($10 ceiling) → reviewer mandate
  → dry-run estimate ($8.000568) → dispatch with mandate + idempotency key
  → queued ~1h → cancelled via governed API with vendor recall confirmed.
  Settlement $8.000568 → $0.00 on both rails, ledger-sealed (`job_settled`);
  calibrated-subgraph guard recorded physical 146/147, max readout 0.29%.
  The probe caught one real bug first: Go minted fractional-expiry mandates
  the Python rail correctly refused — fixed at the mint (whole-second
  canonical), pinned both rails.
- **Load proof (local handler, not prod):** `scripts/load-flight-recorder.sh`
  against a throwaway kubonad: soak p50 3.6/p99 9.2ms, burst p50 5.8/p99
  76.7ms, 0 errors over 1000 fetches.

## What the arrows proved (2026-10-21)

- **Console → kubonad:** 78 distinct console call paths, zero hit a
  missing backend route (exhaustive cross-check). Bearerless writes 401,
  wrong token 401, plain token on admin rails 403 with envelope mismatch.
- **kubonad → bridge (compose):** krylov/mitigation/qir live through gRPC;
  bridge kill → labeled classical fallback + recovery (no hangs).
- **kubonad → venv (compose): ABSENT** — F-001. The same rails work on the
  local rail (venv present): TQ golden, evaluate valid/invalid (+
  `failure_details` recipes), frontier best-pick, batch, budget union
  bound, families lineage, packs, discovery pipeline.
- **kubonad → Strata:** chat stream, 4-turn tribunal (template fallback when
  LLM absent — contested, obligation open, coverage honest). Turn output
  capped at 1500 tokens (uncapped turns rambled past 90s and 300s ctx on
  the default stack; CompleteCapped + min(operator ceiling, cap)). Wired
  turns name the session id verbatim (before: every session-scoped tool
  call failed "unknown session" and contested the run). Consensus TRUE
  proven live (Strata iq3_s, all facets authored, all tools OK). Mesh
  route qualifies bare default-model IDs ("iq3_s" → "strata/iq3_s";
  before: misrouted as omlx-cloud and refused for spend).
- **Spend honesty:** Strata (default provider) filed spend records and
  refused usage-omitted calls as "blind cloud spend" — fixed to the
  `IsLocalProvider` single home (client x4 + server `recordLoopSpend` +
  copilot `engineNotice` hint + cost-test local list).
- **Browser truth:** first paint 0 console errors / 0 failed requests; all
  6 surfaces + 3 arena tabs render; full chat→tribunal→launch→COMPLETED
  job loop through the UI; kill-banner on backend loss; honest refusals
  for HF search, agent register, settings save, mesh route, chat without
  model. Found visually: radar false-OFFLINE, recorder "Iteration 15 of
  7", orb text upside-down mid-cycle (rotation keyframes), unnamed QIR
  copy button — all fixed and re-verified with screenshots.

## Node evidence

- Compose: `platform/docker/compose.prod.yml` (kubonad WITHOUT `--bridge`
  flag; `KUBONA_BRIDGE_SOCKET=/run/kubona/bridge.sock` on both services;
  `bridge-sock` volume; `KUBONA_ALLOW_PLAINTEXT=1` in-network only).
- Routes: 141 `s.route(` in `platform/core/pkg/api/server.go` as of `2026-11-11`
  (adding `/api/workbench/view`; previous counts: 140 at `2026-11-10`, 121 at
  `2026-10-29`; authoritative counts generated in `docs/repo-counts.md`).
- Radar: kubonad dials `KUBONA_BRIDGE_SOCKET` (unix) when `--bridge` is at
  its localhost default (`cmd/kubonad/main.go`); `SetBridgeAddr` kept for
  explicit overrides.
- Python exec: `runBridgePython` + `findPythonVenv`
  (`server.go:6008-6076`); kubonad image has no python
  (`platform/docker/Dockerfile.kubonad`).
- LLM: `pkg/llm/client.go` (`CompleteCapped`, spend silence via
  `IsLocalProvider`), `pkg/llm/cost.go`, `pkg/agents/collective.go`
  (4-turn tribunal, `tribunalTurnMaxTokens = 1500`, coverage-gated seal).
- Console honesty: `lib/api.ts` (throw-on-refusal for HF + agent
  create), `CognitiveMesh.tsx` (in-modal `role=alert`), `globals.css`
  (orb pulse without rotation), `FlightRecorder.tsx` (milestone label),
  `FleetRadar.tsx` (bridgeAddr probe display).
- Local-first ingress: `platform/docker/compose.prod.yml` (loopback ports,
  read-only, cap-drop, log rotation) and
  `scripts/local-deployment-check.sh` (public-listener refusal).
- C5b rerun: `platform/core/pkg/api/codesign_rerun.go` (session-scoped,
  idempotent, BYOK guardrail), `platform/bridge/codesign_ops.py` (`spec`),
  and `docs/llm-proposer.md`.

## Refresh checklist (after any topology change)

1. `docker compose up --build -d` + smoke matrix (health/ready/config).
2. Re-run route sweep + console cross-check (scripts in `/tmp` notes).
3. Re-screenshot all 6 surfaces + arena tabs (Playwright).
4. `python3 scripts/wiki-lint.py --strict` must stay clean.

Related: [[platform-architecture-diagram]] · [[frontend-backend-ui-ux-audit]]
· [[implementation-gaps]] · [[evaluator-guided-circuit-codesign]] ·
[[local-simulation-test-scenarios]] · [[circuit-codesign-ux-plan]] ·
[[multimodal-mission-control-and-custom-agents]]
