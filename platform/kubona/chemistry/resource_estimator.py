"""Classical-only resource estimator for quantum-chemistry algorithms.

Every output is an explicit ESTIMATE with named assumptions, never a measured
runtime or a hardware promise. Formulas are deterministic and documented so
tests can pin them and callers can audit the arithmetic.
"""

from __future__ import annotations

import math
from typing import Any


def _finite_positive(value: Any, name: str) -> float:
    try:
        out = float(value)
    except (TypeError, ValueError) as exc:
        raise ValueError(f"{name} must be a finite positive number") from exc
    if not math.isfinite(out) or out <= 0:
        raise ValueError(f"{name} must be a finite positive number")
    return out


def _positive_int(value: Any, name: str, *, minimum: int = 1, maximum: int = 100000) -> int:
    if isinstance(value, bool):
        raise ValueError(f"{name} must be an integer in [{minimum},{maximum}]")
    try:
        num = int(value)
    except (TypeError, ValueError) as exc:
        raise ValueError(f"{name} must be an integer in [{minimum},{maximum}]") from exc
    if num != value and not (isinstance(value, float) and value.is_integer()):
        raise ValueError(f"{name} must be an integer in [{minimum},{maximum}]")
    if num < minimum or num > maximum:
        raise ValueError(f"{name} must be an integer in [{minimum},{maximum}]")
    return num


def estimate_qpe_resources(
    *,
    pauli_coefficients: dict[str, float],
    energy_error_hartree: float,
    shots: int = 1,
    system_qubits: int | None = None,
) -> dict[str, Any]:
    """Estimate qubitization/QPE resources from explicit Pauli 1-norm and error.

    Formula (heuristic_v1, assumptions recorded in output):
      * lambda = sum |c_i| over Pauli terms
      * phase_bits m = ceil(log2(2*pi*lambda / energy_error)) (clamped >= 1)
      * SELECT oracle assumed 2*n_terms + 4*n_qubits Toffoli-equivalent gates
      * total Toffoli estimate = 2 * m * oracle_cost
      * logical qubits = system_qubits + m + 1 phase/flag ancilla
    """
    if not isinstance(pauli_coefficients, dict) or not pauli_coefficients:
        raise ValueError("pauli_coefficients must be a non-empty object")
    coeffs: dict[str, float] = {}
    for label, c in pauli_coefficients.items():
        try:
            val = float(c)
        except (TypeError, ValueError) as exc:
            raise ValueError(f"Pauli coefficient for {label!r} must be numeric") from exc
        if not math.isfinite(val):
            raise ValueError(f"Pauli coefficient for {label!r} must be finite")
        if abs(val) > 0:
            coeffs[str(label)] = val
    if not coeffs:
        raise ValueError("pauli_coefficients contains no non-zero terms")
    err = _finite_positive(energy_error_hartree, "energy_error_hartree")
    n_shots = _positive_int(shots, "shots", minimum=1, maximum=1_000_000)
    lam = float(sum(abs(c) for c in coeffs.values()))
    if lam <= 0:
        raise ValueError("lambda must be positive")
    phase_bits = max(1, int(math.ceil(math.log2((2.0 * math.pi * lam) / err))))
    max_label_len = max(len(label) for label in coeffs)
    inferred_qubits = max(1, max_label_len)
    n_qubits = _positive_int(
        system_qubits if system_qubits is not None else inferred_qubits,
        "system_qubits", minimum=1, maximum=1000,
    )
    n_terms = len(coeffs)
    oracle_cost = 2 * n_terms + 4 * n_qubits
    total_toffoli = 2 * phase_bits * oracle_cost
    logical_qubits = n_qubits + phase_bits + 1
    return {
        "method": "resource_estimator_qpe_v1_estimate",
        "estimate_only": True,
        "claimable": False,
        "measured": False,
        "hardware": False,
        "algorithm": "qubitization_phase_estimation",
        "pauli_lambda": lam,
        "pauli_term_count": n_terms,
        "energy_error_hartree": err,
        "phase_bits": phase_bits,
        "system_qubits": n_qubits,
        "logical_qubits": logical_qubits,
        "toffoli_per_oracle_estimate": oracle_cost,
        "total_toffoli_estimate": total_toffoli,
        "shots": n_shots,
        "assumptions": [
            "energy_error_hartree is the target additive phase-estimation energy error in Hartree",
            "phase_bits m = ceil(log2(2*pi*lambda/energy_error))",
            "SELECT oracle heuristic: 2*n_terms + 4*n_qubits Toffoli-equivalent gates",
            "total Toffoli = 2 * phase_bits * oracle_cost (two oracle calls per phase bit); no QEC distillation/routing overhead",
            "logical qubits = system qubits + phase bits + 1 flag/phase ancilla",
        ],
        "limitations": "Classical resource estimate only; not a runtime measurement or hardware result.",
    }


def estimate_vqe_resources(
    *,
    n_qubits: int,
    layers: int,
    pauli_term_count: int,
    shots: int,
) -> dict[str, Any]:
    """Coarse hardware-efficient VQE resource count from explicit shapes."""
    nq = _positive_int(n_qubits, "n_qubits", minimum=1, maximum=1000)
    ly = _positive_int(layers, "layers", minimum=1, maximum=100)
    terms = _positive_int(pauli_term_count, "pauli_term_count", minimum=1, maximum=1_000_000)
    n_shots = _positive_int(shots, "shots", minimum=1, maximum=1_000_000)
    # Hardware-efficient RY/RZ + CX ring convention: 2 params per qubit per
    # layer, one CX per adjacent pair per layer (closed ring n_qubits CX, open
    # chain n_qubits-1; use explicit open-chain convention n_qubits-1).
    n_params = 2 * nq * ly
    two_qubit_gates = max(0, nq - 1) * ly
    # QWC grouping is grouping-dependent; report a lower-bound-independent
    # raw term measurement cost and explicitly label it as ungrouped.
    measurement_circuit_executions = terms * n_shots
    return {
        "method": "resource_estimator_vqe_v1_estimate",
        "estimate_only": True,
        "claimable": False,
        "measured": False,
        "hardware": False,
        "n_qubits": nq,
        "layers": ly,
        "parameters": n_params,
        "two_qubit_gates_per_circuit": two_qubit_gates,
        "pauli_term_count": terms,
        "shots": n_shots,
        "ungrouped_measurement_circuit_executions_estimate": measurement_circuit_executions,
        "assumptions": [
            "hardware-efficient ansatz: 2 parameters/qubit/layer and open-chain nearest-neighbor CX per layer",
            "measurement estimate assumes no qubit-wise-commuting grouping; actual grouped cost is smaller",
        ],
    }


def estimate_sqd_resources(
    *,
    n_qubits: int,
    shots: int,
    batches: int,
    max_subspace_dim: int,
) -> dict[str, Any]:
    """Bound SQD sampling/diagonalization work from explicit caps."""
    nq = _positive_int(n_qubits, "n_qubits", minimum=2, maximum=1000)
    if nq % 2 != 0:
        raise ValueError("n_qubits must be even (spin-orbital Jordan-Wigner ordering)")
    n_shots = _positive_int(shots, "shots", minimum=1, maximum=1_000_000)
    n_batches = _positive_int(batches, "batches", minimum=1, maximum=100)
    subspace = _positive_int(max_subspace_dim, "max_subspace_dim", minimum=2, maximum=1_000_000)
    effective_dim = min(subspace, n_shots, 2 ** nq)
    # Dense diagonalization heuristic O(d^3) FLOPs order-of-magnitude count;
    # explicit bound not a benchmark.
    dense_flops_order = effective_dim ** 3
    return {
        "method": "resource_estimator_sqd_v1_estimate",
        "estimate_only": True,
        "claimable": False,
        "measured": False,
        "hardware": False,
        "n_qubits": nq,
        "shots": n_shots,
        "batches": n_batches,
        "max_subspace_dim": subspace,
        "effective_subspace_dim_bound": effective_dim,
        "dense_diagonalization_flops_order_estimate": dense_flops_order,
        "assumptions": [
            "effective subspace dimension bounded by min(max_subspace_dim, shots, 2^n_qubits)",
            "dense diagonalization order estimate d^3 FLOPs per batch (sparse solvers may be cheaper)",
        ],
        "limitations": "Sampling/diagonalization cost model only; no QPU or wall-clock promise.",
    }


__all__ = [
    "estimate_qpe_resources",
    "estimate_sqd_resources",
    "estimate_vqe_resources",
]
