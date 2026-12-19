"""C1.8 classical cost and first-pass break-even model tests."""

from __future__ import annotations

import pytest

from kubona.chemistry import (
    compare_classical_to_qpu,
    estimate_classical_cost,
    estimate_qpu_cost,
)


def test_classical_cost_uses_measured_seconds_and_explicit_price():
    res = estimate_classical_cost(cpu_seconds=3600.0, wall_usd_per_hour=2.0, cpu_usd_per_hour=1.0)
    assert res["model"] == "classical_cpu_wall_cost_v1_estimate"
    assert res["estimate_only"] is True
    assert res["cpu_cost_usd"] == pytest.approx(1.0)
    assert res["wall_cost_usd"] == pytest.approx(2.0)
    assert res["estimated_usd"] == pytest.approx(2.0)
    zero = estimate_classical_cost(cpu_seconds=7200.0, cpu_usd_per_hour=0.0)
    assert zero["estimated_usd"] == 0.0
    with pytest.raises(ValueError):
        estimate_classical_cost(cpu_seconds=-1.0)
    with pytest.raises(ValueError):
        estimate_classical_cost(cpu_seconds=1.0, cpu_usd_per_hour=float("nan"))


def test_qpu_cost_and_break_even_fixture():
    q = estimate_qpu_cost(shots=1000, seconds_per_shot=0.001, usd_per_second=0.01, overhead_seconds=0.5)
    assert q["total_seconds_estimate"] == pytest.approx(1.5)
    assert q["estimated_usd"] == pytest.approx(0.015)
    assert q["estimate_only"] is True
    cmp = compare_classical_to_qpu(
        classical_cpu_seconds=3600.0,
        qpu_shots=1000,
        qpu_seconds_per_shot=0.001,
        cpu_usd_per_hour=1.0,
        qpu_usd_per_second=0.01,
        qpu_overhead_seconds=0.5,
    )
    assert cmp["classical"]["estimated_usd"] == pytest.approx(1.0)
    assert cmp["qpu"]["estimated_usd"] == pytest.approx(0.015)
    assert cmp["cheaper_estimate"] == "qpu_lower_cost_estimate"
    assert cmp["verdict"] == "quantum_benchmark_only"
    assert cmp["break_even_qpu_usd_per_second"] == pytest.approx(1.0 / 1.5)
    # Zero-priced local fixture never manufactures a quantum advantage.
    local = compare_classical_to_qpu(
        classical_cpu_seconds=10.0, qpu_shots=10, qpu_seconds_per_shot=0.01,
        cpu_usd_per_hour=0.0, qpu_usd_per_second=0.0,
    )
    assert local["cheaper_estimate"] == "both_zero_priced"
    assert local["verdict"] == "classical_sufficient"
    assert local["break_even_qpu_usd_per_second"] is None
    # Classical cheaper fixture.
    cheaper = compare_classical_to_qpu(
        classical_cpu_seconds=1.0, qpu_shots=1000, qpu_seconds_per_shot=0.02,
        cpu_usd_per_hour=1.0, qpu_usd_per_second=0.01,
    )
    assert cheaper["cheaper_estimate"] == "classical_lower_cost_estimate"
    assert cheaper["verdict"] == "classical_sufficient"


def test_break_even_gate_v2_classification_and_fail_closed():
    from kubona.chemistry import break_even_gate_v2

    base = dict(
        classical_cpu_seconds=3600.0, qpu_shots=1000,
        qpu_seconds_per_shot=0.001, cpu_usd_per_hour=1.0,
        qpu_usd_per_second=0.01, qpu_overhead_seconds=0.5,
    )
    # Unclaimable quantum -> benchmark only, never quantum_plausible.
    bench = break_even_gate_v2(**base, quantum_claimable=False)
    assert bench["verdict"] == "quantum_benchmark_only"
    assert bench["gate_version"] == "chemistry_break_even_gate_v2"
    assert bench["estimate_only"] is True
    # Claimable + cheaper quantum cost -> quantum_plausible with assumptions.
    plausible = break_even_gate_v2(**base, quantum_claimable=True, classical_accuracy_reached=True)
    assert plausible["verdict"] == "quantum_plausible"
    assert len(plausible["assumptions"]) >= 3
    # Classical failed target -> blocked even if cheap.
    blocked = break_even_gate_v2(**base, quantum_claimable=True, classical_accuracy_reached=False)
    assert blocked["verdict"] == "blocked"
    # Invalid resource estimate or explicit blocker -> blocked.
    assert break_even_gate_v2(**base, resource_estimate_valid=False)["verdict"] == "blocked"
    assert break_even_gate_v2(**base, blocked_reason="no authorized QPU quota")["verdict"] == "blocked"
    # Classical cheaper than quantum -> classical_sufficient.
    expensive_q = break_even_gate_v2(
        classical_cpu_seconds=1.0, qpu_shots=1000, qpu_seconds_per_shot=0.01,
        cpu_usd_per_hour=1.0, qpu_usd_per_second=1.0, quantum_claimable=True,
    )
    assert expensive_q["verdict"] == "classical_sufficient"
