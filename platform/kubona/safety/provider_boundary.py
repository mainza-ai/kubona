"""Provider-boundary metadata scrubbing and safe outbound telemetry.

Implements the checklist in dev-docs/pqc/07-agent-identity-and-provider-boundary.md
(Part B.3): provider-facing labels must not carry session/tenant IDs, user or
tenant names, UUIDs, paths, or credentials; outbound logs carry only coarse
metadata (provider, endpoint host, purpose, payload size, content digest).
"""
from __future__ import annotations

import re
from urllib.parse import urlparse

from kubona.crypto import hash_sha256, hexs, random_bytes

from .redaction import redact_outbound_text

_CONTROL_RE = re.compile(r"[\x00-\x1f\x7f]+")
_SAFE_HOST_RE = re.compile(r"^[A-Za-z0-9.:\-\[\]]+$")
_LABELED_INTERNAL_RE = re.compile(
    r"(?i)\b(tenant(?:_id)?|lab(?:_id)?|user(?:_id)?|session(?:_id)?|"
    r"molecule|compound|project)\s*[:=]\s*(\"[^\"]*\"|'[^']*'|[^\s,;]+)"
)


def _scrub_labeled_fields(text: str) -> str:
    return _LABELED_INTERNAL_RE.sub(lambda m: f"{m.group(1)}=[redacted:field]", text)


def opaque_job_ref(prefix: str = "job") -> str:
    """Random opaque reference for provider-facing job/display names."""
    safe_prefix = re.sub(r"[^A-Za-z0-9_-]", "", prefix or "job")[:16] or "job"
    return f"{safe_prefix}-{hexs(random_bytes(8))}"


def scrub_provider_label(value: str, *, max_len: int = 64,
                         sensitive_terms: tuple[str, ...] | list[str] = ()) -> str:
    """Return a provider-safe label with no internal identifiers or terms."""
    cleaned = str(value or "")
    for term in sorted((t for t in sensitive_terms if t), key=len, reverse=True):
        cleaned = re.sub(re.escape(term), "[redacted:term]", cleaned, flags=re.IGNORECASE)
    cleaned = _scrub_labeled_fields(cleaned)
    cleaned = redact_outbound_text(cleaned, max_len=max_len if max_len > 0 else 0)
    cleaned = _CONTROL_RE.sub(" ", cleaned).strip()
    return cleaned or "kubona"


def scrub_llm_prompts(system: str, prompt: str, *,
                      max_system: int = 4000, max_prompt: int = 4000) -> tuple[str, str]:
    """Scrub the exact two text fields sent to an LLM provider."""
    return (
        redact_outbound_text(_scrub_labeled_fields(system), max_len=max_system),
        redact_outbound_text(_scrub_labeled_fields(prompt), max_len=max_prompt),
    )


def safe_outbound_log_metadata(*, provider: str, endpoint: str, purpose: str,
                               payload: bytes | str,
                               tls_group: str | None = None) -> dict:
    """Allowlisted outbound metadata; never accepts headers, keys, or content."""
    raw = payload.encode("utf-8") if isinstance(payload, str) else bytes(payload or b"")
    parsed = urlparse(endpoint or "")
    host = parsed.hostname or ""
    if host and not _SAFE_HOST_RE.match(host):
        host = ""
    meta = {
        "provider": scrub_provider_label(provider, max_len=32),
        "endpoint_host": host[:255],
        "purpose": scrub_provider_label(purpose, max_len=48),
        "payload_bytes": len(raw),
        "content_sha256": hash_sha256(raw).hex()[:32],
    }
    if tls_group:
        meta["tls_group"] = _CONTROL_RE.sub("", str(tls_group))[:64]
    return meta
