"""Unified outbound secret, PII, internal-ID, and local-path redaction.

Used before ANY outbound literature, citation, Lacuna, or patent HTTP request
and before persisting outbound query strings into local caches or logs.
"""

from __future__ import annotations
from kubona.crypto import hash_sha256_hex


import re

_OUTBOUND_PATTERNS: tuple[tuple[re.Pattern[str], str], ...] = (
    (
        re.compile(
            r"-----BEGIN [A-Z ]*PRIV" r"ATE KEY-----[\s\S]*?-----END [A-Z ]*PRIV" r"ATE KEY-----"
        ),
        "[redacted:private_key]",
    ),
    (re.compile(r"AGE-SECRET-KEY-1[A-Z0-9]{40,}"), "[redacted:age_secret_key]"),
    (re.compile(r"eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}"), "[redacted:jwt]"),
    (re.compile(r"\bsk-[A-Za-z0-9_-]{16,}\b"), "[redacted:openai_key]"),
    (re.compile(r"\bAIza[0-9A-Za-z_-]{35}\b"), "[redacted:gemini_key]"),
    (re.compile(r"\bhf_[A-Za-z0-9]{20,}\b"), "[redacted:huggingface_token]"),
    (re.compile(r"\bhvs\.[A-Za-z0-9_-]{20,}\b"), "[redacted:vault_token]"),
    (re.compile(r"\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{22,})\b"), "[redacted:github_token]"),
    (re.compile(r"\bAKIA[0-9A-Z]{16}\b"), "[redacted:aws_access_key]"),
    (re.compile(r"\bxox[baprs]-[A-Za-z0-9-]{10,}\b"), "[redacted:slack_token]"),
    (re.compile(r"\b(?:sk|pk|tok|api|key)-[A-Za-z0-9_-]{10,}\b"), "[redacted:token]"),
    (re.compile(r"\b(?:Bearer|Basic)\s+[A-Za-z0-9._+/=-]{8,}", re.IGNORECASE), "[redacted:auth_header]"),
    (
        re.compile(
            r"(?i)(?:^|[^A-Za-z0-9_-])"
            r"([A-Za-z0-9_-]*(?:api[_-]?key|api[_-]?token|access[_-]?token|refresh[_-]?token|"
            r"client[_-]?secret|secret[_-]?key|secret[_-]?access[_-]?key|privkey[_-]?hex|"
            r"password|passwd|secret))\s*[:=]\s*(\"[^\"]{6,}\"|'[^']{6,}'|[^\s,;]{6,})"
        ),
        " [redacted:credential_assignment]",
    ),
    (re.compile(r"\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b"), "[redacted:email]"),
    (
        re.compile(r"\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b", re.IGNORECASE),
        "[redacted:uuid]",
    ),
    (re.compile(r"\b(?:sess|ten|lab|mis|qec|alp|plan)_[A-Za-z0-9_-]{5,}\b"), "[redacted:internal_id]"),
    (re.compile(r"(?:/Users/|/home/|/var/|/tmp/|/etc/|[A-Za-z]:\\\\)[^\s\"']+"), "[redacted:path]"),
)


def redact_outbound_text(text: str, *, max_len: int = 400) -> str:
    """Strip credentials, PII, internal IDs, and local filesystem paths."""
    cleaned = str(text or "").strip()
    for pat, repl in _OUTBOUND_PATTERNS:
        cleaned = pat.sub(repl, cleaned)
    cleaned = re.sub(r"\s{2,}", " ", cleaned).strip()
    if max_len > 0:
        cleaned = cleaned[:max_len]
    return cleaned


def query_log_digest(text: str) -> str:
    """Return a non-sensitive length + SHA-256 prefix for structured logging."""
    raw = str(text or "")
    digest = hash_sha256_hex(raw.encode("utf-8"))[:12]
    return f"len={len(raw)} sha256={digest}"
