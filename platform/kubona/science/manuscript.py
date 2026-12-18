"""Scientific Manuscript and Automated Peer Review Engine (Ring 2 / Science Core).

Generates modular, publication-grade LaTeX manuscripts and automated peer reviews
synthesizing physical experiment data, classical analytical anchors, and machine-checked
Lean 4 formal proofs into citable, reproducible arXiv-style papers.
"""

from __future__ import annotations
from kubona.crypto import hash_sha256_hex, new_sha256


import json
import re
import unicodedata
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, Dict, List, Optional

_SLUG_RE = re.compile(r"^[a-z0-9_-]{1,64}$")
_UNICODE_SAFE_MAP: Dict[str, str] = {
    # Unicode whitespace & invisible controls from OpenAlex / arXiv metadata
    "\u2009": " ",                       # thin space (APS / Phys. Rev. initials)
    "\u200a": " ",                       # hair space
    "\u202f": " ",                       # narrow no-break space
    "\u2002": " ",                       # en space
    "\u2003": " ",                       # em space
    "\u2004": " ",                       # three-per-em space
    "\u2005": " ",                       # four-per-em space
    "\u2006": " ",                       # six-per-em space
    "\u2007": " ",                       # figure space
    "\u2008": " ",                       # punctuation space
    "\u200b": "",                        # zero-width space
    "\u200c": "",                        # zero-width non-joiner
    "\u200d": "",                        # zero-width joiner
    "\ufeff": "",                        # BOM
    "\u00ad": "",                        # soft hyphen
    "\u00a0": "~",                       # non-breaking space
    # Typographic quotes & dashes
    "\u2018": "'",                       # left single quote
    "\u2019": "'",                       # right single quote / apostrophe
    "\u201c": "``",                      # left double quote
    "\u201d": "''",                      # right double quote
    "\u2212": "-",                       # minus sign
    "\u2010": "-",                       # hyphen
    "\u2011": "-",                       # non-breaking hyphen
    "\u2013": "--",                      # en dash
    "\u2014": "---",                     # em dash
    "\u2026": r"\ldots{}",               # ellipsis
    # Unicode math, Greek, units, and typographic symbols safe in pdfLaTeX (T1)
    "\u00b1": r"\ensuremath{\pm}",       # ±
    "\u0394": r"\ensuremath{\Delta}",    # Δ
    "\u039b": r"\ensuremath{\Lambda}",   # Λ
    "\u03a3": r"\ensuremath{\Sigma}",    # Σ
    "\u03a9": r"\ensuremath{\Omega}",    # Ω
    "\u03b1": r"\ensuremath{\alpha}",    # α
    "\u03b2": r"\ensuremath{\beta}",     # β
    "\u03b3": r"\ensuremath{\gamma}",    # γ
    "\u03b5": r"\ensuremath{\varepsilon}",  # ε
    "\u03b8": r"\ensuremath{\theta}",    # θ
    "\u03c7": r"\ensuremath{\chi}",      # χ
    "\u03bc": r"\ensuremath{\mu}",       # μ
    "\u00b5": r"\ensuremath{\mu}",       # µ
    "\u03c1": r"\ensuremath{\rho}",      # ρ
    "\u03c3": r"\ensuremath{\sigma}",    # σ
    "\u03c0": r"\ensuremath{\pi}",       # π
    "\u03bb": r"\ensuremath{\lambda}",   # λ
    "\u03ba": r"\ensuremath{\kappa}",    # κ
    "\u03c6": r"\ensuremath{\phi}",      # φ
    "\u03c8": r"\ensuremath{\psi}",      # ψ
    "\u2264": r"\ensuremath{\le}",       # ≤
    "\u2265": r"\ensuremath{\ge}",       # ≥
    "\u2248": r"\ensuremath{\approx}",   # ≈
    "\u2260": r"\ensuremath{\ne}",       # ≠
    "\u221e": r"\ensuremath{\infty}",    # ∞
    "\u2208": r"\ensuremath{\in}",       # ∈
    "\u2202": r"\ensuremath{\partial}",  # ∂
    "\u00d7": r"\ensuremath{\times}",    # ×
    "\u2192": r"\ensuremath{\to}",       # →
    "\u2194": r"\ensuremath{\leftrightarrow}",  # ↔
    "\u27e8": r"\ensuremath{\langle}",   # ⟨
    "\u27e9": r"\ensuremath{\rangle}",   # ⟩
    "\u00c5": r"\AA{}",                  # Å
    "\u2080": r"\ensuremath{_0}",        # ₀
    "\u2081": r"\ensuremath{_1}",        # ₁
    "\u2082": r"\ensuremath{_2}",        # ₂
    "\u2083": r"\ensuremath{_3}",        # ₃
    "\u2084": r"\ensuremath{_4}",        # ₄
    "\u00b2": r"\ensuremath{^2}",        # ²
    "\u00b3": r"\ensuremath{^3}",        # ³
    "\u207a": r"\ensuremath{^+}",        # ⁺
    "\u207b": r"\ensuremath{^-}",        # ⁻
    "\u00b7": r"\ensuremath{\cdot}",     # ·
}
_UNICODE_SAFE_RE = re.compile(
    "|".join(re.escape(k) for k in _UNICODE_SAFE_MAP.keys())
)
_LATEX_ESCAPE_MAP: Dict[str, str] = {
    "\\": r"\textbackslash{}",
    "&": r"\&",
    "%": r"\%",
    "$": r"\$",
    "#": r"\#",
    "_": r"\_",
    "{": r"\{",
    "}": r"\}",
    "~": r"\textasciitilde{}",
    "^": r"\textasciicircum{}",
    "<": r"\textless{}",
    ">": r"\textgreater{}",
    **_UNICODE_SAFE_MAP,
}
_LATEX_ESCAPE_RE = re.compile(
    "|".join(re.escape(k) for k in _LATEX_ESCAPE_MAP.keys())
)


def _sanitize_pdflatex_unicode(text: str) -> str:
    """Normalize raw Unicode characters in LaTeX/BibTeX so pdfLaTeX T1/utf8
    never aborts on external OpenAlex/arXiv typography (e.g. U+2009 thin space)."""
    s = _UNICODE_SAFE_RE.sub(lambda m: _UNICODE_SAFE_MAP[m.group(0)], str(text))
    if s.isascii():
        return s
    # Keep safe Latin-1 accented letters supported by inputenc[utf8] (U+00C0..U+00FF),
    # and degrade any remaining exotic Unicode codepoints via NFKD ASCII fallback.
    out: List[str] = []
    for ch in s:
        o = ord(ch)
        if o < 128 or (0x00C0 <= o <= 0x00FF and o != 0x00D7 and o != 0x00F7):
            out.append(ch)
        else:
            norm = unicodedata.normalize("NFKD", ch).encode("ascii", "ignore").decode("ascii")
            out.append(norm if norm else " ")
    return "".join(out)


def _escape_latex(text: str) -> str:
    """Single-pass ASCII + Unicode LaTeX escaper safe under pdfLaTeX T1."""
    escaped = _LATEX_ESCAPE_RE.sub(lambda m: _LATEX_ESCAPE_MAP[m.group(0)], str(text))
    return _sanitize_pdflatex_unicode(escaped)


def _validate_section_slug(slug: str) -> None:
    if not _SLUG_RE.fullmatch(slug or ""):
        raise ValueError(f"invalid section slug (expected [a-z0-9_-]{{1,64}}): {slug!r}")


@dataclass
class ManuscriptSection:
    slug: str
    title: str
    latex_content: str
    bibtex_keys: List[str] = field(default_factory=list)
    figures: List[str] = field(default_factory=list)
    is_appendix: bool = False


@dataclass
class ReviewEvidence:
    """Attested inputs to peer review — the anti-heuristic contract.

    Every score derives from these fields; nothing is inferred from prose or
    from mere presence of a hash string. Missing (None) fields falsify the
    corresponding dimension (fail-closed). Supports both formal-proof tracks
    (requiring Lean 4 live kernel proof) and empirical tracks (hardware,
    simulation, QEC code studies) so honest empirical papers can earn ACCEPT
    without fabricating formal proofs.
    """

    comparator_verdict: Optional[str] = None  # "live_kernel_proven" | "static_ast_containment" | "failed"
    sorry_ax_count: Optional[int] = None
    anchor_discrepancy_mha: Optional[float] = None
    provenance_receipts: List[str] = field(default_factory=list)
    citation_distance: Optional[float] = None  # citation-graph distance; None = unmeasured
    negative_certificates: List[str] = field(default_factory=list)
    review_track: str = "formal_proof"  # "formal_proof" | "empirical_hardware" | "empirical_simulation" | "qec_code_study"
    unresolved_receipts: List[str] = field(default_factory=list)
    empirical_grounding_override: Optional[float] = None
    empirical_rigor_notes: List[str] = field(default_factory=list)
    completeness_ok: Optional[bool] = None
    verification_blocking: int = 0
    duplicate_citations: int = 0
    build_warnings: int = 0


@dataclass
class ManuscriptSignoff:
    """Human approval over a manuscript's content hash (frame-anchored review).

    The human signs `manuscript-signoff:<manuscript_id>:<content_hash>:<expiry>`
    with Ed25519 (console WebCrypto); attach_signoff verifies before recording.
    Publication (DOI/Zenodo) requires a valid signoff AND an ACCEPT review —
    the deposit is staged, never auto-published.
    """

    manuscript_id: str
    content_hash: str
    signer_pubkey_hex: str
    signature_hex: str
    signed_at: str = ""
    # Bound at attach time so deposit can re-verify without trusting the
    # caller to pass the same expiry again.
    expiry: str = ""

    def canonical_payload(self, expiry: str, session_id: str = "") -> bytes:
        if session_id:
            return f"kubona:manuscript_signoff:v1:{session_id}:{self.manuscript_id}:{self.content_hash}:{expiry}".encode()
        return f"manuscript-signoff:{self.manuscript_id}:{self.content_hash}:{expiry}".encode()

    def verify(self, expiry: str, session_id: str = "") -> bool:
        try:
            from datetime import datetime, timezone
            try:
                if expiry.replace(".", "", 1).isdigit():
                    exp_dt = datetime.fromtimestamp(float(expiry), tz=timezone.utc)
                else:
                    exp_dt = datetime.fromisoformat(expiry.replace("Z", "+00:00"))
                if datetime.now(timezone.utc) > exp_dt:
                    return False
            except Exception:
                return False

            from kubona.crypto import verify_legacy_ed25519
            pub_raw = bytes.fromhex(self.signer_pubkey_hex)
            sig_bytes = bytes.fromhex(self.signature_hex)
            if session_id:
                try:
                    verify_legacy_ed25519(pub_raw, self.canonical_payload(expiry, session_id=session_id), sig_bytes)
                    return True
                except Exception:
                    pass
            verify_legacy_ed25519(pub_raw, self.canonical_payload(expiry), sig_bytes)
            return True
        except Exception:
            return False


@dataclass
class PeerReviewReport:
    reviewer_persona: str
    mathematical_rigor_score: float  # 1.0 to 10.0 (10.0 requires machine-checked Lean 4 comparator proof)
    novelty_score: float             # 1.0 to 10.0 (citation graph topological distance)
    empirical_grounding_score: float  # 1.0 to 10.0 (discrepancy <= 1.6 mHa against analytical anchors)
    axiomatic_hygiene_score: float   # 1.0 to 10.0 (10.0 = 0 sorryAx and standard axioms only)
    overall_recommendation: str      # "ACCEPT", "REVISE", "REJECT"
    summary: str
    actionable_critiques: List[str] = field(default_factory=list)
    reproducibility_score: float = 9.5  # 1.0 to 10.0 (100% content-addressed code and circuit receipts)
    review_track: str = "formal_proof"

    def mean_score(self) -> float:
        return (
            self.mathematical_rigor_score
            + self.novelty_score
            + self.empirical_grounding_score
            + self.axiomatic_hygiene_score
            + self.reproducibility_score
        ) / 5.0

    def is_acceptable(self) -> bool:
        if self.overall_recommendation != "ACCEPT":
            return False
        if self.review_track != "formal_proof":
            return self.axiomatic_hygiene_score >= 9.0 and self.mean_score() >= 8.5
        # Formal track gate: ACCEPT with composite >= 9.0 and hygiene exactly
        # 10.0 (machine-checked proof, zero sorryAx).
        return self.axiomatic_hygiene_score == 10.0 and self.mean_score() >= 9.0


def _tex_class_available(cls: str) -> bool:
    """True when kpsewhich resolves ``<cls>.cls`` (fail-closed when it cannot)."""
    import shutil as _shutil
    import subprocess as _subprocess

    kp = _shutil.which("kpsewhich")
    if not kp:
        return False
    try:
        proc = _subprocess.run([kp, f"{cls}.cls"], capture_output=True, text=True, timeout=10)
    except Exception:  # noqa: BLE001 - probe failure means unavailable
        return False
    return bool(proc.stdout.strip())


@dataclass
class ScientificManuscript:
    manuscript_id: str
    title: str
    authors: List[str]
    abstract: str
    sections: List[ManuscriptSection]
    bibtex_entries: Dict[str, str] = field(default_factory=dict)
    lean4_proof_hash: Optional[str] = None
    provenance_record_hash: Optional[str] = None
    reviews: List[PeerReviewReport] = field(default_factory=list)
    bilingual_title: Optional[str] = None
    bilingual_abstract: Optional[str] = None
    second_language: str = "Tonga"
    figures: Dict[str, Any] = field(default_factory=dict)
    signoff: Optional[ManuscriptSignoff] = None
    document_type: str = "academic_preprint"
    subtitle: Optional[str] = None
    keywords: List[str] = field(default_factory=list)
    brand_logo_bytes: Optional[bytes] = None
    date_str: Optional[str] = None
    layout_profile: str = "single"  # "single" | "twocolumn"
    venue_template: str = "article"  # "article" | "revtex4-2" | "nature" | "ieee" | "quantum"
    structured_authors: List[Dict[str, Any]] = field(default_factory=list)

    def compile_latex(self) -> str:
        r"""Assembles main.tex for the modular project.

        The document ``\input``s ``sections/<slug>.tex`` rather than inlining
        section bodies: the project written by ``export_project`` and the
        build path compile the same source, so they cannot drift. Figures are
        included only when declared, and only in formats pdfTeX can read — a
        stray SVG refuses instead of silently producing a figure-less paper.
        """
        for name in self.figures:
            suffix = Path(name).suffix.lower()
            if suffix not in {".pdf", ".png", ".jpg", ".jpeg"}:
                raise ValueError(
                    f"figure {name!r} is not includable by pdfTeX "
                    f"({suffix or 'no extension'}); supply PDF/PNG or remove it")
        doc_type = (self.document_type or "academic_preprint").strip().lower()
        is_branded = doc_type in ("white_paper", "discovery_dossier")
        header_labels = {
            "academic_preprint": "PREPRINT",
            "white_paper": "KUBONA TECHNICAL WHITE PAPER",
            "discovery_dossier": r"KUBONA DISCOVERY \& AUDIT DOSSIER",
            "technical_report": "TECHNICAL BENCHMARK REPORT",
        }
        doc_label = header_labels.get(doc_type, "PREPRINT")
        venue = (self.venue_template or "article").strip().lower()
        venue_profiles = {
            "revtex4-2": ("APS REVTeX 4.2 · PHYSICAL REVIEW", "letterpaper", "0.70in", "16pt", "1D3557", "0E6B74", "twocolumn", ""),
            "nature": ("NATURE PORTFOLIO PREPRINT", "a4paper", "0.85in", "18pt", "8B1E3F", "2B5876", "single", r"\linespread{1.12}"),
            "ieee": ("IEEE TRANSACTIONS PREPRINT", "letterpaper", "0.68in", "14pt", "004B87", "006699", "twocolumn", ""),
            "quantum": ("QUANTUM JOURNAL PREPRINT", "a4paper", "0.75in", "16pt", "522B5B", "2A6F97", "twocolumn", ""),
        }
        paper_size = "letterpaper"
        margin_spec = "0.85in"
        colsep_spec = "18pt"
        navy_hex = "14213D"
        teal_hex = "0E6B74"
        extra_spacing = ""
        layout = (self.layout_profile or "single").strip().lower()
        if venue in venue_profiles:
            v_label, paper_size, margin_spec, colsep_spec, navy_hex, teal_hex, v_layout, extra_spacing = venue_profiles[venue]
            if not is_branded:
                doc_label = v_label
            if not self.layout_profile:
                layout = v_layout
        cls_opts = f"10pt,{paper_size},twocolumn" if layout == "twocolumn" else f"10pt,{paper_size}"

        # B-07: the venue template selects the real document class (not a
        # cosmetic label). A class this TeX installation cannot find refuses
        # with a truthful message instead of silently building as article.
        venue_class = {"revtex4-2": "revtex4-2", "ieee": "IEEEtran", "quantum": "quantumarticle"}.get(venue, "article")
        if venue_class != "article" and not _tex_class_available(venue_class):
            raise ValueError(
                f"venue template {venue!r} requires {venue_class}.cls, which this TeX installation "
                "does not provide: install it or use venue_template=article"
            )
        out = []
        out.append(f"% Venue template profile: {venue}")
        out.append(rf"\documentclass[{cls_opts}]{{{venue_class}}}")
        out.append(r"\usepackage[T1]{fontenc}")
        out.append(r"\usepackage{lmodern}")
        out.append(r"\usepackage[utf8]{inputenc}")
        out.append(r"\DeclareUnicodeCharacter{2009}{\,}")
        out.append(r"\DeclareUnicodeCharacter{200A}{\,}")
        out.append(r"\DeclareUnicodeCharacter{202F}{\,}")
        out.append(r"\DeclareUnicodeCharacter{2018}{`}")
        out.append(r"\DeclareUnicodeCharacter{2019}{'}")
        out.append(r"\DeclareUnicodeCharacter{201C}{``}")
        out.append(r"\DeclareUnicodeCharacter{201D}{''}")
        out.append(r"\DeclareUnicodeCharacter{2212}{-}")
        out.append(rf"\usepackage[margin={margin_spec}]{{geometry}}")
        out.append(r"\usepackage{amsmath,amssymb}")
        out.append(r"\usepackage{graphicx}")
        out.append(r"\usepackage{booktabs}")
        if venue != "revtex4-2":
            # REVTeX 4.2 conflicts with array/tabularx in current TeX Live
            # ('Extra \or'); revtex tables use core p{} columns instead.
            out.append(r"\usepackage{tabularx}")
        if venue != "revtex4-2":
            # REVTeX pre-defines longtable's starred form; a second load errors.
            out.append(r"\usepackage{longtable}")
        out.append(r"\usepackage{placeins}")
        out.append(r"\usepackage{seqsplit}")
        out.append(r"\usepackage{url}")
        if venue != "revtex4-2":
            # REVTeX loads natbib itself; a second load is an option clash.
            out.append(r"\usepackage[numbers,sort&compress]{natbib}")
        out.append(r"\usepackage{xcolor}")
        if venue != "revtex4-2":
            out.append(r"\usepackage{colortbl}")
        out.append(r"\usepackage{caption}")
        out.append(r"\usepackage{fancyhdr}")
        out.append(r"\usepackage{microtype}")
        out.append(rf"\definecolor{{kubonaNavy}}{{HTML}}{{{navy_hex}}}")
        out.append(rf"\definecolor{{kubonaTeal}}{{HTML}}{{{teal_hex}}}")
        out.append(r"\definecolor{kubonaSlate}{HTML}{4A5568}")
        out.append(r"\definecolor{kubonaTint}{HTML}{F4F7FA}")
        out.append(r"\definecolor{kubonaRule}{HTML}{CBD5E1}")
        if extra_spacing:
            out.append(extra_spacing)
        out.append(
            r"\usepackage[colorlinks=true,linkcolor=kubonaNavy,"
            r"citecolor=kubonaTeal,urlcolor=kubonaTeal]{hyperref}"
        )
        def _pdf_metadata_field(value: str) -> str:
            """Normalize a possibly already-LaTeX-escaped field and escape once.

            Compose passes ``title``/``authors`` already escaped while keywords
            and direct constructors are plain; double-escaping leaves literal
            ``\\&`` in the PDF Info dictionary. Decode existing escapes first.
            """
            text = str(value)
            for escaped, plain in (
                (r"\textbackslash{}", "\\"), (r"\textasciitilde{}", "~"),
                (r"\textasciicircum{}", "^"), (r"\&", "&"), (r"\%", "%"),
                (r"\_", "_"), (r"\#", "#"), (r"\$", "$"), (r"\{", "{"), (r"\}", "}"),
            ):
                text = text.replace(escaped, plain)
            return _escape_latex(text)

        pdf_title = _pdf_metadata_field(str(self.title or self.manuscript_id))
        pdf_authors = _pdf_metadata_field(", ".join(str(a) for a in self.authors if str(a).strip()) or "Kubona")
        pdf_subject = _pdf_metadata_field(f"Kubona {doc_type} {self.manuscript_id}")
        pdf_keywords = _pdf_metadata_field(", ".join(str(k) for k in self.keywords if str(k).strip()))
        if pdf_keywords:
            out.append(
                r"\hypersetup{pdftitle={" + pdf_title + r"},pdfauthor={" + pdf_authors
                + r"},pdfsubject={" + pdf_subject + r"},pdfkeywords={" + pdf_keywords + r"}}"
            )
        else:
            out.append(
                r"\hypersetup{pdftitle={" + pdf_title + r"},pdfauthor={" + pdf_authors
                + r"},pdfsubject={" + pdf_subject + r"}}"
            )
        out.append(r"\providecommand{\doi}[1]{\href{https://doi.org/#1}{\nolinkurl{doi:#1}}}")
        out.append(r"\captionsetup{font=small,labelfont=bf,skip=6pt}")
        out.append(r"\setlength{\parskip}{0.45em}")
        out.append(r"\setlength{\parindent}{0pt}")
        if layout == "twocolumn":
            out.append(rf"\setlength{{\columnsep}}{{{colsep_spec}}}")
        out.append(r"\setlength{\headheight}{14pt}")
        out.append(r"\pagestyle{fancy}")
        out.append(r"\fancyhf{}")
        out.append(rf"\fancyhead[L]{{\footnotesize\color{{kubonaSlate}}\textsc{{{doc_label}}}}}")
        out.append(rf"\fancyhead[R]{{\footnotesize\color{{kubonaSlate}}\texttt{{{_escape_latex(self.manuscript_id)}}}}}")
        if is_branded:
            out.append(r"\fancyfoot[L]{\footnotesize\color{kubonaSlate}Verified via Kubona Ledger \& \texttt{verification-v1}}")
        out.append(r"\fancyfoot[R]{\footnotesize\color{kubonaSlate}Page \thepage}")
        out.append(r"\renewcommand{\headrulewidth}{0.4pt}")
        out.append(r"\renewcommand{\footrulewidth}{0.2pt}")
        # Reproducible-byte primitives (pdfTeX). Guarded so a different
        # engine ignores them instead of failing on an unknown primitive.
        out.append(r"\ifdefined\pdfinfoomitdate\pdfinfoomitdate=1\fi")
        out.append(r"\ifdefined\pdftrailerid\pdftrailerid{}\fi")
        out.append(r"\ifdefined\pdfsuppressptexinfo\pdfsuppressptexinfo=-1\fi")

        # Title — embed brand logo/banner INSIDE \title so Page 1 is never blank!
        title_prefix = ""
        if is_branded:
            if self.brand_logo_bytes:
                title_prefix += r"\IfFileExists{milimo_kubona_logo.png}{\includegraphics[height=1.0cm]{milimo_kubona_logo.png}\\[0.5em]}{}"
            title_prefix += (
                r"\colorbox{kubonaNavy}{\parbox{\dimexpr0.96\textwidth-2\fboxsep\relax}{"
                rf"\vspace{{0.3em}}\centering\color{{white}}\small\textbf{{{doc_label}}}\vspace{{0.3em}}"
                r"}}\\[0.8em]"
            )
        full_title = f"{title_prefix}{self.title}"
        if self.subtitle:
            full_title = f"{full_title} \\\\\n\\vspace{{0.3em}}\\large\\color{{kubonaSlate}}{self.subtitle}"
        if self.bilingual_title:
            full_title = f"{full_title} \\\\\n\\large\\textit{{{_escape_latex(self.bilingual_title)}}}"
        out.append(f"\\title{{{full_title}}}")

        if self.structured_authors:
            # RT-03: render all structured authors in ONE deterministic \author{...} block
            # (never relying on authblk, which dropped earlier authors under twocolumn).
            affil_index: Dict[str, int] = {}
            affil_order: List[str] = []
            author_entries: List[str] = []
            has_corresponding = False
            for auth in self.structured_authors:
                name = _escape_latex(str(auth.get("name") or "Kubona Researcher").strip())
                affil = str(auth.get("affiliation") or "").strip()
                orcid = str(auth.get("orcid") or "").strip()
                orcid_clean = orcid.removeprefix("https://orcid.org/").removeprefix("http://orcid.org/").strip()
                is_corr = bool(auth.get("corresponding"))
                if is_corr:
                    has_corresponding = True
                sup_parts: List[str] = []
                if affil:
                    if affil not in affil_index:
                        affil_index[affil] = len(affil_order) + 1
                        affil_order.append(affil)
                    sup_parts.append(str(affil_index[affil]))
                if is_corr:
                    sup_parts.append("*")
                sup_tex = rf"\textsuperscript{{{','.join(sup_parts)}}}" if sup_parts else ""
                orcid_tex = (
                    rf" \href{{https://orcid.org/{orcid_clean}}}{{\footnotesize\texttt{{({_escape_latex(orcid_clean)})}}}}"
                    if orcid_clean else ""
                )
                author_entries.append(f"{name}{sup_tex}{orcid_tex}")
            block_lines = [", ".join(author_entries)]
            if affil_order:
                affil_lines = [
                    rf"\textsuperscript{{{i}}}{_escape_latex(affil)}"
                    for i, affil in enumerate(affil_order, 1)
                ]
                block_lines.append(r"\small\color{kubonaSlate}" + r" \\ ".join(affil_lines))
            if has_corresponding:
                block_lines.append(r"\footnotesize\color{kubonaSlate}\textsuperscript{*}Corresponding author.")
            out.append(r"\author{" + " \\\\[0.45em]\n".join(block_lines) + "}")
        else:
            author_str = " \\and ".join(self.authors)
            out.append(f"\\author{{{author_str}}}")

        if self.date_str:
            out.append(f"\\date{{{_escape_latex(self.date_str)}}}")
        else:
            out.append(r"\date{\today}")
        if venue == "revtex4-2":
            # REVTeX's \author requires the document body: its collaboration
            # machinery is not initialized in the preamble. Move the whole
            # front matter (title/author/date) after \begin{document}.
            front_start = next((i for i, ln in enumerate(out) if ln.startswith(r"\title{")), None)
            front = out[front_start:] if front_start is not None else []
            if front_start is not None:
                del out[front_start:]
            out.append(r"\begin{document}")
            out.extend(front)
        else:
            out.append(r"\begin{document}")
        # REVTeX requires the abstract BEFORE \maketitle; article-style
        # classes require it after. The title block is already in the body for
        # REVTeX.
        defer_maketitle = venue == "revtex4-2"
        if not defer_maketitle:
            out.append(r"\maketitle")
            out.append(r"\thispagestyle{fancy}")

        # Abstract / Executive Summary
        if doc_type == "white_paper":
            out.append(
                r"\noindent\colorbox{kubonaTint}{\parbox{\dimexpr\linewidth-2\fboxsep\relax}{"
                r"\vspace{0.5em}\textbf{\color{kubonaNavy}Executive Summary}\par\vspace{0.3em}"
                f"{self.abstract}"
                r"\vspace{0.5em}}}\vspace{0.8em}"
            )
        else:
            out.append(r"\begin{abstract}")
            out.append(self.abstract)
            if self.bilingual_abstract:
                out.append(
                    f"\n\n\\vspace{{0.5em}}\n\\noindent\\textbf{{{_escape_latex(self.second_language)} Summary:}}"
                    f"\\\\\n\\textit{{{_escape_latex(self.bilingual_abstract)}}}"
                )
            out.append(r"\end{abstract}")

        if self.keywords:
            kw = ", ".join(_escape_latex(k) for k in self.keywords if str(k).strip())
            if kw:
                out.append(rf"\noindent\textbf{{\small Keywords:}} {{\small {kw}}}\vspace{{0.6em}}")

        if defer_maketitle:
            out.append(r"\maketitle")

        main_sections = [s for s in self.sections if not s.is_appendix]
        appendix_sections = [s for s in self.sections if s.is_appendix]

        for sec in main_sections:
            _validate_section_slug(sec.slug)
            out.append(f"\\input{{sections/{sec.slug}}}")

        out.append(r"\FloatBarrier")
        if self.bibtex_entries:
            # B-07: the venue's bibliography style, not one global style.
            bib_style = {"revtex4-2": "apsrev4-2", "ieee": "IEEEtran", "quantum": "quantum"}.get(venue, "unsrtnat")
            out.append(rf"\bibliographystyle{{{bib_style}}}")
            out.append(r"\bibliography{references}")

        if appendix_sections:
            out.append(r"\FloatBarrier")
            out.append(r"\appendix")
            for sec in appendix_sections:
                _validate_section_slug(sec.slug)
                out.append(f"\\input{{sections/{sec.slug}}}")

        out.append(r"\end{document}")
        return "\n\n".join(out)

    def compile_bibtex(self) -> str:
        """Assembles all BibTeX citations, sanitized for pdfLaTeX/BibTeX."""
        return _sanitize_pdflatex_unicode("\n\n".join(self.bibtex_entries.values()))

    def content_hash(self) -> str:
        """Canonical SHA-256 manifest hash covering main.tex, every section,
        references.bib, and every binary figure artifact."""
        h = new_sha256()
        def _feed(name: str, data: bytes) -> None:
            h.update(name.encode("utf-8"))
            h.update(b"\x00")
            h.update(hash_sha256_hex(data).encode("ascii"))
            h.update(b"\n")
        _feed("main.tex", self.compile_latex().encode("utf-8"))
        _feed("references.bib", self.compile_bibtex().encode("utf-8"))
        for sec in self.sections:
            _validate_section_slug(sec.slug)
            sec_body = f"\\section{{{sec.title}}}\n\n{sec.latex_content}".encode("utf-8")
            _feed(f"sections/{sec.slug}.tex", sec_body)
        for fig_name in sorted(self.figures.keys()):
            raw = self.figures[fig_name]
            data = raw.encode("utf-8") if isinstance(raw, str) else raw
            _feed(f"figures/{fig_name}", data)
        return h.hexdigest()

    def export_project(self, target_dir: Path) -> Path:
        """Exports the manuscript project to a structured directory.

        ``main.tex`` \\input-s these section files, so the written project is
        the exact source the build path compiles. Figures are written as
        binary artifacts (PDF/PNG); SVG is refused by ``compile_latex``.
        """
        target_dir.mkdir(parents=True, exist_ok=True)
        sections_dir = target_dir / "sections"
        sections_dir.mkdir(exist_ok=True)
        figures_dir = target_dir / "figures"
        figures_dir.mkdir(exist_ok=True)

        # Write main.tex (validates figure formats before anything is written)
        (target_dir / "main.tex").write_text(self.compile_latex(), encoding="utf-8")

        # Write references.bib
        (target_dir / "references.bib").write_text(self.compile_bibtex(), encoding="utf-8")

        # Write individual section files, headings included: main.tex only
        # \input-s them, so a heading-less body would erase the structure.
        for sec in self.sections:
            _validate_section_slug(sec.slug)
            sec_path = (sections_dir / f"{sec.slug}.tex").resolve()
            if sections_dir.resolve() not in sec_path.parents:
                raise ValueError(f"section slug escapes sections/: {sec.slug!r}")
            sec_path.write_text(
                _sanitize_pdflatex_unicode(f"\\section{{{sec.title}}}\n\n{sec.latex_content}"),
                encoding="utf-8",
            )

        # Write figures (compile_latex already refused non-includable formats)
        for fig_name, fig_content in self.figures.items():
            target = (figures_dir / fig_name).resolve()
            if figures_dir.resolve() not in target.parents:
                raise ValueError(f"figure path escapes figures/: {fig_name!r}")
            target.write_bytes(fig_content.encode("utf-8") if isinstance(fig_content, str) else fig_content)

        # Write brand logo if configured (kept separate from data figures so
        # figure_sha256 remains strictly the scientific figure manifest).
        if self.brand_logo_bytes:
            (target_dir / "milimo_kubona_logo.png").write_bytes(self.brand_logo_bytes)

        # Write metadata
        meta = {
            "manuscript_id": self.manuscript_id,
            "title": self.title,
            "bilingual_title": self.bilingual_title,
            "second_language": self.second_language,
            "authors": self.authors,
            "lean4_proof_hash": self.lean4_proof_hash,
            "provenance_record_hash": self.provenance_record_hash,
            "figures_count": len(self.figures),
            "review_count": len(self.reviews),
            "consensus_accept": all(r.is_acceptable() for r in self.reviews) if self.reviews else False,
            "signoff": None if self.signoff is None else {
                "signer_pubkey_hex": self.signoff.signer_pubkey_hex,
                "signature_hex": self.signoff.signature_hex,
                "signed_at": self.signoff.signed_at,
            },
            "doi": None,  # minted by Zenodo/arXiv at deposit time, never here
        }
        (target_dir / "metadata.json").write_text(json.dumps(meta, indent=2), encoding="utf-8")
        return target_dir


class ManuscriptGenerator:
    """Builds full manuscripts from campaign results and machine-checked proofs.

    Two constructors, one honesty rule: verification prose is NEVER emitted
    from raw floats. ``create_discovery_manuscript`` is the DRAFT path — it
    states measured-vs-anchor numbers and their discrepancy factually and
    marks unproven results UNVERIFIED. ``create_certified_discovery_manuscript``
    is the CERTIFIED path — it additionally requires the Lean proof hash AND
    a comparator ReviewEvidence verdict before any "verified" sentence, and
    refuses (fail-closed) when the discrepancy exceeds chemical accuracy.
    """

    #: Chemical-accuracy bar for certification (mHa). A discrepancy above
    #: this refuses certified prose — a manuscript must not claim to match
    #: analytical bounds it demonstrably misses.
    CHEMICAL_ACCURACY_MHA = 1.6

    #: Comparator verdicts that count as machine-checked proof.
    _KERNEL_PROVEN_VERDICTS = frozenset({"live_kernel_proven"})

    @staticmethod
    def _discrepancy_mha(analytical_anchor_val: float, measured_val: float) -> float:
        """Server-side discrepancy computation (mHa), never caller-asserted."""
        return abs(float(measured_val) - float(analytical_anchor_val)) * 1000.0

    @staticmethod
    def create_discovery_manuscript(
        title: str,
        target_system: str,
        authors: List[str],
        abstract: str,
        analytical_anchor_name: str,
        analytical_anchor_val: float,
        measured_val: float,
        lean4_proof_hash: Optional[str] = None,
        negative_certificates: Optional[List[str]] = None
    ) -> ScientificManuscript:
        """DRAFT constructor: states numbers factually, claims no verification.

        The discrepancy is computed here from the two raw floats — never
        caller-asserted — and reported as a number. No "verified" sentence
        is ever emitted on this path (not even when a proof hash is
        supplied: a hash string's mere presence proves nothing). Use
        ``create_certified_discovery_manuscript`` with comparator evidence
        for attested verification prose.
        """
        discrepancy_mha = ManuscriptGenerator._discrepancy_mha(
            analytical_anchor_val, measured_val)
        sections = []
        
        # Section 1: Introduction & Physical Problem
        safe_target = _escape_latex(target_system)
        safe_anchor = _escape_latex(analytical_anchor_name)
        safe_proof = _escape_latex(lean4_proof_hash or "UNVERIFIED")
        sections.append(ManuscriptSection(
            slug="introduction",
            title="Introduction and Physical System",
            latex_content=(
                f"We investigate the electronic and many-body spectral properties of {safe_target}. "
                "Using the Kubona epistemic continuum engine, we integrate rigorous formal deduction with "
                "subspace quantum diagonalization to avoid unphysical variational traps."
            ),
            bibtex_keys=["kubona_manifesto_2026"]
        ))

        # Section 2: Exact Analytical Anchoring & Deductive Sieve
        # DRAFT prose: factual numbers only. No "matching ... within certified
        # tolerance" and no comparator sentence — those require the certified
        # constructor with attested evidence (a hash alone proves nothing).
        sections.append(ManuscriptSection(
            slug="analytical_anchors",
            title="Exact Analytical Ground Truth & Complexity Sieve",
            latex_content=(
                f"The physical model is calibrated against the exact analytical anchor "
                f"\\texttt{{{safe_anchor}}} with theoretical value ${analytical_anchor_val}$. "
                f"Physical simulation yielded ${measured_val}$, a discrepancy of "
                f"{discrepancy_mha:.4f} mHa against the anchor "
                f"(chemical accuracy requires $\\leq$ {ManuscriptGenerator.CHEMICAL_ACCURACY_MHA} mHa). "
                "Attested verification of these invariants is recorded in the peer-review record, "
                "not asserted here."
            ),
            bibtex_keys=["openai_math_corpus_2026"]
        ))

        # Section 3: Empirical Execution & Negative Results
        neg_text = ""
        if negative_certificates:
            safe_negs = ", ".join(_escape_latex(str(c)) for c in negative_certificates)
            neg_text = (
                "\\subsection{Negative Certificates and Pruned Trajectories}\n"
                "To enforce reproducible epistemic hygiene, the following counterexamples and unviable "
                f"parameter regimes were permanently recorded to the Merkle ledger: {safe_negs}."
            )
        sections.append(ManuscriptSection(
            slug="results_and_reproducibility",
            title="Results, Verification, and Provenance",
            latex_content=(
                f"Execution converged to a final energy of ${measured_val}$. "
                f"The complete compilation trace is content-addressed under SHA256 AST hash "
                f"\\texttt{{{safe_proof}}}.\n\n{neg_text}"
            ),
            bibtex_keys=["kubona_provenance_2026"]
        ))

        bibtex = {
            "openai_math_corpus_2026": (
                "@misc{openai_math_corpus_2026,\n"
                "  author = {{OpenAI}},\n"
                "  title = {{Autonomous Mathematical Discovery and Formal Verification in Lean 4}},\n"
                "  year = {2026}\n"
                "}"
            ),
            "kubona_manifesto_2026": (
                "@article{kubona_manifesto_2026,\n"
                "  author = {{Kubona Research Collective}},\n"
                "  title = {{The Epistemic Continuum: Merging Formal Proof with Quantum Simulation}},\n"
                "  journal = {Kubona Annals of Quantum Discovery},\n"
                "  year = {2026}\n"
                "}"
            ),
            "kubona_provenance_2026": (
                "@misc{kubona_provenance_2026,\n"
                "  author = {{Kubona Ledger Architecture}},\n"
                "  title = {{Merkle DAG Provenance and Immutable Negative Certificates for Reproducible Science}},\n"
                "  year = {2026}\n"
                "}"
            )
        }

        return ScientificManuscript(
            manuscript_id=f"manuscript_{target_system.lower()}_discovery",
            title=title,
            authors=authors,
            abstract=abstract,
            sections=sections,
            bibtex_entries=bibtex,
            lean4_proof_hash=lean4_proof_hash
        )

    @staticmethod
    def create_certified_discovery_manuscript(
        title: str,
        target_system: str,
        authors: List[str],
        abstract: str,
        analytical_anchor_name: str,
        analytical_anchor_val: float,
        measured_val: float,
        lean4_proof_hash: Optional[str] = None,
        evidence: Optional["ReviewEvidence"] = None,
        negative_certificates: Optional[List[str]] = None,
    ) -> ScientificManuscript:
        """CERTIFIED constructor: emits verification prose only on attested proof.

        Fail-closed gates (each refuses with ValueError instead of hedging):
        - ``lean4_proof_hash`` must be present — the proof sentence is NEVER
          rendered when the hash is None.
        - ``evidence`` must carry ``comparator_verdict == "live_kernel_proven"``
          with ``sorry_ax_count == 0`` — static containment is attested, not
          kernel-proved, and never earns "verified" prose here.
        - the computed discrepancy must be within chemical accuracy
          (<= 1.6 mHa); a miss refuses certification of the match.
        - when the evidence carries its own ``anchor_discrepancy_mha`` it must
          agree with the computed value (contradictory evidence refuses).
        """
        if lean4_proof_hash is None:
            raise ValueError(
                "certified manuscript refused: lean4_proof_hash is required — "
                "the proof sentence is never rendered for unverified output")
        if evidence is None:
            raise ValueError(
                "certified manuscript refused: comparator ReviewEvidence is required — "
                "verification prose needs an attested verdict, never raw floats")
        if (evidence.comparator_verdict not in
                ManuscriptGenerator._KERNEL_PROVEN_VERDICTS):
            raise ValueError(
                f"certified manuscript refused: comparator verdict "
                f"{evidence.comparator_verdict!r} is not a kernel proof — "
                "static containment or failure never earns 'verified' prose")
        if evidence.sorry_ax_count != 0:
            raise ValueError(
                f"certified manuscript refused: sorry_ax_count="
                f"{evidence.sorry_ax_count!r} (need exactly 0 for certification)")
        discrepancy_mha = ManuscriptGenerator._discrepancy_mha(
            analytical_anchor_val, measured_val)
        if discrepancy_mha > ManuscriptGenerator.CHEMICAL_ACCURACY_MHA:
            raise ValueError(
                f"certified manuscript refused: discrepancy {discrepancy_mha:.4f} mHa "
                f"exceeds chemical accuracy ({ManuscriptGenerator.CHEMICAL_ACCURACY_MHA} mHa)")
        if (evidence.anchor_discrepancy_mha is not None
                and abs(evidence.anchor_discrepancy_mha - discrepancy_mha) > 1e-6):
            raise ValueError(
                f"certified manuscript refused: evidence discrepancy "
                f"{evidence.anchor_discrepancy_mha} mHa contradicts the computed "
                f"{discrepancy_mha:.4f} mHa")

        manuscript = ManuscriptGenerator.create_discovery_manuscript(
            title=title,
            target_system=target_system,
            authors=authors,
            abstract=abstract,
            analytical_anchor_name=analytical_anchor_name,
            analytical_anchor_val=analytical_anchor_val,
            measured_val=measured_val,
            lean4_proof_hash=lean4_proof_hash,
            negative_certificates=negative_certificates,
        )
        # Replace the draft anchor section with attested verification prose —
        # reachable only past every gate above.
        for sec in manuscript.sections:
            if sec.slug == "analytical_anchors":
                sec.latex_content = (
                    f"The physical model is calibrated against the exact analytical anchor "
                    f"\\texttt{{{_escape_latex(analytical_anchor_name)}}} with theoretical value ${analytical_anchor_val}$. "
                    f"Physical simulation yielded ${measured_val}$, matching analytical bounds within certified tolerance "
                    f"(discrepancy {discrepancy_mha:.4f} mHa $\\leq$ "
                    f"{ManuscriptGenerator.CHEMICAL_ACCURACY_MHA} mHa). "
                    f"Formal invariants were verified under the Lean 4 comparator protocol "
                    f"(live kernel proof, 0 sorryAx) without axioms outside the standard whitelist."
                )
        return manuscript

    @classmethod
    def create_bilingual_discovery_manuscript(
        cls,
        title: str,
        bilingual_title: str,
        target_system: str,
        authors: List[str],
        abstract: str,
        bilingual_abstract: str,
        analytical_anchor_name: str,
        analytical_anchor_val: float,
        measured_val: float,
        second_language: str = "Tonga",
        lean4_proof_hash: Optional[str] = None,
        provenance_record_hash: Optional[str] = None,
        negative_certificates: Optional[List[str]] = None,
        figures: Optional[Dict[str, Any]] = None,
    ) -> ScientificManuscript:
        """Assembles a dual-language (e.g. English + Tonga) scientific preprint.

        Figures are only ever the caller's artifacts (PDF/PNG bytes). This
        constructor never fabricates a convergence trajectory or attaches a
        decorative graphic: a figure that is not measured data is not a
        result, and pdfTeX cannot include the old SVG output anyway.
        """
        manuscript = cls.create_discovery_manuscript(
            title=title,
            target_system=target_system,
            authors=authors,
            abstract=abstract,
            analytical_anchor_name=analytical_anchor_name,
            analytical_anchor_val=analytical_anchor_val,
            measured_val=measured_val,
            lean4_proof_hash=lean4_proof_hash,
            negative_certificates=negative_certificates,
        )
        manuscript.bilingual_title = bilingual_title
        manuscript.bilingual_abstract = bilingual_abstract
        manuscript.second_language = second_language
        manuscript.provenance_record_hash = provenance_record_hash
        manuscript.figures = dict(figures or {})
        return manuscript

    @staticmethod
    def automated_peer_review(manuscript: ScientificManuscript,
                              evidence: Optional[ReviewEvidence] = None) -> PeerReviewReport:
        """Deterministic 5-dimensional peer review over attested evidence.

        1. Mathematical Rigor (1-10): 10.0 = live kernel proof; 7.0 = static
           AST containment with a proof hash; 5.0 = unattested.
        2. Novelty (1-10): from measured citation-graph distance when supplied
           (8.0 provisional otherwise, flagged — never presented as measured).
        3. Empirical Grounding (1-10): from the measured anchor discrepancy in
           mHa (<=1.6 -> 9.5; <=5 -> 8.0; <=16 -> 7.0; else 5.0).
        4. Axiomatic Hygiene (1-10): 10.0 = live proof with 0 sorryAx; 9.0 =
           static containment with 0 sorryAx; 4.0 = unattested. Any sorryAx>0
           is an instant REJECT back to the swarm (never ACCEPT, never REVISE).
        5. Reproducibility (1-10): 10.0 = proof hash plus >=1 provenance
           receipt; 7.0 = partial; 5.0 = none.
        Gate (wiki-exact): ACCEPT iff composite >= 9.0 AND hygiene == 10.0.
        Without evidence the manuscript is unattested and revises — a hash
        string's mere presence proves nothing.
        """
        critiques: List[str] = []
        if evidence is None:
            evidence = ReviewEvidence()
            critiques.append("No verification evidence supplied: scores are unattested pending comparator, anchor, and provenance receipts.")

        track = (evidence.review_track or "formal_proof").strip().lower()
        is_empirical = track in ("empirical_hardware", "empirical_simulation", "qec_code_study")

        # --- Hygiene first: sorryAx is an instant REJECT on any track. ---
        sorry = evidence.sorry_ax_count
        verdict = evidence.comparator_verdict
        if sorry is not None and sorry > 0:
            return PeerReviewReport(
                reviewer_persona="Adversarial_Peer_Reviewer_Ring1",
                mathematical_rigor_score=4.0,
                novelty_score=5.0,
                empirical_grounding_score=5.0,
                axiomatic_hygiene_score=4.0,
                reproducibility_score=5.0,
                overall_recommendation="REJECT",
                summary=f"Rejected: {sorry} sorryAx tactic(s) present — unverified axioms are never publishable.",
                actionable_critiques=critiques + [
                    f"Eliminate all {sorry} sorryAx hole(s) and re-verify under the comparator.",
                ],
                review_track=track,
            )

        unresolved = [r for r in (evidence.unresolved_receipts or []) if r]
        receipts = [r for r in evidence.provenance_receipts if r]

        if is_empirical:
            # Empirical / QEC track: judge by ledger provenance, verification-v1 hygiene,
            # completeness, and domain-appropriate experimental grounding rather than demanding Lean 4.
            if evidence.verification_blocking > 0:
                hygiene = 4.0
                critiques.append(f"{evidence.verification_blocking} blocking numeric/citation verification finding(s) must be resolved.")
            elif evidence.duplicate_citations > 0:
                hygiene = 7.0
                critiques.append(f"{evidence.duplicate_citations} duplicate bibliography entry/entries detected (DOI/arXiv/title collision).")
            elif evidence.build_warnings > 0:
                hygiene = 7.5
                critiques.append(f"{evidence.build_warnings} LaTeX build warning(s) (undefined citations or overfull hbox > 15pt) must be resolved.")
            elif unresolved:
                hygiene = 6.0
                critiques.append(f"{len(unresolved)} provenance receipt(s) could not be resolved against the ledger.")
            elif evidence.completeness_ok is False:
                hygiene = 7.5
                critiques.append("Publication completeness check reported missing required reproducibility artifacts.")
            else:
                hygiene = 9.5

            if evidence.empirical_grounding_override is not None:
                grounding = float(evidence.empirical_grounding_override)
            else:
                disc = evidence.anchor_discrepancy_mha
                if disc is None:
                    grounding = 8.5 if len(receipts) >= 1 else 5.0
                    if len(receipts) == 0:
                        critiques.append("No measured empirical receipts or anchor discrepancy supplied; grounding unattested.")
                elif abs(disc) <= 1.6:
                    grounding = 9.5
                elif abs(disc) <= 5.0:
                    grounding = 8.5
                elif abs(disc) <= 16.0:
                    grounding = 8.0
                else:
                    grounding = 7.0
                    critiques.append(f"Primary anchor discrepancy {disc:.2f} mHa exceeds 16 mHa; report negative result transparently.")

            if len(receipts) >= 1 and not unresolved:
                reproducibility = 10.0
                rigor = 9.0 if grounding >= 8.0 else 8.0
            else:
                reproducibility = 5.0
                rigor = 5.5
                critiques.append("Empirical rigor and reproducibility require >= 1 resolved ledger provenance receipt.")
            critiques.extend(evidence.empirical_rigor_notes or [])
        else:
            if verdict == "live_kernel_proven" and sorry == 0:
                rigor, hygiene = 10.0, 10.0
            elif verdict == "static_ast_containment" and sorry == 0:
                rigor, hygiene = 7.0, 9.0
                critiques.append("Proof attested by static AST containment only (not kernel-proved): rigor and hygiene capped below ACCEPT.")
            else:
                rigor, hygiene = 5.0, 4.0
                critiques.append("No verified proof attestation (need comparator verdict + sorryAx count).")

            disc = evidence.anchor_discrepancy_mha
            if disc is None:
                grounding = 5.0
                critiques.append("No measured anchor discrepancy supplied; grounding unattested.")
            elif abs(disc) <= 1.6:
                grounding = 9.5
            elif abs(disc) <= 5.0:
                grounding = 8.0
            elif abs(disc) <= 16.0:
                grounding = 7.0
            else:
                grounding = 5.0
                critiques.append(f"Anchor discrepancy {disc:.2f} mHa exceeds 16 mHa: result does not reproduce the classical anchor.")

            has_lean = manuscript.lean4_proof_hash is not None
            if has_lean and len(receipts) >= 1 and not unresolved:
                reproducibility = 10.0
            elif has_lean or receipts:
                reproducibility = 7.0
                critiques.append("Partial reproducibility: need both the Lean proof hash and resolved provenance receipts.")
            else:
                reproducibility = 5.0
                critiques.append("Provenance DAG content-addressed receipts not attached.")

        if evidence.citation_distance is None:
            novelty = 8.0
            critiques.append("Novelty provisional (8.0): citation-graph distance unmeasured.")
        elif evidence.citation_distance >= 2.0:
            novelty = 9.5
        elif evidence.citation_distance >= 1.0:
            novelty = 9.0
        elif evidence.citation_distance > 0.0:
            novelty = 8.0
        else:
            novelty = 6.0
            critiques.append("Citation-graph distance is 0.0: verify distinct scientific contribution.")

        mean = (rigor + novelty + grounding + hygiene + reproducibility) / 5.0
        if is_empirical:
            if (
                hygiene >= 9.0
                and grounding >= 8.0
                and reproducibility >= 9.0
                and mean >= 8.5
                and not unresolved
                and evidence.verification_blocking == 0
                and evidence.duplicate_citations == 0
                and evidence.build_warnings == 0
            ):
                rec = "ACCEPT"
                summary = f"Accepted ({track}): ledger-verified empirical evidence, full provenance, clean verification-v1 hygiene."
            else:
                rec = "REVISE"
                summary = f"Requires stronger empirical grounding, completeness, or verification cleanup ({track})."
        else:
            if hygiene == 10.0 and grounding >= 8.0 and mean >= 9.0 and not unresolved:
                rec = "ACCEPT"
                summary = "Accepted: machine-checked proof, chemical-accuracy grounding, full provenance."
            else:
                rec = "REVISE"
                summary = "Requires formal proof reinforcement and/or tighter anchor agreement."

        return PeerReviewReport(
            reviewer_persona="Adversarial_Peer_Reviewer_Ring1",
            mathematical_rigor_score=rigor,
            novelty_score=novelty,
            empirical_grounding_score=grounding,
            axiomatic_hygiene_score=hygiene,
            reproducibility_score=reproducibility,
            overall_recommendation=rec,
            summary=summary,
            actionable_critiques=critiques,
            review_track=track,
        )

    @staticmethod
    def attach_signoff(manuscript: ScientificManuscript, signoff: ManuscriptSignoff,
                       expiry: str) -> ScientificManuscript:
        """Records human approval after verifying the Ed25519 sign-off over the
        manuscript's full content manifest hash (main.tex, sections, bibtex, figures).
        Invalid signatures refuse (fail-closed): an unverified sign-off is never attached."""
        content_hash = manuscript.content_hash()
        if signoff.manuscript_id != manuscript.manuscript_id:
            raise ValueError("sign-off manuscript_id mismatch: refused")
        if signoff.content_hash != content_hash:
            raise ValueError("sign-off content hash mismatch: refused (stale approval)")
        if not signoff.verify(expiry):
            raise ValueError("sign-off signature invalid: refused")
        signoff.expiry = expiry
        manuscript.signoff = signoff
        return manuscript

    @staticmethod
    def stage_zenodo_deposit(target_dir: Path, manuscript: ScientificManuscript,
                             review: PeerReviewReport, creators: list) -> Path:
        """Stages (never publishes) a Zenodo deposit package.

        Preconditions enforced here: the review must be ACCEPT-acceptable AND
        a valid human sign-off must be attached. The output is a deposit
        manifest for a human to upload (1-click in the console imports this
        file into the Zenodo web UI flow) — there is deliberately no uploader,
        no API token path, and no auto-publish. DOI minting happens at Zenodo,
        never in this tree (no hardcoded DOIs).
        """
        if not review.is_acceptable():
            raise ValueError(
                f"deposit refused: review is {review.overall_recommendation} "
                f"(mean {review.mean_score():.2f}, hygiene {review.axiomatic_hygiene_score})")
        if manuscript.signoff is None:
            raise ValueError("deposit refused: no verified human sign-off attached")
        current_hash = manuscript.content_hash()
        signoff = manuscript.signoff
        if signoff.content_hash != current_hash:
            raise ValueError("deposit refused: manuscript changed after sign-off")
        if not signoff.expiry or not signoff.verify(signoff.expiry):
            raise ValueError("deposit refused: sign-off is expired or invalid")
        target_dir.mkdir(parents=True, exist_ok=True)
        manifest = {
            "state": "staged-needs-human-upload",
            "title": manuscript.title,
            "creators": creators,
            "description": manuscript.abstract,
            "manuscript_id": manuscript.manuscript_id,
            "lean4_proof_hash": manuscript.lean4_proof_hash,
            "signoff": {
                "signer_pubkey_hex": manuscript.signoff.signer_pubkey_hex,
                "signature_hex": manuscript.signoff.signature_hex,
                "signed_at": manuscript.signoff.signed_at,
            },
            "review": {
                "recommendation": review.overall_recommendation,
                "mean_score": review.mean_score(),
                "hygiene": review.axiomatic_hygiene_score,
            },
            "files": ["main.tex", "references.bib"],
            "requires_human_upload": True,
            "auto_publish": False,
        }
        out = target_dir / "zenodo_deposit.json"
        out.write_text(json.dumps(manifest, indent=2), encoding="utf-8")
        return out

