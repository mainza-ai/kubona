"""Server-side manuscript authoring and reproducible LaTeX builds.

This module is the bridge-side half of the publication pipeline. Go owns
identity, tenancy, persistence, evidence resolution, and signoff; this module
owns prose composition, peer review, and the LaTeX build.

Honesty contract:
  * Every number in the prose comes from the campaign projection passed in.
    There is no fallback trajectory and no decorative figure.
  * Verification prose is never emitted from a hash string. The review only
    reaches ACCEPT on a comparator verdict the Go layer resolved against the
    ledger (``live_kernel_proven`` + exactly zero sorryAx).
  * Unresolved receipts are printed as unresolved; they never earn
    reproducibility credit.
  * The build is byte-reproducible: fixed ``SOURCE_DATE_EPOCH``, pdfTeX
    date/trailer suppression, and no wall-clock or hostname in the source.
"""

from __future__ import annotations

import hashlib
import importlib.metadata as _importlib_metadata
import json
import math
import os
import platform as _platform
import re
import shutil
import signal
import subprocess
import tempfile
from pathlib import Path
from typing import Any, Dict, List, Optional, Tuple

from manuscript_datasheet import (
    CANONICAL_BY_DOI,
    CANONICAL_METHOD_REFERENCES,
    canonical_citations_for_campaign,
    format_pes_scan_label,
    normalize_doi,
    normalize_energy_delta,
    qec_ler_latex,
)

_MAX_FIGURE_BYTES = 8 * 1024 * 1024
_MAX_TOTAL_ARTIFACT_BYTES = 32 * 1024 * 1024
_MAX_BUILD_LOG = 6000
_FIGURE_NAME_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._-]*\.(png|pdf|jpg|jpeg)$")
_CITE_KEY_RE = re.compile(r"[^A-Za-z0-9_]")


def _tooling_versions() -> Dict[str, str]:
    """Best-effort tool versions for the reproducibility archive.

    Values are recorded verbatim with ``unknown`` fallbacks; a missing package
    never blocks a build.
    """
    versions: Dict[str, str] = {
        "python": _platform.python_version(),
        "bridge_commit": str(os.environ.get("KUBONA_BUILD_COMMIT") or "unknown"),
    }
    for dist in (
        "qiskit", "qiskit-aer", "qiskit-ibm-runtime", "pyscf",
        "numpy", "scipy", "stim", "pymatching", "ldpc", "highspy",
        "matplotlib", "pillow",
    ):
        try:
            versions[dist] = _importlib_metadata.version(dist)
        except Exception:
            versions[dist] = "unknown"
    # R5: record uv.lock SHA-256 when present in the container or repo root
    here = Path(__file__).resolve().parent
    for cand in (here.parent / "uv.lock", Path("/app/uv.lock")):
        try:
            if cand.is_file():
                versions["uv_lock_sha256"] = _dig(cand.read_bytes())
                break
        except OSError:
            continue
    return versions


class ManuscriptError(Exception):
    """Typed refusal: the caller maps ``code`` onto an HTTP status."""

    def __init__(self, code: str, message: str, build_log: str = ""):
        super().__init__(message)
        self.code = code
        self.message = message
        self.build_log = build_log


_DANGEROUS_TEX_RE = re.compile(
    r"\\(?:input|include|write\d*|openin|openout|read|catcode|def|edef|gdef|xdef|let|csname|immediate|special|directlua|shell|usepackage|documentclass)\b",
    re.IGNORECASE,
)
_SAFE_ENV_NAMES = r"(?:equation|align|gather|multline|eqnarray)\*?"
_SAFE_INLINE_TOKEN_RE = re.compile(
    r"(\\begin\{" + _SAFE_ENV_NAMES + r"\}[\s\S]*?\\end\{" + _SAFE_ENV_NAMES + r"\}"
    r"|\\\[[\s\S]*?\\\]"
    r"|\$(?!\s)[^$\n]+?(?<!\s)\$"
    r"|\\(?:cite|ref|eqref)\{[A-Za-z0-9_.:,-]+\}"
    r"|\\(?:textbf|emph|textit)\{[^{}\\]+\})"
)


def _safe_narrative_latex(text: str) -> str:
    """Escape plain narrative prose while preserving validated inline/display
    math, \\cite{...}/\\ref{...}, and simple formatting macros. Dangerous TeX
    primitives are always escaped verbatim."""
    if _DANGEROUS_TEX_RE.search(text):
        return _latex_escape(text)
    out: List[str] = []
    pos = 0
    for m in _SAFE_INLINE_TOKEN_RE.finditer(text):
        if m.start() > pos:
            out.append(_latex_escape(text[pos:m.start()]))
        token = m.group(0)
        if _DANGEROUS_TEX_RE.search(token):
            out.append(_latex_escape(token))
        else:
            out.append(token)
        pos = m.end()
    if pos < len(text):
        out.append(_latex_escape(text[pos:]))
    return "".join(out)


def _format_bibtex_authors(raw: str) -> str:
    """Convert comma/semicolon-separated author lists from OpenAlex/arXiv into
    valid BibTeX 'and'-delimited author names so bibtex/unsrtnat never aborts
    with 'Too many commas in name 1'."""
    s = str(raw or "").strip()
    if not s:
        return "Unknown"
    if ";" in s:
        parts = [p.strip() for p in s.split(";") if p.strip()]
        return " and ".join(parts) if parts else "Unknown"
    if " and " not in s.lower() and "," in s:
        parts = [p.strip() for p in s.split(",") if p.strip()]
        # Preserve a single "Last, First" pair; convert multi-author comma lists.
        if len(parts) > 2 or (len(parts) == 2 and (" " in parts[0] or " " in parts[1])):
            return " and ".join(parts)
    return s


def _dig(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def _latex_escape(text: str) -> str:
    """Delegate to the single canonical ASCII + Unicode LaTeX escaper."""
    from kubona.science.manuscript import _escape_latex
    return _escape_latex(text)


_CARET_EXP_RE = re.compile(r"([A-Za-z])\\textasciicircum\{\}(?:\\allowbreak\{\})?(\d+)")


def _mathify_carets(escaped: str) -> str:
    """Render x^3 as a real superscript after escaping (RT-24)."""
    return _CARET_EXP_RE.sub(
        lambda m: "\\ensuremath{" + m.group(1) + "^{" + m.group(2) + "}}", escaped
    )


def _breakable_cell(text: object) -> str:
    """Escape a short identifier for a narrow tabularx cell and add explicit
    break points. TeX neither hyphenates nor wraps \\texttt text, so a long
    unbroken name (MagicState, OpenEvolve-, weight5_bb) otherwise overruns the
    margin in the scriptsize QEC table. Alphanumeric runs longer than the
    column split every six characters; ``[[n,k,d]]`` groups stay atomic unless
    they cannot fit; every other separator admits a break."""
    raw = str(text)
    out: List[str] = []
    for part in re.findall(r"\[\[[^\]]*\]\]|[A-Za-z0-9]+|[^A-Za-z0-9\[]+", raw):
        if part.startswith("[[") and part.endswith("]]"):
            out.append(r"\allowbreak{}")
            if len(part) > 14:
                out.append(_latex_escape(part[:7]))
                out.append(r"\allowbreak{}")
                out.append(_latex_escape(part[7:]))
            else:
                out.append(_latex_escape(part))
        elif re.fullmatch(r"[A-Za-z0-9]+", part):
            while len(part) > 12:
                out.append(_latex_escape(part[:10]))
                out.append(r"\allowbreak{}")
                part = part[10:]
            out.append(_latex_escape(part))
        else:
            out.append(_latex_escape(part))
            out.append(r"\allowbreak{}")
    return _mathify_carets("".join(out))


def _fmt(value: Optional[float], digits: int = 6) -> str:
    if value is None:
        return "--"
    return f"{float(value):.{digits}f}"


def _figure_bytes(entry: Dict[str, Any]) -> Tuple[str, bytes]:
    name = str(entry.get("name") or "")
    if not _FIGURE_NAME_RE.match(name) or ".." in name or "/" in name:
        raise ManuscriptError("invalid_request", f"figure name {name!r} is not a safe PNG/PDF/JPEG name")
    import base64

    try:
        raw = base64.b64decode(str(entry.get("content_b64") or ""), validate=True)
    except Exception as exc:  # noqa: BLE001 - refuse malformed input
        raise ManuscriptError("invalid_request", f"figure {name!r} is not valid base64: {exc}") from exc
    if not raw:
        raise ManuscriptError("invalid_request", f"figure {name!r} is empty")
    if len(raw) > _MAX_FIGURE_BYTES:
        raise ManuscriptError("invalid_request", f"figure {name!r} exceeds {_MAX_FIGURE_BYTES} bytes")
    if raw.startswith(b"\x89PNG\r\n\x1a\n") or raw.startswith(b"%PDF-") or raw.startswith(b"\xff\xd8\xff"):
        return name, raw
    raise ManuscriptError("invalid_request", f"figure {name!r} is not PNG, PDF, or JPEG data")


def _campaign_rows(campaign: Dict[str, Any]) -> List[Dict[str, Any]]:
    """Every measured point, including the primary campaign measurement.

    VQE/PES folds put the primary point in ``measurement``/``notebook`` and
    other science results in ``experiments``. A manuscript that read only
    ``experiments`` would print "no measured result" for a real VQE run, so
    the primary point is promoted into the same row shape exactly once.
    """
    rows = campaign.get("experiments")
    out = [r for r in rows if isinstance(r, dict)] if isinstance(rows, list) else []
    measurement = campaign.get("measurement")
    if isinstance(measurement, dict) and bool(measurement.get("measured")) \
            and measurement.get("energy") is not None:
        job_id = str(measurement.get("job_id") or "primary")
        if not any(str(r.get("job_id") or "") == job_id for r in out):
            exact = measurement.get("fci_exact_energy", measurement.get("classical_anchor_value"))
            delta = None
            if exact is not None:
                delta = abs(float(measurement["energy"]) - float(exact)) * 1000.0
            row = {
                "job_id": job_id,
                "kind": str(measurement.get("method") or "vqe"),
                "energy": measurement.get("energy"),
                "energy_exact": exact,
                "delta": delta,
                "delta_mha": delta,
                "backend": measurement.get("backend") or measurement.get("measurement_backend"),
                "measured": True,
                "claimable": bool(measurement.get("claimable")),
            }
            for key in (
                "fci_exact_energy", "ci95_mha", "ci95_upper_delta_mha", "converged",
                "optimizer_status", "optimizer_budget_reached", "chemical_accuracy_point_estimate",
                "chemical_accuracy_statistically_bounded", "shots", "seed",
            ):
                if measurement.get(key) is not None and key not in row:
                    row[key] = measurement[key]
            if "fci_exact_energy" not in row and exact is not None:
                row["fci_exact_energy"] = exact
            out.append(row)
    return out


_NON_MEASURED_SCIENTIFIC_KINDS = frozenset({
    "krylov",
    "pes",
    "hardware_pes",
    "lattice_dynamics",
    "thermodynamic_limit",
    "conjecture",
    "conjecture_run",
    "symbolic_conjecture",
    "qec_code_eval",
    "qec_distance",
    "qec_memory_sim",
    "qec_campaign_a",
    "qec_campaign_b",
    "qec_magic_state_search",
    "codesign_run",
    "circuit_claim",
    "bio_align",
})


def _measured_rows(campaign: Dict[str, Any]) -> List[Dict[str, Any]]:
    return [r for r in _campaign_rows(campaign) if bool(r.get("measured"))]


def _reportable_rows(campaign: Dict[str, Any]) -> List[Dict[str, Any]]:
    """Every settled scientific result that belongs in the manuscript table.

    Preserves epistemic honesty: ZNE-mitigated hardware (`measured: false,
    mitigated: true`) and exact-sim/subspace/DMRG/conjecture analyses are
    included with an explicit status label instead of being silently dropped
    (W3-01 / N-02), while unmeasured VQE placeholder rows remain excluded.
    """
    out: List[Dict[str, Any]] = []
    for r in _campaign_rows(campaign):
        kind_l = str(r.get("kind") or "").strip().lower()
        if (
            bool(r.get("measured"))
            or bool(r.get("mitigated"))
            or kind_l in _NON_MEASURED_SCIENTIFIC_KINDS
        ):
            out.append(r)
    return out


def _row_status(row: Dict[str, Any]) -> str:
    kind_l = str(row.get("kind") or "").strip().lower()
    if bool(row.get("mitigated")):
        return "mitigated"
    if bool(row.get("measured")):
        return "measured"
    if kind_l == "krylov":
        return "subspace"
    if kind_l == "lattice_dynamics":
        return "exact-sim"
    if kind_l == "thermodynamic_limit":
        return "dmrg"
    if kind_l in ("conjecture", "conjecture_run", "symbolic_conjecture"):
        return "conjecture"
    if kind_l in ("qec_code_eval", "qec_distance"):
        return "proved" if str(row.get("d_kind") or "") == "proved" else "upper-bound"
    if kind_l == "qec_memory_sim":
        return "qec-sim"
    if kind_l in ("codesign_run", "circuit_claim"):
        return "exhaustive" if str(row.get("verification_method") or "") == "exhaustive" else "codesign"
    if kind_l == "bio_align":
        return "computational-lead"
    return "inferred"


def _primary_energy_row(campaign: Dict[str, Any]) -> Optional[Dict[str, Any]]:
    """Return the primary measured VQE-family row (with its full honesty flags).

    Prefers claimable rows, then the smallest |delta| anchored row. The row is
    returned intact so prose can state convergence, uncertainty, and the
    reason a point estimate is or is not claimable.
    """
    from manuscript_sections import extract_anchor_energy

    best_row: Optional[Dict[str, Any]] = None
    best_key: Optional[Tuple[int, float]] = None
    for row in _measured_rows(campaign):
        kind_l = str(row.get("kind") or "").lower().strip()
        if not (kind_l in ("vqe", "vqe_run", "geometry_optimization", "vqe_repeats") or "vqe" in kind_l):
            continue
        q = row.get("energy")
        if q is None:
            q = row.get("ground_energy", row.get("ground_state_energy"))
        c = extract_anchor_energy(row)
        try:
            if q is None or c is None:
                continue
            qf, cf = float(q), float(c)
            if not (math.isfinite(qf) and math.isfinite(cf)):
                continue
        except (TypeError, ValueError):
            continue
        d = row.get("delta_mha")
        try:
            delta = abs(float(d)) if d is not None else abs(qf - cf) * 1000.0
        except (TypeError, ValueError):
            delta = abs(qf - cf) * 1000.0
        key = (0 if bool(row.get("claimable")) else 1, delta)
        if best_key is None or key < best_key:
            best_key = key
            best_row = row
    return best_row


def _primary_point(campaign: Dict[str, Any]) -> Optional[Tuple[float, float, float]]:
    """Return (measured, exact_anchor, delta_mha) for the primary molecular point.

    Prioritizes the campaign's claimable/best anchored molecular measurement so
    a later low-shot exploratory mission step never overrides a certified
    chemical-accuracy result in the Abstract. Falls back to the notebook fold
    and measurement summary when no measured VQE-family row exists.
    """
    from manuscript_sections import extract_anchor_energy

    row = _primary_energy_row(campaign)
    if row is not None:
        q = row.get("energy")
        if q is None:
            q = row.get("ground_energy", row.get("ground_state_energy"))
        c = extract_anchor_energy(row)
        if q is not None and c is not None:
            d = row.get("delta_mha")
            delta = abs(float(d)) if d is not None else abs(float(q) - float(c)) * 1000.0
            return float(q), float(c), delta

    notebook = campaign.get("notebook") or {}
    if isinstance(notebook, dict):
        q = notebook.get("quantum_energy")
        c = notebook.get("classical_energy")
        d = notebook.get("delta_mha")
        if q is not None and c is not None and d is not None:
            return float(q), float(c), abs(float(d))
    measurement = campaign.get("measurement") or {}
    if isinstance(measurement, dict) and bool(measurement.get("measured")):
        energy = measurement.get("energy")
        anchor = measurement.get("fci_exact_energy", measurement.get("classical_anchor_value"))
        if energy is not None and anchor is not None:
            return float(energy), float(anchor), abs(float(energy) - float(anchor)) * 1000.0
    return None


def _infer_row_backend(row: Dict[str, Any]) -> str:
    b = str(row.get("backend") or row.get("requested_backend") or "").strip()
    if b and b.lower() not in ("unrecorded", "--", "none"):
        return b
    kind_l = str(row.get("kind") or "").lower().strip()
    if kind_l in ("qec_code_eval", "qec_distance"):
        return "HiGHS MILP / GF(2)"
    if kind_l in ("qec_memory_sim", "qec_campaign_b"):
        dec = str(row.get("decoder") or "").strip()
        return f"Stim + {dec.upper()}" if dec else "Stim + BP+LSD"
    if kind_l == "qec_campaign_a":
        return "OpenEvolve + MAP-Elites"
    if kind_l == "qec_magic_state_search":
        return "Exact Stabilizer Verifier"
    if kind_l == "lattice_dynamics":
        return "Exact ED (Krylov)"
    if kind_l == "thermodynamic_limit":
        return "MPS / DMRG"
    if "conjecture" in kind_l:
        return "Exact Rational PSLQ"
    if kind_l == "bio_align":
        return str(row.get("engine") or "kubona-bioalign")
    if kind_l in ("geometry_optimization", "reaction", "reaction_energy", "excited_state"):
        return "PySCF + Aer"
    return "qiskit-aer-simulator"


def _abstract(campaign: Dict[str, Any], point: Optional[Tuple[float, float, float]],
              target: str, claimable: int) -> str:
    reportable = _reportable_rows(campaign)
    if not reportable:
        return (
            f"This draft covers {target}. The campaign projection holds no measured result, "
            "so no energy, discrepancy, accuracy, or advantage claim is made. "
            "Sections below record the planned protocol and provenance requirements."
        )
    backends = sorted({_infer_row_backend(r) for r in reportable})
    measured_n = sum(1 for r in reportable if bool(r.get("measured")))
    non_measured_n = len(reportable) - measured_n
    if non_measured_n > 0:
        records_clause = (
            f"{len(reportable)} settled scientific record(s) "
            f"({measured_n} measured, {non_measured_n} simulated/proved/conjectural/non-measured)"
        )
    else:
        records_clause = f"{measured_n} measured result(s)"
    domains: List[str] = []
    kinds = {str(r.get("kind") or "").lower() for r in reportable}
    if any(k in ("vqe", "pes", "hardware_pes", "excited_state", "geometry_optimization", "reaction", "reaction_energy") for k in kinds):
        domains.append("quantum chemistry")
    if any(k.startswith("qec_") for k in kinds):
        domains.append("quantum error correction")
    if any(k in ("spin_chain", "lattice_dynamics", "thermodynamic_limit") for k in kinds):
        domains.append("quantum many-body physics")
    if any("qaoa" in k for k in kinds):
        domains.append("QAOA optimization")
    if any("conjecture" in k for k in kinds):
        domains.append("symbolic conjecture testing")
    if "bio_align" in kinds:
        domains.append("computational protein structural alignment")
    domain_s = ", ".join(domains) if domains else "quantum simulation"
    parts = [
        f"This study reports {records_clause} for {target} spanning {domain_s}, "
        "recorded through the Ed25519 hash-chained Kubona ledger."
    ]
    if point is not None:
        energy, anchor, delta = point
        primary_row = _primary_energy_row(campaign)
        if primary_row is not None:
            try:
                ci95 = float(primary_row["ci95_mha"]) if primary_row.get("ci95_mha") is not None else None
            except (TypeError, ValueError):
                ci95 = None
            if not (ci95 is not None and math.isfinite(ci95)):
                ci95 = None
            converged = primary_row.get("converged") is True
            optimizer_status = str(primary_row.get("optimizer_status") or ("converged" if converged else "unknown"))
            stat_bounded = primary_row.get("chemical_accuracy_statistically_bounded")
            if stat_bounded is None and ci95 is not None:
                stat_bounded = (delta + ci95 <= 1.6)
            point_ok = delta <= 1.6
            ci_clause = (
                f"95% shot-noise CI half-width {ci95:.3f} mHa (upper bound {delta + ci95:.3f} mHa)"
                if ci95 is not None else "95% CI not recorded"
            )
            if bool(primary_row.get("claimable")) and converged and bool(stat_bounded) and point_ok:
                qual = "chemical accuracy is met at this scale with the 95% CI inside the 1.6 mHa threshold; optimizer converged"
            elif point_ok:
                qual = (
                    "point estimate within 1.6 mHa only; not claimable: "
                    f"{ci_clause}; optimizer {optimizer_status}"
                )
            else:
                qual = (
                    "chemical accuracy is not met: "
                    f"{ci_clause}; optimizer {optimizer_status}"
                )
            parts.append(
                f"The primary anchored energy is {energy:.6f} Ha against the exact classical reference "
                f"{anchor:.6f} Ha (discrepancy {delta:.4f} mHa; {qual})."
            )
        else:
            parts.append(
                f"The primary anchored energy is {energy:.6f} Ha against the exact classical reference "
                f"{anchor:.6f} Ha (discrepancy {delta:.4f} mHa; "
                f"{'point estimate within 1.6 mHa but no convergence/CI record; not claimable' if delta <= 1.6 else 'not met'})."
            )
    qec_n = sum(1 for r in reportable if str(r.get("kind") or "").lower().startswith("qec_"))
    if qec_n > 0:
        # Exclude 0-shot MILP algebraic distance proofs from circuit-level LER;
        # format zero-error Stim runs using the 95% Rule-of-Three upper bound (< 3/N) (BRW-01).
        pos_ler_vals: List[float] = []
        zero_err_shots: List[int] = []
        for r in reportable:
            if r.get("ler") is None:
                continue
            shots_i = int(r.get("shots") or 0)
            kind_l = str(r.get("kind") or "").lower()
            if shots_i <= 0 and kind_l in ("qec_code_eval", "qec_distance"):
                continue
            ler_f = float(r["ler"])
            if ler_f > 0.0:
                pos_ler_vals.append(ler_f)
            elif shots_i > 0:
                zero_err_shots.append(shots_i)
        if zero_err_shots:
            max_zero_shots = max(zero_err_shots)
            ub = 3.0 / float(max_zero_shots)
            if pos_ler_vals and min(pos_ler_vals) < ub:
                ler_clause = f" with minimum observed circuit-level LER {min(pos_ler_vals):.4f}"
            else:
                ler_clause = f" with lowest circuit-level LER < {ub:.4f} (0/{max_zero_shots} logical errors, 95% CL)"
        elif pos_ler_vals:
            ler_clause = f" with minimum observed circuit-level LER {min(pos_ler_vals):.4f}"
        else:
            ler_clause = ""
        parts.append(f"Quantum error correction coverage comprises {qec_n} evaluation and simulation runs{ler_clause}.")
    parts.append(f"Solvers and backends: {', '.join(backends)}.")
    if claimable > 0:
        c_noun = "result carries" if claimable == 1 else "results carry"
        parts.append(
            f"{claimable} {c_noun} a scoped claimable flag anchored to its recorded backend and reference."
        )
    return " ".join(parts)


def _table_env(venue: str, tabularx_spec: str, plain_spec: str) -> tuple[str, str]:
    r"""REVTeX's tabularx interaction is broken ('Extra \or'); use a plain
    tabular with fixed-width p-columns there instead."""
    if str(venue or "").strip().lower() == "revtex4-2":
        return (r"\begin{tabular}{" + plain_spec + "}", r"\end{tabular}")
    return (r"\begin{tabularx}{\linewidth}{" + tabularx_spec + "}", r"\end{tabularx}")


def _format_system_target(row: Dict[str, Any]) -> str:
    """Concise human-readable system/target label for Table 1 (AUD-06)."""
    kind_l = str(row.get("kind") or "").lower().strip()
    mol = str(row.get("molecule_label") or row.get("label") or row.get("molecule") or "").strip()
    if kind_l in ("pes", "hardware_pes"):
        scan_label = format_pes_scan_label(row)
        if scan_label:
            return scan_label
        rmin, rmax = row.get("r_min"), row.get("r_max")
        try:
            if rmin is not None and rmax is not None:
                return f"{mol or 'PES'} PES ({float(rmin):.3f} to {float(rmax):.3f} A)"
        except (TypeError, ValueError):
            pass
    if mol.lower() == "custom" and row.get("atom"):
        # Infer molecular formula from atom coordinates if custom label was unset
        syms = [tok.split()[0] for tok in str(row["atom"]).split(";") if tok.strip()]
        if syms:
            from collections import Counter
            cnt = Counter(syms)
            mol = "".join(f"{el}{n if n > 1 else ''}" for el, n in cnt.items())
    if kind_l == "thermodynamic_limit":
        model = str(row.get("model") or "DMRG").strip()
        return f"1D {model} DMRG"
    if kind_l in ("spin_chain", "spin_chain_hardware"):
        model = str(row.get("model") or "spin").upper()
        n_s = row.get("n_sites")
        return f"1D {model} (N={int(n_s)})" if n_s is not None else f"1D {model}"
    if kind_l in ("reaction", "reaction_energy"):
        rxn = str(row.get("reaction") or row.get("name") or mol or "reaction").strip()
        return rxn
    if mol:
        asp = row.get("active_space")
        if isinstance(asp, (list, tuple)) and len(asp) == 2:
            return f"{mol} CAS({asp[0]},{asp[1]})"
        if isinstance(asp, dict) and asp.get("electrons") and asp.get("orbitals"):
            return f"{mol} CAS({asp['electrons']},{asp['orbitals']})"
        bd = row.get("bond_distance")
        if bd is not None:
            try:
                return f"{mol} ({float(bd):.3f} A)"
            except (TypeError, ValueError):
                pass
        return mol
    return str(row.get("model") or row.get("code_name") or "--").strip()


def _results_table(rows: List[Dict[str, Any]], venue: str = "article", codesign_runs: Optional[List[Dict[str, Any]]] = None) -> str:
    if not rows and not codesign_runs:
        return (
            "No measured result is present in the campaign projection. "
            "This section is intentionally empty rather than populated with a template value."
        )
    from manuscript_sections import extract_anchor_energy, short_job_id

    energy_rows: List[Dict[str, Any]] = []
    qec_rows: List[Dict[str, Any]] = []
    bio_rows: List[Dict[str, Any]] = []
    other_rows: List[Dict[str, Any]] = []

    for row in rows:
        kind_l = str(row.get("kind") or "").lower().strip()
        if kind_l == "bio_align":
            bio_rows.append(row)
        elif kind_l.startswith("qec_"):
            qec_rows.append(row)
        elif kind_l in (
            "vqe", "pes", "hardware_pes", "excited_state", "geometry_optimization",
            "reaction", "reaction_energy", "spin_chain", "spin_chain_hardware",
            "thermodynamic_limit", "krylov",
        ) or ("vqe" in kind_l):
            energy_rows.append(row)
        else:
            other_rows.append(row)

    # AUD-06: fold campaign codesign_runs into Table C if not already present as jobs
    if codesign_runs:
        existing_cs = {str(r.get("job_id") or r.get("run_id") or "") for r in other_rows if str(r.get("kind") or "").lower() in ("codesign_run", "circuit_claim")}
        for cr in codesign_runs:
            if not isinstance(cr, dict):
                continue
            rid = str(cr.get("run_id") or cr.get("id") or "")
            if rid and rid in existing_cs:
                continue
            other_rows.append({
                "job_id": rid or "--",
                "kind": "codesign_run",
                "status": "valid" if cr.get("valid") else "invalid",
                "claim_id": cr.get("claim_id") or cr.get("target") or "",
                "toffoli": cr.get("toffoli"),
                "peak_qubits": cr.get("peak_qubits") or cr.get("qubits"),
                "tq": cr.get("tq"),
                "verification_method": cr.get("verification_method") or ("exhaustive" if cr.get("valid") else "failed"),
                "backend": "codesign-verifier",
            })

    blocks: List[str] = []

    # Table A: Quantum Chemistry & Many-Body Energies
    if energy_rows:
        t = [
            r"\begin{table*}[htbp]",
            r"\centering\scriptsize",
            r"\setlength{\tabcolsep}{3.5pt}",
            _table_env(venue,
                r"@{}ll>{\raggedright\arraybackslash}Xlrr>{\raggedright\arraybackslash}X>{\raggedright\arraybackslash}X@{}",
                r"@{}llp{2.0cm}lrrp{2.2cm}p{2.2cm}@{}")[0],
            r"\toprule",
            r"Job & Protocol & System / Target & Status & Measured & Exact Ref. & $\Delta$ / Summary & Solver \\",
            r"\midrule",
        ]
        for row in energy_rows:
            kind_s = str(row.get("kind") or "--").replace("_", " ")
            kind_l = str(row.get("kind") or "").lower()
            sys_s = _breakable_cell(_format_system_target(row))
            status_s = _row_status(row)
            measured_str, exact_str, delta_str = "--", "--", "--"
            if kind_l in ("hardware_pes", "pes") and isinstance(row.get("points"), list) and row["points"]:
                pts = [p for p in row["points"] if isinstance(p, dict)]
                exact_energies: List[float] = []
                for p in pts:
                    for key in ("fci_exact_energy", "active_space_fci_energy", "energy_exact"):
                        v = p.get(key)
                        if v is not None:
                            try:
                                exact_energies.append(float(v))
                            except (TypeError, ValueError):
                                pass
                            break
                deltas = [float(p["delta_mha"]) for p in pts if p.get("delta_mha") is not None]
                measured_str = f"{len(pts)} pts"
                if exact_energies:
                    # Exact Ref. must come from exact anchors, never measured energies.
                    exact_str = f"{min(exact_energies):.4f} Ha"
                if deltas:
                    delta_str = f"max {max(deltas):.2f} mHa"
            elif kind_l == "thermodynamic_limit":
                e_site, exact_site, d_val, d_unit = normalize_energy_delta(row)
                bond = row.get("max_bond_dim")
                finite_list = row.get("finite_size")
                if isinstance(finite_list, list) and finite_list and isinstance(finite_list[-1], dict):
                    bond = bond if bond is not None else finite_list[-1].get("max_bond_dim", finite_list[-1].get("bond_dim"))
                if bond is None and row.get("bond_dim") is not None:
                    bond = row.get("bond_dim")
                measured_str = _fmt(e_site, 6)
                exact_str = _fmt(exact_site, 6)
                parts_d = []
                if d_val is not None:
                    parts_d.append(f"{_fmt(d_val, 4)} {_latex_escape(d_unit)}")
                if bond is not None:
                    parts_d.append(f"$\\chi={int(bond)}$")
                delta_str = ", ".join(parts_d) if parts_d else "--"
            else:
                measured_v, exact_v, delta_val, delta_unit = normalize_energy_delta(row)
                measured_str = _fmt(measured_v)
                exact_str = _fmt(exact_v)
                if delta_val is not None:
                    prec = 3 if delta_unit == "mHa" else 4
                    delta_str = f"{_fmt(delta_val, prec)} {_latex_escape(delta_unit)}"
                    if kind_l == "excited_state" and (row.get("gap") is not None or row.get("excitation_energy") is not None):
                        delta_str = f"gap {delta_str}"
            t.append(
                f"\\texttt{{{_latex_escape(short_job_id(str(row.get('job_id') or '--')))}}} & "
                f"{_latex_escape(kind_s)} & {sys_s} & {_latex_escape(status_s)} & "
                f"{measured_str} & {exact_str} & {delta_str} & "
                f"{_latex_escape(_infer_row_backend(row))} \\\\"
            )
        t += [
            r"\bottomrule",
            _table_env(venue, "", "")[1],
            r"\caption{Quantum chemistry (energies in Ha, discrepancies in mHa) and dimensionless many-body lattice ($J = 1$) measurements anchored to exact classical references (short IDs map to full UUIDs in Appendix~A).}",
            r"\label{tab:results-energy}",
            r"\end{table*}",
        ]
        blocks.append("\n".join(t))

    # Table B: Quantum Error Correction (Codes, Distance Proofs, Memory & Magic-State Factories)
    # Exclude degenerate k=0 stabilizer states (NEW-P0-3) from primary benchmark table.
    valid_qec_rows = [
        r for r in qec_rows
        if not bool(r.get("degenerate"))
        and str(r.get("scientific_outcome") or "").lower() != "degenerate_k0"
        and (r.get("k") is None or int(r.get("k") or 0) > 0)
    ]
    if valid_qec_rows:
        t = [
            r"\begin{table*}[htbp]",
            r"\centering\scriptsize",
            r"\setlength{\tabcolsep}{4pt}",
            _table_env(venue,
                r"@{}ll>{\raggedright\arraybackslash}X>{\raggedright\arraybackslash}X>{\raggedright\arraybackslash}X>{\raggedright\arraybackslash}X@{}",
                r"@{}llp{2.4cm}p{2.4cm}p{2.4cm}p{2.4cm}@{}")[0],
            r"\toprule",
            r"Job & QEC Protocol & Code / Schedule & Primary Metric & Verification / Detail & Solver \\",
            r"\midrule",
        ]
        for row in valid_qec_rows:
            kind_s = str(row.get("kind") or "--").replace("qec_", "").replace("_", " ")
            kind_l = str(row.get("kind") or "").lower()
            code_lbl = str(row.get("code_name") or row.get("best_schedule") or row.get("model") or "--")
            n_q, k_q, d_q = row.get("n"), row.get("k"), row.get("d")
            metric_s, detail_s = "--", "--"
            if kind_l in ("qec_code_eval", "qec_distance"):
                if n_q is not None and k_q is not None:
                    metric_s = f"$[[{int(n_q)},{int(k_q)},{d_q if d_q is not None else '?'}]]$"
                fom_v = row.get("fom")
                d_kind = "PROVED" if str(row.get("d_kind") or "") == "proved" else "UPPER BOUND"
                detail_s = f"FOM {float(fom_v):.2f} ({d_kind})" if fom_v is not None else d_kind
            elif kind_l == "qec_memory_sim":
                ler_v, ci_lo, ci_hi = row.get("ler"), row.get("ci_low"), row.get("ci_high")
                metric_s = f"LER {qec_ler_latex(ler_v, row.get('shots'))}" if ler_v is not None else "--"
                zero_error = ler_v is not None and float(ler_v) <= 0.0 and int(row.get("shots") or 0) > 0
                if not zero_error and ci_lo is not None and ci_hi is not None:
                    metric_s += f" [{float(ci_lo):.4f}, {float(ci_hi):.4f}]"
                d_circ = row.get("d_circ")
                lat_us = row.get("decoder_latency_us")
                bits = []
                decoder = str(row.get("decoder") or "").strip()
                if decoder:
                    bits.append(_latex_escape(decoder))
                if d_circ is not None:
                    bits.append(f"$d_{{\\mathrm{{circ}}}}={int(d_circ)}$")
                if lat_us is not None:
                    bits.append(f"{float(lat_us):.1f} $\\mu$s/shot")
                detail_s = ", ".join(bits) if bits else "--"
            elif kind_l == "qec_campaign_b":
                ler_v = row.get("ler", row.get("energy"))
                metric_s = f"LER {qec_ler_latex(ler_v, row.get('shots'))}" if ler_v is not None else "--"
                p_val = row.get("p_physical", row.get("physical_error_rate"))
                detail_s = f"$p={float(p_val):.4g}$" if p_val is not None else "schedule sweep"
            elif kind_l == "qec_campaign_a":
                if n_q is not None and k_q is not None:
                    metric_s = f"$[[{int(n_q)},{int(k_q)},{d_q if d_q is not None else '?'}]]$"
                ev_n = row.get("evaluations")
                detail_s = f"{int(ev_n)} evaluations" if ev_n is not None else "evolved"
            elif kind_l == "qec_magic_state_search":
                if n_q is not None and k_q is not None:
                    metric_s = f"$[[{int(n_q)},{int(k_q)},{d_q if d_q is not None else '?'}]]$"
                g_v = row.get("gamma")
                v_s = "verified triorthogonal" if row.get("verified") else "unverified (non-triorthogonal)"
                detail_s = f"$\\gamma={float(g_v):.3f}$ ({v_s})" if g_v is not None else v_s
            code_cell = _breakable_cell(code_lbl)
            t.append(
                f"\\texttt{{{_latex_escape(short_job_id(str(row.get('job_id') or '--')))}}} & "
                f"{_latex_escape(kind_s)} & {code_cell} & "
                f"{metric_s} & {detail_s} & {_latex_escape(_infer_row_backend(row))} \\\\"
            )
        t += [
            r"\bottomrule",
            _table_env(venue, "", "")[1],
            r"\caption{Quantum error correction code evaluations, MILP distance proofs, Stim circuit-level memory simulations, and magic-state factory benchmarks.}",
            r"\label{tab:results-qec}",
            r"\end{table*}",
        ]
        blocks.append("\n".join(t))

    # Table D: Computational Protein Structural Alignment (BioAlign, non-claimable)
    if bio_rows:
        t = [
            r"\begin{table*}[htbp]",
            r"\centering\scriptsize",
            r"\setlength{\tabcolsep}{4pt}",
            _table_env(venue,
                r"@{}l>{\raggedright\arraybackslash}Xllll>{\raggedright\arraybackslash}X@{}",
                r"@{}lp{3.2cm}llllp{2.4cm}@{}")[0],
            r"\toprule",
            r"Job & Pair (Query $\to$ Target) & Mode & TM (Q/T) & lDDT / RMSD (\AA) & Aligned (Id) & Epistemic Status \\",
            r"\midrule",
        ]
        for row in bio_rows:
            best = row.get("best") if isinstance(row.get("best"), dict) else {}
            q_id = str((row.get("query") or {}).get("id") or best.get("query_id") or row.get("query_id") or "query") if isinstance(row.get("query"), dict) else str(row.get("query_id") or "query")
            t_id = str(best.get("target_id") or row.get("best_target") or row.get("model") or "--")
            amode = str(best.get("alignment_mode_used") or row.get("alignment_mode") or row.get("bio_align_mode") or row.get("mode") or "rigid")
            tm_q = best.get("tm_score_query", best.get("tm_score", row.get("tm_score")))
            tm_t = best.get("tm_score_target", row.get("tm_score_target"))
            lddt = best.get("lddt_ca", row.get("lddt_ca"))
            rmsd = best.get("rmsd", row.get("rmsd"))
            aln_n = best.get("aligned_residues", row.get("aligned_residues"))
            seq_id = best.get("sequence_identity", row.get("sequence_identity"))
            if tm_q is not None and tm_t is not None:
                tm_str = f"{_fmt(tm_q, 4)} / {_fmt(tm_t, 4)}"
            elif tm_q is not None:
                tm_str = f"{_fmt(tm_q, 4)}"
            else:
                tm_str = "--"
            lr_str = f"{_fmt(lddt, 3)} / {_fmt(rmsd, 3)}" if lddt is not None else f"-- / {_fmt(rmsd, 3)}"
            if aln_n is not None and seq_id is not None:
                ai_str = f"{int(aln_n)} ({float(seq_id)*100:.1f}\\%)"
            elif aln_n is not None:
                ai_str = f"{int(aln_n)}"
            else:
                ai_str = "--"
            t.append(
                f"\\texttt{{{_latex_escape(short_job_id(str(row.get('job_id') or '--')))}}} & "
                f"{_breakable_cell(f'{q_id} -> {t_id}')} & {_latex_escape(amode)} & "
                f"{tm_str} & {lr_str} & {ai_str} & computational lead (claimable=false) \\\\"
            )
        t += [
            r"\bottomrule",
            _table_env(venue, "", "")[1],
            r"\caption{Computational protein structural alignment observations (BioAlign). All rows carry \texttt{claimable=false} and \texttt{experimental\_validation=not\_assessed}; structural similarity is a computational lead, not confirmed homology or experimental discovery.}",
            r"\label{tab:results-bioalign}",
            r"\end{table*}",
        ]
        blocks.append("\n".join(t))

    # Table C: Combinatorial Optimization (QAOA), Quench Dynamics, Co-Design & Symbolic Conjecture
    if other_rows:
        t = [
            r"\begin{table*}[htbp]",
            r"\centering\scriptsize",
            r"\setlength{\tabcolsep}{4pt}",
            _table_env(venue,
                r"@{}ll>{\raggedright\arraybackslash}Xll>{\raggedright\arraybackslash}X>{\raggedright\arraybackslash}X@{}",
                r"@{}llp{3cm}llp{2.4cm}p{2.4cm}@{}")[0],
            r"\toprule",
            r"Job & Protocol & Status & Primary Result & Reference / Bound & Summary & Solver \\",
            r"\midrule",
        ]
        for row in other_rows:
            kind_s = str(row.get("kind") or "--").replace("_", " ")
            kind_l = str(row.get("kind") or "").lower()
            status_s = _row_status(row)
            measured_str, exact_str, delta_str = "--", "--", "--"
            if "qaoa" in kind_l:
                mv = row.get("measured_cut", row.get("energy"))
                ev = extract_anchor_energy(row)
                measured_str = _fmt(mv, 4)
                exact_str = _fmt(ev, 4)
                rv = row.get("approximation_ratio")
                if rv is not None:
                    extras: List[str] = []
                    if row.get("shots") is not None:
                        extras.append(f"shot-sampled {int(row['shots'])} sh")
                    if row.get("cut_value_exact") is not None:
                        extras.append(f"exact opt. {_fmt(row['cut_value_exact'], 4)}")
                    opt = row.get("optimizer") if isinstance(row.get("optimizer"), dict) else {}
                    opt_status_raw = str(row.get("optimizer_status") or opt.get("status") or "")
                    if row.get("converged") is False or opt_status_raw == "max_iterations" or row.get("optimizer_budget_reached") is True:
                        opt_status = opt_status_raw.replace("_", " ") or "non-converged"
                        evals = row.get("optimizer_evaluations", opt.get("evaluations"))
                        maxit = row.get("optimizer_max_iterations", opt.get("max_iterations"))
                        if evals is not None and maxit is not None:
                            extras.append(f"optimizer {opt_status} {int(evals)}/{int(maxit)}")
                        else:
                            extras.append(f"optimizer {opt_status}")
                    suffix = f" ({'; '.join(extras)})" if extras else ""
                    delta_str = f"{_fmt(rv, 4)} ratio{suffix}"
                else:
                    delta_str = "--"
            elif kind_l == "lattice_dynamics":
                # AUD-06: report post-quench energy (or final-time energy), never pre-quench initial energy
                post_e = row.get("energy_post_quench", row.get("post_quench_energy", row.get("energy_final")))
                times_list = row.get("times")
                if post_e is None and isinstance(times_list, list) and times_list and isinstance(times_list[-1], dict):
                    post_e = times_list[-1].get("energy", row.get("energy_initial"))
                if post_e is None:
                    post_e = row.get("energy_initial")
                measured_str = _fmt(post_e, 4)
                if isinstance(times_list, list) and times_list:
                    le_vals = [float(x["loschmidt_echo"]) for x in times_list if isinstance(x, dict) and x.get("loschmidt_echo") is not None]
                    zz_vals = [float(x["zz_correlator_mean"]) for x in times_list if isinstance(x, dict) and x.get("zz_correlator_mean") is not None]
                    if le_vals:
                        max_rev = max(le_vals[1:]) if len(le_vals) > 1 else le_vals[0]
                        exact_str = f"min $L={min(le_vals):.3f}$, rev {max_rev:.3f}"
                    if zz_vals:
                        delta_str = f"mean $\\langle ZZ\\rangle={sum(zz_vals)/len(zz_vals):.3f}$"
            elif kind_l in ("codesign_run", "circuit_claim"):
                t_cnt, q_cnt, tq_v = row.get("toffoli"), row.get("peak_qubits"), row.get("tq")
                if t_cnt is not None and q_cnt is not None:
                    measured_str = f"{int(t_cnt)}T $\\times$ {int(q_cnt)}Q"
                if tq_v is not None and float(tq_v) < 1e15:
                    exact_str = f"TQ={int(tq_v)}"
                else:
                    exact_str = "invalid" if str(row.get("status") or "").lower() == "invalid" else "--"
                vm = str(row.get("verification_method") or "")
                claim_lbl = str(row.get("claim_id") or "").strip()
                lbl_prefix = f"{_latex_escape(claim_lbl)}: " if claim_lbl else ""
                delta_str = lbl_prefix + ("exhaustive ($\\varepsilon=0$)" if vm == "exhaustive" else _latex_escape(vm or "verified"))
            elif "conjecture" in kind_l:
                measured_str = _latex_escape(str(row.get("status") or row.get("verdict") or row.get("novelty_status") or "evaluated"))
                law = row.get("law") or row.get("expression") or row.get("best_law")
                best_obj = None
                if not law:
                    for list_key in ("laws", "candidates", "candidate_laws"):
                        items = row.get(list_key)
                        if isinstance(items, list) and items:
                            first = items[0]
                            if isinstance(first, dict):
                                best_obj = first
                                law = first.get("formula") or first.get("expression") or first.get("equation") or first.get("law")
                            elif isinstance(first, str) and first.strip():
                                law = first.strip()
                            if law:
                                break
                hv = row.get("holdout_verified")
                if hv is None and isinstance(best_obj, dict):
                    hv = best_obj.get("holdout_verified")
                h_pass = row.get("holdout_passed") or (best_obj.get("holdout_passed") if isinstance(best_obj, dict) else None)
                h_tot = row.get("holdout_total") or (best_obj.get("holdout_total") if isinstance(best_obj, dict) else None)
                if h_pass is not None and h_tot is not None:
                    exact_str = f"{int(h_pass)}/{int(h_tot)} holdout"
                elif hv is True:
                    exact_str = "holdout verified"
                delta_str = _latex_escape(str(law)[:56]) if law else "no law found"
            t.append(
                f"\\texttt{{{_latex_escape(short_job_id(str(row.get('job_id') or '--')))}}} & "
                f"{_latex_escape(kind_s)} & {_latex_escape(status_s)} & "
                f"{measured_str} & {exact_str} & {delta_str} & "
                f"{_latex_escape(_infer_row_backend(row))} \\\\"
            )
        t += [
            r"\bottomrule",
            _table_env(venue, "", "")[1],
            r"\caption{Combinatorial optimization (QAOA; primary cut values are shot-sampled over the recorded shots and Reference / Bound is the exact classical optimal cut, with exact optimized-state expectations and optimizer budgets reported in the Summary and narrative), non-equilibrium quench dynamics, circuit co-design, and symbolic conjecture benchmarks.}",
            r"\label{tab:results-other}",
            r"\end{table*}",
        ]
        blocks.append("\n".join(t))

    return "\n\n".join(blocks)


def _figures_section(figures: List[Tuple[str, bytes]], captions: Optional[Dict[str, str]] = None) -> str:
    if not figures:
        return "This draft declares no figure. Figures are caller-supplied measured artifacts."
    captions = captions or {}
    out = []
    for idx, (name, _) in enumerate(figures, 1):
        cap = captions.get(name) or name
        slug = re.sub(r"[^a-zA-Z0-9_-]+", "-", Path(name).stem)
        out.append(r"\begin{figure}[tbp]")
        out.append(r"\centering")
        out.append(rf"\includegraphics[width=0.9\linewidth]{{figures/{name}}}")
        out.append(rf"\caption{{{_safe_narrative_latex(cap)}}}")
        out.append(rf"\label{{fig:{slug}}}")
        out.append(r"\end{figure}")
    return "\n".join(out)


_MAX_LISTED_RECEIPTS = 40


def _evidence_section(evidence: Dict[str, Any]) -> str:
    resolved = [str(x) for x in evidence.get("resolved_receipts") or []]
    unresolved = [str(x) for x in evidence.get("unresolved_receipts") or []]
    omitted = 0
    if len(resolved) > _MAX_LISTED_RECEIPTS:
        omitted = len(resolved) - _MAX_LISTED_RECEIPTS
        resolved = resolved[:_MAX_LISTED_RECEIPTS]
    lines = []
    if resolved:
        receipt_items = ", ".join(
            r"\texttt{\footnotesize\seqsplit{" + _latex_escape(x) + "}}" for x in resolved
        )
        lines.append(
            r"{\raggedright The following provenance receipts were resolved against ledger records "
            + f"({len(resolved)} total): "
            + receipt_items
            + r".\par}"
        )
    else:
        lines.append("No provenance receipt was resolved against the ledger for this draft.")
    if omitted:
        lines.append(
            f"{omitted} further resolved receipt(s) are omitted here; the signed "
            "experiment export carries the complete list."
        )
    if unresolved:
        lines.append(
            "The following supplied references did NOT resolve and earn no credit: "
            + ", ".join(rf"\texttt{{\seqsplit{{{_latex_escape(x)}}}}}" for x in unresolved) + "."
        )
    if evidence.get("lean_proof_verified") and evidence.get("lean_proof_hash"):
        lines.append(
            "A comparator-linked Lean 4 kernel proof was attested for hash "
            rf"\texttt{{\seqsplit{{{_latex_escape(str(evidence.get('lean_proof_hash')))}}}}} "
            "with exactly zero \\texttt{sorryAx}."
        )
    else:
        lines.append(
            "No comparator-linked Lean 4 kernel proof was found. Formal verification is "
            r"\textbf{unverified} in this draft; no theorem-prover claim is made."
        )
    return "\n\n".join(lines)


def _limitations(claimable: int, figures_count: int = 0) -> str:
    claim_clause = (
        f"{claimable} {'result carries' if claimable == 1 else 'results carry'} an explicit claimable "
        "flag scoped strictly to the recorded classical anchor and backend."
        if claimable > 0
        else "No result in this draft carries a claimable discovery flag; all rows are "
        "reported as empirical benchmarks against their recorded classical anchors."
    )
    fig_clause = (
        f"All {figures_count} embedded {'figure is' if figures_count == 1 else 'figures are'} "
        "deterministically synthesized from settled ledger rows and bound by SHA-256 in the artifact bundle."
        if figures_count > 0
        else "All quantitative statements in this draft are bound to settled ledger rows."
    )
    return (
        "This study does not claim quantum advantage, universal scalability, or hardware performance "
        f"beyond the recorded operating points. {claim_clause} Results measured on classical simulators "
        "provide algorithmic upper bounds and are never conflated with physical QPU hardware evidence; "
        f"hardware executions carry their provider job ID, calibration snapshot, and OpenQASM checksum. {fig_clause}"
    )


def _load_brand_logo() -> Optional[bytes]:
    """Load the Milimo/Kubona brand logo PNG for PDF/HTML documentation headers."""
    here = Path(__file__).resolve().parent
    candidates = [
        here / "assets" / "milimo_kubona_logo.png",
        here.parent.parent / "assets" / "milimo_kubona_logo.png",
        here / "assets" / "milimo_logo.png",
        here.parent.parent / "assets" / "milimo_logo.png",
    ]
    for p in candidates:
        try:
            if p.is_file():
                raw = p.read_bytes()
                if raw.startswith(b"\x89PNG\r\n\x1a\n"):
                    return raw
        except OSError:
            continue
    return None


def _new_manuscript(*, manuscript_id: str, title: str, authors: List[str],
                    abstract: str, sections: List[Any],
                    bibtex_entries: Dict[str, str],
                    figures: List[Tuple[str, bytes]],
                    document_type: str = "academic_preprint",
                    subtitle: Optional[str] = None,
                    keywords: Optional[List[str]] = None,
                    date_str: Optional[str] = None,
                    layout_profile: str = "single",
                    venue_template: str = "article",
                    structured_authors: Optional[List[Dict[str, Any]]] = None,
                    lean4_proof_hash: Optional[str] = None,
                    reviews: Optional[List[Any]] = None):
    """Build the in-memory manuscript with plain prose escaped exactly once."""
    from kubona.science.manuscript import ScientificManuscript

    return ScientificManuscript(
        manuscript_id=manuscript_id,
        title=_latex_escape(title),
        authors=[_latex_escape(a) for a in authors],
        abstract=_safe_narrative_latex(abstract),
        sections=sections,
        bibtex_entries=bibtex_entries,
        figures={name: raw for name, raw in figures},
        document_type=document_type,
        subtitle=_latex_escape(subtitle) if subtitle else None,
        keywords=list(keywords or []),
        brand_logo_bytes=_load_brand_logo(),
        date_str=date_str,
        layout_profile=layout_profile,
        venue_template=venue_template,
        structured_authors=list(structured_authors or []),
        lean4_proof_hash=lean4_proof_hash,
        reviews=list(reviews or []),
    )


def _format_epoch_date(epoch: int) -> Optional[str]:
    if epoch and epoch > 0:
        from datetime import datetime, timezone
        return datetime.fromtimestamp(int(epoch), tz=timezone.utc).strftime("%B %d, %Y")
    return None


def _compute_empirical_grounding(rows: List[Dict[str, Any]], point: Optional[Tuple[float, float, float]]) -> float:
    """Domain-aware empirical grounding score across chemistry, QEC, QAOA, and DMRG."""
    if not rows:
        return 5.0
    scores: List[float] = []
    # Chemistry/Energy anchor accuracy (count best chemical-accuracy or bounded energy jobs)
    if point is not None:
        d = abs(point[2])
        scores.append(9.5 if d <= 1.6 else (8.5 if d <= 5.0 else (8.0 if d <= 20.0 else 7.0)))
    # QEC MILP distance proofs & Stim memory CIs
    qec_proved = [r for r in rows if str(r.get("d_kind") or "") == "proved" or (str(r.get("kind") or "").lower() == "qec_magic_state_search" and bool(r.get("verified")))]
    qec_ci = [r for r in rows if r.get("ler") is not None and r.get("ci_low") is not None and r.get("ci_high") is not None]
    if qec_proved:
        scores.append(9.5)
    if qec_ci:
        scores.append(9.0)
    # QAOA with exact classical cut / ratio CI
    qaoa_anchored = [r for r in rows if "qaoa" in str(r.get("kind") or "").lower() and r.get("approximation_ratio") is not None]
    if qaoa_anchored:
        scores.append(9.0 if any(r.get("ratio_ci95") for r in qaoa_anchored) else 8.5)
    # DMRG / Exact ED
    mb_exact = [r for r in rows if str(r.get("kind") or "").lower() in ("thermodynamic_limit", "lattice_dynamics")]
    if mb_exact:
        scores.append(9.0)
    if not scores:
        return 8.0
    return round(sum(scores) / len(scores), 2)


def _revtex_table_compat(tex: str) -> str:
    """REVTeX 4.2 conflicts with array/tabularx in current TeX Live; rewrite
    every tabularx environment to a core tabular with fixed p-columns."""
    import re

    def replace_begin(match: "re.Match[str]") -> str:
        spec = match.group(1)
        spec = spec.replace(r">{\raggedright\arraybackslash}", "")
        spec = spec.replace("X", r"p{2.6cm}")
        return r"\begin{tabular}{" + spec + "}"

    tex = re.sub(r"\\begin\{tabularx\}\{\\linewidth\}\{([^\n]*)\}",
                 replace_begin, tex)
    return tex.replace(r"\end{tabularx}", r"\end{tabular}")


def compose(req: Dict[str, Any]) -> Dict[str, Any]:
    """Compose a manuscript draft and (optionally) build it.

    ``req`` is the JSON contract sent by the Go API. The response is the
    stored draft plus, when ``build`` is true, the artifact bytes and hashes.
    """
    from kubona.science.manuscript import (
        ManuscriptGenerator,
        ManuscriptSection,
        ReviewEvidence,
    )

    campaign = req.get("campaign") or {}
    if not isinstance(campaign, dict):
        raise ManuscriptError("invalid_request", "campaign must be an object")
    evidence = req.get("evidence") or {}
    if not isinstance(evidence, dict):
        raise ManuscriptError("invalid_request", "evidence must be an object")

    from manuscript_figures import generate_campaign_figures
    from manuscript_sections import (
        build_appendix_provenance,
        build_conclusions_section,
        build_discussion_section,
        build_dossier_certification_section,
        build_economics_governance_section,
        build_keywords,
        build_methods_section,
        build_related_work_section,
        build_results_narrative,
        build_statistical_audit_section,
        infer_target_system,
    )

    doc_type = str(req.get("document_type") or "academic_preprint").strip().lower()
    if doc_type not in ("academic_preprint", "white_paper", "discovery_dossier", "technical_report"):
        doc_type = "academic_preprint"
    layout_profile = str(req.get("layout_profile") or "single").strip().lower()
    if layout_profile not in ("single", "twocolumn"):
        layout_profile = "single"
    subtitle = str(req.get("subtitle") or "").strip() or None
    section_overrides = req.get("section_overrides") if isinstance(req.get("section_overrides"), dict) else {}
    raw_structured_authors = req.get("structured_authors") if isinstance(req.get("structured_authors"), list) else []
    structured_authors = [a for a in raw_structured_authors if isinstance(a, dict) and str(a.get("name") or "").strip()]

    measured = _measured_rows(campaign)
    reportable = _reportable_rows(campaign)
    target = infer_target_system(req, campaign, reportable)
    session_title = str(req.get("session_title") or campaign.get("session_title") or campaign.get("title") or "").strip()
    kinds_set = {str(r.get("kind") or "").lower() for r in reportable}
    domain_buckets = set()
    if any(k in ("vqe", "pes", "hardware_pes", "excited_state", "geometry_optimization", "reaction", "reaction_energy") for k in kinds_set):
        domain_buckets.add("chemistry")
    if any(k.startswith("qec_") for k in kinds_set):
        domain_buckets.add("qec")
    if any(k in ("spin_chain", "lattice_dynamics", "thermodynamic_limit") for k in kinds_set):
        domain_buckets.add("manybody")
    if any("qaoa" in k for k in kinds_set):
        domain_buckets.add("qaoa")
    if any("conjecture" in k for k in kinds_set):
        domain_buckets.add("symbolic")
    if "bio_align" in kinds_set:
        domain_buckets.add("bio")
    default_title = (
        session_title
        if session_title and len(domain_buckets) > 1
        else (
            f"Computational structural alignment for {target}"
            if domain_buckets == {"bio"}
            else f"Measured results for {target}"
        )
    )
    title = str(req.get("title") or default_title).strip()
    if not title:
        raise ManuscriptError("invalid_request", "title is empty")
    authors = [str(a).strip() for a in (req.get("authors") or []) if str(a).strip()]
    if not authors:
        authors = ["Kubona Operator"]

    claimable = sum(1 for r in measured if bool(r.get("claimable")))
    point = _primary_point(campaign)
    abstract = str(req.get("abstract") or "").strip() or _abstract(campaign, point, target, claimable)
    keywords = build_keywords(target, reportable, doc_type)

    citations: List[Dict[str, Any]] = []
    used_keys: set[str] = set()
    seen_dois: Dict[str, int] = {}
    seen_arxiv: Dict[str, int] = {}
    seen_titles: Dict[str, int] = {}
    canonical_by_lower = {k.lower(): k for k in CANONICAL_METHOD_REFERENCES}

    def _extract_arxiv(entry_d: Dict[str, Any]) -> str:
        for field_name in ("arxiv_id", "key", "doi", "url", "id"):
            s = str(entry_d.get(field_name) or "").strip()
            if not s:
                continue
            m = re.search(r"(?:arxiv\.org/(?:abs|pdf)/|arxiv:|10\.48550/arxiv\.)([0-9]{4}\.[0-9]{4,5}(?:v\d+)?)", s, re.IGNORECASE)
            if m:
                return m.group(1)
        return ""

    def _norm_title(t: str) -> str:
        return re.sub(r"[^a-z0-9]+", "", str(t or "").lower())

    def _merge_citation(existing: Dict[str, Any], incoming: Dict[str, Any]) -> None:
        for fk in ("title", "authors", "year", "doi", "journal", "venue", "volume", "pages", "url", "arxiv_id", "claim_id"):
            if not existing.get(fk) and incoming.get(fk):
                existing[fk] = incoming[fk]

    raw_citations = list(req.get("citations") or [])
    if not raw_citations and reportable:
        raw_citations = canonical_citations_for_campaign(reportable)
    for entry in raw_citations:
        if not isinstance(entry, dict):
            continue
        norm_d = normalize_doi(str(entry.get("doi") or ""))
        arxiv_raw = _extract_arxiv(entry)
        arxiv_base = re.sub(r"v\d+$", "", arxiv_raw.lower()) if arxiv_raw else ""
        norm_t = _norm_title(str(entry.get("title") or ""))

        # Match canonical entry by key (case-insensitive) BEFORE title-deduping so
        # distinct canonical papers (e.g. Kandala2017, Peruzzo2014, Kim2023) passed
        # with placeholder titles are never collapsed into one another.
        raw_key = str(entry.get("key") or entry.get("doi") or entry.get("title") or "")
        cand = _CITE_KEY_RE.sub("_", raw_key).strip("_")[:64]
        canonical_key = canonical_by_lower.get(cand.lower())
        doi_canonical_key = CANONICAL_BY_DOI.get(norm_d) if norm_d else None

        # AUD-03: Deduplicate identical works by normalized DOI, arXiv ID, or title
        # BEFORE assigning any _2 suffix so duplicate [1]..[N] entries never appear.
        dup_idx: Optional[int] = None
        if norm_d and norm_d in seen_dois:
            dup_idx = seen_dois[norm_d]
        elif arxiv_base and arxiv_base in seen_arxiv:
            dup_idx = seen_arxiv[arxiv_base]
        elif canonical_key is None and len(norm_t) >= 16 and norm_t in seen_titles:
            dup_idx = seen_titles[norm_t]
        if dup_idx is not None:
            _merge_citation(citations[dup_idx], entry)
            continue

        if canonical_key is None and doi_canonical_key is not None and doi_canonical_key in used_keys:
            # Already have the canonical entry under its canonical key -> merge into it.
            for existing in citations:
                if existing["key"] == doi_canonical_key:
                    _merge_citation(existing, entry)
                    break
            continue

        if canonical_key is not None:
            if canonical_key in used_keys:
                for existing in citations:
                    if existing["key"] == canonical_key:
                        _merge_citation(existing, entry)
                        break
                continue
            key = canonical_key
        else:
            # Clean arXiv URLs into canonical cite keys (arxiv_1704_05018v2 instead of http___arxiv_org_abs_...)
            if arxiv_raw and ("http" in raw_key.lower() or "arxiv.org" in raw_key.lower() or not raw_key.strip()):
                key = f"arxiv_{_CITE_KEY_RE.sub('_', arxiv_raw).strip('_')}"[:64]
            else:
                key = cand
            if not key:
                continue
            base = key
            n = 2
            while key in used_keys:
                suffix = f"_{n}"
                key = f"{base[:64 - len(suffix)]}{suffix}"
                n += 1

        used_keys.add(key)
        merged_entry = {**entry, "key": key}
        if doi_canonical_key and doi_canonical_key in CANONICAL_METHOD_REFERENCES:
            # Enrich missing journal/volume/pages from the canonical peer-reviewed entry
            canon_bib = CANONICAL_METHOD_REFERENCES[doi_canonical_key]
            for fld in ("journal", "volume", "pages"):
                if not merged_entry.get(fld):
                    m_fld = re.search(rf"\b{fld}\s*=\s*\{{([^}}]+)\}}", canon_bib, re.IGNORECASE)
                    if m_fld:
                        merged_entry[fld] = m_fld.group(1).strip()
        if arxiv_raw and not merged_entry.get("arxiv_id"):
            merged_entry["arxiv_id"] = arxiv_raw
        idx_new = len(citations)
        citations.append(merged_entry)
        if norm_d:
            seen_dois[norm_d] = idx_new
        if arxiv_base:
            seen_arxiv[arxiv_base] = idx_new
        if len(norm_t) >= 16:
            seen_titles[norm_t] = idx_new
    # W4-03: canonicalize citation order by sanitized BibTeX key so create and
    # SQL ORDER BY cite_key rebuilds always produce identical content hashes.
    citations.sort(key=lambda c: c["key"])
    cite_keys = [c["key"] for c in citations]

    figures: List[Tuple[str, bytes]] = []
    auto_generated_figures: List[Dict[str, str]] = []
    figure_captions: Dict[str, str] = {}
    seen = set()
    for entry in req.get("figures") or []:
        if not isinstance(entry, dict):
            raise ManuscriptError("invalid_request", "each figure must be an object")
        name, raw = _figure_bytes(entry)
        if name in seen:
            raise ManuscriptError("invalid_request", f"duplicate figure name {name!r}")
        seen.add(name)
        figures.append((name, raw))
        if entry.get("caption"):
            figure_captions[name] = str(entry["caption"])
    auto_figures = req.get("auto_figures")
    if auto_figures is None:
        auto_figures = True
    if bool(auto_figures) and reportable:
        circuit_samples = req.get("circuit_samples") if isinstance(req.get("circuit_samples"), dict) else None
        for fname, fbytes, fcap in generate_campaign_figures(reportable, circuit_samples=circuit_samples):
            if fname not in seen:
                seen.add(fname)
                figures.append((fname, fbytes))
                figure_captions[fname] = fcap
                auto_generated_figures.append({
                    "name": fname,
                    "content_b64": _b64(fbytes),
                    "caption": fcap,
                })
    figure_sha = [_dig(raw) for _, raw in figures]

    goal_raw = str(campaign.get("research_goal") or "").strip().rstrip(".")
    target_esc = _latex_escape(target)
    if goal_raw and goal_raw.lower() != target.lower():
        goal_clause = f" The session research objective is: {_latex_escape(goal_raw)}."
    else:
        goal_clause = ""
    intro = (
        f"We report a ledger-grounded computational investigation of {target_esc}.{goal_clause} "
        "Every quantitative measurement in this manuscript is folded directly from settled jobs in "
        "the Kubona ledger and evaluated against exact classical solvers or algebraic verifiers; "
        "Appendix~A and Appendix~B archive complete job provenance, calibration snapshots, and datasheets."
    )
    if cite_keys:
        intro += " Grounded literature considered in this work includes " + ", ".join(rf"\cite{{{k}}}" for k in cite_keys) + "."

    def _override_narrative(slug: str, default_tex: str, *aliases: str) -> str:
        for key in (slug, *aliases):
            custom = section_overrides.get(key)
            if isinstance(custom, str) and custom.strip():
                return _safe_narrative_latex(custom.strip())
        return default_tex

    intro = _override_narrative("introduction", intro)
    related_work = _override_narrative("related_work", build_related_work_section(citations, reportable))
    methods = _override_narrative("methods", build_methods_section(campaign, reportable, doc_type), "methodology")

    results_parts = []
    narrative = build_results_narrative(reportable, campaign)
    if narrative:
        results_parts.append(narrative)
    codesign_runs = campaign.get("codesign_runs") if isinstance(campaign.get("codesign_runs"), list) else None
    results_parts.append(_results_table(
        reportable,
        str(req.get("venue_template") or (evidence.get("_scholarly") or {}).get("venue_template") or "article"),
        codesign_runs=codesign_runs,
    ))
    if figures:
        results_parts.append(_figures_section(figures, figure_captions))
    results = "\n\n".join(results_parts)

    statistical_audit = build_statistical_audit_section(campaign)
    discussion = _override_narrative("discussion", build_discussion_section(reportable, campaign, doc_type))
    limitations = _override_narrative("limitations", _limitations(claimable, len(figures)))
    conclusions = _override_narrative("conclusions", build_conclusions_section(reportable, campaign, target, doc_type))
    appendix_prov = build_appendix_provenance(reportable)

    from manuscript_datasheet import (
        build_data_availability_section,
        build_experiment_datasheet_section,
        build_scholarly_declarations_section,
        build_zne_and_uncertainty_section,
    )

    zne_unc_tex = build_zne_and_uncertainty_section(reportable)

    # Proper publication section order (P-03 + AUD-08 format differentiation):
    # - discovery_dossier leads with Cryptographic Audit & Certification Scorecard
    # - white_paper surfaces Utility-vs-Cost Economics early right after Introduction
    # - academic_preprint follows standard IMRaD order
    sections: List[Any] = []
    if doc_type == "discovery_dossier":
        sections.append(
            ManuscriptSection(
                slug="audit_scorecard",
                title="Audit and Certification Scorecard",
                latex_content=build_dossier_certification_section(reportable, campaign, evidence),
            )
        )
    sections.extend([
        ManuscriptSection(slug="introduction", title="Introduction and Scientific Motivation",
                          latex_content=intro, bibtex_keys=cite_keys),
    ])
    if doc_type == "white_paper":
        sections.append(
            ManuscriptSection(
                slug="economics_governance",
                title="Executive Utility-vs-Cost Economics and Governance",
                latex_content=build_economics_governance_section(reportable, evidence),
            )
        )
    sections.extend([
        ManuscriptSection(slug="related_work", title="Related Work and Grounded Literature",
                          latex_content=related_work, bibtex_keys=cite_keys),
        ManuscriptSection(slug="methods", title="Theoretical Formulation and Experimental Methodology",
                          latex_content=methods),
        ManuscriptSection(slug="results", title="Experimental Results and Quantitative Analysis",
                          latex_content=results),
    ])
    if zne_unc_tex:
        sections.append(
            ManuscriptSection(
                slug="uncertainty_zne",
                title="Uncertainty and Error Mitigation Audit",
                latex_content=zne_unc_tex,
            )
        )
    sections += [
        ManuscriptSection(slug="statistical_audit", title="Pre-Registration, Hypothesis Testing and Adversarial Review",
                          latex_content=statistical_audit),
        ManuscriptSection(slug="discussion", title="Discussion, Negative Results and Physical Interpretation",
                          latex_content=discussion),
        ManuscriptSection(slug="limitations", title="Limitations, Epistemic Scope and Reproducibility",
                          latex_content=limitations),
        ManuscriptSection(slug="conclusions", title="Conclusions and Outlook",
                          latex_content=conclusions),
    ]
    if doc_type == "discovery_dossier":
        sections.append(
            ManuscriptSection(slug="economics_governance", title="Utility-vs-Cost Economics and Sovereign Governance",
                              latex_content=build_economics_governance_section(reportable, evidence))
        )
    sections += [
        ManuscriptSection(slug="provenance", title="Provenance and Review Evidence",
                          latex_content=_evidence_section(evidence)),
        ManuscriptSection(
            slug="data_availability",
            title="Data and Code Availability",
            latex_content=build_data_availability_section(
                reportable, str(req.get("manuscript_id") or "ms_draft"), evidence=evidence
            ),
        ),
        ManuscriptSection(
            slug="declarations",
            title="Affiliations, Funding, Competing Interests, and Author Contributions",
            latex_content=build_scholarly_declarations_section(evidence, authors, structured_authors=structured_authors),
        ),
        ManuscriptSection(slug="appendix_provenance", title="Complete Ledger and Hardware Provenance",
                          latex_content=appendix_prov, is_appendix=True),
        ManuscriptSection(
            slug="appendix_datasheet",
            title="Experiment Datasheet",
            latex_content=build_experiment_datasheet_section(reportable),
            is_appendix=True,
        ),
    ]

    # Cited-only BibTeX (P-05): emit ONLY references actually cited in this manuscript!
    bibtex_entries: Dict[str, str] = {}
    for entry in citations:
        key = entry["key"]
        canonical_key = canonical_by_lower.get(key.lower())
        if canonical_key is not None and canonical_key in CANONICAL_METHOD_REFERENCES:
            bibtex_entries[canonical_key] = CANONICAL_METHOD_REFERENCES[canonical_key]
            continue
        cite_authors = _latex_escape(_format_bibtex_authors(str(entry.get("authors") or "Unknown")))
        raw_year = str(entry.get("year") or "n.d.").strip()
        year = raw_year if re.fullmatch(r"(?:\d{4}|n\.d\.)", raw_year) else _latex_escape(raw_year)
        # Never LaTeX-escape raw DOI strings in BibTeX (P-05)
        doi = str(entry.get("doi") or "").strip().replace("{", "").replace("}", "")
        journal = str(entry.get("journal") or entry.get("venue") or "").strip()
        volume = str(entry.get("volume") or "").strip()
        pages = str(entry.get("pages") or "").strip()
        arxiv_id = str(entry.get("arxiv_id") or "").strip()
        url = str(entry.get("url") or "").strip().replace("{", "").replace("}", "")
        if not url and arxiv_id:
            url = f"https://arxiv.org/abs/{arxiv_id}"
        fields = [
            f"  author = {{{cite_authors}}},",
            f"  title = {{{{{_latex_escape(str(entry.get('title') or key))}}}}},",
            f"  year = {{{year}}},",
        ]
        if journal:
            fields.append(f"  journal = {{{_latex_escape(journal)}}},")
        if volume:
            fields.append(f"  volume = {{{_latex_escape(volume)}}},")
        if pages:
            fields.append(f"  pages = {{{_latex_escape(pages)}}},")
        if doi:
            fields.append(f"  doi = {{{doi}}},")
        if arxiv_id:
            fields.append(f"  eprint = {{{arxiv_id}}},")
            fields.append("  archivePrefix = {arXiv},")
        if url and not doi:
            fields.append(f"  url = {{{url}}},")
        entry_type = "article" if journal else "misc"
        bibtex_entries[key] = f"@{entry_type}{{" + key + ",\n" + "\n".join(fields) + "\n}"

    epoch_val = int(req.get("source_date_epoch") or 0)
    date_str = str(req.get("date_str") or "").strip() or _format_epoch_date(epoch_val)

    scholarly_meta = evidence.get("_scholarly") if isinstance(evidence.get("_scholarly"), dict) else {}
    venue_template = str(
        req.get("venue_template")
        or scholarly_meta.get("venue_template")
        or "article"
    ).strip().lower()
    if venue_template not in ("article", "revtex4-2", "nature", "ieee", "quantum"):
        venue_template = "article"

    if venue_template == "revtex4-2":
        for sec in sections:
            sec.latex_content = _revtex_table_compat(sec.latex_content)

    manuscript = _new_manuscript(
        manuscript_id=str(req.get("manuscript_id") or "ms_draft"),
        title=title,
        authors=authors,
        abstract=abstract,
        sections=sections,
        bibtex_entries=bibtex_entries,
        figures=figures,
        document_type=doc_type,
        subtitle=subtitle,
        keywords=keywords,
        date_str=date_str,
        layout_profile=layout_profile,
        venue_template=venue_template,
        structured_authors=structured_authors,
    )
    if evidence.get("lean_proof_verified") and evidence.get("lean_proof_hash"):
        manuscript.lean4_proof_hash = str(evidence["lean_proof_hash"])

    review_track = str(req.get("review_track") or evidence.get("review_track") or "formal_proof").strip().lower()
    if review_track not in ("formal_proof", "empirical_hardware", "empirical_simulation", "qec_code_study"):
        review_track = "formal_proof"
    emp_grounding = (
        _compute_empirical_grounding(reportable, point)
        if review_track != "formal_proof" else None
    )

    review_evidence = ReviewEvidence(
        comparator_verdict=(
            str(evidence.get("comparator_verdict"))
            if evidence.get("lean_proof_verified") and evidence.get("comparator_verdict")
            else None
        ),
        sorry_ax_count=(
            int(evidence["sorry_ax_count"])
            if evidence.get("lean_proof_verified") and evidence.get("sorry_ax_count") is not None
            else None
        ),
        anchor_discrepancy_mha=(point[2] if point is not None else None),
        provenance_receipts=[str(x) for x in evidence.get("resolved_receipts") or []],
        unresolved_receipts=[str(x) for x in evidence.get("unresolved_receipts") or []],
        citation_distance=(
            float(evidence["citation_distance"])
            if evidence.get("citation_distance") is not None
            else None
        ),
        review_track=review_track,
        empirical_grounding_override=emp_grounding,
        completeness_ok=evidence.get("completeness_ok"),
        verification_blocking=int(evidence.get("verification_blocking") or 0),
    )
    review = ManuscriptGenerator.automated_peer_review(manuscript, review_evidence)
    manuscript.reviews = [review]

    main_tex = manuscript.compile_latex()
    if venue_template == "revtex4-2":
        main_tex = _revtex_table_compat(main_tex)
    bibtex = manuscript.compile_bibtex()

    review_json = {
        "reviewer": review.reviewer_persona,
        "review_track": review.review_track,
        "rigor": review.mathematical_rigor_score,
        "novelty": review.novelty_score,
        "grounding": review.empirical_grounding_score,
        "hygiene": review.axiomatic_hygiene_score,
        "reproducibility": review.reproducibility_score,
        "recommendation": review.overall_recommendation,
        "mean_score": review.mean_score(),
        "acceptable": review.is_acceptable(),
        "summary": review.summary,
        "critiques": list(review.actionable_critiques),
        "resolved_receipts": [str(x) for x in evidence.get("resolved_receipts") or []],
        "unresolved_receipts": [str(x) for x in evidence.get("unresolved_receipts") or []],
    }

    response: Dict[str, Any] = {
        "ok": True,
        "manuscript_id": manuscript.manuscript_id,
        "title": title,
        "abstract": abstract,
        "sections": [
            {"slug": s.slug, "title": s.title, "latex": s.latex_content, "is_appendix": s.is_appendix} for s in sections
        ],
        "main_tex": main_tex,
        "bibtex": bibtex,
        "figure_sha256": dict(zip([n for n, _ in figures], figure_sha)),
        "generated_figures": auto_generated_figures,
        "citations": citations,
        "review": review_json,
        "build": None,
    }

    if req.get("build"):
        response["build"] = build_project(
            title=title,
            authors=authors,
            abstract=abstract,
            sections=sections,
            bibtex_entries=bibtex_entries,
            figures=figures,
            epoch=epoch_val,
            manuscript_id=manuscript.manuscript_id,
            document_type=doc_type,
            subtitle=subtitle,
            keywords=keywords,
            citations=citations,
            date_str=date_str,
            layout_profile=layout_profile,
            structured_authors=structured_authors,
            lean4_proof_hash=manuscript.lean4_proof_hash,
            reviews=[review],
            venue_template=venue_template,
        )
    response["document_type"] = doc_type
    return response


def _pdflatex_available(engine: str) -> bool:
    return shutil.which(engine) is not None


def build_project(
    *,
    title: str,
    authors: List[str],
    abstract: str,
    sections: List[Any],
    bibtex_entries: Dict[str, str],
    figures: List[Tuple[str, bytes]],
    epoch: int,
    manuscript_id: str,
    document_type: str = "academic_preprint",
    subtitle: Optional[str] = None,
    keywords: Optional[List[str]] = None,
    citations: Optional[List[Dict[str, Any]]] = None,
    date_str: Optional[str] = None,
    layout_profile: str = "single",
    structured_authors: Optional[List[Dict[str, Any]]] = None,
    lean4_proof_hash: Optional[str] = None,
    reviews: Optional[List[Any]] = None,
    venue_template: str = "article",
) -> Dict[str, Any]:
    """Compile the project and return artifacts with hashes."""
    if not _pdflatex_available("pdflatex"):
        raise ManuscriptError(
            "build_unavailable",
            "pdfTeX is not installed in this compute plane; the manuscript cannot be built",
        )
    from manuscript_sections import render_companion_html, render_companion_markdown

    manuscript = _new_manuscript(
        manuscript_id=manuscript_id,
        title=title,
        authors=authors,
        abstract=abstract,
        sections=sections,
        bibtex_entries=bibtex_entries,
        figures=figures,
        document_type=document_type,
        subtitle=subtitle,
        keywords=keywords,
        date_str=date_str,
        layout_profile=layout_profile,
        venue_template=venue_template,
        structured_authors=structured_authors,
        lean4_proof_hash=lean4_proof_hash,
        reviews=reviews,
    )
    project = manuscript.export_project(Path(tempfile.mkdtemp(prefix="kubona-ms-")))
    logo_b64 = _b64(manuscript.brand_logo_bytes) if manuscript.brand_logo_bytes else ""
    (project / "paper.md").write_text(
        render_companion_markdown(
            title=title, authors=authors, abstract=abstract,
            doc_type=document_type, sections=sections, citations=citations or [],
            has_logo=bool(logo_b64), subtitle=subtitle, keywords=keywords,
        ),
        encoding="utf-8",
    )
    (project / "paper.html").write_text(
        render_companion_html(
            title=title, authors=authors, abstract=abstract,
            doc_type=document_type, sections=sections, citations=citations or [],
            logo_b64=logo_b64, figures=figures, subtitle=subtitle, keywords=keywords,
        ),
        encoding="utf-8",
    )
    try:
        env = {
            "PATH": os.environ.get("PATH", "/usr/local/bin:/usr/bin:/bin"),
            "HOME": str(project),
            "TEXMFVAR": str(project / ".texmf-var"),
            "SOURCE_DATE_EPOCH": str(epoch or 1700000000),
            "FORCE_SOURCE_DATE": "1",
            "openout_any": "p",
            "openin_any": "p",
        }
        log: List[str] = []
        pdflatex_cmd = ["pdflatex", "-no-shell-escape", "-interaction=nonstopmode", "-halt-on-error", "main.tex"]
        runs = [pdflatex_cmd]
        if bibtex_entries:
            runs.append(["bibtex", "main"])
            runs.append(pdflatex_cmd)
            runs.append(pdflatex_cmd)
        else:
            runs.append(pdflatex_cmd)
        for cmd in runs:
            proc = subprocess.Popen(
                cmd,
                cwd=project,
                env=env,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                text=True,
                start_new_session=True,
            )
            try:
                stdout_str, stderr_str = proc.communicate(timeout=180)
            except subprocess.TimeoutExpired:
                try:
                    os.killpg(proc.pid, signal.SIGKILL)
                except OSError:
                    proc.kill()
                proc.communicate()
                raise ManuscriptError("build_timeout", f"{cmd[0]} timed out after 180s")
            scrubbed_out = (stdout_str or "").replace(str(project), "<project>")
            scrubbed_err = (stderr_str or "").replace(str(project), "<project>")
            log.append(f"$ {' '.join(cmd)} (exit {proc.returncode})")
            if scrubbed_out:
                if len(scrubbed_out) > 8500:
                    log.append(scrubbed_out[:500] + "\n...[truncated]...\n" + scrubbed_out[-8000:])
                else:
                    log.append(scrubbed_out)
            if proc.returncode != 0:
                detail = scrubbed_out + scrubbed_err
                # P1.5: always persist scrubbed build.log before raising so
                # diagnostics survive even on pdflatex/bibtex failure.
                scrubbed_log = "\n".join(log).replace(str(project), "<project>")
                try:
                    (project / "build.log").write_text(
                        scrubbed_log,
                        encoding="utf-8",
                    )
                except OSError:
                    pass
                err_lines = [
                    ln.strip() for ln in detail.splitlines()
                    if ln.lstrip().startswith("!") or "LaTeX Error" in ln or "Undefined control sequence" in ln
                ]
                err_summary = " | ".join(err_lines[:4])
                tail_detail = detail[-_MAX_BUILD_LOG:]
                msg = (
                    f"{cmd[0]} failed ({err_summary}): {tail_detail}"
                    if err_summary
                    else f"{cmd[0]} failed: {tail_detail}"
                )
                raise ManuscriptError(
                    "build_failed",
                    msg,
                    build_log=scrubbed_log[-_MAX_BUILD_LOG:],
                )
        pdf_path = project / "main.pdf"
        if not pdf_path.exists():
            raise ManuscriptError("build_failed", "pdflatex produced no main.pdf")
        if pdf_path.stat().st_size > _MAX_FIGURE_BYTES:
            raise ManuscriptError(
                "build_failed",
                f"main.pdf exceeds {_MAX_FIGURE_BYTES} bytes; refusing to read it into memory",
            )
        pdf = pdf_path.read_bytes()
        if not pdf.startswith(b"%PDF-") or len(pdf) < 1024:
            raise ManuscriptError("build_failed", "main.pdf is not a plausible PDF")

        # Phase 3: record the software environment that produced the archive.
        # Written into the project so it ships with the artifacts and reaches
        # both the Zenodo manifest and the RO-Crate hasPart set.
        supplement_dir = project / "supplement"
        supplement_dir.mkdir(parents=True, exist_ok=True)
        (supplement_dir / "tooling.json").write_text(
            json.dumps(_tooling_versions(), indent=2, sort_keys=True) + "\n",
            encoding="utf-8",
        )

        # Keep a scrubbed build log: it is the diagnostic record for a
        # successful build (the error path already returns the tail). The
        # project temp path is replaced so the artifact carries no host paths.
        (project / "build.log").write_text(
            "\n".join(log).replace(str(project), "<project>"), encoding="utf-8")

        artifacts: List[Dict[str, Any]] = []
        total = 0
        for path in sorted(project.rglob("*")):
            if not path.is_file():
                continue
            rel = path.relative_to(project).as_posix()
            if rel.startswith(".") or rel == "main.log" or rel.endswith((".aux", ".out", ".toc", ".blg")):
                continue
            size = path.stat().st_size
            if size > _MAX_FIGURE_BYTES:
                raise ManuscriptError("build_failed", f"artifact {rel} exceeds the size cap")
            total += size
            if total > _MAX_TOTAL_ARTIFACT_BYTES:
                raise ManuscriptError("build_failed", "artifact set exceeds the total size cap")
            data = path.read_bytes()
            artifacts.append({"name": rel, "sha256": _dig(data), "content_b64": _b64(data)})
        full_log_text = "\n".join(log)
        # AUD-10: detect undefined citations & severe Overfull \hbox (> 15pt) in build log
        build_warnings = 0
        for ln in full_log_text.splitlines():
            if "Citation `" in ln and "undefined" in ln:
                build_warnings += 1
            elif "Overfull \\hbox (" in ln:
                m_ov = re.search(r"Overfull \\hbox \(([0-9.]+)pt", ln)
                if m_ov and float(m_ov.group(1)) > 15.0:
                    build_warnings += 1
        return {
            "build_hash": _dig(pdf),
            "pdf_sha256": _dig(pdf),
            "log": full_log_text[-_MAX_BUILD_LOG:],
            "build_warnings": build_warnings,
            "artifacts": artifacts,
        }
    finally:
        shutil.rmtree(project, ignore_errors=True)


def _b64(data: bytes) -> str:
    import base64

    return base64.b64encode(data).decode("ascii")


def run(req: Dict[str, Any]) -> Dict[str, Any]:
    """Entry point used by the gRPC servicer; maps refusals to a response."""
    try:
        return compose(req)
    except ManuscriptError as exc:
        out: Dict[str, Any] = {"ok": False, "error_code": exc.code, "error": exc.message}
        if exc.build_log:
            out["build_log"] = exc.build_log
            # B-07: a failed build returns the log as a downloadable artifact,
            # not only an inline string (the temp project is removed).
            raw = exc.build_log.encode("utf-8")
            out["artifacts"] = [{"name": "build.log", "sha256": _dig(raw), "content_b64": _b64(raw)}]
        return out
    except Exception as exc:  # noqa: BLE001 - never leak a stack trace over gRPC
        return {"ok": False, "error_code": "internal", "error": f"manuscript composition failed: {exc}"}
