"""QEC-chemistry simulator (C3.8): repetition-code logical vs physical energy.

Encodes a one-logical-qubit Z Hamiltonian state in a distance-3 or distance-5
repetition code, samples bit-flip noise with Stim, decodes by majority vote,
and compares logical vs unencoded physical energy error under the same
per-qubit error rate. Bounded and offline: no QPU, no second modality, and no
advantage/chemical-accuracy claim. Resource accounting lists data qubits, CNOTs,
measurements, shots, and logical/physical error rates.
"""

from __future__ import annotations

import math
from typing import Any

from .provenance import attach_provenance

QEC_CHEMISTRY_SCHEMA = "kubona.chemistry.qec_chemistry/v1"


def run_qec_chemistry(spec: dict[str, Any], *, store: Any | None = None) -> dict[str, Any]:
    if not isinstance(spec, dict):
        return {"success": False, "kind": "qec_chemistry", "error": "QEC chemistry spec must be a JSON object", "error_code": "invalid_problem"}
    code = str(spec.get("code") or "repetition").strip().lower()
    if code != "repetition":
        return {"success": False, "kind": "qec_chemistry",
                "error": "QEC chemistry v1 supports the bit-flip repetition code only", "error_code": "unsupported_method"}
    d = spec.get("distance", 3)
    if isinstance(d, bool) or not isinstance(d, int) or d not in (3, 5):
        return {"success": False, "kind": "qec_chemistry",
                "error": "repetition-code distance must be 3 or 5", "error_code": "unsupported_input"}
    try:
        p = float(spec.get("error_rate", 0.02))
    except (TypeError, ValueError):
        return {"success": False, "kind": "qec_chemistry", "error": "error_rate must be numeric", "error_code": "invalid_problem"}
    if not math.isfinite(p) or p < 0 or p > 0.5:
        return {"success": False, "kind": "qec_chemistry",
                "error": "bit-flip error_rate must be in [0,0.5]", "error_code": "invalid_problem"}
    shots = spec.get("shots", 4096)
    if isinstance(shots, bool) or not isinstance(shots, int) or shots < 128 or shots > 200_000:
        return {"success": False, "kind": "qec_chemistry", "error": "shots must be an integer in [128,200000]", "error_code": "invalid_problem"}
    seed = spec.get("seed", 7)
    if isinstance(seed, bool) or not isinstance(seed, int):
        return {"success": False, "kind": "qec_chemistry", "error": "seed must be an integer", "error_code": "invalid_problem"}
    state = str(spec.get("logical_state") or "1").strip()
    if state not in ("0", "1"):
        return {"success": False, "kind": "qec_chemistry", "error": "logical_state must be 0 or 1", "error_code": "invalid_problem"}
    pauli = spec.get("pauli_coefficients") or {"Z": 1.0}
    if not isinstance(pauli, dict) or not pauli:
        return {"success": False, "kind": "qec_chemistry", "error": "pauli_coefficients must be a non-empty object", "error_code": "invalid_problem"}
    try:
        c_z = float(pauli.get("Z", 0.0))
        c_i = float(pauli.get("I", 0.0))
        unknown = [k for k in pauli if str(k).upper() not in ("I", "Z")]
    except (TypeError, ValueError):
        return {"success": False, "kind": "qec_chemistry", "error": "pauli coefficients must be numeric", "error_code": "invalid_problem"}
    if unknown:
        return {"success": False, "kind": "qec_chemistry",
                "error": f"QEC chemistry v1 logical Hamiltonian supports I and Z only; got {unknown}",
                "error_code": "unsupported_method"}
    if not (math.isfinite(c_z) and math.isfinite(c_i)):
        return {"success": False, "kind": "qec_chemistry", "error": "pauli coefficients must be finite", "error_code": "invalid_problem"}
    constant = float(spec.get("constant_energy", 0.0))
    if not math.isfinite(constant):
        return {"success": False, "kind": "qec_chemistry", "error": "constant_energy must be finite", "error_code": "invalid_problem"}
    try:
        import numpy as np
        import stim
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "qec_chemistry",
                "error": f"Stim unavailable for QEC-chemistry simulation: {exc}", "error_code": "unsupported_method"}

    # Repetition-code encoding of |state>: data qubit 0 holds the logical state;
    # CNOT fan-out copies it to data qubits 1..d-1. Bit-flip noise on all data
    # qubits; all data qubits are measured in Z and majority-decoded.
    circuit = stim.Circuit()
    circuit.append("R", list(range(d)))
    if state == "1":
        circuit.append("X", [0])
    for q in range(1, d):
        circuit.append("CX", [0, q])
    if p > 0:
        circuit.append("X_ERROR", list(range(d)), p)
    circuit.append("M", list(range(d)))
    sampler = circuit.compile_sampler(seed=int(seed))
    samples = np.asarray(sampler.sample(shots=int(shots)), dtype=int)
    # Stim measurement bits are 0/1 (1 means |1>); majority vote on those bits.
    bits = samples
    ones = np.sum(bits, axis=1)
    logical_bit = (ones > (d // 2)).astype(int)
    # majority-encoded logical Z expectation: |1> -> -1, |0> -> +1
    z_logical_samples = 1 - 2 * logical_bit
    # Unencoded physical reference under the same per-qubit error rate (single
    # data qubit, same noise and measurement model).
    phys_circuit = stim.Circuit()
    phys_circuit.append("R", [0])
    if state == "1":
        phys_circuit.append("X", [0])
    if p > 0:
        phys_circuit.append("X_ERROR", [0], p)
    phys_circuit.append("M", [0])
    phys_bits = np.asarray(phys_circuit.compile_sampler(seed=int(seed) + 1).sample(shots=int(shots)), dtype=int)[:, 0]
    z_phys_samples = 1 - 2 * phys_bits
    mean_z_logical = float(np.mean(z_logical_samples))
    mean_z_phys = float(np.mean(z_phys_samples))
    se_logical = float(np.std(z_logical_samples, ddof=1) / math.sqrt(shots)) if shots > 1 else 0.0
    se_phys = float(np.std(z_phys_samples, ddof=1) / math.sqrt(shots)) if shots > 1 else 0.0
    exact_z = 1.0 if state == "0" else -1.0
    e_logical = constant + c_z * mean_z_logical
    e_phys = constant + c_z * mean_z_phys
    e_exact = constant + c_z * exact_z
    # Extract empirical logical error rates from the measured shot distributions.
    phys_err_rate = float(np.mean(phys_bits != (1 if state == "1" else 0)))
    logical_err_rate = float(np.mean(logical_bit != (1 if state == "1" else 0)))
    encoded_cnots = d - 1
    out: dict[str, Any] = {
        "success": True,
        "kind": "qec_chemistry",
        "result_version": "experiment-result-v1",
        "schema_version": QEC_CHEMISTRY_SCHEMA,
        "code": "repetition_bit_flip",
        "distance": int(d),
        "logical_qubits": 1,
        "physical_data_qubits": int(d),
        "logical_state": state,
        "noise_model": "bit_flip_per_qubit",
        "error_rate": p,
        "shots": int(shots),
        "seed": int(seed),
        "logical_hamiltonian": {"constant_energy": constant, "Z": c_z},
        "exact_logical_energy_hartree": float(e_exact),
        "logical_energy_hartree": float(e_logical),
        "physical_energy_hartree": float(e_phys),
        "logical_energy_error_hartree": abs(e_logical - e_exact),
        "logical_energy_error_mha": abs(e_logical - e_exact) * 1000.0,
        "physical_energy_error_hartree": abs(e_phys - e_exact),
        "physical_energy_error_mha": abs(e_phys - e_exact) * 1000.0,
        "logical_energy_uncertainty_hartree": abs(c_z) * se_logical,
        "physical_energy_uncertainty_hartree": abs(c_z) * se_phys,
        "logical_error_rate": logical_err_rate,
        "physical_error_rate": phys_err_rate,
        "logical_z_expectation": mean_z_logical,
        "physical_z_expectation": mean_z_phys,
        "exact_z_expectation": exact_z,
        "resource_accounting": {
            "logical_qubits": 1, "physical_data_qubits": int(d),
            "encoding_cnots": int(encoded_cnots), "measurements": int(d),
            "ancilla_measurements_for_syndrome": 0,
            "decoder": "majority_vote_bit_flip",
            "shots": int(shots),
            "qpu_seconds": 0.0, "cost_usd": 0.0,
            "note": "Classical Stim simulation only; no hardware/QPU execution and no advantage claim.",
        },
        "measured": True,
        "simulated": True,
        "hardware": False,
        "claimable": False,
        "evidence_class": "qec_chemistry_simulation",
        "method": "Stim bit-flip repetition-code simulation with majority decoding",
        "limitations": (
            "One-logical-qubit Z Hamiltonian in a bit-flip repetition code (distance 3 or 5), "
            "ideal syndrome/majority decoding; not a full quantum error-corrected chemistry run, "
            "not fault-tolerant magic-state overhead, and no chemical-accuracy/hardware claim."
        ),
        "execution_time_ms": 0.0,
        "error_message": "",
    }
    problem_for_prov = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "qec_repetition_logical_qubit", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 1.0"}},
        "method": {"driver": "vqe", "basis": "sto-3g"},
    }
    try:
        return attach_provenance(
            out, problem_for_prov, store=store,
            payloads={"qec_chemistry_summary": {
                "code": "repetition_bit_flip", "distance": int(d), "error_rate": p,
                "logical_error_rate": logical_err_rate, "physical_error_rate": phys_err_rate,
                "logical_energy_hartree": e_logical, "physical_energy_hartree": e_phys,
                "exact_energy_hartree": e_exact,
            }},
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "qec_chemistry",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal")}


__all__ = ["QEC_CHEMISTRY_SCHEMA", "run_qec_chemistry"]
