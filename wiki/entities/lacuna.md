---
type: entity
name: Lacuna (Tiptree Systems)
date: 2026-11-29
updated: 2026-11-29
status: reference
tags: [lacuna, research-map, knowledge-graph, mcp, sidecar, ml]
sources: [source-lacuna-research-map-2026, source-lacuna-research-mcp-2026]
---

# Lacuna (Tiptree Systems)

**What it is.** A served research map of machine learning and AI with a
substantial **quantum computing layer**: papers, concept elements, research
directions, authors, venues, institutions, benchmark results, conference
programs, and generated research proposals — each derived object linked back to
the papers that produced it. Operated by Tiptree Advanced Systems Corporation;
the map is public and the MCP adapter is MIT.

**Interfaces.** Web pages, `/md` agent pages, `/llms.txt`, a public HTTP API, and
a hosted **Streamable-HTTP MCP** at `https://lacuna.tiptreesystems.com/api/mcp`
(no auth, read-only, 18 tools; see [[source-lacuna-research-mcp-2026]]).

**Scale (moving target).** Paper v1 snapshot: 733,795 paper pages, 15.26M
concept elements, 27,017 directions, 38,000 proposals. MCP README (later):
2.29M papers, 215k+ authors, 28k+ directions, 25k+ proposals, 5.3k+ venues.
Cite the retrieval date.

**How it is built.** OpenAlex/OpenReview/DBLP/arXiv reconciliation with
OpenReview-anchored authorship; core-idea summaries; concept extraction;
HDBSCAN direction clustering; Alien Science proposal sampling; serving indexes,
typed links, markdown, MCP. See [[source-lacuna-research-map-2026]].

**Relationship to Kubona.**

- **Integration class:** **sidecar** under
  [[integration-topology-and-licence-discipline]] — reached over HTTP/MCP,
  health-probed, timeout-budgeted, never on the correctness path. Its adapter
  code is MIT and may be vendored as a submodule if ever needed, but the hosted
  map is a service.
- **What it adds:** a literature map and direction/concept/proposal layer that
  Kubona's flat arXiv/OpenAlex search does not have, including **318 quantum
  directions**, 2,961 QEC papers, quantum concept elements, and quantum-relevant
  proposals ([[lacuna-quantum-coverage-2026-11-29]]).
- **What it does not add:** a quantum-calibrated proposal model (coherence is
  ML-calibrated), reliable author/venue/institution identity, a citation graph,
  dense quantum benchmarks, or any guarantee that a proposal is true.
- **Scope boundary:** queries leave the host; Kubona must gate the connector by
  air-gap/opt-in policy and cache public results. Quantum retrieval needs domain
  filtering/reranking; entity resolution must be verified against
  OpenAlex/ORCID/OpenReview.

**Open questions.** Whether to consume Lacuna proposals directly or build a
quantum-specific atom/availability model (Q-71/Q-72), and whether the map
becomes a Kubona surface or stays a retrieval sidecar (Q-75). See
[[lacuna-alien-space-integration-audit-2026-11-29]].

## Related

[[research-map-and-directions]] · [[alien-space-of-science]] ·
[[lacuna-quantum-coverage-2026-11-29]] ·
[[lacuna-alien-space-integration-audit-2026-11-29]] · [[hindsight]]
