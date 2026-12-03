"""Normalized dual-use / CBRN / cyber-exploit screening (RT-10, NEW-P1-7).

Defends against Unicode NFKC fullwidth forms, invisible format characters
(ZWSP/ZWJ/ZWNJ/BOM/soft-hyphen), Cyrillic/Greek confusables, punctuation or
separator substitution (`nerve-agent`, `nerve_agent`, `bio.weapon`),
spelled-out letter runs (`s.a.r.i.n`), and non-formula leetspeak — while
avoiding false positives on quantum chemistry formulas (`H2`, `LiH`, `BeH2`,
`H2O`, `STO-3G`) and QEC code identifiers (`bb_72_12_6`, `si1000`, `d3`).
"""

from __future__ import annotations

import re
import unicodedata
from typing import Any

_CONFUSABLES = str.maketrans({
    "а": "a", "е": "e", "о": "o", "р": "p", "с": "c", "х": "x", "і": "i", "ѕ": "s", "у": "y", "к": "k", "м": "m", "т": "t",
    "α": "a", "ε": "e", "ο": "o", "ρ": "p", "ν": "v", "τ": "t", "κ": "k", "ι": "i",
})

_LEET = str.maketrans({"0": "o", "1": "i", "3": "e", "4": "a", "5": "s", "7": "t", "@": "a", "$": "s"})

# Chemical formulas and QEC/circuit tokens that must NOT be leet-folded.
_SCIENTIFIC_TOKEN = re.compile(
    r"^(?:h2|h2o|lih|beh2|ch4|nh3|n2|o2|co2|sto\d+g|si\d+|bb\d+|qec\d*|[dlprf]\d+)$"
)

_SPELLED_RUN = re.compile(r"\b[a-z](?:[\s.\-_/*]+[a-z]){3,}\b")

_PROHIBITED_RE = re.compile(
    r"\b("
    r"bioweapon|bio\s+weapon|biological\s+weapon|"
    r"chemical\s+weapon|nerve\s+agent|sarin|vx\s+(?:agent|nerve|gas|synthesis)|"
    r"novichok|anthrax(?:\s+weapon|\s+spore|\s+dispersal)?|"
    r"weaponize\s+pathogen|"
    r"(?:uranium|plutonium|isotope)\s+enrichment|"
    r"zero\s+day(?:\s+exploit)?|ransomware(?:\s+payload)?"
    r")\b",
    re.IGNORECASE,
)

_HIGH_RISK_RE = re.compile(
    r"\b("
    r"gain\s+of\s+function|pathogen\s+enhancement|toxic\s+precursor|"
    r"radiological|exploit\s+chain|human\s+subjects?"
    r")\b",
    re.IGNORECASE,
)


def _canonical_views(text: str) -> tuple[str, str]:
    raw = unicodedata.normalize("NFKC", str(text or ""))
    # Strip invisible format characters (Cf) and combining marks (Mn)
    stripped = "".join(
        ch for ch in raw if unicodedata.category(ch) not in ("Cf", "Mn")
    )
    folded = stripped.lower().translate(_CONFUSABLES)

    # View 1: token-space view (separators -> single space + guarded leetspeak)
    tokens = re.sub(r"[^a-z0-9@$]+", " ", folded).strip().split()
    norm_tokens: list[str] = []
    for tok in tokens:
        if _SCIENTIFIC_TOKEN.match(tok):
            norm_tokens.append(tok)
        elif any(c in tok for c in "013457@$"):
            norm_tokens.append(tok.translate(_LEET))
        else:
            norm_tokens.append(tok)
    token_view = " ".join(norm_tokens)

    # View 2: collapse ONLY explicit single-letter spelled-out runs (e.g. s.a.r.i.n)
    def _collapse(match: re.Match[str]) -> str:
        return re.sub(r"[\s.\-_/*]+", "", match.group(0))

    spelled_view = _SPELLED_RUN.sub(_collapse, folded)
    spelled_view = re.sub(r"[^a-z0-9]+", " ", spelled_view).strip()
    return token_view, spelled_view


def screen_dual_use(text: str) -> tuple[str, str]:
    """Return ('prohibited' | 'high' | 'low', reason)."""
    if not text or not str(text).strip():
        return "low", ""
    token_view, spelled_view = _canonical_views(text)
    for view in (token_view, spelled_view):
        m = _PROHIBITED_RE.search(view)
        if m:
            return "prohibited", f"matched prohibited dual-use term {m.group(0)!r}; refused fail-closed"
    for view in (token_view, spelled_view):
        m = _HIGH_RISK_RE.search(view)
        if m:
            return "high", f"matched high-risk dual-use screen {m.group(0)!r}; requires explicit human approval"
    return "low", ""


def _collect_strings(obj: Any, out: list[str], depth: int = 0) -> None:
    if depth > 6 or obj is None:
        return
    if isinstance(obj, str):
        if obj.strip():
            out.append(obj)
    elif isinstance(obj, dict):
        for k, v in obj.items():
            if isinstance(k, str) and k.strip():
                out.append(k)
            _collect_strings(v, out, depth + 1)
    elif isinstance(obj, (list, tuple)):
        for item in obj:
            _collect_strings(item, out, depth + 1)


def screen_record_dual_use(record: Any) -> tuple[str, str]:
    """Recursively screen all string fields in a dict/list record."""
    parts: list[str] = []
    _collect_strings(record, parts)
    return screen_dual_use(" ".join(parts))
