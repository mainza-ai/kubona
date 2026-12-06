"""
Live Scholarly Literature Grounding & Caching Engine.
Integrates directly with arXiv and OpenAlex APIs for genuine scientific paper grounding.
Includes SQLite caching with cryptographic hash indexing and license tag tracking.
"""
from __future__ import annotations

import hashlib
import json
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


def search_arxiv(query: str, max_results: int = 5) -> List[Dict[str, Any]]:
    """
    Queries the official arXiv API (http://export.arxiv.org/api/query)
    and caches results in local SQLite.
    """
    _init_db()
    clean_query = redact_outbound_text(query)
    if not clean_query:
        return []
    query_hash = hashlib.sha256(f"arxiv:{clean_query}:{max_results}".encode()).hexdigest()

    # Check cache first
    with sqlite3.connect(CACHE_DB_PATH) as conn:
        cursor = conn.cursor()
        cursor.execute("SELECT payload_json FROM literature_cache WHERE query_hash = ?", (query_hash,))
        row = cursor.fetchone()
        if row:
            hit = json.loads(row[0])
            for r in hit:
                r["cached"] = True
            return hit

    if _is_airgapped():
        return []

    # Live query (URL-encoded via urlencode while keeping httpx.get(url, timeout=) signature)
    qs = urllib.parse.urlencode({"search_query": f"all:{clean_query}", "max_results": max_results, "sortBy": "relevance"})
    url = f"https://export.arxiv.org/api/query?{qs}"
    results = []
    try:
        resp = httpx.get(url, timeout=5.0)
        if resp.status_code == 200:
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
                    "abstract": summary[:300] + "..." if len(summary) > 300 else summary,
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
    except Exception as exc:
        # Offline: return nothing, but record the upstream outage so callers can
        # distinguish "upstream unreachable" from "0 matching papers" (P1.5).
        _LAST_LITERATURE_OUTAGES["arxiv"] = f"{type(exc).__name__}: {exc}"
        results = []
    else:
        _LAST_LITERATURE_OUTAGES.pop("arxiv", None)


    # Cache successes only: caching an outage's empty result would
    # launder "no data" into a sticky cached answer. Genuine empties
    # re-fetch next time (correct over efficient).
    if results:
        with sqlite3.connect(CACHE_DB_PATH) as conn:
            conn.execute(
                "INSERT OR REPLACE INTO literature_cache (query_hash, source, query, payload_json) VALUES (?, ?, ?, ?)",
                (query_hash, "arxiv", clean_query, json.dumps(results)),
            )
            conn.commit()

    return results


def search_openalex(query: str, max_results: int = 5) -> List[Dict[str, Any]]:
    """
    Queries the official OpenAlex API (https://api.openalex.org/works)
    and caches results in local SQLite.
    """
    _init_db()
    clean_query = redact_outbound_text(query)
    if not clean_query:
        return []
    query_hash = hashlib.sha256(f"openalex:{clean_query}:{max_results}".encode()).hexdigest()

    with sqlite3.connect(CACHE_DB_PATH) as conn:
        cursor = conn.cursor()
        cursor.execute("SELECT payload_json FROM literature_cache WHERE query_hash = ?", (query_hash,))
        row = cursor.fetchone()
        if row:
            hit = json.loads(row[0])
            for r in hit:
                r["cached"] = True
            return hit

    if _is_airgapped():
        return []

    qs = urllib.parse.urlencode({"search": clean_query, "per-page": max_results})
    url = f"https://api.openalex.org/works?{qs}"
    results = []
    try:
        resp = httpx.get(url, timeout=5.0)
        if resp.status_code == 200:
            data = resp.json()
            for work in data.get("results", []):
                title = work.get("display_name", "Untitled")
                doi = work.get("doi", work.get("id", ""))
                authorships = work.get("authorships", [])
                authors = [a.get("author", {}).get("display_name", "") for a in authorships if a.get("author")]
                oa_status = work.get("open_access", {}).get("oa_status", "unknown")

                results.append({
                    "id": doi,
                    "title": title,
                    "abstract": f"OpenAlex record cited {work.get('cited_by_count', 0)} times.",
                    "authors": authors[:5],
                    "source": "OpenAlex",
                    "license": f"Open Access ({oa_status})" if oa_status != "closed" else "Proprietary",
                    # fetched_live: bytes arrived live from OpenAlex here —
                    # not cache, not synthesis; nothing about the claims.
                    "fetched_live": True,
                    "year": work.get("publication_year", 0) or 0,
                    "cited_by_count": work.get("cited_by_count", 0) or 0,
                    "cached": False,
                })
    except Exception as exc:
        # Offline: return nothing, but record the upstream outage (P1.5).
        _LAST_LITERATURE_OUTAGES["openalex"] = f"{type(exc).__name__}: {exc}"
        results = []
    else:
        _LAST_LITERATURE_OUTAGES.pop("openalex", None)


    if results:
        with sqlite3.connect(CACHE_DB_PATH) as conn:
            conn.execute(
                "INSERT OR REPLACE INTO literature_cache (query_hash, source, query, payload_json) VALUES (?, ?, ?, ?)",
                (query_hash, "openalex", clean_query, json.dumps(results)),
            )
            conn.commit()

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
            "url": r.get("id", ""),
            "year": int(r.get("year", 0) or 0),
            "cited_by_count": int(r.get("cited_by_count", 0) or 0),
            "cached": bool(r.get("cached", False)),
        })
    return records
