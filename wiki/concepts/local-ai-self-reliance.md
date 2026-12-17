---
type: concept
name: Local AI Self-Reliance
date: 2026-11-29
updated: 2026-12-17
tags: [ml, ai, self-reliance, local-first, inference, embeddings, fine-tuning, rlvr, architecture]
sources: [source-local-ai-stack-2026]
status: adopted
---

# Local AI Self-Reliance

**Definition.** Kubona can **infer, embed, learn, evaluate, serve, and improve
models on infrastructure it controls**, using cloud models only as an explicit,
metered teacher or fallback. Self-reliance is a capability ladder, not
isolation: the platform must still work offline for its core science, and may
escalate to frontier models when the operator opts in.

The audit found that Kubona has the **inference plumbing** (OMLX/Ollama/LM
Studio/Strata providers, role routing, air-gap gates, local model discovery,
GGUF catalog) but not the **learning lifecycle**: 0/9 roles local in the audited
deployment, lexical-hash embeddings by default, no training/dataset/registry/eval
rail, and a stand-in n-gram in place of the GQE transformer. See
[[kubona-ml-self-reliance-audit-2026-11-29]].

**Execution update (2026-11-29; clarified 2026-12-17):** the inference half
of R1 is live. With `KUBONA_LLM_PROVIDER` unset, routing prefers **oMLX/MLX on
macOS**, **Ollama/llama.cpp on Windows/Linux**, and falls back to **Strata**
when the preferred engine has no model configured; an explicit
`KUBONA_LLM_PROVIDER`/per-role assignment wins. The stock `.env.example` sets
`STRATA_MODEL=iq3_s` and leaves other local model vars blank, so a fresh stack
starts on Strata until a local model is configured. The 2026-11-29 deployment
ran **9/9 roles on oMLX** (`Inkling-2-Mini-MLX-8bit`, 1M context, host `:8787`)
and Kubona's own `/api/llm/test` returned `success:true` at **0 USD** (2.3 s,
41.49 tok/s). `Inkling-2-Mini-oQ4e-mtp` (43.89 tok/s) and
`Ternary-Bonsai` (15.9 tok/s) are measured fallbacks. Neural embeddings
remain the next R1 slice.

> ⚑ Correction (2026-12-03): the operator switched the oMLX default to
> **`Inkling-2-Mini-Uncensored-MLX-oQ8`**. The live persisted settings (revision
> 22) carry it as `providers.omlx.default_model` and as every role's oMLX
> fallback; `.env`/`.env.example` and `scripts/research_e2e.py` name it too.
> `/api/llm/test` returns `success:true` at `$0.00`. The 8-bit model remains a
> measured fallback and the earlier 41.49 tok/s figure stays as history, not as
> the current default's measurement. See
> [[workbench-mission-control-audit-2026-12-03]].

## The seven layers

| Layer | What self-reliance means | Kubona today |
|---|---|---|
| **1. Inference** | Local OpenAI-compatible servers (Ollama/llama.cpp/OMLX/MLX) serve the role set; cloud is opt-in | **Hybrid:** NVIDIA primary for 9 roles when `KUBONA_LLM_CLOUD=1`; oMLX local fallback; local offline profile preserved |
| **2. Embeddings** | Neural local embeddings for memory/literature with prefix/context correctness; lexical fallback | **Landed:** Ollama nomic-embed-v2, **768-d**; lexical fallback retained |
| **3. Classical ML** | Tabular models for failure/cost/risk/outcome prediction, calibrated and explainable | Heuristics/rules only |
| **4. Adapters** | LoRA/QLoRA adapters for summarization, critique, hypothesis scoring, literature relevance, GQE | No trainer; GQE n-gram stand-in |
| **5. RLVR / preference** | Verifier-grounded small-model RL (tool-use, code/circuit validity) with process rewards and anti-collapse | No trainer; 52 transcript scores unused |
| **6. Data flywheel** | Versioned, tenant-scoped datasets from jobs/claims/plans/loops/feedback; negative results included | Ledger data exists (846 jobs, 288 claims, 111 hypotheses); no dataset builder |
| **7. Registry/eval/serving** | Model cards, hashes, licences, held-out eval, canary/rollback, drift monitoring | No registry/eval/serve lifecycle |

## Architecture

```
                 ┌──────────────────────────── Kubona core (Go) ───────────────────────────┐
                 │ LLM router (pkg/llm) · roles · cost/air-gap gates · MCP · ledger         │
                 └───────────────┬───────────────────────────────┬────────────────────────┘
                                 │ local OpenAI-compatible        │ optional cloud teacher
                                 ▼                                ▼
        ┌──────────────────────────────────┐          ┌───────────────────────────────┐
        │ Host-native local models          │          │ Cloud providers (opt-in)       │
        │ Ollama · llama.cpp · OMLX · MLX   │          │ distillation / hard reasoning  │
        └──────────────────────────────────┘          └───────────────────────────────┘
                                 │
                                 ▼
        ┌──────────────────────────────────────────────────────────────────────────────┐
        │ Optional ML worker (separate profile; CPU in container, MLX on macOS host)     │
        │ dataset builder → tabular ML → embeddings → LoRA/QLoRA → RLVR → eval → registry│
        │ content-addressed datasets/models · tenant-scoped · no core/bridge coupling    │
        └──────────────────────────────────────────────────────────────────────────────┘
```

- **Do not put Torch/Transformers in the core bridge.** Keep the ML worker
  optional (like the QEC worker), with explicit CPU/memory caps; MLX training
  runs natively on the Apple-silicon host (the Linux Docker VM has ~10 GB and no
  GPU). Container CPU models handle tabular/embeddings; host models handle LLM
  inference and fine-tuning.
- **One interface:** the ML worker and host servers expose OpenAI-compatible
  APIs; Kubona's existing provider abstraction and role routing already consume
  them.
- **Content-addressed artifacts:** dataset hash, base model revision, adapter
  hash, hyperparameters, eval report, licence, and training provenance live in
  the ledger; a model is a first-class artifact, not a mutable file.

## Model portfolio (build order)

| Order | Model | Why first | Data |
|---|---|---|---|
| 1 | **Failure/cost predictor** (gradient boosting / logistic) | 846 jobs with outcomes/costs; explains which experiments to run; no GPU | jobs/plans |
| 2 | **Risk/approval triage** (calibrated classifier) | 288 claims + risk labels; advisory only, humans keep the gate | claims/plans |
| 3 | **Neural embeddings** (nomic/Qwen3 local) | Memory/literature recall; immediately replaces lexical default | memories/papers |
| 4 | **Claim/hypothesis relevance ranker** (cross-encoder or small LoRA) | 111 hypotheses/288 claims; reduces review load | hypotheses/claims/reviews |
| 5 | **GQE / circuit proposer** (LoRA on successful circuits) | Replaces the n-gram stand-in; measured harness | autoresearch library |
| 6 | **RLVR tool-use/code adapter** (GRPO on small model) | Verifiable tool/circuit rewards; only after eval + dataset exist | traces/verifiers |
| 7 | **Local copilot/scribe adapter** | Distill cloud teacher into local model; offline quality | curated traces |

Do **not** train a frontier LLM. The goal is task-specific competence with
measured uplift, not parameter-count vanity.

## Data flywheel and governance

- **Sources:** jobs/params/results, plans/spec patches, claims/evidence,
  hypotheses/tournament outcomes, lab knowledge/negative results, transcript
  scores, chat feedback, manuscript sections, QEC runs.
- **Labels:** success/failure, cost, duration, claim verdict, review score,
  human accept/reject, tool success, verifier pass/fail. Negative results are
  first-class.
- **Splits:** temporal (train pre-cutoff, test post-cutoff) and per-tenant
  holdout; never random-split near-duplicates.
- **Privacy:** per-lab by default; cross-tenant training requires explicit
  grants or a documented aggregate boundary; PII/secret scanning before a row
  enters a dataset.
- **Provenance:** every row points to its ledger record; dataset hash and model
  card are exported with the artifact.
- **Anti-reward-hacking:** rewards come from measured evaluators/verifiers, not
  self-reports; keep human/ledger gates; monitor collapse/diversity.

## Evaluation gate (no model ships without it)

1. **Held-out task metric** vs base+prompt (and vs heuristic where applicable),
   with confidence intervals and per-class results.
2. **Calibration** (Brier/ECE) for probabilistic models.
3. **Regression set** for general/adjacent tasks (forgetting check).
4. **Blind pairwise** human/LLM judgment for generative adapters (calibrated
   against experts).
5. **Cost/latency** and resource caps.
6. **Model card** with base licence, dataset licence, limitations, eval report,
   rollback target.

## Self-reliance scorecard

| Metric | Target |
|---|---|
| Roles served locally (default profile) | 9/9 for bounded roles; cloud only for explicit escalation |
| Embeddings neural-local | 100% of memory/literature retrieval; lexical fallback only on failure |
| Core workflows offline | Chat/copilot, memory recall, experiment planning, publication draft pass with no egress |
| Trained models in registry | ≥3 (failure, embeddings/reranker, one adapter) in the first program |
| Measured uplift | tabular ≥ baseline AUC/MAE target; adapter ≥55% blind preference with no >3-pt regression |
| Cloud tokens avoided | tracked per role; report monthly |
| Eval coverage | every model has a held-out eval + model card |
| Data provenance | 100% of training rows resolve to a ledger record |

## Phases (R0–R7)

- **R0 Policy/data** — local-first posture, tenant/consent, model/data cards,
  licence policy (Apache/MIT preferred), ML worker envelope.
- **R1 Local default** — **R1a done:** platform-aware local default (offline
  profile); **R1b done:** local 768-d embeddings. The live deployment now runs
  the hybrid profile (cloud primary + local fallback); cloud remains explicit
  via `KUBONA_LLM_CLOUD=1`.
- **R2 Dataset/eval** — dataset builder + splits + eval harness + registry
  schema.
- **R3 Tabular ML** — failure/cost/risk models, advisory integration, calibration.
- **R4 Embeddings/reranker** — local embedding service + reindex; claim/hypothesis
  ranker.
- **R5 Adapters** — LoRA/QLoRA (MLX/Unsloth/PEFT) for summarization/critic/GQE;
  eval gate.
- **R6 RLVR/preference** — verifier rewards, small-model GRPO, anti-collapse.
- **R7 Lifecycle** — serving/rollback/drift, periodic retraining, scorecard.

Full audit, gaps, and acceptance: [[kubona-ml-self-reliance-audit-2026-11-29]].

## Decisions

Q-83…Q-92 answer the posture, portfolio, data, training, runtime, compute,
evaluation, flywheel, scorecard, and licence choices. See [[questions]].

## Risks

- **Small data** (846 jobs) → overfit; use temporal holdouts and uncertainty.
- **Selection bias** → include failures/contested/retracted.
- **Privacy** → per-lab, grants, redaction.
- **Reward hacking/collapse** → verifier rewards, process signals, diversity
  monitoring, human gates.
- **Model/licence drift** → registry pins base revision + licence; no silent
  upgrades.
- **Compute contention** → ML worker caps; host MLX scheduled, not in the
  request path.
- **Over-automation** → models advise; measured claims/budget/risk gates remain.

## Related

[[ml-capability-map]] · [[kubona-ml-self-reliance-audit-2026-11-29]] ·
[[source-local-ai-stack-2026]] · [[unsloth]] · [[karpathy-autoresearch]] ·
[[evaluation-and-benchmarks]] · [[memory-management-2026-11-18]] ·
[[autonomous-ansatz-optimization]] · [[meta-search-and-self-evolution]]
