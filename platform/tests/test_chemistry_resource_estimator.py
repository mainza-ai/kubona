"""C2.10 classical-only resource estimator tests (derived formulas)."""

from __future__ import annotations

import math

import pytest

from kubona.chemistry import (
    estimate_qpe_resources,
    estimate_sqd_resources,
    estimate_vqe_resources,
)


def test_qpe_estimate_matches_documented_formula():
    terms = {"ZZ": -1.0, "XX": 0.25, "II": 0.5}
    res = estimate_qpe_resources(pauli_coefficients=terms, energy_error_hartree=0.0016,
                                 shots=100, system_qubits=4)
    lam = 1.75
    m = math.ceil(math.log2(2 * math.pi * lam / 0.0016))
    oracle = 2 * len(terms) + 4 * 4
    assert res["estimate_only"] is True and res["claimable"] is False
    assert res["measured"] is False and res["hardware"] is False
    assert res["pauli_lambda"] == pytest.approx(lam)
    assert res["phase_bits"] == m
    assert res["toffoli_per_oracle_estimate"] == oracle
    assert res["total_toffoli_estimate"] == 2 * m * oracle
    assert res["logical_qubits"] == 4 + m + 1
    assert len(res["assumptions"]) >= 4
    with pytest.raises(ValueError):
        estimate_qpe_resources(pauli_coefficients={}, energy_error_hartree=0.001)
    with pytest.raises(ValueError):
        estimate_qpe_resources(pauli_coefficients={"Z": 1.0}, energy_error_hartree=0.0)
    with pytest.raises(ValueError):
        estimate_qpe_resources(pauli_coefficients={"Z": float("nan")}, energy_error_hartree=0.01)


def test_vqe_and_sqd_estimates_are_explicit_and_bounded():
    v = estimate_vqe_resources(n_qubits=4, layers=2, pauli_term_count=12, shots=512)
    assert v["parameters"] == 2 * 4 * 2
    assert v["two_qubit_gates_per_circuit"] == 3 * 2
    assert v["ungrouped_measurement_circuit_executions_estimate"] == 12 * 512
    assert v["estimate_only"] is True
    s = estimate_sqd_resources(n_qubits=8, shots=1000, batches=4, max_subspace_dim=256)
    assert s["effective_subspace_dim_bound"] == 256
    assert s["dense_diagonalization_flops_order_estimate"] == 256 ** 3
    assert s["estimate_only"] is True
    with pytest.raises(ValueError):
        estimate_sqd_resources(n_qubits=7, shots=100, batches=1, max_subspace_dim=16)
    with pytest.raises(ValueError):
        estimate_sqd_resources(n_qubits=8, shots=0, batches=1, max_subspace_dim=16)
