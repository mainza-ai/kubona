"""Read-only Literature & Lacuna MCP server (L1 — 10 literature:read tools).

Fail-closed by default (Q-70): requires KUBONA_LACUNA_ENABLED=1 and air-gap off.
Every outbound query passes through secret/PII redaction, SQLite TTL caching,
a consecutive-failure circuit breaker, and quantum-domain reranking.
"""

from __future__ import annotations

from kubona.mcp.schemas import (
    LiteratureListResult,
    LiteratureRecordResult,
    LiteratureSearchResult,
)

from typing import Any

from mcp.server.mcpserver import MCPServer

from kubona.literature.lacuna import LacunaCache, LacunaDisabledError, LacunaSidecarClient

mcp = MCPServer(
    "kubona-literature",
    instructions=(
        "Read-only scientific literature & research-map sidecar (Lacuna). "
        "Default-off under sovereign air-gap; never forwards private tenant state."
    ),
)


def _client() -> LacunaSidecarClient:
    return LacunaSidecarClient(cache=LacunaCache())


def _safe_call(fn, *args: Any, **kwargs: Any) -> dict[str, Any]:
    try:
        return fn(*args, **kwargs)
    except LacunaDisabledError as exc:
        return {"ok": False, "code": "lacuna_disabled", "error": str(exc)}
    except Exception as exc:  # noqa: BLE001
        return {"ok": False, "code": "upstream_unavailable", "error": str(exc)}


@mcp.tool()
def literature_search(query: str, search_type: str = "paper", limit: int = 5) -> LiteratureSearchResult:
    """Search scientific papers, directions, or hypotheses in the read-only Lacuna sidecar."""
    return _safe_call(_client().search_lacuna, query, search_type=search_type, limit=limit)


@mcp.tool()
def literature_get_paper(paper_id: str) -> LiteratureRecordResult:
    """Fetch metadata and claims for a scientific paper ID."""
    return _safe_call(_client().get_paper, paper_id)


@mcp.tool()
def literature_get_direction(direction_id: str) -> LiteratureRecordResult:
    """Fetch a research direction node from the Lacuna literature map."""
    return _safe_call(_client().get_direction, direction_id)


@mcp.tool()
def literature_get_direction_papers(direction_id: str, limit: int = 10) -> LiteratureListResult:
    """List key papers belonging to a research direction."""
    return _safe_call(_client().get_direction_papers, direction_id, limit=limit)


@mcp.tool()
def literature_get_hypothesis(hypothesis_id: str) -> LiteratureRecordResult:
    """Inspect a research hypothesis record and its citations."""
    return _safe_call(_client().get_hypothesis, hypothesis_id)


@mcp.tool()
def literature_get_resource(resource_id: str) -> LiteratureRecordResult:
    """Inspect a dataset, benchmark, or code resource in the literature map."""
    return _safe_call(_client().get_resource, resource_id)


@mcp.tool()
def literature_get_author_context(author_id: str) -> LiteratureRecordResult:
    """Retrieve an author's research-direction context."""
    return _safe_call(_client().get_author_context, author_id)


@mcp.tool()
def literature_search_benchmarks(query: str, limit: int = 10) -> LiteratureSearchResult:
    """Search quantitative scientific benchmarks matching a quantum/chemistry query."""
    return _safe_call(_client().search_benchmarks, query, limit=limit)


@mcp.tool()
def literature_get_benchmark_results(benchmark_id: str) -> LiteratureListResult:
    """Fetch quantitative results recorded for a benchmark ID."""
    return _safe_call(_client().get_benchmark_results, benchmark_id)


@mcp.tool()
def literature_get_paper_benchmarks(paper_id: str) -> LiteratureListResult:
    """List benchmarks reported by a given scientific paper."""
    return _safe_call(_client().get_paper_benchmarks, paper_id)
