---
type: concept
name: Kubona ML/AI capability map
date: 2026-11-29
updated: 2026-11-29
tags: [ml, ai, capabilities, audit, roadmap, self-reliance]
sources: [source-local-ai-stack-2026]
status: tracked
---

# Kubona ML/AI capability map

A deliberately broad map of what an AI-native science platform could do with
ML/AI, what Kubona does today, and the shortest credible path. Priority:
**P0** = self-reliance/measurement blocker; **P1** = high-value gap; **P2** =
later/optional. "Current" is code-and-runtime fact, not aspiration.

| # | Capability | Current (2026-11-29) | Target / enhancement | Gap | P |
|---|---|---|---|---|---|
| 1 | **LLM inference & routing** | 9 roles; OpenAI/Anthropic/Gemini/Ollama/OMLX/Strata; cloud active, 0/9 local in audit deployment | Local-first default, cloud opt-in fallback; per-task routing; model registry | M-01 | P0 |
| 2 | **Text embeddings / retrieval** | Optional local HTTP embedder; lexical-hash 384-d default; Hindsight int8 vectors | Neural local embeddings (nomic/Qwen3/BGE-M3), prefix-aware, reindex on switch | M-02 | P0 |
| 3 | **Classical/tabular ML** | None (rules/heuristics; scipy only) | Failure/cost/risk/outcome models with calibration; explainable, advisory | M-03 | P0 |
| 4 | **Classification** | Rule-based risk taxonomy, triage heuristics, no learned classifier | Calibrated risk/approval/routing classifiers trained on ledger labels | M-04 | P1 |
| 5 | **Ranking / recommendation** | Elo tournament, static heuristic scores; no learned ranker | Learned hypothesis/claim/paper ranker with pairwise preferences | M-05 | P1 |
| 6 | **Generation (text/code)** | LLM roles + strict JSON proposer + sandboxed code mutation | Local adapters for copilot/scribe/critic; distillation from teacher | M-06 | P1 |
| 7 | **Code/circuit synthesis** | LLM mutation + GQE **n-gram stand-in** | Trained GQE/adapter on autoresearch library; measured harness | M-07 | P1 |
| 8 | **Fine-tuning / adapters** | None; Unsloth tracked as plan; no PEFT/TRL/MLX training | LoRA/QLoRA adapters, base-bound, eval-gated, merge/quantize | M-08 | P0 |
| 9 | **RL / RLVR** | None; RLVR described in concept pages | Verifier-grounded GRPO for tool/code/circuit validity; process rewards | M-09 | P1 |
| 10 | **Dataset engineering** | Ledger records only; no dataset builder/versioning/splits | Content-addressed datasets, temporal/tenant splits, negative results | M-10 | P0 |
| 11 | **Model registry/lifecycle** | None; model IDs in config; GGUF catalog | Registry with base revision, adapter/dataset hash, licence, eval, rollback | M-11 | P0 |
| 12 | **Evaluation of models** | Decision evals (Brier/ECE), benchmark tasks, transcript scores | Held-out temporal, calibration, regression, blind pairwise, model cards | M-12 | P0 |
| 13 | **Distillation** | None | Cloud teacher → local student for bounded roles; verifiable traces | M-13 | P2 |
| 14 | **Active learning** | None | Select uncertain/high-value experiments for labeling/execution | M-14 | P2 |
| 15 | **Forecasting / anomaly detection** | Watchdog heuristics, budget alarms | Calibrated failure/cost/anomaly forecasts from jobs/telemetry | M-15 | P1 |
| 16 | **Clustering / topic discovery** | No ML clustering (map via Lacuna external) | Local concept/atom clustering for Kubona corpus/directions | M-16 | P1 |
| 17 | **Multimodal (vision/audio)** | Atlas lens external; no local vision/audio model | Local image understanding, figure extraction, audio notes (optional) | M-17 | P2 |
| 18 | **Causal / experimental design** | Deterministic diagnostics + Bayesian-ish heuristics | Model-assisted design (information gain), never replacing anchors | M-18 | P1 |
| 19 | **Synthetic data** | LLM generation, no pipeline/validation | Synthetic experiment/claim data with verifier filtering | M-19 | P2 |
| 20 | **AutoML / HP tuning** | Autoresearch over circuits/code, not ML models | Small HP search for tabular/adapters; budgeted, logged | M-20 | P2 |
| 21 | **MLOps / observability** | LLM cost/latency telemetry; no model drift metrics | Model metrics, drift, eval history, canary/rollback | M-21 | P1 |
| 22 | **Safety/alignment of self-trained models** | Risk classifier for actions; no model-behavior eval | Red-team/regression suites for adapters; refusal/abstention metrics | M-22 | P0 |
| 23 | **Federated / privacy-preserving learning** | Tenant isolation only | Per-lab training, explicit grants, aggregate-only sharing | M-23 | P1 |
| 24 | **Speech/voice** | None | Optional local ASR/TTS for lab notes (later) | M-24 | P2 |

## What this means

- Kubona is **not blind** to ML/AI: it already routes LLMs, embeds memory,
  runs autoresearch, and has a data-rich ledger. It is **missing the learning
  layer** that turns those assets into local models.
- The highest-ROI first moves are **not** a bigger LLM: they are **neural
  embeddings**, **tabular failure/cost models**, and a **dataset/eval/registry**
  spine. Those are cheap, explainable, and immediately improve the platform.
- Adapters and RLVR are credible after the spine exists; otherwise they produce
  unmeasurable models and reward hacking.
- Multimodal/speech are legitimate future capabilities but not on the critical
  path to self-reliant science.

Full plan and gaps: [[kubona-ml-self-reliance-audit-2026-11-29]]; architecture:
[[local-ai-self-reliance]]; research: [[source-local-ai-stack-2026]].

## Related

[[local-ai-self-reliance]] · [[kubona-ml-self-reliance-audit-2026-11-29]] ·
[[evaluation-and-benchmarks]] · [[autonomous-ansatz-optimization]] ·
[[multi-agent-research-collective]] · [[unsloth]]
