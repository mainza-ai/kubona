"""SqDRIFT stochastic sampling prototype (C2.4 first pass, bounded offline).

Implements Campbell (2019) stochastic compilation (SqDRIFT) on small Pauli
Hamiltonians (<=4 qubits): at each step sample a Pauli term with probability
|c_i|/lambda and apply exp(-i sign(c_i) P_i tau), tau = t*lambda/steps.
Returns trajectory-sampled final energies, exact time-evolved reference, and
error vs steps/trajectories. No synthetic convergence schedule and no hardware
claim. SKQD circuit-level sampling remains planned; this module is the governed
SqDRIFT sampling lane.
"""

from __future__ import annotations

import math
from typing import Any

import numpy as np

from .provenance import attach_provenance

SQDRIFT_SCHEMA = "kubona.chemistry.sqdrift/v1"


def _pauli_matrix(label: str, n: int) -> np.ndarray:
    mats = {
        "I": np.eye(2, dtype=complex),
        "X": np.array([[0, 1], [1, 0]], dtype=complex),
        "Y": np.array([[0, -1j], [1j, 0]], dtype=complex),
        "Z": np.array([[1, 0], [0, -1]], dtype=complex),
    }
    op = np.array([[1.0 + 0j]])
    for ch in label:
        op = np.kron(op, mats[ch])
    return op


def _build_hamiltonian(pauli_coefficients: dict[str, float], n_qubits: int):
    terms = []
    hmat = np.zeros((2 ** n_qubits, 2 ** n_qubits), dtype=complex)
    for label, coeff in pauli_coefficients.items():
        lab = str(label).strip().upper()
        if len(lab) != n_qubits or any(ch not in "IXYZ" for ch in lab):
            raise ValueError(f"Pauli label {label!r} must be length {n_qubits} over IXYZ")
        c = float(coeff)
        if not math.isfinite(c):
            raise ValueError(f"Pauli coefficient for {label!r} must be finite")
        if c == 0.0:
            continue
        mat = _pauli_matrix(lab, n_qubits)
        terms.append((lab, c, mat))
        hmat += c * mat
    if not terms:
        raise ValueError("pauli_coefficients needs at least one non-zero term")
    lam = float(sum(abs(c) for _, c, _ in terms))
    return terms, hmat, lam


def run_sqdrift(
    spec: dict[str, Any],
    *,
    store: Any | None = None,
) -> dict[str, Any]:
    if not isinstance(spec, dict):
        return {"success": False, "kind": "chemistry_sqdrift", "error": "SqDRIFT spec must be a JSON object", "error_code": "invalid_problem"}
    pauli = spec.get("pauli_coefficients")
    if not isinstance(pauli, dict) or not pauli:
        return {"success": False, "kind": "chemistry_sqdrift", "error": "pauli_coefficients must be a non-empty object", "error_code": "invalid_problem"}
    n = spec.get("n_qubits")
    if isinstance(n, bool) or not isinstance(n, int) or n < 1 or n > 4:
        return {"success": False, "kind": "chemistry_sqdrift", "error": "n_qubits must be an integer in [1,4]", "error_code": "unsupported_input"}
    try:
        t = float(spec.get("time", 0.5))
    except (TypeError, ValueError):
        return {"success": False, "kind": "chemistry_sqdrift", "error": "time must be numeric", "error_code": "invalid_problem"}
    if not math.isfinite(t) or abs(t) > 10.0:
        return {"success": False, "kind": "chemistry_sqdrift", "error": "time must be finite in [-10,10]", "error_code": "invalid_problem"}
    steps = spec.get("steps", 64)
    trajectories = spec.get("trajectories", 16)
    seed = spec.get("seed", 7)
    if isinstance(steps, bool) or not isinstance(steps, int) or steps < 2 or steps > 4096:
        return {"success": False, "kind": "chemistry_sqdrift", "error": "steps must be an integer in [2,4096]", "error_code": "invalid_problem"}
    if isinstance(trajectories, bool) or not isinstance(trajectories, int) or trajectories < 1 or trajectories > 128:
        return {"success": False, "kind": "chemistry_sqdrift", "error": "trajectories must be an integer in [1,128]", "error_code": "invalid_problem"}
    if isinstance(seed, bool) or not isinstance(seed, int):
        return {"success": False, "kind": "chemistry_sqdrift", "error": "seed must be an integer", "error_code": "invalid_problem"}
    initial = spec.get("initial_state") or "0" * n
    if not isinstance(initial, str) or len(initial) != n or any(ch not in "01" for ch in initial):
        return {"success": False, "kind": "chemistry_sqdrift", "error": f"initial_state must be a {n}-bit string", "error_code": "invalid_problem"}
    try:
        terms, hmat, lam = _build_hamiltonian(pauli, n)
    except ValueError as exc:
        return {"success": False, "kind": "chemistry_sqdrift", "error": str(exc), "error_code": "invalid_problem"}
    dim = 2 ** n
    psi0 = np.zeros(dim, dtype=complex)
    psi0[int(initial, 2)] = 1.0
    # Exact time evolution reference: exp(-i H t) |psi0> via eigendecomposition.
    try:
        evals, evecs = np.linalg.eigh(hmat)
        psi_exact = evecs @ (np.exp(-1j * evals * t) * (evecs.conj().T @ psi0))
        exact_energy = float(np.real(np.vdot(psi_exact, hmat @ psi_exact)))
        initial_energy = float(np.real(np.vdot(psi0, hmat @ psi0)))
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_sqdrift", "error": f"exact reference failed: {exc}", "error_code": "numerical_error"}
    probs = np.asarray([abs(c) / lam for _, c, _ in terms], dtype=float)
    tau = float(t) * lam / float(steps)
    trajectory_energies: list[float] = []
    for traj in range(int(trajectories)):
        rng = np.random.default_rng(int(seed) * 100003 + traj)
        choices = rng.choice(len(terms), size=int(steps), p=probs)
        psi = psi0.copy()
        for idx in choices:
            _, c, mat = terms[int(idx)]
            theta = float(np.sign(c)) * tau
            psi = math.cos(theta) * psi - 1j * math.sin(theta) * (mat @ psi)
        energy = float(np.real(np.vdot(psi, hmat @ psi)))
        trajectory_energies.append(energy)
    mean_energy = float(np.mean(trajectory_energies))
    std_energy = float(np.std(trajectory_energies, ddof=1)) if len(trajectory_energies) > 1 else 0.0
    stderr = std_energy / math.sqrt(len(trajectory_energies)) if len(trajectory_energies) > 1 else 0.0
    out: dict[str, Any] = {
        "success": True,
        "kind": "chemistry_sqdrift",
        "result_version": "experiment-result-v1",
        "schema_version": SQDRIFT_SCHEMA,
        "method": "Stochastic compilation (SqDRIFT) trajectory sampling",
        "n_qubits": n,
        "time": t,
        "steps": int(steps),
        "trajectories": int(trajectories),
        "seed": int(seed),
        "pauli_lambda": lam,
        "tau": tau,
        "initial_state": initial,
        "energy": mean_energy,
        "energy_initial": initial_energy,
        "energy_exact_evolved": exact_energy,
        "energy_std": std_energy,
        "energy_stderr": stderr,
        "energy_error_hartree": abs(mean_energy - exact_energy),
        "energy_error_mha": abs(mean_energy - exact_energy) * 1000.0,
        "trajectory_energies_hartree": trajectory_energies,
        "measured": False,
        "simulated": True,
        "hardware": False,
        "claimable": False,
        "evidence_class": "sqdrift_stochastic_compilation",
        "limitations": (
            "Bounded SqDRIFT statevector sampling (<=4 qubits); fixed step/trajectory counts with explicit "
            "random seed; no synthetic convergence sequence, no SKQD circuit implementation here, no hardware claim."
        ),
        "execution_time_ms": 0.0,
        "error_message": "",
    }
    problem_for_prov = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": f"sqdrift_{n}q", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 1.0"}},
        "method": {"driver": "vqe", "basis": "sto-3g"},
    }
    try:
        return attach_provenance(
            out, problem_for_prov, store=store,
            payloads={"sqdrift_summary": {
                "n_qubits": n, "time": t, "steps": int(steps), "trajectories": int(trajectories),
                "seed": int(seed), "mean_energy": mean_energy, "exact_evolved": exact_energy,
                "pauli_lambda": lam,
            }},
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_sqdrift",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal")}


__all__ = ["SQDRIFT_SCHEMA", "run_sqdrift"]
