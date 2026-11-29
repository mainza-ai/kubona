---
type: concept
name: Concept Atoms and Research-Direction Clustering
date: 2026-11-29
updated: 2026-11-29
tags: [representation, concept-elements, idea-atoms, clustering, research-directions, lacuna]
sources: [source-alien-space-of-science-2026, source-lacuna-research-map-2026]
status: adopted
---

# Concept Atoms and Research-Direction Clustering

**Definition.** A **conceptual unit** is a short, self-contained statement of a
technique, mechanism, objective, architecture, evaluation procedure, limitation,
or empirical observation, understandable without the source paper. Clustering
equivalent units across a corpus yields an **idea atom** (Alien Space) or
**concept element** (Lacuna): a reusable building block with a canonical
description and provenance back to the papers that expressed it
([[source-alien-space-of-science-2026]],
[[source-lacuna-research-map-2026]]).

**Why this granularity.** Keywords are too coarse to encode mechanism; full
papers are too specific to recombine. Atoms sit between them and are the
smallest unit that can be *recombined* while remaining *auditable*.

## The two pipelines agree

| Stage | Alien Space (LLM corpus) | Lacuna (ML map) |
|---|---|---|
| Source | 16,068 peer-reviewed LLM papers (2017–2025) | 733k+ paper pages (OpenAlex/OpenReview/DBLP/arXiv) |
| Unit extraction | LLM distillation of methodological summaries into conceptual units | LLM extraction of 1–2 sentence concept elements from core-idea summaries |
| Clustering | HDBSCAN + LLM canonicalization → **273 atoms** | HDBSCAN → **27k directions** from 15.26M concepts |
| Paper representation | sparse atom set (mean 3.38/paper) | concept elements assigned to papers; directions aggregate them |
| Derived layer | atom combinations → proposals | direction pages, neighbors, proposal pages |

## What makes it trustworthy

- **Every unit keeps provenance** to a paper (and, in Lacuna, to a source
  section/figure/page for generated summaries).
- **Generated direction pages are syntheses of evidence, not free prose**:
  representative papers, concepts, limitations, and neighboring directions are
  linked.
- **Direction membership is not a truth claim**; it is a navigational cluster.

## Kubona mapping

Kubona has **claims** (bitemporal, evidence-bound results) and **lessons**
(Hindsight), but no methodological atom vocabulary and no direction layer. The
missing layer is exactly what would let Kubona:

- compare a new campaign to the literature at the *mechanism* level, not the
  keyword level;
- measure whether a hypothesis combines atoms no community has combined;
- cluster its own ledger claims into directions and find neighboring work;
- give every manuscript/proposal a source trail from atom → paper → page.

**Do not conflate claims with atoms.** A claim is “LER = 0.059 at p=0.003 under
SI1000” (a result); an atom is “interleaved syndrome extraction reduces hook
errors by scheduling X/Z checks concurrently” (a mechanism). Kubona needs both,
and the map must keep the type distinction.

## Open design choices

- Build atoms from quantum literature (arXiv quant-ph/venues) or borrow Lacuna's
  ML atoms for method transfer (Q-71/Q-72).
- Atom granularity and vocabulary size for a quantum corpus (the ML corpus uses
  273; broader fields need ~30k per the paper).
- How to version atoms when new papers create new primitives (online vocabulary
  expansion is out of scope in the source paper).

## Related

[[alien-space-of-science]] · [[research-map-and-directions]] ·
[[quantum-alien-space]] · [[claim-credibility-wavefunctions]] ·
[[source-lacuna-research-map-2026]]
