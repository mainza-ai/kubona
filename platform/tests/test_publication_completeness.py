"""Tests for Publication Completeness Phases 0–6 (Datasheet, ZNE/CI, Figures, Scholarly Frame)."""

from __future__ import annotations

import sys
from pathlib import Path

BRIDGE_DIR = str(Path(__file__).resolve().parents[1] / "bridge")
if BRIDGE_DIR not in sys.path:
    sys.path.insert(0, BRIDGE_DIR)

import manuscript_datasheet  # noqa: E402
import manuscript_figures  # noqa: E402
import manuscript_ops  # noqa: E402


def test_publication_completeness_datasheet_declarations_refs_and_figures():
    rows = [
        {
            "job_id": "11112222-3333-4444-5555-666677778888",
            "kind": "vqe_hardware",
            "backend": "ibm_fez",
            "hardware": True,
            "mitigated": True,
            "measured": False,
            "seed": 7,
            "shots": 1024,
            "energy": -1.131,
            "fci_exact_energy": -1.137306,
            "delta_mha": 6.306,
            "ci95_mha": 1.25,
            "usage_seconds": 2.0,
            "actual_usd": 3.20,
            "two_qubit_gate_count": 12,
            "qasm_gate_lines": 48,
            "circuit_sha256": "a" * 64,
            "counts_sha256": "b" * 64,
            "calibration": {
                "snapshot_id": "cal_8f65e57d6f49",
                "median_two_qubit_error": 0.00182,
                "median_readout_error": 0.0115,
            },
        }
    ]

    # Phase 1: Experiment Datasheet
    ds_tex = manuscript_datasheet.build_experiment_datasheet_section(rows)
    assert "datasheet.json" in ds_tex
    assert "11112222" in ds_tex
    assert "aaaaaaaaaaaa" in ds_tex
    assert "bbbbbbbbbbbb" in ds_tex
    # Long literal paths must carry break points, or they overrun the margin.
    assert "\\allowbreak" in ds_tex

    # Phase 3: Data & Code Availability
    avail_tex = manuscript_datasheet.build_data_availability_section(rows, "ms_test_01")
    assert "github.com/mainza-ai/kubona" in avail_tex
    assert "CC-BY-4.0" in avail_tex
    assert "qasm/" in avail_tex

    # Phase 4: QEM & Uncertainty — the recorded mitigated point renders in the
    # audited row (mode, energy, and delta), not merely somewhere in the table.
    zne_tex = manuscript_datasheet.build_zne_and_uncertainty_section(rows)
    assert "\\midrule" in zne_tex
    zne_rows = zne_tex.split("\\midrule", 1)[1].split("\\bottomrule", 1)[0]
    assert "mitigated" in zne_rows
    assert "-1.131" in zne_rows
    assert "1.250 mHa" in zne_rows

    # Phase 5: Scholarly declarations + >= 12 canonical BibTeX references
    decl_tex = manuscript_datasheet.build_scholarly_declarations_section({}, ["Mainza AI"])
    assert "Competing Interests" in decl_tex
    assert "Funding" in decl_tex
    assert "CRediT" in decl_tex
    assert len(manuscript_datasheet.CANONICAL_METHOD_REFERENCES) >= 12

    # Phase 2: Transpile overhead & calibration overview figures render crisp PNGs
    figs = manuscript_figures.generate_campaign_figures(rows)
    fig_names = {name for name, _, _ in figs}
    assert "fig_transpile_overhead.png" in fig_names
    assert "fig_calibration_overview.png" in fig_names
    for _, raw, _ in figs:
        assert raw.startswith(b"\x89PNG\r\n\x1a\n")

    # End-to-end compose includes new sections, no template residue, and >= 12 BibTeX keys
    out = manuscript_ops.compose(
        {
            "manuscript_id": "ms_test_01",
            "title": "Hardware Replication Audit",
            "authors": ["Mainza AI"],
            "campaign": {"target_system": "H2", "experiments": rows},
            "evidence": {"resolved_receipts": ["job:11112222-3333-4444-5555-666677778888"]},
            "build": False,
        }
    )
    assert out["ok"] is True
    slugs = {s["slug"] for s in out["sections"]}
    assert "appendix_datasheet" in slugs
    assert "data_availability" in slugs
    assert "declarations" in slugs
    assert "uncertainty_zne" in slugs
    assert "caller's artifact" not in out["main_tex"]
    assert "Sun2018PySCF" in out["bibtex"]
    assert "Peruzzo2014" in out["bibtex"]
    assert "Bravyi2024" not in out["bibtex"]


def test_case_insensitive_citation_collision_merges_into_one_bibtex_entry():
    rows = [
        {
            "job_id": "11112222-3333-4444-5555-666677778888",
            "kind": "vqe_hardware",
            "backend": "ibm_fez",
            "hardware": True,
            "seed": 7,
            "shots": 1024,
            "energy": -1.131,
            "fci_exact_energy": -1.137306,
            "delta_mha": 6.306,
        }
    ]
    out = manuscript_ops.compose(
        {
            "manuscript_id": "ms_cite_01",
            "title": "Citation Collision Audit",
            "authors": ["Mainza AI"],
            "campaign": {"target_system": "H2", "experiments": rows},
            "citations": [
                {"key": "kandala2017", "title": "lower-case duplicate", "authors": "X", "year": "2017"},
                {"key": "peruzzo2014", "title": "lower-case duplicate", "authors": "Y", "year": "2014"},
                {"key": "kim2023", "title": "lower-case duplicate", "authors": "Z", "year": "2023"},
            ],
            "build": False,
        }
    )
    assert out["ok"] is True
    bib = out["bibtex"]
    # BibTeX keys are case-insensitive: every cited key must appear exactly once (cited-only, P-05).
    lowered = [line[len("@misc{") :].rstrip(",").lower() for line in bib.splitlines() if line.startswith("@misc{")]
    lowered += [line[len("@article{") :].rstrip(",").lower() for line in bib.splitlines() if line.startswith("@article{")]
    assert len(lowered) == len(set(lowered)), f"duplicate BibTeX keys: {lowered}"
    assert set(lowered) == {"kandala2017", "peruzzo2014", "kim2023"}
    # The canonical entries win and the canonical key is cited in the intro.
    assert "Kandala2017" in bib and "kandala2017" not in bib
    intro = next(s["latex"] for s in out["sections"] if s["slug"] == "introduction")
    assert "\\cite{Kandala2017}" in intro
    # Cited-only bibliography (P-05): never force uncited references via \nocite{*}.
    assert "\\nocite{*}" not in out["main_tex"]
    assert "\\bibliographystyle{unsrtnat}" in out["main_tex"]

