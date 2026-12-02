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

import hashlib
import json
import os
import re
import sqlite3
import time
import urllib.error
import urllib.request
from pathlib import Path
from typing import Any, Callable

DEFAULT_LACUNA_ENDPOINT = "https://lacuna.tiptreesystems.com/api/mcp"
DEFAULT_TTL_SECONDS = 24 * 3600

_REDACT_PATTERNS = (
    (re.compile(r"\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b"), "[redacted-email]"),
    (re.compile(r"\b(?:sk|pk|tok|api|key|ghp|gho|xoxb)-[A-Za-z0-9_-]{10,}\b"), "[redacted-token]"),
    (re.compile(r"\bBearer\s+[A-Za-z0-9._-]{8,}\b", re.IGNORECASE), "Bearer [redacted]"),
    (re.compile(r"\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b", re.IGNORECASE), "[redacted-id]"),
    (re.compile(r"\b(?:sess|ten|lab|mis|qec)_[A-Za-z0-9_-]{6,}\b"), "[redacted-id]"),
    (re.compile(r"(?:/Users/|/home/|/var/|/tmp/)[^\s\"']+"), "[redacted-path]"),
)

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
    air_gapped = (os.environ.get("KUBONA_AIR_GAPPED") or "").strip().lower() in ("1", "true", "yes")
    if air_gapped:
        return False
    enabled = (os.environ.get("KUBONA_LACUNA_ENABLED") or "0").strip().lower() in ("1", "true", "yes")
    return enabled


def redact_query(query: str) -> str:
    """Strip PII, credentials, local paths, and tenant/session IDs from outbound queries."""
    cleaned = str(query or "").strip()
    for pat, repl in _REDACT_PATTERNS:
        cleaned = pat.sub(repl, cleaned)
    return cleaned[:400]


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
            conn.commit()

    @staticmethod
    def make_key(tool: str, args: dict[str, Any]) -> str:
        canon = json.dumps({"tool": tool, "args": args}, sort_keys=True, separators=(",", ":"))
        return hashlib.sha256(canon.encode("utf-8")).hexdigest()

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

        if not is_lacuna_enabled():
            if self.cache is not None:
                stale = self.cache.get(cache_key, allow_stale=True)
                if stale is not None:
                    return {"ok": True, "source": "lacuna", "cached": True, "stale": True, "tool": tool, "data": stale}
            raise LacunaDisabledError(
                "Lacuna literature sidecar is disabled (set KUBONA_LACUNA_ENABLED=1 with air-gap off to enable)"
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
