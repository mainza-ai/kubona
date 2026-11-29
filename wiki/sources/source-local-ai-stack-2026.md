---
type: source
name: Local AI/ML stack 2026 — inference, embeddings, fine-tuning, RLVR (web research + host probe)
date: 2026-11-29
updated: 2026-11-29
tags: [source, local-ai, ml, inference, embeddings, fine-tuning, rlvr, self-reliance]
origin: "Web research 2026-11-29 (engine comparisons, QLoRA/fine-tuning guides, embedding benchmarks, RLVR papers) plus a direct probe of the audit host (Apple M3 Max, 128 GB; Ollama models; MLX) and the Kubona LLM settings API. No raw/ document; primary URLs below."
status: source
---

# Local AI/ML stack 2026 — inference, embeddings, fine-tuning, RLVR

Evidence pass for [[kubona-ml-self-reliance-audit-2026-11-29]]. It records what a
self-reliant Kubona can run locally in 2026, what it costs, and which claims
are measured vs vendor/practitioner guidance.

## 1. Inference engines (local)

| Engine | Formats / hardware | Strengths | Limits | Licence |
|---|---|---|---|---|
| **llama.cpp** (`llama-server`) | GGUF, CPU + Metal/CUDA/Vulkan/ROCm; partial GPU offload | broadest hardware, quantization Q2–Q8/IQ, OpenAI-compatible server | no built-in fine-tuning; manual model management | MIT |
| **Ollama** | GGUF (llama.cpp) + MLX preview on Apple silicon; OpenAI + native APIs | one-command model library, simple local server | not a multi-user serving engine; context defaults can truncate | MIT |
| **MLX / mlx-lm** | Apple silicon, MLX safetensors; unified memory | native Apple performance; **inference + QLoRA fine-tuning**; server | Apple-only; separate model format | MIT |
| **vLLM** | HF/safetensors, NVIDIA/AMD GPUs | high-throughput multi-user serving, continuous batching | GPU server class; not a laptop default | Apache-2.0 |
| **LM Studio** | GGUF + MLX | GUI/benchmark controls | closed source | proprietary (free use) |

Practical tiering from the 2026 sources: 16–32 GB unified/VRAM → 7–8B;
24–32 GB VRAM / 48 GB unified → 30B class; 96–128 GB unified → 100B+.
Context length and chat template are the two silent failure modes; partial
offload is slow.

## 2. Embeddings (local)

Measured BEIR SciFact/NFCorpus dense retrieval (2026 benchmark; one A6000,
English-only, no significance test — treat close scores as ties):

| Model | Params | Dim | SciFact nDCG@10 | Peak VRAM | Licence |
|---|---:|---:|---:|---:|---|
| Qwen3-Embedding-8B | 7.57B | 4,096 | **0.7953** | 16.6 GiB | Apache-2.0 |
| EmbeddingGemma-300M | 300M | 768 | 0.7861 | 0.96 GiB | Gemma terms |
| nomic-embed-text-v1.5 | 137M | 768→64 | 0.7156 | 0.47 GiB | Apache-2.0 |
| Qwen3-Embedding-0.6B | 596M | 1,024 | 0.7011 | 2.49 GiB | Apache-2.0 |
| multilingual-e5-large | 560M | 1,024 | 0.6852 | 1.29 GiB | MIT |
| all-MiniLM-L6-v2 | 22.7M | 384 | 0.6529 | 0.24 GiB | Apache-2.0 |
| BGE-M3 | 568M | 1,024 | 0.6510 | 1.30 GiB | MIT |
| BM25 baseline | — | — | 0.6402 | — | — |

Rules that matter more than the leaderboard: query/document **prefixes** are
required by Nomic/Qwen/EmbeddingGemma; context limits silently truncate; a model
switch forces a full re-index; MRL lets Nomic truncate 768→256 with modest loss.
`nomic-embed-text` is the CPU default; Qwen3-0.6B is the GPU default;
BGE-M3 for multilingual/hybrid.

## 3. Fine-tuning (local)

- **LoRA/QLoRA adapters**, not full fine-tunes. QLoRA (4-bit base + higher-precision
  adapters) put a 65B fine-tune on one 48 GB GPU at 16-bit quality; 1–4B models
  fit 12–16 GB; 7B fits a 16 GB GPU at short sequence lengths.
- **Data size:** a few hundred high-quality examples for style/format; a few
  thousand for classification/extraction; below ~100, prompting usually wins.
- **Eval first:** build a held-out set before training; compare base+prompt vs
  adapter on the same prompts; include regression checks; report per-class.
- **Templates:** train and serve through the same chat template (mismatch is the
  most common failure).
- **Adapters are base-bound:** version adapter + base revision + dataset hash +
  hyperparameters together; merge into a 16-bit copy (never 4-bit) before
  quantizing for serving.
- **Licences:** base model and dataset licences both bind derivatives; Apache/MIT
  preferred, Gemma terms and share-alike datasets need review.

## 4. RLVR (verifiable rewards)

- RLVR works on **small models** (0.5–1.7B) with verifiable rewards, but reward
  design is first-order: process rewards beat outcome-only on math (+~10 pts in
  one study); mixed complexity beats easy-only in low-data regimes (up to 5×
  sample efficiency); sparse exact-match is the wrong default for small search
  agents.
- **Collapse/reward hacking** is real: intrinsic rewards rise then fall; large
  datasets can collapse while majority-vote reward rises; static-analysis-only
  code rewards shorten outputs without improving correctness.
- Reliable recipes use **verifier-grounded rewards + structured scaffolding**,
  small data, held-out generalization, and intermediate checkpoints.
- Self-distillation needs care: privileged-teacher self-distillation leaks
  information; RLSD-style reward-anchored distillation is a safer pattern.

## 5. Host probe (this audit machine)

| Probe | Result |
|---|---|
| Host | Apple **M3 Max**, **128 GB** unified memory; Docker VM 16 CPU / ~10 GB |
| Local servers | Ollama installed (`/usr/local/bin/ollama`), llama.cpp `llama-server`, `mlx_lm.generate`, MLX core importable |
| Ollama models | `qwen3.6:latest` (23 GB), `granite4.1:3b-bf16` (6.8 GB), `llama3.2:3b-instruct-fp16` (6.4 GB), `nomic-embed-text-v2-moe` (957 MB) |
| Embedding probe | `nomic-embed-text-v2-moe` returned **768-dim** vectors for two QEC/VQE texts |
| Chat probe | `granite4.1:3b` answered a surface-code question correctly in **9.2 s** (20 prompt + 30 completion tokens) |
| Python ML deps | **no torch, no scikit-learn** in the system interpreter; MLX available via `/opt/miniconda3`; `uvx` present |
| Kubona settings (audit start) | active provider **NVIDIA cloud**; local providers (ollama, omlx, strata, lmstudio) enabled but no default model; **0/9 roles local**; `cloud_llm_opt_in` true. **R1a update:** oMLX is now the live 9/9 default with a platform-aware matcher; see [[kubona-ml-self-reliance-audit-2026-11-29]] |
| Embeddings in Kubona | optional `KUBONA_EMBEDDING_URL`; default is the lexical-hash 384-dim fallback; no embedding server configured |
| Model hub | GGUF download catalog (Qwen/DeepSeek/Llama) exists; no Kubona-managed serving or training lifecycle |

## 6. What this means for Kubona

1. **Self-reliance is feasible on the current host** — local 3B/23B LLMs, MLX
   fine-tuning, and 768-dim embeddings without cloud egress.
2. **The gap is orchestration, not hardware**: no training/dataset/registry/eval
   lifecycle, no adapter serving, no learned tabular models, lexical embeddings
   by default, and all roles routed to cloud.
3. **Do not start with a big model**: tabular models on 846 jobs and small
   embeddings deliver measurable value before any LoRA; adapters and RLVR come
   after an eval harness exists.
4. **Training must respect the host boundary**: MLX runs on macOS host (not the
   Linux container); the Docker VM has ~10 GB and no GPU. A separate ML worker
   profile (host-native MLX or optional GPU) is the safe architecture.

## Related

[[kubona-ml-self-reliance-audit-2026-11-29]] ·
[[local-ai-self-reliance]] · [[ml-capability-map]] · [[unsloth]] ·
[[karpathy-autoresearch]] · [[memory-management-2026-11-18]] ·
[[evaluation-and-benchmarks]]
