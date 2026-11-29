---
type: source
name: Lacuna — A Research Map for Machine Learning (Weiss et al., 2026)
date: 2026-11-29
updated: 2026-11-29
tags: [source, lacuna, research-map, knowledge-graph, concept-elements, research-directions, deep-research]
origin: "First-party read of the full arXiv HTML (v1, 24 Jun 2026), abstract/metadata, and the live Lacuna site/API on 2026-11-29; CC BY 4.0. No raw/ document is mirrored."
status: source
---

# Lacuna — A Research Map for Machine Learning (Weiss et al., 2026)

**Canonical record.** *Lacuna: A Research Map for Machine Learning.* Martin
Weiss, Miles Q. Li, Alejandro H. Artiles, Yacine Mkhinini, Chris Pal, Hugo
Larochelle, Nasim Rahaman. arXiv:2606.26246v1 (2026-06-24), cs.DL. CC BY 4.0.
Live map: https://lacuna.tiptreesystems.com. Code for the MCP adapter:
github.com/tiptreesystems/lacuna-research-mcp (MIT).

**One-sentence thesis.** Turn papers and scholarly metadata into a served,
source-linked map of **paper summaries → concept elements → research directions
→ research proposals**, with web, markdown, and MCP interfaces, so humans and
agents can navigate the intermediate structure of research instead of rereading
PDFs.

> ⚑ **Correction (2026-11-29).** The paper frames Lacuna as a map *for machine
> learning*, and an earlier revision of this page read that as “ML/AI-only”.
> That was wrong. Live probes show a substantial **quantum** layer: **318**
> directions match `quantum`; **2,961** papers match `quantum error correction`,
> **1,013** `surface code`, **705** `variational quantum eigensolver`; quantum
> concept elements, directions, and proposals are real. The ML framing describes
> the build corpus/proposal calibration, not the corpus boundary. Measured
> evidence and caveats: [[lacuna-quantum-coverage-2026-11-29]].

## The four generated layers

| Layer | What it is | Paper-v1 scale |
|---|---|---|
| Core-idea paper summary | LLM-generated markdown of the paper's technical ideas; a figure-rich variant merges extracted/selected figures | **733,795 paper pages** |
| Concept element | one- or two-sentence statement of a core idea, method, limitation, or empirical observation; embedded and clustered | **15,259,720** |
| Research direction | ~two-page synthesis of a concept cluster into a recurring problem/method/opportunity; neighboring directions | **27,017** |
| Research proposal | hypothesis sampled from directions with *The Alien Space of Science*; hypotheses for review, not findings | **38,000** |

The MCP README reports the live map at **2.29M papers, 215k+ authors, 28k+
directions, 25k+ proposals, 5.3k+ venues**; the difference from the paper's v1
snapshot is ingestion growth, not a contradiction. Treat counts as moving.

## Build pipeline (what makes it trustworthy)

1. **Catalog harvest & reconciliation** — OpenAlex, OpenReview, DBLP, arXiv,
   venue OA pages; stable paper/author/venue identifiers before any synthesis.
2. **Authorship anchoring** — OpenReview author records are the identity anchor;
   external bibliographies are retained only if they reconcile to OpenReview or
   share a trusted OpenReview co-author. This stops disambiguation errors
   propagating into directions/proposals.
3. **Source acquisition** — blob identity vs blob location, so a dead PDF URL
   does not kill paper identity and new replicas can be attached.
4. **Paper content** — core-idea summaries, figure extraction (RT-DETR),
   summaries with figures.
5. **Concept extraction** — one/two-sentence units with provenance snippets,
   embeddings, paper assignments.
6. **Direction clustering** — HDBSCAN over concept elements; 27k direction pages
   with representative papers and neighbors.
7. **Proposal generation** — Alien Science samples over directions + supporting
   papers.
8. **Serving** — search indexes, relation tables, HTML, `/md` pages, typed
   links, MCP.

**Every generated object keeps links back to the papers, metadata records,
concept elements, and directions that produced it.** The paper's fixed-route
audit (Appendix A) marks each claim as supported by a paper page, a direction
limitation, a proposal hypothesis (correctly treated as proposed, not reported),
or false. This is the strongest provenance pattern in the source.

## Interfaces and applications

- **Search** — reciprocal-rank-fusion over papers/directions/authors/venues/
  institutions/proposals/resources/benchmarks.
- **`/md` pages** — 5–30 KB cleaned markdown for agents, with typed links.
- **`/llms.txt`** and a site-wide schema.
- **MCP** — 18 read-only tools (see [[source-lacuna-research-mcp-2026]]).
- **Problem formulation** — from a seed query to a scoped question,
  observations, and a limitation; fixed theorem-proving run: **85.5 s / 7 tool
  calls / 41.5 KB / $0.171** vs PDF baseline **289.2 s / 27 calls / 167.3 KB /
  $0.695**.
- **Literature QA** — LitSearch R@10 **0.538** vs OpenScholar v3 **0.424**;
  MRR 0.3585 vs 0.3081; Multi-XScience-CS/ML **4.167** vs 3.467; ScholarQA-CS-ML
  rubric **0.694** vs 0.672 (content/evidence gains, structural citation
  coverage slightly lower).
- **Deep Research** — five stages (constraint extraction → seed search + plan →
  parallel lens workers → writer → audit/revise). ReportBench-ML: citation F1
  **0.052** vs GPT-Researcher 0.039; precision 0.339 vs 0.290; **99** expert
  hits vs 72; RACE **7.82** vs 5.24.

## Limitations

- Batch-built, not online-updating; new papers require rerunning stages.
- Built around ML/AI; quantum content is substantial but not curated as a
  quantum database (mixed clusters, imperfect entity resolution, sparse quantum
  benchmarks/resources).
- Cost is shifted to build time (harvesting, figures, summaries, embeddings,
  clustering, indexes).
- No citation graph and no biographies/news.
- Proposal pages are hypotheses for review, not evidence of findings.

## Quantum coverage (measured 2026-11-29)

The live map is not ML-only. Direct probes found **318 quantum directions**
(top: variational optimization on noisy hardware, barren plateaus, quantum
simulation/hardware gap, QEC resource overhead, quantum chemistry,
post-quantum cryptography), **2,961** QEC papers and **1,013** surface-code
papers, quantum-specific concept elements (neural error decoding, leakage
removal, real-time syndrome decoding), and genuinely quantum proposals (VQE
peptide folding, qubit routing, speculative VQE execution, dynamic-circuit
simulation). The paper corpus and proposal coherence model remain ML-calibrated;
entity resolution (authors/venues/institutions), quantum benchmark coverage, and
resource linkage are uneven. See [[lacuna-quantum-coverage-2026-11-29]] for the
full matrix and precision failures.

## Why it matters for Kubona

Lacuna is the **data and interface layer** that makes the Alien Space method
usable: directions, concept elements, source trails, proposals, authors, venues,
benchmarks — including a substantial quantum layer. Kubona's literature
integration is currently a flat arXiv/OpenAlex keyword search with no map,
direction, author, or source-trail objects ([[implementation-gaps]]). The map
pattern also shows how to give Kubona's own claims/experiments a
literature-grounded neighborhood.

## Related

[[lacuna]] · [[research-map-and-directions]] · [[alien-space-of-science]] ·
[[lacuna-quantum-coverage-2026-11-29]] ·
[[source-alien-space-of-science-2026]] · [[source-lacuna-research-mcp-2026]] ·
[[lacuna-alien-space-integration-audit-2026-11-29]]
