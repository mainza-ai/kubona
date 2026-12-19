"""C3.2/C3.3 QEM pre-dispatch guard and power-gate calibration tests."""

from __future__ import annotations

import pytest

from kubona.chemistry import (
    calibrate_power_gate_from_matrix,
    pre_dispatch_qem_guard,
)


def test_guard_blocks_underpowered_or_over_budget_and_allows_feasible():
    blocked_power = pre_dispatch_qem_guard(method="ZNE", n_qubits=2, n_2q_gates=1, shots=64, budget_usd=100.0)
    assert blocked_power["allowed"] is False
    assert any("power" in b for b in blocked_power["blockers"])
    blocked_cost = pre_dispatch_qem_guard(
        method="CDR", n_qubits=4, n_2q_gates=4, shots=65536,
        budget_usd=0.25, usd_per_second=0.001, require_power_ok=False,
    )
    assert blocked_cost["allowed"] is False
    assert any("estimated_usd" in b for b in blocked_cost["blockers"])
    blocked_ru = pre_dispatch_qem_guard(
        method="CDR", n_qubits=4, n_2q_gates=4, shots=65536,
        budget_usd=1000.0, ru_budget=0.0001, require_power_ok=False,
    )
    assert blocked_ru["allowed"] is False and any("ru_budget" in b for b in blocked_ru["blockers"])
    ok = pre_dispatch_qem_guard(
        method="CDR", n_qubits=4, n_2q_gates=4, shots=65536,
        budget_usd=1000.0, ru_budget=1000.0, require_power_ok=False,
    )
    assert ok["ok"] is True and ok["allowed"] is True
    assert ok["estimate_only"] is True
    assert len(ok["assumptions"]) >= 2
    auto = pre_dispatch_qem_guard(method="AUTO", n_qubits=2, n_2q_gates=1, shots=1024)
    assert auto["allowed"] is False and "advisor" in auto["error"]
    with pytest.raises(ValueError):
        pre_dispatch_qem_guard(method="ZNE", n_qubits=2, n_2q_gates=1, shots=1024, budget_usd=-1)


def test_calibration_reports_evidence_without_threshold_mutation():
    matrix = {"runs": [
        {"status": "executed_noisy_simulation", "method": "ZNE", "true_value": 1.0,
         "value": 0.98, "abs_error": 0.02, "interval_95": [0.95, 1.01]},
        {"status": "executed_noisy_simulation", "method": "ZNE", "true_value": 1.0,
         "value": 0.90, "abs_error": 0.10, "interval_95": [0.85, 0.99]},
        {"status": "estimate_only_not_executed", "method": "CDR"},
    ]}
    rep = calibrate_power_gate_from_matrix(matrix, min_samples=4)
    assert rep["ok"] is True and rep["sample_count"] == 2
    assert rep["observed_ci95_coverage"] == pytest.approx(0.5)
    assert rep["mean_abs_error"] == pytest.approx(0.06)
    assert rep["sample_sufficient"] is False
    assert rep["status"] == "insufficient_samples_for_threshold_update"
    assert rep["thresholds_updated"] is False
    rep2 = calibrate_power_gate_from_matrix({"runs": matrix["runs"] * 2}, min_samples=4)
    assert rep2["sample_sufficient"] is True and rep2["status"] == "calibration_evidence_recorded"
    assert rep2["thresholds_updated"] is False
    bad = calibrate_power_gate_from_matrix({})
    assert bad["ok"] is False and bad["error_code"] == "invalid_problem"


def test_adaptive_qem_selector_never_uses_true_value_and_records_negative_or_adopt():
    from kubona.chemistry import evaluate_adaptive_qem_selector, run_qem_matrix

    # Real offline matrix run (equal shots per scale/raw is fixed by config; selector uses archived evidence).
    mat = run_qem_matrix(shots_override=512, seed_override=7, archive=False)
    rep = evaluate_adaptive_qem_selector(mat)
    assert rep["ok"] is True, rep
    assert rep["sample_count"] >= 4
    assert all(d["true_value_used_in_selection"] is False for d in rep["decisions"])
    assert rep["adopted"] in (True, False)
    assert rep["decision"] in ("adopt_adaptive_selector", "negative_result_not_adopted")

    # Synthetic evidence where high conditioning forces raw fallback; no true-value peeking needed.
    runs = []
    for i in range(4):
        runs += [
            {"status": "executed_noisy_simulation", "method": "NONE", "circuit": "c", "noise_rate": 0.0,
             "seed": i, "shots": 100, "true_value": 1.0, "value": 1.0, "abs_error": 0.0},
            {"status": "executed_noisy_simulation", "method": "ZNE", "circuit": "c", "noise_rate": 0.0,
             "seed": i, "shots": 100, "true_value": 1.0, "value": 0.9, "abs_error": 0.1,
             "interval_95": [0.5, 1.3], "condition_number": 100.0, "clip": False},
        ]
    syn = evaluate_adaptive_qem_selector({"runs": runs})
    assert syn["ok"] is True
    assert syn["adopted"] is False and syn["decision"] == "negative_result_not_adopted"
    assert all(d["selected_method"] == "NONE" for d in syn["decisions"])
    assert syn["mean_abs_error_adaptive"] == pytest.approx(syn["mean_abs_error_raw"])
