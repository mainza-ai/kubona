---
type: concept
tags: [architecture, diagram, implementation, tripartite]
date: 2026-10-12
updated: 2026-12-20
status: living
sources: [source-frontier-repo-audit-2026]
---

# Platform Architecture Diagram

> ⚑ **Current snapshot (2026-12-20, live-audit remediation L-01…L-11).**
> `develop` now carries **225** HTTP route patterns, **299** OpenAPI paths /
> **357** operations, **62** Go packages / **1,597** Go tests, **313** Python
> test files (+10 bridge), **239** console test files / **1,365** cases, **36**
> Rust tests, **9** MCP servers / **96** tools, **213** wiki pages, ledger
> schema **36**. Production MCP service scopes + background token rotation,
> route-complete OpenAPI coverage, local-LLM Host alias + probe diagnostics,
> offline chemistry claim policy/publication self-check, stale-calibration
> fidelity refusal/alias resolution, typed eval readiness, and quiet anonymous
> Console are landed; see [[live-audit-remediation-plan-2026-12-20]]. L-04 live
> deployment reconciliation remains the operator/live step. Mermaid labels
> below refreshed for these counts.
>
> **Previous snapshot (2026-12-17, `471c1457` on `origin/develop` and
> `origin/main`).** `mainza-ai/kubona` @ `471c1457`: **200** HTTP route
> patterns, **234** OpenAPI paths / **280** operations, **60** Go packages /
> **1,553** Go tests, **269** Python test files (+10 bridge), **235** console
> test files / **1,318** cases, **36** Rust tests, **9** MCP servers / **69**
> tools, ledger schema **36** (dual signatures + Merkle transparency, manuscript
> artifact at-rest envelope metadata, optional SLH-DSA archival checkpoint
> co-signatures, nullable non-shot `qec_runs` LER/CI metrics). The background
> lab worker (`/api/ops/lab-worker`) registers `review_followup` and
> `qec_schedule_rank` executors and exposes per-type queue health (K-06/K-07
> closed). Hybrid TLS proxy (`tls-proxy` profile), OpenBao profile, external
> witness, and RBAC-safe crypto audit surfaces are in the tree. Default
> compose services are `bridge`, `preflight`, `kubonad`, `mcp`, and `console`;
> opt-in profiles are `backup`, `qec-worker`, `sandbox`, `tls-proxy`, and
> `openbao`, with `compose.sandbox.yml` as the sandbox overhang. The Mermaid
> diagram below was refreshed **2026-12-17** against this commit. Hosted CI
> `49986085194` and Console E2E `49986085261` are green on `main` at
> `471c1457` (develop runs `49984342741` / `49984342891` also green); live
> `kubona-prod` was verified healthy at `471c1457` on existing volumes with all
> five containers healthy. Earlier snapshots below are retained as history; use
> this block and `docs/repo-counts.md` for current counts.
>
> ⚑ **Cross-platform sandbox note (2026-12-17):** `sandboxd` runs Linux runner
> images under gVisor `runsc`; macOS/Windows hosts run the same Compose stack
> in a Linux VM (Lima/Colima on macOS, WSL2 on Windows). Docker Desktop direct
> is explicit development `runc` fallback only, with no gVisor kernel
> boundary. See [[cross-platform-sandbox-hosts]] and
> `docs/local-deployment.md#cross-platform-hosts-macos--windows`.
>
> **Previous snapshot (2026-12-16, `994ebf84` on `origin/develop`).**
> `mainza-ai/kubona` @ `994ebf84`: **200** HTTP route patterns, **234** OpenAPI
> paths / **280** operations, **60** Go packages / **1,543** Go tests, **9** MCP
> servers / **69** tools, ledger schema **35**, **235** console test files /
> **1,315** cases. Hosted CI `49883522439` and Console E2E `49883522461` were
> green at `994ebf84`; the `2026-11-29` diagram was retained for history until
> this refresh.
>
> Earlier snapshots: `1fd130fd`/`8efa2330`/`90464f72` (2026-12-16 PQC passes),
> `0e19192a` (2026-11-29, schema 22, 179 routes),
> `fe31d1af` (2026-11-18), `1ca42121` (2026-11-14), `119749e` / `de3428c`
> (2026-11-10), `d6fff39` (2026-10-29), `86afb3a` (2026-10-21) — retained
> below and in [[log]].
>
> Design intent lives on the linked concept pages; this page records only what the
> prototype does today. **Refresh duty:** re-verify node-by-node after any slice that
> adds/removes a service, port, store — a stale map is worse than none.
>
> ⚑ **Node delta (2026-11-28, `develop` working tree; ledger schema 22):**
> - **Edge (`kubonad :8080`):** **179** HTTP route patterns (**208** OpenAPI
>   paths, **245** operations) — adds the QEC discovery rail
>   (`/api/qec/runs`, `/have-we-tried`, `/notebook`, `/spool/ingest`,
>   `/report-lint`, `/claims`, `/disputes`) and the multi-agent lab
>   (`/api/lab/board`, `/api/lab/tasks`, `/api/lab/tasks/lease`,
>   `/api/lab/cycle`, `/api/sessions/context/restart-drill`,
>   `/api/memory/lessons/reconcile`).
> - **Stores:** schema **22** — M1 `qec_runs`/notebook/checkpoints, M3
>   `lab_claims`/`lab_disputes`, M4 `lab_tasks`/typed Blackboard; content-addressed
>   artifacts and `RunManifest`; `kubonad replay <run_id>` is read-only.
> - **Console (`:3000`):** **Blackboard Lab**, **QEC Discovery Studio** (runs,
>   have-we-tried, notebook, claims/disputes, claim-scoped G4/G5, G7 signoff),
>   **Lab Claims Studio**, typed **Research Pipeline** graph, editable publication
>   drafts with lab-admin WebCrypto Ed25519 signoff, immutable signed manuscripts,
>   and a copilot settled-jobs context summary.
> - **Counts:** **48** Go packages (**1237** Go tests), **212** Python test files,
>   **168** console test files (**900** cases), **34** Rust tests, **7** MCP servers
>   (**54** tools), **171** wiki pages; `docs/repo-counts.md` is authoritative.
> - **QEM:** CDR (same-batch QWC + live 4×4 readout + `Z2` + ODR) solved model
>   adequacy and raw separation on 4/4 `ibm_fez` runs; **0.384519 RU / 19 s** remain.
>   Full evidence: [[hardware-validation-r2-2026-11-25]].

> ⚑ **Node delta (2026-11-20, `0fdba803` / `853a476e`):**
> - **Edge (`kubonad :8080`) & MCP (`:8123`):** `156` HTTP routes plus HTTP
>   RO-Crate 1.1 / W3C PROV-JSON / CRediT manuscript export
>   (`GET /api/sessions/{id}/manuscripts/{mid}/export`), operator-vs-tenant
>   auth split, signed `peer_review` & `manuscript_deleted` events, and
>   `compose.prod.yml` Streamable-HTTP `mcp` service (`127.0.0.1:8123`).
> - **Console (`:3000`):** `220` modeled / `16` client-only / `0` unmodeled
>   contracts (`188` OpenAPI paths, `191` schemas), **852** source cases across
>   **160** files (`304` Node + `549` Chromium runtime); added `ResearchPipelinePanel`,
>   `OversightGovernancePanel`, `PublicationPanel` verify/export/proofs, live
>   `MemoryPanel` retraction, `LabOpsPanel` tenant agentic default, restart-orphan
>   `sleeping` loop settlement (`POST /api/sessions/{id}/loops/settle`),
>   muted-by-default Attention Director audio, and `useDismissiblePopover`.
> - **Rust (`qir-core`):** **34** Rust tests (`25` `qir-core` + `9` `ifc-core`);
>   bounded 4 MiB input, `MAX_QUBITS=1024`, zero-size QASM3 guard, `pi`/`sdg`/`tdg`.

> ⚑ **Node delta (2026-11-18, `fe31d1af` + current working tree):**
> - **Edge (`kubonad :8080`):** `156` HTTP routes (`docs/repo-counts.md`).
>   The agentic oversight rail adds `/approvals` (reviewer edits + rejection
>   feedback), `/tool-approvals` (one-time argument-bound grants), `/receipts`
>   (reversible actions), `/agentic/digest`, `/autonomy/history|rollback`, and
>   `/tenants/agentic-default`; `/notifications` is a derived inbox over events
>   and obligations.
> - **Console (`:3000`):** `191` modeled / `16` client-only / `0` unmodeled
>   contracts (`166` OpenAPI paths, `165` schemas), **850** cases across
>   **159** files; raw-palette debt **0**, coupling **50/51**, forms **44/195**;
>   `transition-all` and arbitrary motion values are banned.
> - **Trust/contracts:** ledger schema **15**; plans persist `risk_categories`
>   and reviewer edits with undo snapshots; the error catalog holds **67**
>   codes and the shared event taxonomy **188** types.
> - **Formal verification:** `kubona-lean:4.34.1` (comparator v4.34.0 +
>   `lean4export` v4.34.0 + landrun v0.1.17) ran a live kernel proof
>   (`live_kernel_proven`, 0 `sorryAx`) and the API accepted the signed
>   attestation (event 780).

> ⚑ **Node delta (2026-11-14, `1ca42121`, earlier snapshot):**
> - **Edge (`kubonad :8080`):** `151` HTTP routes (`docs/repo-counts.md`),
>   including proposals (`/api/proposals`), run allowances
>   (`/api/run-allowances`, signed mint/atomic draw), loop parts and steering
>   (`/api/loops/{id}/parts`, `/steer`), claim provenance/evidence
>   (`/api/claims/{id}/provenance|evidence`), runtime skills (`/api/skills`)
>   and recorded evals (`/api/evals/llm`). The tool catalog carries the
>   read-only `load_skill` rail.
> - **Agent rails:** server-minted proposals bound to digest/basis; closed
>   job-need kinds; ledger-ordered run parts + queued steering; typed
>   claim-evidence rows and citation-checked numbers; run-scoped allowances;
>   the shared untrusted-output fence; LLM spend reservation; declared model
>   capabilities; `SKILL.md` runtime skills (names-only prompt); sha-pinned
>   decision evals with Brier/ECE and an opt-in `KUBONA_REQUIRE_LLM_EVAL` gate.
> - **Console (`:3000`):** `173` modeled / `14` client-only / `0` unmodeled
>   contracts (`149` schemas, `151` OpenAPI paths), **821** cases across **155**
>   files (including real-Chromium component tests). Role-named radius/type
>   scales with default Tailwind scales reset, zero arbitrary colour-var
>   utilities, per-route bundle budgets, import boundaries, and a
>   `transition-all` source ban. Settings exposes the body-free skill
>   catalogue/faults; ModelPicker shows evaluated/unevaluated/stale.
> - **Contracts:** tool catalog regenerated for `load_skill`; error catalog
>   holds **34** codes (proposal lifecycle + steering); raw-palette debt
>   baseline **1**.

> ⚑ **Node delta (2026-11-10, `119749e` / `de3428c`):**
> - **Edge (`kubonad :8080`):** `140` HTTP routes (`docs/repo-counts.md`), adding
>   `/api/discovery/{plan,run}` (multi-step 1–5 job planner),
>   `/api/sessions/{id}/experiment-export` (Ed25519 signed envelope),
>   `/api/claims/{id}/reviews`, and `/api/fleet/calibration/refresh`; `api.Server`
>   and `jobs.Runner` now share a single live `FidelityGate` calibration pointer.
> - **Contracts & Folding (`pkg/experimentresult`, `replan.go`):** All **19**
>   `experiment-result-v1` kinds validated (`TestSchemaKindEnumMatchesDecoder`)
>   and folded into `CampaignExperiment` state (with negative failed-job folds
>   and signed `result_receipts`); `ledger/obligation.go` locks all DB calls.
> - **Sandbox (`pkg/sandbox/docker.go`):** Strictly requires the hardened
>   `kubona-quantum-runner:1.2.0` image (silent fallback to bare `python:3.*-slim`
>   removed); `Dockerfile.kubonad` bundles compiled Rust `qir-core` at
>   `/usr/local/bin/qir-core`.
> - **Bridge & Science:** `experiments.py` + `lattice_experiment.py` +
>   `kubona.science.dmrg` execute caller-supplied closed-shell STO-3G VQE,
>   multidimensional RHF/STO-3G BFGS `geometry_optimization`, `vqe_repeats`,
>   `H2`/`LiH`/`BeH2`/`H2O` active-space `excited_state` & atomization
>   `reaction`, 1D `spin_chain` (`xxz`/`heisenberg`/`tfim`), `quimb` DMRG
>   `thermodynamic_limit`, exact 2D TFIM `lattice_dynamics`, `conjecture` (with
>   opt-in OpenAlex `external_novelty`), and `hardware_pes` + `spin_chain_hardware`.
> - **Console (`:3000`):** `142` modeled / `14` client-only / `0` unmodeled
>   contracts (`121` schemas, `130` OpenAPI paths); adds the `Cmd+E`
>   **Experiment & Discovery Lab** modal, `ResultsStudio` linear series SVG
>   `<Chart>` plots (`x.kind: 'linear'`) & pre-claim report tables, native
>   `<dialog>` dismissal, `startViewTransition`, and IME composition guards.
>
> ⚑ **Node delta (2026-11-11):**
> - **Edge (`kubonad :8080`) & Replan:** `141` HTTP routes (`docs/repo-counts.md`),
>   adding session-scoped `GET/PUT /api/workbench/view` viewport persistence
>   (`pkg/api/server.go`, `route_policy.go`) and campaign-scoped replan filtering
>   (`pkg/agents/replan.go`).
> - **Console (`:3000`):** `144` modeled / `14` client-only / `0` unmodeled
>   contracts (`123` schemas, `131` OpenAPI paths); warm-graphite (`Dark graphite`)
>   / `Light paper` semantic theme & density/contrast/reduced-motion axes cutting
>   `console-token-lint.mjs` to **0** occurrences; Spatial Workbench
>   repeatable-job folding + Web Worker DAG (`proof-dag.worker.ts`) + hover-gated
>   handles + minimap toggle; non-blocking **Experiment & Discovery Lab** right
>   drawer (`Cmd+E`), in-Arena `Hardware QPU` view, direct `SpatialCanvas`
>   molecule object view, queued SSE `pendingRefresh` invalidation, and mount-only
>   auth/config bootstrap.

```mermaid
flowchart TB
    subgraph HUMAN["Operator browser"]
        CONSOLE["platform/console :3000<br/>Next.js 16 / React 19<br/>Spatial Workbench · Results Studio · Publication<br/>Mission Control · QEC Discovery · Lab Claims<br/>Blackboard Lab · Autonomy Cockpit · Tribunal"]
        CUSTODY["WebCrypto Ed25519 + ML-DSA-65<br/>cookies, mandates, signoff custody"]
    end

    subgraph TLSP["Optional tls-proxy profile (Caddy)"]
        CADDY["127.0.0.1:8443 API · :3443 Console · :8444 MCP<br/>TLS 1.3 only (X25519MLKEM768)<br/>operator certs mounted read-only"]
    end

    subgraph EDGE["Go orchestrator kubonad :8080 (loopback)"]
        API["pkg/api<br/>225 route patterns · 299 OpenAPI paths / 357 operations<br/>bearer + cookie session + OAuth JWT + opaque kbt_ token auth<br/>SSE · A2A /api/a2a/v1 gated · schema 36"]
        GOV["Governance<br/>cost/budgets · signed mandates · tenants/labs · grants/UCAN<br/>obligations · rate cards · disk guard · alerts"]
        AGENT["Agent & research rails<br/>proposals · claims · skills · evals · oversight · notifications<br/>tribunal · campaigns · missions · research PRA-01..24<br/>sampler/atoms · ML spine · workflows · loops"]
        LAB["QEC/lab M1-M4<br/>qec_runs · notebook/checkpoints · lab_claims/disputes<br/>lab_tasks/Blackboard · context compaction"]
        LEDGER["pkg/ledger schema 36<br/>SQLite WAL hash chain · Ed25519+ML-DSA-65 dual signatures<br/>Merkle transparency leaves/checkpoints · SLH-DSA cosignatures<br/>sealed enc:v2 keys · hybrid X25519+ML-KEM-768 envelopes"]
        SANDBOX["pkg/sandbox<br/>sandboxd UDS broker<br/>read-only · network none · cap-drop ALL"]
    end

    subgraph RUST["Rust crates (CI-gated)"]
        QIRCORE["qir-core<br/>OpenQASM 2/3 to QIR LLVM IR<br/>bundled at /usr/local/bin/qir-core"]
        IFCCORE["ifc-core<br/>reader-set IFC primitives"]
    end

    subgraph MCP["MCP gateway kubona/mcp:prod :8123 (loopback)"]
        MGW["kubona.run serve-gateway<br/>9 servers / 96 tools · scoped rotating service token<br/>Streamable HTTP /mcp profiles + legacy /rpc<br/>stdio via python -m kubona.run serve-mcp"]
        MSERVERS["execution · compiler · cost · provenance · control<br/>science · world · crypto_audit · literature (default-off)"]
    end

    subgraph BRIDGE["Python bridge (internal UDS only)"]
        BSRV["platform/bridge · unix:///run/kubona/bridge.sock<br/>no TCP in production<br/>Qiskit 2.6.2 / Aer 0.18.4 / Runtime 0.52.1<br/>PySCF 2.15.0 · PennyLane · Stim · RDKit · quimb"]
        QEM["QEM suite<br/>Givens/LUCJ/Z2 · ISA-RZ CDR/vnCDR · VD+M3 · EV+M3<br/>M3+CVaR · NoiseLearnerV3 PEA/PEC · SQD/QSE<br/>1/2-RDM purification · Statistical Power Gate"]
        MANU["classical anchors · QEC memory sim<br/>manuscripts / pdfTeX pipeline"]
    end

    subgraph STORES["Persistent volumes"]
        STATE["kubona-state<br/>kubona.db SQLite schema 36<br/>agent tokens/principals · sealed keys"]
        BACKUPVOL["kubona-backups<br/>verified hybrid .kbenv backups"]
        SOCKVOL["bridge-sock and sandbox-sock volumes"]
    end

    subgraph PROFILES["Optional compose profiles and one-shot rails"]
        PREFLIGHT["preflight (one-shot)<br/>chain/schema/backup/CBOM gate"]
        BACKUP["backup profile<br/>kubonad backup-loop"]
        OPENBAO["openbao profile :8200<br/>PebbleDB · AppRole · KV-v2 leases"]
        QECW["qec-worker profile<br/>kubona/qec-runner:prod network-none job"]
        SANDBOXN["sandbox profile or compose.sandbox.yml<br/>sandboxd to Docker socket to kubona-quantum-runner:1.2.0<br/>under gVisor runsc; Linux VM host on macOS/Windows"]
        LEAN["Lean sandbox outside compose<br/>default kubona-lean:4.34.1 comparator/landrun<br/>opt-in 4.36.0 comparator/check/bwrap prover<br/>only kernel-accepted live_kernel_proven"]
        WITNESS["optional external witness<br/>kubonad witness serve in separate trust domain"]
        PGVEC["dormant pgvector sidecar<br/>docker-compose.hindsight.yml :5432"]
    end

    subgraph EXTERNAL["Local and opt-in external services"]
        LOCAL["Local engines on host<br/>oMLX :8787 · Ollama :11434 · LM Studio :1234 · Strata :47831<br/>768-d embeddings + lexical fallback"]
        EXT["Opt-in egress over HTTPS<br/>IBM Quantum / Quantinuum QPU dispatch · BYOK cloud LLM<br/>Atlas · OpenAlex/Lacuna · Hugging Face · Zenodo · webhooks"]
    end

    CONSOLE -->|HTTP/SSE loopback :8080| API
    CUSTODY -->|signed approvals/mandates| API
    CADDY -.->|tls-proxy profile| API
    CADDY -.->|tls-proxy profile| CONSOLE
    CADDY -.->|tls-proxy profile| MGW
    API --> GOV
    API --> AGENT
    API --> LAB
    API --> LEDGER
    API --> SANDBOX
    LAB --> LEDGER
    LEDGER --> STATE
    API -->|gRPC over UDS| BSRV
    MGW --> MSERVERS
    MGW -->|owner-bound service token| API
    MGW -->|reads agent token/principal store| STATE
    BSRV --> QEM
    BSRV --> MANU
    BSRV -->|jobs.jsonl state| STATE
    SANDBOX -.->|optional profile| SANDBOXN
    PREFLIGHT -->|must exit 0 before boot| API
    PREFLIGHT --> STATE
    PREFLIGHT --> BACKUPVOL
    BACKUP --> STATE
    BACKUP --> BACKUPVOL
    API -.->|secret leases| OPENBAO
    BSRV -.->|secret leases| OPENBAO
    API -.->|local LLM/embedding calls| LOCAL
    API -.->|opt-in cloud egress| EXT
    BSRV -.->|QPU dispatch opt-in| EXT
    LEAN -.->|signed attestation to /api| API
    WITNESS -.->|checkpoint consistency| LEDGER
    API -.->|QIR CLI| QIRCORE
    LEDGER -.->|IFC label lattice| IFCCORE
    PGVEC -.->|not wired; separate compose| STATE
```

## How to read it

- **Solid arrows** are live wiring or call paths exercised by the Go/Python
  suites and live-stack probes; **dotted arrows** are opt-in profiles,
  out-of-compose one-shot rails, external services, or explicitly dormant
  code (not a claim that the path is active by default).
- **Ports and defaults (2026-12-17):** default compose publishes loopback
  only — `kubonad` API `127.0.0.1:8080`, Console `127.0.0.1:3000`, MCP
  gateway `127.0.0.1:8123`. The bridge has **no TCP listener in production**:
  it shares the `bridge-sock` UDS volume at `/run/kubona/bridge.sock`;
  kubonad dials that socket via `KUBONA_BRIDGE_SOCKET`. The optional
  `tls-proxy` profile (Caddy, TLS 1.3 + X25519MLKEM768 only) publishes
  `127.0.0.1:8443` API, `127.0.0.1:3443` Console, and `127.0.0.1:8444` MCP
  and proxies to the in-network services. The optional `openbao` profile
  publishes `127.0.0.1:8200`. The dormant pgvector sidecar is a separate
  compose file (`docker-compose.hindsight.yml`, `127.0.0.1:5432`).
- **Local engines:** containers reach host-local engines through
  `host.docker.internal`: oMLX `:8787`, Ollama `:11434`, LM Studio `:1234`,
  Strata `:47831`. With `KUBONA_LLM_PROVIDER` unset the preference is
  platform-aware (oMLX/MLX on macOS/Apple Silicon when `OMLX_MODEL` is set,
  Ollama/llama.cpp on Windows/Linux when `OLLAMA_MODEL` is set, Strata fallback
  when no preferred local model is configured); the stock `.env.example` sets
  `STRATA_MODEL=iq3_s` and leaves other local models blank, so a fresh stack
  starts on Strata. An explicit provider/model env always wins. Cloud LLM calls
  are opt-in BYOK and spend-gated; local embeddings use the configured Ollama
  endpoint with lexical fallback.
- **State and volumes:** `kubona-state` holds `/home/kubona/.kubona/kubona.db`
  (SQLite WAL, single writer, schema **36**), agent tokens/principals, and
  sealed key material; `kubona-backups` holds verified hybrid `.kbenv`
  backups (profile `backup`); `bao-data` backs OpenBao (profile `openbao`);
  `bridge-sock`/`sandbox-sock` carry internal UDS sockets. `kubonad replay`
  reads a run manifest without dispatching; `campaign_versions` capped at 50;
  canvas layouts capped at 256KB.

## Current node evidence (2026-12-17, `471c1457`)

- **Compose services:** default services in `platform/docker/compose.prod.yml`
  are `bridge`, `preflight`, `kubonad`, `mcp`, and `console`; opt-in profiles
  are `backup`, `qec-worker`, `sandbox`, `tls-proxy`, and `openbao`;
  `platform/docker/compose.sandbox.yml` defines the `sandboxd` overlay.
- **Edge and contracts:** **225** route registrations in
  `platform/core/pkg/api/server.go`; generated `docs/repo-counts.md` records
  **299** OpenAPI paths / **357** operations, **62** Go packages / **1,597** Go
  tests, **9** MCP servers / **96** tools (`platform/contracts/mcp-catalog.json`),
  and ledger schema **36**.
- **Runtime rails:** production bridge transport is UDS-only; Python bridge
  pins Qiskit 2.6.2 / Aer 0.18.4 / Runtime 0.52.1 with PySCF 2.15.0,
  PennyLane, Stim, RDKit, and quimb; console is Next.js 16 / React 19.
- **Trust and crypto:** schema 33 adds dual-signature Merkle transparency
  leaves/checkpoints; schema 34 adds manuscript artifact at-rest envelope
  metadata; schema 35 adds optional SLH-DSA archival checkpoint co-signatures;
  schema 36 makes non-shot `qec_runs` LER/CI nullable. CBOM validation covers
  40 assets; external witness is a separate `kubonad witness serve` trust
  domain; keyring/keys are sealed `enc:v2`.
- **Sandbox and Lean:** `sandboxd` brokers gVisor `runsc` over a UDS with
  read-only/network-none/cap-drop-ALL containers; macOS/Windows use a Linux
  VM host and Docker Desktop direct is explicit `runc` development fallback
  only ([[cross-platform-sandbox-hosts]]). Lean 4.34.1 remains the default
  one-shot sandbox; opt-in 4.36.0 (`kubona-lean:4.36.0`) is outside compose
  and only kernel-accepted proofs record `live_kernel_proven`.
- **Live and CI evidence:** `kubona-prod` healthy at `471c1457` (five
  containers; `scripts/deploy-freshness.sh` clean). Hosted CI runs
  `49986085194` (CI) and `49986085261` (Console E2E) are green on `main`;
  `49984342741` / `49984342891` are green on `develop` at the same commit.

## Historical node evidence (2026-10-29 snapshot @ `d6fff39`)

- Route policy: single path→auth-class table (`platform/core/pkg/api/route_policy.go`)
  with a test failing on unlisted routes; 120 `s.route(` registrations; obligations
  (`/api/obligations/open`, `/api/obligations/{id}/close`) + tenant-grants
  (`/api/tenant-grants/issue|revoke`) endpoints bearer/session-gated.
- Trust: micro-USD CAS money rail with measured settlement; mandate canonical
  payload is whole-second expiry (enforced at mint); admission re-verifies
  mandate Ed25519; A2A parent mandates bound to tenant admin/reviewer keys;
  reviewer key commissioned; ephemeral signer refused in production.
- Bridge: UDS-exclusive prod transport (`compose.prod.yml` `bridge-sock`
  volume; kubonad `--bridge` default + `KUBONA_BRIDGE_SOCKET`); mandate
  verified inside `QuantumSubmit`; job status/cancel enforce ownership;
  seccomp profile default-on both rails (Go embedded duplicate + parity test).
- Live QPU: governed 100-shot Bell via `ibm_fez` (least_busy) 2026-10-29 —
  estimate $8.000568 held, job queued, cancelled with vendor recall, settled
  $8.00 → $0.00 both rails, ledger-sealed (`job_settled`); calibrated-subgraph
  guard recorded physical 146/147, max readout 0.29%.
- Console: `tsc` + `eslint` clean; 74 files / 439 tests; Sentinel badge and
  envelope line derived from live predicates; HSTS on non-loopback;
  flight-recorder card mounted with measured fetch latency; no fabricated
  numbers (UNVERIFIED-by-default discipline, tested).
- Counts this snapshot (2026-10-29): 120 routes, 34 Go packages, Go test funcs
  generated in `docs/repo-counts.md`, 178 Python test files (case count generated in `docs/repo-counts.md`), Vitest tests across 74 files (case count generated in `docs/repo-counts.md`), Rust qir-core 20 + ifc-core 9 tests, 38 MCP tools across 6 servers.
  The generated source of truth is `docs/repo-counts.md`; the older prose
  counts below are retained as historical anchors.
- Note: two 2026-11-14 records exist (this count block and the `1ca42121` node delta); both are dated snapshots superseded by 2026-11-18.
- Counts at `2026-11-14` (later snapshot, `docs/repo-counts.md`): **152** HTTP routes,
  **41** Go packages (**1013** Go test funcs), **185** Python test files,
  **152** console test files (**806** test cases), **32** Rust tests, **6**
  MCP servers (**38** tools), **160** wiki pages; console contracts **162
  modeled / 14 client-only / 0 unmodeled** (`139` schemas, `145` OpenAPI
  paths); token-lint raw-palette debt **0** baseline occurrences.
- Counts at `2026-11-11` (`docs/repo-counts.md`): **141** HTTP routes,
  **37** Go packages (**868** Go test funcs), **183** Python test files,
  **127** console test files (**667** test cases), **32** Rust tests, **6**
  MCP servers (**38** tools), **156** wiki pages; console contracts **144
  modeled / 14 client-only / 0 unmodeled** (`123` schemas, `131` OpenAPI paths);
  token-lint raw-palette debt **0** occurrences.
- Counts at `2026-11-10` (`119749e`, `docs/repo-counts.md`): **140** HTTP routes,
  **37** Go packages (**862** Go test funcs), **183** Python test files,
  **120** console test files (**610** test cases), **32** Rust tests, **6**
  MCP servers (**38** tools), **156** wiki pages; console contracts **142
  modeled / 14 client-only / 0 unmodeled** (`121` schemas, `130` OpenAPI paths).

### Retained 2026-10-21 anchors (superseded where the 2026-10-29 block above says otherwise)

- Edge auth + limiters: `platform/core/pkg/api/edge_auth.go`, `requireBearer`
  on mutations; tribunal/jobs/launch/autoresearch 404 ghost sessions (G7).
- Tribunal: `platform/core/pkg/agents/collective.go:ExecuteTribunal`
  (method, line 403); 4 turns capped at 1500 tokens (`CompleteCapped`);
  wired turns name the session id; spend entries bill the named session's
  tenant, suspended tenants refuse.
- A2A: `platform/core/pkg/api/server.go:handleA2A` (line 3115) over
  `platform/core/pkg/agents/a2a.go` — external JSON-RPC, not internal-only (Q-35).
- Tenants: `platform/core/pkg/tenants/tenants.go:verifyAdmin` (line 155) is the single
  choke; `POST /api/tenants/status` mutator (Q-33).
- Memory: `platform/core/pkg/memory/hindsight.go` live;
  `platform/core/pkg/memory/postgres.go` dormant with contract test (Q-34).
- Bridge: `platform/bridge/proto/kubona.proto` is the IDL source of truth,
  regenerated by `scripts/regen-proto.sh` (pinned toolchain).
- Console gating: `MeasuredOutputs` renders live job folds;
  `COLLAPSED_VERIFIED` gates verified claims (`replan.go:394`);
  Action Gate behind `isMeteredBackend`.
- Retired surface: Python shadow routes removed (K5); `pkg/mcp/`
  absent (gateway deleted, F-5); `useTelemetry` deleted 2026-10-20 (Phase 4);
  console_api.py holds 22 unserved route handlers (codesign compute now proxied
  on the Go rail — documented overlap, migration only on surface need).
- Added 2026-10-21 (audit coverage; historical snapshot): `platform/kubona/mcp/servers/_mount.py`
  mounted five stdio servers (single mount table, W2.14) with the 29-tool
  `mcp-catalog` (current catalog 9 servers / 96 tools, including `crypto_audit` and `literature`); `platform/contracts/`
  (error-catalog, event-types, obligation + mcp catalogs) enforced at Go
  and Python append chokes; `pkg/disk` WARN/BLOCK hysteresis with
  `refuseIfDiskBlocked` on new-work entries; Ed25519 session auth
  (`challenge/login/revoke`, bound to lab admin keys per Q-13); bridge
  `fidelity.py` predict + Clifford probe; `RouteMultimodal` spend-gated
  mesh router; `events/stream` SSE + canvas layout persist; `qir-core`
  CLI consumed via `KUBONA_QIR_CORE` (`kubona/qir/native.py`, allowlisted).
- Counts this snapshot: 93 routes (`server.go`), 28 Go packages,
  194 Vitest tests across 41 files, 1011 pytest green.

Related: [[overview]] · [[implementation-gaps]] · [[protocol-strategy]] ·
[[user-identity-and-profiles]] · [[agentic-memory-and-observability]] · [[a2a]] ·
[[integration-topology-and-licence-discipline]] · [[spend-mandates-and-delegation]]
