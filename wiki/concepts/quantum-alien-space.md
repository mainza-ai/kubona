---
type: concept
name: Quantum Alien Space (Kubona program)
date: 2026-11-29
updated: 2026-11-29
tags: [program, quantum, ideation, availability, research-map, frontier]
sources: [source-alien-space-of-science-2026, source-lacuna-research-map-2026]
status: candidate
---

# Quantum Alien Space (Kubona program)

**Thesis.** Apply the Alien Space decomposition — coherence vs cognitive
availability — to **quantum science**, using Lacuna as the literature/map
substrate where it is relevant and a Kubona-owned quantum corpus where it is
not. This is the quantum instantiation of [[kubona-alien-sampler]] (the general
in-house sampler built on Kubona's experiments/data); the audit and phases are
in [[lacuna-alien-space-integration-audit-2026-11-29]].

## Why a quantum-specific programme

Lacuna's map covers substantial quantum material (live probes on 2026-11-29:
**318** directions match `quantum`; **2,961** QEC papers / **137** QEC
directions; **705** VQE papers / **12** VQE directions; **1,013** surface-code
papers; quantum concept elements and genuinely quantum proposals). It is **not
ML-only** ([[lacuna-quantum-coverage-2026-11-29]]). But:

- retrieval precision is uneven: broad queries return concept-overlap noise
  (`neutral atoms` → 1,517 ML directions; `surface code` → software bloat);
- the proposal **coherence model is ML-calibrated**, so quantum proposals are
  cross-domain hypotheses, not quantum-calibrated ones;
- author/venue/institution **entity resolution is unreliable** (name search
  mis-resolved Preskill/Boixo/Terhal); availability needs a verified quantum
  author graph;
- quantum **benchmarks/resources are sparse** in the map;
- Kubona's execution rail adds a second axis (can a lab run it?) that no
  existing map measures.

So: **seed from Lacuna's quantum layer (directions, papers, concepts,
proposals), add domain filtering/reranking, and build the quantum atom
vocabulary, availability model, and execution-feasibility layer in-house.**

## Programme shape

1. **Corpus.** Seed from Lacuna's quantum directions/papers/concepts, add arXiv
   quant-ph + venue papers + Kubona's own settled jobs and claims (as grounded,
   non-paper units). Freeze a cutoff for temporal tests; verify authors
   externally.
2. **Atoms.** Extract methodological units (circuits, ansätze, mitigation,
   decoders, schedules, error models, analysis methods); cluster; canonicalize.
   Keep the claim/atom type distinction.
3. **Directions.** Cluster atoms; build direction pages with representative
   papers, limitations, neighbors; cross-link Kubona experiments.
4. **Coherence.** Start with atom co-occurrence statistics from the corpus;
   graduate to a small autoregressive model (the source's 42.8M-parameter
   transformer trained in hours).
5. **Cognitive availability.** Author repertoires from OpenAlex/arXiv author
   graphs; dual encoder with held-out query/complement views; median top-m.
6. **Execution availability.** For each direction, score the fraction of
   required experiment kinds/backends/budgets a lab can actually run, using
   Kubona's provider/price/capability schema.
7. **Sampler.** Rank atom sets by coherence + unavailability +
   execution-feasibility (with a tractability critique), decode into proposals,
   attach source trails, and link to a plan/experiment spec.
8. **Loop integration.** Feed proposals into Kubona's hypothesis/tournament
   rail with diversity pressure and a collapse monitor; never let the sampler
   bypass the measured-claim/ledger rules.
9. **Evaluation.** Availability-adjusted discovery value, temporal validation,
   blind judging, portfolio diversity, human minutes, and cost.

## What would make this frontier-grade

- **Execution-aware availability** — a measurable axis no current map has.
- **Ledger-grounded atoms** — Kubona's own settled experiments become evidence
  units, not just papers.
- **Source-trailed proposals** — every proposal maps to atoms → papers →
  directions → (optionally) Kubona runs; no dead citations.
- **Honest negative results** — atoms from refuted directions are first-class,
  so the map does not only point at fashionable regions.
- **Dual-use screening** — low availability is not a quality signal; run the
  existing risk classifier plus a direction-level ethics screen.

## Scope and risks

- Corpus building is expensive; start with a bounded quantum subfield (QEC or
  VQE) and one venue set, seeded by Lacuna's quantum layer.
- Author disambiguation is the hardest data problem; Lacuna name search is not
  sufficient (mis-resolved probes), so resolve from paper author lists against
  OpenAlex/ORCID/OpenReview.
- Availability is a lower bound from publications; never present it as truth.
- The proposal decoder can hallucinate and its coherence model is ML-calibrated;
  proposals remain cross-domain hypotheses requiring quantum review.
- Do not fork Lacuna's code without a licence/attribution decision; the MCP is
  MIT, the paper is CC BY 4.0, the hosted service has terms.

## Status

`candidate`: the programme is recommended by
[[lacuna-alien-space-integration-audit-2026-11-29]] but not adopted. Q-71,
Q-72, Q-73, Q-77, Q-80, Q-81 gate it; the MVP starts as L3a in parallel with the
Lacuna connector (Track B), not after the map is complete.

## Related

[[alien-space-of-science]] · [[kubona-alien-sampler]] ·
[[lacuna-quantum-coverage-2026-11-29]] ·
[[concept-atoms-and-direction-clustering]] ·
[[availability-adjusted-discovery-value]] · [[research-map-and-directions]] ·
[[lacuna]]
