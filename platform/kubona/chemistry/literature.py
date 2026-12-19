"""Chemistry literature grounding helpers + local retrieval eval (C4.7).

Default-off: ``search_chemistry_grounding`` requires the existing Lacuna
sidecar opt-in (KUBONA_LACUNA_ENABLED=1, air-gap off) and returns a structured
``lacuna_disabled`` refusal otherwise. Local evaluation computes precision,
recall, and citation-correctness against labelled fixtures and rejects
generated-TLDR-only items without canonical IDs/URLs and source metadata.
"""

from __future__ import annotations

from typing import Any


def build_chemistry_query(problem: dict[str, Any] | None = None, *, topic: str = "") -> str:
    parts = []
    if topic.strip():
        parts.append(topic.strip())
    if isinstance(problem, dict):
        system = problem.get("system") if isinstance(problem.get("system"), dict) else {}
        method = problem.get("method") if isinstance(problem.get("method"), dict) else {}
        label = system.get("formula") or system.get("molecule") or ""
        if label:
            parts.append(str(label))
        if method.get("basis"):
            parts.append(str(method["basis"]))
        if method.get("driver"):
            parts.append(str(method["driver"]))
        active = method.get("active_space")
        if isinstance(active, dict) and active.get("ncas"):
            parts.append(f"CAS({active.get('nelecas')},{active.get('ncas')})")
    q = " ".join(p for p in parts if p).strip()
    if not q:
        q = "quantum chemistry active space benchmark"
    return q[:400]


def _has_canonical_ref(item: dict[str, Any]) -> bool:
    url = str(item.get("url") or item.get("canonical_url") or "").strip()
    doi = str(item.get("doi") or "").strip()
    pid = str(item.get("paper_id") or item.get("id") or item.get("lacuna_id") or "").strip()
    if not (url or doi or pid):
        return False
    if url and not (url.startswith("https://") or url.startswith("http://")):
        return False
    title = str(item.get("title") or item.get("name") or "").strip()
    return bool(title)


def search_chemistry_grounding(query: str, *, limit: int = 5) -> dict[str, Any]:
    """Default-off chemistry literature search through the existing sidecar."""
    if not isinstance(limit, int) or isinstance(limit, bool) or limit < 1 or limit > 20:
        return {"ok": False, "error_code": "invalid_problem", "error": "limit must be 1..20"}
    try:
        from kubona.literature.lacuna import LacunaDisabledError, LacunaSidecarClient

        client = LacunaSidecarClient()
        raw = client.search_lacuna(str(query or "").strip() or "quantum chemistry", search_type="paper", limit=limit)
    except Exception as exc:  # noqa: BLE001
        code = "lacuna_disabled" if type(exc).__name__ == "LacunaDisabledError" else "upstream_unavailable"
        return {"ok": False, "error_code": code, "error": str(exc)}
    items = raw.get("results") or raw.get("items") or raw.get("papers") or [] if isinstance(raw, dict) else []
    normalized = []
    rejected_tldr_only = 0
    for item in items if isinstance(items, list) else []:
        if not isinstance(item, dict) or not _has_canonical_ref(item):
            rejected_tldr_only += 1
            continue
        normalized.append({
            "title": str(item.get("title") or item.get("name")),
            "url": item.get("canonical_url") or item.get("url"),
            "doi": item.get("doi"),
            "paper_id": item.get("paper_id") or item.get("id") or item.get("lacuna_id"),
            "license": item.get("license"),
            "source": item.get("venue") or item.get("source") or "lacuna",
        })
    return {"ok": True, "query": query, "items": normalized,
            "rejected_without_canonical_ref": rejected_tldr_only,
            "note": "Canonical URL/ID retained; no generated-TLDR-only item is treated as grounding evidence."}


def evaluate_chemistry_grounding(retrieved: list[dict[str, Any]], gold: list[dict[str, Any]], *,
                                 require_citation_correctness: bool = True) -> dict[str, Any]:
    """Precision/recall/citation-correctness eval against labelled fixture IDs."""
    if not isinstance(retrieved, list) or not isinstance(gold, list):
        return {"ok": False, "error_code": "invalid_problem", "error": "retrieved and gold must be lists"}

    def keyset(item: dict[str, Any]) -> set[str]:
        out = set()
        for k in ("paper_id", "lacuna_id", "id", "doi", "url", "canonical_url"):
            v = str(item.get(k) or "").strip().lower()
            if v:
                out.add(f"{k}:{v}" if k in ("doi", "url", "canonical_url") else v)
        return out

    gold_keys = set()
    for g in gold:
        if isinstance(g, dict):
            gold_keys |= keyset(g)
    if not gold_keys:
        return {"ok": False, "error_code": "invalid_problem", "error": "gold must contain at least one canonical id/url/doi"}
    matched_gold: set[str] = set()
    relevant = 0
    valid_with_ref = 0
    tlrd_only = 0
    for item in retrieved:
        if not isinstance(item, dict):
            continue
        ks = keyset(item)
        has_ref = _has_canonical_ref(item)
        if not has_ref:
            tlrd_only += 1
            if require_citation_correctness:
                continue
        valid_with_ref += 1
        hit = ks & gold_keys
        if hit:
            relevant += 1
            matched_gold |= hit
    total_ret = len(retrieved)
    precision = float(relevant / valid_with_ref) if valid_with_ref else 0.0
    recall = float(len(matched_gold) / len(gold_keys)) if gold_keys else 0.0
    citation_correctness = float(relevant / total_ret) if total_ret else 0.0
    return {
        "ok": True,
        "retrieved_count": total_ret,
        "relevant_count": relevant,
        "gold_count": len(gold_keys),
        "precision": precision,
        "recall": recall,
        "citation_correctness": citation_correctness,
        "tlrd_only_without_canonical_ref": tlrd_only,
        "tldr_only_marked_rejected": bool(tlrd_only == 0 or (require_citation_correctness and valid_with_ref >= relevant)),
        "canonical_urls_required": bool(require_citation_correctness),
        "limitations": "Local fixture eval only; no live network retrieval is performed.",
    }


__all__ = [
    "build_chemistry_query",
    "evaluate_chemistry_grounding",
    "search_chemistry_grounding",
]
