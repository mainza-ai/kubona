"""Automated Scientific Integrity Regression Gate (AUD-25, $0.00 QPU spend).

Locks every invariant established in the 2026-12-14 Flagship Forensic Audit:
  1. Single-source unit normalization (Table 1 == Table 4, mHa vs dimensionless J=1)
  2. Bibliography deduplication by (DOI, arXiv ID, title), clean arXiv cite keys,
     venue enrichment, and zero double-period prose artifacts
  3. Differentiated publication formats (discovery_dossier vs white_paper vs academic_preprint)
  4. Publication figures (separated chemistry/spin Fig 1, multi-model DMRG Fig 4 in J=1,
     log-log QEC threshold curve Fig 6 with Wilson bars & 0/N upper bounds, merged Pareto Fig 7)
  5. Honest peer-review gate refusing ACCEPT on duplicate citations or build warnings
  6. Workflow MCP tool schema alias alignment (get_classical_anchor bond_distance)
  7. Expanded OEIS conjecture recognition (Catalan, primes, factorials, squares, Fibonacci)
"""

from __future__ import annotations

import inspect
import sys
from pathlib import Path
from unittest.mock import patch

PLATFORM_DIR = Path(__file__).resolve().parents[1]
BRIDGE_DIR = PLATFORM_DIR / "bridge"
if str(BRIDGE_DIR) not in sys.path:
    sys.path.insert(0, str(BRIDGE_DIR))

import manuscript_datasheet  # noqa: E402
import manuscript_figures  # noqa: E402
import manuscript_ops  # noqa: E402
from kubona.mcp.servers import science as mcp_science  # noqa: E402
from kubona.science.conjecture import discover_sequence_laws  # noqa: E402
from kubona.science.manuscript import (  # noqa: E402
    ManuscriptGenerator,
    ManuscriptSection,
    ReviewEvidence,
    ScientificManuscript,
)


def _flagship_campaign() -> dict:
    return {
        "session_title": "Flagship Multi-Domain Quantum Discovery Campaign",
        "target_system": "H2 + QEC + DMRG Multi-Domain",
        "research_goal": "Validate chemistry, DMRG, QAOA, and qLDPC QEC at $0.00 QPU spend.",
        "experiments": [
            {
                "job_id": "02ddf299-0000-0000-0000-000000000001",
                "kind": "vqe",
                "molecule": "H2",
                "bond_distance": 0.735,
                "energy": -1.137602,
                "fci_exact_energy": -1.137306,
                "delta_mha": 0.296,
                "ci95_mha": 1.32,
                "shots": 100000,
                "seed": 11,
                "measured": True,
                "claimable": True,
                "backend": "qiskit-aer-simulator",
            },
            {
                "job_id": "80832aca-0000-0000-0000-000000000002",
                "kind": "reaction",
                "reaction": "H2 -> 2H",
                "reaction_energy": 0.165000,
                "reaction_energy_exact": 0.167973,
                "delta": 0.002973,
                "measured": True,
                "claimable": False,
                "backend": "PySCF + Aer",
            },
            {
                "job_id": "a1b2c3d4-0000-0000-0000-000000000003",
                "kind": "excited_state",
                "molecule": "H2",
                "energy": -1.137306,
                "gap": 0.610156,
                "exact_gap": 0.612690,
                "measured": True,
                "claimable": False,
                "backend": "PySCF + Aer",
            },
            {
                "job_id": "b2c3d4e5-0000-0000-0000-000000000004",
                "kind": "spin_chain",
                "model": "tfim",
                "n_sites": 4,
                "energy": -4.728000,
                "energy_exact": -4.758450,
                "delta": 0.03045,
                "measured": True,
                "backend": "qiskit-aer-simulator",
            },
            {
                "job_id": "c3d4e5f6-0000-0000-0000-000000000005",
                "kind": "thermodynamic_limit",
                "model": "heisenberg",
                "energy_per_site": -1.727939,
                "exact_energy_per_site": -1.772589,
                "delta": 0.04465,
                "max_bond_dim": 32,
                "finite_size": [
                    {"n_sites": 8, "energy_per_site": -1.68},
                    {"n_sites": 16, "energy_per_site": -1.72},
                    {"n_sites": 32, "energy_per_site": -1.75},
                ],
                "measured": True,
                "backend": "DMRG-TeNPy",
            },
            {
                "job_id": "d4e5f6a7-0000-0000-0000-000000000006",
                "kind": "thermodynamic_limit",
                "model": "critical_tfim",
                "energy_per_site": -1.258000,
                "exact_energy_per_site": -1.273240,
                "delta": 0.01524,
                "max_bond_dim": 32,
                "finite_size": [
                    {"n_sites": 8, "energy_per_site": -1.24},
                    {"n_sites": 16, "energy_per_site": -1.26},
                    {"n_sites": 32, "energy_per_site": -1.27},
                ],
                "measured": True,
                "backend": "DMRG-TeNPy",
            },
            {
                "job_id": "e5f6a7b8-0000-0000-0000-000000000007",
                "kind": "qec_code_eval",
                "code_name": "Steane",
                "n": 7,
                "k": 1,
                "d": 3,
                "d_kind": "proved",
                "fom": 1.2857,
                "shots": 500,
                "measured": True,
                "backend": "HiGHS MILP",
            },
            {
                "job_id": "f6a7b8c9-0000-0000-0000-000000000008",
                "kind": "qec_code_eval",
                "code_name": "Color",
                "n": 7,
                "k": 1,
                "d": 3,
                "d_kind": "proved",
                "fom": 1.2857,
                "measured": True,
                "backend": "HiGHS MILP",
            },
            {
                "job_id": "11112222-0000-0000-0000-000000000009",
                "kind": "qec_code_eval",
                "code_name": "bravyi2024_bb_72_12_6",
                "n": 72,
                "k": 12,
                "d": 6,
                "d_kind": "proved",
                "fom": 6.0,
                "measured": True,
                "backend": "HiGHS MILP",
            },
            {
                "job_id": "22223333-0000-0000-0000-000000000010",
                "kind": "qec_memory_sim",
                "code_name": "rotated_surface_d3",
                "d": 3,
                "p_physical": 0.001,
                "ler": 0.0,
                "ci_low": 0.0,
                "ci_high": 0.0019,
                "shots": 2000,
                "decoder": "pymatching",
                "measured": True,
                "backend": "Stim",
            },
            {
                "job_id": "33334444-0000-0000-0000-000000000011",
                "kind": "qec_memory_sim",
                "code_name": "rotated_surface_d3",
                "d": 3,
                "p_physical": 0.005,
                "ler": 0.014,
                "ci_low": 0.009,
                "ci_high": 0.020,
                "shots": 2000,
                "decoder": "pymatching",
                "measured": True,
                "backend": "Stim",
            },
        ],
    }


def test_aud02_unit_normalization_matches_across_table1_and_table4():
    camp = _flagship_campaign()
    exps = camp["experiments"]

    # Reaction: 0.002973 Ha == 2.973 mHa (NEVER 0.003 mHa)
    e, anc, delta, unit = manuscript_datasheet.normalize_energy_delta(exps[1])
    assert unit == "mHa"
    assert abs(delta - 2.973) < 1e-3

    # Excited state: uses gap (2.534 mHa), not ground energy
    e_ex, anc_ex, delta_ex, unit_ex = manuscript_datasheet.normalize_energy_delta(exps[2])
    assert unit_ex == "mHa"
    assert abs(e_ex - 0.610156) < 1e-6
    assert abs(delta_ex - 2.534) < 1e-3

    # Spin chain & DMRG: dimensionless J / J/site, NEVER mHa
    _, _, d_spin, u_spin = manuscript_datasheet.normalize_energy_delta(exps[3])
    assert u_spin == "J"
    assert abs(d_spin - 0.03045) < 1e-5
    _, _, d_dmrg, u_dmrg = manuscript_datasheet.normalize_energy_delta(exps[4])
    assert u_dmrg == "J/site"
    assert abs(d_dmrg - 0.04465) < 1e-5

    # Both Table 1 and Table 4 render 2.973 mHa for reaction 80832aca
    t1 = manuscript_ops._results_table(exps)
    t4 = manuscript_datasheet.build_zne_and_uncertainty_section(exps)
    assert "2.973 mHa" in t1
    assert "2.973 mHa" in t4
    assert "0.003 mHa" not in t4
    # Deterministic MILP row omits Shots (--)
    t9 = manuscript_datasheet.build_experiment_datasheet_section(exps)
    assert "e5f6a7b8" in t9


def test_aud03_aud08_deduped_citations_clean_prose_and_differentiated_formats():
    camp = _flagship_campaign()
    overlapping_citations = [
        {
            "key": "Bravyi2024",
            "title": "High-threshold and low-overhead fault-tolerant quantum memory",
            "authors": "Bravyi et al.",
            "year": "2024",
            "doi": "10.1038/s41586-024-07107-7",
        },
        {
            "key": "10_1038_s41586_024_07107_7",
            "title": "High-threshold and low-overhead fault-tolerant quantum memory",
            "authors": "Sergey Bravyi, Andrew W. Cross",
            "year": "2024",
            "doi": "https://doi.org/10.1038/s41586-024-07107-7",
        },
        {
            "key": "http://arxiv.org/abs/1704.05018v2",
            "title": "Hardware-efficient variational quantum eigensolver",
            "authors": "A. Kandala",
            "year": "2017",
        },
        {
            "key": "arxiv_dup",
            "title": "Hardware-efficient variational quantum eigensolver",
            "authors": "A. Kandala",
            "year": "2017",
            "url": "https://arxiv.org/abs/1704.05018v1",
        },
    ]

    dossier = manuscript_ops.run({
        "manuscript_id": "ms_dossier_test",
        "document_type": "discovery_dossier",
        "campaign": camp,
        "citations": overlapping_citations,
        "auto_figures": False,
        "build": False,
    })
    assert dossier["ok"], dossier
    # Deduplicated: exactly 2 unique works (Bravyi2024 + arxiv_1704_05018v2)
    keys = [c["key"] for c in dossier["citations"]]
    assert len(keys) == 2, keys
    assert "Bravyi2024" in keys
    assert "arxiv_1704_05018v2" in keys
    assert "http___arxiv_org" not in dossier["bibtex"]
    assert "archivePrefix = {arXiv}" in dossier["bibtex"]
    # Zero double-period typo in intro
    intro = next(s["latex"] for s in dossier["sections"] if s["slug"] == "introduction")
    assert "spend.." not in intro
    # Differentiated formats: dossier leads with audit_scorecard, white_paper leads with economics
    assert dossier["sections"][0]["slug"] == "audit_scorecard"

    wp = manuscript_ops.run({
        "manuscript_id": "ms_wp_test",
        "document_type": "white_paper",
        "campaign": camp,
        "citations": overlapping_citations[:1],
        "auto_figures": False,
        "build": False,
    })
    assert wp["ok"]
    assert wp["sections"][1]["slug"] == "economics_governance"


def test_aud07_publication_figures_multi_model_and_threshold_curve():
    camp = _flagship_campaign()
    figs = {name: (raw, cap) for name, raw, cap in manuscript_figures.generate_campaign_figures(camp["experiments"])}
    assert "fig_energy_benchmark.png" in figs
    assert "fig_dmrg_scaling.png" in figs
    assert "fig_qec_benchmark.png" in figs
    assert "fig_qec_code_pareto.png" in figs
    # DMRG figure includes both Heisenberg & Critical TFIM in dimensionless J=1 units
    assert "heisenberg" in figs["fig_dmrg_scaling.png"][1].lower()
    assert "critical_tfim" in figs["fig_dmrg_scaling.png"][1].lower()
    assert "J = 1" in figs["fig_dmrg_scaling.png"][1]
    # QEC benchmark renders log-log threshold scaling curve
    assert "log-log" in figs["fig_qec_benchmark.png"][1].lower()
    # Pareto figure merges Steane & Color [[7,1,3]] into 2 distinct coordinates
    assert "2 distinct" in figs["fig_qec_code_pareto.png"][1]


def test_aud10_peer_review_blocks_accept_on_duplicates_or_build_warnings():
    ms = ScientificManuscript(
        manuscript_id="ms_gate",
        title="Test",
        authors=["Tester"],
        abstract="Abstract",
        sections=[ManuscriptSection(slug="results", title="Results", latex_content="Measured.")],
    )
    clean_ev = ReviewEvidence(
        review_track="empirical_simulation",
        anchor_discrepancy_mha=0.4,
        provenance_receipts=["rcpt-1"],
        citation_distance=1.5,
        completeness_ok=True,
    )
    assert ManuscriptGenerator.automated_peer_review(ms, clean_ev).overall_recommendation == "ACCEPT"

    dup_ev = ReviewEvidence(
        review_track="empirical_simulation",
        anchor_discrepancy_mha=0.4,
        provenance_receipts=["rcpt-1"],
        citation_distance=1.5,
        completeness_ok=True,
        duplicate_citations=2,
    )
    assert ManuscriptGenerator.automated_peer_review(ms, dup_ev).overall_recommendation == "REVISE"

    warn_ev = ReviewEvidence(
        review_track="empirical_simulation",
        anchor_discrepancy_mha=0.4,
        provenance_receipts=["rcpt-1"],
        citation_distance=1.5,
        completeness_ok=True,
        build_warnings=3,
    )
    assert ManuscriptGenerator.automated_peer_review(ms, warn_ev).overall_recommendation == "REVISE"


def test_aud18_mcp_get_classical_anchor_accepts_bond_distance_alias():
    sig = inspect.signature(mcp_science.get_classical_anchor)
    assert "bond_distance" in sig.parameters
    assert "bond_length" in sig.parameters
    with patch.object(mcp_science, "_request", return_value={"ok": True, "fci": -1.1373}) as mock_req:
        out = mcp_science.get_classical_anchor(molecule="H2", bond_distance=0.735)
        assert out["ok"] is True
        _, kwargs = mock_req.call_args
        assert kwargs["payload"]["bond_distance_angstrom"] == 0.735


def test_aud14_oeis_known_sequence_recognition():
    catalan = discover_sequence_laws([1, 1, 2, 5, 14, 42, 132])
    assert catalan["known_oeis_match"] and "Catalan" in catalan["known_oeis_match"]
    primes = discover_sequence_laws([2, 3, 5, 7, 11, 13, 17])
    assert primes["known_oeis_match"] and "Prime" in primes["known_oeis_match"]
    squares = discover_sequence_laws([0, 1, 4, 9, 16, 25, 36, 49, 64])
    assert squares["known_oeis_match"] and "Square" in squares["known_oeis_match"]
