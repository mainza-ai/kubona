"""Regression tests for HTML5/Markdown companion LaTeX cosmetics (AUD-13)."""

from __future__ import annotations

import base64
import hashlib
import re
import sys
from pathlib import Path
from types import SimpleNamespace

BRIDGE_DIR = Path(__file__).resolve().parents[1] / "bridge"
if str(BRIDGE_DIR) not in sys.path:
    sys.path.insert(0, str(BRIDGE_DIR))

from manuscript_sections import (  # noqa: E402
    _clean_cell_text,
    _strip_latex_for_markdown,
    render_companion_html,
)


def test_clean_cell_text_strips_allowbreak_braces_and_mathrm() -> None:
    assert _clean_cell_text(r"steane\_\allowbreak{}7\_\allowbreak{}1\_\allowbreak{}3") == "steane_7_1_3"
    assert _clean_cell_text(r"surface\_\allowbreak{}d3") == "surface_d3"
    assert _clean_cell_text(r"W5-\allowbreak{}BB(\allowbreak{}3,\allowbreak{}3)\allowbreak{}") == "W5-BB(3,3)"
    assert _clean_cell_text(r"$d_{\mathrm{circ}}=3$") == "d_circ=3"
    assert "{}" not in _clean_cell_text(r"foo\_\allowbreak{}bar")


def test_strip_latex_for_markdown_strips_raggedright_and_math_wrappers() -> None:
    src = (
        r"\begin{sloppypar}\raggedright\begin{itemize}" + "\n"
        r"\item Circuit distance $d_{\mathrm{circ}}=3$ for \texttt{steane\_\allowbreak{}7\_\allowbreak{}1\_\allowbreak{}3}."
        + "\n"
        r"\end{itemize}\end{sloppypar}"
    )
    out = _strip_latex_for_markdown(src)
    assert r"\raggedright" not in out
    assert r"\mathrm" not in out
    assert "{}" not in out
    assert "d_circ=3" in out
    assert "steane_7_1_3" in out


def test_render_companion_html_has_no_latex_cell_or_prose_leaks() -> None:
    sec = SimpleNamespace(
        slug="results",
        title="Results",
        is_appendix=False,
        latex_content=(
            r"\begin{sloppypar}\raggedright\begin{itemize}" + "\n"
            r"\item Evaluated $d_{\mathrm{circ}}=3$." + "\n"
            r"\end{itemize}\end{sloppypar}" + "\n\n"
            r"\begin{table*}[tp]\centering" + "\n"
            r"\begin{tabularx}{\linewidth}{@{}lXc@{}}" + "\n"
            r"\toprule Code & Metric & Distance \\ \midrule" + "\n"
            r"steane\_\allowbreak{}7\_\allowbreak{}1\_\allowbreak{}3 & LER 0.01 & $d_{\mathrm{circ}}=3$ \\" + "\n"
            r"W5-\allowbreak{}BB(\allowbreak{}3,\allowbreak{}3)\allowbreak{} & LER 0.09 & $d_{\mathrm{circ}}=3$ \\" + "\n"
            r"\bottomrule\end{tabularx}\caption{QEC benchmark}\end{table*}"
        ),
    )
    doc = render_companion_html(
        title="Test Paper",
        authors=["Alice"],
        abstract="Abstract.",
        doc_type="academic_preprint",
        sections=[sec],
        citations=[],
    )
    assert "<table>" in doc
    assert "steane_7_1_3" in doc
    assert "W5-BB(3,3)" in doc
    assert "d_circ=3" in doc
    assert "{}" not in doc
    assert r"\raggedright" not in doc
    assert r"\mathrm" not in doc
    assert r"\begin{table" not in doc

def test_companion_html_style_hash_matches_console_csp_allowlist() -> None:
    doc = render_companion_html(
        title="Style Hash Paper",
        authors=["Alice"],
        abstract="Abstract.",
        doc_type="white_paper",
        sections=[],
        citations=[],
    )
    style = re.search(r"<style>(.*?)</style>", doc, re.S)
    assert style is not None
    digest = base64.b64encode(hashlib.sha256(style.group(1).encode("utf-8")).digest()).decode("ascii")
    assert digest == "Os/plNdRwt5fPSMjT/VyFe4/HN6MbcmljepObqr28V0="
    headers = (Path(__file__).resolve().parents[1] / "console/src/lib/securityHeaders.ts").read_text()
    assert f"'sha256-{digest}'" in headers, "Console CSP style hash drifted from HTML5 reader <style>"
    assert "style-src 'self' 'unsafe-inline'" not in headers
