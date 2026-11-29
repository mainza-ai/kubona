---
type: concept
name: Lacuna quantum coverage — measured evidence (2026-11-29)
date: 2026-11-29
updated: 2026-11-29
tags: [lacuna, quantum, coverage, audit, evidence, retrieval-quality]
sources: [source-lacuna-research-map-2026, source-lacuna-research-mcp-2026]
status: reference
---

# Lacuna quantum coverage — measured evidence (2026-11-29)

> **Why this page exists.** An earlier reading of Lacuna's own framing ("a
> research map for machine learning") assumed it was ML/AI-only. That was
> wrong. This page records the direct probe of its quantum coverage, the
> retrieval-quality caveats, and what Kubona may rely on. Every number below
> came from the live public API/MCP on **2026-11-29**; it is a snapshot, not a
> contract.

## Headline

Lacuna has a **substantial quantum layer**:

- **318 research directions** match `quantum` (top hits: variational
  optimization on noisy hardware, barren plateaus, quantum simulation gaps,
  QEC resource overhead, quantum chemistry, post-quantum cryptography,
  quantum networking, QKD).
- **2,961** papers match `quantum error correction`; **1,013** `surface code`;
  **705** `variational quantum eigensolver`; **1,078** `quantum error
  mitigation`; **1,966** `quantum algorithms`; **1,337** `quantum simulation`;
  **1,738** `photonic quantum computing`; **2,061** `quantum many-body`; **718**
  `quantum advantage`.
- Quantum **concept elements** are specific, not generic: e.g. a surface-code
  paper's concepts include “neural error decoding”, “leakage removal” and
  “real-time syndrome decoding”, each clustered into a named direction.
- Quantum **research proposals** exist and are genuinely quantum, e.g.
  “Prior Strength Versus Prior Error in Quantum Peptide Folding”, “Profiling
  Transpiled Quantum Circuits to Guide LLM Circuit Search”, “Known-Optimum
  Curricula for Online Qubit Routing”, “Speculative Execution for Variational
  Quantum Loops”, “Branch-Tree Simulation of Dynamic Quantum Circuits”.
- Quantum **venues** are indexed (Quantum, PRX Quantum, Quantum Science and
  Technology, PRL, npj QI), and quantum **benchmarks** exist (Quantum Fourier
  Transform, quantum state tomography, quantum autoencoder).

**But** the map is not a curated quantum database: query precision is uneven,
entity resolution is imperfect, quantum benchmarks/resources are sparse, and the
proposal coherence model is ML-calibrated. Kubona must filter, rerank, and
verify before treating any row as evidence.

## Direction coverage by subfield (live counts)

Counts are `total_results` for `search_lacuna(search_type="cluster")`; a query
can match concepts, so they are **upper bounds**, not disjoint taxonomy counts.

| Query | Directions | Representative direction (papers / concepts) |
|---|---:|---|
| quantum | **318** | — |
| quantum error correction | **137** | The Resource Overhead of QEC (63 / 82); Real-Time Decoding (82 / 149) |
| quantum machine learning | **327** | The Classical Simulation Bottleneck in QML (42 / 45) |
| quantum error mitigation | **104** | Quantum Error Correction for Biased Noise (21 / 28) |
| quantum information theory | **62** | Scaling Quantum Information Theory to Infinite Dimensions (36 / 38) |
| quantum simulation | **33** | The Quantum Simulation to Hardware Performance Gap (856 / 966) |
| superconducting qubits | **25** | mixed: superconducting pairing + qubit mapping |
| topological quantum computing | **25** | Parameter Shift Gradients… (shared concepts) |
| photonic quantum computing | **19** | shared variational/decoding directions |
| quantum key distribution | **19** | Detector Side Channels in QKD (18 / 28) |
| quantum computing | **14** | Parameter Shift Gradients (117 / 144); Real-Time Decoding |
| quantum advantage | **14** | Quantum Communication Advantage via Shared Entanglement (21 / 33) |
| quantum many-body | **13** | The Exponential Scaling of Quantum Many-Body Simulations (62 / 63) |
| variational quantum eigensolver | **12** | Variational Optimization on Noisy Hardware (792 / 1101); Barren Plateaus (564 / 860) |
| quantum algorithms | **12** | The QRAM Dependency in Sublinear Quantum Algorithms (148 / 186) |
| quantum LDPC codes | **8** | Translating Classical Codes to QEC (103 / 261) |
| quantum networking | **7** | Fidelity Throughput Tradeoff in Quantum Networks (12 / 27) |
| NISQ | **6** | Designing Shallow Quantum Circuits (503 / 667) |
| quantum chemistry | **5** | Bypassing the Cubic Scaling Bottleneck (346 / 387) |
| magic state distillation | **5** | The Asymptotic Irreversibility of Quantum Entanglement (13 / 24) |
| quantum sensing | **5** | Super-Resolution via Entangled Photon Correlations (15 / 40) |
| barren plateaus | **4** | Barren Plateaus in Variational Quantum Optimization (564 / 860) |
| quantum annealing | **3** | Overcoming Qubit Connectivity Constraints (53 / 72) |
| fault-tolerant quantum computing | **2** | Real-Time Decoding; Resource Overhead |
| quantum benchmarking | **2** | The Shifting Boundary of Quantum Supremacy (13 / 21) |
| quantum compilation | **1** | The Computational Complexity of Quantum Layout Synthesis (29 / 37) |

**Precision failures to design around:** `neutral atoms` returns 1,517
directions dominated by PINNs/neural-architecture search; `surface code`
returns a software-bloat direction; `magic state distillation` returns
actor-critic RL. These are concept-overlap matches, not a quantum taxonomy.
Never equate `total_results` with relevant results.

## Paper coverage (top hits are genuinely quantum)

| Query | Papers | Top hit (year, venue, citations) |
|---|---:|---|
| quantum error correction | 2,961 | *Quantum error correction below the surface code threshold* (2025, Nature, 1,636) |
| surface code | 1,013 | same (2025, Nature, 1,636) |
| variational quantum eigensolver | 705 | *A Non-Orthogonal Variational Quantum Eigensolver* (2019, eScholarship, 187) |
| quantum error mitigation | 1,078 | *Quantum Error Mitigation* (2022, arXiv, 851) |
| quantum algorithms | 1,966 | *Variational Quantum Algorithms* (2020, arXiv, 4,720) |
| quantum simulation | 1,337 | *Faster quantum chemistry simulation on fault-tolerant quantum computers* (2012, 154) |
| quantum chemistry | 431 | *Quantum computational chemistry* (2020, 1,523) |
| barren plateaus | 85 | *Noise-induced barren plateaus* (2021, Nat. Commun., 1,111) |
| quantum LDPC codes | 445 | *Good Quantum LDPC Codes with Linear Time Decoders* (2022, 231) |
| magic state distillation | 2,180 | *Efficiently computable bounds…* (2018, 117) |
| quantum advantage | 718 | *Strong Quantum Computational Advantage…* (2021, PRL, 1,026) |
| quantum key distribution | 5,772 | *Satellite-to-ground QKD* (2017, Nature, 1,793) |
| quantum many-body | 2,061 | *Variational benchmarks for quantum many-body problems* (2024, Science, 162) |
| NISQ | 220 | *The Complexity of NISQ* (2022, 147) |
| quantum benchmarking | 168 | *Benchmarking quantum computers* (2024, 116) |

The paper layer is the strongest part of the quantum coverage. It carries
venues, years, citation counts, identifiers (DOI/arXiv/OpenReview), and source
links; it is suitable for Kubona's literature panel and prior-art checks.

## Quantum concept elements and directions

A live `GET /api/v1/papers/<surface-code-paper>/concepts` returned
quantum-specific units, including:

- “Neural network-based decoders … learn the noise characteristics of specific
  hardware … benchmark or enhance simpler decoders.”
- “Leakage removal mechanisms identify and reset qubits that have drifted into
  higher energy levels…”
- “Real-time syndrome decoding … within microsecond-scale cycle times…”

Each unit carries a cluster title/direction (Neural Error Decoding, Suppressing
Computational Subspace Leakage, Real-Time Decoding for Fault-Tolerant Quantum
Computing), a kind (`mechanism`/`problem`/`limitation`/…), and provenance to the
paper. This is exactly the atom→direction structure Kubona lacks.

Direction contexts also carry **lead authors, related directions, paper lists,
and kind distributions**. Example: *Real-Time Decoding for Fault-Tolerant
Quantum Computing* — 82 papers, 149 concepts, lead authors Massoud Pedram,
Poulami Das, Min-Hsiu Hsieh, Andi Gu, Susanne Yelin; related directions include
Neural Error Decoding, QEC Resource Overhead, Decoding Degenerate QEC Codes,
and the quantum simulation/hardware gap.

## Quantum proposals

`search_lacuna(search_type="hypothesis")` returns genuinely quantum proposals
when the query is quantum-specific; examples with their linked directions:

| Proposal | Linked directions (as returned) |
|---|---|
| Prior Strength Versus Prior Error in Quantum Peptide Folding | structural input sensitivity; barren plateaus |
| Profiling Transpiled Quantum Circuits to Guide LLM Circuit Search | quantum architecture search scalability; iterative code refinement; hardware-aware NAS |
| Known-Optimum Curricula for Online Qubit Routing | offline-to-online transition; verifiable reward dependency; layout synthesis complexity |
| Speculative Execution for Variational Quantum Loops | automated parallelization speedup; parallel programming complexity; hybrid quantum-classical optimization |
| Branch-Tree Simulation of Dynamic Quantum Circuits | hardware-assisted snapshotting; parallel programming complexity; dynamic load balancing; quantum simulation memory wall |

Caveat: the **top-3** for a broad query like “quantum error correction” can be
lexical false positives (grammar correction, price correction). The quantum
proposals sit deeper and require domain filtering/reranking. The proposal
**coherence model** is trained on the ML/AI Alien Space corpus, so a quantum
proposal is a cross-domain hypothesis, not a quantum-calibrated one.

## Venues, authors, institutions, benchmarks, resources

**Venues** are present but keys are opaque and resolution is imperfect:
Quantum (194 papers), PRX Quantum (201), Quantum Science and Technology (396),
PRL (84), npj QI (64) — but “npj Quantum Information” resolved to *Quantum Inf.
Comput.* and “PRX Quantum” to “Prx”. Use the venue URL/key from a paper, not a
name search, for authoritative attribution.

**Authors** are the weakest layer. Name search is unreliable: “John Preskill”
returned *John C.S. Lui*, “Sergio Boixo” returned *Sergio Escalera*, “Barbara
Terhal” returned *Barbara Engelhardt*. The surface-code paper's compact context
returned only one author with an empty ID. **Do not build availability scores
from name search.** Use paper-level author lists, then resolve against
OpenAlex/ORCID/OpenReview for Kubona's own author graph.

**Institutions** are similarly ambiguous: “Google Quantum AI” resolved to
“Google AI via Optimum Infosystems”; “IBM Quantum” had one author. Useful as a
pointer, not as an authority.

**Benchmarks** exist but are sparse: Quantum Fourier Transform, quantum state
tomography, quantum autoencoder — each ~2 papers, 6–8 observations. There is no
`VQE` or `quantum error correction` benchmark record in the live benchmark
search. Treat as a seed, not a benchmark map.

**Resources** are partial: Qiskit/Cirq/Stim/PennyLane appear as small community
repos (16/1/7/7 hits); the canonical `github.com/Qiskit/qiskit` URL 404s as a
resource. Do not infer ecosystem coverage from resource search.

## What Kubona may rely on (and what it must not)

| Layer | Reliance |
|---|---|
| Quantum paper search/context | **Strong** — venue/year/citation/source links; use for prior art and reading lists |
| Concept elements → directions | **Strong** — quantum-specific mechanisms/limitations with provenance; use as atoms/directions seed |
| Quantum directions + related directions | **Strong but mixed** — filter by domain and inspect papers; not a disjoint taxonomy |
| Quantum proposals | **Usable as hypotheses** — domain-filter, label as ML-calibrated cross-domain ideas, never as findings |
| Authors/institutions | **Weak** — resolve externally; do not trust name search |
| Venues | **Usable with URL/key** — not name search |
| Benchmarks | **Sparse** — seed only |
| Resources | **Partial** — do not infer coverage |

## Related

[[lacuna]] · [[research-map-and-directions]] ·
[[concept-atoms-and-direction-clustering]] · [[quantum-alien-space]] ·
[[lacuna-alien-space-integration-audit-2026-11-29]] ·
[[source-lacuna-research-map-2026]] · [[source-lacuna-research-mcp-2026]]
