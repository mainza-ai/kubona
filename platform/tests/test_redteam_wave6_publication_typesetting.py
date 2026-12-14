"""Wave 6 red-team regression tests: multi-author LaTeX, float placement, QEC labels, figures, RO-Crate."""

from __future__ import annotations

import sys
from pathlib import Path

BRIDGE_DIR = str(Path(__file__).resolve().parents[1] / "bridge")
if BRIDGE_DIR not in sys.path:
    sys.path.insert(0, BRIDGE_DIR)

from kubona.science.manuscript import ManuscriptSection, ScientificManuscript  # noqa: E402
from manuscript_datasheet import (  # noqa: E402
    CANONICAL_METHOD_REFERENCES,
    build_data_availability_section,
    build_experiment_datasheet_section,
)
from manuscript_figures import _render_energy_benchmark, _render_qec_code_pareto  # noqa: E402
from manuscript_ops import _results_table  # noqa: E402


def test_rt03_multiauthor_twocolumn_latex_keeps_all_authors_and_real_orcid():
    draft = ScientificManuscript(
        manuscript_id="ms_rt03_test",
        title="Multi-Author Verification Test",
        authors=["Alice Researcher", "Bob Theorist"],
        structured_authors=[
            {
                "name": "Alice Researcher",
                "affiliation": "Quantum Lab Alpha",
                "orcid": "0000-0001-2345-6789",
                "corresponding": True,
                "credit_roles": ["Conceptualization", "Methodology"],
            },
            {
                "name": "Bob Theorist",
                "affiliation": "Quantum Lab Beta",
                "orcid": "https://orcid.org/0000-0002-9876-5432",
                "corresponding": False,
                "credit_roles": ["Formal Analysis"],
            },
        ],
        abstract="Abstract text.",
        sections=[ManuscriptSection(slug="intro", title="Introduction", latex_content="Body text.")],
        layout_profile="twocolumn",
    )
    tex = draft.compile_latex()
    assert r"\usepackage{authblk}" not in tex
    assert "Alice Researcher" in tex
    assert "Bob Theorist" in tex
    assert "Quantum Lab Alpha" in tex
    assert "Quantum Lab Beta" in tex
    assert "0000-0001-2345-6789" in tex
    assert "0000-0002-9876-5432" in tex
    assert "[ORCID]" not in tex
    assert "Corresponding author." in tex


def test_rt04_and_rt05_no_tp_floats_and_no_mid_token_qec_truncation():
    rows = [
        {
            "job_id": "12345678-1234-1234-1234-1234567890ab",
            "kind": "qec_code_eval",
            "code_name": "BB(6,6) [[72,12,6]] Gross Code",
            "n": 72,
            "k": 12,
            "d": 6,
            "d_kind": "proved",
            "fom": 6.0,
            "shots": 1000,
            "seed": 7,
        },
        {
            "job_id": "22345678-1234-1234-1234-1234567890ab",
            "kind": "qec_magic_state_search",
            "code_name": "Reed-Muller [[15,1,3]] (15-to-1 T)",
            "n": 15,
            "k": 1,
            "d": 3,
            "gamma": 2.465,
            "verified": True,
        },
        {
            "job_id": "32345678-1234-1234-1234-1234567890ab",
            "kind": "qec_code_eval",
            "code_name": "DegenerateZero [[12,0,0]]",
            "n": 12,
            "k": 0,
            "d": None,
            "degenerate": True,
            "scientific_outcome": "degenerate_k0",
        },
    ]
    datasheet = build_experiment_datasheet_section(rows)
    results_tbl = _results_table(rows)
    assert r"\begin{table*}[tp]" not in datasheet
    assert r"\begin{table*}[tp]" not in results_tbl
    assert r"\FloatBarrier" in datasheet
    # No mid-bracket truncation or duplicated [[n,k,d]] suffix!
    assert "[[72,12,6]] [[72,12,6]]" not in datasheet
    assert "Reed-Muller [[15,1,3]] (15-to-1 T)" in datasheet
    unwrapped = results_tbl.replace(r"\allowbreak{}", "").replace(r"\allowbreak ", "")
    assert "Gross Code" in unwrapped and "[[72,12,6]]" in unwrapped
    # Degenerate k=0 code must be excluded from Table 2 primary benchmarks!
    assert "DegenerateZero" not in results_tbl
    # Simulator-only rows omit empty Usage (s) / Circuit SHA / Counts SHA columns.
    assert "Usage (s)" not in datasheet


def test_rt25_data_availability_and_bibtex_completeness():
    da = build_data_availability_section([], "ms_rt25")
    assert "ro-crate-metadata.json" in da
    assert "ro_crate.json" not in da
    for key in ("Peruzzo2014", "Kandala2017", "Bravyi2024", "Steane1996", "Czarnik2021CDR"):
        entry = CANONICAL_METHOD_REFERENCES[key]
        assert "volume =" in entry and "pages =" in entry, key


def test_rt14_and_rt24_figures_render_sub_0_1_mha_and_filtered_qec_pareto():
    energy_rows = [
        {"job_id": "j1", "kind": "vqe", "delta_mha": 0.048, "ci95_mha": 0.02, "backend": "aer"},
        {"job_id": "j2", "kind": "vqe", "delta_mha": 4.25, "ci95_mha": 0.3, "backend": "ibm_fez", "hardware": True},
    ]
    fig1 = _render_energy_benchmark(energy_rows)
    assert fig1 is not None and fig1[1].startswith(b"\x89PNG")

    qec_rows = [
        {"job_id": "q1", "kind": "qec_code_eval", "code_name": "BB(6,6) [[72,12,6]]", "n": 72, "k": 12, "d": 6},
        {"job_id": "q2", "kind": "qec_magic_state_search", "code_name": "Reed-Muller [[15,1,3]]", "n": 15, "k": 1, "d": 3, "gamma": 2.465, "verified": True},
        {"job_id": "q3", "kind": "qec_magic_state_search", "code_name": "Unverified [[7,4,3]]", "n": 7, "k": 4, "d": 3, "verified": False},
        {"job_id": "q4", "kind": "qec_code_eval", "code_name": "Degenerate [[12,0,0]]", "n": 12, "k": 0, "d": 0, "degenerate": True},
    ]
    fig5 = _render_qec_code_pareto(qec_rows)
    assert fig5 is not None and fig5[1].startswith(b"\x89PNG")
    assert "across 2 evaluated QEC codes" in fig5[2]
    assert "$k d^2 / n$" in fig5[2]
