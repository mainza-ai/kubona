"""Manuscript authoring/build contract (R0/R3).

These tests pin the honesty rules that make a manuscript a result rather
than a template: no invented numbers, no decorative figures, unresolved
receipts earn no credit, and the PDF build is byte-reproducible.
"""

from __future__ import annotations

import base64
import re
import shutil
import subprocess

import pytest

import manuscript_ops

def _tex_class_available(name: str) -> bool:
    try:
        out = subprocess.run(["kpsewhich", f"{name}.cls"], capture_output=True, text=True, timeout=20)
        return bool(out.stdout.strip())
    except Exception:
        return False


def _require_tex_class(name: str) -> None:
    if not _tex_class_available(name):
        pytest.skip(f"{name}.cls is not installed in this TeX distribution")


PNG = base64.b64decode(
    "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
)


def _campaign(measured: bool = True) -> dict:
    rows = [
        {
            "job_id": "job-vqe-1",
            "kind": "vqe",
            "energy": -1.1372 if measured else None,
            "energy_exact": -1.1370,
            "fci_exact_energy": -1.1370,
            "delta": 0.2 if measured else None,
            "delta_mha": 0.2 if measured else None,
            "ci95_mha": 0.3 if measured else None,
            "converged": True if measured else None,
            "optimizer_status": "converged" if measured else None,
            "backend": "aer_simulator",
            "measured": measured,
            "claimable": True,
        },
        {
            "job_id": "job-spin-1",
            "kind": "spin_chain",
            "energy": -3.009,
            "energy_exact": -3.00902,
            "delta": 0.02,
            "backend": "exact",
            "measured": True,
            "claimable": False,
        },
    ]
    return {
        "session_id": "sess-1",
        "research_goal": "Reproduce the H2 ground-state energy",
        "target_system": "H2",
        "experiments": rows if measured else [],
        "measurement": ({"measured": True, "energy": -1.1372, "fci_exact_energy": -1.1370,
                         "job_id": "job-vqe-1", "backend": "aer_simulator"}
                        if measured else {}),
        "notebook": ({"quantum_energy": -1.1372, "classical_energy": -1.1370, "delta_mha": 0.2}
                     if measured else None),
    }


def _req(**over) -> dict:
    req = {
        "manuscript_id": "ms_test",
        "title": "Measured H2 results",
        "authors": ["Operator"],
        "target_system": "H2",
        "campaign": _campaign(),
        "evidence": {"resolved_receipts": ["job-vqe-1"], "unresolved_receipts": []},
    }
    req.update(over)
    return req


def test_draft_uses_only_measured_rows_and_makes_no_verification_claim():
    resp = manuscript_ops.run(_req())
    assert resp["ok"], resp
    assert "2 measured result(s)" in resp["abstract"]
    assert "chemical accuracy" in resp["abstract"]
    results = next(s for s in resp["sections"] if s["slug"] == "results")
    assert "job-vqe-1" in results["latex"]
    assert "-1.137200" in results["latex"]
    assert "job-spin-1" in results["latex"]
    assert "job-not-measured" not in results["latex"]
    provenance = next(s for s in resp["sections"] if s["slug"] == "provenance")
    assert "resolved against ledger records" in provenance["latex"]
    assert "unverified" in provenance["latex"].lower()
    assert "verified under the Lean 4 comparator" not in provenance["latex"]
    assert resp["review"]["recommendation"] == "REVISE"
    assert resp["review"]["acceptable"] is False


def test_primary_measurement_is_folded_once():
    """A real VQE fold puts the point in measurement/notebook, not experiments.

    The first live build printed "no measured result" for a completed VQE run;
    this pins the promotion of the primary point into the results table.
    """
    campaign = {
        "target_system": "H2",
        "research_goal": "H2 ground state",
        "experiments": [],
        "measurement": {
            "measured": True, "energy": -1.1221, "fci_exact_energy": -1.1373,
            "job_id": "job-primary", "backend": "qiskit-aer-simulator",
            "claimable": False,
        },
        "notebook": {"quantum_energy": -1.1221, "classical_energy": -1.1373, "delta_mha": 15.19},
    }
    resp = manuscript_ops.run(_req(campaign=campaign))
    assert resp["ok"], resp
    assert "1 measured result(s)" in resp["abstract"]
    results = next(s for s in resp["sections"] if s["slug"] == "results")
    assert "job-primary" in results["latex"]
    assert "-1.122100" in results["latex"]


def test_unresolved_receipts_are_named_and_earn_no_credit():
    resp = manuscript_ops.run(_req(evidence={
        "resolved_receipts": [],
        "unresolved_receipts": ["job-forged"],
    }))
    assert resp["ok"], resp
    provenance = next(s for s in resp["sections"] if s["slug"] == "provenance")
    assert "did NOT resolve" in provenance["latex"]
    assert "job-forged" in provenance["latex"]
    assert resp["review"]["reproducibility"] <= 7.0


def test_no_measured_rows_produces_no_numbers_and_no_table():
    resp = manuscript_ops.run(_req(campaign=_campaign(measured=False)))
    assert resp["ok"], resp
    assert "no measured result" in resp["abstract"].lower()
    results = next(s for s in resp["sections"] if s["slug"] == "results")
    assert "intentionally empty" in results["latex"]
    assert "tabular" not in results["latex"]


def test_figures_must_be_includable_images_and_are_declared():
    resp = manuscript_ops.run(_req(figures=[{"name": "convergence.png",
                                             "content_b64": base64.b64encode(PNG).decode()}]))
    assert resp["ok"], resp
    results = next(s for s in resp["sections"] if s["slug"] == "results")
    assert r"\includegraphics[width=0.9\linewidth]{figures/convergence.png}" in results["latex"]
    assert "convergence.png" in resp["figure_sha256"]


@pytest.mark.parametrize("name", ["convergence.svg", "../escape.png", "a/b.png", "x.exe"])
def test_figures_refuse_unsafe_or_unincludable_names(name):
    resp = manuscript_ops.run(_req(figures=[{"name": name,
                                             "content_b64": base64.b64encode(PNG).decode()}]))
    assert resp["ok"] is False
    assert resp["error_code"] == "invalid_request"


def test_figure_payload_must_match_its_extension_magic():
    resp = manuscript_ops.run(_req(figures=[{"name": "plot.png",
                                             "content_b64": base64.b64encode(b"not an image").decode()}]))
    assert resp["ok"] is False
    assert resp["error_code"] == "invalid_request"


def test_citations_become_bibtex_and_a_cite():
    resp = manuscript_ops.run(_req(citations=[{
        "key": "10.1234/example", "title": "Prior work", "authors": "Doe, J.",
        "year": 2024, "doi": "10.1234/example",
    }]))
    assert resp["ok"], resp
    intro = next(s for s in resp["sections"] if s["slug"] == "introduction")
    assert r"\cite{10_1234_example}" in intro["latex"]
    assert "@misc{10_1234_example" in resp["bibtex"]
    assert "doi = {10.1234/example}" in resp["bibtex"]


requires_tex = pytest.mark.skipif(shutil.which("pdflatex") is None,
                                  reason="pdfTeX not installed in this environment")


@requires_tex
def test_build_is_byte_reproducible_and_ships_the_source():
    first = manuscript_ops.run(_req(build=True, source_date_epoch=1700000000))
    second = manuscript_ops.run(_req(build=True, source_date_epoch=1700000000))
    assert first["ok"], first
    assert second["ok"], second
    assert first["build"]["build_hash"] == second["build"]["build_hash"]
    names = {a["name"] for a in first["build"]["artifacts"]}
    assert {"main.tex", "main.pdf", "references.bib", "sections/results.tex", "build.log"} <= names
    log = base64.b64decode(next(a for a in first["build"]["artifacts"] if a["name"] == "build.log")["content_b64"])
    assert b"pdfTeX" in log
    assert b"/tmp/kubona-ms-" not in log, "build log leaked the host temp path"
    pdf = next(a for a in first["build"]["artifacts"] if a["name"] == "main.pdf")
    raw = base64.b64decode(pdf["content_b64"])
    assert raw.startswith(b"%PDF-")
    assert len(raw) > 1024


@requires_tex
def test_build_without_measured_rows_still_compiles_and_says_so():
    resp = manuscript_ops.run(_req(campaign=_campaign(measured=False), build=True,
                                   source_date_epoch=1700000000))
    assert resp["ok"], resp
    assert resp["build"]["build_hash"]


def test_citation_keys_that_collide_get_distinct_entries():
    resp = manuscript_ops.run(_req(citations=[
        {"key": "10.1/x", "title": "First", "authors": "A", "year": 2024},
        {"key": "10.1_x", "title": "Second", "authors": "B", "year": 2024},
    ]))
    assert resp["ok"], resp
    keys = [c["key"] for c in resp["citations"]]
    assert keys == ["10_1_x", "10_1_x_2"]
    intro = next(s for s in resp["sections"] if s["slug"] == "introduction")
    assert r"\cite{10_1_x}" in intro["latex"]
    assert r"\cite{10_1_x_2}" in intro["latex"]
    assert "@misc{10_1_x," in resp["bibtex"]
    assert "@misc{10_1_x_2," in resp["bibtex"]


def test_target_markup_is_escaped_in_section_latex():
    resp = manuscript_ops.run(_req(target_system="custom_H2 100%"))
    assert resp["ok"], resp
    intro = next(s for s in resp["sections"] if s["slug"] == "introduction")
    assert r"custom\_H2 100\%" in intro["latex"]
    assert "custom_H2 100%" not in intro["latex"]


def test_provenance_list_is_bounded_and_says_so():
    receipts = [f"job-{i}" for i in range(45)]
    resp = manuscript_ops.run(_req(evidence={"resolved_receipts": receipts,
                                             "unresolved_receipts": []}))
    assert resp["ok"], resp
    provenance = next(s for s in resp["sections"] if s["slug"] == "provenance")
    assert "5 further resolved receipt(s) are omitted" in provenance["latex"]
    assert "job-44" not in provenance["latex"]


@requires_tex
def test_build_accepts_a_hostile_target_without_breaking_latex():
    resp = manuscript_ops.run(_req(target_system="custom_H2 100% & #1", build=True,
                                   source_date_epoch=1700000000))
    assert resp["ok"], resp
    assert resp["build"]["build_hash"]


def test_verified_kernel_proof_can_reach_accept():
    resp = manuscript_ops.run(_req(evidence={
        "resolved_receipts": ["job-vqe-1"],
        "unresolved_receipts": [],
        "lean_proof_hash": "a" * 64,
        "lean_proof_verified": True,
        "comparator_verdict": "live_kernel_proven",
        "sorry_ax_count": 0,
    }))
    assert resp["ok"], resp
    assert resp["review"]["recommendation"] == "ACCEPT"
    assert resp["review"]["hygiene"] == 10.0


def test_64_char_citation_key_collision_and_author_preservation_and_year_escape():
    long_prefix = "a" * 64
    resp = manuscript_ops.run(_req(
        authors=["Ada Lovelace", "Grace Hopper"],
        citations=[
            {"key": long_prefix + "_first", "title": "Paper 1", "authors": "Cited One", "year": "2026}, note={\\write18{id}"},
            {"key": long_prefix + "_second", "title": "Paper 2", "authors": "Cited Two", "year": "2025"},
        ],
    ))
    assert resp["ok"], resp
    keys = [c["key"] for c in resp["citations"]]
    assert len(set(keys)) == 2
    assert all(len(k) <= 64 for k in keys)
    # Manuscript authors must not be overwritten by citation author string.
    assert r"\author{Ada Lovelace \and Grace Hopper}" in resp["main_tex"]
    # Crafted year must be escaped so it cannot break out of BibTeX braces.
    assert r"\write18" not in resp["bibtex"]


def test_reportable_rows_include_zne_krylov_pes_lattice_dmrg_and_conjecture():
    """W3-01 / N-02: mitigated hardware and non-measured scientific analyses
    must appear in the PDF results table with explicit status markers while
    unmeasured VQE placeholder rows stay excluded.
    """
    campaign = {
        "target_system": "Wave3-Multi",
        "research_goal": "Verify all settled scientific kinds appear in table",
        "experiments": [
            {"job_id": "job-vqe-raw", "kind": "vqe", "measured": True, "energy": -1.13, "fci_exact_energy": -1.1373, "backend": "ibm_fez"},
            {"job_id": "job-vqe-zne", "kind": "vqe", "measured": False, "mitigated": True, "energy": -1.135, "fci_exact_energy": -1.1373, "backend": "ibm_kingston"},
            {"job_id": "job-krylov", "kind": "krylov", "measured": False, "ground_state_energy": -1.1373, "exact_energy": -1.1373, "backend": "statevector"},
            {"job_id": "job-pes", "kind": "hardware_pes", "measured": False, "mitigated": True, "points": [{"energy": -1.137, "delta_mha": 0.4}, {"energy": -0.95, "delta_mha": 8.1}], "backend": "ibm_kingston"},
            {"job_id": "job-lattice", "kind": "lattice_dynamics", "measured": False, "energy_initial": -6.2, "times": [{"loschmidt_echo": 0.01, "zz_correlator_mean": 0.21}], "model": "tfim-2d"},
            {"job_id": "job-dmrg", "kind": "thermodynamic_limit", "measured": False, "energy_per_site": -1.7279, "exact_energy_per_site": -1.7726, "max_bond_dim": 32, "model": "xxz"},
            {"job_id": "job-conj", "kind": "conjecture", "measured": False, "status": "no_law_verified"},
            {"job_id": "job-placeholder", "kind": "vqe", "measured": False, "energy": -999.0},
        ],
    }
    resp = manuscript_ops.run(_req(campaign=campaign))
    assert resp["ok"], resp
    results = next(s for s in resp["sections"] if s["slug"] == "results")["latex"]
    for expected in ("job-vqe-raw", "job-vqe-zne", "job-krylov", "job-pes", "job-lattice", "job-dmrg", "job-conj"):
        assert expected in results, f"missing {expected} in results table:\n{results}"
    assert "mitigated" in results
    assert "subspace" in results
    assert "exact-sim" in results
    assert "dmrg" in results
    assert "conjecture" in results
    assert "job-placeholder" not in results


def test_exact_anchor_prefers_fci_over_ansatz_energy_exact():
    """Gap 2 fix: generic VQE stores noiseless ansatz expectation in energy_exact
    and the real classical anchor in fci_exact_energy; the table must print FCI."""
    campaign = {
        "target_system": "Hydrogen Molecule (H2)",
        "research_goal": "H3+ proton transfer barrier",
        "experiments": [
            {
                "job_id": "34a568cf-b597-44be-b62c-2b7d157b515c",
                "kind": "vqe",
                "molecule": "H3+",
                "measured": True,
                "energy": -1.244587,
                "energy_exact": -1.250394,
                "fci_exact_energy": -1.262000,
                "delta_mha": 17.4138,
                "backend": "qiskit-aer-simulator",
            },
        ],
    }
    resp = manuscript_ops.run(_req(campaign=campaign, target_system=""))
    assert resp["ok"], resp
    intro = next(s for s in resp["sections"] if s["slug"] == "introduction")["latex"]
    assert "H3+" in intro, "stale H2 default must be overridden by actual job molecule"
    results = next(s for s in resp["sections"] if s["slug"] == "results")["latex"]
    assert "-1.262000" in results, "table must display FCI anchor, not ansatz energy_exact"
    assert "-1.250394" not in results
    assert "34a568cf" in results
    appendix = next(s for s in resp["sections"] if s["slug"] == "appendix_provenance")["latex"]
    assert "34a568cf-b597-44be-b62c-2b7d157b515c" in appendix


@requires_tex
def test_white_paper_and_companion_markdown_html_with_auto_figures():
    """Phases 2-4: white_paper compiles cleanly with auto-generated PNG figures,
    economics/governance section, and companion paper.md + paper.html exports."""
    campaign = {
        "target_system": "H2",
        "research_goal": "DARPA QBI Cross-Heron Utility Certification",
        "experiments": [
            {"job_id": "a7914795-c53d-4338-82fc-cf8c433e1613", "kind": "vqe_hardware", "measured": True, "hardware": True, "energy": -1.1266, "fci_exact_energy": -1.1373, "delta_mha": 10.68, "ci95_mha": 12.5, "shots": 1024, "backend": "ibm_fez", "vendor_ref": "v_fez_1", "calibration_snapshot_id": "cal_abc123"},
            {"job_id": "b053f9f0-8ea9-44d4-a35f-3910f68cdf1f", "kind": "vqe_hardware", "measured": False, "mitigated": True, "hardware": True, "energy": -1.1281, "fci_exact_energy": -1.1373, "delta_mha": 9.24, "ci95_mha": 12.4, "shots": 1024, "backend": "ibm_kingston", "vendor_ref": "v_king_1", "calibration_snapshot_id": "cal_def456"},
        ],
        "hypotheses": [{"id": "hyp-1", "statement": "ZNE reduces error on ibm_kingston", "status": "supported", "elo_rating": 1542.0}],
        "predictions": [{"claim": "Kingston ZNE < 15 mHa", "predicted_value": 10.0, "observed_value": 9.24, "z_score": -0.3}],
    }
    resp = manuscript_ops.run(_req(
        campaign=campaign,
        document_type="white_paper",
        subtitle="Cross-Processor Benchmarking and Sovereign Governance",
        build=True,
        source_date_epoch=1700000000,
    ))
    assert resp["ok"], resp
    assert resp["document_type"] == "white_paper"
    slugs = {s["slug"] for s in resp["sections"]}
    assert {"introduction", "related_work", "methods", "results", "statistical_audit", "discussion", "economics_governance", "provenance", "limitations", "appendix_provenance"} <= slugs
    assert "fig_energy_benchmark.png" in resp["figure_sha256"]
    names = {a["name"] for a in resp["build"]["artifacts"]}
    assert {"main.pdf", "paper.md", "paper.html", "figures/fig_energy_benchmark.png"} <= names
    # W4-01 + W4-11: generated_figures returned with 300-DPI PNG metadata
    assert any(gf["name"] == "fig_energy_benchmark.png" for gf in resp["generated_figures"])
    from PIL import Image
    import io
    raw_png = base64.b64decode(resp["generated_figures"][0]["content_b64"])
    im = Image.open(io.BytesIO(raw_png))
    dpi = im.info.get("dpi")
    assert dpi and round(dpi[0]) == 300 and round(dpi[1]) == 300, f"expected 300 DPI, got {dpi}"


def test_multi_citation_order_is_canonical_and_quench_qaoa_figures_render():
    """W4-03 + W4-01b: multi-citation order is canonicalized by key, and
    lattice_dynamics (with times) + qaoa (with approximation_ratio) generate
    fig_quench_dynamics.png and fig_qaoa_utility.png."""
    campaign = {
        "target_system": "TFIM + QAOA",
        "research_goal": "Verify quench and QAOA figure synthesis",
        "experiments": [
            {"job_id": "lat-1", "kind": "lattice_dynamics", "measured": False, "quench_field": 0.1,
             "energy_initial": -6.0, "times": [{"t": 0.0, "loschmidt_echo": 1.0, "zz_correlator_mean": 0.9}, {"t": 1.0, "loschmidt_echo": 0.2, "zz_correlator_mean": 0.3}]},
            {"job_id": "qaoa-1", "kind": "qaoa_hardware", "measured": True, "hardware": True, "measured_cut": 7.7, "optimal_cut": 10.0, "approximation_ratio": 0.77, "backend": "ibm_fez"},
            {"job_id": "qaoa-2", "kind": "qaoa_hardware", "measured": True, "hardware": True, "measured_cut": 7.5, "optimal_cut": 10.0, "approximation_ratio": 0.75, "backend": "ibm_kingston"},
        ],
    }
    cites_a = [
        {"key": "z_cite", "title": "Z paper", "authors": "Z", "year": "2024"},
        {"key": "a_cite", "title": "A paper", "authors": "A", "year": "2023"},
        {"key": "m_cite", "title": "M paper", "authors": "M", "year": "2025"},
    ]
    cites_b = list(reversed(cites_a))
    r1 = manuscript_ops.run(_req(campaign=campaign, citations=cites_a))
    r2 = manuscript_ops.run(_req(campaign=campaign, citations=cites_b))
    assert r1["ok"] and r2["ok"]
    assert [c["key"] for c in r1["citations"]] == ["a_cite", "m_cite", "z_cite"]
    assert r1["sections"] == r2["sections"], "citation order must be canonical across create and build"
    assert "fig_quench_dynamics.png" in r1["figure_sha256"]
    assert "fig_qaoa_utility.png" in r1["figure_sha256"]


@requires_tex
def test_discovery_dossier_compiles_with_escaped_ampersand_and_conjecture_run():
    """W5-02 + W5-03: discovery_dossier escapes & in its header banner and
    conjecture_run rows are included in the results table."""
    campaign = {
        "target_system": "Flagship",
        "research_goal": "Verify discovery_dossier build and conjecture_run inclusion",
        "experiments": [
            {"job_id": "vqe-1", "kind": "vqe", "measured": True, "energy": -1.137, "fci_exact_energy": -1.1373, "backend": "aer"},
            {"job_id": "conj-1", "kind": "conjecture_run", "measured": False, "status": "no_law_verified"},
        ],
    }
    resp = manuscript_ops.run(_req(
        campaign=campaign,
        document_type="discovery_dossier",
        build=True,
        source_date_epoch=1700000000,
    ))
    assert resp["ok"], resp
    assert resp["build"]["build_hash"]
    results = next(s for s in resp["sections"] if s["slug"] == "results")["latex"]
    assert "conj-1" in results


@requires_tex
@pytest.mark.parametrize("layout_profile", ["twocolumn", "single"])
def test_twocolumn_and_single_tables_never_overflow_hbox(layout_profile: str):
    """Multi-column tables must use table* + \\linewidth so twocolumn and single
    PDFs compile with zero Overfull \\hbox warnings across all sections."""
    campaign = {
        "target_system": "Multi-Domain Quantum & QEC Verification",
        "experiments": [
            {"job_id": "fe1c7377-1111-4444-8888-aaaaaaaaaaaa", "kind": "spin_chain", "model": "tfim", "n_sites": 4, "energy": -4.767041, "energy_exact": -4.758770, "delta_mha": 8.271, "ci95_mha": 1.2, "measured": True, "shots": 4096, "seed": 7, "two_qubit_gate_count": 12, "backend": "qiskit-aer-simulator"},
            {"job_id": "1f4b9983-3333-4444-8888-cccccccccccc", "kind": "vqe", "molecule": "H2", "bond_distance": 0.7414, "energy": -1.139620, "fci_exact_energy": -1.137270, "delta_mha": 2.350, "ci95_mha": 2.8, "measured": True, "shots": 16384, "seed": 7, "two_qubit_gate_count": 4, "circuit_sha256": "deadbeef1234567890", "counts_sha256": "cafebabe1234567890", "backend": "qiskit-aer-simulator"},
            {"job_id": "6b3b2879-cbcf-421c-a7ea-257e802f3b09", "kind": "qec_code_eval", "code_name": "steane_7_1_3", "n": 7, "k": 1, "d": 3, "d_kind": "proved", "fom": 1.2857, "measured": True, "backend": "HiGHS MILP / GF(2)"},
            {"job_id": "ea747596-4444-4444-8888-dddddddddddd", "kind": "qec_memory_sim", "code_name": "surface_d3", "n": 17, "k": 1, "d": 3, "d_circ": 3, "ler": 0.0135, "ci_low": 0.0093, "ci_high": 0.0196, "decoder": "pymatching", "decoder_latency_us": 1.8, "shots": 2000, "p_physical": 0.003, "rounds": 3, "basis": "z", "measured": True, "backend": "Stim + PyMatching"},
            {"job_id": "b5bb4c1d-6666-4444-8888-ffffffffffff", "kind": "qaoa_run", "measured_cut": 8.8992, "optimal_cut": 10, "approximation_ratio": 0.8899, "ratio_ci95": [0.875, 0.905], "shots": 16384, "seed": 7, "measured": True, "backend": "qiskit-aer-simulator"},
        ],
    }
    resp = manuscript_ops.run(_req(
        campaign=campaign,
        layout_profile=layout_profile,
        build=True,
        source_date_epoch=1700000000,
    ))
    assert resp["ok"], resp
    all_latex = "\n".join(s["latex"] for s in resp["sections"])
    assert r"\begin{table}[" not in all_latex, "non-starred table float overflows twocolumn"
    assert r"\begin{tabularx}{\textwidth}" not in all_latex, "tabularx must use \\linewidth, not \\textwidth"
    log = resp["build"].get("log") or ""
    overfulls = [line for line in log.splitlines() if r"Overfull \hbox" in line]
    assert overfulls == [], f"{layout_profile} had Overfull \\hbox warnings: {overfulls}"
    # Companion HTML5 Reader and Markdown must also convert table* cleanly (zero raw LaTeX / →prule).
    import base64
    arts = {a["name"]: base64.b64decode(a["content_b64"]).decode("utf-8", errors="ignore") for a in resp["build"]["artifacts"] if a["name"] in ("paper.html", "paper.md")}
    assert "<table>" in arts["paper.html"], "paper.html missing converted HTML tables"
    for bad in (r"\begin{table", r"\toprule", "→prule", r"\begin{tabularx", r"\par}", r"\raggedright"):
        assert bad not in arts["paper.html"], f"raw LaTeX {bad!r} leaked into paper.html"
        assert bad not in arts["paper.md"], f"raw LaTeX {bad!r} leaked into paper.md"







def test_safe_narrative_latex_keeps_multikey_cite_and_math_envs():
    """B-07: multi-key citations and safe display-math environments survive."""
    src_cite = r"see \cite{a,b} for details"
    assert r"\cite{a,b}" in manuscript_ops._safe_narrative_latex(src_cite)
    env = r"\begin{equation} E = mc^2 \end{equation}"
    assert manuscript_ops._safe_narrative_latex(env) == env
    align = r"\begin{align} a &= b \\ c &= d \end{align}"
    assert manuscript_ops._safe_narrative_latex(align) == align
    # Dangerous primitives inside an environment are still escaped.
    assert r"\input{/etc/passwd}" not in manuscript_ops._safe_narrative_latex(
        r"\begin{equation} \input{/etc/passwd} \end{equation}")


@requires_tex
def test_venue_template_reaches_the_built_tex():
    """B-07: the venue template is a real class, not a cosmetic label.

    build_project used to drop venue_template, so even a REVTeX request emitted
    article. Asserted here: the real class and the REVTeX-required structure.
    A minimal REVTeX document builds; the generated tabularx tables remain
    incompatible with REVTeX (recorded follow-up).
    """
    _require_tex_class("revtex4-2")
    _require_tex_class("IEEEtran")
    resp = manuscript_ops.run(_req(venue_template="revtex4-2"))
    assert resp["ok"], resp
    main_tex = resp["main_tex"]
    assert r"\documentclass[" in main_tex
    assert "]{revtex4-2}" in main_tex
    assert main_tex.index(r"\begin{document}") < main_tex.index(r"\title{")
    assert main_tex.index(r"\begin{abstract}") < main_tex.index(r"\maketitle")
    # A different venue selects a different class.
    ieee = manuscript_ops.run(_req(venue_template="ieee"))
    assert ieee["ok"], ieee
    assert "]{IEEEtran}" in ieee["main_tex"]


@requires_tex
def test_minimal_revtex_document_builds():
    """B-07: a REVTeX request really compiles (minimal document)."""
    _require_tex_class("revtex4-2")
    req = _req(campaign=_campaign(measured=False), venue_template="revtex4-2",
               build=True, source_date_epoch=1700000000)
    resp = manuscript_ops.run(req)
    assert resp["ok"], resp
    assert "main.pdf" in {a["name"] for a in resp["build"]["artifacts"]}


def test_failed_build_returns_build_log_artifact(monkeypatch):
    """B-07: a failed build returns build.log as a downloadable artifact."""
    def boom(_req):
        raise manuscript_ops.ManuscriptError("build_failed", "pdflatex failed", build_log="! Undefined control sequence.")

    monkeypatch.setattr(manuscript_ops, "compose", boom)
    out = manuscript_ops.run({})
    assert out["ok"] is False
    assert out["error_code"] == "build_failed"
    assert out["build_log"].startswith("! Undefined")
    art = out["artifacts"][0]
    assert art["name"] == "build.log"
    assert base64.b64decode(art["content_b64"]).decode() == out["build_log"]


@requires_tex
def test_revtex_tables_compile_with_measured_rows():
    """B-07: REVTeX tables must compile (tabularx is incompatible there)."""
    _require_tex_class("revtex4-2")
    resp = manuscript_ops.run(
        _req(campaign=_campaign(measured=True), venue_template="revtex4-2",
             build=True, source_date_epoch=1700000000)
    )
    assert resp["ok"], resp
    assert "main.pdf" in {a["name"] for a in resp["build"]["artifacts"]}
    assert r"\begin{tabularx}" not in resp["main_tex"]


def test_conjecture_laws_unicode_thin_space_and_claimable_primary_point():
    """EXP-29 + EXP-30: OpenAlex U+2009 thin space in authors is sanitized for
    pdfLaTeX, conjecture_run laws render in tab:results-other, and claimable
    VQE measurement takes precedence over a later noisier notebook summary."""
    campaign = {
        "target_system": "H2 Multi-Domain",
        "notebook": {
            "quantum_energy": -1.126923,
            "classical_energy": -1.137270,
            "delta_mha": 10.347,
        },
        "experiments": [
            {
                "job_id": "02ddf299-1111-2222-3333-444444444444",
                "kind": "vqe",
                "molecule": "H2",
                "energy": -1.137602,
                "fci_exact_energy": -1.137306,
                "delta_mha": 0.295,
                "ci95_mha": 0.4,
                "ci95_upper_delta_mha": 0.695,
                "measured": True,
                "claimable": True,
                "chemical_accuracy_statistically_bounded": True,
                "converged": True,
                "optimizer_status": "converged",
                "backend": "qiskit-aer-simulator",
            },
            {
                "job_id": "7bd297cb-1111-2222-3333-444444444444",
                "kind": "conjecture_run",
                "status": "known",
                "holdout_verified": True,
                "laws": [{"formula": "a(n) = 1*a(n-1) + 1*a(n-2)"}],
                "measured": False,
            },
        ],
    }
    resp = manuscript_ops.run(_req(
        campaign=campaign,
        citations=[{
            "key": "10_1103_physrevx_6_031007",
            "title": "Scalable Quantum Simulation of Molecular Energies",
            "authors": "P.\u2009J.\u2009J. O\u2019Malley, R. Babbush",
            "year": "2016",
            "doi": "10.1103/physrevx.6.031007",
        }],
    ))
    assert resp["ok"], resp
    assert "0.2950 mHa" in resp["abstract"], resp["abstract"]
    assert "chemical accuracy is met" in resp["abstract"], resp["abstract"]
    results = next(s for s in resp["sections"] if s["slug"] == "results")["latex"]
    assert "a(n) = 1*a(n-1) + 1*a(n-2)" in results
    assert "no law found" not in results
    related = next(s for s in resp["sections"] if s["slug"] == "related_work")["latex"]
    assert "\u2009" not in related
    assert "\u2019" not in related
    bib = resp.get("bibtex", "")
    assert " and R. Babbush" in bib, bib
    assert "\u2009" not in bib


def test_brw01_abstract_ler_upper_bound_and_brw02_qec_pareto():
    """BRW-01 + BRW-02: abstract excludes 0-shot MILP LER 0.0000 and formats
    zero-error Stim runs using the 95% Rule-of-Three upper bound (< 3/N),
    and QEC Pareto figure renders cleanly across all 6 flagship coordinates."""
    import manuscript_figures

    rows = [
        {"job_id": "m1", "kind": "qec_code_eval", "code_name": "steane_7_1_3", "n": 7, "k": 1, "d": 3, "ler": 0.0, "shots": 0, "measured": False},
        {"job_id": "m2", "kind": "qec_code_eval", "code_name": "color_code_666", "n": 7, "k": 1, "d": 3, "ler": 0.0, "shots": 0, "measured": False},
        {"job_id": "m3", "kind": "qec_code_eval", "code_name": "surface_d3", "n": 9, "k": 1, "d": 3, "ler": 0.0, "shots": 0, "measured": False},
        {"job_id": "m4", "kind": "qec_code_eval", "code_name": "hgp", "n": 13, "k": 1, "d": 3, "ler": 0.0, "shots": 0, "measured": False},
        {"job_id": "m5", "kind": "qec_magic_state_search", "code_name": "Reed-Muller", "n": 15, "k": 1, "d": 3, "gamma": 2.46, "measured": False},
        {"job_id": "m6", "kind": "qec_code_eval", "code_name": "OpenEvolve-W5-BB(3,3)", "n": 18, "k": 4, "d": 3, "ler": 0.0, "shots": 0, "measured": False},
        {"job_id": "m7", "kind": "qec_code_eval", "code_name": "bravyi2024_bb_72_12_6", "n": 72, "k": 12, "d": 6, "ler": 0.0, "shots": 0, "measured": False},
        {"job_id": "s1", "kind": "qec_memory_sim", "code_name": "surface_d5", "n": 25, "k": 1, "d": 5, "ler": 0.0, "shots": 4000, "measured": True},
        {"job_id": "s2", "kind": "qec_memory_sim", "code_name": "surface_d5", "n": 25, "k": 1, "d": 5, "ler": 0.0052, "shots": 4000, "measured": True},
    ]
    resp = manuscript_ops.run(_req(campaign={"target_system": "H2", "experiments": rows}))
    assert resp["ok"], resp
    assert "LER 0.0000" not in resp["abstract"], resp["abstract"]
    assert "< 0.0008 (0/4000 logical errors, 95% CL)" in resp["abstract"], resp["abstract"]
    out = manuscript_figures._render_qec_code_pareto(rows)
    assert out is not None and out[0] == "fig_qec_code_pareto.png" and out[1].startswith(b"\x89PNG")

def test_zero_error_qec_ler_never_rendered_as_measured_zero():
    """Zero logical errors on finite shots is reported as a 95% Rule-of-Three
    upper bound in datasheet tables and narrative, never as measured LER 0.0000."""
    import manuscript_datasheet

    assert manuscript_datasheet.qec_ler_display(0.0, 500) == "< 0.0060 (0/500, 95% CL)"
    assert manuscript_datasheet.qec_ler_display(0.025, 200) == "0.0250"
    assert manuscript_datasheet.qec_ler_display(None, 500) == "--"
    assert manuscript_datasheet.qec_ler_latex(0.0, 500) == r"\textless{} 0.0060 (0/500, 95\% CL)"
    rows = [
        {"job_id": "b869350a", "kind": "qec_memory_sim", "code_name": "surface_d3",
         "n": 9, "k": 1, "d": 3, "ler": 0.0, "shots": 500,
         "ci_low": 0.0, "ci_high": 0.0076, "measured": True},
        {"job_id": "c4803c49", "kind": "qec_memory_sim", "code_name": "bravyi2024_bb_72_12_6",
         "n": 72, "k": 12, "d": 6, "ler": 0.025, "shots": 200,
         "ci_low": 0.010725, "ci_high": 0.057178, "measured": True},
    ]
    resp = manuscript_ops.run(_req(campaign={"target_system": "H2", "experiments": rows}))
    assert resp["ok"], resp
    all_latex = resp["main_tex"] + "\n" + "\n".join(s.get("latex", "") for s in resp["sections"])
    assert not re.search(r"LER\s*0\.0000\b", all_latex), "stale LER 0.0000 in manuscript"
    assert r"LER \textless{} 0.0060 (0/500, 95\% CL)" in all_latex
    assert r"0/500 logical errors, Rule-of-Three 95\% upper bound" in all_latex


def test_manuscript_tables_and_narrative_honesty_for_pes_vqe_qaoa_and_qec_datasheet():
    """EA-08/EA-01 residual regressions: Plot PES exact anchor must come from exact
    FCI values, appendix PES label must show scan range, QEC memory rows must not
    print [[n,k,?]], and VQE/QAOA body text must disclose non-claimable status."""
    rows = [
        {"job_id": "job-vqe-audit", "kind": "vqe", "molecule": "H2",
         "energy": -1.1380477608940058, "fci_exact_energy": -1.1372701743753664,
         "energy_exact": -1.1372701743753664, "delta_mha": 0.777586233102312,
         "ci95_mha": 0.9379998390420474, "ci95_upper_delta_mha": 1.7155860721443594,
         "converged": False, "optimizer_status": "max_iterations",
         "optimizer_budget_reached": True, "claimable": False,
         "chemical_accuracy": False, "chemical_accuracy_point_estimate": True,
         "chemical_accuracy_statistically_bounded": False, "shots": 200000,
         "seed": 7, "measured": True, "backend": "qiskit-aer-simulator"},
        {"job_id": "job-pes-audit", "kind": "pes", "molecule": "H2",
         "r_min": 0.7, "r_max": 1.8, "bond_distance": 0.7414,
         "measured": True, "claimable": False, "backend": "qiskit-aer-simulator",
         "points": [
             {"bond_distance": 0.7, "energy": -1.1329810192222092,
              "fci_exact_energy": -1.136189454065923, "delta_mha": 3.2084348437138033},
             {"bond_distance": 1.0666666666666667, "energy": -1.0881698617373845,
              "fci_exact_energy": -1.0866515505461494, "delta_mha": 1.5183111912351333},
             {"bond_distance": 1.4333333333333333, "energy": -1.0082376392572652,
              "fci_exact_energy": -1.0094107085884716, "delta_mha": 1.1730693312064222},
             {"bond_distance": 1.8, "energy": -0.9602830742875457,
              "fci_exact_energy": -0.9618169527925803, "delta_mha": 1.5338785050346138},
         ]},
        {"job_id": "job-qaoa-audit", "kind": "qaoa", "energy": 8.8681640625,
         "energy_exact": 8.90137493820096, "cut_value": 8.8681640625,
         "cut_value_exact": 8.90137493820096, "optimal_cut": 10,
         "approximation_ratio": 0.88681640625, "ratio_ci95": [0.882837, 0.890796],
         "converged": False, "optimizer_status": "max_iterations",
         "optimizer_evaluations": 60, "optimizer_max_iterations": 60,
         "optimizer_budget_reached": True, "shots": 4096, "measured": True,
         "claimable": False, "backend": "qiskit-aer-simulator"},
        {"job_id": "job-mem-audit", "kind": "qec_memory_sim", "code_name": "bravyi2024_bb_72_12_6",
         "n": 72, "k": 12, "d_circ": 5, "decoder": "bposd", "basis": "Z",
         "p_physical": 0.003, "rounds": 5, "shots": 200, "ler": 0.025,
         "ci_low": 0.010725, "ci_high": 0.057178, "ci_level": 0.95,
         "measured": True, "claimable": False, "backend": "stim+bposd"},
    ]
    resp = manuscript_ops.run(_req(campaign={"target_system": "H2", "experiments": rows}))
    assert resp["ok"], resp
    all_latex = resp["main_tex"] + "\n" + "\n".join(s.get("latex", "") for s in resp["sections"])
    assert "-1.1362 Ha" in all_latex and "-1.1330" not in all_latex
    assert "H2 PES (0.700 to 1.800 A, 4 pts)" in all_latex
    assert "-1.800" not in all_latex
    assert "H2 R=0.741" not in all_latex
    assert ",?]]" not in all_latex
    assert "chemical-accuracy benchmark" not in all_latex
    assert "point estimates within 1.6~mHa" in all_latex
    assert "shot-sampled cut value 8.8682/10 over 4096 shots" in all_latex
    assert "exact optimized-state expectation 8.9014" in all_latex
    assert "optimizer did not converge (max iterations 60/60 evaluations)" in all_latex
    assert "max_iterations" not in all_latex
    assert "shot-sampled 4096 sh; exact opt. 8.9014; optimizer max iterations 60/60" in all_latex


def test_multi_domain_default_title_uses_session_title():
    campaign = _campaign()
    campaign["session_title"] = "Full-Stack Multi-Domain Campaign Title"
    campaign["experiments"].append({
        "job_id": "job-qec-1", "kind": "qec_distance", "measured": True,
        "n": 72, "k": 12, "d": 6, "d_kind": "proved", "fom": 6.0,
        "shots": 0, "code_name": "bravyi2024_bb_72_12_6",
    })
    req = _req(campaign=campaign, target_system="Hydrogen Molecule (H2)")
    req.pop("title", None)
    resp = manuscript_ops.run(req)
    assert resp["ok"], resp
    assert resp["title"] == "Full-Stack Multi-Domain Campaign Title"


def test_single_domain_default_title_uses_target_when_title_omitted():
    req = _req()
    req.pop("title", None)
    resp = manuscript_ops.run(req)
    assert resp["ok"], resp
    assert resp["title"].startswith("Measured results for ")


def test_vqe_abstract_qualifies_nonclaimable_point_estimate_and_ci():
    campaign = {
        "target_system": "H2",
        "experiments": [{
            "job_id": "job-vqe-audit",
            "kind": "vqe",
            "molecule": "H2",
            "energy": -1.138256737,
            "fci_exact_energy": -1.137270175,
            "delta_mha": 0.9865625,
            "ci95_mha": 1.3288053,
            "ci95_upper_delta_mha": 2.3153678,
            "measured": True,
            "claimable": False,
            "chemical_accuracy": False,
            "chemical_accuracy_point_estimate": True,
            "chemical_accuracy_statistically_bounded": False,
            "converged": False,
            "optimizer_status": "max_iterations",
            "backend": "qiskit-aer-simulator",
        }],
    }
    resp = manuscript_ops.run(_req(campaign=campaign))
    assert resp["ok"], resp
    abstract = resp["abstract"]
    assert "chemical accuracy is met" not in abstract
    assert "point estimate within 1.6 mHa only; not claimable" in abstract
    assert "CI half-width 1.329 mHa" in abstract
    assert "optimizer max_iterations" in abstract


def test_abstract_separates_measured_and_non_measured_and_claim_filters():
    campaign = _campaign()
    campaign["experiments"].append({
        "job_id": "job-conj-1",
        "kind": "conjecture_run",
        "measured": False,
        "holdout_verified": True,
        "status": "known",
        "laws": [{"formula": "a(n) = 1*a(n-1) + 1*a(n-2)"}],
    })
    campaign["lab_claims"] = [
        {
            "claim_id": "c-fixture",
            "subject": "browser-audit:test",
            "predicate": "logical_error_rate",
            "value": 0.0195,
            "status": "accepted",
            "provenance_tier": "client_proposed",
            "conditions": {"test_fixture": True},
        },
        {
            "claim_id": "c-backed",
            "subject": "bravyi2024_bb_72_12_6",
            "predicate": "logical_error_rate",
            "value": 0.025,
            "status": "accepted",
            "provenance_tier": "ledger_verified",
            "verified_run_ids": ["qec_run_1"],
            "corroboration_count": 1,
        },
    ]
    campaign["lab_disputes"] = []
    resp = manuscript_ops.run(_req(campaign=campaign))
    assert resp["ok"], resp
    abstract = resp["abstract"]
    assert "3 settled scientific record(s) (2 measured, 1 simulated/proved/conjectural/non-measured)" in abstract
    assert "3 measured result(s)" not in abstract
    stats = next(s for s in resp["sections"] if s["slug"] == "statistical_audit")["latex"]
    assert "1 evidence-backed bitemporal scientific claim" in stats
    assert "1 unsupported/fixture claim record(s) excluded" in stats


def test_pes_table_uses_scan_range_label_not_session_bond_distance():
    points = [
        {"bond_distance": 0.7, "energy": -1.132, "delta_mha": 3.2},
        {"bond_distance": 1.0667, "energy": -1.088, "delta_mha": 1.5},
        {"bond_distance": 1.4333, "energy": -1.008, "delta_mha": 1.2},
        {"bond_distance": 1.8, "energy": -0.97, "delta_mha": 5.0},
    ]
    campaign = {
        "target_system": "H2",
        "experiments": [{
            "job_id": "job-pes-audit",
            "kind": "pes",
            "molecule": "H2",
            "bond_distance": 0.7414,
            "r_min": 0.7,
            "r_max": 1.8,
            "points": points,
            "measured": True,
            "backend": "qiskit-aer-simulator",
        }],
    }
    resp = manuscript_ops.run(_req(campaign=campaign))
    assert resp["ok"], resp
    results = next(s for s in resp["sections"] if s["slug"] == "results")["latex"]
    assert r"H2 \allowbreak{}PES" in results, results
    assert r"0.\allowbreak{}700 \allowbreak{}to \allowbreak{}1.\allowbreak{}800" in results, results
    assert r"4 \allowbreak{}pts" in results, results
    assert "0.741" not in results, results


@requires_tex
def test_built_pdf_embeds_title_author_subject_metadata(tmp_path):
    req = _req(build=True, source_date_epoch=1700000000)
    req["title"] = "Audit Metadata & PDF Title"
    req["authors"] = ["Kubona Operator"]
    resp = manuscript_ops.run(req)
    assert resp["ok"], resp
    assert r"\hypersetup{pdftitle=" in resp["main_tex"]
    pdf_art = next(a for a in resp["build"]["artifacts"] if a["name"] == "main.pdf")
    pdf_bytes = base64.b64decode(pdf_art["content_b64"])
    pdf_path = tmp_path / "main.pdf"
    pdf_path.write_bytes(pdf_bytes)

    def _pdf_info_value(field: bytes) -> str:
        m = re.search(rb"/" + field + rb"\(((?:\\.|[^\\)])*)\)", pdf_bytes)
        if not m:
            return ""
        raw = m.group(1)
        out = bytearray()
        i = 0
        while i < len(raw):
            if raw[i:i + 1] == b"\\" and i + 1 < len(raw):
                nxt = raw[i + 1:i + 2]
                if nxt in b"01234567":
                    j = i + 1
                    while j < len(raw) and j < i + 4 and raw[j:j + 1] in b"01234567":
                        j += 1
                    out.append(int(raw[i + 1:j], 8))
                    i = j
                    continue
                esc = {b"n": b"\n", b"r": b"\r", b"t": b"\t", b"b": b"\b", b"f": b"\f"}
                out.extend(esc.get(nxt, nxt))
                i += 2
                continue
            out.extend(raw[i:i + 1])
            i += 1
        data = bytes(out)
        if data.startswith(b"\xfe\xff"):
            return data[2:].decode("utf-16-be", "replace")
        return data.decode("latin-1", "replace")

    info = {
        "title": _pdf_info_value(b"Title"),
        "author": _pdf_info_value(b"Author"),
        "subject": _pdf_info_value(b"Subject"),
    }
    assert "Audit Metadata & PDF Title" in info["title"], info
    assert "Kubona Operator" in info["author"], info
    assert "ms_test" in info["subject"], info
    if shutil.which("pdfinfo"):
        proc = subprocess.run(["pdfinfo", str(pdf_path)], capture_output=True, text=True, timeout=30)
        assert proc.returncode == 0, proc.stderr
        assert "Title:" in proc.stdout and "Audit Metadata & PDF Title" in proc.stdout, proc.stdout
        assert "Author:" in proc.stdout and "Kubona Operator" in proc.stdout, proc.stdout
        assert "Subject:" in proc.stdout and "ms_test" in proc.stdout, proc.stdout


def test_bio_align_only_campaign_uses_structural_biology_copy_and_table_d():
    campaign = {
        "session_id": "sess-bio-1",
        "research_goal": "Compare Sperm Whale Myoglobin against Ascaris Hemoglobin",
        "experiments": [{
            "job_id": "job-bio-1",
            "kind": "bio_align",
            "mode": "align",
            "alignment_mode": "rigid",
            "engine": "kubona_bioalign_rust_v2",
            "measured": False,
            "claimable": False,
            "query": {"id": "1mbo", "chain": "A", "length": 153},
            "best": {
                "target_id": "1ash",
                "alignment_mode_used": "rigid",
                "tm_score": 0.7901,
                "tm_score_query": 0.7901,
                "tm_score_target": 0.8184,
                "lddt_ca": 0.756,
                "rmsd": 1.980,
                "aligned_residues": 139,
                "sequence_identity": 0.1511,
            },
        }],
    }
    resp = manuscript_ops.run({
        "manuscript_id": "ms_bio_test",
        "authors": ["Kubona Operator"],
        "campaign": campaign,
        "evidence": {"resolved_receipts": ["job-bio-1"], "unresolved_receipts": []},
    })
    assert resp["ok"], resp
    assert "Hydrogen Molecule" not in resp["title"]
    assert "1mbo" in resp["title"]
    assert "computational protein structural alignment" in resp["abstract"].lower()
    results_tex = next(s for s in resp["sections"] if s["slug"] == "results")["latex"]
    assert "tab:results-bioalign" in results_tex
    assert "claimable=false" in results_tex
    assert "0.7901" in results_tex
    related_tex = next(s for s in resp["sections"] if s["slug"] == "related_work")["latex"]
    assert "PySCF" not in related_tex
    assert "structural alignment" in related_tex.lower()
    methods_tex = next(s for s in resp["sections"] if s["slug"] == "methods")["latex"]
    assert "qiskit-aer-simulator" not in methods_tex
    assert "BioAlign" in methods_tex

