---
type: concept
name: Research Map and Directions
date: 2026-11-29
updated: 2026-11-29
tags: [lacuna, research-map, directions, provenance, deep-research, navigation]
sources: [source-lacuna-research-map-2026, source-lacuna-research-mcp-2026]
status: adopted
---

# Research Map and Directions

**Definition.** A served, source-linked layer over the literature whose objects
are **paper summaries → concept elements → research directions → research
proposals**, connected by typed links and navigable by humans and agents. The
reference implementation is [[lacuna]]; the pattern is what Kubona adopts, not
its data ([[source-lacuna-research-map-2026]]). The live map is ML-first but has
a substantial quantum layer (**318** directions, 2,961 QEC papers, quantum
concepts/proposals) with uneven precision and entity resolution — see
[[lacuna-quantum-coverage-2026-11-29]].

## The four layers and what each is for

| Layer | Answers | Should never be read as |
|---|---|---|
| Paper summary | What does this paper do? | a replacement for the paper |
| Concept element | Which mechanisms/limitations recur? | a result |
| Research direction | What is the recurring problem/method family, who leads it, what is nearby? | a ranked truth |
| Research proposal | What coherent-but-unavailable direction could be tried? | a finding |

## Interface contract that makes it agent-usable

- **Search first, then detail**: compact search rows carry IDs/URLs; detail
  tools accept either.
- **Bounded context**: compact views, figure caps, pagination, truncation
  markers; `/md` pages of 5–30 KB.
- **Typed links** among papers, authors, directions, proposals, resources,
  benchmarks, venues.
- **Source trails** from every generated object to the papers/sections/figures
  that produced it.
- **Read-only by construction**: no map tool mutates state.

## What the map buys a discovery platform

1. **Problem formulation** instead of keyword search: seed → scoped question +
   observations + limitation (fixed run 85.5 s vs 289.2 s for reading PDFs,
   $0.171 vs $0.695).
2. **Neighborhoods**: neighboring directions and authors reveal what a field
   considers adjacent — essential for availability and for novelty review.
3. **Evidence substrate for deep research**: parallel lens workers over the map
   with citation audits (ReportBench-ML F1 0.052, precision 0.339, 99 expert
   hits, RACE 7.82).
4. **Review augmentation**: give reviewers neighboring papers/directions/author
   context so novelty and significance are judged against the map, not a vibe.
5. **Agent grounding**: MCP tools let coding/research agents follow
   repository → paper → direction → proposal without inventing citations.

## Kubona mapping

Kubona's **research graph** is a *local* ledger graph (session → hypothesis →
plan → job → QEC run → claim → manuscript). The map is a *literature* graph.
They should share a provenance model and cross-link, not merge: a ledger claim
can be attached to map concepts/directions; a direction can cite Kubona runs.

The console has no map surface. Candidate placements: a new **Research Map**
proofs tab, or a map panel inside Results Studio/Preview Gallery. See Q-75.

## Failure modes to design against

- Treating direction membership as peer review.
- Letting a generated summary stand in for the paper without a source link.
- Context flooding: compact direction/hypothesis responses are still ~30 KB
  live (measured), so cache + summarize + paginate.
- Domain drift: broad queries return concept-overlap matches; filter by venue,
  paper concepts, and direction kinds before display.
- Entity ambiguity: authors/venues/institutions from name search are unreliable;
  use paper-derived IDs and external resolution.
- Stale map: the source is batch-built, not live; show retrieval timestamps.

## Related

[[lacuna]] · [[concept-atoms-and-direction-clustering]] ·
[[alien-space-of-science]] · [[availability-adjusted-discovery-value]] ·
[[source-lacuna-research-mcp-2026]]
