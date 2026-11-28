"""Known QEC code catalog and structural novelty lookup (Gate 3).

Ships verified Bravyi et al. (Nature 2024) Bivariate Bicycle fixtures and a
loader for qiskit-community/qcode-discovery JSON catalogs.
"""

from __future__ import annotations

import json
import re
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Sequence

import numpy as np

from kubona.qec.canon import bb_canonical_polynomials, canonical_fingerprint, is_lc_equivalent_css
from kubona.qec.codes import (
    KNOWN_BB_SPECS,
    build_bb_code,
    build_rotated_surface_code,
)
from kubona.qec.gf2 import css_parameters, css_validate


@dataclass(frozen=True)
class CatalogEntry:
    name: str
    n: int
    k: int
    d: int | None
    d_kind: str
    source: str
    hx: np.ndarray
    hz: np.ndarray
    fingerprint: str
    swapped_fingerprint: str


def _builtin_classical_css_fixtures() -> list[tuple[str, int, int, int, str, np.ndarray, np.ndarray]]:
    """Canonical published CSS codes that MUST never evaluate as novel_to_catalog (N10)."""
    # [[7, 1, 3]] Steane code (Steane 1996)
    steane = np.array(
        [
            [1, 0, 1, 0, 1, 0, 1],
            [0, 1, 1, 0, 0, 1, 1],
            [0, 0, 0, 1, 1, 1, 1],
        ],
        dtype=np.uint8,
    )
    # [[9, 1, 3]] Shor code (Shor 1995)
    shor_hx = np.array(
        [
            [1, 1, 1, 1, 1, 1, 0, 0, 0],
            [0, 0, 0, 1, 1, 1, 1, 1, 1],
        ],
        dtype=np.uint8,
    )
    shor_hz = np.array(
        [
            [1, 1, 0, 0, 0, 0, 0, 0, 0],
            [0, 1, 1, 0, 0, 0, 0, 0, 0],
            [0, 0, 0, 1, 1, 0, 0, 0, 0],
            [0, 0, 0, 0, 1, 1, 0, 0, 0],
            [0, 0, 0, 0, 0, 0, 1, 1, 0],
            [0, 0, 0, 0, 0, 0, 0, 1, 1],
        ],
        dtype=np.uint8,
    )
    # [[4, 2, 2]] CSS error-detecting code
    css_4_2_2 = np.array([[1, 1, 1, 1]], dtype=np.uint8)
    # [[9, 1, 3]] Rotated surface code d=3
    surf_d3_hx = np.array(
        [
            [1, 1, 0, 1, 1, 0, 0, 0, 0],
            [0, 0, 0, 0, 1, 1, 0, 1, 1],
            [0, 1, 1, 0, 0, 0, 0, 0, 0],
            [0, 0, 0, 0, 0, 0, 1, 1, 0],
        ],
        dtype=np.uint8,
    )
    surf_d3_hz = np.array(
        [
            [0, 1, 1, 0, 1, 1, 0, 0, 0],
            [0, 0, 0, 1, 1, 0, 1, 1, 0],
            [1, 0, 0, 1, 0, 0, 0, 0, 0],
            [0, 0, 0, 0, 0, 1, 0, 0, 1],
        ],
        dtype=np.uint8,
    )
    surf_d5_hx, surf_d5_hz = build_rotated_surface_code(5)
    surf_d7_hx, surf_d7_hz = build_rotated_surface_code(7)
    return [
        ("steane_7_1_3", 7, 1, 3, "Steane (PRL 1996)", steane, steane),
        ("shor_9_1_3", 9, 1, 3, "Shor (PRA 1995)", shor_hx, shor_hz),
        ("css_4_2_2", 4, 2, 2, "Vaidman-Goldenberg-Wiesner (1996)", css_4_2_2, css_4_2_2),
        ("rotated_surface_d3_9_1_3", 9, 1, 3, "Bombin-Martin-Delgado (2007)", surf_d3_hx, surf_d3_hz),
        ("rotated_surface_d5_25_1_5", 25, 1, 5, "Bombin-Martin-Delgado (2007)", surf_d5_hx, surf_d5_hz),
        ("rotated_surface_d7_49_1_7", 49, 1, 7, "Bombin-Martin-Delgado (2007)", surf_d7_hx, surf_d7_hz),
    ]


def build_builtin_catalog() -> list[CatalogEntry]:
    """Build the in-memory catalog of verified published BB and canonical CSS codes."""
    entries: list[CatalogEntry] = []
    for name, n, k, d, source, hx, hz in _builtin_classical_css_fixtures():
        entries.append(
            CatalogEntry(
                name=name,
                n=n,
                k=k,
                d=d,
                d_kind="proved",
                source=source,
                hx=hx,
                hz=hz,
                fingerprint=canonical_fingerprint(hx, hz),
                swapped_fingerprint=canonical_fingerprint(hz, hx),
            )
        )
    for spec in KNOWN_BB_SPECS:
        hx, hz = build_bb_code(spec.ell, spec.m, spec.a_terms, spec.b_terms)
        entries.append(
            CatalogEntry(
                name=spec.name,
                n=spec.n,
                k=spec.k,
                d=spec.d,
                d_kind="proved",
                source=spec.source,
                hx=hx,
                hz=hz,
                fingerprint=canonical_fingerprint(hx, hz),
                swapped_fingerprint=canonical_fingerprint(hz, hx),
            )
        )
    return entries


def load_qcode_discovery_json(path: str | Path) -> list[dict[str, Any]]:
    """Load a qiskit-community/qcode-discovery JSON catalog file."""
    raw = json.loads(Path(path).read_text())
    if isinstance(raw, list):
        return [r for r in raw if isinstance(r, dict)]
    if isinstance(raw, dict):
        for key in ("codes", "results", "proposals"):
            if isinstance(raw.get(key), list):
                return [r for r in raw[key] if isinstance(r, dict)]
    raise ValueError(f"unrecognized qcode-discovery catalog format in {path}")


_MONOMIAL_RE = re.compile(r"(?:x(?:\^(\d+))?)?(?:y(?:\^(\d+))?)?")


def _parse_poly_terms(spec: Any) -> list[tuple[int, int]]:
    """Parse BB polynomial terms from tuple/list pairs or strings like 'x^3 + y + y^2'."""
    if isinstance(spec, (list, tuple)):
        out = []
        for item in spec:
            if isinstance(item, (list, tuple)) and len(item) == 2:
                out.append((int(item[0]), int(item[1])))
            elif isinstance(item, str):
                out.extend(_parse_poly_terms(item))
        return out
    if isinstance(spec, str):
        terms: list[tuple[int, int]] = []
        for raw_tok in spec.replace(" ", "").split("+"):
            tok = raw_tok.strip()
            if not tok:
                continue
            if tok == "1":
                terms.append((0, 0))
                continue
            a = 0
            b = 0
            mx = re.search(r"x(?:\^(\d+))?", tok)
            my = re.search(r"y(?:\^(\d+))?", tok)
            if mx:
                a = int(mx.group(1)) if mx.group(1) else 1
            if my:
                b = int(my.group(1)) if my.group(1) else 1
            terms.append((a, b))
        return terms
    raise ValueError(f"unsupported BB polynomial term representation: {spec!r}")


def ingest_qcode_discovery_catalog(
    path: str | Path,
    *,
    source_label: str = "qcode-discovery",
    max_codes: int | None = None,
) -> list[CatalogEntry]:
    """Ingest a qcode-discovery JSON catalog (arXiv:2606.02418 or arXiv:2610.06623)
    into verified ``CatalogEntry`` records with precomputed canonical fingerprints.
    """
    raw_items = load_qcode_discovery_json(path)
    entries: list[CatalogEntry] = []
    for idx, item in enumerate(raw_items):
        if max_codes is not None and len(entries) >= max_codes:
            break
        ell = item.get("ell", item.get("l"))
        m = item.get("m")
        a_raw = item.get("a_terms", item.get("A", item.get("poly_a")))
        b_raw = item.get("b_terms", item.get("B", item.get("poly_b")))
        if ell is not None and m is not None and a_raw is not None and b_raw is not None:
            hx, hz = build_bb_code(int(ell), int(m), _parse_poly_terms(a_raw), _parse_poly_terms(b_raw))
        elif "hx" in item and "hz" in item:
            hx, hz = css_validate(np.asarray(item["hx"], dtype=np.uint8), np.asarray(item["hz"], dtype=np.uint8))
        else:
            continue
        params = css_parameters(hx, hz)
        d_raw = item.get("d", item.get("distance"))
        d_val = int(d_raw) if d_raw is not None else None
        d_kind = str(item.get("d_kind") or ("proved" if item.get("exact") else "upper_bound"))
        name = str(item.get("name") or item.get("id") or f"{source_label}_{idx}_{params['n']}_{params['k']}_{d_val}")
        entries.append(
            CatalogEntry(
                name=name,
                n=params["n"],
                k=params["k"],
                d=d_val,
                d_kind=d_kind,
                source=str(item.get("source") or source_label),
                hx=hx,
                hz=hz,
                fingerprint=canonical_fingerprint(hx, hz),
                swapped_fingerprint=canonical_fingerprint(hz, hx),
            )
        )
    return entries


# Verified Grassl codetables.de reference bounds (n, k) -> (d_lower_known, d_upper_bound)
CODETABLES_BOUNDS: dict[tuple[int, int], tuple[int, int]] = {
    (5, 1): (3, 3),
    (7, 1): (3, 3),
    (9, 1): (3, 3),
    (15, 1): (5, 5),
    (15, 7): (3, 3),
    (19, 1): (5, 5),
    (25, 1): (5, 9),
    (49, 1): (7, 17),
    (72, 12): (6, 15),
    (90, 8): (10, 21),
    (108, 8): (10, 25),
    (144, 12): (12, 31),
}


def check_codetables_bound(n: int, k: int, d: int) -> dict[str, Any]:
    """Compare [[n, k, d]] against bundled codetables.de reference bounds."""
    key = (int(n), int(k))
    if key not in CODETABLES_BOUNDS:
        return {"known_entry": False, "n": n, "k": k, "d": d, "status": "outside_bundled_table"}
    d_lo, d_hi = CODETABLES_BOUNDS[key]
    if d > d_hi:
        status = "violates_upper_bound_check_distance_proof"
    elif d > d_lo:
        status = "exceeds_known_lower_bound"
    elif d == d_lo:
        status = "matches_known_lower_bound"
    else:
        status = "below_known_lower_bound"
    return {"known_entry": True, "n": n, "k": k, "d": d, "d_lower_known": d_lo, "d_upper_bound": d_hi, "status": status}


def query_catalog_frontier(
    catalog: Sequence[CatalogEntry],
    *,
    max_n: int | None = None,
    min_k: int = 1,
    min_d: int = 1,
) -> list[CatalogEntry]:
    """Return Pareto-optimal catalog entries maximizing (k/n, k*d^2/n) within qubit budget."""
    filtered = [
        e for e in catalog
        if (max_n is None or e.n <= max_n) and e.k >= min_k and (e.d or 0) >= min_d
    ]
    frontier: list[CatalogEntry] = []
    for c in filtered:
        rc = c.k / max(1, c.n)
        fom_c = (c.k * ((c.d or 0) ** 2)) / max(1, c.n)
        dominated = any(
            (o.k / max(1, o.n) >= rc and (o.k * ((o.d or 0) ** 2)) / max(1, o.n) >= fom_c)
            and (o.k / max(1, o.n) > rc or (o.k * ((o.d or 0) ** 2)) / max(1, o.n) > fom_c)
            for o in filtered
            if o is not c
        )
        if not dominated:
            frontier.append(c)
    return sorted(frontier, key=lambda e: ((e.k * ((e.d or 0) ** 2)) / max(1, e.n), e.k), reverse=True)


def lookup_catalog(
    hx: np.ndarray,
    hz: np.ndarray,
    catalog: Sequence[CatalogEntry] | None = None,
) -> dict[str, Any]:
    """Check whether (Hx, Hz) matches any known catalog code up to relabelling or LC swap."""
    Hx, Hz = css_validate(hx, hz)
    fp = canonical_fingerprint(Hx, Hz)
    entries = list(catalog) if catalog is not None else build_builtin_catalog()

    for entry in entries:
        if entry.n != Hx.shape[1]:
            continue
        if fp != entry.fingerprint and fp != entry.swapped_fingerprint:
            continue
        eq, relation = is_lc_equivalent_css(Hx, Hz, entry.hx, entry.hz)
        if eq:
            return {
                "known": True,
                "matched_name": entry.name,
                "relation": relation,
                "source": entry.source,
                "canonical_hash": fp,
            }

    return {
        "known": False,
        "matched_name": None,
        "relation": "novel_to_catalog",
        "source": None,
        "canonical_hash": fp,
    }
