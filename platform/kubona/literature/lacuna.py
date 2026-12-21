"""Read-only Lacuna MCP sidecar with default-off policy, redaction, TTL cache,
circuit breaker, and quantum-domain reranking (L0/L1, Q-70).

Invariants:
  1. Disabled by default: ``KUBONA_LACUNA_ENABLED`` must be explicitly ``1`` or
     ``true`` AND ``KUBONA_AIR_GAPPED`` must NOT be ``1``/``true``.
  2. Query redaction: strips emails, bearer/API tokens, session/tenant UUIDs,
     and local paths before any query can leave the host.
  3. SQLite TTL cache: caches read-only literature responses locally (default
     24h) so repeated queries and offline replays stay fast and deterministic.
  4. Circuit breaker + bounded retry: opens after 3 consecutive upstream errors
     for 60s so Lacuna outages never stall Kubona missions.
  5. Quantum-domain reranking: boosts quantum computing, QEC, VQE, chemistry,
     and formal-verification relevance so CS/biomed noise does not crowd out
     quantum results.
"""

from __future__ import annotations
from kubona.crypto import hash_sha256_hex


import json
import os
import re
import sqlite3
import time
import urllib.error
import urllib.request
from pathlib import Path
from typing import Any, Callable

from kubona.safety import is_airgapped, redact_outbound_text

DEFAULT_LACUNA_ENDPOINT = "https://lacuna.tiptreesystems.com/api/mcp"
DEFAULT_TTL_SECONDS = 24 * 3600

_QUANTUM_TERMS = (
    "quantum", "qubit", "qec", "ldpc", "bivariate bicycle", "surface code",
    "color code", "stabilizer", "syndrome", "decoder", "bposd", "mwpm",
    "vqe", "qaoa", "ansatz", "givens", "uccsd", "lucj", "hartree", "fci",
    "error mitigation", "zne", "cdr", "virtual distillation", "readout",
    "transpiler", "clifford", "t-gate", "magic state", "hamiltonian",
    "ising", "tfim", "heisenberg", "fermion", "lean4", "formal verification",
)

_NOISE_TERMS = (
    "clinical trial", "tumor", "oncology", "social media", "advertising",
    "ecommerce", "recommender system", "autonomous driving",
)


class LacunaDisabledError(RuntimeError):
    """Raised fail-closed when Lacuna sidecar is disabled or air-gapped."""


def is_lacuna_enabled() -> bool:
    """Default-off policy (Q-70): requires explicit opt-in and air-gap off."""
    if is_airgapped():
        return False
    enabled = (os.environ.get("KUBONA_LACUNA_ENABLED") or "0").strip().lower() in ("1", "true", "yes")
    return enabled


def offline_mode_enabled() -> bool:
    """Explicit opt-in local literature mode (fixture or cache-only)."""
    if (os.environ.get("KUBONA_LACUNA_OFFLINE_CACHE") or "").strip().lower() in ("1", "true", "yes"):
        return True
    fixture = (os.environ.get("KUBONA_LACUNA_FIXTURE") or "").strip()
    return bool(fixture) and Path(fixture).is_file()


def _load_fixture(tool: str, args: dict[str, Any]) -> Any | None:
    fixture = (os.environ.get("KUBONA_LACUNA_FIXTURE") or "").strip()
    if not fixture:
        return None
    try:
        doc = json.loads(Path(fixture).read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return None
    # Supported shapes:
    #   {"tools": {"search_lacuna": {...result...}}}
    #   {"search_lacuna": {...result...}}
    #   {"records": [{"tool": "...", "args_contains": {...}, "result": ...}]}
    tools = doc.get("tools") if isinstance(doc, dict) and isinstance(doc.get("tools"), dict) else doc
    if isinstance(tools, dict) and tool in tools:
        return tools[tool]
    if isinstance(doc, dict) and isinstance(doc.get("records"), list):
        for rec in doc["records"]:
            if not isinstance(rec, dict) or rec.get("tool") != tool:
                continue
            match = rec.get("args_contains") or {}
            if isinstance(match, dict) and all(args.get(k) == v for k, v in match.items()):
                return rec.get("result")
    return None


def redact_query(query: str) -> str:
    """Strip PII, credentials, local paths, and tenant/session IDs from outbound queries."""
    return redact_outbound_text(query, max_len=400)


def quantum_domain_rerank(items: list[dict[str, Any]], query: str = "") -> list[dict[str, Any]]:
    """Score and rerank literature items for quantum-science relevance."""
    q_tokens = {tok for tok in re.findall(r"[a-z0-9]+", (query or "").lower()) if len(tok) >= 3}

    def _score(item: dict[str, Any]) -> tuple[float, float]:
        blob = " ".join(
            str(item.get(k) or "")
            for k in ("title", "name", "statement", "abstract", "summary", "domain", "venue")
        ).lower()
        q_hits = sum(1 for term in _QUANTUM_TERMS if term in blob)
        n_hits = sum(1 for term in _NOISE_TERMS if term in blob)
        query_overlap = sum(1 for tok in q_tokens if tok in blob)
        base = float(item.get("score") or item.get("relevance") or 0.5)
        domain_score = round(base + 0.35 * q_hits + 0.15 * query_overlap - 0.5 * n_hits, 4)
        return (domain_score, base)

    enriched: list[dict[str, Any]] = []
    for raw in items:
        if not isinstance(raw, dict):
            continue
        copy = dict(raw)
        d_score, _ = _score(copy)
        copy["quantum_domain_score"] = d_score
        enriched.append(copy)
    enriched.sort(key=lambda x: x["quantum_domain_score"], reverse=True)
    return enriched


class CircuitBreaker:
    """Simple consecutive-failure circuit breaker for upstream Lacuna calls."""

    def __init__(self, *, threshold: int = 3, reset_seconds: float = 60.0) -> None:
        self.threshold = max(1, int(threshold))
        self.reset_seconds = float(reset_seconds)
        self.failures = 0
        self.opened_at: float | None = None

    def allow(self) -> bool:
        if self.opened_at is None:
            return True
        if (time.monotonic() - self.opened_at) >= self.reset_seconds:
            self.opened_at = None
            self.failures = 0
            return True
        return False

    def record_success(self) -> None:
        self.failures = 0
        self.opened_at = None

    def record_failure(self) -> None:
        self.failures += 1
        if self.failures >= self.threshold:
            self.opened_at = time.monotonic()


class LacunaCache:
    """SQLite TTL cache for read-only Lacuna literature responses."""

    def __init__(self, db_path: str | Path | None = None, *, ttl_seconds: int = DEFAULT_TTL_SECONDS) -> None:
        if db_path is None:
            state_dir = Path(os.environ.get("KUBONA_STATE_DIR") or Path.home() / ".kubona")
            state_dir.mkdir(parents=True, exist_ok=True)
            db_path = state_dir / "literature_cache.db"
        self.db_path = Path(db_path)
        self.db_path.parent.mkdir(parents=True, exist_ok=True)
        self.ttl_seconds = max(60, int(ttl_seconds))
        self._init_db()

    def _init_db(self) -> None:
        with sqlite3.connect(self.db_path) as conn:
            conn.execute(
                """
                CREATE TABLE IF NOT EXISTS literature_cache (
                    cache_key TEXT PRIMARY KEY,
                    provider TEXT NOT NULL,
                    query_hash TEXT NOT NULL,
                    payload_json TEXT NOT NULL,
                    expires_at REAL NOT NULL,
                    created_at REAL NOT NULL
                )
                """
            )
            # Schema normalization for pre-TTL cache files: older tables did
            # not share the cache_key/payload_json column contract. The cache
            # is a disposable TTL read-through layer (upstream responses are
            # re-fetchable), so rebuild an incompatible table rather than
            # crashing every call with "no such column".
            cols = {row[1] for row in conn.execute("PRAGMA table_info(literature_cache)")}
            if not {"cache_key", "payload_json"}.issubset(cols):
                conn.execute("DROP TABLE IF EXISTS literature_cache")
                conn.execute(
                    """
                    CREATE TABLE literature_cache (
                        cache_key TEXT PRIMARY KEY,
                        provider TEXT NOT NULL,
                        query_hash TEXT NOT NULL,
                        payload_json TEXT NOT NULL,
                        expires_at REAL NOT NULL,
                        created_at REAL NOT NULL
                    )
                    """
                )
                conn.commit()
                return
            for col, ddl in (
                ("provider", "TEXT NOT NULL DEFAULT 'lacuna'"),
                ("query_hash", "TEXT NOT NULL DEFAULT ''"),
                ("expires_at", "REAL NOT NULL DEFAULT 0"),
                ("created_at", "REAL NOT NULL DEFAULT 0"),
            ):
                if col not in cols:
                    conn.execute(f"ALTER TABLE literature_cache ADD COLUMN {col} {ddl}")
            conn.execute(
                "UPDATE literature_cache SET expires_at = ? WHERE expires_at IS NULL OR expires_at = 0",
                (time.time() - 1,),
            )
            conn.commit()

    @staticmethod
    def make_key(tool: str, args: dict[str, Any]) -> str:
        canon = json.dumps({"tool": tool, "args": args}, sort_keys=True, separators=(",", ":"))
        return hash_sha256_hex(canon.encode("utf-8"))

    def get(self, key: str, *, allow_stale: bool = False) -> Any | None:
        now = time.time()
        with sqlite3.connect(self.db_path) as conn:
            row = conn.execute(
                "SELECT payload_json, expires_at FROM literature_cache WHERE cache_key = ?",
                (key,),
            ).fetchone()
        if row is None:
            return None
        payload_json, expires_at = row
        if not allow_stale and float(expires_at) < now:
            return None
        return json.loads(payload_json)

    def put(self, key: str, payload: Any, *, provider: str = "lacuna") -> None:
        now = time.time()
        with sqlite3.connect(self.db_path) as conn:
            conn.execute(
                """
                INSERT OR REPLACE INTO literature_cache
                    (cache_key, provider, query_hash, payload_json, expires_at, created_at)
                VALUES (?, ?, ?, ?, ?, ?)
                """,
                (key, provider, key[:16], json.dumps(payload), now + self.ttl_seconds, now),
            )
            conn.commit()


class LacunaSidecarClient:
    """Policy-enforced, redacted, cached, circuit-broken read-only Lacuna client."""

    def __init__(
        self,
        endpoint: str | None = None,
        *,
        cache: LacunaCache | None = None,
        breaker: CircuitBreaker | None = None,
        transport: Callable[[str, dict[str, Any]], Any] | None = None,
        timeout_seconds: float = 20.0,
        max_retries: int = 2,
    ) -> None:
        self.endpoint = (endpoint or os.environ.get("KUBONA_LACUNA_ENDPOINT") or DEFAULT_LACUNA_ENDPOINT).strip()
        self.cache = cache
        self.breaker = breaker or CircuitBreaker()
        self._transport = transport
        self.timeout_seconds = float(timeout_seconds)
        self.max_retries = max(1, int(max_retries))
        self._session_id: str | None = None

    def _http_mcp_call(self, tool: str, args: dict[str, Any]) -> Any:
        headers = {
            "Content-Type": "application/json",
            "Accept": "application/json, text/event-stream",
        }
        if self._session_id:
            headers["Mcp-Session-Id"] = self._session_id
        else:
            init_req = urllib.request.Request(
                self.endpoint,
                data=json.dumps({
                    "jsonrpc": "2.0",
                    "id": 1,
                    "method": "initialize",
                    "params": {
                        "protocolVersion": "2025-06-18",
                        "capabilities": {},
                        "clientInfo": {"name": "kubona-literature-mcp", "version": "0.1.0"},
                    },
                }).encode("utf-8"),
                headers=headers,
                method="POST",
            )
            with urllib.request.urlopen(init_req, timeout=self.timeout_seconds) as resp:
                self._session_id = resp.headers.get("Mcp-Session-Id")
                if self._session_id:
                    headers["Mcp-Session-Id"] = self._session_id

        call_req = urllib.request.Request(
            self.endpoint,
            data=json.dumps({
                "jsonrpc": "2.0",
                "id": 2,
                "method": "tools/call",
                "params": {"name": tool, "arguments": args},
            }).encode("utf-8"),
            headers=headers,
            method="POST",
        )
        with urllib.request.urlopen(call_req, timeout=self.timeout_seconds) as resp:
            raw = json.loads(resp.read().decode("utf-8"))
        if raw.get("error"):
            raise RuntimeError(f"lacuna rpc error: {raw['error']}")
        res = raw.get("result") or {}
        content = res.get("content") or []
        texts = [c.get("text", "") for c in content if isinstance(c, dict) and c.get("type") == "text"]
        if texts:
            joined = "\n".join(texts)
            try:
                return json.loads(joined)
            except json.JSONDecodeError:
                return {"text": joined}
        return res

    def call_tool(self, tool: str, args: dict[str, Any], *, rerank_query: str = "") -> dict[str, Any]:
        clean_args = dict(args)
        if "query" in clean_args and isinstance(clean_args["query"], str):
            clean_args["query"] = redact_query(clean_args["query"])

        cache_key = LacunaCache.make_key(tool, clean_args)
        if self.cache is not None:
            cached = self.cache.get(cache_key)
            if cached is not None:
                return {"ok": True, "source": "lacuna", "cached": True, "tool": tool, "data": cached}

        offline = offline_mode_enabled()
        if offline:
            fixture_data = _load_fixture(tool, clean_args)
            if fixture_data is not None:
                if self.cache is not None:
                    self.cache.put(cache_key, fixture_data, provider="offline_fixture")
                return {"ok": True, "source": "offline_fixture", "cached": False,
                        "offline": True, "tool": tool, "data": fixture_data}
            if self.cache is not None:
                stale = self.cache.get(cache_key, allow_stale=True)
                if stale is not None:
                    return {"ok": True, "source": "offline_cache", "cached": True, "stale": True,
                            "offline": True, "tool": tool, "data": stale}
            raise RuntimeError(
                f"offline literature cache/fixture miss for tool {tool!r}: no network call made "
                "(enable KUBONA_LACUNA_ENABLED=1 with air-gap off for live queries)"
            )

        if not is_lacuna_enabled():
            raise LacunaDisabledError(
                "Lacuna literature sidecar is disabled (set KUBONA_LACUNA_ENABLED=1 with air-gap off to enable, "
                "or KUBONA_LACUNA_OFFLINE_CACHE=1/KUBONA_LACUNA_FIXTURE for local offline mode)"
            )

        if not self.breaker.allow():
            raise RuntimeError("lacuna circuit breaker open after repeated upstream failures")

        last_err: Exception | None = None
        for attempt in range(self.max_retries):
            try:
                raw = self._transport(tool, clean_args) if self._transport else self._http_mcp_call(tool, clean_args)
                self.breaker.record_success()
                if rerank_query:
                    if isinstance(raw, list):
                        raw = quantum_domain_rerank(raw, rerank_query)
                    elif isinstance(raw, dict):
                        for key in ("results", "papers", "hypotheses", "directions", "benchmarks"):
                            if isinstance(raw.get(key), list):
                                raw = dict(raw)
                                raw[key] = quantum_domain_rerank(raw[key], rerank_query)
                if self.cache is not None:
                    self.cache.put(cache_key, raw)
                return {"ok": True, "source": "lacuna", "cached": False, "tool": tool, "data": raw}
            except (urllib.error.URLError, TimeoutError, RuntimeError, OSError) as exc:
                last_err = exc
                self.breaker.record_failure()
                if attempt + 1 < self.max_retries:
                    time.sleep(0.05 * (2 ** attempt))
        raise RuntimeError(f"lacuna tool {tool!r} failed after {self.max_retries} attempts: {last_err}")

    # 10 read-only Lacuna wrappers (L1)
    def search_lacuna(self, query: str, search_type: str = "paper", limit: int = 5) -> dict[str, Any]:
        q = redact_query(query)
        return self.call_tool("search_lacuna", {"query": q, "search_type": search_type, "limit": max(1, min(20, int(limit)))}, rerank_query=q)

    def get_paper(self, paper_id: str) -> dict[str, Any]:
        return self.call_tool("get_paper", {"paper_id": str(paper_id).strip()})

    def get_direction(self, direction_id: str) -> dict[str, Any]:
        return self.call_tool("get_direction", {"direction_id": str(direction_id).strip()})

    def get_direction_papers(self, direction_id: str, limit: int = 10) -> dict[str, Any]:
        return self.call_tool("get_direction_papers", {"direction_id": str(direction_id).strip(), "limit": max(1, min(25, int(limit)))})

    def get_hypothesis(self, hypothesis_id: str) -> dict[str, Any]:
        return self.call_tool("get_hypothesis", {"hypothesis_id": str(hypothesis_id).strip()})

    def get_resource(self, resource_id: str) -> dict[str, Any]:
        return self.call_tool("get_resource", {"resource_id": str(resource_id).strip()})

    def get_author_context(self, author_id: str) -> dict[str, Any]:
        return self.call_tool("get_author_context", {"author_id": str(author_id).strip()})

    def search_benchmarks(self, query: str, limit: int = 10) -> dict[str, Any]:
        q = redact_query(query)
        return self.call_tool("search_benchmarks", {"query": q, "limit": max(1, min(20, int(limit)))}, rerank_query=q)

    def get_benchmark_results(self, benchmark_id: str) -> dict[str, Any]:
        return self.call_tool("get_benchmark_results", {"benchmark_id": str(benchmark_id).strip()})

    def get_paper_benchmarks(self, paper_id: str) -> dict[str, Any]:
        return self.call_tool("get_paper_benchmarks", {"paper_id": str(paper_id).strip()})
