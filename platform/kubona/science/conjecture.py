"""Exact finite-domain mathematical law discovery.

This is deliberately not a theorem prover. Given a finite sequence it searches
for the simplest exact polynomial or affine linear recurrence that reproduces a
training prefix, then tests it on a held-out suffix. A surviving candidate is a
**conjecture with a finite-scope certificate**, never a proof and never a
novelty claim.

The value is falsifiability: every candidate carries predictions and an
explicit falsifier, and a candidate that misses its holdout is rejected rather
than reported as a discovered law.
"""

from __future__ import annotations
from kubona.crypto import new_sha256


import json
import math
import urllib.parse
import urllib.request
from dataclasses import dataclass, field
from fractions import Fraction
from typing import Any, Iterable


MAX_SEQUENCE_TERMS = 200
MAX_ORDER = 6
MAX_DEGREE = 6

#: Small, explicit registry of textbook laws. A match means "known in this
#: registry", never "novel" for everything else. External novelty requires a
#: literature/database search and a proof; neither is claimed here.
KNOWN_LAWS: dict[str, str] = {
    "a(n) = 1*a(n-1) + 1*a(n-2)": "Fibonacci / Lucas recurrence (OEIS A000045 / A000032)",
    "a(n) = 1*n^2": "square numbers (OEIS A000290)",
    "a(n) = 1*n^3": "cubic numbers (OEIS A000578)",
    "a(n) = 1/2*n^2 + 1/2*n": "triangular numbers (OEIS A000217)",
    "a(n) = 3/2*n^2 - 1/2*n": "pentagonal numbers (OEIS A000326)",
    "a(n) = 1/6*n^3 + 1/2*n^2 + 1/3*n": "tetrahedral numbers (OEIS A000292)",
    "a(n) = 1*a(n-1) + 2": "odd numbers / arithmetic progression (step 2, OEIS A005408)",
    "a(n) = 1*a(n-1) + 1": "natural numbers / arithmetic progression (step 1, OEIS A000027)",
    "a(n) = 2*a(n-1)": "powers of 2 / geometric progression (ratio 2, OEIS A000079)",
    "a(n) = 3*a(n-1)": "powers of 3 / geometric progression (ratio 3, OEIS A000244)",
    "a(n) = 2*a(n-1) + 1*a(n-2)": "Pell numbers (OEIS A000129)",
    "a(n) = 1*a(n-1) + 2*a(n-2)": "Jacobsthal numbers (OEIS A001045)",
    "a(n) = 1*a(n-1) + 1*a(n-2) + 1*a(n-3)": "Tribonacci numbers (OEIS A000073)",
    "a(n) = 2*a(n-1) - 1*a(n-2)": "arithmetic progression (order-2 linear recurrence)",
}

# Core OEIS integer sequence prefixes for direct catalog recognition (AUD-14)
KNOWN_OEIS_PREFIXES: tuple[tuple[tuple[int, ...], str], ...] = (
    ((1, 1, 2, 5, 14, 42), "Catalan numbers (OEIS A000108)"),
    ((1, 1, 2, 6, 24, 120), "Factorial numbers n! (OEIS A000142)"),
    ((2, 3, 5, 7, 11, 13), "Prime numbers (OEIS A000040)"),
    ((0, 1, 1, 2, 3, 5, 8), "Fibonacci numbers (OEIS A000045)"),
    ((1, 1, 2, 3, 5, 8, 13), "Fibonacci numbers (OEIS A000045)"),
    ((2, 1, 3, 4, 7, 11, 18), "Lucas numbers (OEIS A000032)"),
    ((0, 1, 4, 9, 16, 25), "Square numbers (OEIS A000290)"),
    ((1, 4, 9, 16, 25, 36), "Square numbers (OEIS A000290)"),
    ((0, 1, 3, 6, 10, 15), "Triangular numbers (OEIS A000217)"),
    ((1, 3, 6, 10, 15, 21), "Triangular numbers (OEIS A000217)"),
    ((1, 2, 4, 8, 16, 32), "Powers of 2 (OEIS A000079)"),
)


def _fraction(value: Any) -> Fraction:
    if isinstance(value, bool):
        raise ValueError("booleans are not sequence terms")
    if isinstance(value, Fraction):
        return value
    if isinstance(value, int):
        return Fraction(value)
    if isinstance(value, float):
        if not math.isfinite(value):
            raise ValueError("sequence terms must be finite")
        return Fraction(str(value))
    if isinstance(value, str):
        text = value.strip()
        if not text:
            raise ValueError("empty sequence term")
        try:
            return Fraction(text)
        except ValueError as exc:
            raise ValueError(f"sequence term {value!r} is not an exact number") from exc
    raise ValueError(f"unsupported sequence term type {type(value).__name__}")


def _solve_linear(matrix: list[list[Fraction]], vector: list[Fraction]) -> list[Fraction] | None:
    n = len(matrix)
    if n == 0 or any(len(row) != n for row in matrix):
        return None
    a = [list(row) + [vector[i]] for i, row in enumerate(matrix)]
    for col in range(n):
        pivot = None
        for row in range(col, n):
            if a[row][col] != 0:
                pivot = row
                break
        if pivot is None:
            return None
        a[col], a[pivot] = a[pivot], a[col]
        scale = a[col][col]
        a[col] = [value / scale for value in a[col]]
        for row in range(n):
            if row == col or a[row][col] == 0:
                continue
            factor = a[row][col]
            a[row] = [a[row][j] - factor * a[col][j] for j in range(n + 1)]
    return [a[i][n] for i in range(n)]


def _poly_eval(coeffs: list[Fraction], n: int) -> Fraction:
    total = Fraction(0)
    for coeff in reversed(coeffs):
        total = total * n + coeff
    return total


def _fit_polynomial(values: list[Fraction], degree: int) -> list[Fraction] | None:
    if degree < 0 or len(values) < degree + 1:
        return None
    matrix = []
    vector = []
    for n in range(degree + 1):
        matrix.append([Fraction(n) ** power for power in range(degree + 1)])
        vector.append(values[n])
    return _solve_linear(matrix, vector)


def _fit_recurrence(values: list[Fraction], order: int) -> list[Fraction] | None:
    if order < 1 or len(values) < 2 * order + 1:
        return None
    rows = []
    vector = []
    for n in range(order, 2 * order + 1):
        rows.append([values[n - lag] for lag in range(1, order + 1)] + [Fraction(1)])
        vector.append(values[n])
    return _solve_linear(rows, vector)


def _format_fraction(value: Fraction) -> str:
    if value.denominator == 1:
        return str(value.numerator)
    return f"{value.numerator}/{value.denominator}"


def _format_polynomial(coeffs: list[Fraction]) -> str:
    parts: list[str] = []
    for power in range(len(coeffs) - 1, -1, -1):
        coeff = coeffs[power]
        if coeff == 0:
            continue
        term = _format_fraction(abs(coeff))
        if power == 1:
            term += "*n"
        elif power > 1:
            term += f"*n^{power}"
        if not parts:
            parts.append(("-" if coeff < 0 else "") + term)
        else:
            parts.append(("- " if coeff < 0 else "+ ") + term)
    return " ".join(parts) if parts else "0"


def _format_recurrence(coeffs: list[Fraction], order: int) -> str:
    parts = []
    for lag, coeff in enumerate(coeffs[:order], start=1):
        if coeff == 0:
            continue
        term = f"{_format_fraction(abs(coeff))}*a(n-{lag})"
        if not parts:
            parts.append(("-" if coeff < 0 else "") + term)
        else:
            parts.append(("- " if coeff < 0 else "+ ") + term)
    constant = coeffs[order]
    if constant != 0 or not parts:
        term = _format_fraction(abs(constant))
        if not parts:
            parts.append(("-" if constant < 0 else "") + term)
        else:
            parts.append(("- " if constant < 0 else "+ ") + term)
    return " ".join(parts)


def _candidate_id(kind: str, law: str, values: list[Fraction]) -> str:
    digest = new_sha256()
    digest.update(kind.encode())
    digest.update(b"\0")
    digest.update(law.encode())
    for value in values:
        digest.update(b"\0")
        digest.update(_format_fraction(value).encode())
    return "cand-" + digest.hexdigest()[:20]


@dataclass(frozen=True)
class ConjectureCandidate:
    candidate_id: str
    kind: str
    law: str
    coefficients: list[str]
    train_terms: int
    holdout_terms: int
    holdout_verified: bool
    predictions: list[str]
    status: str
    novelty_status: str = "unclassified"
    known_as: str = ""
    catalog_matches: list[str] = field(default_factory=list)

    def to_dict(self) -> dict[str, Any]:
        return {
            "candidate_id": self.candidate_id,
            "kind": self.kind,
            "law": self.law,
            "coefficients": self.coefficients,
            "train_terms": self.train_terms,
            "holdout_terms": self.holdout_terms,
            "holdout_verified": self.holdout_verified,
            "predictions": self.predictions,
            "status": self.status,
            "novelty_status": self.novelty_status,
            "known_as": self.known_as,
            "catalog_matches": self.catalog_matches,
            "novelty_note": (
                "Known-law registry match." if self.novelty_status == "known"
                else "Unclassified by the local known-law registry; external novelty is not established."
            ),
            "proof_status": "not-a-proof",
            "falsifier": (
                "Any next term that differs from the first prediction refutes "
                "this finite-scope conjecture."
            ),
            "certificate": {
                "method": "exact rational arithmetic",
                "residual": "0",
                "scope": f"first {self.train_terms + self.holdout_terms} terms",
                "counterexample": None,
            },
            "limitations": (
                "Finite-prefix extrapolation; a holdout match is not a proof "
                "and does not establish novelty."
            ),
        }


_CATALOG_TERM_HINTS: tuple[tuple[str, str], ...] = (
    ("fibonacci", "fibonacci"),
    ("lucas", "lucas"),
    ("pell", "pell"),
    ("jacobsthal", "jacobsthal"),
    ("tribonacci", "tribonacci"),
    ("catalan", "catalan"),
    ("factorial", "factorial"),
    ("square numbers", "square"),
    ("cubic numbers", "cubic"),
    ("triangular", "triangular"),
    ("pentagonal", "pentagonal"),
    ("tetrahedral", "tetrahedral"),
    ("arithmetic progression", "arithmetic progression"),
    ("geometric progression", "geometric progression"),
    ("powers of 2", "powers of two"),
    ("powers of 3", "powers of three"),
)


def _catalog_terms(law: str, known_as: str) -> list[str]:
    """Derive narrow, relevance-bearing search terms for the local catalog.

    Generic words like "sequence"/"polynomial"/"recurrence" match hundreds of
    unrelated OpenAI Math families, so a known Fibonacci law previously
    returned papers on arithmetic progressions and unitary synthesis. Only a
    specific family name from the known-law label (or an explicit n^2/n^3
    shape) may be searched; known laws with no catalog-relevant keyword return
    no speculative matches.
    """
    lowered = (known_as or "").lower()
    terms: list[str] = []
    if lowered:
        for needle, term in _CATALOG_TERM_HINTS:
            if needle in lowered and term not in terms:
                terms.append(term)
    if not terms and not lowered:
        if "n^3" in law:
            terms.append("cubic")
        elif "n^2" in law:
            terms.extend(["quadratic", "square"])
    return terms


def _catalog_matches(law: str, known_as: str = "") -> list[str]:
    try:
        from kubona.science.math_catalog import MathCatalog
        terms = _catalog_terms(law, known_as)
        if not terms:
            return []
        catalog = MathCatalog()
        matches: list[str] = []
        seen: set[str] = set()
        for term in terms:
            for family in catalog.search(term):
                title_l = (family.title or "").lower()
                tags_l = " ".join(str(t) for t in (family.quantum_tags or [])).lower()
                if term not in title_l and term not in tags_l:
                    continue
                family_key = str(family.family_id)
                if family_key in seen:
                    continue
                seen.add(family_key)
                matches.append(f"{family.family_id}: {family.title}")
                if len(matches) >= 6:
                    return matches
        return matches
    except Exception:
        return []


def _novelty(law: str) -> tuple[str, str, list[str]]:
    known = KNOWN_LAWS.get(law, "")
    return ("known" if known else "unclassified", known, _catalog_matches(law, known))


def _external_literature_matches(law: str, timeout: float = 5.0) -> dict[str, Any]:
    """Best-effort OpenAlex lookup for a discovered law.

    This is deliberately not a novelty verdict: it reports whether the network
    lookup ran, and any matching work titles/DOIs. A failed/offline lookup is
    ``unavailable``; it never becomes ``novel``.
    """
    from kubona.safety import is_airgapped, redact_outbound_text

    if is_airgapped():
        return {"status": "unavailable", "source": "openalex", "error": "air-gap/offline mode active", "matches": []}
    query = urllib.parse.urlencode({
        "search": redact_outbound_text(f"sequence {law}"),
        "per-page": 5,
        "select": "id,title,doi,publication_year",
    })
    request = urllib.request.Request(
        "https://api.openalex.org/works?" + query,
        headers={"User-Agent": "kubona-exact-conjecture/1.0"},
    )
    try:
        with urllib.request.urlopen(request, timeout=float(timeout)) as response:
            payload = json.loads(response.read().decode("utf-8"))
        matches = []
        for work in payload.get("results", [])[:5]:
            matches.append({
                "id": work.get("id", ""),
                "title": work.get("title", ""),
                "doi": work.get("doi", ""),
                "publication_year": work.get("publication_year"),
            })
        return {"status": "checked", "source": "openalex", "matches": matches}
    except Exception as exc:  # noqa: BLE001 - offline/API refusal is data
        return {"status": "unavailable", "source": "openalex", "error": str(exc), "matches": []}


def discover_sequence_laws(
    values: Iterable[Any],
    *,
    holdout: int | None = None,
    max_order: int = MAX_ORDER,
    max_degree: int = MAX_DEGREE,
    literature_search: bool = False,
) -> dict[str, Any]:
    seq = [_fraction(value) for value in values]
    if len(seq) < 4:
        raise ValueError("at least 4 sequence terms are required (3 training terms + at least 1 holdout)")
    if len(seq) > MAX_SEQUENCE_TERMS:
        raise ValueError(f"at most {MAX_SEQUENCE_TERMS} sequence terms are accepted")
    order_cap = int(max_order)
    degree_cap = int(max_degree)
    if order_cap < 1 or order_cap > MAX_ORDER:
        raise ValueError(f"max_order must be in [1,{MAX_ORDER}]")
    if degree_cap < 0 or degree_cap > MAX_DEGREE:
        raise ValueError(f"max_degree must be in [0,{MAX_DEGREE}]")
    if holdout is None:
        holdout_n = max(1, min(5, len(seq) // 4))
    else:
        holdout_n = int(holdout)
    if holdout_n < 1 or holdout_n >= len(seq) - 2:
        raise ValueError("holdout must leave at least 3 training terms")
    train = seq[:-holdout_n]
    test = seq[-holdout_n:]
    candidates: list[ConjectureCandidate] = []

    for degree in range(degree_cap + 1):
        coeffs = _fit_polynomial(train, degree)
        if coeffs is None:
            continue
        if any(_poly_eval(coeffs, n) != train[n] for n in range(len(train))):
            continue
        holdout_ok = all(_poly_eval(coeffs, len(train) + i) == value for i, value in enumerate(test))
        if not holdout_ok:
            continue
        predictions = [_format_fraction(_poly_eval(coeffs, len(seq) + i)) for i in range(5)]
        law = f"a(n) = {_format_polynomial(coeffs)}"
        novelty_status, known_as, catalog_matches = _novelty(law)
        candidates.append(ConjectureCandidate(
            candidate_id=_candidate_id("polynomial", law, seq),
            kind="polynomial", law=law,
            coefficients=[_format_fraction(c) for c in coeffs],
            train_terms=len(train), holdout_terms=len(test),
            holdout_verified=True, predictions=predictions, status="conjecture",
            novelty_status=novelty_status, known_as=known_as,
            catalog_matches=catalog_matches,
        ))

    for order in range(1, order_cap + 1):
        coeffs = _fit_recurrence(train, order)
        if coeffs is None:
            continue
        # Iterative O(N * order) generation from the initial `order` seed terms
        # so both training residuals (order..len(train)-1) and holdout terms are
        # genuinely validated without exponential recursion.
        generated = list(train[:order])
        total_needed = len(seq) + 5
        while len(generated) < total_needed:
            nxt = coeffs[order]
            for lag, coeff in enumerate(coeffs[:order], start=1):
                nxt += coeff * generated[-lag]
            generated.append(nxt)
        if any(generated[n] != train[n] for n in range(len(train))):
            continue
        holdout_ok = all(generated[len(train) + i] == value for i, value in enumerate(test))
        if not holdout_ok:
            continue
        predictions = [_format_fraction(generated[len(seq) + i]) for i in range(5)]
        law = f"a(n) = {_format_recurrence(coeffs, order)}"
        novelty_status, known_as, catalog_matches = _novelty(law)
        candidates.append(ConjectureCandidate(
            candidate_id=_candidate_id("linear_recurrence", law, seq),
            kind="linear_recurrence", law=law,
            coefficients=[_format_fraction(c) for c in coeffs],
            train_terms=len(train), holdout_terms=len(test),
            holdout_verified=True, predictions=predictions, status="conjecture",
            novelty_status=novelty_status, known_as=known_as,
            catalog_matches=catalog_matches,
        ))

    unique: list[ConjectureCandidate] = []
    seen: set[tuple[str, str]] = set()
    for candidate in sorted(candidates, key=lambda c: (
        0 if c.kind == "polynomial" else 1,
        len(c.coefficients),
        c.law,
    )):
        key = (candidate.kind, candidate.law)
        if key in seen:
            continue
        seen.add(key)
        unique.append(candidate)
    candidates = unique
    oeis_match: str | None = None
    int_seq = [int(v) for v in seq if v.denominator == 1]
    if len(int_seq) == len(seq):
        for prefix, desc in KNOWN_OEIS_PREFIXES:
            n_cmp = min(len(prefix), len(int_seq))
            if n_cmp >= 5 and tuple(int_seq[:n_cmp]) == prefix[:n_cmp]:
                oeis_match = desc
                break
        if oeis_match and candidates:
            from dataclasses import replace as _dc_replace
            candidates = [
                _dc_replace(c, novelty_status="known", known_as=oeis_match)
                if c.novelty_status != "known" else c
                for c in candidates
            ]

    external_novelty: dict[str, Any] = {
        "status": "not_run",
        "source": "openalex",
        "matches": [],
        "note": "External literature comparison was not requested; local registry only.",
    }
    if literature_search and candidates:
        external_novelty = _external_literature_matches(candidates[0].law)
    return {
        "success": True,
        "kind": "conjecture",
        "result_version": "experiment-result-v1",
        "input_terms": [_format_fraction(v) for v in seq],
        "train_terms": len(train),
        "holdout_terms": len(test),
        "candidates": [c.to_dict() for c in candidates],
        "candidate_count": len(candidates),
        "known_oeis_match": oeis_match,
        "status": "conjecture" if candidates else "no_law_verified",
        "novelty_status": (
            "known" if candidates and all(c.novelty_status == "known" for c in candidates)
            else "unclassified"
        ),
        "novelty_note": (
            "Registry matches are recorded; all other candidates are explicitly "
            "unclassified. No external novelty claim is made."
        ),
        "external_novelty": external_novelty,
        "measured": False,
        "hardware": False,
        "claimable": False,
        "backend": "exact-rational-cpu",
        "provider": "kubona-exact-arithmetic",
        "message": (
            "A candidate is a finite-scope conjecture with a holdout check, "
            "not a theorem or a novelty claim."
            if candidates else
            "No polynomial or affine linear recurrence survived the held-out terms."
        ),
        "error_message": "",
    }
