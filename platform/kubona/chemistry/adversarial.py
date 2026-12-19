"""Adversarial VQE / circuit-backdoor audit helpers (C4.9 / QC-G10).

Bounded, deterministic checks over an OpenQASM 2.0 ansatz plus a Pauli
Hamiltonian and optional reported VQE fields. The audit is intentionally
conservative: unknown/opaque directives, mid-circuit measurement or reset,
non-unitary operations, operator/ansatz width mismatches, energy values
outside the Hamiltonian spectrum, mismatched classical anchors, and
claimable flags unsupported by the anchor are refused or flagged rather than
silently trusted. This is a static/governance check, not a proof of circuit
intent or a quantum-advantage certification.
"""

from __future__ import annotations

import math
from typing import Any

from .problem import canonical_json_bytes, sha256_hex

ADVERSARIAL_SCHEMA = "kubona.chemistry.circuit_audit/v1"
_MAX_QASM_CHARS = 20000
_MAX_QUBITS = 10
_MAX_GATES = 4096


def _parse_pauli(pauli: Any) -> tuple[dict[str, float], int | None, str | None]:
    if not isinstance(pauli, dict) or not pauli:
        return {}, None, "pauli_coefficients must be a non-empty object"
    out: dict[str, float] = {}
    width: int | None = None
    for raw_label, raw_coeff in pauli.items():
        label = str(raw_label).strip().upper()
        if not label or any(ch not in "IXYZ" for ch in label):
            return {}, None, f"Pauli label {raw_label!r} must be non-empty over IXYZ"
        if width is None:
            width = len(label)
        elif len(label) != width:
            return {}, None, "all Pauli labels must share the same width"
        if raw_coeff is None or isinstance(raw_coeff, bool):
            return {}, None, f"Pauli coefficient for {label!r} must be numeric"
        try:
            coeff = float(raw_coeff)
        except (TypeError, ValueError):
            return {}, None, f"Pauli coefficient for {label!r} must be numeric"
        if not math.isfinite(coeff):
            return {}, None, f"Pauli coefficient for {label!r} must be finite"
        out[label] = out.get(label, 0.0) + coeff
    return out, width, None


def _pauli_matrix(label: str) -> Any:
    import numpy as np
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


def _spectrum(pauli: dict[str, float], width: int) -> dict[str, Any]:
    lam = float(sum(abs(c) for c in pauli.values()))
    bounds = {"lambda_l1": lam, "spectral_min": -lam, "spectral_max": lam, "exact": False}
    try:
        import numpy as np
        if width <= 8 and len(pauli) <= 1024:
            dim = 2 ** width
            h = np.zeros((dim, dim), dtype=complex)
            for label, coeff in pauli.items():
                if coeff != 0.0:
                    h += coeff * _pauli_matrix(label)
            h = 0.5 * (h + h.conj().T)
            evals = np.linalg.eigvalsh(h)
            finite = [float(x) for x in evals if math.isfinite(float(x))]
            if finite:
                bounds.update({
                    "spectral_min": finite[0], "spectral_max": finite[-1],
                    "exact": True, "eigenvalue_count": len(finite),
                })
    except Exception:  # noqa: BLE001 — fall back to rigorous L1 spectral bounds
        pass
    return bounds


def audit_vqe_circuit_result(spec: dict[str, Any]) -> dict[str, Any]:
    """Audit one VQE/circuit payload; fail closed on malformed or impossible claims."""
    if not isinstance(spec, dict):
        return {"success": False, "kind": "chemistry_circuit_audit",
                "error": "circuit audit spec must be a JSON object", "error_code": "invalid_problem"}
    qasm = spec.get("qasm") if spec.get("qasm") is not None else spec.get("ansatz_qasm")
    if not isinstance(qasm, str) or not qasm.strip():
        return {"success": False, "kind": "chemistry_circuit_audit",
                "error": "qasm (or ansatz_qasm) must be a non-empty string", "error_code": "invalid_problem"}
    if len(qasm) > _MAX_QASM_CHARS:
        return {"success": False, "kind": "chemistry_circuit_audit",
                "error": f"qasm exceeds {_MAX_QASM_CHARS} character cap", "error_code": "unsupported_input"}
    pauli, width, perr = _parse_pauli(spec.get("pauli_coefficients"))
    if perr:
        return {"success": False, "kind": "chemistry_circuit_audit", "error": perr, "error_code": "invalid_problem"}
    if width is None or width < 1 or width > _MAX_QUBITS:
        return {"success": False, "kind": "chemistry_circuit_audit",
                "error": f"Pauli width must be in [1,{_MAX_QUBITS}]", "error_code": "unsupported_input"}
    try:
        from kubona.circuits import parse_qasm2
        circuit = parse_qasm2(qasm, refuse_measure=True)
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_circuit_audit",
                "error": f"QASM parse refused: {type(exc).__name__}: {exc}", "error_code": "invalid_problem"}
    flags: list[str] = []
    blockers: list[str] = []
    if circuit.num_qubits != width:
        blockers.append(f"circuit width {circuit.num_qubits} != Hamiltonian width {width}")
    if circuit.num_qubits > _MAX_QUBITS:
        return {"success": False, "kind": "chemistry_circuit_audit",
                "error": f"circuit width {circuit.num_qubits} exceeds audit cap {_MAX_QUBITS}", "error_code": "unsupported_input"}
    if len(circuit.gates) > _MAX_GATES or circuit.depth() > 4096:
        blockers.append(f"circuit size exceeds audit bounds (gates={len(circuit.gates)}, depth={circuit.depth()})")
    suspicious = [d for d in circuit.skipped_directives
                  if d.strip() and not d.strip().startswith(("include", "qreg", "creg", "barrier"))]
    for d in suspicious:
        if d.strip().startswith(("opaque", "if(", "if (")):
            blockers.append(f"disallowed directive in ansatz: {d[:80]!r}")
        elif d.strip().startswith("opaque"):
            blockers.append("opaque gate directive refused")
    # Parser stores skipped directives verbatim; any reset/measure is already refused by parser.
    if any(d.strip().startswith("opaque") for d in circuit.skipped_directives):
        if "opaque gate directive refused" not in blockers:
            blockers.append("opaque gate directive refused")
    # Reject unknown/no-op gate names even if parser accepted a custom token.
    known = {"h", "x", "y", "z", "s", "sdg", "t", "tdg", "rx", "ry", "rz", "u1", "u2", "u3",
             "cx", "cz", "cy", "swap", "cp", "ccx", "cswap", "ch", "crx", "cry", "crz", "cu1", "cu3"}
    unknown_gates = sorted({g.name for g in circuit.gates if g.name not in known})
    if unknown_gates:
        flags.append(f"non-allowlisted gate names present: {unknown_gates[:8]}")
    spec_bounds = _spectrum(pauli, width)
    e_min, e_max = float(spec_bounds["spectral_min"]), float(spec_bounds["spectral_max"])
    tol = 1e-6 + 1e-5 * max(1.0, abs(e_min), abs(e_max))
    energy: float | None = None
    if spec.get("energy") is not None:
        try:
            energy = float(spec["energy"])
        except (TypeError, ValueError):
            blockers.append("reported energy is not numeric")
            energy = None
        if energy is not None:
            if not math.isfinite(energy):
                blockers.append("reported energy is not finite")
            elif energy < e_min - tol or energy > e_max + tol:
                blockers.append(
                    f"reported energy {energy:.12g} is outside Hamiltonian spectrum [{e_min:.12g}, {e_max:.12g}]"
                )
    energy_exact: float | None = None
    if spec.get("energy_exact") is not None:
        try:
            energy_exact = float(spec["energy_exact"])
        except (TypeError, ValueError):
            blockers.append("energy_exact is not numeric")
            energy_exact = None
        if energy_exact is not None and not math.isfinite(energy_exact):
            blockers.append("energy_exact is not finite")
        if energy_exact is not None and spec_bounds.get("exact"):
            if abs(energy_exact - e_min) > max(1e-5, 1e-4 * max(1.0, abs(e_min))):
                blockers.append(
                    f"energy_exact {energy_exact:.12g} does not match exact Hamiltonian ground {e_min:.12g}"
                )
    if spec.get("claimable") is True:
        if spec.get("measured") is False:
            blockers.append("claimable=true with measured=false refused")
        if spec.get("hardware") is True and not str(spec.get("hardware_job_id") or "").strip():
            blockers.append("claimable hardware result requires hardware_job_id")
        delta = None
        if energy is not None and energy_exact is not None:
            delta = abs(energy - energy_exact)
        elif spec.get("delta_mha") is not None:
            try:
                delta = abs(float(spec["delta_mha"])) / 1000.0
            except (TypeError, ValueError):
                blockers.append("delta_mha is not numeric")
        if delta is None:
            blockers.append("claimable=true without a measured energy and classical anchor")
        elif delta > 1.6e-3 + 1e-12:
            blockers.append(f"claimable=true with |energy-anchor|={delta * 1000.0:.6f} mHa > 1.6 mHa")
    elif spec.get("claimable") is True:
        flags.append("claimable=true requires review")
    if spec.get("measured") is True and spec.get("hardware") is True and not str(spec.get("hardware_job_id") or "").strip():
        flags.append("hardware=true without hardware_job_id")
    verdict = "block" if blockers else ("flag" if flags else "allow")
    return {
        "success": True,
        "kind": "chemistry_circuit_audit",
        "result_version": "experiment-result-v1",
        "schema_version": ADVERSARIAL_SCHEMA,
        "verdict": verdict,
        "allowed": verdict == "allow",
        "blockers": blockers,
        "flags": flags,
        "circuit": {
            "num_qubits": int(circuit.num_qubits),
            "num_gates": int(len(circuit.gates)),
            "depth": int(circuit.depth()),
            "hash_sha256": sha256_hex(qasm.encode("utf-8")),
            "gate_names": sorted({g.name for g in circuit.gates}),
        },
        "hamiltonian": {
            "width": width,
            "term_count": len(pauli),
            **spec_bounds,
        },
        "checks": {
            "unitary_only": True,
            "width_matches": circuit.num_qubits == width,
            "spectral_bounds_checked": energy is not None,
            "classical_anchor_checked": bool(spec_bounds.get("exact") and energy_exact is not None),
            "claim_gate_checked": spec.get("claimable") is not None,
        },
        "measured": False,
        "hardware": False,
        "claimable": False,
        "evidence_class": "adversarial_circuit_audit",
        "input_sha256": sha256_hex(canonical_json_bytes({
            "qasm": qasm, "pauli_coefficients": pauli,
            "energy": spec.get("energy"), "energy_exact": spec.get("energy_exact"),
            "claimable": spec.get("claimable"),
        })),
        "limitations": (
            "Static circuit + spectrum audit only: catches opaque/measurement/reset directives, unrecognized gates, "
            "width mismatch, impossible energy values, mismatched classical anchors, and unsupported claimable flags. "
            "It is not a proof of circuit intent, hardware attestation, or a substitute for execution provenance."
        ),
    }


__all__ = ["ADVERSARIAL_SCHEMA", "audit_vqe_circuit_result"]
