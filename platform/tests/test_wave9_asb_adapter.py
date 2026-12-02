"""Unit tests for Wave 9 External ASB Benchmark Adapter (WIK-03 / D4-D6)."""

from __future__ import annotations

from bench_agentic.asb_adapter import evaluate_asb_scorecard, load_asb_tasks


def test_asb_adapter_loads_and_scores_deterministically() -> None:
    tasks = load_asb_tasks([
        {"task_id": "asb-qec-01", "domain": "qec", "objective": "Weight-5 BB LER under SI1000", "success_metric": "ler", "target_threshold": 0.05},
        {"task_id": "asb-chem-02", "domain": "chemistry", "objective": "H2 chemical accuracy", "success_metric": "delta_mha", "target_threshold": 1.6},
        {"task_id": "asb-math-03", "domain": "math", "objective": "CSS orthogonality kernel proof", "success_metric": "verified", "target_threshold": 1.0, "higher_is_better": True},
    ])
    assert [t.domain for t in tasks] == ["qec", "experiment", "math"]

    sc = evaluate_asb_scorecard(
        tasks,
        {
            "asb-qec-01": {"measured_value": 0.018, "provenance_hash": "sha256:aaa"},
            "asb-chem-02": {"measured_value": 0.82, "provenance_hash": "sha256:bbb"},
            "asb-math-03": {"measured_value": 0.0, "provenance_hash": "sha256:ccc"},
        },
        commit_sha="test-sha",
    )
    assert sc["scorecard_version"] == "asb-v1"
    assert sc["zero_qpu_spend"] is True
    assert sc["passed_tasks"] == 2
    assert sc["total_tasks"] == 3
    assert len(sc["scorecard_sha256"]) == 64
