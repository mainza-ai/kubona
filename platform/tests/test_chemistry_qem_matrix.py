"""C3.1/C3.9 offline QEM matrix + evidence archive/budget register tests."""

from __future__ import annotations

import json

import pytest

from kubona.chemistry import record_qem_budget, run_qem_matrix


def test_offline_qem_matrix_executes_real_zne_and_labels_estimates(tmp_path, monkeypatch):
    pytest.importorskip("numpy")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    res = run_qem_matrix(shots_override=512, seed_override=7, archive=True)
    assert res["success"] is True, res
    assert res["kind"] == "chemistry_qem_matrix"
    assert res["budget_spend"]["usd_spent"] == 0.0
    assert res["claim_verdict"] == "not_claimable_offline_benchmark"
    executed = [r for r in res["runs"] if r["status"] == "executed_noisy_simulation"]
    estimates = [r for r in res["runs"] if r["status"] == "estimate_only_not_executed"]
    assert executed and estimates == []
    assert {r["method"] for r in executed} == {
        "NONE", "ZNE", "M3", "CDR", "VNCDR", "VD", "EV", "PEA", "PEC", "QSE", "SQD",
    }
    assert res["estimated_methods"] == []
    assert res["failure_modes"] == []
    for method in ("CDR", "VNCDR", "VD", "EV"):
        rows = [r for r in executed if r["method"] == method]
        assert len(rows) == 2 * 3 * 1
        assert all(r["device"] == "aer-depolarizing-readout-simulator" for r in rows)
        assert all("raw_value" in r and "uncertainty" in r and "model_adequate" in r for r in rows)
    pea = [r for r in executed if r["method"] == "PEA"]
    pec = [r for r in executed if r["method"] == "PEC"]
    assert len(pea) == 6 and len(pec) == 6
    assert all(r["device"] == "aer-readout-bitflip-simulator" for r in pea + pec)
    assert all(r["details"]["extrapolator"] == "linear" and len(r["details"]["scales"]) == 3 for r in pea if r["noise_rate"] > 0)
    assert all(r["details"]["sampling_overhead"] >= 1.0 for r in pec)
    qse = [r for r in executed if r["method"] == "QSE"]
    sqd = [r for r in executed if r["method"] == "SQD"]
    assert len(qse) == 3 and len(sqd) == 3
    assert all(r["details"]["chemistry_benchmark"] == "h2_active_space_sto3g" for r in qse + sqd)
    assert all(r["units"] == "hartree" and r["device"] == "aer-depolarizing-readout-simulator" for r in qse + sqd)
    assert all(r["true_value"] == pytest.approx(-1.137270174660904, abs=1e-8) for r in qse + sqd)
    assert all(r["abs_error_mha"] == pytest.approx(abs(r["value"] - r["true_value"]) * 1000.0) for r in qse + sqd)
    assert all(r["model_adequate"] is True for r in sqd)
    assert all(r["abs_error_mha"] <= 1.6 for r in sqd)
    assert any(r["raw_value"] is not None for r in qse)
    assert any(r["abs_error_mha"] <= 5.0 for r in qse if r["noise_rate"] == 0.0)
    assert all("pauli_expectations" in r["details"] for r in qse)
    assert all(r["hardware"] is False for r in res["runs"])
    # For every circuit/noise/seed, ZNE and raw were evaluated; summary counts match.
    zne = [r for r in executed if r["method"] == "ZNE"]
    assert len(zne) == 2 * 3 * 1
    assert all("interval_95" in r for r in zne)
    m3 = [r for r in executed if r["method"] == "M3"]
    assert len(m3) == 2 * 3 * 1
    assert all(r["device"] == "aer-readout-bitflip-simulator" and r["calibration"]["shots_per_state"] == 512 for r in m3)
    assert all(r["abs_error"] <= r["raw_abs_error"] + 1e-12 for r in m3)
    # at zero noise ZNE/NONE should be close to true value.
    noisy_zero = [r for r in executed if r["noise_rate"] == 0.0]
    assert all(r["abs_error"] < 0.15 for r in noisy_zero)
    assert res["archive_sha256"] and len(res["archive_sha256"]) == 64
    # Deterministic report (except timestamps/archive paths) for same seed/shots.
    res2 = run_qem_matrix(shots_override=512, seed_override=7, archive=False)
    assert res2["matrix_hash"] == res["matrix_hash"]
    assert [(r["method"], r["noise_rate"], r["value"] if "value" in r else None) for r in res2["runs"] if r["status"] == "executed_noisy_simulation"] == \
           [(r["method"], r["noise_rate"], r["value"] if "value" in r else None) for r in executed]
    # Archive was stored content-addressed and verifies.
    from kubona.chemistry import ArtifactStore
    ArtifactStore(tmp_path / "artifacts").verify_manifest([res["archive_artifact"]])


def test_qem_budget_register_append_validates_and_chains(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    monkeypatch.setenv("KUBONA_CHEMISTRY_QEM_BUDGET_FILE", str(tmp_path / "budget.json"))
    r1 = record_qem_budget({"kind": "budget_requested", "amount_usd": 5.0, "note": "R2 attempt"})
    assert r1["ok"] is True and r1["entries_count"] == 1
    r2 = record_qem_budget({"kind": "attempt_blocked", "amount_usd": 0.0, "note": "no signed operator approval", "attempt_id": "r2-1"})
    assert r2["entry"]["prev_hash"] == r1["entry"]["entry_hash"]
    assert r2["total_spend_recorded_usd"] == 0.0
    r3 = record_qem_budget({"kind": "spend_recorded", "amount_usd": 1.25, "attempt_id": "live-1"})
    assert r3["total_spend_recorded_usd"] == 1.25
    doc = json.loads((tmp_path / "budget.json").read_text())
    assert len(doc["entries"]) == 3 and doc["head_hash"] == r3["entry"]["entry_hash"]
    with pytest.raises(ValueError):
        record_qem_budget({"kind": "spend_recorded", "amount_usd": -1})
    with pytest.raises(ValueError):
        record_qem_budget({"kind": "invalid_kind", "amount_usd": 1})
    with pytest.raises(ValueError):
        record_qem_budget({"kind": "spend_recorded", "amount_usd": float("nan")})
