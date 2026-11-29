---
type: source
name: Lacuna Research MCP — connection, tools, and operating contract (2026-11-29)
date: 2026-11-29
updated: 2026-11-29
tags: [source, lacuna, mcp, integration, read-only, streamable-http]
origin: "First-party read of the GitHub README (main), the live /mcp connect page, the MCP initialize/tools/list responses, and live tool calls on 2026-11-29. Server code is MIT; hosted service is no-auth/read-only under Tiptree's terms."
status: source
---

# Lacuna Research MCP — connection, tools, and operating contract

**What it is.** A thin MCP adapter (MIT, Python 3.11+) over Lacuna's public HTTP
API. Hosted at `https://lacuna.tiptreesystems.com/api/mcp` over **Streamable
HTTP**; also runnable locally with `uvx lacuna-research-mcp` (stdio) or
`--transport streamable-http`. The hosted server needs **no account and no
authentication**, and every tool is **read-only**. It normalizes IDs/URLs,
requests bounded agent-oriented context, retries transient failures, and returns
source-linked JSON.

**Verified live (2026-11-29).** `initialize` returns tools/resources/prompts
capabilities and an instruction block; `tools/list` returns **18 tools** (the
README lists fewer; the live surface adds benchmarks and conference tools):

| Tool | Contract highlights |
|---|---|
| `search_lacuna` | `search_type` paper/cluster/author/venue/institution/hypothesis/resource/all; ranking profiles default/lexical/semantic/bm25; date bounds; `resource_kind`/`provider`; ≤50 results. |
| `get_direction` / `get_direction_papers` | compact/full context; paginated papers (≤100/page) with citation-ready rows. |
| `get_paper` | views context/full/preview/blog/figures/concepts/neighbors/fulltext; figures/resources; paged fulltext. |
| `get_hypothesis` | context (summary/abstract/linked directions) or full version record; proposal bodies in `versions[].markdown`. |
| `get_resource` | code/dataset/model/demo → linked papers with relationship (e.g. `official_code_for`). |
| Author tools | `get_author_context/papers/directions/neighbors`; context is capped (papers ≤100 in full). |
| Venue/institution tools | contextual summaries, authors, per-year activity. |
| `search_benchmarks`, `get_benchmark_results`, `get_paper_benchmarks` | canonical benchmark/dataset aliases, protocol cohorts, verbatim evidence. |
| `search_conference_schedule`, `get_conference_program` | conference editions, hubs, days, talks/posters. |

**Measured response behavior (live probes).** Compact `search_lacuna`
(3 paper results) **0.32 s / 5.3 KB**; compact `get_direction` **0.35 s / 32.6
KB**; compact `get_hypothesis` **0.43 s / 30.4 KB**. The “compact” detail views
are still large enough to matter for MCP context budgets; callers need caching,
summarization, and pagination rather than fire-and-forget injection.

**Environment/ops.** `LACUNA_SITE_URL`, `LACUNA_MCP_TIMEOUT` (30 s),
`LACUNA_MCP_MAX_RETRIES` (2 on 429/502/503/504), optional bearer/client tokens
for private deployments, log level (default WARNING). Self-hosted HTTP binds
`/mcp`, stateless JSON, no session affinity.

**Scope and limits.** ML/AI-first map with a **substantial quantum layer**:
live probes found **318** directions matching `quantum`, **2,961** QEC papers,
**1,013** surface-code papers, quantum-specific concept elements, and genuinely
quantum proposals. But query precision is uneven (some quantum queries return
ML/other-domain directions), author/venue/institution resolution is imperfect,
and quantum benchmarks/resources are sparse. No citation graph, no biographies
or news. Directions/proposals are generated objects: proposals are
**hypotheses**, not findings, and the proposal coherence model is ML-calibrated.
Query text leaves the host; the privacy policy covers visitors and API/MCP
users. Licence: adapter MIT; hosted service subject to Tiptree terms and usage
limits. Evidence: [[lacuna-quantum-coverage-2026-11-29]].

**Why this matters for Kubona.** Kubona's MCP gateway mounts only its own
in-process servers (`platform/kubona/mcp/servers/_mount.py`); it has **no
external MCP federation**. Because the hosted Lacuna MCP is itself a thin
adapter over a public API, the best Kubona integration is an independent
`literature` server over that API (cache, policy, audit, air-gap), with external
MCP federation as a separate generic feature. See
[[lacuna-alien-space-integration-audit-2026-11-29]] §Integration.

## Related

[[lacuna]] · [[source-lacuna-research-map-2026]] ·
[[source-alien-space-of-science-2026]] · [[mcp-and-context-flooding]] ·
[[integration-topology-and-licence-discipline]]
