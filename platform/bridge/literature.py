"""
Live Scholarly Literature Grounding & Caching Engine.
Integrates directly with arXiv and OpenAlex APIs for genuine scientific paper grounding.
Includes SQLite caching with cryptographic hash indexing and license tag tracking.
"""
from __future__ import annotations

import hashlib
import json
import re
import sqlite3
import urllib.parse
import xml.etree.ElementTree as ET
from pathlib import Path
from typing import Dict, Any, List
import httpx

from kubona.config import state_path
from kubona.safety import is_airgapped as _is_airgapped
from kubona.safety import redact_outbound_text


def _cache_db_path() -> Path:
    return state_path("literature_cache.db")


# Keep module-level attribute for backwards compatibility in tests/callers.
CACHE_DB_PATH = _cache_db_path()
_LAST_LITERATURE_OUTAGES: Dict[str, str] = {}


def get_last_literature_outages() -> Dict[str, str]:
    """Return upstream literature outage errors recorded on the most recent calls (P1.5)."""
    return dict(_LAST_LITERATURE_OUTAGES)


def _init_db():
    db_path = CACHE_DB_PATH
    db_path.parent.mkdir(parents=True, exist_ok=True)
    with sqlite3.connect(db_path) as conn:
        conn.execute(
            """
            CREATE TABLE IF NOT EXISTS literature_cache (
                query_hash TEXT PRIMARY KEY,
                source TEXT NOT NULL,
                query TEXT NOT NULL,
                payload_json TEXT NOT NULL,
                created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
            )
            """
        )
        conn.commit()


def _reconstruct_openalex_abstract(inv_index: Any, max_chars: int = 4000) -> str:
    """Reconstruct plain-text abstract from OpenAlex's inverted index map."""
    if not isinstance(inv_index, dict) or not inv_index:
        return ""
    max_pos = -1
    pairs: List[tuple[int, str]] = []
    for word, positions in inv_index.items():
        if not isinstance(word, str) or not isinstance(positions, list):
            continue
        for pos in positions:
            if isinstance(pos, int) and pos >= 0:
                pairs.append((pos, word))
                if pos > max_pos:
                    max_pos = pos
    if not pairs or max_pos < 0:
        return ""
    tokens = [""] * min(max_pos + 1, 2000)
    for pos, word in pairs:
        if pos < len(tokens):
            tokens[pos] = word
    text = " ".join(t for t in tokens if t).strip()
    if len(text) > max_chars:
        return text[:max_chars].rstrip() + "..."
    return text


def search_arxiv(query: str, max_results: int = 5, offset: int = 0, sort: str = "relevance") -> List[Dict[str, Any]]:
    """
    Queries the official arXiv API (http://export.arxiv.org/api/query)
    and caches results in local SQLite (24h TTL).
    """
    _init_db()
    clean_query = redact_outbound_text(query)
    if not clean_query:
        return []
    offset = max(0, int(offset or 0))
    sort_norm = (sort or "relevance").strip().lower()
    hash_key = f"arxiv:{clean_query}:{max_results}" if (offset == 0 and sort_norm == "relevance") else f"arxiv:{clean_query}:{max_results}:{offset}:{sort_norm}"
    query_hash = hashlib.sha256(hash_key.encode()).hexdigest()

    # Check cache first (24h TTL)
    with sqlite3.connect(CACHE_DB_PATH) as conn:
        cursor = conn.cursor()
        cursor.execute(
            "SELECT payload_json FROM literature_cache WHERE query_hash = ? AND datetime(created_at) >= datetime('now', '-24 hours')",
            (query_hash,),
        )
        row = cursor.fetchone()
        if row:
            hit = json.loads(row[0])
            for r in hit:
                r["cached"] = True
            return hit

    if _is_airgapped():
        return []

    # Live query (URL-encoded via urlencode while keeping httpx.get(url, timeout=) signature)
    arxiv_sort = "submittedDate" if sort_norm == "year" else "relevance"
    arxiv_id = clean_query.strip()
    if re.fullmatch(r"\d{4}\.\d{4,5}(?:v\d+)?", arxiv_id):
        # Direct arXiv identifier lookup is deterministic; avoid full-text
        # search relevance noise when resolving an arXiv DOI.
        params: Dict[str, Any] = {"id_list": arxiv_id, "max_results": max_results}
    else:
        params = {"search_query": f"all:{clean_query}", "max_results": max_results, "sortBy": arxiv_sort}
    if offset > 0:
        params["start"] = offset
    qs = urllib.parse.urlencode(params)
    url = f"https://export.arxiv.org/api/query?{qs}"
    results = []
    try:
        resp = httpx.get(url, timeout=5.0)
        if resp.status_code == 200:
            _LAST_LITERATURE_OUTAGES.pop("arxiv", None)
            root = ET.fromstring(resp.text)
            # Atom XML namespace
            ns = {"atom": "http://www.w3.org/2005/Atom"}
            for entry in root.findall("atom:entry", ns):
                title_elem = entry.find("atom:title", ns)
                summary_elem = entry.find("atom:summary", ns)
                id_elem = entry.find("atom:id", ns)
                authors = [a.find("atom:name", ns).text for a in entry.findall("atom:author", ns) if a.find("atom:name", ns) is not None]

                title = title_elem.text.strip().replace("\n", " ") if title_elem is not None and title_elem.text else "Untitled"
                summary = summary_elem.text.strip().replace("\n", " ") if summary_elem is not None and summary_elem.text else ""
                paper_id = id_elem.text.strip() if id_elem is not None and id_elem.text else ""
                pub_elem = entry.find("atom:published", ns)
                year = 0
                if pub_elem is not None and pub_elem.text and len(pub_elem.text) >= 4:
                    try:
                        year = int(pub_elem.text[:4])
                    except ValueError:
                        year = 0

                results.append({
                    "id": paper_id,
                    "title": title,
                    "abstract": summary[:4000] + "..." if len(summary) > 4000 else summary,
                    "authors": authors,
                    "source": "arXiv",
                    "license": "arXiv.org perpetual non-exclusive license",
                    # fetched_live means ONLY this: these bytes arrived
                    # from the named source in this call — not from cache,
                    # not synthesized. It says nothing about the paper's
                    # claims (renamed from provenance_verified, which
                    # invited exactly that misreading).
                    "fetched_live": True,
                    "year": year,
                    # arXiv exposes no citation counts: 0 means "no data",
                    # never an invented count.
                    "cited_by_count": 0,
                    "cached": False,
                })
        else:
            _LAST_LITERATURE_OUTAGES["arxiv"] = f"HTTP {resp.status_code}: upstream arXiv query failed"
            results = []
    except Exception as exc:
        # Offline: return nothing, but record the upstream outage so callers can
        # distinguish "upstream unreachable" from "0 matching papers" (P1.5).
        _LAST_LITERATURE_OUTAGES["arxiv"] = f"{type(exc).__name__}: {exc}"
        results = []


    # Cache successes only: caching an outage's empty result would
    # launder "no data" into a sticky cached answer. Genuine empties
    # re-fetch next time (correct over efficient).
    _store_cache(query_hash, "arxiv", clean_query, results)

    return results


def _openalex_work_record(work: Dict[str, Any]) -> Dict[str, Any]:
    title = work.get("display_name") or work.get("title") or "Untitled"
    doi = work.get("doi") or work.get("id", "")
    authorships = work.get("authorships", [])
    authors = [a.get("author", {}).get("display_name", "") for a in authorships if a.get("author")]
    oa_status = work.get("open_access", {}).get("oa_status", "unknown")
    reconstructed = _reconstruct_openalex_abstract(work.get("abstract_inverted_index"))
    abstract_text = reconstructed or f"OpenAlex record cited {work.get('cited_by_count', 0)} times."
    return {
        "id": doi,
        "title": title,
        "abstract": abstract_text,
        "authors": authors[:8],
        "source": "OpenAlex",
        "license": f"Open Access ({oa_status})" if oa_status != "closed" else "Proprietary",
        # fetched_live: bytes arrived live from OpenAlex here —
        # not cache, not synthesis; nothing about the claims.
        "fetched_live": True,
        "year": work.get("publication_year", 0) or 0,
        "cited_by_count": work.get("cited_by_count", 0) or 0,
        "cached": False,
    }


def search_openalex(query: str, max_results: int = 5, offset: int = 0, sort: str = "relevance") -> List[Dict[str, Any]]:
    """
    Queries the official OpenAlex API (https://api.openalex.org/works)
    and caches results in local SQLite (24h TTL).
    """
    _init_db()
    clean_query = redact_outbound_text(query)
    if not clean_query:
        return []
    offset = max(0, int(offset or 0))
    sort_norm = (sort or "relevance").strip().lower()
    hash_key = f"openalex:{clean_query}:{max_results}" if (offset == 0 and sort_norm == "relevance") else f"openalex:{clean_query}:{max_results}:{offset}:{sort_norm}"
    query_hash = hashlib.sha256(hash_key.encode()).hexdigest()

    with sqlite3.connect(CACHE_DB_PATH) as conn:
        cursor = conn.cursor()
        cursor.execute(
            "SELECT payload_json FROM literature_cache WHERE query_hash = ? AND datetime(created_at) >= datetime('now', '-24 hours')",
            (query_hash,),
        )
        row = cursor.fetchone()
        if row:
            hit = json.loads(row[0])
            for r in hit:
                r["cached"] = True
            return hit

    if _is_airgapped():
        return []

    # DOI-first direct lookup: OpenAlex indexes arXiv/DataCite DOIs (e.g.
    # 10.48550/arXiv.*) that generic search relevance can bury or miss.
    doi_query = clean_query.strip()
    for prefix in ("https://doi.org/", "http://doi.org/", "https://dx.doi.org/", "http://dx.doi.org/", "doi:", "doi "):
        if doi_query.lower().startswith(prefix):
            doi_query = doi_query[len(prefix):].strip()
            break
    is_doi = bool(re.match(r"^10\.\d{4,9}/[-._;()/:A-Za-z0-9]+$", doi_query))
    if is_doi:
        url = "https://api.openalex.org/works/https://doi.org/" + urllib.parse.quote(doi_query, safe="/")
    else:
        params: Dict[str, Any] = {"search": clean_query, "per-page": max_results}
        if offset > 0 and max_results > 0:
            params["page"] = (offset // max_results) + 1
        if sort_norm == "citations":
            params["sort"] = "cited_by_count:desc"
        elif sort_norm == "year":
            params["sort"] = "publication_year:desc"
        qs = urllib.parse.urlencode(params)
        url = f"https://api.openalex.org/works?{qs}"
    results = []
    try:
        resp = httpx.get(url, timeout=5.0)
        if resp.status_code == 200:
            _LAST_LITERATURE_OUTAGES.pop("openalex", None)
            data = resp.json()
            works = [data] if is_doi else data.get("results", [])
            for work in works:
                if isinstance(work, dict):
                    results.append(_openalex_work_record(work))
        elif is_doi and resp.status_code == 404:
            _LAST_LITERATURE_OUTAGES.pop("openalex", None)
            results = []
        else:
            _LAST_LITERATURE_OUTAGES["openalex"] = f"HTTP {resp.status_code}: upstream OpenAlex query failed"
            results = []
    except Exception as exc:
        # Offline: return nothing, but record the upstream outage (P1.5).
        _LAST_LITERATURE_OUTAGES["openalex"] = f"{type(exc).__name__}: {exc}"
        results = []


    _store_cache(query_hash, "openalex", clean_query, results)

    return results


def to_records(raw_results):
    """Map raw search dicts to wire-ready record dicts (pure, no grpc).

    Centralizes the year/citation passthrough so the bridge handler stays
    thin — and so the no-placeholder rule is unit-testable without the
    protobuf runtime: year/cited default to 0 (no data), never invented.
    """
    records = []
    for r in raw_results or []:
        authors = r.get("authors", [])
        if isinstance(authors, str):
            authors_str = authors or "Unknown"
        else:
            authors_str = ", ".join(authors) if authors else "Unknown"
        records.append({
            "id": r.get("id", ""),
            "title": r.get("title", ""),
            "authors": authors_str,
            "abstract": r.get("abstract", ""),
            # B-11: keep the canonical URL. The old code wrote the bare id
            # (DOI or arXiv id) here, so a DOI record lost https://doi.org/...
            "url": r.get("url") or r.get("id", ""),
            "year": int(r.get("year", 0) or 0),
            "cited_by_count": int(r.get("cited_by_count", 0) or 0),
            "cached": bool(r.get("cached", False)),
        })
    return records


# B-11: cache rows are pruned on write so the file cannot grow forever.
CACHE_TTL_DAYS = 30
CACHE_MAX_ROWS = 5000


def _store_cache(query_hash: str, source: str, query: str, results: List[Dict[str, Any]]) -> None:
    """Persist one successful search and prune dead rows (never on outage)."""
    if not results:
        return
    with sqlite3.connect(CACHE_DB_PATH) as conn:
        conn.execute(
            "INSERT OR REPLACE INTO literature_cache (query_hash, source, query, payload_json, created_at) VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP)",
            (query_hash, source, query, json.dumps(results)),
        )
        conn.execute(
            "DELETE FROM literature_cache WHERE datetime(created_at) < datetime('now', ?)",
            (f"-{CACHE_TTL_DAYS} days",),
        )
        conn.execute(
            "DELETE FROM literature_cache WHERE query_hash NOT IN ("
            " SELECT query_hash FROM literature_cache ORDER BY created_at DESC LIMIT ?)",
            (CACHE_MAX_ROWS,),
        )
        conn.commit()


_JATS_TAG_RE = None


def strip_jats(text: Any) -> str:
    """Turn JATS/HTML-tagged Crossref abstracts into plain text."""
    global _JATS_TAG_RE
    if not text:
        return ""
    if _JATS_TAG_RE is None:
        import re as _re

        _JATS_TAG_RE = _re.compile(r"<[^>]+>")
    plain = _JATS_TAG_RE.sub(" ", str(text))
    for entity, char in (("&amp;", "&"), ("&lt;", "<"), ("&gt;", ">"), ("&quot;", '"'), ("&#x2010;", "-")):
        plain = plain.replace(entity, char)
    return " ".join(plain.split())[:4000]


def merge_rank(
    results: List[Dict[str, Any]],
    *,
    year_min: int = 0,
    year_max: int = 0,
    sort: str = "relevance",
    offset: int = 0,
    limit: int = 5,
) -> List[Dict[str, Any]]:
    """Deduplicate, filter by year, rank, then page the merged source list."""
    seen = set()
    out: List[Dict[str, Any]] = []
    for r in results or []:
        key = str(r.get("id") or "").strip().lower() or str(r.get("title") or "").strip().lower()
        if not key or key in seen:
            continue
        seen.add(key)
        year = int(r.get("year") or 0)
        if year_min and (year == 0 or year < year_min):
            continue
        if year_max and (year == 0 or year > year_max):
            continue
        out.append(r)
    s = (sort or "relevance").strip().lower()
    if s == "year":
        out.sort(key=lambda r: int(r.get("year") or 0), reverse=True)
    elif s == "citations":
        out.sort(key=lambda r: int(r.get("cited_by_count") or 0), reverse=True)
    start = max(0, int(offset or 0))
    return out[start:start + max(0, int(limit or 0))]
