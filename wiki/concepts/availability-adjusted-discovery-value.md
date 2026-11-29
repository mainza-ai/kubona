---
type: concept
name: Availability-Adjusted Discovery Value
date: 2026-11-29
updated: 2026-11-29
tags: [evaluation, discovery-value, cognitive-availability, portfolio-diversity, metrics]
sources: [source-alien-space-of-science-2026, source-lacuna-research-map-2026]
status: candidate
---

# Availability-Adjusted Discovery Value

**Definition.** An evaluation axis for AI-generated science that asks not only
“is this idea good?” but “how much **coherent search mass** did it move outside
the current community prior?” An AI scientist that produces better versions of
already-available ideas increases throughput; one that reliably surfaces
coherent, low-availability directions changes what a field explores
([[source-alien-space-of-science-2026]]).

## Why per-idea quality is insufficient

A portfolio can have a strong mean rating and still be worthless as exploration
if every idea is a variation on one attractor. The source paper measures this
directly:

- Claude independent: 56.5 effective distinct ideas out of 300, 96.3%
  near-duplicates.
- Batch prompting improves effective atoms (191.7) but keeps 81.7%
  near-duplicates.
- Alien: 225.2 effective ideas, 51.3% near-duplicates — at equal per-idea human
  quality (4.03 tie).
- During autoresearch, LLM baselines collapse into an interpretability motif
  (2/10→8/10 reports); diversity at ideation time does not survive an
  undirected execution loop.

## A Kubona scorecard

| Axis | Metric (candidate) | Source of truth |
|---|---|---|
| Coherence | expert/LLM judge “plausible research direction” (calibrated, blind) + evidence support | proposal review, map links |
| Availability | learned author–idea compatibility (median top-m), or a map proxy (direction membership/author coverage) | author repertoires / map |
| Novelty | measured distance from prior art (existing Kubona lexical measure; upgrade to concept distance) | retrieved prior art |
| Diversity | Vendi / effective atoms, repeated pair rate, near-duplicate rate, portfolio triple overlap | proposal set |
| Grounding | source-trail completeness: every claim → paper/direction/page | map provenance |
| Tractability | explicit compute/data/hardness critique **before** execution | Kubona budget + feasibility |
| Outcome | measured Δ vs anchor, claimable, cost, human minutes | ledger |

**Availability-adjusted discovery value** = quality × (1 − availability), with
uncertainty and a portfolio-level diversity term — not a single scalar to
optimize blindly. The point is to stop rewarding industrial production of
familiar ideas.

## Kubona's extension: execution availability

Kubona can measure a second availability axis the source paper does not:

- **Cognitive availability** — can the community think of it? (author/idea
  model)
- **Execution availability** — can a lab *run* it? (backend access, error rates,
  budget, calibration, code, sample)

A direction can be cognitively unavailable but execution-available (a new
framing of an existing experiment), or cognitively available but
execution-unavailable (a known idea nobody can afford). Kubona's
classical-anchor + budget + hardware rails make the second axis measurable; this
is a genuine frontier extension, not a copy.

## Evaluation protocol requirements

- Freeze vocabulary/models at a cutoff, score the future, report recovery vs
  chance (temporal validation).
- Blind judging with humans; calibrate LLM judges against expert agreement (the
  source reports 68% judge–expert vs 58% expert–expert).
- Monitor collapse during loops, not just at ideation.
- Record human minutes (Kubona currently leaves them null) and cost per idea.
- Never report a novelty/availability score without its corpus and retrieval
  date.

## Status

`candidate`: the axis is sound and directly supported, but Kubona has not
adopted it as an official gate. Q-74 asks whether it becomes part of the
benchmark/evals contract.

## Related

[[alien-space-of-science]] · [[quantum-alien-space]] ·
[[evaluation-and-benchmarks]] · [[quantum-advantage-realism]] ·
[[source-alien-space-of-science-2026]]
