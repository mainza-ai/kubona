# Autonomous Missions, Alien Sampler, ML Spine & Lean 4.36 Prover

This guide documents the shipped autonomous research control plane, read-only Lacuna sidecar, Experiment Atoms & Alien Hypothesis Sampler, Kubona ML Self-Reliance Spine, and sandboxed Lean 4.36 prover service.

## 1. Server-Owned Autonomous Mission Control Plane (schema 23 tables; current schema 37)

Missions are persisted in SQLite (`missions`, `mission_steps`, `mission_events`, `mission_checkpoints` — introduced at ledger schema **23**; the current schema is **36**) and isolated per session/tenant. Legacy JSON files under `$KUBONA_MISSION_DIR` remain readable as a fallback.

- **Canonical domains:** `experiment`, `qec`, `math`, `advantage`, `ml` (legacy aliases `chemistry`, `discovery`, `research`, `general` normalize to `experiment`).
- **Mandatory novelty class:** `reproduction` (default), `incremental_optimization`, `frontier_hypothesis`, or `formal_proof`.
- **Dual-use screening:** Prohibited CBRN / offensive cyber objectives are refused fail-closed (`403 forbidden`); high-risk dual-use objectives transition to `waiting_approval` and return `409 risk_approval_required` until explicit operator approval is recorded.
- **Control-plane routes (`/api/sessions/{sessionId}/missions/{missionId}/...`):**
  - `POST .../start` — acquires a 5-minute SQLite server lease (`kubonad-pid-*`), runs the dual-use screen, seeds an ESTRA root checkpoint (`cp_{mid}_0`), and emits `mission_started`.
  - `POST .../step` — executes one bounded step (via gRPC bridge `kind="mission_step"` when connected), attaches **Fold/Unfold** summary cards (`folded_card`) and **Blame-Before-Repair** verdicts (`code_bug`, `execution_fault`, `hypothesis_miss`), and persists a new ESTRA checkpoint.
  - `POST .../checkpoint` — saves a named ESTRA workspace branch checkpoint (`branch_label`, `parent_checkpoint_id`, `state`).
  - `POST .../pause` / `POST .../resume` — releases or re-acquires the server lease; `resume` accepts `{"checkpoint_id": "cp_..."}` for ESTRA re-anchoring.
  - `POST .../approve` — records operator approval with real measured `human_minutes` (from UI review timer or elapsed `waiting_since`) and enforces the oversight fatigue ceiling (`>45 min` or `>12 approvals` auto-pauses the mission).
  - `POST .../stop` — aborts the mission, releases the lease, computes final `oversight`, and signs the report with Ed25519 when configured.
  - `GET .../events` — returns chronological `mission_events` (JSON or `Accept: text/event-stream` SSE).
  - `GET .../report` — returns the mission report, measured `oversight`, ordered `steps`, and ESTRA `checkpoints`.

In the Console, **Proofs → Missions** (`MissionControlPanel.tsx`) exposes canonical domain & novelty selectors, live Start / Run Step / Checkpoint / Pause / Resume / Approve / Stop controls, Blame-Before-Repair badges, and ESTRA checkpoint history.

## 2. Read-Only Lacuna Sidecar & `literature` MCP Server (9 Servers / 96 Tools)

- **Default-off sovereign posture (`Q-70`):** Both Go (`POST /api/research/lacuna`) and Python (`kubona/literature/lacuna.py`) refuse outbound Lacuna calls unless `KUBONA_LACUNA_ENABLED=1` **and** `KUBONA_AIR_GAPPED` is off (`0`).
- **Outbound safety & caching:** Every query passes through PII/secret/path/UUID redaction (`redact_query`), a 24-hour SQLite TTL cache (`literature_cache.db`, supporting offline stale replay), a consecutive-failure circuit breaker (opens after 3 failures for 60s), and quantum-domain reranking (`quantum_domain_rerank`).
- **MCP surface:** `platform/kubona/mcp/servers/literature.py` mounts 10 `literature:read` tools (`literature_search`, `literature_get_paper`, `literature_get_direction`, `literature_get_direction_papers`, `literature_get_hypothesis`, `literature_get_resource`, `literature_get_author_context`, `literature_search_benchmarks`, `literature_get_benchmark_results`, `literature_get_paper_benchmarks`), bringing Kubona to **9 MCP servers / 96 tools** (`platform/contracts/mcp-catalog.json`).
- **Readiness route:** `GET /api/literature/map/status` reports `lacuna_enabled`, `air_gapped`, `redaction_active`, `cache_ttl_hours`, `quantum_rerank`, and `mcp_literature_tools`.

### Sealed PRA receipts (`POST /api/research/run`)

Deterministic pure-computation PRA operations (`conformal`, `selector`,
`mitigation`, `barren_plateau`, `symbolic_regression`, `mlip`, `mission_blame`,
`mcweeny_purify`, and other deterministic Go/Python kernel ops) may opt into a
replay-verified ledger receipt by sending
`{"kind": "...", "payload": {...}, "session_id": "...", "request_id": "...", "seal_receipt": true}`.
The handler authorizes the known session, validates the request id through the slow
idempotency rail, computes the result, recomputes it and compares canonical SHA-256
hashes, then seals a signed `pra_run_sealed` ledger event and returns a
`pra_receipt` object (`schema: kubona.pra.receipt/v1`, input/result/replay hashes,
`replay_verified`, ledger event id/hash, and an `/api/operations/{request_id}`
receipt link). A replay hash mismatch refuses to seal. Same `request_id` with the
same content replays the byte-identical receipt; different content returns `409`.
Storage/network/sandboxed/operator-only operation kinds, and wall-clock-dependent
workers (`benchmark` timestamps, `qec_lab`/`coset_ensemble` latency telemetry),
are refused before any computation because they cannot replay deterministically.
Receipts are computation audit evidence only, never scientific claims. The Console
Research Evidence runner exposes **Seal & replay-verify receipt** and links to the
idempotent operation receipt JSON.

## 3. Experiment Atoms & Kubona Alien Sampler

Located in `platform/kubona/sampler/` and exposed via `POST /api/sampler/propose` (plus Console **Proofs → Research** `ResearchMapPanel.tsx`):

- **Per-tenant Experiment Atoms (`atoms.py`, `Q-81`):** Decomposes settled and failed jobs, QEC runs, verified and contested claims, and memories into typed atoms (`ansatz`, `molecule`, `qec_code`, `decoder`, `noise_model`, `mitigation`, `backend`, `theorem_family`, `failure_mode`). Mixing records across `tenant_id` raises `TenantIsolationError` / `403 forbidden`.
- **Althea-inspired $F_\beta$ scoring (`scoring.py`):** Combines smoothed 2-hop PPMI **coherence**, per-lab recency-weighted **cognitive availability** ($A_{\text{cog}}$), and Kubona **execution availability** ($A_{\text{exec}}$) to propose coherent, under-explored, locally executable triples.
- **Diversity, screening & evaluation (`sampler.py`):** Selects top-$K$ proposals with greedy **Vendi Score** diversity regularization (emitting `mode_collapse_warning` if effective diversity drops), runs tractability + dual-use checks, decodes concrete `spec_patch` + `falsifier` hypotheses (`source="alien"`), and includes offline `evaluate_temporal_holdout` and `compare_sampler_vs_baseline` harnesses.

## 4. Kubona ML Self-Reliance Spine

Pure-NumPy ML infrastructure under `platform/kubona/ml/` (no PyTorch dependency in `core`/`bridge`):

- **Content-addressed Dataset Builder (`datasets.py`):** Enforces per-tenant isolation, secret redaction, chronological temporal train/val/test splits, and SHA-256 dataset IDs (`ds_<sha256[:12]>`).
- **Eval-gated Model Registry (`registry.py`):** Stores SHA-256-verified weight blobs and `ModelCard` metadata; `promote()` fails closed on Brier/ECE ceiling violations or regression against the active model; `rollback()` atomically restores the prior promoted model.
- **Calibrated Advisory Predictors (`predictors.py`):** L2-regularized logistic regression with Platt temperature scaling, Brier score, and ECE — strictly `advisory_only: true` (never bypassing budget/autonomy/dual-use gates).
- **Anchored GNN-MLIP & Eval-Gated GQE:** `kubona/research/gnn_mlip.py` adds `anchor_screen_graphs(...)` (`anchored: true` only when classical/PySCF reference energies are evaluated); `kubona/autoresearch/gqe.py` upgrades `GQEHarness` to an eval-gated autoregressive log-bilinear sequence circuit proposer; `kubona/mission/controller.py` unblocks `ml_step` when $\ge 4$ labeled session records are supplied (failing closed otherwise).
- **Hindsight Auto-Reindex:** `HindsightStore.SetEmbedder` (`platform/core/pkg/memory/hindsight.go`) detects embedding model changes and reindexes stale vectors automatically via `ReindexStaleEmbeddings`.

## 5. Sandboxed Lean 4.36 Prover Service, Graph Premise Search & `QecCore`

- **Production default preserved (`Q-136`):** `platform/contracts/lean-toolchain` remains pinned to Lean **4.34.1** until the full OAI 4.36 solution gate closes.
- **Opt-in 4.36 Prover Service (`platform/kubona/mission/lean_prover.py`):** Provides AXLE-style `verify_proof` (Docker `--network=none --read-only --cap-drop=ALL` or host CLI, rejecting `sorry`/`sorryAx`/`admit`/`native_decide`/`unsafe`/`implemented_by`), `sorry2lemma`, `merge_proofs`, and paranoid comparator bundle export — bridged via `pra_worker` (`lean_verify_proof`, `lean_sorry2lemma`, `lean_merge`, `lean_premise_search`, `lean_audit_deep`) while `kubonad` stays Dockerless.
- **Graph Premise Search & Deep Auditor:** `PremiseGraphIndex` runs Sparse Personalized PageRank (PPR) over `platform/lean/KubonaLibrary/index.json` paired with `GuidanceMemory` failure tracking; `audit_formalization_deep` layers an independent semantic critic and `plausible` counterexample probe over the Pistis 5-condition gate.
- **`KubonaLibrary` (`platform/lean/KubonaLibrary/QecCore.lean`):** Expanded with sorry-free GF(2) inner product (`gf2Dot`, `gf2Dot_comm`, `gf2Dot_zero_right`), CSS orthogonality (`cssOrthogonal`, `cssOrthogonal_symm`), Hamming-weight additivity (`hammingWeight_append`), and DRAT unit contradiction (`drat_unit_contradiction`) lemmas.
