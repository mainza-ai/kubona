---
type: concept
tags: [architecture, diagram, implementation, tripartite]
date: 2026-10-12
updated: 2026-12-17
status: living
sources: [source-frontier-repo-audit-2026]
---

# Platform Architecture Diagram

> **Current snapshot (2026-12-16, `994ebf84` on `origin/develop`).** `mainza-ai/kubona` @
> `994ebf84`: **200** HTTP route patterns, **234** OpenAPI paths / **280**
> operations, **60** Go packages / **1,543** Go tests, **9** MCP servers / **69**
> tools, ledger schema **35** (dual signatures + Merkle transparency, manuscript
> artifact at-rest envelope metadata, optional SLH-DSA archival checkpoint
> co-signatures; mission/QEC/lab tables from schemas 22–23 remain), **235**
> console test files / **1,315** cases. The background lab worker
> (`/api/ops/lab-worker`) registers `review_followup` and `qec_schedule_rank`
> executors and exposes per-type queue health (K-06/K-07 closed). Hybrid TLS
> proxy (`tls-proxy` profile), OpenBao profile, external witness, and RBAC-safe
> crypto audit surfaces are in the tree. Hosted CI `49883522439` and Console
> E2E `49883522461` are green at `994ebf84`. The Mermaid/ASCII diagram below is
> the **2026-11-29** snapshot with current labels updated and retained for
> history; use this block and `docs/repo-counts.md` for current counts.
> **Cross-platform sandbox note (2026-12-17):** `sandboxd` still runs Linux
> runner images under gVisor `runsc`; macOS/Windows hosts run the same Compose
> stack in a Linux VM (Lima/Colima on macOS, WSL2 on Windows). Docker Desktop
> direct is explicit development `runc` fallback only, with no gVisor kernel
> boundary. See [[cross-platform-sandbox-hosts]] and
> `docs/local-deployment.md#cross-platform-hosts-macos--windows`.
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
    subgraph HUMAN["Human surface"]
        CONSOLE["platform/console :3000<br/>Next.js observatory + spatial workbench<br/>Blackboard Lab · QEC Discovery Studio · Lab Claims Studio<br/>Research Pipeline · Publication · Results Studio<br/>live predicates only"]
        SIGN["WebCrypto Ed25519<br/>mandate cards + non-extractable custody"]
    end

    subgraph EDGE["kubonad edge :8080"]
        API["pkg/api<br/>200 routes (docs/repo-counts.md, 2026-12-16)<br/>bearer + session edge auth, ledger schema 35<br/>proposals, claims, skills, evals, allowances,<br/>approvals, notifications, QEC runs/claims,<br/>lab board/tasks/cycle, context restart"]
        RPC["POST /api/a2a/v1<br/>JSON-RPC: card, status, 402-gated submit<br/>self-signed delegation refused"]
        EV["events/stream SSE<br/>canvas layout persist"]
    end

    subgraph COG["Cognition — Go core"]
        TRIB["Tribunal<br/>4-turn debate, per-role LLMs"]
        REPLAN["Replan + MW fold<br/>claim records clm-xxxxxxxx-xxxx"]
        AGENTS["Custom agents + triage<br/>seed-immutable, advisory cap 50"]
        META["Metasearch evolution<br/>approve / reject / apply"]
        MESH["Mesh router<br/>RouteMultimodal, spend-gated"]
    end

    subgraph EXEC["Execution — Go core"]
        JOBS["Jobs runner<br/>QASM-validated, admission-gated dispatch<br/>measured settlement reserved→actual<br/>cancel + idempotent replay"]
        LOOPS["Autoresearch loops<br/>5 harnesses, session-attributed<br/>sleep/wake/drain/step (S3)"]
        QIR["QIR Analyze gate<br/>text-IR only (Go Analyze)"]
        SB["Sandbox + watchdog<br/>timeouts, seccomp default-on<br/>runner image pinned 1.2.0 (ro, net-none)"]
    end

    subgraph RUST["Rust crates (CI-gated, clippy -D)"]
        QIRCORE["qir-core CLI<br/>BaseProfile LLVM IR, exact cbit routing<br/>Toffoli via transpile, fallible API"]
        IFCCORE["ifc-core<br/>reader-set IFC primitives"]
    end

    subgraph MCP["MCP stdio servers (Python, 7 servers)"]
        MSERV["compiler/execution/cost/crypto_audit/provenance<br/>control/science/world/literature — 69 tools, caller identity injected"]
        MGW["gateway + catalog<br/>single mount table, digest-pinned<br/>principal-bound tenant, cross-tenant grants"]
    end

    subgraph AGENTRAILS["Agent evidence & control rails"]
        PROP["Proposals + typed needs<br/>server-minted digest, basis staleness<br/>closed need kinds + remedies"]
        PROV["Claim evidence + citations<br/>typed provenance rows, [oN] checks<br/>unverified badge"]
        SKILLS["Runtime skills<br/>names-only prompt, load_skill sections<br/>16 KiB / 64 / symlink refusal"]
        EVALS["Recorded decision evals<br/>sha-pinned fixtures, Brier/ECE<br/>opt-in model gate"]
        CONTROL["Run parts + steering + allowances<br/>ledger-ordered parts, signed draw<br/>taint-gated effect tools"]
        OVERSIGHT["Oversight + approvals<br/>reviewer edits/rejection feedback,<br/>one-time tool grants, digest, receipts/undo,<br/>risk taxonomy, tenant default"]
        NOTIF["Notifications<br/>derived inbox + read/resolve prefs<br/>SSE invalidation"]
    end

    subgraph LAB["QEC discovery & multi-agent lab (M1–M4)"]
        QECRUNS["M1 qec_runs + notebook + CAS checkpoints<br/>deterministic experiment_key, have_we_tried<br/>content-addressed artifacts, kubonad replay"]
        CLAIMS["M3 lab_claims + lab_disputes<br/>bitemporal, write-time contradiction<br/>status-filtered retrieval, lesson reconcile"]
        BOARD["M4 Blackboard + leased lab_tasks<br/>typed envelopes, blinded coordinator cycle<br/>Scribe digest, traceparent → bridge"]
        COMPACT["M2 context compaction<br/>BPE budgets, cache-safe prompt, CONSTRAINTS<br/>3-stage checkpoints, 10-checkpoint restart"]
    end

    subgraph TRUST["Trust — Go core"]
        LEDGER["Ledger (schema 35)<br/>SQLite single-writer flock, sealed events<br/>qec_runs · lab_claims/disputes · lab_tasks/Blackboard<br/>per-tenant shards, union reads, replay manifest"]
        TENANT["Tenants = labs<br/>suspend freeze, verifyAdmin choke<br/>reviewer key COMMISSIONED"]
        GRANTS["Grants + mandates<br/>tenant-grants HTTP lifecycle<br/>Go registry = single source of truth"]
        OBL["Obligations queue<br/>open list + close, owner/key auth<br/>bearer never sufficient"]
        COST["Budgets + spend caps<br/>micro-USD CAS rail, measured settlement<br/>150 USD default, global LLM cap"]
        AUTH["Ed25519 session auth<br/>challenge/response, revoke (A1-A4)<br/>ephemeral refused in prod"]
        DISK["Disk guard<br/>WARN/BLOCK hysteresis, /ready probe"]
        CONTRACTS["contracts/<br/>error-catalog, event-types,<br/>obligation + mcp catalogs"]
    end

    subgraph FORMAL["Formal verification"]
        LEAN["Lean comparator sandbox<br/>pinned Lean 4.34.1 + comparator v4.34.0<br/>landrun; live_kernel_proven attestations"]
    end

    subgraph MEM["Memory"]
        RECALL["Hindsight SQLite<br/>live retain / recall, tenant-scoped"]
        PGVEC["Postgres + pgvector<br/>DORMANT BY DESIGN"]
    end

    subgraph BRIDGE["platform/bridge gRPC (UDS-exclusive in prod, no TCP)"]
        BSRV["server.py<br/>mandate verified in QuantumSubmit<br/>QEM: CDR/VD/EV/M3/PEC/SQD/QSE<br/>Stim QEC memory sim; status/cancel ownership"]
        CHEM["chemistry.py<br/>PySCF FCI classical anchor"]
        KRY["krylov + cutting + ZNE<br/>emulation labelled"]
        FID["fidelity.py<br/>predict + Clifford probe"]
        LIT["literature.py<br/>offline returns empty, never cached"]
    end

    subgraph BACKENDS["Backends"]
        SIM["Local sim + Qiskit Aer<br/>credential-free default"]
        QPU["Runtime hardware, least_busy<br/>live probes marrakesh + fez<br/>calibrated-subgraph guard, measured settle"]
    end

    subgraph MODELS["LLMs (verified 2026-10-21)"]
        STRATA["Strata :47831/v1<br/>DEFAULT provider, iq3_s, keyless local<br/>compose ships STRATA_MODEL + host route"]
        CLOUD["cloud deepseek via OPENCODE_API_KEY<br/>metered, spend-gated"]
        OMLX["oMLX :8787<br/>standby local engine"]
    end

    subgraph CODESIGN["Circuit co-design rail (verified 2026-10-21)"]
        CDPROXY["Go proxies :8080<br/>tq, frontier, evaluate(-batch),<br/>budget, families, packs, verified"]
        PYEVAL["kickmix evaluator (venv python)<br/>validity owner; failure recipes"]
        F001["F-001 (RESOLVED): codesign compute routes<br/>proxy to bridge Python; no host python<br/>in the prod image is required"]
    end

    subgraph SECRETS["Secrets"]
        BAO["OpenBao sidecar or env<br/>leases scoped tenant/id"]
    end

    LEGACY["platform/kubona console_api.py<br/>unserved legacy shim (no listener/compose target);<br/>Go owns transport, bridge Python the validator"]

    CONSOLE -->|bearer token| API
    SIGN -->|signed approvals| API
    API --> QECRUNS
    API --> CLAIMS
    API --> BOARD
    API --> COMPACT
    QECRUNS --> LEDGER
    CLAIMS --> LEDGER
    BOARD --> LEDGER
    COMPACT -->|checkpoint events| LEDGER
    BOARD -->|Stim memory sim| BSRV
    RPC -->|same executor + tenant rules| TRIB
    API --> TRIB
    API --> REPLAN
    API --> AGENTS
    API --> META
    API --> MESH
    API --> JOBS
    API --> LOOPS
    API --> RECALL
    API --> EV
    API --> PROP
    API --> PROV
    API --> SKILLS
    API --> EVALS
    API --> CONTROL
    API --> OVERSIGHT
    API --> NOTIF
    OVERSIGHT --> LEDGER
    API --> LEAN
    LEAN --> LEDGER
    JOBS --> CONTROL
    LEDGER --> PROV
    API --> CDPROXY
    CDPROXY -->|bridge Python validator| PYEVAL
    CDPROXY -.->|resolved; no host python needed| F001
    JOBS -->|dispatch| QIR
    QIR -->|lower| BSRV
    JOBS -->|gRPC| BSRV
    LOOPS -->|gRPC| BSRV
    BSRV --> CHEM
    BSRV --> KRY
    BSRV --> FID
    BSRV --> LIT
    CHEM --> SIM
    JOBS -->|4-tier, mandate-gated| QPU
    TRIB -->|per-role routing, 1500-token turn caps| STRATA
    TRIB -->|per-role routing, metered| CLOUD
    TRIB -->|standby| OMLX
    TENANT -->|verifyAdmin on every mutation| API
    TENANT -->|lab admin keys| AUTH
    API -->|refuseIfDiskBlocked| DISK
    API -.->|typed errors + taxonomy| CONTRACTS
    JOBS -->|autonomy check| TENANT
    LEDGER <-->|sealed events| API
    LEDGER <-->|sealed events| JOBS
    LEDGER <-->|sealed events| TENANT
    GRANTS -->|admit or refuse| JOBS
    OBL -->|close-readiness + closure| JOBS
    COST -->|caps at entry| API
    BAO -->|lease creds| API
    BAO -->|lease creds| BSRV
    RECALL -.->|ReaderSet CanFlowTo| IFCCORE
    QIR -.->|reference compiler, CI-gated| QIRCORE
    MGW -.->|stdio gateway, unserved in compose| API
    PGVEC -.->|dormant, activation needs operator PG| RECALL
    LEGACY -.->|unserved; tests only| API
```

## How to read it

- **Solid arrows** are live call paths, each covered by a Go test and at least one
  live probe against `:8080` (see [[implementation-gaps]] for the proof log).
- **Dotted arrows** are explicitly non-paths: dormant code or a legacy mirror.
- **Ports:** console `:3000` needs `NEXT_PUBLIC_KUBONA_CONSOLE_TOKEN`
  (unset in the stock build — bearer-gated console calls refuse honestly);
  `kubonad :8080` binds `127.0.0.1` by default (`--bind` / `--tls-cert` /
  `--tls-required` for the edge posture); bridge transport is **UDS-exclusive
  in production** (shared-volume socket, no TCP socket exists — TCP is
  refused outright; loopback+token remains dev/CI only; kubonad dials the
  same socket via `KUBONA_BRIDGE_SOCKET`); local engines `:8787` oMLX,
  `:11434` Ollama, `:1234` LM Studio, `:47831` Strata (default; compose
  routes it via `host.docker.internal`, verified live 2026-10-21).
- **State:** `~/.kubona/kubona.db` behind `<db>.lock` (second daemon refuses);
  schema 22 adds `qec_runs`, `campaign_notebook`, `qec_search_checkpoints`,
  `lab_claims`/`lab_disputes`, and `lab_tasks`/Blackboard; `kubonad replay`
  reads a run manifest without dispatching; `campaign_versions` capped at 50;
  canvas layouts capped at 256KB.

## Node evidence (spot-check anchors, re-verified 2026-10-29 @ `d6fff39`)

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
  `mcp-catalog` (now 9 servers / 69 tools, including `crypto_audit` and `literature`); `platform/contracts/`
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
