---
type: source
name: The Alien Space of Science (Artiles et al., NeurIPS 2026)
date: 2026-11-29
updated: 2026-11-29
tags: [source, ideation, cognitive-availability, coherence, research-directions, evaluation, neurips]
origin: "First-party read of the full arXiv HTML (v3, 21 Oct 2026) and abstract/metadata on 2026-11-29; CC BY 4.0. No raw/ document is mirrored (public arXiv source; canonical URL and SHA-free version pinned below). Code: github.com/alejandrohdez00/alien-space-of-science."
status: source
---

# The Alien Space of Science (Artiles et al., NeurIPS 2026)

**Canonical record.** *The Alien Space of Science: Sampling Coherent but
Cognitively Unavailable Research Directions.* Alejandro H. Artiles, Martin
Weiss, Levin Brinkmann, Iyad Rahwan, Bernhard Schölkopf, Christopher Pal,
Hugo Larochelle, Anirudh Goyal, Nasim Rahaman. NeurIPS 2026 Main Track.
arXiv:2603.01092v3 (submitted 2026-03-01; v3 2026-10-21). CC BY 4.0.
HTML read end-to-end (1488 lines) including appendices A–F.

**One-sentence thesis.** Scientific discovery is constrained not only by what
is true but by what is *cognitively available* to existing research
communities; AI ideation should search for directions that are **coherent**
under the literature but **unavailable** to the current community prior.

## The construct

- **Coherence** — whether a combination of concepts could plausibly support a
  research contribution.
- **Availability** — whether existing researchers/communities are positioned
  (by their realized output) to propose it. Availability is **relational**
  (“available to someone”) and **community-relative**, not an absolute novelty
  score.
- **Alien space** — the high-coherence, low-availability region. Ideas there
  are plausible and non-obvious, not speculative.
- LLMs inherit the community prior: prompted for novelty they recombine
  high-density literature regions. The paper's motivating failure mode is
  “coherent but available” ideation.

## Method (three stages)

1. **Idea atoms.** Compress 16,068 peer-reviewed LLM papers (NeurIPS, ICLR,
   ICML, major NLP venues, 2017–2025) into methodological summaries; extract
   short self-contained **conceptual units**; embed and cluster them with
   HDBSCAN; summarize each cluster into a canonical **idea atom**. Result:
   **273 atoms** and a sparse paper→atom matrix (mean 3.38 atoms/paper; 39,791
   training authors).
2. **Coherence model.** A 42.8M-parameter autoregressive Transformer over atom
   tokens, trained on random serializations of each paper's atom set; score is
   length-normalized log-likelihood \(C(S)=\frac{1}{|S|}\sum_t \log p_\theta(a_t\mid a_{<t})\).
3. **Availability model.** A dual encoder over author repertoires. For each
   author, split their atom union into a query subset \(Q_i\) and complement
   \(R_i\setminus Q_i\); train with symmetric InfoNCE so disjoint views of the
   same author attract and other authors repel. At inference,
   \(A(S)=\mathrm{median}_{i\in Top_m(S)}\psi(R_i)^\top\phi(S)\); unavailability
   \(U=-A\). The **median over top-m** (not top-1) prevents one generalist from
   marking a direction available.
4. **Sampling.** Rank candidate atom sets by
   \(F_\beta(S)=(1-\beta)z_C(S)+\beta z_U(S)\), with within-pool z-scores.
   \(\beta=0\) chooses paper-like combinations; \(\beta=1\) chooses the least
   available (often implausible). The intended regime is intermediate;
   experiments use \(\beta=0.7\) for the 300-idea portfolio, and the temporal
   study sweeps \(\beta\) to show the trade-off. A decoder LLM turns selected
   atoms into readable proposals.

## Evidence (numbers to preserve)

- Candidate space: \(\binom{273}{3}=3{,}353{,}896\) triples; all ranked in
  **<15 minutes without an LLM call**; the 300 selected ideas are decoded once.
- Temporal validation (all components built on pre-2025 data): selecting
  **0.875%** of the space recovers **762/2,424** 2025 targets = **35.9× chance**
  (coherence only, \(\beta=0\)); at \(\beta=0.4\), **453 targets (21.4×)** with
  **40 strictly novel (3.24× chance)**; at \(\beta=0.6\), 51.6% of hits are
  strictly novel though fewer in absolute terms.
- Portfolio (300 ideas): **225.2 effective distinct ideas (Vendi)** vs Claude
  batch 197.9 / independent 56.5; **106 repeated pairs** vs 244/614;
  **51.3% near-duplicates** vs 81.7%/96.3%. Alien–LLM triple overlap
  **0–0.20%**.
- Quality: human overall **4.03** (tie with Claude), highest feasibility 3.90
  and novelty 3.90; blind coherent-originality tournament wins **55.6%**, rising
  to **72.2%** after keeping the top half; downstream autoresearch reports rank
  percentile **0.633** (best), contributing 3 of the top 5.
- Judge calibration: GPT-5.5 judge agreed with individual experts **68%**
  (95% CI 54–80%) vs expert–expert agreement **58%**; matched the expert
  majority on 8/10 pairs.
- **Collapse mode:** during the autoresearch loop, Claude's reports drifted from
  2/10 to 8/10 interpretability-centered, Gemini 4/10→5/10, Alien stayed 0/10.
  Iterative refinement pulls ideas toward a familiar attractor.
- Combined diversity–quality composite: Alien ranks first under all three
  quality measures and Pareto-dominates every LLM baseline.

## Limitations and ethics (load-bearing)

- Only recombines concepts already in the corpus; new primitives need online
  vocabulary expansion.
- Availability is a **lower bound** from publications (omits private reading,
  tacit knowledge, unpublished work, failures) and is relative to the corpus
  community.
- Feasibility is assessed late (after compute in autoresearch); the authors call
  for an explicit **tractability critique** between decoding and ranking.
- The human study is small; most quality evidence is calibrated LLM judging.
- **Dual-use risk:** availability cannot distinguish “unexplored because
  cognitively unavailable” from “avoided for ethical/safety reasons”; expanding
  beyond low-risk literatures needs a dedicated safety analysis and screening.

## Why it matters for Kubona

Kubona already separates *measured claims* from *proposals* and refuses to
assert novelty without a corpus. It does **not** model community availability,
concept atoms, research directions, portfolio diversity, or
availability-adjusted discovery value. This paper supplies the missing
epistemic axis and a reproducible method; the audit that applies it to the
platform is [[lacuna-alien-space-integration-audit-2026-11-29]], and the
in-house instantiation is [[kubona-alien-sampler]].

## Related

[[alien-space-of-science]] · [[concept-atoms-and-direction-clustering]] ·
[[availability-adjusted-discovery-value]] · [[quantum-alien-space]] ·
[[source-lacuna-research-map-2026]] · [[source-lacuna-research-mcp-2026]]
