"""Tests for scripts/verify-evidence-run.py evidence gate validators."""
from __future__ import annotations

import importlib.util
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


def _load():
    spec = importlib.util.spec_from_file_location("verify_evidence_run", ROOT / "scripts" / "verify-evidence-run.py")
    mod = importlib.util.module_from_spec(spec)
    assert spec and spec.loader
    spec.loader.exec_module(mod)
    return mod


def test_vqe_claimable_invariant_catches_nonconverged_and_ci_crossing():
    mod = _load()
    bad = {
        "measured": True, "delta_mha": 0.9865625, "ci95_mha": 1.3288053,
        "ci95_upper_delta_mha": 2.3153678, "claimable": True, "converged": False,
        "chemical_accuracy": True, "chemical_accuracy_statistically_bounded": True,
        "chemical_accuracy_point_estimate": True,
    }
    errs = mod.check_vqe_result(bad)
    assert any("claimable invariant violated" in e for e in errs)
    assert any("statistically_bounded mismatch" in e for e in errs)
    good = {
        "measured": True, "delta_mha": 0.2, "ci95_mha": 0.4,
        "ci95_upper_delta_mha": 0.6, "claimable": True, "converged": True,
        "chemical_accuracy": True, "chemical_accuracy_statistically_bounded": True,
        "chemical_accuracy_point_estimate": True,
    }
    assert mod.check_vqe_result(good) == []


def test_pes_qaoa_qec_invariants_catch_audited_defects():
    mod = _load()
    assert mod.check_pes_result({"points": [{"bond_distance": 0.7, "energy": -1.1, "fci_exact_energy": -1.1}]})
    assert mod.check_qaoa_result({"approximation_ratio": 0.5, "cut_value": 8, "optimal_cut": 10, "ratio_ci95": [0.4, 0.6]})
    assert mod.check_qec_distance_result({"n": 72, "k": 12, "d": 5, "d_kind": "proved"})
    assert mod.check_qec_memory_result({"ler": 0.025, "ci_low": 0.01, "ci_high": 0.05, "ci_level": 0.99, "d_circ": 5, "linked_d_proved": 6})
    assert mod.check_conjecture_result({"measured": True, "proof_status": "proved", "novelty_status": "novel"})
    good_conj = {
        "measured": False, "novelty_status": "known",
        "known_oeis_match": "Fibonacci numbers (OEIS A000045)",
        "candidates": [{"proof_status": "not-a-proof", "holdout_verified": True}],
    }
    assert mod.check_conjecture_result(good_conj) == []


def test_qec_ledger_rows_reject_contradicts_against_non_measured_baseline():
    mod = _load()
    runs = [
        {"run_id": "dist", "shots": 0},
        {"run_id": "mem", "shots": 200, "scientific_outcome": "contradicts", "baseline_run_id": "dist", "ci_level": 0.95},
    ]
    errs = mod.check_qec_ledger_rows(runs)
    assert any("contradicts" in e for e in errs)
    assert any("not a measured run" in e for e in errs)


def test_extended_run_rejects_degenerate_campaign_a_and_missing_values():
    mod = _load()
    bad = {"kind": "qec_campaign_a", "status": "completed", "ok": True, "n": 0, "k": 0, "d": None, "degenerate": True}
    errs = mod.check_extended_run(bad)
    assert any("degenerate" in e for e in errs)
    assert any("result_sha256" in e for e in errs)
    assert mod.check_extended_run({"kind": "thermodynamic_limit", "status": "completed", "ok": True, "measured": True, "result_sha256": "x"})
    good = {"kind": "qec_campaign_a", "status": "completed", "ok": True, "n": 18, "k": 4, "d": 3, "degenerate": False, "result_sha256": "x"}
    assert mod.check_extended_run(good) == []


def test_screenshot_duplicate_detection_and_stale_pdf_text():
    mod = _load()
    inv = [{"file": "a.png", "sha256": "h1"}, {"file": "b.png", "sha256": "h1"}]
    assert any("unexpected duplicate" in e for e in mod.check_screenshot_duplicates(inv, []))
    assert mod.check_screenshot_duplicates(inv, [{"file": "b.png", "alias_of": "a.png"}]) == []
    near = [{"file": "a.png", "sha256": "h1"}, {"file": "b.png", "sha256": "h2"}]
    errs = mod.check_screenshot_duplicates(near, [{"file": "b.png", "alias_of": "a.png"}])
    assert any("not byte-identical" in e for e in errs)
    assert any("missing inventory" in e for e in mod.check_screenshot_duplicates(near, [{"file": "c.png", "alias_of": "a.png"}]))
    assert mod.check_pdf_stale_text("surface_d3 LER 0.0000 [0.0000, ...]")
    assert mod.check_pdf_stale_text("ad90f9d5 pes H2 R=0.741 sto-3g")
    assert mod.check_pdf_stale_text("7ad688bb bravyi2024_bb_72_12_6 [[72,12,?]]")
    assert mod.check_pdf_stale_text("LER 0.0040 [0.0011, 0.0145]") == []


def test_console_error_allowlist_accepts_declared_preauth_probe_only():
    mod = _load()
    patterns = [
        "static KUBONA_API_TOKEN is disabled in production",
        "Failed to fetch loops",
        "Failed to load resource: the server responded with a status of 403",
    ]
    assert mod.check_console_errors([
        "Failed to fetch loops: OperationError: static KUBONA_API_TOKEN is disabled in production",
        "Failed to load resource: the server responded with a status of 403 (Forbidden)",
    ], patterns) == []
    # A random 403 not declared must still be rejected.
    errs = mod.check_console_errors([
        "Failed to fetch something: HTTP 403 Forbidden",
    ], patterns)
    assert errs and "unexpected console error" in errs[0]


def test_publication_validator_catches_missing_metadata_and_auto_publish(tmp_path):
    mod = _load()
    bad_pub = {
        "docType": "white_paper", "create_status": 201, "verify_status": 200,
        "verify_summary": {"numbers_checked": 0, "citations_checked": 14, "blocking": 1},
        "build_status": 200, "signoff_status": 200, "deposit_status": 200,
        "deposit_manifest": {"state": "published", "auto_publish": True, "requires_human_upload": False, "doi": "10.1/x"},
        "pdf_file": "missing.pdf", "export_file": "missing.json",
    }
    errs = mod.check_publication(bad_pub, tmp_path)
    joined = "\n".join(errs)
    assert "verification counts invalid" in joined
    assert "deposit manifest not staged-only" in joined
    assert "PDF missing" in joined


def test_publication_validator_rejects_stale_pdf_text_through_helper(tmp_path, monkeypatch):
    mod = _load()
    pdf = tmp_path / "probe.pdf"
    pdf.write_bytes(b"%PDF-1.4 synthetic probe")
    pub = {
        "docType": "white_paper", "create_status": 201, "verify_status": 200,
        "verify_summary": {"numbers_checked": 1, "citations_checked": 1, "blocking": 0},
        "build_status": 200, "signoff_status": 200, "deposit_status": 200,
        "deposit_manifest": {
            "state": "staged-needs-human-upload", "auto_publish": False,
            "requires_human_upload": True, "doi": None,
        },
        "pdf_file": "probe.pdf", "export_file": "missing.json",
        "pdf_sha256": mod.sha256_file(pdf), "build_hash": mod.sha256_file(pdf),
        "pdf_metadata": {"title": "T", "author": "A", "subject": "S", "pages": 1},
    }
    bad_text = (
        "surface_d3 LER 0.0000 [0.0000, ...]\n"
        "ad90f9d5 pes H2 R=0.741 sto-3g\n"
        "7ad688bb bravyi2024_bb_72_12_6 [[72,12,?]]\n"
    )
    real_run = mod.subprocess.run

    def fake_which(name):
        return "/usr/bin/pdftotext" if name == "pdftotext" else None

    def fake_run(cmd, *args, **kwargs):
        if cmd and cmd[0] == "pdftotext":
            return mod.subprocess.CompletedProcess(cmd, 0, stdout=bad_text, stderr="")
        return real_run(cmd, *args, **kwargs)

    monkeypatch.setattr(mod.shutil, "which", fake_which)
    monkeypatch.setattr(mod.subprocess, "run", fake_run)
    joined = "\n".join(mod.check_publication(pub, tmp_path))
    assert "PDF text contains stale LER 0.0000" in joined
    assert "PDF PES datasheet row mislabelled" in joined
    assert "unresolved distance placeholder" in joined
