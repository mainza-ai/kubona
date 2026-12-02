---
type: concept
name: Kubona ML/AI self-reliance audit and plan (2026-11-29)
date: 2026-11-29
updated: 2026-12-02
tags: [audit, ml, ai, self-reliance, local-first, training, evaluation, plan]
sources: [source-local-ai-stack-2026, source-alien-space-of-science-2026, source-lacuna-research-map-2026]
status: tracked
---

# Kubona ML/AI self-reliance audit and plan (2026-11-29)

> **What this page is.** A code-plus-runtime audit of Kubona's ML/AI
> capabilities, asking the uncomfortable question: if the cloud model
> disappeared tomorrow, what would Kubona still be able to learn and do? It
> records the measured current state, the gap register M-01…M-24, the R0–R7
> self-reliance program, and the answers to the new ML decisions Q-83…Q-92.
> No product code changed in this pass.

## Verdict

Kubona has the **inference plumbing** and the **data**, but not the **learning
layer**.

- The LLM router already supports local providers (OMLX, Ollama, LM Studio,
  Strata), role routing, air-gap gates, local model discovery, and a GGUF model
  catalog. In the audited deployment, however, **0 of 9 roles are local**; the
  active provider is a cloud NVIDIA model.
- Memory can use a local neural embedder, but the **default is a lexical-hash
  384-d vector**, not a semantic model.
- Autoresearch mutates code/circuits and evaluates them, but **never updates
  weights**; GQE is an **n-gram stand-in** for the planned transformer.
- There is **no training, dataset, adapter, registry, or model-eval rail**; no
  torch/scikit-learn in the runtime; no model cards or licences.
- The ledger is a real corpus for the first models: **846 jobs** (798 completed,
  47 failed), 23 job types, 288 claims, 111 hypotheses, 52 plans, 91 QEC runs,
  149 manuscripts, 66 memories, 52 transcript scores, 9,702 events.

The machine can host self-reliance: Apple **M3 Max / 128 GB**, Ollama with
Qwen3.6 23B + Granite 3B + Llama 3.2 3B + nomic-embed-v2, MLX available, and a
local 3B answered a surface-code question correctly in 9.2 s; a 768-d embedding
returned locally. **The missing piece is orchestration and evaluation, not
hardware.**

## Execution update (2026-11-29, R1a inference slice)

> ⚑ Update (2026-12-02, Wave 7 `b9a97ce4`): The pure-NumPy Kubona ML
> Self-Reliance Spine (`R2`–`R5`, zero PyTorch in `core`/`bridge`) now ships:
> content-addressed tenant-isolated `DatasetManifest` builder with temporal
> splits (`platform/kubona/ml/datasets.py`), eval-gated `ModelRegistry` with
> SHA-256 tamper checks & rollback (`platform/kubona/ml/registry.py`), calibrated
> advisory logistic predictors with Brier/ECE (`platform/kubona/ml/predictors.py`),
> classical/PySCF-anchored `anchor_screen_graphs` (`platform/kubona/research/gnn_mlip.py`),
> eval-gated sequence circuit proposer replacing the n-gram stand-in in
> `platform/kubona/autoresearch/gqe.py`, unblocked `ml_step` in
> `platform/kubona/mission/controller.py` (failing closed if `<4` labeled records),
> and automatic Hindsight embedding reindex-on-model-change in
> `platform/core/pkg/memory/hindsight.go`. See `docs/autonomous-missions-and-alien-sampler.md`.

The audit baseline below is preserved. In the same pass, the **inference half of
R1 landed and was verified live**:

- `pkg/llm/config.go` now selects the default local engine by platform when
  `KUBONA_LLM_PROVIDER` is unset: **oMLX/MLX on macOS**, **Ollama/llama.cpp on
  Windows/Linux**, Strata as the fallback when the preferred engine has no
  `*_MODEL`. An explicit provider still wins.
- `OMLX_BASE_URL`, `OLLAMA_BASE_URL`, and `LMSTUDIO_BASE_URL` are overridable
  env variables; compose passes `OMLX_MODEL` and points local engines at
  `host.docker.internal` on Docker Desktop and `host-gateway` on Linux.
- The live deployment was switched from NVIDIA to **oMLX
  `Inkling-2-Mini-MLX-8bit`** on the host `:8787`; **9/9 roles are local**;
  Kubona's own `POST /api/llm/test` returned `success:true`,
  `reply:"kubona-inkling-8bit-ok"`, `cost_usd:0`, **2.3 s**, **41.49 tok/s**.
- Unit tests cover the macOS/Windows/Linux/fallback matrix and the base-URL
  overrides.

**Model choice (measured, same host).** `Inkling-2-Mini-MLX-8bit` is the
default: the 8-bit build preserves the **1M-token context** with better quality
than the oQ4e build and still measures **41.49 tok/s**. The model is
configuration, not code: switch with `OMLX_MODEL` / the LLM settings surface, no
rebuild.

| Model | Context | Measured generation | Note |
|---|---|---|---|
| `Inkling-2-Mini-MLX-8bit` | **1M** | 41.49 tok/s via Kubona (2.3 s) | **active default** |
| `Inkling-2-Mini-oQ4e-mtp` | **1M** | 43.89 tok/s (2.2 s) | measured fallback |
| `Ternary-Bonsai-2.5-27B-mlx-2bit` | 262k | 15.9 tok/s (3.8 s) | measured 27B fallback |
| `Qwen3.8-27B-bf16` | 262k | 4.26 tok/s (12.3 s) | too slow for default |

**Still open in R1:** neural embeddings are not yet the default (memory remains
lexical-hash 384-d), and the offline smoke test has not been run.

## Evidence

> ⚑ **Hybrid amendment (2026-11-29):** the operator opted into cloud reasoning
> (`KUBONA_LLM_CLOUD=1`). The deployment now runs **NVIDIA as the primary LLM
> for all nine roles with oMLX as a per-role local fallback**, while local
> Ollama `nomic-embed-text-v2-moe` (768-d) now serves embeddings. The R1a
> local-only state below is historical; it remains the offline/air-gap profile.

| Probe | Result |
|---|---|
| `/api/llm/settings` (audit start) | active `nvidia/nemotron-3.5-super-vl-120b-a12b`; local providers enabled; **0/9 roles local**; `cloud_llm_opt_in=true` |
| `/api/llm/settings` (after R1a) | active `omlx/Inkling-2-Mini-MLX-8bit`; base `http://host.docker.internal:8787/v1`; **9/9 roles local** (historical; hybrid amendment below) |
| `/api/llm/test` (after R1a) | `success:true`, `reply:"kubona-inkling-8bit-ok"`, `cost_usd:0`, 2.3 s, 41.49 tok/s (historical) |
| `/api/llm/settings` (hybrid) | active `nvidia/nemotron-3.5-super-vl-120b-a12b`; all roles cloud primary + oMLX `Inkling-2-Mini-MLX-8bit` fallback; air-gap off |
| Local embeddings (hybrid) | Ollama `nomic-embed-text-v2-moe`, **768-d**, reached from the container |
| `/api/llm/discover` | oMLX `:8787` (`Inkling-2-Mini`, Llama 3.2 3B, Qwen3.8 27B variants), Ollama `:11434`, Strata `:47831` |
| Host | Apple M3 Max, 128 GB unified; Docker VM 16 CPU / ~10 GB; no GPU in container |
| Local runtimes | Ollama, `llama-server`, `mlx_lm`, MLX core; models Qwen3.6 23 GB, Granite 3B, Llama 3.2 3B, nomic-embed-v2 |
| Local inference | Granite 3B: correct surface-code answer, 9.2 s (20+30 tokens) |
| Local embeddings | nomic-embed-v2-moe: **768-d** vectors, two texts |
| Python deps | no torch, no scikit-learn; numpy/scipy/pennylane only; MLX via conda |
| Embeddings in Kubona | `KUBONA_EMBEDDING_URL` optional; lexical-hash fallback default; 384 dims |
| Autoresearch | measured harness/sandbox/spend; GQE n-gram stand-in; no weight updates |
| Data labels | 846 jobs with status/cost/result; 288 claims (243 contested/29 asserted/16 verified); 111 hypotheses (42 shortlisted); 52 transcript scores; 0 chat feedback |
| Model hub | GGUF download catalog; no managed serving/training/registry |
| Memory | Hindsight int8 vectors, decay/hybrid recall; tiered storage module unserved |

## Capability audit

Full 24-row map: [[ml-capability-map]]. Summary by subsystem:

| Subsystem | ML/AI today | Missing |
|---|---|---|
| LLM router/settings | Strong provider abstraction, roles, cost/air-gap gates | Local default, model registry, eval-based routing |
| Memory/Hindsight | Neural-optional embeddings, int8, decay, hybrid recall | Neural default, embedding model versioning/reindex |
| Autoresearch | Sandboxed mutate/evaluate, measured harness, spend caps | Weight updates, trained GQE, dataset export, anti-collapse |
| Hypotheses/tournament | Deterministic diagnostics, strict LLM proposer, Elo | Learned ranker/coherence, availability, preference training |
| Risk/approval | Persisted rule taxonomy, human gates | Calibrated classifier, uncertainty/abstention |
| QEC/codesign | Exact/simulator rails, MILP, heuristics | ML prioritizers (never replacing exact verification) |
| Literature | arXiv/OpenAlex/Crossref; Lacuna map planned | Local embeddings/reranker; map atoms/directions |
| Publication | Deterministic manuscript/verify | Local critic/editor adapter; eval-gated summaries |
| Observatory | External Atlas lens | Local vision/figure understanding (optional) |
| Evaluation | Brier/ECE, 13-task benchmark, transcript scores | Model-vs-base/prompt harness, temporal/regression/blind judging |
| MCP/agents | 54 tools, profiles, skills | ML tools (predict/score/embed) with scopes |
| Cost/governance | Ceilings, approvals, receipts | Per-model token/cost accounting, cloud-vs-local savings |
| Security/privacy | IFC, sandbox, air-gap, tenant isolation | Training-data privacy/consent, model supply-chain/licences |

## Gap register

| ID | Sev | Gap | Evidence | Impact |
|---|---|---|---|---|
| M-01 | P0 | Cloud-first default posture | 0/9 roles local; active NVIDIA at audit start; **R1a now 9/9 local (oMLX)** | Offline/air-gap loses the agent brain (R1a closed); embeddings still R1b |
| M-02 | P0 | Lexical embeddings by default | `lexical-hash-v1` 384-d; no embedder configured | Recall misses semantic matches; memory/literature weak |
| M-03 | P0 | No tabular ML | rules/heuristics only; no sklearn | Failure/cost/risk predictions unexploited despite 846 labels |
| M-04 | P1 | No learned classifiers | rule risk taxonomy | Calibration/uncertainty missing |
| M-05 | P1 | No learned ranker | static/Elo heuristics | Hypothesis/review triage not learned from outcomes |
| M-06 | P1 | No local generation adapters | all roles cloud | No offline copilot/scribe; cloud cost/egress |
| M-07 | P1 | GQE is a stand-in | n-gram in `gqe.py`; Unsloth plan only | Flywheel never trains the proposer |
| M-08 | P0 | No fine-tuning/adapter rail | no PEFT/TRL/MLX training code | Cannot adapt models to Kubona |
| M-09 | P1 | No RL/RLVR | concepts only; no trainer | Verifiable tool/circuit rewards unused |
| M-10 | P0 | No dataset builder/versioning | ledger records only | Training is irreproducible/unauditable |
| M-11 | P0 | No model registry/lifecycle | model IDs in config; GGUF catalog | No rollback/licence/base pinning |
| M-12 | P0 | No model eval harness | decision evals only | Cannot prove an adapter is better than prompt/base |
| M-13 | P2 | No distillation | cloud teacher only | No path from teacher to local student |
| M-14 | P2 | No active learning | none | Labels/experiments chosen ad hoc |
| M-15 | P1 | No learned forecasting/anomaly | watchdog heuristics | Budget/failure surprises |
| M-16 | P1 | No local clustering/topic model | Lacuna external | No own atom/direction map |
| M-17 | P2 | No local multimodal | Atlas external | Figure/vision/audio notes unavailable offline |
| M-18 | P1 | No model-assisted experimental design | deterministic diagnostics | Information gain not optimized |
| M-19 | P2 | No synthetic data pipeline | LLM generation only | No verifier-filtered training data |
| M-20 | P2 | No AutoML/HP tuning | autoresearch for circuits | Tabular/adapters untuned |
| M-21 | P1 | No model observability/drift | token/cost metrics only | Silent model degradation |
| M-22 | P0 | No model-behavior safety eval | action risk classifier only | Self-trained model can regress/refuse/hallucinate unmeasured |
| M-23 | P1 | No federated/privacy learning policy | tenant isolation only | Cross-lab training could leak |
| M-24 | P2 | No speech/voice | none | Lab notes/voice interaction absent |

## Plan R0–R7

### R0 — Policy, data governance, and compute envelope (P0, ~3–5 days)

- Local-first posture: local providers are the default for bounded roles;
  cloud requires explicit `KUBONA_LLM_CLOUD=1`; air-gap profile must pass a
  smoke test with no egress.
- Tenant/privacy: per-lab training by default; explicit grants for cross-lab;
  PII/secret scan before dataset inclusion; retention rules.
- Model/data cards, licence policy (Apache/MIT preferred; Gemma/llama terms
  reviewed), base revision pinning, artifact hashes.
- ML worker envelope: optional compose profile (CPU/10 GB) + host-native MLX for
  training; no GPU assumption; no Torch in core/bridge.
- Tests: offline smoke, consent refusal, licence gate, dataset redaction.

### R1 — Local inference and embeddings default (P0, ~1 week)

**R1a inference — landed and live (2026-11-29).**

- Platform-aware default: oMLX/MLX on macOS, Ollama/llama.cpp on Windows/Linux,
  Strata fallback; explicit `KUBONA_LLM_PROVIDER` wins.
- `OMLX_BASE_URL` / `OLLAMA_BASE_URL` / `LMSTUDIO_BASE_URL` overrides; compose
  defaults to `host.docker.internal` (Docker Desktop) or `host-gateway` (Linux).
- Live proof: active oMLX/Inkling-2-Mini-MLX-8bit, **9/9 roles local**, Kubona
  `/api/llm/test` `success:true` at **0 USD**, 2.3 s, 41.49 tok/s (R1a,
  historical). **Hybrid amendment:** cloud NVIDIA is now the nine-role primary
  with oMLX fallback; local embeddings are live at 768-d.
- Model policy: Inkling-2 Mini 8-bit (1M context) is the default; oQ4e
  (43.89 tok/s) and Ternary-Bonsai (15.9 tok/s) are measured fallbacks.
- Files: `pkg/llm/config.go`, `pkg/llm/local_default_internal_test.go`,
  `pkg/llm/env_defaults_test.go`, `platform/docker/compose.prod.yml`,
  `.env.example`.

**R1b embeddings — landed (2026-11-29).**

- Local Ollama `nomic-embed-text-v2-moe` serves `/api/embeddings` at **768-d**;
  `KUBONA_EMBEDDING_URL` / `KUBONA_EMBEDDING_MODEL` are wired through compose.
- The lexical-hash fallback remains for endpoint failure/offline.
- Recall-vs-lexical measurement and reindex-on-model-change remain follow-ups.
- Files: `pkg/memory/vector.go`, compose env, `.env.example`.

### R2 — Dataset/eval/registry spine (P0, ~2 weeks)

- Dataset builder: ledger → typed rows (jobs/plans/claims/hypotheses/feedback);
  content-addressed versions; temporal/tenant splits; negative results.
- Eval harness: held-out task metric, calibration, regression, blind pairwise,
  cost/latency; model card generator.
- Registry: base model/revision, adapter/dataset hash, eval report, licence,
  rollback target; MCP/API read tools.
- Acceptance: a dataset and an eval report reproduce from hashes; no model
  artifact without a card.

### R3 — Tabular models (P0, ~1–2 weeks)

- Failure predictor (job success/failure), cost predictor, risk/approval triage
  from 846 jobs/288 claims; gradient boosting/logistic in the ML worker;
  calibration (Brier/ECE) and feature provenance.
- Integrate as **advisory**: preflight warnings, plan prioritization, review
  triage; never bypass budget/risk/ledger gates.
- Acceptance: temporal holdout AUC/MAE targets agreed before training; no
  regression vs heuristic; explanations available.

### R4 — Embeddings/reranker (P1, ~1–2 weeks)

- Local neural embeddings for Hindsight/literature; claim/hypothesis/paper
  reranker trained on preferences/outcomes; reindex/versioning.
- Acceptance: recall@k and review-time reduction measured; lexical fallback
  preserved.

### R5 — Adapters (P1, ~2–4 weeks)

- LoRA/QLoRA via MLX (host) / Unsloth / PEFT+TRL for: manuscript critic/editor,
  hypothesis proposer/critic, literature relevance, GQE circuit proposer.
- Prompt/RAG baseline first; train only on measured gaps; 1–4B bases; Apache/MIT
  preferred; adapters base-bound; merge→quantize for serving.
- Acceptance: blind pairwise ≥55% (target 65%) and regression ≤3 points; model
  cards; rollback.

### R6 — RLVR / preference (P1, ~3–4 weeks)

- Verifier-grounded rewards (tool success, code/circuit validity, measured
  experiment outcome), process rewards, small-model GRPO; anti-collapse and
  reward-hacking monitors; hold out by time/tenant.
- Acceptance: verifier pass rate improves on held-out tasks without reward
  inflation; no safety regression.

### R7 — Lifecycle and scorecard (P1, ~2 weeks)

- Serving/canary/rollback, drift and eval history, periodic retraining,
  cloud-vs-local token accounting, self-reliance dashboard.
- Acceptance: a failed canary rolls back automatically; scorecard published.

### Sequencing

`R0 → (R1 ∥ R2) → R3 → R4 → R5 → R6 → R7`. R1 can start immediately on the
audited host; R3 delivers the first measurable ML value; R5/R6 wait for R2.

## Decisions (Q-83…Q-92)

| Q | Decision | Why |
|---|---|---|
| **Q-83** | **Local-first by default** for bounded roles; cloud is an explicit, metered teacher/fallback. Air-gap profile must work offline. | 0/9 local roles means the agent brain disappears offline; local inference is already proven on the host |
| **Q-84** | Build **tabular first** (failure/cost/risk), then neural embeddings, then adapters, then GQE/RLVR. No frontier-LLM training. | 846 labeled jobs give immediate, explainable value; model training without eval/data first is unmeasurable |
| **Q-85** | **Tenant-scoped, provenance-linked data**; per-lab default; explicit grants for cross-lab; PII/secret scan; dataset hash + model card. | 80 job tenants; training on pooled data would leak unpublished results and break attribution |
| **Q-86** | **LoRA/QLoRA adapters**, not full fine-tunes; prompt/RAG baseline first; ship only on measured uplift; base-bound, versioned, merge→quantize. | Adapters fit local hardware and are reversible; full fine-tunes are costly and unmeasurable without an eval rail |
| **Q-87** | **OMLX/Ollama/llama.cpp** OpenAI-compatible local servers as default; MLX for Apple; vLLM optional for GPU serving; no new mandatory core runtime. | Kubona already speaks OpenAI-compatible providers; reuse the router, avoid a new mandatory dependency |
| **Q-88** | **Separate optional ML worker** (CPU in container, MLX host-native, optional GPU); no Torch in core/bridge; explicit caps. | The Mac Docker VM has ~10 GB/no GPU; training must not destabilize the science daemon |
| **Q-89** | **No model without a held-out eval + regression + blind pairwise + model card + rollback**; base/prompt baseline mandatory. | A fine-tune that is not better than base+prompt should not ship; provenance/licence must travel with the artifact |
| **Q-90** | **Autoresearch/ledger flywheel**, but rewards from measured verifiers only; no self-reported scores; diversity/collapse monitoring; human gates. | Self-reported rewards are forgeable (already refused in prod); RLVR collapse/reward hacking is documented |
| **Q-91** | Adopt a **self-reliance scorecard** (roles local, neural embeddings, models in registry, uplift, cloud tokens avoided, offline pass). | What is measured improves; the 0/9 baseline makes the gap visible |
| **Q-92** | Prefer **Apache-2.0/MIT** bases/datasets (Qwen3, Nomic, BGE-M3, MiniLM, PEFT/MLX); review Gemma/Llama terms before shipping derivatives. | Kubona is Apache-2.0; licence compatibility is a release condition, not a detail |

## Evaluation and acceptance

- **Compilation/tests:** ML worker has unit tests for dataset hashing, splits,
  eval metrics, registry, refusal/privacy; no network in unit tests.
- **Runtime:** offline smoke (no egress), local role call, local embedding,
  one tabular model training + inference, one adapter eval + rollback.
- **Gate:** no model promoted without a card and an eval report; self-reliance
  scorecard in CI or ops.
- **Honesty:** tabular/adapters are advisory; measured claims, budgets, risk,
  and ledger gates remain authoritative.

## Relation to Lacuna / Alien Space

- Track A ([[lacuna]]) supplies literature/map/proposals; local embeddings and
  rerankers make it usable offline.
- Track B ([[kubona-alien-sampler]]) depends on the data/eval spine here: atoms,
  coherence/availability models, and the sampler are ML models and must follow
  R2/R5/R6 principles.
- The self-reliance program is the **platform substrate** for both tracks; it is
  not a replacement for the Lacuna sidecar.

## Non-goals

- Training a frontier LLM or competing on parameter count.
- Replacing measured quantum/chemistry results with learned predictions.
- Cloud-free absolutism: cloud is allowed when explicitly chosen and metered.
- Shipping a model without an eval, licence, or rollback.

## Verification performed

- Live `/api/llm/settings` read (roles/providers), host runtime probe (Ollama,
  llama.cpp, MLX), local embedding (768-d) and local chat (9.2 s) probes.
- Read-only ledger snapshot for corpus/labels (846 jobs, 288 claims, 111
  hypotheses, 52 transcript scores).
- Code reads: `pkg/llm` providers/air-gap, `pkg/memory/vector.go` fallback,
  `pkg/autoresearch` harness/GQE, `pkg/hf` model catalog, `pkg/knowledge` lexical
  similarity, LLM settings UI.
- R1a code change: platform-aware default provider + base-URL overrides; unit
  tests `TestDefaultActiveProviderByOS`,
  `TestDefaultActiveProviderFallsBackWhenModelUnset`,
  `TestLocalProviderBaseURLOverrides` pass.
- Live R1a proof: settings switched to oMLX/Inkling-2-Mini-MLX-8bit, 9/9 roles
  local, `/api/llm/test` `success:true` (`0 USD`, 2.3 s, 41.49 tok/s).
- `scripts/wiki-lint.py --strict` clean; `repo-counts --check` OK.

## Related

[[local-ai-self-reliance]] · [[ml-capability-map]] ·
[[source-local-ai-stack-2026]] · [[unsloth]] · [[karpathy-autoresearch]] ·
[[evaluation-and-benchmarks]] · [[lacuna-alien-space-integration-audit-2026-11-29]] ·
[[kubona-alien-sampler]] · [[kubona-platform-research-audit-2026-11-29]] ·
[[memory-management-2026-11-18]] · [[questions]]
