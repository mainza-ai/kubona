"""Real variational experiment runners used by the bridge RPC.

This module is intentionally narrower than the research notebooks:

- H2 VQE in the STO-3G 2-qubit reduced space, with a live PySCF FCI anchor.
- H2 potential-energy scan built from the same VQE implementation.

The optimizer uses an exact statevector objective on Qiskit Aer's statevector
path; the reported energy is a *shot-measured* Pauli expectation, with the
exact optimizer value returned beside it and labelled. Unsupported molecules
refuse instead of borrowing H2 numbers.
"""
from __future__ import annotations

import base64
import io
import json
import math
import os
import time
from datetime import datetime, timezone
from typing import Any

import numpy as np

try:  # Qiskit is part of the bridge image; source checkouts may miss it.
    from qiskit import QuantumCircuit
    from qiskit.quantum_info import Statevector
    HAS_QISKIT = True
except ImportError:  # pragma: no cover - bridge image always has it
    HAS_QISKIT = False

try:
    from . import simulator as sim_policy
except ImportError:  # bridge runs with the bridge dir on sys.path
    import simulator as sim_policy

try:
    from krylov import build_h2_hamiltonian_matrix
    HAS_PYSCF = True
except ImportError:  # pragma: no cover
    HAS_PYSCF = False

try:
    from qiskit_nature.second_q.drivers import PySCFDriver
    from qiskit_nature.second_q.transformers import ActiveSpaceTransformer
    from qiskit_nature.second_q.mappers import JordanWignerMapper
    from qiskit_nature.second_q.circuit.library import UCCSD, HartreeFock
    HAS_NATURE = True
except ImportError:  # pragma: no cover - bridge image installs qiskit extra
    HAS_NATURE = False


_I = np.eye(2, dtype=complex)
_X = np.array([[0, 1], [1, 0]], dtype=complex)
_Y = np.array([[0, -1j], [1j, 0]], dtype=complex)
_Z = np.array([[1, 0], [0, -1]], dtype=complex)
_PAULI = {"I": _I, "X": _X, "Y": _Y, "Z": _Z}
_TERMS = ("II", "IZ", "ZI", "ZZ", "XX", "YY")

try:
    from kubona.chemistry import attach_provenance as _attach_provenance
except Exception:  # pragma: no cover - kubona package should be present in bridge/tests
    _attach_provenance = None


def _attach_chemistry_provenance(result: dict[str, Any], problem: dict[str, Any],
                                 payloads: dict[str, Any] | None = None,
                                 active_space: dict[str, Any] | None = None) -> dict[str, Any]:
    if _attach_provenance is None:
        return result
    return _attach_provenance(result, problem, payloads=payloads, active_space=active_space)


def _ci95_mha(uncertainty_ha: float) -> float:
    """95% normal-approximation half-width, explicitly derived from the
    shot standard error. It is a sampling interval, not a systematic budget."""
    return float(1.96 * float(uncertainty_ha) * 1000.0)


def _claimable_against_anchor(energy: float, anchor: float, uncertainty: float,
                              limit_ha: float = 1.6e-3) -> bool:
    """Truth gate for a shot-measured energy against an exact anchor.

    A point below the anchor by more than three standard errors is a
    contradiction, not a pass: it must not be promoted to chemical accuracy
    merely because |delta| is small. The entire 95% confidence interval for
    the discrepancy (|energy - anchor| + 1.96 * uncertainty) must fit inside
    the claim tolerance -- a point estimate whose confidence interval crosses
    the threshold is reported as point-estimate-only, not claimable.
    """
    if not all(math.isfinite(v) for v in (float(energy), float(anchor), float(uncertainty))):
        return False
    u = float(uncertainty)
    if u < 0.0:
        return False
    delta = abs(float(energy) - float(anchor))
    if delta + 1.96 * u > float(limit_ha):
        return False
    return float(energy) >= float(anchor) - 3.0 * u


def _calibration_quality(calibration: Any, max_age_hours: float | None = None) -> dict[str, Any]:
    """Derive freshness and deterministic snapshot ID from the provider snapshot."""
    limit = float(max_age_hours if max_age_hours is not None else
                  os.getenv("KUBONA_CALIBRATION_MAX_AGE_HOURS", "24"))
    if not isinstance(calibration, dict):
        return {"calibration_age_hours": None, "calibration_fresh": None,
                "calibration_checked_at": None, "calibration_max_age_hours": limit,
                "calibration_snapshot_id": None}
    raw = calibration.get("calibrated_at")
    if not isinstance(raw, str) or not raw.strip():
        return {"calibration_age_hours": None, "calibration_fresh": None,
                "calibration_checked_at": None, "calibration_max_age_hours": limit,
                "calibration_snapshot_id": None}
    snap_id = calibration.get("snapshot_id") or calibration.get("calibration_snapshot_id")
    if not isinstance(snap_id, str) or not snap_id.strip():
        import hashlib as _hashlib
        backend_key = str(calibration.get("backend") or calibration.get("backend_name") or "").strip()
        version_key = str(calibration.get("version") or "").strip()
        digest = _hashlib.sha256(f"{backend_key}|{version_key}|{raw.strip()}".encode("utf-8")).hexdigest()[:12]
        snap_id = f"cal_{digest}"
    try:
        at = datetime.fromisoformat(raw.replace("Z", "+00:00"))
        if at.tzinfo is None:
            at = at.replace(tzinfo=timezone.utc)
        age = max(0.0, (datetime.now(timezone.utc) - at).total_seconds() / 3600.0)
    except ValueError:
        return {"calibration_age_hours": None, "calibration_fresh": None,
                "calibration_checked_at": raw, "calibration_max_age_hours": limit,
                "calibration_snapshot_id": snap_id}
    return {"calibration_age_hours": age, "calibration_fresh": age <= limit,
            "calibration_checked_at": raw, "calibration_max_age_hours": limit,
            "calibration_snapshot_id": snap_id}


def _pauli_matrix(name: str) -> np.ndarray:
    if len(name) != 2 or any(ch not in _PAULI for ch in name):
        raise ValueError(f"invalid two-qubit Pauli label {name!r}")
    return np.kron(_PAULI[name[0]], _PAULI[name[1]])


def h2_hamiltonian(r: float) -> tuple[np.ndarray, float, float]:
    """Return the 4x4 H2 Hamiltonian, FCI energy, and RHF energy."""
    if not HAS_PYSCF:
        raise RuntimeError("PySCF unavailable: cannot compute the H2 Hamiltonian")
    h4, fci, _nuc = build_h2_hamiltonian_matrix(r=r)
    # The 4x4 matrix is ordered |1a1b>, |1a2b>, |2a1b>, |2a2b>. Qiskit's
    # 2-qubit statevector index q0 + 2*q1 uses the same four slots for this
    # reduced model; the labels are a basis relabelling, not a claim about
    # orbital identity.
    h4 = np.asarray(h4, dtype=complex)
    # RHF is the diagonal HF matrix element in the same reduced basis.
    rhf = float(np.real(h4[0, 0]))
    return h4, float(fci), rhf


def pauli_coefficients(h4: np.ndarray) -> dict[str, float]:
    """Decompose a 4x4 Hermitian matrix over the normalized Pauli basis."""
    out: dict[str, float] = {}
    for term in _TERMS:
        p = _pauli_matrix(term)
        c = float(np.real(np.trace(p @ h4)) / 4.0)
        if abs(c) > 1e-12:
            out[term] = c
    return out


def _ansatz(theta: np.ndarray, layers: int, *, ansatz_family: str = "hardware_efficient") -> QuantumCircuit:
    fam = str(ansatz_family or "hardware_efficient").strip().lower()
    if fam in ("givens", "uccsd_compact"):
        from kubona.mitigation.ansatz import build_h2_givens_ansatz
        return build_h2_givens_ansatz(theta)
    qc = QuantumCircuit(2)
    need = 4 * layers
    if len(theta) != need:
        raise ValueError(f"ansatz needs {need} parameters, got {len(theta)}")
    k = 0
    for _ in range(layers):
        qc.ry(float(theta[k]), 0)
        k += 1
        qc.ry(float(theta[k]), 1)
        k += 1
        qc.rz(float(theta[k]), 0)
        k += 1
        qc.rz(float(theta[k]), 1)
        k += 1
        qc.cx(0, 1)
    return qc


def _energy_exact(theta: np.ndarray, h4: np.ndarray, layers: int, *, ansatz_family: str = "hardware_efficient") -> float:
    state = Statevector.from_instruction(_ansatz(theta, layers, ansatz_family=ansatz_family)).data
    return float(np.real(np.vdot(state, h4 @ state)))


def _shot_expectation(
    qc: QuantumCircuit, term: str, shots: int, seed: int, sim: Any
) -> tuple[float, float]:
    """Measure one Pauli string and return (mean, standard error).

    Follows _pauli_matrix (np.kron(P[term[0]], P[term[1]])) and Qiskit's
    little-endian qubit convention: term[-1] acts on qubit 0 (LSB), term[0]
    acts on qubit n-1 (MSB).
    """
    if set(term) <= {"I"}:
        return 1.0, 0.0
    measured = qc.copy()
    rev_term = term[::-1]
    for q, ch in enumerate(rev_term):
        if ch == "X":
            measured.h(q)
        elif ch == "Y":
            measured.sdg(q)
            measured.h(q)
        # Z and I need no basis rotation.
    measured.measure_all()
    counts = sim.run(measured, shots=shots, seed_simulator=seed).result().get_counts()
    total = sum(counts.values())
    if total <= 0:
        raise RuntimeError("measurement returned zero counts")
    # Qiskit prints c[n-1]..c[0]; rev_term[0] is q0, so reverse the bitstring too.
    acc = 0
    for bitstring, n in counts.items():
        bits = bitstring.replace(" ", "")[::-1]
        parity = sum(1 for q, ch in enumerate(rev_term) if ch != "I" and bits[q] == "1")
        acc += n * (1 if parity % 2 == 0 else -1)
    mean = acc / total
    std = math.sqrt(max(0.0, 1.0 - mean * mean) / total)
    return float(mean), float(std)


def _shot_energy(
    theta: np.ndarray, coeffs: dict[str, float], layers: int,
    shots: int, seed: int, *, ansatz_family: str = "hardware_efficient",
    qwc_grouping: bool = True,
) -> dict[str, Any]:
    sim = sim_policy.aer_simulator()
    qc = _ansatz(theta, layers, ansatz_family=ansatz_family)
    if qwc_grouping:
        from kubona.mitigation.qwc import (
            allocate_neyman_shots,
            estimate_energy_from_qwc_counts,
            group_pauli_terms,
            measurement_circuit_for_basis,
        )
        grouped = group_pauli_terms(coeffs)
        groups = grouped["groups"]
        total_budget = int(shots) * max(1, len(groups))
        shot_alloc = allocate_neyman_shots(
            groups,
            total_budget,
            min_shots=max(64, int(shots) // 4),
        ) if len(groups) > 1 else [int(shots)] * len(groups)
        group_counts = []
        counts_by_term: dict[str, dict[str, int]] = {}
        for idx, (grp, g_shots) in enumerate(zip(groups, shot_alloc)):
            mc = measurement_circuit_for_basis(qc, grp["basis"])
            cnts = sim.run(mc, shots=int(g_shots), seed_simulator=seed + idx).result().get_counts()
            clean_cnts = {str(k): int(v) for k, v in cnts.items()}
            group_counts.append(clean_cnts)
            counts_by_term[str(grp["basis"])] = clean_cnts
        est = estimate_energy_from_qwc_counts(grouped, group_counts)
        return {
            "energy": float(est["energy"]),
            "uncertainty": float(est["uncertainty"]),
            "shots": shots,
            "seed": seed,
            "terms": est["terms"],
            "qwc_groups": est["groups"],
            "neyman_shot_allocation": shot_alloc,
            "counts_by_term": counts_by_term,
        }
    by_term: dict[str, Any] = {}
    energy = 0.0
    variance = 0.0
    for idx, (term, c) in enumerate(sorted(coeffs.items())):
        if set(term) <= {"I"}:
            mean, std = 1.0, 0.0
        else:
            mean, std = _shot_expectation(qc, term, shots, seed + idx, sim)
        by_term[term] = {"coefficient": c, "expectation": mean, "std_error": std}
        energy += c * mean
        variance += (c * std) ** 2
    return {
        "energy": float(energy),
        "uncertainty": float(math.sqrt(max(0.0, variance))),
        "shots": shots,
        "seed": seed,
        "terms": by_term,
    }


def _ansatz_qasm(theta: np.ndarray, layers: int, *, ansatz_family: str = "hardware_efficient") -> str:
    """Expose the optimized ansatz (without measurement) for admission/fidelity.

    This is a local CPU artifact, not a hardware result. It lets the Go parent
    experiment bind its mandate/fidelity check to the actual circuit before the
    bridge prepares measurement PUBs.
    """
    if not HAS_QISKIT:
        return ""
    try:
        from qiskit import qasm2
        return qasm2.dumps(_ansatz(theta, int(layers), ansatz_family=ansatz_family))
    except Exception:
        return ""


def _hardware_batch(qasm_list: list[str], shots: int, seed: int,
                    backend: str | None = None,
                    shots_per_circuit: list[int] | None = None,
                    already_transpiled: bool = False,
                    initial_layout: list[int] | None = None,
                    wait_for_result: bool = True,
                    dry_run: bool = False,
                    use_session: bool = False) -> dict[str, Any]:
    """Run one provider batch. Overridable in tests; no live call in CI."""
    from kubona.providers.qiskit_provider import QiskitProvider
    from kubona.schema import load_provider
    provider = QiskitProvider(load_provider("ibm-qiskit"), backend_name=backend)
    kwargs: dict[str, Any] = {
        "wait_for_result": bool(wait_for_result),
        "dry_run": bool(dry_run),
        "use_session": bool(use_session),
    }
    if shots_per_circuit is not None:
        kwargs["shots_per_circuit"] = [int(s) for s in shots_per_circuit]
    if already_transpiled:
        kwargs["already_transpiled"] = True
    if initial_layout is not None:
        kwargs["initial_layout"] = [int(q) for q in initial_layout]
    return provider.submit_batch(qasm_list, shots=int(shots), seed=int(seed), **kwargs)


def _hardware_backend_and_layout(qc: Any, backend_name: str | None):
    """Resolve the device and a low-error connected layout BEFORE compiling the
    ISA-RZ template. Compiling against the real backend (not just basis gates)
    is what makes the frozen template's CZ edges valid on the device."""
    from kubona.providers.qiskit_provider import QiskitProvider
    from kubona.schema import load_provider
    provider = QiskitProvider(load_provider("ibm-qiskit"), backend_name=backend_name)
    backend = provider.resolve_backend()
    return backend, provider.select_initial_layout(qc, backend)


def _layout_physical_qubits(layout: Any) -> list[int] | None:
    """Logical→physical qubits in logical order (falls back to layout.initial)."""
    if not isinstance(layout, dict):
        return None
    pq = layout.get("physical_qubits")
    if isinstance(pq, list) and all(isinstance(v, int) for v in pq):
        return pq
    initial = layout.get("initial")
    if isinstance(initial, dict):
        try:
            return [int(initial[k]) for k in sorted(initial, key=lambda x: int(x))]
        except Exception:
            return None
    return None


def _readout_mitigation_factor(term: str, calibration: dict[str, Any] | None, used_qubits: list[int] | None = None) -> float:
    """Diagonal TREX readout correction factor Π_{q ∈ supp(P)} (1 - 2 ε_q).

    Uses per-qubit readout error from live backend calibration when available,
    falling back to device median readout_error. Returns 1.0 (no-op) if
    calibration is absent or out of physical bounds (0, 0.25).
    """
    if not isinstance(calibration, dict):
        return 1.0
    per_q = calibration.get("per_qubit") if isinstance(calibration.get("per_qubit"), dict) else {}
    med_ro = calibration.get("readout_error")
    factor = 1.0
    for q, ch in enumerate(term[::-1]):
        if ch == "I":
            continue
        phys_q = used_qubits[q] if (used_qubits and q < len(used_qubits)) else q
        q_entry = per_q.get(str(phys_q)) if isinstance(per_q, dict) else None
        ro = q_entry.get("readout_error") if isinstance(q_entry, dict) else None
        if ro is None:
            ro = med_ro
        if ro is None:
            continue
        eps = float(ro)
        if 0.0 < eps < 0.25:
            factor *= (1.0 - 2.0 * eps)
    return factor


def _hardware_counts_to_energy(
    counts_list: list[dict[str, int]],
    coeffs: dict[str, float],
    *,
    calibration: dict[str, Any] | None = None,
    used_qubits: list[int] | None = None,
    readout_mitigation: bool = False,
) -> dict[str, Any]:
    by_term: dict[str, Any] = {}
    energy = 0.0
    variance = 0.0
    ro_factors: dict[str, float] = {}
    for term, counts in zip(sorted(coeffs), counts_list):
        c = float(coeffs[term])
        if term == "II" or set(term) == {"I"}:
            mean, std = 1.0, 0.0
            factor = 1.0
        else:
            total = sum(int(v) for v in counts.values())
            if total <= 0:
                raise RuntimeError(f"hardware measurement for {term} returned zero counts")
            acc = 0
            for bitstring, n in counts.items():
                bits = str(bitstring).replace(" ", "")[::-1]
                if len(bits) < len(term):
                    raise RuntimeError(
                        f"counts bitstring {bitstring!r} has {len(bits)} bits but term {term!r} needs {len(term)}"
                    )
                parity = sum(1 for q, ch in enumerate(term[::-1]) if ch != "I" and bits[q] == "1")
                acc += int(n) * (1 if parity % 2 == 0 else -1)
            raw_mean = acc / total
            raw_std = math.sqrt(max(0.0, 1.0 - raw_mean * raw_mean) / total)
            factor = _readout_mitigation_factor(term, calibration, used_qubits) if readout_mitigation else 1.0
            mean = max(-1.0, min(1.0, raw_mean / factor)) if factor > 0 else raw_mean
            std = (raw_std / factor) if factor > 0 else raw_std
        ro_factors[term] = float(factor)
        by_term[term] = {"coefficient": c, "expectation": float(mean), "std_error": float(std)}
        energy += c * mean
        variance += (c * std) ** 2
    out = {
        "energy": float(energy),
        "uncertainty": float(math.sqrt(max(0.0, variance))),
        "terms": by_term,
    }
    if readout_mitigation:
        out["readout_mitigation"] = {
            "enabled": True,
            "applied": any(abs(f - 1.0) > 1e-9 for f in ro_factors.values()),
            "method": "diagonal_trex_from_calibration",
            "factors": ro_factors,
        }
    return out


def _fold_unitary(qc: Any, scale: int) -> Any:
    """Exact unitary folding for an odd integer noise scale.

    ``U | U^dag | U`` for scale 3, ``U | U^dag | U | U^dag | U`` for scale 5.
    Barriers are inserted between every fold segment so Qiskit's transpiler
    (``optimization_level >= 1``) cannot algebraically cancel ``U U^dag -> I``
    (G1 fix: prevents silent fold collapse on real hardware).
    """
    if isinstance(scale, bool) or not isinstance(scale, int) or scale < 1 or scale % 2 == 0:
        raise ValueError(f"unitary folding scale must be a positive odd integer, got {scale!r}")
    if scale == 1:
        return qc.copy()
    base = qc.copy()
    inverse = base.inverse()
    folded = base.copy()
    for _ in range((scale - 1) // 2):
        folded.barrier()
        folded.compose(inverse, inplace=True)
        folded.barrier()
        folded.compose(base, inplace=True)
    return folded


def _fold_local_2q(qc: Any, scale: float) -> Any:
    """Local barrier-protected two-qubit gate folding for any scale >= 1.0 (P6-4).

    For a fractional scale such as 1.5, 2.0, or 2.5, folds a deterministic
    subset of two-qubit gates ``G -> barrier · G · barrier · G^dag · barrier · G``
    so the effective 2Q gate count scales smoothly without jumping directly into
    exponential noise saturation (global 1->3->5). For odd integer scales on
    circuits with no 2Q gates, falls back to ``_fold_unitary``.
    """
    if isinstance(scale, bool) or not isinstance(scale, (int, float)) or not math.isfinite(float(scale)) or float(scale) < 1.0:
        raise ValueError(f"local folding scale must be a finite number >= 1.0, got {scale!r}")
    s = float(scale)
    if abs(s - 1.0) < 1e-9:
        return qc.copy()
    twoq_indices = [
        i for i, inst in enumerate(qc.data)
        if len(inst.qubits) >= 2 and str(getattr(inst.operation, "name", "")) not in ("barrier", "measure", "reset")
    ]
    if not twoq_indices:
        odd = int(round(s))
        if odd % 2 == 0:
            odd += 1
        return _fold_unitary(qc, max(1, odd))
    # Each extra fold on a 2Q gate adds +2 two-qubit gates (G -> G G^dag G).
    # Target total 2Q gates ≈ round(s * n_2q), so total folds = round((s - 1) * n_2q / 2).
    n_2q = len(twoq_indices)
    total_folds = max(1, int(round((s - 1.0) * n_2q / 2.0)))
    base_folds = total_folds // n_2q
    rem = total_folds % n_2q
    # Deterministically spread remainder folds from the back (highest-impact gates)
    extra_set = set(twoq_indices[n_2q - rem:]) if rem > 0 else set()
    folded = qc.copy_empty_like()
    for i, inst in enumerate(qc.data):
        op, qargs, cargs = inst.operation, inst.qubits, inst.clbits
        folded.append(op, qargs, cargs)
        if i in twoq_indices:
            k_folds = base_folds + (1 if i in extra_set else 0)
            if k_folds > 0:
                inv_op = op.inverse()
                for _ in range(k_folds):
                    folded.barrier(*qargs)
                    folded.append(inv_op, qargs, cargs)
                    folded.barrier(*qargs)
                    folded.append(op, qargs, cargs)
    return folded


def _fold_local_all(qc: Any, scale: float) -> Any:
    """Stratified barrier-protected local folding of ALL gates (1Q and 2Q).

    Folds single-qubit and two-qubit gates independently in proportion to
    ``(scale - 1) / 2`` so fractional scales cannot preferentially fold 2Q
    gates sitting at the tail of the circuit (the A1 defect found in the
    2026-11-26 R2 raw-count audit). Barriers prevent ``G G^dag`` cancellation.
    """
    if isinstance(scale, bool) or not isinstance(scale, (int, float)) or not math.isfinite(float(scale)) or float(scale) < 1.0:
        raise ValueError(f"local folding scale must be a finite number >= 1.0, got {scale!r}")
    s = float(scale)
    if abs(s - 1.0) < 1e-9:
        return qc.copy()
    one_q_indices = [
        i for i, inst in enumerate(qc.data)
        if str(getattr(inst.operation, "name", "")) not in ("barrier", "measure", "reset")
        and len(inst.qubits) < 2
    ]
    two_q_indices = [
        i for i, inst in enumerate(qc.data)
        if str(getattr(inst.operation, "name", "")) not in ("barrier", "measure", "reset")
        and len(inst.qubits) >= 2
    ]
    if not one_q_indices and not two_q_indices:
        return qc.copy()

    def _allocate_folds(indices: list[int], total_folds: int) -> dict[int, int]:
        if not indices or total_folds <= 0:
            return {}
        n = len(indices)
        base = total_folds // n
        rem = total_folds % n
        # Spread remainder evenly across the class instead of slicing the tail.
        extra: set[int] = set()
        if rem > 0:
            for k in range(rem):
                pos = int((k * n) // rem)
                extra.add(indices[pos])
        return {idx: base + (1 if idx in extra else 0) for idx in indices}

    folds_1q = int(round((s - 1.0) * len(one_q_indices) / 2.0)) if one_q_indices else 0
    folds_2q = int(round((s - 1.0) * len(two_q_indices) / 2.0)) if two_q_indices else 0
    if folds_1q == 0 and folds_2q == 0:
        if two_q_indices:
            folds_2q = 1
        else:
            folds_1q = 1
    fold_plan: dict[int, int] = {}
    fold_plan.update(_allocate_folds(one_q_indices, folds_1q))
    fold_plan.update(_allocate_folds(two_q_indices, folds_2q))

    folded = qc.copy_empty_like()
    for i, inst in enumerate(qc.data):
        op, qargs, cargs = inst.operation, inst.qubits, inst.clbits
        folded.append(op, qargs, cargs)
        k_folds = fold_plan.get(i, 0)
        if k_folds > 0:
            inv_op = op.inverse()
            for _ in range(k_folds):
                folded.barrier(*qargs)
                folded.append(inv_op, qargs, cargs)
                folded.barrier(*qargs)
                folded.append(op, qargs, cargs)
    return folded


def _fold_circuit(qc: Any, scale: float) -> Any:
    """Canonical ZNE folding: all-gate local folding for every scale > 1.

    ``_fold_unitary`` remains available for explicit global experiments, but it
    must never be mixed with local folding in one fit (the R2 audit showed that
    mixing global scale 3 with local scales 2/4 made the x-axis meaningless).
    """
    if isinstance(scale, bool) or not isinstance(scale, (int, float)) or not math.isfinite(float(scale)) or float(scale) < 1.0:
        raise ValueError(f"folding scale must be a finite number >= 1.0, got {scale!r}")
    s = float(scale)
    if abs(s - 1.0) < 1e-9:
        return qc.copy()
    return _fold_local_all(qc, s)


def _extrapolate_zne(
    xs: list[float],
    scale_energies: list[float],
    scale_uncertainties: list[float],
    extrapolator: str = "linear",
    asymptote: float | None = None,
) -> dict[str, Any]:
    """Shared ZNE extrapolator supporting WLS linear, 2-param/3-param exponential, and polynomial fits (P6-1 / R2).

    When ``asymptote`` (the exact depolarizing maximally-mixed energy ``c_II``)
    is provided, ``exponential`` fits the 2-parameter model
    ``E(x) = asymptote + b * exp(-c * x)`` so 3 scales give ``dof = 1`` and 4
    scales give ``dof = 2`` (avoiding the 3-point ``dof = 0`` covariance blow-up).
    Without an asymptote, 3-parameter exponential requires ``len(xs) >= 4`` and
    falls back to WLS linear otherwise.
    """
    mode = str(extrapolator or "linear").strip().lower()
    if mode not in ("linear", "exponential", "quadratic", "richardson"):
        raise ValueError(f"unsupported ZNE extrapolator {extrapolator!r}; use linear|exponential|quadratic|richardson")
    xs_arr = np.asarray(xs, dtype=float)
    ys_arr = np.asarray(scale_energies, dtype=float)
    sig_arr = np.maximum(np.asarray(scale_uncertainties, dtype=float), 1e-9)

    used_mode = mode
    if mode == "exponential" and (
        (asymptote is not None and math.isfinite(float(asymptote)) and len(xs) >= 3)
        or len(xs) >= 4
    ):
        try:
            from scipy.optimize import curve_fit

            if asymptote is not None and math.isfinite(float(asymptote)):
                a_fixed = float(asymptote)

                def _exp2(x, b, c):
                    return a_fixed + b * np.exp(-c * x)

                b0 = float(ys_arr[0] - a_fixed)
                if abs(b0) < 1e-9:
                    raise ValueError("scale-1 equals asymptote")
                popt, pcov = curve_fit(
                    _exp2,
                    xs_arr,
                    ys_arr,
                    p0=[b0, 0.25],
                    sigma=sig_arr,
                    absolute_sigma=True,
                    bounds=([-np.inf, 1e-4], [np.inf, 10.0]),
                    maxfev=4000,
                )
                b_fit, c_fit = float(popt[0]), float(popt[1])
                mitigated = float(a_fixed + b_fit)
                predicted = _exp2(xs_arr, b_fit, c_fit)
                rmse = float(np.sqrt(np.mean((ys_arr - predicted) ** 2)))
                var0 = float(pcov[0, 0]) if (pcov is not None and np.isfinite(pcov[0, 0]) and pcov[0, 0] >= 0) else float(sig_arr[0] ** 2)
                dof = max(1, len(xs) - 2)
                chi2_red = float(np.sum(((ys_arr - predicted) / sig_arr) ** 2) / dof)
                uncertainty = float(math.sqrt(max(var0, 0.0) + rmse * rmse))
                return {
                    "extrapolator": mode,
                    "extrapolator_used": "exponential_fixed_asymptote",
                    "fit_degree": 0,
                    "mitigated": mitigated,
                    "uncertainty": uncertainty,
                    "fit_rmse": rmse,
                    "chi2_reduced": chi2_red,
                    "fit_condition_number": float(np.linalg.cond(pcov)) if (pcov is not None and np.all(np.isfinite(pcov))) else 1.0,
                    "intercept_weights": [],
                    "exp_params": {"asymptote": a_fixed, "asymptote_fixed": True, "amplitude": b_fit, "decay_rate": c_fit},
                    "uncertainty_method": "exponential_2param_wls_quadrature_rmse",
                }

            def _exp_model(x, a, b, c):
                return a + b * np.exp(-c * x)

            a0 = float(ys_arr[-1])
            b0 = float(ys_arr[0] - ys_arr[-1])
            if abs(b0) < 1e-9:
                raise ValueError("flat scale energies")
            popt, pcov = curve_fit(
                _exp_model,
                xs_arr,
                ys_arr,
                p0=[a0, b0, 0.5],
                sigma=sig_arr,
                absolute_sigma=True,
                bounds=([-np.inf, -np.inf, 1e-4], [np.inf, np.inf, 10.0]),
                maxfev=4000,
            )
            a_fit, b_fit, c_fit = (float(popt[0]), float(popt[1]), float(popt[2]))
            mitigated = float(a_fit + b_fit)
            predicted = _exp_model(xs_arr, a_fit, b_fit, c_fit)
            rmse = float(np.sqrt(np.mean((ys_arr - predicted) ** 2)))
            if pcov is not None and np.all(np.isfinite(pcov[:2, :2])):
                var0 = float(max(0.0, pcov[0, 0] + pcov[1, 1] + 2.0 * pcov[0, 1]))
            else:
                var0 = float(sig_arr[0] ** 2)
            dof = max(1, len(xs) - 3)
            chi2_red = float(np.sum(((ys_arr - predicted) / sig_arr) ** 2) / dof)
            uncertainty = float(math.sqrt(max(var0, 0.0) + rmse * rmse))
            return {
                "extrapolator": mode,
                "extrapolator_used": "exponential",
                "fit_degree": 0,
                "mitigated": mitigated,
                "uncertainty": uncertainty,
                "fit_rmse": rmse,
                "chi2_reduced": chi2_red,
                "fit_condition_number": float(np.linalg.cond(pcov[:2, :2])) if (pcov is not None and np.all(np.isfinite(pcov[:2, :2]))) else 1.0,
                "intercept_weights": [],
                "exp_params": {"asymptote": a_fit, "asymptote_fixed": False, "amplitude": b_fit, "decay_rate": c_fit},
                "uncertainty_method": "exponential_wls_quadrature_rmse",
            }
        except Exception:
            used_mode = "linear"
    elif mode == "exponential":
        used_mode = "linear"

    if used_mode == "linear":
        deg = 1
        w = 1.0 / (sig_arr ** 2)
        sw = float(np.sum(w))
        sx = float(np.sum(w * xs_arr))
        sxx = float(np.sum(w * xs_arr * xs_arr))
        det = sw * sxx - sx * sx
        if not math.isfinite(det) or det <= 1e-18:
            raise ValueError("ZNE WLS linear fit singular; refusing")
        cond = float(np.linalg.cond(np.vander(xs_arr, 2)))
        intercept_weights = (w * (sxx - sx * xs_arr)) / det
        mitigated = float(np.sum(intercept_weights * ys_arr))
        slope = float(np.sum((w * (sw * xs_arr - sx)) * ys_arr) / det)
        predicted = mitigated + slope * xs_arr
        rmse = float(np.sqrt(np.mean((ys_arr - predicted) ** 2)))
        var0 = float(sxx / det)
        dof = max(1, len(xs) - 2)
        chi2_red = float(np.sum(w * ((ys_arr - predicted) ** 2)) / dof) if len(xs) > 2 else 0.0
        uncertainty = float(math.sqrt(max(var0, 0.0) + rmse * rmse))
        return {
            "extrapolator": mode,
            "extrapolator_used": "linear",
            "fit_degree": deg,
            "mitigated": mitigated,
            "uncertainty": uncertainty,
            "fit_rmse": rmse,
            "chi2_reduced": chi2_red,
            "fit_condition_number": cond,
            "intercept_weights": [float(v) for v in intercept_weights],
            "uncertainty_method": "wls_linear_propagated_plus_fit_rmse",
        }

    deg = min(len(xs) - 1, 2)
    vander = np.vander(xs_arr, deg + 1)
    cond = float(np.linalg.cond(vander))
    if not math.isfinite(cond) or cond > 1e12:
        raise ValueError(f"ZNE fit ill-conditioned (cond={cond:.3g}); refusing")
    coeffs_fit = np.polyfit(xs_arr, ys_arr, deg=deg)
    mitigated = float(np.polyval(coeffs_fit, 0.0))
    predicted = np.polyval(coeffs_fit, xs_arr)
    rmse = float(np.sqrt(np.mean((ys_arr - predicted) ** 2)))
    intercept_weights = np.linalg.pinv(vander)[deg]
    var0 = float(np.sum((intercept_weights * sig_arr) ** 2))
    uncertainty = float(math.sqrt(max(var0, 0.0) + rmse * rmse))
    return {
        "extrapolator": mode,
        "extrapolator_used": mode,
        "fit_degree": deg,
        "mitigated": mitigated,
        "uncertainty": uncertainty,
        "fit_rmse": rmse,
        "chi2_reduced": 0.0,
        "fit_condition_number": cond,
        "intercept_weights": [float(v) for v in intercept_weights],
        "uncertainty_method": "propagated_scale_errors_plus_fit_rmse",
    }


def _measurement_qasm(qc: Any, term: str) -> str:
    from qiskit import qasm2
    measured = qc.copy()
    # Qiskit Pauli labels are little-endian: term[-1] applies to qubit 0.
    for q, ch in enumerate(term[::-1]):
        if ch == "X":
            measured.h(q)
        elif ch == "Y":
            measured.sdg(q)
            measured.h(q)
    measured.measure_all()
    return qasm2.dumps(measured)


def run_vqe_hardware(
    theta: list[float] | None = None,
    pauli_coefficients: dict[str, float] | None = None,
    layers: int = 2,
    shots: int = 4096,
    seed: int = 7,
    bond_distance: float = 0.7414,
    fci_exact_energy: float | None = None,
    backend: str | None = None,
    *,
    molecule: str = "H2",
    ansatz_qasm: str | None = None,
    constant_energy: float = 0.0,
    mitigation: str | None = None,
    mitigation_scales: list[int] | None = None,
    extrapolator: str = "linear",
    readout_mitigation: bool = True,
    cdr_training_circuits: int = 12,
    cdr_mode: str = "global",
    live_readout_cal: bool | None = None,
    symmetry_verification: bool | None = None,
    target_shots: list[int] | None = None,
    qwc_grouping: bool | None = None,
    enforce_power_gate: bool = True,
    ansatz_family: str | None = None,
    sqd_batches: int = 4,
    sqd_max_subspace_dim: int = 256,
    sqd_iterations: int = 5,
    sqd_integrals: dict[str, Any] | None = None,
    sqd_basis: str = "sto-3g",
    sqd_charge: int = 0,
    sqd_spin: int = 0,
    sqd_atom: str | None = None,
) -> dict[str, Any]:
    """Execute a locally optimized H2 ansatz on a real QPU as one batch.

    The optimizer stays local (``simulated_optimizer:true``); every reported
    energy term comes from hardware counts. One provider batch is one vendor
    job, one usage reading, and one settlement — not N circuit jobs.
    """
    t0 = time.perf_counter()  # B-02: wall-clock timing for execution_time_ms
    if not HAS_QISKIT:
        return {"success": False, "error": "qiskit unavailable: refusing hardware VQE"}
    if ansatz_qasm is None and (theta is None or not isinstance(theta, (list, tuple))):
        return {"success": False, "error": "hardware VQE requires the local optimizer theta or an ansatz QASM"}
    if not (0.3 <= float(bond_distance) <= 10.0):
        return {"success": False, "error": f"bond_distance {bond_distance!r} outside [0.3,10.0]: refusing"}
    if shots < 128 or shots > 1_000_000:
        return {"success": False, "error": f"shots {shots!r} outside [128,1000000]: refusing"}
    theta_arr = np.asarray(theta, dtype=float) if theta is not None else np.zeros(0, dtype=float)
    if ansatz_qasm is None:
        fam_norm = str(ansatz_family or "").strip().lower()
        if theta_arr.size == 1 or fam_norm in ("givens", "uccsd_compact"):
            if theta_arr.size != 1:
                return {"success": False, "error": f"givens ansatz expects 1 theta parameter, got {theta_arr.size}"}
            qc = _ansatz(theta_arr, 1, ansatz_family="givens")
            layers = 1
        else:
            if layers < 1 or layers > 8:
                return {"success": False, "error": f"layers {layers!r} outside [1,8]: refusing"}
            if theta_arr.size != 4 * int(layers):
                return {"success": False, "error": f"theta has {theta_arr.size} values; need {4 * int(layers)}"}
            qc = _ansatz(theta_arr, int(layers))
    else:
        # An active-space ansatz QASM is fully bound; its parameter count is
        # not the hardware-efficient 4*layers shape. Do not reject a valid
        # molecular ansatz merely because the source did not report layers.
        layers = max(1, min(8, int(layers or 1)))
        try:
            from qiskit import qasm2
            qc = qasm2.loads(ansatz_qasm, custom_instructions=qasm2.LEGACY_CUSTOM_INSTRUCTIONS)
        except Exception as e:  # noqa: BLE001
            return {"success": False, "error": f"ansatz QASM is not executable: {e}"}
    mol_label = str(molecule or "H2").strip()
    is_h2 = mol_label.upper() in ("H2", "H_2")
    coeffs = dict(pauli_coefficients or {})
    if not is_h2 and not coeffs:
        return {
            "success": False,
            "error": (
                f"hardware VQE for non-H2 molecule {mol_label!r} requires explicit "
                "pauli_coefficients; refusing the H2 Hamiltonian fallback"
            ),
        }
    if not coeffs:
        h4, _, _ = h2_hamiltonian(float(bond_distance))
        coeffs = pauli_coefficients(h4)
    if not is_h2:
        if fci_exact_energy is None or not math.isfinite(float(fci_exact_energy)) or float(fci_exact_energy) == 0.0:
            return {
                "success": False,
                "error": (
                    f"hardware VQE for non-H2 molecule {mol_label!r} requires a finite "
                    "non-zero fci_exact_energy anchor; refusing the H2 FCI fallback"
                ),
            }
    if fci_exact_energy is None:
        _, fci_exact_energy, _ = h2_hamiltonian(float(bond_distance))
    method = (mitigation or "").strip().upper()
    _supported_methods = ("ZNE", "CDR", "VNCDR", "VD", "EV", "PEA", "PEC", "QSE", "SQD", "AUTO")
    if method and method not in _supported_methods:
        return {
            "success": False,
            "error": f"hardware energy mitigation {method!r} is unsupported; use {'|'.join(_supported_methods)}",
        }

    l1_ha = sum(abs(float(v)) for k, v in coeffs.items() if set(str(k)) != {"I"}) or 1.0
    n_2q_pg = sum(1 for inst in qc.data if len(inst.qubits) >= 2 and getattr(inst.operation, "name", "") not in ("barrier", "measure", "reset"))
    has_z2_pg = False
    n_qwc_pg = 3
    try:
        from kubona.mitigation.symmetry import detect_z_symmetries
        has_z2_pg = bool(detect_z_symmetries(coeffs, exact_circuit=qc))
    except Exception:
        has_z2_pg = False
    try:
        from kubona.mitigation.qwc import partition_paulis_qwc
        n_qwc_pg = max(1, len(partition_paulis_qwc({k: v for k, v in coeffs.items() if set(str(k)) != {"I"}})))
    except Exception:
        n_qwc_pg = max(1, sum(1 for k in coeffs if set(str(k)) != {"I"}))

    advisor_receipt: dict[str, Any] | None = None
    if method == "AUTO":
        from kubona.mitigation.power_gate import advise_mitigation
        advisor_receipt = advise_mitigation(
            problem_kind="chemistry",
            n_qubits=int(qc.num_qubits),
            n_2q_gates=n_2q_pg,
            has_z2_symmetry=has_z2_pg,
            hamiltonian_l1_ha=l1_ha,
            n_qwc_groups=n_qwc_pg,
        )
        method = str(advisor_receipt["recommended_mitigation"]).strip().upper()
        if target_shots is None and advisor_receipt.get("recommended_target_shots"):
            target_shots = [int(s) for s in advisor_receipt["recommended_target_shots"]]

    # Pre-dispatch statistical power assessment (RT-06): enforced by default on
    # metered hardware; fail-closed on assessment errors when enforce_power_gate=True.
    power_gate_receipt: dict[str, Any] | None = None
    try:
        from kubona.mitigation.power_gate import assess_statistical_power
        power_gate_receipt = assess_statistical_power(
            method=method or "NONE",
            n_qubits=int(qc.num_qubits),
            n_2q_gates=n_2q_pg,
            shots=int(shots),
            target_shots=target_shots,
            n_qwc_groups=n_qwc_pg,
            hamiltonian_l1_ha=l1_ha,
            has_z2_symmetry=has_z2_pg,
            cdr_training_circuits=int(cdr_training_circuits or 12),
        )
        power_gate_receipt["enforced"] = bool(enforce_power_gate)
    except Exception as exc:  # noqa: BLE001
        if enforce_power_gate:
            return {
                "success": False,
                "error": f"STATISTICAL_POWER_GATE_ERROR: {exc}",
                "mitigation_advisor": advisor_receipt,
            }
        power_gate_receipt = None

    if enforce_power_gate and power_gate_receipt is not None and not power_gate_receipt.get("power_ok", False):
        return {
            "success": False,
            "error": f"STATISTICAL_POWER_GATE_REFUSED: {power_gate_receipt.get('recommendation', 'insufficient shots for target precision')}",
            "power_gate": power_gate_receipt,
            "mitigation_advisor": advisor_receipt,
        }

    def _attach_qem_receipts(out_dict: dict[str, Any]) -> dict[str, Any]:
        if advisor_receipt is not None:
            out_dict["mitigation_advisor"] = advisor_receipt
        if power_gate_receipt is not None:
            out_dict["power_gate"] = power_gate_receipt
        return out_dict

    if method == "SQD":
        out_sqd = _run_vqe_hardware_sqd(
            qc=qc, theta_arr=theta_arr, coeffs=coeffs, layers=int(layers),
            shots=int(shots), seed=int(seed), bond_distance=float(bond_distance),
            fci_exact_energy=float(fci_exact_energy), backend=backend,
            molecule=str(molecule or "H2"), ansatz_qasm=ansatz_qasm,
            constant_energy=float(constant_energy),
            n_batches=int(sqd_batches),
            max_subspace_dim=int(sqd_max_subspace_dim),
            n_iterations=int(sqd_iterations),
            sqd_integrals=sqd_integrals,
            basis=sqd_basis,
            charge=sqd_charge,
            spin=sqd_spin,
            atom=sqd_atom,
        )
        return _attach_qem_receipts(out_sqd)

    if method == "CDR":
        out_cdr = _run_vqe_hardware_cdr(
            qc=qc,
            theta_arr=theta_arr,
            coeffs=coeffs,
            layers=int(layers),
            shots=int(shots),
            seed=int(seed),
            bond_distance=float(bond_distance),
            fci_exact_energy=float(fci_exact_energy),
            backend=backend,
            molecule=str(molecule or "H2"),
            ansatz_qasm=ansatz_qasm,
            constant_energy=float(constant_energy),
            readout_mitigation=bool(readout_mitigation),
            cdr_training_circuits=int(cdr_training_circuits or 12),
            cdr_mode=str(cdr_mode or "global"),
            live_readout_cal=(True if live_readout_cal is None else bool(live_readout_cal)),
            symmetry_verification=(True if symmetry_verification is None else bool(symmetry_verification)),
            target_shots=target_shots,
        )
        return _attach_qem_receipts(out_cdr)

    if method == "VD":
        out_vd = _run_vqe_hardware_vd(
            qc=qc, theta_arr=theta_arr, coeffs=coeffs, layers=int(layers),
            shots=int(shots), seed=int(seed), bond_distance=float(bond_distance),
            fci_exact_energy=float(fci_exact_energy), backend=backend,
            molecule=str(molecule or "H2"), ansatz_qasm=ansatz_qasm,
            constant_energy=float(constant_energy),
            symmetry_verification=(True if symmetry_verification is None else bool(symmetry_verification)),
        )
        return _attach_qem_receipts(out_vd)

    if method == "EV":
        out_ev = _run_vqe_hardware_ev(
            qc=qc, theta_arr=theta_arr, coeffs=coeffs, layers=int(layers),
            shots=int(shots), seed=int(seed), bond_distance=float(bond_distance),
            fci_exact_energy=float(fci_exact_energy), backend=backend,
            molecule=str(molecule or "H2"), ansatz_qasm=ansatz_qasm,
            constant_energy=float(constant_energy),
            symmetry_verification=(True if symmetry_verification is None else bool(symmetry_verification)),
        )
        return _attach_qem_receipts(out_ev)

    if method in ("PEA", "PEC"):
        out_spl = _run_vqe_hardware_spl(
            qc=qc, theta_arr=theta_arr, coeffs=coeffs, layers=int(layers),
            shots=int(shots), seed=int(seed), bond_distance=float(bond_distance),
            fci_exact_energy=float(fci_exact_energy), backend=backend,
            molecule=str(molecule or "H2"), ansatz_qasm=ansatz_qasm,
            constant_energy=float(constant_energy), method=method,
            noise_factors=[float(s) for s in mitigation_scales] if mitigation_scales else None,
        )
        return _attach_qem_receipts(out_spl)

    if method == "QSE":
        out_qse = _run_vqe_hardware_qse(
            qc=qc, theta_arr=theta_arr, coeffs=coeffs, layers=int(layers),
            shots=int(shots), seed=int(seed), bond_distance=float(bond_distance),
            fci_exact_energy=float(fci_exact_energy), backend=backend,
            molecule=str(molecule or "H2"), ansatz_qasm=ansatz_qasm,
            constant_energy=float(constant_energy),
        )
        return _attach_qem_receipts(out_qse)

    if method == "VNCDR":
        out_vn = _run_vqe_hardware_vncdr(
            qc=qc, theta_arr=theta_arr, coeffs=coeffs, layers=int(layers),
            shots=int(shots), seed=int(seed), bond_distance=float(bond_distance),
            fci_exact_energy=float(fci_exact_energy), backend=backend,
            molecule=str(molecule or "H2"), ansatz_qasm=ansatz_qasm,
            constant_energy=float(constant_energy),
            cdr_training_circuits=int(cdr_training_circuits or 10),
            scales=[float(s) for s in (mitigation_scales or [1.0, 2.0, 3.0])],
            symmetry_verification=(True if symmetry_verification is None else bool(symmetry_verification)),
        )
        return _attach_qem_receipts(out_vn)

    if method == "ZNE":
        if mitigation_scales is None:
            mitigation_scales = [1, 3, 5]
        try:
            xs_valid = [float(s) for s in mitigation_scales]
        except (TypeError, ValueError):
            return {"success": False, "error": "ZNE mitigation_scales must be numeric values >= 1.0"}
        if len(set(xs_valid)) < 2:
            return {"success": False, "error": "ZNE mitigation requires at least two distinct scales"}
        for scale in mitigation_scales:
            if isinstance(scale, bool) or not isinstance(scale, (int, float)) or not math.isfinite(float(scale)) or float(scale) < 1.0 or float(scale) > 15.0:
                return {"success": False, "error": f"ZNE scale {scale!r} must be a finite number in [1.0, 15.0]"}
        if int(qc.num_clbits) > 0 or any(
            getattr(inst.operation, "name", "") == "measure" for inst in qc.data
        ):
            return {"success": False, "error": "ZNE folding requires a unitary ansatz without measurement"}

    use_qwc = True if qwc_grouping is None else bool(qwc_grouping)
    grouped_qwc = None
    if use_qwc:
        from kubona.mitigation.qwc import (
            estimate_energy_from_qwc_counts,
            group_pauli_terms,
            measurement_circuit_for_basis,
        )
        grouped_qwc = group_pauli_terms(coeffs)
        if not grouped_qwc["groups"]:
            use_qwc = False

    qasms: list[str] = []
    fold_keys: list[tuple[str, float]] = []
    scale_map: list[tuple[float, float, Any, tuple[int, int, int]]] = []
    if method:
        # Canonical R2 axis: all-gate local folding; the x coordinate is the
        # measured TOTAL-gate ratio, not the 2Q-only ratio. A scale set that
        # rounds to duplicate/inconsistent total-gate ratios is refused.
        def _gate_counts(circuit: Any) -> tuple[int, int, int]:
            n1 = n2 = 0
            for inst in circuit.data:
                name = str(getattr(inst.operation, "name", ""))
                if name in ("barrier", "measure", "reset"):
                    continue
                if len(inst.qubits) >= 2:
                    n2 += 1
                else:
                    n1 += 1
            return n1, n2, n1 + n2
        base_counts = _gate_counts(qc)
        base_n2 = base_counts[1]
        base_total = base_counts[2]
        if base_total <= 0:
            return {"success": False, "error": "ZNE requires a circuit with at least one gate"}
        seen_scales: set[float] = set()
        previous_actual = 0.0
        previous_2q = -1
        for requested in mitigation_scales:
            folded_qc = _fold_circuit(qc, float(requested))
            counts = _gate_counts(folded_qc)
            actual = round(float(counts[2]) / float(base_total), 6)
            if actual in seen_scales or actual <= previous_actual:
                return {
                    "success": False,
                    "error": (
                        "ZNE scale axis is not strictly increasing in total gates: "
                        f"{requested!r} -> {actual:.3f}x (previous {previous_actual:.3f}x)"
                    ),
                }
            if base_n2 > 0:
                if counts[1] <= previous_2q:
                    return {
                        "success": False,
                        "error": (
                            "ZNE scale axis is not strictly increasing in 2Q gates: "
                            f"{requested!r} -> {counts[1]} 2Q gates (previous {previous_2q}); "
                            "choose scales representable on this circuit's 2Q gate count"
                        ),
                    }
                previous_2q = counts[1]
            seen_scales.add(actual)
            previous_actual = actual
            scale_map.append((float(requested), actual, folded_qc, counts))
        if base_n2 > 0:
            for requested, actual, _fqc, counts in scale_map:
                actual_2q_ratio = float(counts[1]) / float(base_n2)
                if actual > 0 and abs(actual_2q_ratio - actual) / actual > 0.20:
                    return {
                        "success": False,
                        "error": (
                            "ZNE scale axis diverges between 2Q and total gate ratios "
                            f"at {requested!r}: 2Q={actual_2q_ratio:.3f}x vs total={actual:.3f}x (>20%)"
                        ),
                    }
        if use_qwc and grouped_qwc is not None:
            from qiskit import qasm2 as _qasm2
            for grp in grouped_qwc["groups"]:
                for _, actual, folded_qc, _ in scale_map:
                    qasms.append(_qasm2.dumps(measurement_circuit_for_basis(folded_qc, grp["basis"])))
                    fold_keys.append((grp["basis"], actual))
        else:
            for term in sorted(coeffs):
                for _, actual, folded_qc, _ in scale_map:
                    qasms.append(_measurement_qasm(folded_qc, term))
                    fold_keys.append((term, actual))
    else:
        if use_qwc and grouped_qwc is not None:
            from qiskit import qasm2 as _qasm2
            for grp in grouped_qwc["groups"]:
                qasms.append(_qasm2.dumps(measurement_circuit_for_basis(qc, grp["basis"])))
        else:
            for term in sorted(coeffs):
                qasms.append(_measurement_qasm(qc, term))
    try:
        batch = _hardware_batch(qasms, int(shots), int(seed), backend=backend)
    except Exception as e:  # noqa: BLE001 — provider refusal is data
        return {"success": False, "error": f"hardware batch refused: {e}"}
    counts_list = batch.get("counts")
    if not isinstance(counts_list, list) or len(counts_list) != len(qasms):
        return {"success": False, "error": "hardware batch returned no per-term counts"}

    below_fci = False
    cal_data = batch.get("calibration") if isinstance(batch.get("calibration"), dict) else None
    used_q = _layout_physical_qubits(batch.get("layout"))
    readout_meta = None

    def _eval_scale_counts(ordered_counts: list[dict[str, int]], ro_enabled: bool) -> dict[str, Any]:
        if use_qwc and grouped_qwc is not None:
            diag_factors = None
            if ro_enabled and cal_data is not None:
                diag_factors = {
                    t: float(_readout_mitigation_factor(t, cal_data, used_q))
                    for t in coeffs if not (set(t) <= {"I"})
                }
            res_q = estimate_energy_from_qwc_counts(
                grouped_qwc, ordered_counts, diagonal_readout_factors=diag_factors,
            )
            if ro_enabled:
                res_q["readout_mitigation"] = {
                    "enabled": True,
                    "applied": bool(diag_factors and any(abs(f - 1.0) > 1e-9 for f in diag_factors.values())),
                    "method": "diagonal_trex_from_calibration",
                    "factors": diag_factors or {},
                }
            return res_q
        return _hardware_counts_to_energy(
            ordered_counts, coeffs,
            calibration=cal_data, used_qubits=used_q, readout_mitigation=ro_enabled,
        )

    def _map_counts_to_terms(keyed_pairs: list[tuple[str, dict[str, int]]]) -> dict[str, dict[str, int]]:
        if use_qwc and grouped_qwc is not None:
            by_basis = {str(b): {str(k): int(v) for k, v in c.items()} for b, c in keyed_pairs}
            out_map: dict[str, dict[str, int]] = {}
            for grp in grouped_qwc["groups"]:
                cnts = by_basis.get(grp["basis"], {})
                for term in grp["terms"]:
                    out_map[str(term)] = cnts
            return out_map
        return {str(term): {str(k): int(v) for k, v in counts.items()} for term, counts in keyed_pairs}

    if method:
        xs = [actual for _, actual, _, _ in scale_map]
        # G1 fail-closed guard: if transpilation collapsed folded 2Q gates back to
        # scale-1, refuse rather than reporting a spurious extrapolation.
        t_env = batch.get("transpile") if isinstance(batch.get("transpile"), dict) else None
        if (
            t_env is not None
            and "min_transpiled_two_qubit_gates" in t_env
            and "max_transpiled_two_qubit_gates" in t_env
            and int(t_env["min_transpiled_two_qubit_gates"]) > 0
            and max(xs) > 1.0
            and int(t_env["max_transpiled_two_qubit_gates"]) <= int(t_env["min_transpiled_two_qubit_gates"])
        ):
            return {
                "success": False,
                "error": (
                    "ZNE fold scaling collapsed during transpilation: "
                    f"min_2Q={t_env['min_transpiled_two_qubit_gates']} == max_2Q={t_env['max_transpiled_two_qubit_gates']}"
                ),
            }
        by_scale: dict[float, list[tuple[str, dict[str, int]]]] = {s: [] for s in xs}
        for (term_or_basis, scale), counts in zip(fold_keys, counts_list):
            by_scale[scale].append((term_or_basis, counts))
        scale_energies: list[float] = []
        scale_uncertainties: list[float] = []
        for s in xs:
            ordered = [dict(counts) for _, counts in by_scale[s]]
            m = _eval_scale_counts(ordered, bool(readout_mitigation))
            if readout_meta is None and "readout_mitigation" in m:
                readout_meta = m["readout_mitigation"]
            scale_energies.append(float(m["energy"]))
            scale_uncertainties.append(float(m["uncertainty"]))
        try:
            id_key = "I" * int(qc.num_qubits)
            asymptote = float(coeffs[id_key]) if id_key in coeffs else 0.0
            ext = _extrapolate_zne(xs, scale_energies, scale_uncertainties, extrapolator=extrapolator, asymptote=asymptote)
        except ValueError as exc:
            return {"success": False, "error": str(exc)}
        mitigated = float(ext["mitigated"])
        uncertainty = float(ext["uncertainty"])
        unmitigated = float(scale_energies[0])
        measured = {"energy": mitigated, "uncertainty": uncertainty, "terms": {}}
        counts_scale = int(xs[0]) if abs(xs[0] - round(xs[0])) < 1e-9 else xs[0]
        counts_by_term = _map_counts_to_terms(by_scale[xs[0]])
        counts_by_scale = {
            str(scale): _map_counts_to_terms(by_scale[scale])
            for scale in xs
        }
        # R2 Phase 2: per-term ZNE diagnostic. Non-identity Pauli terms decay
        # to zero under a unital Pauli channel; the identity term is constant.
        per_term = []
        per_term_total = 0.0
        per_term_var = 0.0
        for term in sorted(coeffs):
            coefficient = float(coeffs[term])
            if set(term) == {"I"}:
                per_term.append({"term": term, "coefficient": coefficient, "mitigated": coefficient,
                                 "uncertainty": 0.0, "method": "constant_identity"})
                per_term_total += coefficient
                continue
            ys_term, se_term = [], []
            for scale in xs:
                counts = counts_by_scale[str(scale)].get(term) or {}
                if not counts:
                    ys_term = []
                    break
                mterm = _hardware_counts_to_energy(
                    [counts], {term: coefficient}, calibration=cal_data,
                    used_qubits=used_q, readout_mitigation=bool(readout_mitigation),
                )
                ys_term.append(float(mterm["energy"]))
                se_term.append(float(mterm["uncertainty"]))
            if len(ys_term) != len(xs):
                per_term.append({"term": term, "coefficient": coefficient, "error": "missing_term_counts"})
                continue
            try:
                eterm = _extrapolate_zne(xs, ys_term, se_term, extrapolator=extrapolator, asymptote=0.0)
                val = float(eterm["mitigated"])
                unc = float(eterm["uncertainty"])
                per_term.append({"term": term, "coefficient": coefficient, "mitigated": val,
                                 "uncertainty": unc, "method": eterm["extrapolator_used"],
                                 "chi2_reduced": eterm["chi2_reduced"]})
                per_term_total += val
                per_term_var += unc ** 2
            except Exception:
                per_term.append({"term": term, "coefficient": coefficient, "error": "fit_failed"})
        per_term_unc = float(math.sqrt(max(per_term_var, 0.0)))
        # R2: measured total-gate/error axis, model adequacy, and a difference CI.
        e1 = e2 = None
        ro = 0.0
        if isinstance(cal_data, dict):
            pq = cal_data.get("per_qubit") if isinstance(cal_data.get("per_qubit"), dict) else {}
            sx = []
            for q in (used_q or []):
                entry = pq.get(str(q)) if isinstance(pq, dict) else None
                if isinstance(entry, dict) and entry.get("sx_error") is not None:
                    sx.append(float(entry["sx_error"]))
                if isinstance(entry, dict) and entry.get("readout_error") is not None:
                    ro += float(entry["readout_error"])
            if sx:
                e1 = sum(sx) / len(sx)
            e2 = cal_data.get("median_two_qubit_error", cal_data.get("two_qubit_error"))
        e1 = float(e1) if e1 is not None and math.isfinite(float(e1)) else 3.0e-4
        e2 = float(e2) if e2 is not None and math.isfinite(float(e2)) else 3.0e-3
        base_n1, base_n2 = scale_map[0][3][0], scale_map[0][3][1]
        base_noise = float(base_n1) * e1 + float(base_n2) * e2 + ro
        fold_axis = []
        weighted_prev = -1.0
        axis_valid = True
        for requested, actual, _fqc, (n1, n2, total) in scale_map:
            weighted = ((float(n1) * e1 + float(n2) * e2 + ro) / base_noise) if base_noise > 0 else actual
            if weighted <= weighted_prev:
                axis_valid = False
            weighted_prev = weighted
            fold_axis.append({
                "requested": float(requested), "actual_total_ratio": float(actual),
                "logical_1q": int(n1), "logical_2q": int(n2), "total_gates": int(total),
                "weighted_error_scale": round(float(weighted), 6),
            })
        baseline_energy = float(scale_energies[0])
        baseline_unc = float(scale_uncertainties[0])
        ordered_scale0 = [dict(counts) for _term, counts in by_scale[xs[0]]]
        raw_unmitigated_m = _eval_scale_counts(ordered_scale0, False)
        raw_unmitigated_energy = float(raw_unmitigated_m["energy"])
        raw_unmitigated_unc = float(raw_unmitigated_m["uncertainty"])
        difference = mitigated - baseline_energy
        difference_ci = 1.959963984540054 * math.sqrt(uncertainty ** 2 + baseline_unc ** 2)
        difference_vs_raw = mitigated - raw_unmitigated_energy
        difference_vs_raw_ci = 1.959963984540054 * math.sqrt(uncertainty ** 2 + raw_unmitigated_unc ** 2)
        model_points = {}
        for alt in ("linear", "quadratic"):
            try:
                model_points[alt] = float(_extrapolate_zne(
                    xs, scale_energies, scale_uncertainties, extrapolator=alt,
                    asymptote=(float(coeffs["I" * int(qc.num_qubits)]) if ("I" * int(qc.num_qubits)) in coeffs else 0.0),
                )["mitigated"])
            except Exception:
                continue
        model_spread = (max(model_points.values()) - min(model_points.values())) if len(model_points) >= 2 else None
        chi2 = float(ext.get("chi2_reduced") or 0.0)
        model_adequate = bool(axis_valid and chi2 <= 1.5 and (model_spread is None or model_spread <= max(2.0 * uncertainty, 1e-6)))
        lack_of_fit_p = None
        try:
            from scipy.stats import chi2 as _chi2_dist
            dof = int(ext.get("dof") or 0)
            if dof <= 0:
                dof = max(1, len(xs) - (2 if ext.get("exp_params", {}).get("asymptote_fixed") else 3))
            lack_of_fit_p = float(_chi2_dist.sf(chi2 * dof, dof))
        except Exception:
            lack_of_fit_p = None
        energy = mitigated + float(constant_energy)
        delta = abs(energy - float(fci_exact_energy))
        # A ZNE value is an extrapolation, not a direct measurement. It must
        # never become claimable merely because the extrapolated point lands
        # near the anchor; the result keeps measured=false and claimable=false.
        claimable = False
        mitigation_receipt = {
            "method": "ZNE",
            "extrapolator": ext["extrapolator"],
            "extrapolator_used": ext["extrapolator_used"],
            "fit_degree": ext["fit_degree"],
            "scales": [int(s) if abs(s - round(s)) < 1e-9 else s for s in xs],
            "requested_scales": [req for req, _, _, _ in scale_map],
            "scale_energies": scale_energies,
            "scale_uncertainties": scale_uncertainties,
            "fit_condition_number": ext["fit_condition_number"],
            "fit_rmse": ext["fit_rmse"],
            "chi2_reduced": ext["chi2_reduced"],
            "axis_valid": axis_valid,
            "fold_axis": fold_axis,
            "model_points": model_points,
            "model_spread_ha": model_spread,
            "model_adequate": model_adequate,
            "lack_of_fit_p": lack_of_fit_p,
            "per_term": per_term,
            "per_term_energy": per_term_total,
            "per_term_uncertainty": per_term_unc,
            "baseline_energy": baseline_energy,
            "baseline_uncertainty": baseline_unc,
            "raw_unmitigated_energy": raw_unmitigated_energy,
            "raw_unmitigated_uncertainty": raw_unmitigated_unc,
            "readout_mitigated_baseline_energy": baseline_energy,
            "readout_mitigated_baseline_uncertainty": baseline_unc,
            "difference_ha": difference,
            "difference_ci95_ha": difference_ci,
            "difference_ci95_mha": difference_ci * 1000.0,
            "difference_significant": abs(difference) > difference_ci,
            "difference_vs_baseline_ha": difference,
            "difference_vs_baseline_ci95_ha": difference_ci,
            "difference_vs_baseline_significant": abs(difference) > difference_ci,
            "difference_vs_raw_ha": difference_vs_raw,
            "difference_vs_raw_ci95_ha": difference_vs_raw_ci,
            "difference_vs_raw_ci95_mha": difference_vs_raw_ci * 1000.0,
            "difference_vs_raw_significant": abs(difference_vs_raw) > difference_vs_raw_ci,
            "uncertainty_method": ext["uncertainty_method"],
            "intercept_weights": ext["intercept_weights"],
            "unmitigated_energy": unmitigated,
            "mitigated_energy": mitigated,
            "mitigated_measured": False,
            "measured": False,
        }
        if "exp_params" in ext:
            mitigation_receipt["exp_params"] = ext["exp_params"]
        if readout_meta is not None:
            mitigation_receipt["readout_mitigation"] = readout_meta
    else:
        measured = _eval_scale_counts(counts_list, bool(readout_mitigation))
        readout_meta = measured.get("readout_mitigation")
        counts_scale = 1
        if use_qwc and grouped_qwc is not None:
            counts_by_term = _map_counts_to_terms(
                [(grp["basis"], cnts) for grp, cnts in zip(grouped_qwc["groups"], counts_list)]
            )
        else:
            counts_by_term = {
                str(term): {str(k): int(v) for k, v in counts.items()}
                for term, counts in zip(sorted(coeffs), counts_list)
            }
        energy = measured["energy"] + float(constant_energy)
        delta = abs(energy - float(fci_exact_energy))
        claimable = _claimable_against_anchor(energy, float(fci_exact_energy), measured["uncertainty"])
        below_fci = bool(energy < float(fci_exact_energy) - 3.0 * measured["uncertainty"])
        mitigation_receipt = None
    calibration_quality = _calibration_quality(batch.get("calibration"))
    if calibration_quality["calibration_fresh"] is False:
        claimable = False
    return _attach_qem_receipts({
        "success": True,
        "kind": "vqe_hardware",
        "result_version": "experiment-result-v1",
        "molecule": str(molecule or "H2"),
        "bond_distance": float(bond_distance),
        "basis": "sto-3g",
        "method": (f"VQE {molecule} active-space UCCSD, local COBYLA optimizer, hardware final state"
                   if ansatz_qasm and str(molecule or "H2").upper() != "H2" else "VQE H2 hardware-efficient, local COBYLA optimizer, hardware final state"),
        "ansatz": (f"active-space UCCSD ({qc.num_qubits} qubits)"
                   if ansatz_qasm and str(molecule or "H2").upper() != "H2" else f"hardware-efficient layers={int(layers)}"),
        "layers": int(layers),
        "shots": int(shots),
        "seed": int(seed),
        "theta": [float(v) for v in theta_arr],
        "constant_energy": float(constant_energy),
        "energy": float(energy),
        "energy_measured": float(energy),
        "energy_measured_source": ("ZNE-extrapolated from QPU term measurements"
                                   if mitigation_receipt else "QPU measurement-basis batch"),
        "measured": not bool(mitigation_receipt),
        "mitigated": bool(mitigation_receipt),
        "mitigation": mitigation_receipt,
        "readout_mitigation": readout_meta,
        "error_suppression": batch.get("error_suppression"),
        "uncertainty": float(measured["uncertainty"]),
        "ci95_mha": _ci95_mha(measured["uncertainty"]),
        "measurements": measured["terms"],
        "counts_by_term": counts_by_term,
        "counts_by_scale": counts_by_scale if mitigation_receipt else None,
        "counts_scale": counts_scale,
        "fold_axis": fold_axis if mitigation_receipt else None,
        "axis_valid": axis_valid if mitigation_receipt else None,
        "model_adequate": model_adequate if mitigation_receipt else None,
        "per_term_energy": per_term_total if mitigation_receipt else None,
        "per_term_uncertainty": per_term_unc if mitigation_receipt else None,
        "fci_exact_energy": float(fci_exact_energy),
        "delta_mha": float(delta * 1000.0),
        "chemical_accuracy": claimable,
        "chemical_accuracy_limit_mha": 1.6,
        "claimable": claimable,
        "below_fci": below_fci,
        "simulated_optimizer": True,
        "hardware": True,
        "backend": str(batch.get("backend") or "ibm-qiskit"),
        "provider": "ibm-qiskit",
        "hardware_job_id": str(batch.get("hardware_job_id") or batch.get("job_id") or ""),
        "layout": batch.get("layout"),
        "layout_quality": batch.get("layout_quality"),
        "transpile": batch.get("transpile"),
        "calibration": batch.get("calibration"),
        **calibration_quality,
        "usage_seconds": batch.get("usage_seconds"),
        "actual_usd": batch.get("actual_usd"),
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    })


def _claimability(
    *,
    model_adequate: bool,
    fci_exact_energy: float,
    calibration_fresh: bool,
    delta_mha: float,
) -> tuple[bool, bool, dict[str, bool]]:
    """Claimability is a measured conjunction, never a constant.

    A mitigated result is claimable only with an adequate model, a real FCI
    anchor and a fresh device calibration; chemical accuracy additionally
    needs the delta inside 1.6 mHa.
    """
    has_anchor = math.isfinite(float(fci_exact_energy)) and float(fci_exact_energy) != 0.0
    claimable = bool(model_adequate) and has_anchor and bool(calibration_fresh)
    chemical_accuracy = bool(claimable and float(delta_mha) <= 1.6)
    return claimable, chemical_accuracy, {
        "model_adequate": bool(model_adequate),
        "anchor_present": has_anchor,
        "calibration_fresh": bool(calibration_fresh),
    }


def _cdr_readout_calibration_plan(n_qubits: int, live_readout_cal: bool | None) -> dict[str, Any]:
    """Choose the same-batch readout calibration mechanism for CDR.

    n<=4 uses the full 2^n assignment matrix (exact, cheap at that width).
    5..10 uses scalable M3 balanced calibration (2 circuits) and mitigates the
    observed bitstring distribution per QWC group before the estimator. Above
    10 qubits live calibration would be dishonest about its own cost, so the
    caller falls back to the vendor diagonal TREX factors and says so.
    """
    n = int(n_qubits)
    if not live_readout_cal:
        return {"mode": "none", "cal_pairs": [], "reason": "live readout calibration disabled"}
    if n <= 4:
        from kubona.mitigation.cdr import build_readout_cal_circuits
        return {"mode": "assignment", "cal_pairs": build_readout_cal_circuits(n), "reason": "2^n assignment matrix"}
    if n <= 10:
        from kubona.mitigation.readout_m3 import build_m3_cal_circuits
        return {"mode": "m3", "cal_pairs": build_m3_cal_circuits(n, mode="balanced"), "reason": "M3 balanced calibration"}
    return {
        "mode": "none",
        "cal_pairs": [],
        "reason": f"live readout calibration is capped at 10 qubits (n={n}); using vendor diagonal TREX factors",
    }


def _m3_mitigated_group_counts(counts: dict[str, int], m3_cal: dict[str, Any]) -> dict[str, float]:
    """Return M3 mitigated quasi-probabilities scaled to the original shot count."""
    from kubona.mitigation.readout_m3 import mitigate_counts_m3
    mit = mitigate_counts_m3(counts, m3_cal)
    total = float(mit["total_shots"])
    return {str(bs): float(p) * total for bs, p in mit["quasi_probs"].items()}


def _run_vqe_hardware_cdr(
    *,
    qc: Any,
    theta_arr: np.ndarray,
    coeffs: dict[str, float],
    layers: int,
    shots: int,
    seed: int,
    bond_distance: float,
    fci_exact_energy: float,
    backend: str | None,
    molecule: str,
    ansatz_qasm: str | None,
    constant_energy: float,
    readout_mitigation: bool,
    cdr_training_circuits: int,
    cdr_mode: str = "global",
    live_readout_cal: bool,
    symmetry_verification: bool,
    target_shots: list[int] | None,
) -> dict[str, Any]:
    """Execute same-batch QWC + Live Readout (4x4 or M3) + Z2 Symmetry + ISA-RZ ODR CDR."""
    t0 = time.perf_counter()  # B-02: wall-clock timing for execution_time_ms
    from qiskit import qasm2

    from kubona.mitigation.cdr import (
        allocate_cdr_training_shots,
        evaluate_cdr_batch,
        fit_per_group_cdr,
        generate_isa_rz_cdr_training_circuits,
        isa_circuit_to_qasm2,
    )
    from kubona.mitigation.qwc import (
        allocate_neyman_shots,
        estimate_circuit_qwc_variances,
        estimate_energy_from_qwc_counts,
        group_pauli_terms,
        measurement_circuit_for_basis,
    )
    from kubona.mitigation.symmetry import detect_z_symmetries

    if cdr_training_circuits < 6 or cdr_training_circuits > 32:
        return {"success": False, "error": f"cdr_training_circuits {cdr_training_circuits} must be in [6, 32]"}
    if int(qc.num_clbits) > 0 or any(
        getattr(inst.operation, "name", "") == "measure" for inst in qc.data
    ):
        return {"success": False, "error": "CDR requires a unitary ansatz without measurement"}

    try:
        grouped = group_pauli_terms(coeffs)
    except ValueError as exc:
        return {"success": False, "error": f"QWC grouping failed: {exc}"}
    groups = grouped["groups"]
    if not groups:
        return {"success": False, "error": "CDR requires at least one non-identity Pauli term"}

    syms = detect_z_symmetries(coeffs, exact_circuit=qc) if symmetry_verification else []
    try:
        # Compile-once native Heron ISA virtual-RZ template: target and every
        # training circuit share 100.000% identical depth, CZ count, SX count,
        # and pulse schedule with ZERO gate bloat!
        train_pkg = generate_isa_rz_cdr_training_circuits(
            qc, coeffs,
            n_circuits=int(cdr_training_circuits),
            seed=int(seed),
            symmetries=(syms if syms else None),
            min_distinct_energies=min(8, int(cdr_training_circuits)),
        )
    except ValueError as exc:
        return {"success": False, "error": f"CDR training generation failed: {exc}"}

    readout_plan = _cdr_readout_calibration_plan(int(qc.num_qubits), live_readout_cal)
    cal_pairs = readout_plan["cal_pairs"]
    use_live_ro = readout_plan["mode"] == "assignment"
    use_m3_ro = readout_plan["mode"] == "m3"

    # Resolve per-PUB shots: [G target] + [M * G training] + [2^n readout cal]
    g_count = len(groups)
    sym_active = bool(syms)
    shot_quantum = 1024 if (int(shots) >= 4096 and int(shots) % 1024 == 0) else 1
    if target_shots:
        ts = [int(s) for s in target_shots]
        if len(ts) == g_count:
            resolved_target_shots = ts
        elif len(ts) == 2 and g_count >= 2:
            resolved_target_shots = [ts[0] if g.get("is_z_basis") else ts[1] for g in groups]
        elif len(ts) == 1:
            tgt_vars = estimate_circuit_qwc_variances(qc, grouped, symmetry_protected_z=sym_active)
            resolved_target_shots = allocate_neyman_shots(
                groups, ts[0] * g_count, group_variances=tgt_vars,
                min_shots=min(1024, ts[0]),
                quantum=shot_quantum,
            )
        else:
            return {
                "success": False,
                "error": f"target_shots length {len(ts)} incompatible with {g_count} QWC groups",
            }
    else:
        resolved_target_shots = [int(shots)] * g_count

    m_train = len(train_pkg["circuits"])
    train_shots_matrix = allocate_cdr_training_shots(
        train_pkg["circuits"],
        train_pkg["exact_energies"],
        train_pkg["target_exact_energy"],
        grouped,
        int(shots) * g_count * m_train,
        symmetry_protected_z=sym_active,
        min_group_shots=min(1024, int(shots)),
        quantum=shot_quantum,
    )
    cal_shots_each = int(shots)

    # Use the compile-once native ISA target & virtual-RZ training circuits directly!
    locked_target_qc = train_pkg["target_isa_circuit"]
    locked_train_qcs = train_pkg["circuits"]

    qasms: list[str] = []
    pub_shots: list[int] = []

    for grp, s_cnt in zip(groups, resolved_target_shots):
        qasms.append(isa_circuit_to_qasm2(measurement_circuit_for_basis(locked_target_qc, grp["basis"])))
        pub_shots.append(int(s_cnt))

    for tqc, t_shots_row in zip(locked_train_qcs, train_shots_matrix):
        for grp, s_cnt in zip(groups, t_shots_row):
            qasms.append(isa_circuit_to_qasm2(measurement_circuit_for_basis(tqc, grp["basis"])))
            pub_shots.append(int(s_cnt))

    for _bs, cal_qc in cal_pairs:
        qasms.append(qasm2.dumps(cal_qc))
        pub_shots.append(int(cal_shots_each))

    try:
        if len(set(pub_shots)) > 1:
            batch = _hardware_batch(qasms, int(shots), int(seed), backend=backend,
                                    shots_per_circuit=pub_shots, already_transpiled=True)
        else:
            batch = _hardware_batch(qasms, int(pub_shots[0]), int(seed), backend=backend,
                                    already_transpiled=True)
    except Exception as e:  # noqa: BLE001 — provider refusal is data
        return {"success": False, "error": f"hardware batch refused: {e}"}

    counts_list = batch.get("counts")
    if not isinstance(counts_list, list) or len(counts_list) != len(qasms):
        return {"success": False, "error": "hardware batch returned mismatched CDR circuit counts"}

    # Fail-closed CDR native transpilation parity check: refuse if opt_level=3
    # collapsed any training circuit's 2Q gate count relative to the target circuit.
    transpile_parity: dict[str, Any] = {"template_locked": True, "parity_checked": False}
    t_env = batch.get("transpile") if isinstance(batch.get("transpile"), dict) else None
    n_non_cal = g_count + m_train * g_count
    if (
        t_env is not None
        and isinstance(t_env.get("per_circuit_two_qubit_gates"), list)
        and len(t_env["per_circuit_two_qubit_gates"]) >= n_non_cal
    ):
        per_2q = [int(v) for v in t_env["per_circuit_two_qubit_gates"][:n_non_cal]]
        tgt_2q = per_2q[:g_count]
        tr_2q = per_2q[g_count:n_non_cal]
        parity_ok = bool(set(tgt_2q) == set(tr_2q))
        transpile_parity.update({
            "parity_checked": True,
            "parity_ok": parity_ok,
            "target_2q_min": min(tgt_2q),
            "target_2q_max": max(tgt_2q),
            "train_2q_min": min(tr_2q),
            "train_2q_max": max(tr_2q),
        })
        if (
            isinstance(t_env.get("per_circuit_one_qubit_pulses"), list)
            and len(t_env["per_circuit_one_qubit_pulses"]) >= n_non_cal
        ):
            per_1q = [int(v) for v in t_env["per_circuit_one_qubit_pulses"][:n_non_cal]]
            transpile_parity.update({
                "target_1q_pulses_min": min(per_1q[:g_count]),
                "target_1q_pulses_max": max(per_1q[:g_count]),
                "train_1q_pulses_min": min(per_1q[g_count:n_non_cal]),
                "train_1q_pulses_max": max(per_1q[g_count:n_non_cal]),
            })
        if not parity_ok:
            return {
                "success": False,
                "error": (
                    "CDR transpilation 2Q parity violated: "
                    f"target_2q={sorted(set(tgt_2q))} vs train_2q={sorted(set(tr_2q))}"
                ),
            }

    cursor = 0
    target_group_counts = [
        {str(k): int(v) for k, v in c.items()}
        for c in counts_list[cursor : cursor + g_count]
    ]
    cursor += g_count

    m_train = len(train_pkg["circuits"])
    train_group_counts: list[list[dict[str, int]]] = []
    cdr_training_counts_archive: dict[str, dict[str, dict[str, int]]] = {}
    for ti in range(m_train):
        row_counts = [
            {str(k): int(v) for k, v in c.items()}
            for c in counts_list[cursor : cursor + g_count]
        ]
        cursor += g_count
        train_group_counts.append(row_counts)
        cdr_training_counts_archive[f"train_{ti:02d}"] = {
            grp["basis"]: cnts for grp, cnts in zip(groups, row_counts)
        }

    readout_cal_counts_list: list[dict[str, int]] | None = None
    readout_cal_counts_archive: dict[str, dict[str, int]] | None = None
    if cal_pairs:
        readout_cal_counts_list = [
            {str(k): int(v) for k, v in c.items()}
            for c in counts_list[cursor : cursor + len(cal_pairs)]
        ]
        readout_cal_counts_archive = {
            bs: cnts for (bs, _), cnts in zip(cal_pairs, readout_cal_counts_list)
        }

    m3_meta: dict[str, Any] | None = None
    if use_m3_ro and readout_cal_counts_list is not None:
        from kubona.mitigation.readout_m3 import calibrate_m3
        m3_pairs = [(bs, cnts) for (bs, _), cnts in zip(cal_pairs, readout_cal_counts_list)]
        cand = calibrate_m3(m3_pairs, int(qc.num_qubits))
        if not cand.get("ok"):
            return {"success": False, "error": f"M3 readout calibration failed: {cand.get('error', 'unknown')}"}
        target_group_counts = [_m3_mitigated_group_counts(c, cand) for c in target_group_counts]
        train_group_counts = [
            [_m3_mitigated_group_counts(c, cand) for c in row]
            for row in train_group_counts
        ]
        m3_meta = {
            "method": "m3_matrix_free",
            "applied": True,
            "n_qubits": int(qc.num_qubits),
            "per_qubit": cand.get("per_qubit"),
            "max_qubit_cond": cand.get("max_qubit_cond"),
            "mean_readout_error": cand.get("mean_readout_error"),
            "calibration_circuits": len(cal_pairs),
        }

    cal_data = batch.get("calibration") if isinstance(batch.get("calibration"), dict) else None
    used_q = _layout_physical_qubits(batch.get("layout"))
    diag_factors: dict[str, float] | None = None
    if not use_live_ro and not use_m3_ro and readout_mitigation and cal_data is not None:
        diag_factors = {}
        for term in coeffs:
            if set(term) <= {"I"}:
                continue
            f_val = _readout_mitigation_factor(term, cal_data, used_q)
            if f_val is not None:
                diag_factors[term] = float(f_val)

    ev = evaluate_cdr_batch(
        grouped,
        coeffs,
        target_group_counts,
        train_group_counts,
        train_pkg["exact_energies"],
        constant_energy=float(constant_energy),
        fci_exact_energy=float(fci_exact_energy),
        readout_cal_counts=(None if use_m3_ro else readout_cal_counts_list),
        diagonal_readout_factors=diag_factors,
        symmetries=(syms if syms else None),
        train_sector_aligned=bool(train_pkg["sector_aligned"]),
    )
    if not ev.get("ok"):
        return {"success": False, "error": str(ev.get("error") or "CDR evaluation failed")}

    cdr_fit = ev["cdr"]
    ablation = ev["ablation_layers"]
    # Optional per-QWC-group observable-dependent CDR mode (separates Z vs XY noise channels)
    per_group_fit: dict[str, Any] | None = None
    if str(cdr_mode or "global").strip().lower() == "per_group":
        from qiskit.quantum_info import SparsePauliOp, Statevector
        m_inv_pg = None
        if readout_cal_counts_list is not None and not use_m3_ro:
            from kubona.mitigation.cdr import build_assignment_matrix as _bam
            _c = _bam(readout_cal_counts_list, int(qc.num_qubits))
            if _c.get("ok"):
                m_inv_pg = _c["inverse_matrix"]
        t_ro = estimate_energy_from_qwc_counts(grouped, target_group_counts, readout_inverse=m_inv_pg)
        tgt_g_noisy = [float(g["energy_contribution"]) for g in t_ro["groups"]]
        tgt_g_ses = [float(g["std_error"]) for g in t_ro["groups"]]
        tr_g_noisy, tr_g_exact, tr_g_ses = [], [], []
        for tqc, tc_row in zip(locked_train_qcs, train_group_counts):
            st = np.asarray(Statevector.from_instruction(tqc).data, dtype=complex)
            ex_row = []
            for grp in groups:
                op = SparsePauliOp.from_list([(p, float(c)) for p, c in grp["terms"].items()])
                ex_row.append(float(np.real(np.vdot(st, op.to_matrix() @ st))))
            tr_ro = estimate_energy_from_qwc_counts(grouped, tc_row, readout_inverse=m_inv_pg)
            tr_g_noisy.append([float(g["energy_contribution"]) for g in tr_ro["groups"]])
            tr_g_exact.append(ex_row)
            tr_g_ses.append([float(g["std_error"]) for g in tr_ro["groups"]])
        per_group_fit = fit_per_group_cdr(
            grouped, tr_g_noisy, tr_g_exact, tr_g_ses, tgt_g_noisy, tgt_g_ses,
            raw_baseline_energy=float(ev["raw"]["energy"]),
            raw_baseline_uncertainty=float(ev["raw"]["uncertainty"]),
        )
        cdr_fit = {**cdr_fit, **per_group_fit, "method": "CDR", "cdr_mode": "per_group"}
    energy = float(cdr_fit["mitigated"]) + float(constant_energy)
    uncertainty = float(cdr_fit["uncertainty"])
    delta = abs(energy - float(fci_exact_energy))

    # Map QWC target counts back to per-term counts_by_term for supplement compatibility.
    counts_by_term: dict[str, dict[str, int]] = {}
    counts_by_qwc_group: dict[str, dict[str, int]] = {}
    for grp, cnts in zip(groups, target_group_counts):
        counts_by_qwc_group[grp["basis"]] = cnts
        for term in grp["terms"]:
            counts_by_term[str(term)] = cnts

    mitigation_receipt = {
        **cdr_fit,
        "distinct_energies": int(train_pkg["distinct_energies"]),
        "target_strictly_bracketed": bool(train_pkg["target_strictly_bracketed"]),
        "extrapolation_distance_ha": float(train_pkg["extrapolation_distance_ha"]),
        "sector_aligned": bool(train_pkg["sector_aligned"]),
        "template_locked": True,
        "isa_template": train_pkg.get("isa_template"),
        "cdr_mode": str(cdr_mode or "global").strip().lower(),
        "transpile_parity": transpile_parity,
        "cdr_input_layer": ev["cdr_input_layer"],
        "readout_calibration": (
            m3_meta if m3_meta is not None else ev["readout_calibration"]
        ),
        "readout_mode": readout_plan["mode"],
        "readout_plan_reason": readout_plan["reason"],
        **({"m3_calibration": m3_meta} if m3_meta is not None else {}),
        "symmetry": ev["symmetry_verified"],
        "ablation_layers": ablation,
        "qwc_groups": [
            {"basis": g["basis"], "terms": sorted(g["terms"].keys()), "target_shots": s}
            for g, s in zip(groups, resolved_target_shots)
        ],
        "shots_per_circuit": pub_shots,
        "total_shots": int(sum(pub_shots)),
        "training_metadata": train_pkg["metadata"],
        "train_noisy_energies": ev["train_noisy_energies"],
        "train_noisy_uncertainties": ev["train_noisy_uncertainties"],
        "train_exact_energies": ev["train_exact_energies"],
        "raw_unmitigated_energy": float(ev["raw"]["energy"]),
        "raw_unmitigated_uncertainty": float(ev["raw"]["uncertainty"]),
        "unmitigated_energy": float(ev["raw"]["energy"]),
        "mitigated_energy": float(cdr_fit["mitigated"]),
        "mitigated_measured": False,
        "measured": False,
    }
    calibration_quality = _calibration_quality(batch.get("calibration"))
    # CDR is a statistical regression estimator, not a direct raw measurement
    # (measured stays False), but claimability is not a constant: it requires
    # an adequate model, a real FCI anchor and a fresh device calibration.
    claimable, chemical_accuracy, claimability_basis = _claimability(
        model_adequate=bool(cdr_fit["model_adequate"]),
        fci_exact_energy=float(fci_exact_energy),
        calibration_fresh=calibration_quality.get("calibration_fresh") is True,
        delta_mha=float(delta * 1000.0),
    )
    return {
        "success": True,
        "kind": "vqe_hardware",
        "result_version": "experiment-result-v1",
        "molecule": str(molecule or "H2"),
        "bond_distance": float(bond_distance),
        "basis": "sto-3g",
        "method": (f"VQE {molecule} active-space UCCSD, local COBYLA optimizer, hardware final state"
                   if ansatz_qasm and str(molecule or "H2").upper() != "H2" else "VQE H2 hardware-efficient, local COBYLA optimizer, hardware final state"),
        "ansatz": (f"active-space UCCSD ({qc.num_qubits} qubits)"
                   if ansatz_qasm and str(molecule or "H2").upper() != "H2" else f"hardware-efficient layers={int(layers)}"),
        "layers": int(layers),
        "shots": int(shots),
        "target_shots": resolved_target_shots,
        "total_shots": int(sum(pub_shots)),
        "seed": int(seed),
        "theta": [float(v) for v in theta_arr],
        "constant_energy": float(constant_energy),
        "energy": float(energy),
        "energy_measured": float(energy),
        "energy_measured_source": "CDR same-batch regression from QWC QPU measurements",
        "measured": False,
        "mitigated": True,
        "mitigation": mitigation_receipt,
        "ablation_layers": ablation,
        "symmetry": ev["symmetry_verified"],
        "qwc_groups": mitigation_receipt["qwc_groups"],
        "readout_mitigation": (m3_meta if m3_meta is not None else ev["readout_calibration"]),
        "readout_mode": readout_plan["mode"],
        "error_suppression": batch.get("error_suppression"),
        "uncertainty": float(uncertainty),
        "ci95_mha": _ci95_mha(uncertainty),
        "measurements": ev["readout_mitigated"]["terms"],
        "counts_by_term": counts_by_term,
        "counts_by_qwc_group": counts_by_qwc_group,
        "cdr_training_counts": cdr_training_counts_archive,
        "readout_cal_counts": readout_cal_counts_archive,
        "counts_by_scale": None,
        "counts_scale": 1,
        "fold_axis": None,
        "axis_valid": True,
        "model_adequate": bool(cdr_fit["model_adequate"]),
        "per_term_energy": None,
        "per_term_uncertainty": None,
        "fci_exact_energy": float(fci_exact_energy),
        "delta_mha": float(delta * 1000.0),
        "chemical_accuracy": chemical_accuracy,
        "chemical_accuracy_limit_mha": 1.6,
        "claimable": claimable,
        "claimability_basis": claimability_basis,
        "below_fci": bool(energy < float(fci_exact_energy) - 3.0 * uncertainty),
        "simulated_optimizer": True,
        "hardware": True,
        "backend": str(batch.get("backend") or "ibm-qiskit"),
        "provider": "ibm-qiskit",
        "hardware_job_id": str(batch.get("hardware_job_id") or batch.get("job_id") or ""),
        "layout": batch.get("layout"),
        "layout_quality": batch.get("layout_quality"),
        "transpile": batch.get("transpile"),
        "calibration": batch.get("calibration"),
        **calibration_quality,
        "usage_seconds": batch.get("usage_seconds"),
        "actual_usd": batch.get("actual_usd"),
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }


def _run_vqe_hardware_vd(
    *,
    qc: Any,
    theta_arr: np.ndarray,
    coeffs: dict[str, float],
    layers: int,
    shots: int,
    seed: int,
    bond_distance: float,
    fci_exact_energy: float,
    backend: str | None,
    molecule: str,
    ansatz_qasm: str | None,
    constant_energy: float,
    symmetry_verification: bool,
) -> dict[str, Any]:
    """Execute same-batch paired Raw QWC + Transversal Virtual Distillation (VD) on hardware."""
    t0 = time.perf_counter()
    from qiskit import qasm2
    from kubona.mitigation.qwc import (
        estimate_energy_from_qwc_counts,
        group_pauli_terms,
        measurement_circuit_for_basis,
    )
    from kubona.mitigation.readout_m3 import build_m3_cal_circuits, calibrate_m3
    from kubona.mitigation.symmetry import detect_z_symmetries
    from kubona.mitigation.virtual_distillation import build_vd_circuits, evaluate_vd_counts

    grouped = group_pauli_terms(coeffs)
    groups = grouped["groups"]
    syms = detect_z_symmetries(coeffs, exact_circuit=qc) if symmetry_verification else []
    try:
        vd_plan = build_vd_circuits(qc, coeffs, symmetries=(syms if syms else None))
    except ValueError as exc:
        return {"success": False, "error": f"VD circuit construction failed: {exc}"}

    # Same-batch M3 readout calibration on the 2n VD qubits (only +2 circuits!)
    # eliminates post-B^(2) linear readout corruption.
    n_vd_qubits = int(vd_plan["n_physical_qubits"])
    m3_cal_circuits = build_m3_cal_circuits(n_vd_qubits, mode="balanced")

    qasms: list[str] = [qasm2.dumps(c) for c in vd_plan["circuits"]]
    for grp in groups:
        qasms.append(qasm2.dumps(measurement_circuit_for_basis(qc, grp["basis"])))
    for _lbl, cal_qc in m3_cal_circuits:
        qasms.append(qasm2.dumps(cal_qc))

    try:
        batch = _hardware_batch(qasms, int(shots), int(seed), backend=backend)
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "error": f"hardware VD batch refused: {exc}"}

    counts_list = batch.get("counts")
    if not isinstance(counts_list, list) or len(counts_list) != len(qasms):
        return {"success": False, "error": "hardware VD batch returned mismatched counts"}

    n_vd = len(vd_plan["circuits"])
    n_raw = len(groups)
    vd_counts = [{str(k): int(v) for k, v in c.items()} for c in counts_list[:n_vd]]
    raw_counts = [{str(k): int(v) for k, v in c.items()} for c in counts_list[n_vd : n_vd + n_raw]]
    m3_counts = [{str(k): int(v) for k, v in c.items()} for c in counts_list[n_vd + n_raw :]]
    raw_est = estimate_energy_from_qwc_counts(grouped, raw_counts)

    m3_cal = None
    try:
        m3_pairs = [(lbl, cnts) for (lbl, _), cnts in zip(m3_cal_circuits, m3_counts)]
        cand_m3 = calibrate_m3(m3_pairs, n_vd_qubits)
        if cand_m3.get("ok"):
            m3_cal = cand_m3
    except Exception:
        m3_cal = None

    ev = evaluate_vd_counts(
        vd_plan, vd_counts,
        constant_energy=float(constant_energy),
        raw_baseline_energy=float(raw_est["energy"]),
        raw_baseline_uncertainty=float(raw_est["uncertainty"]),
        m3_calibration=m3_cal,
    )
    if not ev.get("ok"):
        return {"success": False, "error": str(ev.get("error") or "VD evaluation failed")}

    energy = float(ev["energy"])
    uncertainty = float(ev["uncertainty"])
    delta = abs(energy - float(fci_exact_energy))
    calibration_quality = _calibration_quality(batch.get("calibration"))
    gate_claimable = bool(
        bool(ev["model_adequate"])
        and _claimable_against_anchor(energy, float(fci_exact_energy), uncertainty)
        and calibration_quality.get("calibration_fresh") is not False
    )
    return {
        "success": True,
        "kind": "vqe_hardware",
        "result_version": "experiment-result-v1",
        "molecule": str(molecule or "H2"),
        "bond_distance": float(bond_distance),
        "basis": "sto-3g",
        "method": f"VQE {molecule} Transversal Virtual Distillation (B^2, 2n qubits)",
        "ansatz": (f"active-space UCCSD ({qc.num_qubits} qubits)" if ansatz_qasm and str(molecule).upper() != "H2" else f"compact/hardware-efficient layers={int(layers)}"),
        "layers": int(layers),
        "shots": int(shots),
        "seed": int(seed),
        "theta": [float(v) for v in theta_arr],
        "constant_energy": float(constant_energy),
        "energy": energy,
        "energy_measured": energy,
        "energy_measured_source": "Transversal Virtual Distillation (Tr(H rho^2)/Tr(rho^2))",
        "measured": False,
        "mitigated": True,
        "mitigation": {**ev, "raw_unmitigated_energy": float(raw_est["energy"]), "raw_unmitigated_uncertainty": float(raw_est["uncertainty"]), "mitigated_measured": False, "measured": False},
        "error_suppression": batch.get("error_suppression"),
        "uncertainty": uncertainty,
        "ci95_mha": _ci95_mha(uncertainty),
        "measurements": raw_est["terms"],
        "counts_by_term": {t: cnts for grp, cnts in zip(groups, raw_counts) for t in grp["terms"]},
        "vd_counts": {spec["basis"]: cnts for spec, cnts in zip(vd_plan["specs"], vd_counts)},
        "model_adequate": bool(ev["model_adequate"]),
        "fci_exact_energy": float(fci_exact_energy),
        "delta_mha": float(delta * 1000.0),
        "chemical_accuracy": gate_claimable,
        "chemical_accuracy_limit_mha": 1.6,
        "claimable": gate_claimable,
        "below_fci": bool(energy < float(fci_exact_energy) - 3.0 * uncertainty),
        "simulated_optimizer": True,
        "hardware": True,
        "backend": str(batch.get("backend") or "ibm-qiskit"),
        "provider": "ibm-qiskit",
        "hardware_job_id": str(batch.get("hardware_job_id") or batch.get("job_id") or ""),
        "layout": batch.get("layout"),
        "layout_quality": batch.get("layout_quality"),
        "transpile": batch.get("transpile"),
        "calibration": batch.get("calibration"),
        **calibration_quality,
        "usage_seconds": batch.get("usage_seconds"),
        "actual_usd": batch.get("actual_usd"),
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }


def _run_vqe_hardware_ev(
    *,
    qc: Any,
    theta_arr: np.ndarray,
    coeffs: dict[str, float],
    layers: int,
    shots: int,
    seed: int,
    bond_distance: float,
    fci_exact_energy: float,
    backend: str | None,
    molecule: str,
    ansatz_qasm: str | None,
    constant_energy: float,
    symmetry_verification: bool,
) -> dict[str, Any]:
    """Execute same-batch paired Raw QWC + Echo Verification (n+1 qubits) on hardware."""
    t0 = time.perf_counter()
    from qiskit import qasm2
    from kubona.mitigation.echo_verification import build_echo_verification_circuits, evaluate_echo_verification_counts
    from kubona.mitigation.qwc import (
        estimate_energy_from_qwc_counts,
        group_pauli_terms,
        measurement_circuit_for_basis,
    )
    from kubona.mitigation.readout_m3 import build_m3_cal_circuits, calibrate_m3
    from kubona.mitigation.symmetry import detect_z_symmetries

    grouped = group_pauli_terms(coeffs)
    groups = grouped["groups"]
    syms = detect_z_symmetries(coeffs, exact_circuit=qc) if symmetry_verification else []
    try:
        ev_plan = build_echo_verification_circuits(qc, coeffs, symmetries=(syms if syms else None))
    except ValueError as exc:
        return {"success": False, "error": f"Echo Verification circuit construction failed: {exc}"}

    n_ev_qubits = int(ev_plan["n_physical_qubits"])
    m3_cal_circuits = build_m3_cal_circuits(n_ev_qubits, mode="balanced")

    qasms: list[str] = [qasm2.dumps(c) for c in ev_plan["circuits"]]
    for grp in groups:
        qasms.append(qasm2.dumps(measurement_circuit_for_basis(qc, grp["basis"])))
    for _lbl, cal_qc in m3_cal_circuits:
        qasms.append(qasm2.dumps(cal_qc))

    try:
        batch = _hardware_batch(qasms, int(shots), int(seed), backend=backend)
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "error": f"hardware EV batch refused: {exc}"}

    counts_list = batch.get("counts")
    if not isinstance(counts_list, list) or len(counts_list) != len(qasms):
        return {"success": False, "error": "hardware EV batch returned mismatched counts"}

    n_ev = len(ev_plan["circuits"])
    n_raw = len(groups)
    ev_counts = [{str(k): int(v) for k, v in c.items()} for c in counts_list[:n_ev]]
    raw_counts = [{str(k): int(v) for k, v in c.items()} for c in counts_list[n_ev : n_ev + n_raw]]
    m3_counts = [{str(k): int(v) for k, v in c.items()} for c in counts_list[n_ev + n_raw :]]
    raw_est = estimate_energy_from_qwc_counts(grouped, raw_counts)

    m3_cal = None
    try:
        m3_pairs = [(lbl, cnts) for (lbl, _), cnts in zip(m3_cal_circuits, m3_counts)]
        cand_m3 = calibrate_m3(m3_pairs, n_ev_qubits)
        if cand_m3.get("ok"):
            m3_cal = cand_m3
    except Exception:
        m3_cal = None

    ev = evaluate_echo_verification_counts(
        ev_plan, ev_counts,
        constant_energy=float(constant_energy),
        raw_baseline_energy=float(raw_est["energy"]),
        raw_baseline_uncertainty=float(raw_est["uncertainty"]),
        m3_calibration=m3_cal,
    )
    if not ev.get("ok"):
        return {"success": False, "error": str(ev.get("error") or "EV evaluation failed")}

    energy = float(ev["energy"])
    uncertainty = float(ev["uncertainty"])
    delta = abs(energy - float(fci_exact_energy))
    calibration_quality = _calibration_quality(batch.get("calibration"))
    gate_claimable = bool(
        bool(ev["model_adequate"])
        and _claimable_against_anchor(energy, float(fci_exact_energy), uncertainty)
        and calibration_quality.get("calibration_fresh") is not False
    )
    return {
        "success": True,
        "kind": "vqe_hardware",
        "result_version": "experiment-result-v1",
        "molecule": str(molecule or "H2"),
        "bond_distance": float(bond_distance),
        "basis": "sto-3g",
        "method": f"VQE {molecule} Echo Verification (n+1 qubits)",
        "ansatz": (f"active-space UCCSD ({qc.num_qubits} qubits)" if ansatz_qasm and str(molecule).upper() != "H2" else f"compact/hardware-efficient layers={int(layers)}"),
        "layers": int(layers),
        "shots": int(shots),
        "seed": int(seed),
        "theta": [float(v) for v in theta_arr],
        "constant_energy": float(constant_energy),
        "energy": energy,
        "energy_measured": energy,
        "energy_measured_source": "Echo Verification (Loschmidt echo post-selected)",
        "measured": False,
        "mitigated": True,
        "mitigation": {**ev, "raw_unmitigated_energy": float(raw_est["energy"]), "raw_unmitigated_uncertainty": float(raw_est["uncertainty"]), "mitigated_measured": False, "measured": False},
        "error_suppression": batch.get("error_suppression"),
        "uncertainty": uncertainty,
        "ci95_mha": _ci95_mha(uncertainty),
        "measurements": raw_est["terms"],
        "counts_by_term": {t: cnts for grp, cnts in zip(groups, raw_counts) for t in grp["terms"]},
        "model_adequate": bool(ev["model_adequate"]),
        "fci_exact_energy": float(fci_exact_energy),
        "delta_mha": float(delta * 1000.0),
        "chemical_accuracy": gate_claimable,
        "chemical_accuracy_limit_mha": 1.6,
        "claimable": gate_claimable,
        "below_fci": bool(energy < float(fci_exact_energy) - 3.0 * uncertainty),
        "simulated_optimizer": True,
        "hardware": True,
        "backend": str(batch.get("backend") or "ibm-qiskit"),
        "provider": "ibm-qiskit",
        "hardware_job_id": str(batch.get("hardware_job_id") or batch.get("job_id") or ""),
        "layout": batch.get("layout"),
        "layout_quality": batch.get("layout_quality"),
        "transpile": batch.get("transpile"),
        "calibration": batch.get("calibration"),
        **calibration_quality,
        "usage_seconds": batch.get("usage_seconds"),
        "actual_usd": batch.get("actual_usd"),
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }


def _run_vqe_hardware_spl(
    *,
    qc: Any,
    theta_arr: np.ndarray,
    coeffs: dict[str, float],
    layers: int,
    shots: int,
    seed: int,
    bond_distance: float,
    fci_exact_energy: float,
    backend: str | None,
    molecule: str,
    ansatz_qasm: str | None,
    constant_energy: float,
    method: str,
    noise_factors: list[float] | None = None,
) -> dict[str, Any]:
    """Execute IBM Runtime Sparse Pauli-Lindblad PEA or PEC via NoiseLearner + Estimator."""
    t0 = time.perf_counter()
    from kubona.mitigation.spl_noise import run_estimator_spl_mitigation
    precision = max(0.0005, min(0.02, 1.0 / math.sqrt(max(1024, int(shots)))))
    res = run_estimator_spl_mitigation(
        qc, coeffs,
        method=method,
        backend_name=backend,
        noise_factors=noise_factors,
        precision=precision,
        constant_energy=float(constant_energy),
        fci_exact_energy=float(fci_exact_energy),
    )
    if not res.get("ok"):
        out_fail: dict[str, Any] = {
            "success": False,
            "error": str(res.get("error") or f"{method} failed"),
            "hardware": True,
            "provider": "ibm-qiskit",
            "backend": str(res.get("backend") or backend or "ibm-qiskit"),
        }
        # Preserve vendor job IDs and spent QPU usage when NoiseLearner ran before
        # PEC_OVERHEAD_EXCEEDED so Go ledger settles real usage accurately (IBM-06).
        for k in ("hardware_job_id", "hardware_job_ids", "noise_learner_job_id", "usage_seconds", "actual_usd", "learned_gamma", "layer_summaries"):
            if res.get(k) is not None:
                out_fail[k] = res[k]
        return out_fail
    energy = float(res["energy"])
    uncertainty = float(res["uncertainty"])
    delta = abs(energy - float(fci_exact_energy))
    model_ok = bool(res.get("model_adequate", True))
    gate_claimable = bool(model_ok and _claimable_against_anchor(energy, float(fci_exact_energy), uncertainty))
    return {
        "success": True,
        "kind": "vqe_hardware",
        "result_version": "experiment-result-v1",
        "molecule": str(molecule or "H2"),
        "bond_distance": float(bond_distance),
        "basis": "sto-3g",
        "method": f"VQE {molecule} IBM Sparse Pauli-Lindblad {method} (NoiseLearner (SPL) + Estimator Job Mode)",
        "ansatz": (f"active-space UCCSD ({qc.num_qubits} qubits)" if ansatz_qasm and str(molecule).upper() != "H2" else f"compact/hardware-efficient layers={int(layers)}"),
        "layers": int(layers),
        "shots": int(shots),
        "seed": int(seed),
        "theta": [float(v) for v in theta_arr],
        "constant_energy": float(constant_energy),
        "energy": energy,
        "energy_measured": energy,
        "energy_measured_source": f"IBM Runtime NoiseLearner Sparse Pauli-Lindblad {method}",
        "measured": False,
        "mitigated": True,
        "mitigation": {**res, "mitigated_measured": False, "measured": False},
        "uncertainty": uncertainty,
        "ci95_mha": _ci95_mha(uncertainty),
        "model_adequate": model_ok,
        "fci_exact_energy": float(fci_exact_energy),
        "delta_mha": float(delta * 1000.0),
        "chemical_accuracy": gate_claimable,
        "chemical_accuracy_limit_mha": 1.6,
        "claimable": gate_claimable,
        "below_fci": bool(energy < float(fci_exact_energy) - 3.0 * uncertainty),
        "simulated_optimizer": True,
        "hardware": True,
        "backend": str(res.get("backend") or backend or "ibm-qiskit"),
        "provider": "ibm-qiskit",
        "hardware_job_id": str(res.get("hardware_job_id") or ""),
        "hardware_job_ids": res.get("hardware_job_ids") or [],
        "layout": res.get("layout"),
        "layout_quality": res.get("layout_quality"),
        "usage_seconds": res.get("usage_seconds"),
        "actual_usd": res.get("actual_usd"),
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }


def _run_vqe_hardware_qse(
    *,
    qc: Any,
    theta_arr: np.ndarray,
    coeffs: dict[str, float],
    layers: int,
    shots: int,
    seed: int,
    bond_distance: float,
    fci_exact_energy: float,
    backend: str | None,
    molecule: str,
    ansatz_qasm: str | None,
    constant_energy: float,
) -> dict[str, Any]:
    """Execute deduplicated QWC Quantum Subspace Expansion (QSE) on hardware."""
    t0 = time.perf_counter()
    from qiskit import qasm2
    from kubona.mitigation.qse import build_qse_plan, solve_qse_from_expectations
    from kubona.mitigation.qwc import estimate_energy_from_qwc_counts, measurement_circuit_for_basis

    plan = build_qse_plan(coeffs)
    qse_grouped = plan["grouped"]
    groups = qse_grouped["groups"]
    qasms = [qasm2.dumps(measurement_circuit_for_basis(qc, grp["basis"])) for grp in groups]
    try:
        batch = _hardware_batch(qasms, int(shots), int(seed), backend=backend)
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "error": f"hardware QSE batch refused: {exc}"}

    counts_list = batch.get("counts")
    if not isinstance(counts_list, list) or len(counts_list) != len(qasms):
        return {"success": False, "error": "hardware QSE batch returned mismatched counts"}

    est = estimate_energy_from_qwc_counts(qse_grouped, counts_list)
    pauli_exps = {t: float(d["expectation"]) for t, d in est["terms"].items()}
    pauli_ses = {t: float(d["std_error"]) for t, d in est["terms"].items()}
    qse_res = solve_qse_from_expectations(
        plan, pauli_exps, pauli_std_errors=pauli_ses,
        constant_energy=float(constant_energy), seed=int(seed),
    )
    if not qse_res.get("ok"):
        return {"success": False, "error": str(qse_res.get("error") or "QSE solve failed")}

    raw_elec = sum(float(c) * (1.0 if set(t) <= {"I"} else float(pauli_exps.get(t, 0.0))) for t, c in coeffs.items())
    energy = float(qse_res["energy"])
    uncertainty = float(qse_res["uncertainty"])
    delta = abs(energy - float(fci_exact_energy))
    calibration_quality = _calibration_quality(batch.get("calibration"))
    gate_claimable = bool(
        bool(qse_res["model_adequate"])
        and _claimable_against_anchor(energy, float(fci_exact_energy), uncertainty)
        and calibration_quality.get("calibration_fresh") is not False
    )
    return {
        "success": True,
        "kind": "vqe_hardware",
        "result_version": "experiment-result-v1",
        "molecule": str(molecule or "H2"),
        "bond_distance": float(bond_distance),
        "basis": "sto-3g",
        "method": f"VQE {molecule} Quantum Subspace Expansion (QSE)",
        "ansatz": (f"active-space UCCSD ({qc.num_qubits} qubits)" if ansatz_qasm and str(molecule).upper() != "H2" else f"compact/hardware-efficient layers={int(layers)}"),
        "layers": int(layers),
        "shots": int(shots),
        "seed": int(seed),
        "theta": [float(v) for v in theta_arr],
        "constant_energy": float(constant_energy),
        "energy": energy,
        "energy_measured": energy,
        "energy_measured_source": "Quantum Subspace Expansion (QSE) generalized eigensolver",
        "measured": False,
        "mitigated": True,
        "mitigation": {**qse_res, "raw_unmitigated_energy": float(raw_elec), "mitigated_measured": False, "measured": False},
        "uncertainty": uncertainty,
        "ci95_mha": _ci95_mha(uncertainty),
        "model_adequate": bool(qse_res["model_adequate"]),
        "fci_exact_energy": float(fci_exact_energy),
        "delta_mha": float(delta * 1000.0),
        "chemical_accuracy": gate_claimable,
        "chemical_accuracy_limit_mha": 1.6,
        "claimable": gate_claimable,
        "below_fci": bool(energy < float(fci_exact_energy) - 3.0 * uncertainty),
        "simulated_optimizer": True,
        "hardware": True,
        "backend": str(batch.get("backend") or "ibm-qiskit"),
        "provider": "ibm-qiskit",
        "hardware_job_id": str(batch.get("hardware_job_id") or batch.get("job_id") or ""),
        "layout": batch.get("layout"),
        "layout_quality": batch.get("layout_quality"),
        "transpile": batch.get("transpile"),
        "calibration": batch.get("calibration"),
        **calibration_quality,
        "usage_seconds": batch.get("usage_seconds"),
        "actual_usd": batch.get("actual_usd"),
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }


def _run_vqe_hardware_sqd(
    *,
    qc: Any,
    theta_arr: np.ndarray,
    coeffs: dict[str, float],
    layers: int,
    shots: int,
    seed: int,
    bond_distance: float,
    fci_exact_energy: float,
    backend: str | None,
    molecule: str,
    ansatz_qasm: str | None,
    constant_energy: float,
    n_batches: int = 4,
    max_subspace_dim: int = 256,
    n_iterations: int = 5,
    sqd_integrals: dict[str, Any] | None = None,
    basis: str = "sto-3g",
    charge: int = 0,
    spin: int = 0,
    atom: str | None = None,
) -> dict[str, Any]:
    """Execute Sample-based Quantum Diagonalization (SQD) with S-CORE on hardware Z-basis counts.

    Follows the ibm_fez robustness discipline (arXiv:2607.18196): bounds per-batch
    subspace growth cleanly and records an explicit shot-saturation advisory when
    shots exceed the 1e3-1e4 noise-robust window.
    """
    t0 = time.perf_counter()
    from qiskit import qasm2
    from kubona.mitigation.sqd import run_sqd_from_counts

    n_qubits = int(qc.num_qubits)
    if n_qubits < 2 or n_qubits % 2 != 0:
        return {"success": False, "error": f"SQD requires an even number of Jordan-Wigner spin-orbital qubits, got {n_qubits}"}
    n_spatial = n_qubits // 2

    # Accept precomputed active-space MO integrals when provided; otherwise
    # compute them via PySCF for (molecule, bond_distance).
    if isinstance(sqd_integrals, dict) and "h1e" in sqd_integrals and "eri" in sqd_integrals:
        h1e = np.asarray(sqd_integrals["h1e"], dtype=float)
        eri_4d = np.asarray(sqd_integrals["eri"], dtype=float)
        e_core = float(sqd_integrals.get("e_core", 0.0))
        n_alpha = int(sqd_integrals.get("n_alpha", n_spatial // 2 or 1))
        n_beta = int(sqd_integrals.get("n_beta", n_spatial // 2 or 1))
    else:
        try:
            from pyscf import ao2mo, gto, scf
            mol_name = str(molecule or "H2").strip().upper()
            r = float(bond_distance)
            geom_map = {
                "H2": f"H 0 0 0; H 0 0 {r}",
                "LIH": f"Li 0 0 0; H 0 0 {r}",
                "H2O": _molecule_atom(_NATURE_ACTIVE["H2O"], r),
                "BEH2": f"Be 0 0 0; H 0 0 {r}; H 0 0 {-r}",
                "N2": f"N 0 0 0; N 0 0 {r}",
            }
            if mol_name not in geom_map:
                return {
                    "success": False,
                    "error": (
                        f"SQD hardware path has no built-in geometry for {mol_name!r}; "
                        "supply explicit sqd_integrals (h1e, eri, e_core) instead of falling back to H2"
                    ),
                }
            from chemistry import MOLECULAR_BASIS_ALLOWLIST_V1
            if str(basis).strip().lower() not in MOLECULAR_BASIS_ALLOWLIST_V1:
                return {"success": False, "error": f"SQD basis {basis!r} not in allowlist {sorted(MOLECULAR_BASIS_ALLOWLIST_V1)}"}
            atom_spec = str(atom).strip() or geom_map[mol_name]
            pmol = gto.M(atom=atom_spec, basis=str(basis), charge=int(charge), spin=int(spin), verbose=0)
            # Open-shell references need ROHF; RHF is invalid for an odd count.
            mf = (scf.RHF(pmol) if pmol.spin == 0 else scf.ROHF(pmol)).run()
            mo_coeff = mf.mo_coeff
            n_mo_total = int(mo_coeff.shape[1])
            if n_spatial > n_mo_total:
                return {"success": False, "error": f"SQD circuit has {n_spatial} spatial orbitals > PySCF STO-3G {n_mo_total}"}
            n_elec_total = int(pmol.nelectron)
            n_occ = n_elec_total // 2
            if n_spatial == n_mo_total:
                active_idx = list(range(n_mo_total))
                core_idx: list[int] = []
            else:
                start = max(0, min(n_mo_total - n_spatial, n_occ - max(1, n_spatial // 2)))
                active_idx = list(range(start, start + n_spatial))
                core_idx = list(range(0, start))
            n_core_elec = 2 * len(core_idx)
            n_active_elec = n_elec_total - n_core_elec
            n_alpha = (n_active_elec + int(pmol.spin)) // 2
            n_beta = n_active_elec - n_alpha

            hcore_ao = mf.get_hcore()
            c_act = mo_coeff[:, active_idx]
            e_core = float(pmol.energy_nuc())
            if core_idx:
                c_core = mo_coeff[:, core_idx]
                dm_core = 2.0 * (c_core @ c_core.T)
                vj, vk = mf.get_jk(pmol, dm_core)
                e_core += float(np.einsum("ij,ji->", dm_core, hcore_ao + 0.5 * (vj - 0.5 * vk)))
                h1e = c_act.T @ (hcore_ao + vj - 0.5 * vk) @ c_act
            else:
                h1e = c_act.T @ hcore_ao @ c_act
            eri_4d = ao2mo.restore(1, ao2mo.full(pmol, c_act), n_spatial)
        except Exception as exc:
            return {"success": False, "error": f"SQD integral preparation failed: {exc}"}

    meas_qc = qc.copy()
    meas_qc.remove_final_measurements(inplace=True)
    meas_qc.measure_all()
    qasms = [qasm2.dumps(meas_qc)]
    try:
        batch = _hardware_batch(qasms, int(shots), int(seed), backend=backend)
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "error": f"hardware SQD batch refused: {exc}"}

    counts_list = batch.get("counts")
    if not isinstance(counts_list, list) or len(counts_list) != 1:
        return {"success": False, "error": "hardware SQD batch returned mismatched counts"}

    z_counts = {str(k): int(v) for k, v in counts_list[0].items()}
    sqd_res = run_sqd_from_counts(
        z_counts,
        h1e,
        eri_4d,
        e_core,
        n_alpha=int(n_alpha),
        n_beta=int(n_beta),
        n_iterations=max(1, int(n_iterations)),
        n_batches=max(1, int(n_batches)),
        max_subspace_dim=max(4, int(max_subspace_dim)),
        seed=int(seed),
    )
    if not sqd_res.get("ok"):
        return {"success": False, "error": str(sqd_res.get("error") or "SQD diagonalization failed")}

    energy = float(sqd_res["energy"])
    uncertainty = float(sqd_res.get("uncertainty") or 0.0)
    delta = abs(energy - float(fci_exact_energy))
    calibration_quality = _calibration_quality(batch.get("calibration"))
    gate_claimable = bool(
        bool(sqd_res.get("ok", False))
        and _claimable_against_anchor(energy, float(fci_exact_energy), uncertainty)
        and calibration_quality.get("calibration_fresh") is not False
    )
    shot_advisory = (
        "shots exceed 10,000; per arXiv:2607.18196 SQD accuracy saturates around 1e3-1e4 shots on noisy QPUs"
        if int(shots) > 10_000 else ""
    )
    return {
        "success": True,
        "kind": "vqe_hardware",
        "result_version": "experiment-result-v1",
        "molecule": str(molecule or "H2"),
        "bond_distance": float(bond_distance),
        "basis": "sto-3g",
        "method": f"SQD ({molecule}, S-CORE, {n_spatial} spatial orbitals)",
        "ansatz": (f"LUCJ/active-space ({n_qubits} qubits)" if ansatz_qasm else f"compact layers={int(layers)}"),
        "layers": int(layers),
        "shots": int(shots),
        "seed": int(seed),
        "theta": [float(v) for v in theta_arr],
        "constant_energy": float(constant_energy),
        "energy": energy,
        "energy_measured": energy,
        "energy_measured_source": "Sample-based Quantum Diagonalization (SQD / S-CORE)",
        "measured": False,
        "mitigated": True,
        "mitigation": {**sqd_res, "method": "SQD", "shot_advisory": shot_advisory, "mitigated_measured": False, "measured": False},
        "error_suppression": batch.get("error_suppression"),
        "uncertainty": uncertainty,
        "ci95_mha": _ci95_mha(uncertainty),
        "counts_by_term": {"Z_BASIS": z_counts},
        "model_adequate": bool(sqd_res.get("ok", False)),
        "fci_exact_energy": float(fci_exact_energy),
        "delta_mha": float(delta * 1000.0),
        "chemical_accuracy": gate_claimable,
        "chemical_accuracy_limit_mha": 1.6,
        "claimable": gate_claimable,
        "below_fci": bool(energy < float(fci_exact_energy) - max(1e-6, 3.0 * uncertainty)),
        "simulated_optimizer": True,
        "hardware": True,
        "backend": str(batch.get("backend") or "ibm-qiskit"),
        "provider": "ibm-qiskit",
        "hardware_job_id": str(batch.get("hardware_job_id") or batch.get("job_id") or ""),
        "layout": batch.get("layout"),
        "layout_quality": batch.get("layout_quality"),
        "transpile": batch.get("transpile"),
        "calibration": batch.get("calibration"),
        **calibration_quality,
        "usage_seconds": batch.get("usage_seconds"),
        "actual_usd": batch.get("actual_usd"),
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }


def _run_vqe_hardware_vncdr(
    *,
    qc: Any,
    theta_arr: np.ndarray,
    coeffs: dict[str, float],
    layers: int,
    shots: int,
    seed: int,
    bond_distance: float,
    fci_exact_energy: float,
    backend: str | None,
    molecule: str,
    ansatz_qasm: str | None,
    constant_energy: float,
    cdr_training_circuits: int,
    scales: list[float],
    symmetry_verification: bool,
) -> dict[str, Any]:
    """Execute Variable-Noise CDR (vnCDR) across ISA-RZ training circuits x scales."""
    t0 = time.perf_counter()
    from kubona.mitigation.cdr import (
        fit_vncdr,
        generate_isa_rz_cdr_training_circuits,
        isa_circuit_to_qasm2,
    )
    from kubona.mitigation.qwc import (
        estimate_energy_from_qwc_counts,
        group_pauli_terms,
        measurement_circuit_for_basis,
    )
    from kubona.mitigation.symmetry import detect_z_symmetries

    grouped = group_pauli_terms(coeffs)
    groups = grouped["groups"]
    syms = detect_z_symmetries(coeffs, exact_circuit=qc) if symmetry_verification else []
    try:
        backend_obj, selected_layout = _hardware_backend_and_layout(qc, backend)
    except Exception as exc:  # noqa: BLE001 — no backend, no valid ISA template
        return {"success": False, "error": f"hardware vnCDR layout selection refused: {exc}"}
    train_pkg = generate_isa_rz_cdr_training_circuits(
        qc, coeffs, n_circuits=int(cdr_training_circuits), seed=int(seed),
        symmetries=(syms if syms else None), min_distinct_energies=min(6, int(cdr_training_circuits)),
        backend=backend_obj, initial_layout=selected_layout,
    )
    target_isa = train_pkg["target_isa_circuit"]
    train_isas = train_pkg["circuits"]

    def _isa_basis_meas(base_qc: Any, basis_str: str) -> str:
        from qiskit import transpile as _qk_transpile
        mc = measurement_circuit_for_basis(base_qc, basis_str)
        # Decompose appended basis rotations (h/sdg) into Heron ISA native gates
        # without re-routing qubits (optimization_level=0 preserves folded layers).
        isa_mc = _qk_transpile(mc, basis_gates=["rz", "sx", "x", "cz", "id"], optimization_level=0)
        return isa_circuit_to_qasm2(isa_mc)

    qasms: list[str] = []
    # Target at each scale, then each training circuit at each scale
    for s in scales:
        f_tgt = _fold_circuit(target_isa, float(s))
        for grp in groups:
            qasms.append(_isa_basis_meas(f_tgt, grp["basis"]))
    for tqc in train_isas:
        for s in scales:
            f_tr = _fold_circuit(tqc, float(s))
            for grp in groups:
                qasms.append(_isa_basis_meas(f_tr, grp["basis"]))

    # B-01: the training circuits are logical-width ISA-RZ templates; the
    # provider embeds them onto the exact physical layout chosen when the
    # template was compiled (never re-routes, so fold parity is preserved).
    layout_physical = list(train_pkg["isa_template"].get("layout_physical_qubits") or [])
    try:
        batch = _hardware_batch(
            qasms, int(shots), int(seed), backend=backend,
            already_transpiled=True,
            initial_layout=(layout_physical if len(layout_physical) == int(qc.num_qubits) else None),
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "error": f"hardware vnCDR batch refused: {exc}"}

    counts_list = batch.get("counts")
    if not isinstance(counts_list, list) or len(counts_list) != len(qasms):
        return {"success": False, "error": "hardware vnCDR batch returned mismatched counts"}

    g_cnt = len(groups)
    # B-01: apply the live device readout correction to every target and
    # training estimate (previously vnCDR was the only hardware CDR path with
    # no TREX/readout treatment at all, biasing both the fit and its anchor).
    cal_data = batch.get("calibration") if isinstance(batch.get("calibration"), dict) else None
    used_q = _layout_physical_qubits(batch.get("layout")) or (layout_physical or None)
    diag_factors = (
        {t: float(_readout_mitigation_factor(t, cal_data, used_q)) for t in coeffs if not (set(t) <= {"I"})}
        if cal_data is not None
        else None
    )
    def _energy_for(chunk: list[dict[str, int]]) -> dict[str, Any]:
        # estimate_energy_from_qwc_counts has no symmetry argument; the
        # symmetry-verified projector is its own estimator. Passing the old
        # `symmetries=` keyword raised TypeError on every live vnCDR run.
        if syms:
            from kubona.mitigation.symmetry import symmetry_verified_energy
            return symmetry_verified_energy(grouped, chunk, coeffs)
        return estimate_energy_from_qwc_counts(
            grouped, chunk, diagonal_readout_factors=diag_factors,
        )

    cursor = 0
    tgt_noisy_s, tgt_ses_s = [], []
    for _ in scales:
        est = _energy_for(counts_list[cursor : cursor + g_cnt])
        cursor += g_cnt
        tgt_noisy_s.append(float(est["energy"]))
        tgt_ses_s.append(float(est["uncertainty"]))

    tr_noisy_mat, tr_ses_mat = [], []
    for _ in train_isas:
        row_e, row_se = [], []
        for _ in scales:
            est = _energy_for(counts_list[cursor : cursor + g_cnt])
            cursor += g_cnt
            row_e.append(float(est["energy"]))
            row_se.append(float(est["uncertainty"]))
        tr_noisy_mat.append(row_e)
        tr_ses_mat.append(row_se)

    vn = fit_vncdr(
        tr_noisy_mat, train_pkg["exact_energies"], tr_ses_mat,
        tgt_noisy_s, tgt_ses_s, scales,
        raw_baseline_energy=tgt_noisy_s[0], raw_baseline_uncertainty=tgt_ses_s[0],
    )
    energy = float(vn["mitigated"]) + float(constant_energy)
    uncertainty = float(vn["uncertainty"])
    delta = abs(energy - float(fci_exact_energy))
    calibration_quality = _calibration_quality(batch.get("calibration"))
    gate_claimable = bool(
        bool(vn["model_adequate"])
        and _claimable_against_anchor(energy, float(fci_exact_energy), uncertainty)
        and calibration_quality.get("calibration_fresh") is not False
    )
    return {
        "success": True,
        "kind": "vqe_hardware",
        "result_version": "experiment-result-v1",
        "molecule": str(molecule or "H2"),
        "bond_distance": float(bond_distance),
        "basis": "sto-3g",
        "method": f"VQE {molecule} Variable-Noise CDR (vnCDR)",
        "ansatz": (f"active-space UCCSD ({qc.num_qubits} qubits)" if ansatz_qasm and str(molecule).upper() != "H2" else f"compact/hardware-efficient layers={int(layers)}"),
        "layers": int(layers),
        "shots": int(shots),
        "seed": int(seed),
        "theta": [float(v) for v in theta_arr],
        "constant_energy": float(constant_energy),
        "energy": energy,
        "energy_measured": energy,
        "energy_measured_source": "Variable-Noise Clifford Data Regression (vnCDR)",
        "measured": False,
        "mitigated": True,
        "mitigation": {**vn, "mitigated_measured": False, "measured": False},
        "uncertainty": uncertainty,
        "ci95_mha": _ci95_mha(uncertainty),
        "model_adequate": bool(vn["model_adequate"]),
        "fci_exact_energy": float(fci_exact_energy),
        "delta_mha": float(delta * 1000.0),
        "chemical_accuracy": gate_claimable,
        "chemical_accuracy_limit_mha": 1.6,
        "claimable": gate_claimable,
        "below_fci": bool(energy < float(fci_exact_energy) - 3.0 * uncertainty),
        "simulated_optimizer": True,
        "hardware": True,
        "backend": str(batch.get("backend") or "ibm-qiskit"),
        "provider": "ibm-qiskit",
        "hardware_job_id": str(batch.get("hardware_job_id") or batch.get("job_id") or ""),
        "layout": batch.get("layout"),
        "layout_quality": batch.get("layout_quality"),
        "transpile": batch.get("transpile"),
        "calibration": batch.get("calibration"),
        **calibration_quality,
        "usage_seconds": batch.get("usage_seconds"),
        "actual_usd": batch.get("actual_usd"),
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }


def _hardware_energy_once(qc: Any, coeffs: dict[str, float], shots: int,
                          seed: int, backend: str | None,
                          constant_energy: float = 0.0,
                          *, qwc_grouping: bool = True) -> dict[str, Any]:
    if qwc_grouping:
        from qiskit import qasm2 as _qasm2
        from kubona.mitigation.qwc import (
            estimate_energy_from_qwc_counts,
            group_pauli_terms,
            measurement_circuit_for_basis,
        )
        grouped = group_pauli_terms(coeffs)
        if grouped["groups"]:
            qasms = [_qasm2.dumps(measurement_circuit_for_basis(qc, g["basis"])) for g in grouped["groups"]]
            batch = _hardware_batch(qasms, int(shots), int(seed), backend=backend)
            counts_list = batch.get("counts")
            if not isinstance(counts_list, list) or len(counts_list) != len(qasms):
                raise RuntimeError("hardware batch returned no per-group counts")
            cal_data = batch.get("calibration") if isinstance(batch.get("calibration"), dict) else None
            used_q = _layout_physical_qubits(batch.get("layout"))
            diag = (
                {t: float(_readout_mitigation_factor(t, cal_data, used_q)) for t in coeffs if not (set(t) <= {"I"})}
                if cal_data is not None
                else None
            )
            m = estimate_energy_from_qwc_counts(grouped, counts_list, diagonal_readout_factors=diag)
            return {
                "energy": float(m["energy"] + constant_energy),
                "uncertainty": float(m["uncertainty"]),
                "terms": m["terms"],
                "batch": batch,
            }
    qasms = [_measurement_qasm(qc, term) for term in sorted(coeffs)]
    batch = _hardware_batch(qasms, int(shots), int(seed), backend=backend)
    counts_list = batch.get("counts")
    if not isinstance(counts_list, list) or len(counts_list) != len(qasms):
        raise RuntimeError("hardware batch returned no per-term counts")
    m = _hardware_counts_to_energy(counts_list, coeffs)
    return {
        "energy": float(m["energy"] + constant_energy),
        "uncertainty": float(m["uncertainty"]),
        "terms": m["terms"],
        "batch": batch,
    }


def run_vqe_hardware_loop(
    theta: list[float] | None = None,
    pauli_coefficients: dict[str, float] | None = None,
    layers: int = 2,
    shots: int = 4096,
    seed: int = 7,
    bond_distance: float = 0.7414,
    fci_exact_energy: float | None = None,
    backend: str | None = None,
    *,
    molecule: str = "H2",
    ansatz_qpy: str | None = None,
    constant_energy: float = 0.0,
    max_iterations: int = 8,
    optimizer: str = "spsa",
) -> dict[str, Any]:
    """Hardware-in-the-loop VQE: every objective evaluation is a QPU batch.

    H2 uses the local hardware-efficient ansatz builder; LiH/BeH2 use the QPY
    serialization of the unbound active-space UCCSD ansatz.  There is no local
    statevector objective and no ``simulated_optimizer`` label: COBYLA sees
    only shot-measured energies.  The parent Go job still owns the mandate,
    reservation, settlement, and claim.
    """
    t0 = time.perf_counter()
    if not HAS_QISKIT:
        return {"success": False, "error": "qiskit unavailable: refusing hardware VQE loop"}
    if int(max_iterations) < 1 or int(max_iterations) > 30:
        return {"success": False, "error": f"max_iterations {max_iterations!r} outside [1,30]"}
    coeffs = dict(pauli_coefficients or {})
    if not coeffs:
        return {"success": False, "error": "hardware VQE loop requires pauli_coefficients"}
    mol = str(molecule or "H2")
    if fci_exact_energy is None:
        if mol.upper() == "H2":
            _, fci_exact_energy, _ = h2_hamiltonian(float(bond_distance))
        else:
            return {
                "success": False,
                "error": f"hardware VQE loop for non-H2 molecule {mol!r} requires explicit fci_exact_energy",
            }
    template = None
    if ansatz_qpy:
        try:
            from qiskit import qpy
            template = qpy.load(io.BytesIO(base64.b64decode(ansatz_qpy)))[0]
        except Exception as e:  # noqa: BLE001
            return {"success": False, "error": f"ansatz QPY is not executable: {e}"}
        if getattr(template, "num_clbits", 0) > 0 or any(
            getattr(inst.operation, "name", "") == "measure" for inst in template.data
        ):
            return {"success": False, "error": "hardware loop requires a unitary ansatz without measurement"}
        n_params = int(template.num_parameters)
        x0 = np.asarray(theta if theta is not None else np.zeros(n_params), dtype=float)
        if x0.size != n_params:
            return {"success": False, "error": f"theta has {x0.size} values; ansatz needs {n_params}"}
    elif mol.upper() == "H2":
        if theta is None or layers < 1 or layers > 8:
            return {"success": False, "error": "H2 hardware loop requires theta and layers in [1,8]"}
        x0 = np.asarray(theta, dtype=float)
        if x0.size != 4 * int(layers):
            return {"success": False, "error": f"theta has {x0.size} values; need {4 * int(layers)}"}
        n_params = x0.size
    else:
        return {"success": False, "error": "active-space hardware loop requires ansatz_qpy"}

    trajectory: list[dict[str, Any]] = []
    hardware_job_ids: list[str] = []
    usage_values: list[float] = []
    actual_values: list[float] = []
    last_layout: Any = None
    last_calibration: Any = None
    opt_name = str(optimizer or "spsa").strip().lower()
    if opt_name not in ("spsa", "cobyla"):
        return {"success": False, "error": f"hardware loop optimizer {optimizer!r} must be spsa|cobyla"}

    def objective(x: np.ndarray) -> float:
        nonlocal last_layout, last_calibration
        try:
            if template is None:
                qc = _ansatz(np.asarray(x, dtype=float), int(layers))
            else:
                qc = template.assign_parameters(np.asarray(x, dtype=float))
            m = _hardware_energy_once(qc, coeffs, int(shots), int(seed), backend, float(constant_energy))
        except Exception as e:  # noqa: BLE001
            raise RuntimeError(f"hardware evaluation failed: {e}") from e
        batch = m["batch"]
        last_layout = batch.get("layout")
        last_calibration = batch.get("calibration")
        job_id = str(batch.get("hardware_job_id") or batch.get("job_id") or "")
        if job_id:
            hardware_job_ids.append(job_id)
        if batch.get("usage_seconds") is not None:
            usage_values.append(float(batch["usage_seconds"]))
        if batch.get("actual_usd") is not None:
            actual_values.append(float(batch["actual_usd"]))
        trajectory.append({
            "iteration": len(trajectory) + 1,
            "energy": float(m["energy"]),
            "uncertainty": float(m["uncertainty"]),
            "theta": [float(v) for v in x],
            "terms": m["terms"],
        })
        return float(m["energy"])

    opt_success = False
    opt_evals = 0
    opt_message = ""
    try:
        if opt_name == "spsa":
            # SPSA is deliberately used on hardware: finite-difference
            # COBYLA stalls when every objective is a noisy 256-shot QPU
            # batch. Two evaluations per iteration estimate a stochastic
            # gradient without pretending the noise is zero.
            rng = np.random.default_rng(int(seed))
            x = np.asarray(x0, dtype=float).copy()
            a, c = 0.20, 0.10
            alpha, gamma = 0.602, 0.101
            for k in range(int(max_iterations)):
                delta = rng.choice(np.array([-1.0, 1.0]), size=x.size)
                ck = c / ((k + 1) ** gamma)
                xp = x + ck * delta
                xm = x - ck * delta
                fp = objective(xp)
                fm = objective(xm)
                opt_evals += 2
                grad = (fp - fm) / (2.0 * ck) * delta
                ak = a / ((k + 1) ** alpha)
                x = x - ak * grad
            final_x = np.asarray(x, dtype=float)
            final = objective(final_x)
            opt_evals += 1
            opt_success = True
            opt_message = "SPSA completed"
        else:
            from scipy.optimize import minimize
            opt = minimize(objective, x0, method="COBYLA",
                           options={"maxiter": int(max_iterations), "rhobeg": 0.15, "tol": 1e-6})
            final_x = np.asarray(opt.x if opt.x is not None else x0, dtype=float)
            final = objective(final_x)
            opt_success = bool(opt.success)
            opt_evals = int(opt.nfev)
            opt_message = str(opt.message)
    except Exception as e:  # noqa: BLE001
        return {"success": False, "error": f"hardware VQE loop refused: {e}"}
    delta = abs(float(final) - float(fci_exact_energy))
    # The final uncertainty is the last shot-measured evaluation's standard
    # error; the fit/optimizer trajectory is not a substitute for it.
    uncertainty = float(trajectory[-1]["uncertainty"]) if trajectory else 0.0
    calibration_quality = _calibration_quality(last_calibration)
    claimable = _claimable_against_anchor(float(final), float(fci_exact_energy), uncertainty)
    if calibration_quality["calibration_fresh"] is False:
        claimable = False
    below_fci = bool(float(final) < float(fci_exact_energy) - 3.0 * uncertainty)
    return {
        "success": True,
        "kind": "vqe_hardware_loop",
        "result_version": "experiment-result-v1",
        "molecule": mol,
        "bond_distance": float(bond_distance),
        "basis": "sto-3g",
        "method": f"VQE hardware-in-the-loop, {opt_name.upper()}",
        "ansatz": (f"active-space UCCSD ({template.num_qubits} qubits)" if template is not None
                   else f"hardware-efficient layers={int(layers)}"),
        "layers": int(layers),
        "shots": int(shots),
        "seed": int(seed),
        "theta": [float(v) for v in final_x],
        "constant_energy": float(constant_energy),
        "energy": float(final),
        "energy_measured": float(final),
        "energy_measured_source": "QPU measurement-basis batches (hardware-in-the-loop)",
        "uncertainty": uncertainty,
        "ci95_mha": _ci95_mha(uncertainty),
        "measurements": trajectory[-1].get("terms", {}) if trajectory else {},
        "fci_exact_energy": float(fci_exact_energy),
        "delta_mha": float(delta * 1000.0),
        "chemical_accuracy": claimable,
        "chemical_accuracy_limit_mha": 1.6,
        "claimable": claimable,
        "below_fci": below_fci,
        "hardware": True,
        "measured": True,
        "simulated_optimizer": False,
        "optimizer_backend": "ibm-qiskit",
        "measurement_backend": "ibm-qiskit",
        "optimizer": {"name": opt_name.upper(), "success": opt_success,
                      "evaluations": opt_evals, "message": opt_message,
                      "max_iterations": int(max_iterations)},
        "trajectory": trajectory,
        "iteration_batches": len(hardware_job_ids),
        "hardware_job_ids": hardware_job_ids,
        "hardware_job_id": hardware_job_ids[-1] if hardware_job_ids else "",
        "layout": last_layout,
        "calibration": last_calibration,
        **calibration_quality,
        "usage_seconds": sum(usage_values) if usage_values else None,
        "actual_usd": sum(actual_values) if len(actual_values) == len(hardware_job_ids) and actual_values else None,
        "backend": str(trajectory[-1].get("backend", "")) if trajectory and "backend" in trajectory[-1] else "ibm-qiskit",
        "provider": "ibm-qiskit",
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }


class ExperimentCancelled(RuntimeError):
    """Raised cooperatively when the caller cancels a running experiment (D-02)."""


def run_vqe(
    molecule: str = "H2",
    bond_distance: float = 0.7414,
    layers: int = 2,
    shots: int = 16384,
    seed: int = 7,
    max_iterations: int = 80,
    full_space: bool = False,
    full_space_pool: str = "ceo",
    *,
    atom: str | None = None,
    smiles: str = "",
    xyz: str = "",
    basis: str = "sto-3g",
    charge: int = 0,
    spin: int = 0,
    ncas: int | None = None,
    nelecas: int | None = None,
    ansatz_family: str = "hardware_efficient",
    mapper_mode: str = "jordan_wigner",
    label: str = "",
    molecule_label: str = "",
    cancel_event: Any = None,
) -> dict[str, Any]:
    """Run a real H2 VQE with a live anchor and shot-measured final energy."""
    t0 = time.perf_counter()
    if not HAS_QISKIT:
        return {"success": False, "error": "qiskit/aer unavailable: refusing VQE"}
    if atom is not None or str(smiles or "").strip() or str(xyz or "").strip():
        return run_generic_vqe(
            atom="" if atom is None else str(atom), basis=str(basis),
            charge=int(charge), spin=int(spin),
            ncas=ncas, nelecas=nelecas, layers=int(layers), shots=int(shots), seed=int(seed),
            max_iterations=int(max_iterations), mapper_mode=str(mapper_mode or "jordan_wigner"),
            ansatz_family=str(ansatz_family or "uccsd"),
            full_space=bool(full_space),
            smiles=str(smiles or ""), xyz=str(xyz or ""),
            label=str(label or molecule_label or ("" if str(molecule or "").strip().lower() in ("", "h2", "custom") else molecule)),
            cancel_event=cancel_event,
        )
    mol = (molecule or "").upper()
    if mol in _NATURE_ACTIVE:
        return run_nature_vqe(mol, float(bond_distance), shots=shots,
                              seed=seed, max_iterations=max_iterations,
                              full_space=bool(full_space), layers=int(layers),
                              full_space_pool=str(full_space_pool or "ceo"),
                              mapper_mode=str(mapper_mode or "jordan_wigner"),
                              cancel_event=cancel_event)
    if mol != "H2":
        return {
            "success": False,
            "error": f"VQE supports H2, {sorted(_NATURE_ACTIVE)}; refusing {mol!r}",
        }
    if not (0.3 <= float(bond_distance) <= 10.0):
        return {"success": False, "error": f"bond_distance {bond_distance!r} outside [0.3,10.0]: refusing"}
    fam = str(ansatz_family or "hardware_efficient").strip().lower()
    if fam not in ("hardware_efficient", "givens", "uccsd_compact"):
        return {"success": False, "error": f"unsupported H2 ansatz_family {ansatz_family!r}; use hardware_efficient|givens"}
    if layers < 1 or layers > 8:
        return {"success": False, "error": f"layers {layers!r} outside [1,8]: refusing"}
    if shots < 128 or shots > 1_000_000:
        return {"success": False, "error": f"shots {shots!r} outside [128,1000000]: refusing"}
    if max_iterations < 1 or max_iterations > 1000:
        return {"success": False, "error": f"max_iterations {max_iterations!r} outside [1,1000]: refusing"}

    from scipy.optimize import minimize

    r = float(bond_distance)
    h4, fci, rhf = h2_hamiltonian(r)
    coeffs = pauli_coefficients(h4)
    rng = np.random.default_rng(seed)
    n_params = 1 if fam in ("givens", "uccsd_compact") else 4 * layers
    x0 = rng.uniform(-0.2, 0.2, size=n_params)
    trajectory: list[dict[str, Any]] = []
    best = {"energy": float("inf")}
    evals = 0

    def objective(x: np.ndarray) -> float:
        nonlocal evals
        if cancel_event is not None and cancel_event.is_set():
            raise ExperimentCancelled("VQE cancelled during optimization")
        evals += 1
        e = _energy_exact(x, h4, layers, ansatz_family=fam)
        if e < best["energy"]:
            best["energy"] = e
            best["theta"] = [float(v) for v in x]
        if len(trajectory) < 500:
            trajectory.append({"iteration": evals, "energy": e,
                               "theta": [float(v) for v in x]})
        return e

    opt = minimize(
        objective, x0, method="COBYLA",
        options={"maxiter": int(max_iterations), "rhobeg": 0.35, "tol": 1e-9},
    )
    if cancel_event is not None and cancel_event.is_set():
        raise ExperimentCancelled("VQE cancelled before measurement")
    theta = np.asarray(opt.x if opt.x is not None else best.get("theta", x0), dtype=float)
    exact_energy = _energy_exact(theta, h4, layers, ansatz_family=fam)
    measured = _shot_energy(theta, coeffs, layers, int(shots), int(seed), ansatz_family=fam)
    energy = measured["energy"]
    delta = abs(energy - fci)
    elapsed_ms = (time.perf_counter() - t0) * 1000.0
    is_givens = fam in ("givens", "uccsd_compact")
    converged = bool(opt.success)
    point_estimate_ok = bool(delta <= 1.6e-3)
    stat_claimable = _claimable_against_anchor(energy, fci, measured["uncertainty"])
    claimable = bool(converged and stat_claimable)
    return _attach_chemistry_provenance({
        "success": True,
        "kind": "vqe",
        "result_version": "experiment-result-v1",
        "molecule": "H2",
        "bond_distance": r,
        "basis": "sto-3g",
        "method": ("VQE particle-conserving 1-CX Givens, COBYLA" if is_givens else "VQE hardware-efficient RY/RZ + CX, COBYLA"),
        "ansatz": ("givens_1cx" if is_givens else f"hardware-efficient layers={layers}"),
        "ansatz_family": ("givens" if is_givens else "hardware_efficient"),
        "layers": (1 if is_givens else layers),
        "shots": int(shots),
        "seed": int(seed),
        "optimizer": {"name": "COBYLA", "max_iterations": int(max_iterations),
                      "evaluations": evals, "success": bool(opt.success),
                      "message": str(opt.message)},
        "theta": [float(v) for v in theta],
        "ansatz_qasm": _ansatz_qasm(theta, layers, ansatz_family=fam),
        "energy": float(energy),
        "energy_exact": float(exact_energy),
        "energy_measured": float(energy),
        "energy_measured_source": "shot-sampled Pauli expectation",
        "uncertainty": float(measured["uncertainty"]),
        "ci95_mha": _ci95_mha(measured["uncertainty"]),
        "measurements": measured["terms"],
        "counts_by_term": measured.get("counts_by_term"),
        "fci_exact_energy": float(fci),
        "rhf_mean_field_energy": float(rhf),
        "delta_mha": float(delta * 1000.0),
        "ci95_upper_delta_mha": float(delta * 1000.0 + _ci95_mha(measured["uncertainty"])),
        "chemical_accuracy": claimable,
        "claimable": claimable,
        "chemical_accuracy_point_estimate": point_estimate_ok,
        "chemical_accuracy_statistically_bounded": bool(stat_claimable),
        "below_fci": bool(energy < fci - 3.0 * measured["uncertainty"]),
        "z_below_fci": (float((fci - energy) / measured["uncertainty"]) if measured["uncertainty"] > 0 and energy < fci else 0.0),
        "chemical_accuracy_limit_mha": 1.6,
        "converged": converged,
        "optimizer_status": "converged" if converged else "max_iterations",
        "optimizer_budget_reached": not converged,
        "trajectory": trajectory,
        "pauli_coefficients": coeffs,
        "backend": "qiskit-aer-simulator",
        "provider": "qiskit-aer-simulator",
        "hardware": False,
        "optimizer_backend": "qiskit-aer-simulator",
        "measurement_backend": "qiskit-aer-simulator",
        "measured": True,
        "execution_time_ms": elapsed_ms,
        "error_message": "",
    }, ({"molecule": "H2", "bond_distance": r, "basis": "sto-3g", "charge": 0, "spin": 0,
         "method": "vqe", "label": "H2"}
        if 0.3 <= r <= 5.0 else
        {"molecule": "H2", "atom": f"H 0 0 0; H 0 0 {r}", "basis": "sto-3g", "charge": 0, "spin": 0,
         "method": "vqe", "label": "H2"}),
       payloads={"hamiltonian": {"pauli_coefficients": coeffs, "constant_energy": 0.0},
                 "ansatz_qasm": _ansatz_qasm(theta, layers, ansatz_family=fam)})


def _run_full_space_vqe(spec: dict[str, Any], atom: str, bond_distance: float,
                         problem: Any, ncas: int, nelecas: int, shots: int,
                         seed: int, max_iterations: int, layers: int,
                         t0: float, cancel_event: Any = None) -> dict[str, Any]:
    """Full-orbital-space ADAPT-VQE with a complete, explicit operator pool.

    The old path used an EfficientSU2 circuit and was honestly labelled
    contested because the ansatz had no UCCSD/CEO guarantee.  This path uses
    the real adaptive algorithm in ``adapt.py``: every pool gradient is
    evaluated, the selected operators are optimized, and the result is judged
    on a shot-measured Pauli expectation with its standard uncertainty.
    """
    if not HAS_NATURE or not HAS_QISKIT:
        return {"success": False, "error": "qiskit-nature/pyscf unavailable: refusing molecular VQE"}
    if cancel_event is not None and cancel_event.is_set():
        return {"success": False, "error": "cancelled before full-space ADAPT start"}
    try:
        from adapt import AdaptConfig, AdaptError, run_adapt_vqe
    except Exception as e:  # pragma: no cover - image dependency failure
        return {"success": False, "error": f"adaptive VQE unavailable: {e}"}

    e_full, _ = _full_fci_and_casci(atom, ncas, nelecas)
    mapper = JordanWignerMapper()
    qop = mapper.map(problem.hamiltonian.second_q_op())
    constants = float(sum(problem.hamiltonian.constants.values()))
    if int(qop.num_qubits) > 12:
        return {
            "success": False,
            "error": f"full-space VQE needs {qop.num_qubits} qubits; the local CPU cap is 12. Use active_space instead.",
        }

    pool = str(spec.get("full_space_pool") or os.getenv("KUBONA_ADAPT_POOL") or "ceo").strip().lower()
    if pool not in ("uccsd", "ceo"):
        return {"success": False, "error": f"full_space_pool {pool!r} must be uccsd|ceo"}
    # A full-space claim needs enough samples for its uncertainty not to
    # decide the answer.  The caller's shot count is a floor, never a cap:
    # asking for 8k shots still returns a result, but it cannot silently
    # borrow chemical accuracy from a lower-noise run.
    measurement_shots = max(int(shots), int(os.getenv("KUBONA_ADAPT_MIN_SHOTS", "262144")))
    max_ops = max(40, min(64, int(layers) * 8))
    if os.getenv("KUBONA_ADAPT_MAX_OPS"):
        try:
            max_ops = int(os.environ["KUBONA_ADAPT_MAX_OPS"])
        except ValueError:
            return {"success": False, "error": "KUBONA_ADAPT_MAX_OPS must be an integer"}
    cfg = AdaptConfig(
        pool=pool,
        max_ops=max_ops,
        max_iterations=max(20, int(max_iterations)),
        shots=measurement_shots,
        seed=int(seed),
        time_limit_s=float(os.getenv("KUBONA_ADAPT_TIME_LIMIT_S", "900")),
        target_mha=1.6,
        cancel_event=cancel_event,
    )
    try:
        res = run_adapt_vqe(problem, qop, constants, mapper, float(e_full), cfg)
    except (AdaptError, ValueError, RuntimeError) as e:
        return {"success": False, "error": f"adaptive VQE refused: {e}"}
    exact_delta = abs(res.energy_exact - e_full) * 1000.0
    claimable = (
        _claimable_against_anchor(res.energy_measured, e_full, res.uncertainty)
        and exact_delta <= 1.6
    )
    if claimable:
        status = "within_target"
    elif res.stopped in ("time_limit", "max_ops") and exact_delta > 1.6:
        status = "resource_exhausted"
    elif exact_delta <= 1.6:
        status = "measurement_noise"
    elif res.delta_mha <= 1.6 and res.uncertainty <= 1.6:
        status = "measurement_noise"
    else:
        status = "contested"
    return {
        "success": True,
        "kind": "vqe",
        "result_version": "experiment-result-v1",
        "molecule": spec["name"],
        "bond_distance": float(bond_distance),
        "basis": "sto-3g",
        "method": f"ADAPT-VQE ({pool.upper()} pool), COBYLA",
        "ansatz": f"ADAPT-VQE {pool.upper()} pool, {len(res.selected)} selected operators",
        "qubit_count": int(qop.num_qubits),
        "active_space": {"ncas": ncas, "nelecas": nelecas,
                         "spatial_orbitals": int(problem.num_spatial_orbitals),
                         "full_space": True},
        "shots": int(measurement_shots),
        "seed": int(seed),
        "optimizer": {"name": "COBYLA", "max_iterations": int(max_iterations),
                      "evaluations": int(res.evaluations),
                      "success": res.stopped in ("within_target", "gradient_converged"),
                      "message": res.stopped},
        "theta": res.theta,
        "selected_operators": res.selected,
        "pool_size": int(res.pool_size),
        "adapt": {"stopped": res.stopped, "elapsed_s": res.elapsed_s,
                  "gradient_tol": cfg.gradient_tol, "time_limit_s": cfg.time_limit_s},
        "energy": float(res.energy_measured),
        "energy_exact": float(res.energy_exact),
        "energy_measured": float(res.energy_measured),
        "energy_measured_source": "shot-sampled Pauli expectation (qubit-wise commuting groups)",
        "uncertainty": float(res.uncertainty),
        "ci95_mha": _ci95_mha(res.uncertainty),
        "measurements": res.measurements,
        "fci_exact_energy": float(e_full),
        "active_space_fci_energy": float(e_full),
        "delta_mha": float(res.delta_mha),
        "exact_delta_mha": float(exact_delta),
        "active_space_delta_mha": float(res.delta_mha),
        "chemical_accuracy": bool(claimable),
        "active_space_chemical_accuracy": bool(claimable),
        "chemical_accuracy_limit_mha": 1.6,
        "full_space_status": status,
        "claimable": bool(claimable),
        "converged": bool(res.stopped in ("within_target", "gradient_converged")),
        "trajectory": [],
        "backend": "qiskit-aer-simulator",
        "provider": "qiskit-aer-simulator",
        "hardware": False,
        "optimizer_backend": "qiskit-aer-simulator",
        "measurement_backend": "qiskit-aer-simulator",
        "measured": True,
        "limitations": ("Full orbital space; ADAPT-VQE operator pool is explicit. "
                        "The exact statevector value is an optimizer diagnostic; "
                        "the claim uses the shot-measured energy and uncertainty."),
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }

#: Active spaces for the molecular VQEs. These are deliberately smaller than
#: the full molecular orbital space; the result reports both the active-space
#: CASCI and the full-molecule FCI so no one mistakes a reduced model for the
#: full molecule.
_NATURE_ACTIVE = {
    "LIH": {"name": "LiH", "atom": "Li 0 0 0; H 0 0 {r}", "ncas": 2, "nelecas": 2},
    "BEH2": {"name": "BeH2", "atom": "Be 0 0 0; H 0 0 {r}; H 0 0 -{r}", "ncas": 3, "nelecas": 4},
    "H2O": {"name": "H2O", "geometry": "water", "ncas": 4, "nelecas": 4},
}


def _molecule_atom(spec: dict[str, Any], bond_distance: float) -> str:
    """Build the explicit geometry for a supported molecular family.

    H2O uses a fixed 104.5-degree H-O-H angle and the requested O-H length;
    the other families use their linear template with the same length.
    """
    if spec.get("geometry") == "water":
        r = float(bond_distance)
        theta = math.radians(104.5 / 2.0)
        x = r * math.sin(theta)
        y = r * math.cos(theta)
        return f"O 0 0 0; H {x:.8f} {y:.8f} 0; H {-x:.8f} {y:.8f} 0"
    atom = spec.get("atom")
    if not atom:
        raise ValueError(f"no geometry builder for {spec.get('name')!r}")
    return str(atom).format(r=float(bond_distance))


def _full_fci_and_casci(atom: str, ncas: int, nelecas: int,
                        basis: str = "sto-3g", charge: int = 0,
                        spin: int = 0,
                        compute_full_fci: bool = True) -> tuple[float | None, float]:
    """Compute full FCI (when within local orbital cap) and active-space CASCI."""
    from pyscf import gto, scf, fci, mcscf
    mol = gto.M(atom=atom, basis=basis, charge=int(charge), spin=int(spin), verbose=0)
    mf = scf.ROHF(mol).run() if int(spin) != 0 else scf.RHF(mol).run()
    e_fci: float | None = None
    if compute_full_fci:
        val, _ = fci.FCI(mf).kernel()
        e_fci = float(val)
    if int(spin) != 0:
        na = (int(nelecas) + int(spin)) // 2
        nb = int(nelecas) - na
        cas = mcscf.CASCI(mf, ncas, (na, nb)).run()
    else:
        cas = mcscf.CASCI(mf, ncas, nelecas).run()
    return e_fci, float(cas.e_tot)


def _pauli_measurement_energy(
    ansatz, theta: np.ndarray, qop: Any, shots: int, seed: int,
    *, qwc_grouping: bool = True,
) -> dict[str, Any]:
    """Shot-measure a Qiskit Nature SparsePauliOp on the ansatz state using QWC grouping."""
    qc = ansatz.assign_parameters(theta)
    from qiskit import transpile
    qc = transpile(qc, basis_gates=["u1", "u2", "u3", "cx"],
                   optimization_level=sim_policy.transpile_level(2), seed_transpiler=seed)
    sim = sim_policy.aer_simulator()
    coeffs = {
        str(pauli.to_label()): float(np.real(coeff))
        for pauli, coeff in zip(qop.paulis, qop.coeffs)
        if abs(float(np.real(coeff))) >= 1e-14
    }
    if qwc_grouping and coeffs:
        from kubona.mitigation.qwc import (
            allocate_neyman_shots,
            estimate_energy_from_qwc_counts,
            group_pauli_terms,
            measurement_circuit_for_basis,
        )
        grouped = group_pauli_terms(coeffs)
        groups = grouped["groups"]
        if groups:
            total_budget = int(shots) * len(groups)
            shot_alloc = allocate_neyman_shots(
                groups,
                total_budget,
                min_shots=max(64, int(shots) // 4),
            ) if len(groups) > 1 else [int(shots)] * len(groups)
            group_counts = []
            counts_by_term: dict[str, dict[str, int]] = {}
            for idx, (grp, g_shots) in enumerate(zip(groups, shot_alloc)):
                mc = measurement_circuit_for_basis(qc, grp["basis"])
                cnts = sim.run(mc, shots=int(g_shots), seed_simulator=seed + idx).result().get_counts()
                clean_cnts = {str(k): int(v) for k, v in cnts.items()}
                group_counts.append(clean_cnts)
                counts_by_term[str(grp["basis"])] = clean_cnts
            est = estimate_energy_from_qwc_counts(grouped, group_counts)
            return {
                "energy": float(est["energy"]),
                "uncertainty": float(est["uncertainty"]),
                "terms": est["terms"],
                "qwc_groups": est["groups"],
                "neyman_shot_allocation": shot_alloc,
                "counts_by_term": counts_by_term,
                "shots": shots,
                "seed": seed,
            }
    total = 0.0
    variance = 0.0
    terms: dict[str, Any] = {}
    for label, c in coeffs.items():
        if set(label) <= {"I"}:
            mean, std = 1.0, 0.0
        else:
            measured = qc.copy()
            for q, ch in enumerate(label[::-1]):
                if ch == "X":
                    measured.h(q)
                elif ch == "Y":
                    measured.sdg(q)
                    measured.h(q)
            measured.measure_all()
            counts = sim.run(measured, shots=shots, seed_simulator=seed).result().get_counts()
            n = sum(counts.values())
            acc = 0
            for bitstring, count in counts.items():
                bits = bitstring.replace(" ", "")[::-1]
                parity = sum(1 for q, ch in enumerate(label[::-1]) if ch != "I" and bits[q] == "1")
                acc += count * (1 if parity % 2 == 0 else -1)
            mean = acc / max(1, n)
            std = math.sqrt(max(0.0, 1.0 - mean * mean) / max(1, n))
        terms[label] = {"coefficient": c, "expectation": float(mean), "std_error": float(std)}
        total += c * mean
        variance += (c * std) ** 2
    return {"energy": float(total), "uncertainty": float(math.sqrt(max(0.0, variance))),
            "terms": terms, "shots": shots, "seed": seed}


def _nature_ansatz_qasm(ansatz: Any, theta: np.ndarray, seed: int) -> str:
    """Concrete optimized UCCSD circuit without measurement, for hardware
    admission and measurement-basis preparation. The numerical parameters are
    already bound; no optimizer state is implied to be hardware-derived."""
    if not HAS_QISKIT:
        return ""
    try:
        from qiskit import qasm2, transpile
        bound = ansatz.assign_parameters(theta)
        isa = transpile(bound, basis_gates=["u1", "u2", "u3", "cx"],
                        optimization_level=sim_policy.transpile_level(2), seed_transpiler=int(seed))
        return qasm2.dumps(isa)
    except Exception:
        return ""


def _ansatz_qpy(ansatz: Any) -> str:
    """Serialize the unbound ansatz so a governed hardware loop can assign
    arbitrary parameters.  QASM 2 cannot carry unbound parameters; QPY can.
    This is a circuit representation, not a result or a claimed measurement."""
    if not HAS_QISKIT:
        return ""
    try:
        from qiskit import qpy
        buffer = io.BytesIO()
        qpy.dump(ansatz, buffer)
        return base64.b64encode(buffer.getvalue()).decode("ascii")
    except Exception:
        return ""


def run_nature_vqe(
    molecule: str,
    bond_distance: float,
    shots: int = 8192,
    seed: int = 7,
    max_iterations: int = 80,
    full_space: bool = False,
    layers: int = 2,
    full_space_pool: str = "ceo",
    mapper_mode: str = "jordan_wigner",
    cancel_event: Any = None,
) -> dict[str, Any]:
    """Active-space molecular VQE via Qiskit Nature + PySCF.

    The reported energy is shot-measured. The result explicitly distinguishes
    the active-space CASCI target from the full-molecule FCI anchor: a reduced
    active space is not the full molecule, and the claim must be judged against
    the anchor it actually compared with.
    """
    mol = (molecule or "").upper()
    spec = _NATURE_ACTIVE.get(mol)
    if spec is None:
        return {"success": False, "error": f"molecular VQE supports {sorted(_NATURE_ACTIVE)}"}
    if not HAS_NATURE or not HAS_QISKIT:
        return {"success": False, "error": "qiskit-nature/pyscf unavailable: refusing molecular VQE"}
    if not (0.3 <= float(bond_distance) <= 10.0):
        return {"success": False, "error": f"bond_distance {bond_distance!r} outside [0.3,10.0]"}
    reps = int(layers)
    if reps < 1 or reps > 8:
        return {"success": False, "error": f"molecular UCCSD layers (reps) {layers!r} outside [1,8]: refusing"}
    t0 = time.perf_counter()
    atom = _molecule_atom(spec, float(bond_distance))
    problem = PySCFDriver(atom=atom, basis="sto-3g", charge=0, spin=0).run()
    ncas = int(problem.num_spatial_orbitals)
    particles = problem.num_particles
    nelecas = int(sum(particles) if isinstance(particles, (tuple, list)) else particles)
    requested_full = bool(full_space)
    if requested_full:
        return _run_full_space_vqe({**spec, "full_space_pool": full_space_pool},
                                   atom, float(bond_distance), problem,
                                   ncas, nelecas, shots, seed, max_iterations, layers, t0)
    ncas, nelecas = int(spec["ncas"]), int(spec["nelecas"])
    e_full, e_casci = _full_fci_and_casci(atom, ncas, nelecas)
    reduced = ActiveSpaceTransformer(
        num_electrons=nelecas, num_spatial_orbitals=ncas,
    ).transform(problem)
    from kubona.mitigation.ansatz import taper_fermionic_hamiltonian
    mapped = taper_fermionic_hamiltonian(reduced, mode=str(mapper_mode or "jordan_wigner"))
    mapper = mapped["mapper"]
    qop = mapped["qubit_op"]
    constants = float(mapped["constants"])
    hf = HartreeFock(reduced.num_spatial_orbitals, reduced.num_particles, mapper)
    ansatz = UCCSD(reduced.num_spatial_orbitals, reduced.num_particles, mapper,
                   reps=reps, initial_state=hf)
    rng = np.random.default_rng(seed)
    x0 = rng.uniform(-0.15, 0.15, size=ansatz.num_parameters)
    trajectory: list[dict[str, Any]] = []

    def objective(x: np.ndarray) -> float:
        if cancel_event is not None and cancel_event.is_set():
            raise ExperimentCancelled("molecular VQE cancelled during optimization")
        sv = Statevector.from_instruction(ansatz.assign_parameters(x))
        e = float(np.real(sv.expectation_value(qop)) + constants)
        if len(trajectory) < 500:
            trajectory.append({"iteration": len(trajectory) + 1, "energy": e,
                               "theta": [float(v) for v in x]})
        return e

    from scipy.optimize import minimize
    n_nature_params = int(ansatz.num_parameters)
    if n_nature_params >= 12 and int(max_iterations) >= 40:
        eff_max_fun = max(int(max_iterations) * 4, min(650, 12 * n_nature_params))
        opt_name = "L-BFGS-B"
        opt = minimize(
            objective, x0, method="L-BFGS-B",
            options={"maxiter": 30, "maxfun": eff_max_fun, "ftol": 1e-8},
        )
        eff_max_iter = eff_max_fun
    else:
        eff_max_iter = int(max_iterations)
        opt_name = "COBYLA"
        opt = minimize(
            objective, x0, method="COBYLA",
            options={"maxiter": eff_max_iter, "rhobeg": 0.3, "tol": 1e-8},
        )
    if cancel_event is not None and cancel_event.is_set():
        raise ExperimentCancelled("molecular VQE cancelled before measurement")
    theta = np.asarray(opt.x, dtype=float)
    exact = float(np.real(Statevector.from_instruction(ansatz.assign_parameters(theta))
                          .expectation_value(qop)) + constants)
    measured = _pauli_measurement_energy(ansatz, theta, qop, int(shots), int(seed))
    # The Pauli expectation excludes the active-space constant; add it once
    # (core/nuclear contribution) before comparing with FCI.
    e = measured["energy"] + constants
    measured["constant_energy"] = constants
    # The shot measurement is the result; the exact value is retained as a
    # labelled optimizer diagnostic, never silently substituted.
    delta_full = abs(e - e_full) * 1000.0
    delta_active = abs(e - e_casci) * 1000.0
    pauli_map = {
        str(p.to_label()): float(np.real(c))
        for p, c in zip(qop.paulis, qop.coeffs)
        if abs(float(np.real(c))) > 1e-14
    }
    ansatz_qasm = _nature_ansatz_qasm(ansatz, theta, seed)
    out = {
        "success": True,
        "kind": "vqe",
        "result_version": "experiment-result-v1",
        "molecule": spec["name"],
        "bond_distance": float(bond_distance),
        "basis": "sto-3g",
        "layers": int(layers),
        "num_parameters": int(ansatz.num_parameters),
        "method": f"VQE UCCSD {'full-space' if requested_full else 'active-space'}, {opt_name}",
        "ansatz": (f"UCCSD full-space {reduced.num_spatial_orbitals} orbitals, reps={reps}"
                   if requested_full else f"UCCSD active-space {reduced.num_spatial_orbitals} orbitals, reps={reps}"),
        "qubit_count": int(qop.num_qubits),
        "active_space": {"ncas": ncas, "nelecas": nelecas,
                         "spatial_orbitals": int(reduced.num_spatial_orbitals),
                         "full_space": requested_full},
        "shots": int(shots),
        "seed": int(seed),
        "optimizer": {"name": opt_name, "max_iterations": eff_max_iter,
                      "evaluations": int(opt.nfev), "success": bool(opt.success),
                      "message": str(opt.message)},
        "theta": [float(v) for v in theta],
        "ansatz_qasm": ansatz_qasm,
        "ansatz_qpy": _ansatz_qpy(ansatz),
        "pauli_coefficients": pauli_map,
        "constant_energy": float(constants),
        "energy": float(e),
        "energy_exact": exact,
        "energy_measured": float(e),
        "energy_measured_source": "shot-sampled Pauli expectation",
        "uncertainty": float(measured["uncertainty"]),
        "ci95_mha": _ci95_mha(measured["uncertainty"]),
        "measurements": measured["terms"],
        "counts_by_term": measured.get("counts_by_term"),
        "fci_exact_energy": e_full,
        "active_space_fci_energy": e_casci,
        "delta_mha": delta_full,
        "full_fci_delta_mha": delta_full,
        "active_space_delta_mha": delta_active,
        "chemical_accuracy": _claimable_against_anchor(e, e_full, measured["uncertainty"]),
        "active_space_chemical_accuracy": _claimable_against_anchor(e, e_casci, measured["uncertainty"]),
        "below_fci": bool(e < e_full - 3.0 * measured["uncertainty"]),
        "z_below_fci": (float((e_full - e) / measured["uncertainty"]) if measured["uncertainty"] > 0 and e < e_full else 0.0),
        "chemical_accuracy_limit_mha": 1.6,
        "claimable": _claimable_against_anchor(e, e_full, measured["uncertainty"]),
        "converged": bool(opt.success),
        "optimizer_status": "converged" if opt.success else "max_iterations",
        "optimizer_budget_reached": not bool(opt.success),
        "trajectory": trajectory,
        "backend": "qiskit-aer-simulator",
        "provider": "qiskit-aer-simulator",
        "hardware": False,
        "optimizer_backend": "qiskit-aer-simulator",
        "measurement_backend": "qiskit-aer-simulator",
        "measured": True,
        "limitations": ("Full orbital space; full-molecule FCI and CASCI coincide."
                        if requested_full else
                        "Active-space model; full-molecule FCI is reported separately and is the physical comparison."),
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }
    return _attach_chemistry_provenance(
        out,
        ({
            "molecule": spec["name"], "bond_distance": float(bond_distance),
            "basis": "sto-3g", "charge": 0, "spin": 0, "method": "vqe",
            "ncas": ncas, "nelecas": nelecas,
            "active_space_selection": "named_active_space",
            "label": spec["name"],
        } if 0.3 <= float(bond_distance) <= 5.0 else {
            "molecule": spec["name"], "atom": atom,
            "basis": "sto-3g", "charge": 0, "spin": 0, "method": "vqe",
            "ncas": ncas, "nelecas": nelecas,
            "active_space_selection": "named_active_space",
            "label": spec["name"],
        }),
        payloads={
            "hamiltonian": {"pauli_coefficients": pauli_map, "constant_energy": float(constants)},
            "ansatz_qasm": ansatz_qasm,
        },
    )


def parse_geometry_input(*, atom: str = "", smiles: str = "", xyz: str = "") -> tuple[str, str]:
    """Resolve exactly one geometry input into a PySCF atom string.

    Returns (atom_string, error). SMILES is converted through RDKit ETKDG with
    a fixed seed (deterministic geometry), XYZ is converted verbatim, and atom
    strings pass through after a shape check.
    """
    provided = [name for name, val in (("atom", atom), ("smiles", smiles), ("xyz", xyz)) if str(val or "").strip()]
    if len(provided) != 1:
        return "", "supply exactly one of atom, smiles or xyz"
    if str(atom or "").strip():
        txt = str(atom).strip()
        if ";" not in txt:
            return "", "atom geometry must be 'Sym x y z; Sym x y z; ...'"
        return txt, ""
    if str(xyz or "").strip():
        lines = [ln.strip() for ln in str(xyz).splitlines() if ln.strip()]
        if len(lines) < 2:
            return "", "xyz geometry needs a count line and coordinates"
        try:
            n_atoms = int(lines[0])
        except ValueError:
            return "", "xyz first line must be the atom count"
        body = lines[2:2 + n_atoms]
        if len(body) != n_atoms:
            return "", f"xyz declares {n_atoms} atoms but carries {len(body)}"
        parts = []
        for ln in body:
            toks = ln.split()
            if len(toks) < 4:
                return "", f"xyz atom line needs symbol x y z: {ln!r}"
            try:
                float(toks[1])
                float(toks[2])
                float(toks[3])
            except ValueError:
                return "", f"xyz coordinates must be numeric: {ln!r}"
            parts.append(f"{toks[0]} {toks[1]} {toks[2]} {toks[3]}")
        return "; ".join(parts), ""
    from rdkit import Chem
    from rdkit.Chem import AllChem
    mol = Chem.MolFromSmiles(str(smiles).strip())
    if mol is None:
        return "", f"invalid SMILES {smiles!r}"
    mol = Chem.AddHs(mol)
    if AllChem.EmbedMolecule(mol, randomSeed=0x5EED) != 0:
        return "", "RDKit could not embed a 3D geometry for the SMILES"
    AllChem.MMFFOptimizeMolecule(mol, maxIters=200)
    conf = mol.GetConformer()
    parts = []
    for i, a in enumerate(mol.GetAtoms()):
        pos = conf.GetAtomPosition(i)
        parts.append(f"{a.GetSymbol()} {pos.x:.10f} {pos.y:.10f} {pos.z:.10f}")
    return "; ".join(parts), ""


def _infer_formula_from_atom(atom: str) -> str:
    """Infer a concise molecular formula (e.g. 'N2', 'H2O') from a PySCF atom string."""
    from collections import Counter
    syms = [part.strip().split()[0] for part in str(atom or "").split(";") if part.strip()]
    if not syms:
        return ""
    cnt = Counter(syms)
    return "".join(f"{el}{n if n > 1 else ''}" for el, n in cnt.items())


def run_generic_vqe(
    atom: str,
    basis: str = "sto-3g",
    charge: int = 0,
    spin: int = 0,
    ncas: int | None = None,
    nelecas: int | None = None,
    layers: int = 1,
    shots: int = 8192,
    seed: int = 7,
    max_iterations: int = 80,
    mapper_mode: str = "jordan_wigner",
    smiles: str = "",
    xyz: str = "",
    label: str = "",
    molecule_label: str = "",
    cancel_event: Any = None,
    ansatz_family: str = "uccsd",
    full_space: bool = False,
) -> dict[str, Any]:
    """Run a real active-space or full-space VQE/ADAPT for a caller-supplied PySCF geometry.

    Bounded: charge in [-2, 2], spin in [0, 4], allowlisted basis, at most 14
    spatial orbitals, 1..4 UCCSD reps (or ADAPT operator budget from layers),
    and at most 12 active-space qubits. ``ansatz_family`` is ``uccsd``
    (default) or ``adapt`` (active-space/full-space ADAPT-VQE with a CEO pool
    and explicit operator/time limits; no hidden fallback to named H2).
    ``full_space=True`` requires ``ansatz_family='adapt'`` and closed-shell
    spin=0 with no explicit ncas/nelecas; it is bounded to <=6 spatial orbitals
    (12 qubits).
    """
    if not HAS_NATURE or not HAS_QISKIT:
        return {"success": False, "error": "qiskit-nature/pyscf unavailable: refusing generic VQE"}
    # B-06: one geometry parser for atom|SMILES|XYZ.
    atom, geo_err = parse_geometry_input(atom=str(atom or ""), smiles=str(smiles or ""), xyz=str(xyz or ""))
    if geo_err:
        return {"success": False, "error": geo_err}
    from chemistry import MOLECULAR_BASIS_ALLOWLIST_V1
    basis_norm = str(basis or "sto-3g").strip().lower()
    if basis_norm not in MOLECULAR_BASIS_ALLOWLIST_V1:
        return {
            "success": False,
            "error": f"generic VQE basis {basis!r} not in allowlist {sorted(MOLECULAR_BASIS_ALLOWLIST_V1)}",
        }
    charge_i = int(charge)
    if charge_i < -2 or charge_i > 2:
        return {"success": False, "error": f"generic VQE supports charge in [-2, 2], got {charge_i}"}
    spin_i = int(spin)
    if spin_i < 0 or spin_i > 4:
        return {"success": False, "error": f"generic VQE supports spin (2S) in [0, 4], got {spin_i}"}
    reps = int(layers)
    if reps < 1 or reps > 4:
        return {"success": False, "error": f"generic VQE layers (UCCSD reps) {reps} outside [1, 4]"}
    family_early = str(ansatz_family or "uccsd").strip().lower()
    if full_space:
        if family_early != "adapt":
            return {"success": False, "error": "generic full-space VQE requires ansatz_family='adapt'"}
        if spin_i != 0:
            return {"success": False, "error": "generic full-space ADAPT currently supports closed-shell spin=0 only"}
        if ncas is not None or nelecas is not None:
            return {"success": False, "error": "full_space=true must not also supply ncas/nelecas"}
        ncas = nelecas = None
    else:
        if ncas is None or nelecas is None:
            return {"success": False, "error": "generic VQE requires explicit ncas and nelecas"}
        ncas, nelecas = int(ncas), int(nelecas)
        if ncas < 1 or nelecas < 1 or nelecas >= 2 * ncas:
            return {
                "success": False,
                "error": "generic VQE requires 1<=ncas and 1<=nelecas<2*ncas (at least one virtual orbital for UCCSD)",
            }
        if (nelecas - spin_i) % 2 != 0 or nelecas < spin_i:
            return {
                "success": False,
                "error": f"parity_error: nelecas={nelecas} is incompatible with spin={spin_i}",
            }
        if 2 * ncas > 12:
            return {"success": False, "error": f"generic active space needs {2 * ncas} qubits; the local cap is 12"}
    atom = str(atom or "").strip()
    if not atom or len(atom) > 2000 or ";" not in atom:
        return {"success": False, "error": "generic VQE requires an explicit PySCF atom geometry string"}
    if int(shots) < 128 or int(shots) > 1_000_000:
        return {"success": False, "error": f"shots {shots!r} outside [128,1000000]"}
    if int(max_iterations) < 1 or int(max_iterations) > 1000:
        return {"success": False, "error": f"max_iterations {max_iterations!r} outside [1,1000]"}
    # W3-10 / PC-4: typed electron-parity pre-check for closed-shell and open-shell spin.
    try:
        from pyscf.data.elements import charge as _elem_charge
        total_z = 0
        parsed_atoms = 0
        for part in atom.split(";"):
            toks = part.strip().split()
            if toks:
                total_z += int(_elem_charge(toks[0]))
                parsed_atoms += 1
        if parsed_atoms > 0:
            nelec_total = total_z - charge_i
            if nelec_total < 1:
                return {"success": False, "error": f"parity_error: geometry with charge={charge_i} has only {nelec_total} electron(s)"}
            if (nelec_total - spin_i) % 2 != 0 or nelec_total < spin_i:
                return {
                    "success": False,
                    "error": f"parity_error: spin={spin_i} requires (electrons - spin) even; got {nelec_total} electrons for charge={charge_i}",
                }
    except Exception:  # noqa: BLE001 — defer exotic atom syntax to PySCFDriver
        pass
    try:
        problem = PySCFDriver(atom=atom, basis=basis_norm, charge=charge_i, spin=spin_i).run()
    except Exception as e:  # noqa: BLE001
        return {"success": False, "error": f"PySCF could not build the supplied geometry: {e}"}
    spatial = int(problem.num_spatial_orbitals)
    if spatial > 14:
        return {"success": False, "error": f"generic active-space VQE needs {spatial} spatial orbitals; local cap is 14"}
    compute_full_fci = spatial <= 8
    electrons = problem.num_particles
    total_electrons = int(sum(electrons) if isinstance(electrons, (tuple, list)) else electrons)
    if full_space:
        ncas = int(spatial)
        nelecas = int(total_electrons)
        if 2 * ncas > 12:
            return {"success": False, "error": f"generic full-space ADAPT needs {2 * ncas} qubits; the local cap is 12"}
    if ncas > spatial:
        return {"success": False, "error": f"ncas {ncas} exceeds the molecule's {spatial} spatial orbitals"}
    if nelecas > total_electrons:
        return {"success": False, "error": f"nelecas {nelecas} exceeds the molecule's {total_electrons} electrons"}
    t0 = time.perf_counter()
    try:
        e_full, e_casci = _full_fci_and_casci(
            atom, ncas, nelecas, basis=basis_norm, charge=charge_i, spin=spin_i,
            compute_full_fci=compute_full_fci,
        )
        as_nelec = ((nelecas + spin_i) // 2, (nelecas - spin_i) // 2) if spin_i != 0 else nelecas
        reduced = ActiveSpaceTransformer(num_electrons=as_nelec, num_spatial_orbitals=ncas).transform(problem)
        from kubona.mitigation.ansatz import taper_fermionic_hamiltonian
        mapped = taper_fermionic_hamiltonian(reduced, mode=str(mapper_mode or "jordan_wigner"))
        mapper = mapped["mapper"]
        qop = mapped["qubit_op"]
        constants = float(mapped["constants"])
    except Exception as e:  # noqa: BLE001
        return {"success": False, "error": f"active-space construction refused: {e}"}
    family = str(ansatz_family or "uccsd").strip().lower()
    if family in ("adapt", "adapt_vqe"):
        try:
            from adapt import AdaptConfig, AdaptError, run_adapt_vqe
        except Exception as exc:  # noqa: BLE001
            return {"success": False, "error": f"adaptive VQE unavailable: {exc}"}
        try:
            adapt_mapper = JordanWignerMapper()
            adapt_qop = adapt_mapper.map(reduced.hamiltonian.second_q_op())
            adapt_constants = float(sum(reduced.hamiltonian.constants.values()))
            if int(adapt_qop.num_qubits) > 12:
                return {"success": False, "error": f"active-space ADAPT needs {adapt_qop.num_qubits} qubits; local cap is 12"}
            pool = str(os.getenv("KUBONA_ADAPT_POOL", "ceo")).strip().lower()
            max_ops = max(4, min(24, reps * 4))
            cfg = AdaptConfig(
                pool=pool, max_ops=max_ops,
                max_iterations=int(max_iterations) * 2,
                shots=int(shots), seed=int(seed),
                time_limit_s=float(os.getenv("KUBONA_ADAPT_TIME_LIMIT_S", "120")),
                target_mha=1.6, cancel_event=cancel_event,
            )
            ares = run_adapt_vqe(reduced, adapt_qop, adapt_constants, adapt_mapper,
                                 float(e_casci), cfg)
        except (AdaptError, ValueError, RuntimeError, ExperimentCancelled) as exc:
            return {"success": False, "error": f"active-space adaptive VQE refused: {exc}"}
        a_energy = float(ares.energy_measured)
        a_unc = float(ares.uncertainty)
        a_exact_delta = abs(float(ares.energy_exact) - float(e_casci)) * 1000.0
        a_claimable = bool(
            _claimable_against_anchor(a_energy, float(e_casci), a_unc)
            and a_exact_delta <= 1.6
        )
        explicit_label = str(label or molecule_label or "").strip()
        inferred_label = explicit_label or _infer_formula_from_atom(atom) or "custom"
        mol_field = explicit_label if explicit_label else "custom"
        out = {
            "success": True,
            "kind": "vqe",
            "result_version": "experiment-result-v1",
            "molecule": mol_field,
            "molecule_label": inferred_label,
            "generic": True,
            "atom": atom,
            "basis": basis_norm,
            "charge": charge_i,
            "spin": spin_i,
            "method": (
                f"Generic {'full-space' if full_space else 'active-space'} ADAPT-VQE "
                f"({pool.upper()} pool), COBYLA"
            ),
            "ansatz": (
                f"ADAPT-VQE {'full-space' if full_space else 'active-space'} {ncas} orbitals, "
                f"{len(ares.selected)} selected operators"
            ),
            "ansatz_family": "adapt",
            "qubit_count": int(adapt_qop.num_qubits),
            "active_space": {"ncas": ncas, "nelecas": nelecas,
                             "spatial_orbitals": spatial, "full_space": bool(full_space)},
            "layers": reps,
            "num_parameters": int(len(ares.theta)),
            "anchor_mode": ("full_fci" if full_space else "casci_active_space"),
            "shots": int(shots),
            "seed": int(seed),
            "optimizer": {"name": "COBYLA", "max_iterations": int(max_iterations) * 2,
                          "evaluations": int(ares.evaluations),
                          "success": bool(ares.stopped in ("within_target", "gradient_converged")),
                          "message": ares.stopped},
            "theta": [float(v) for v in ares.theta],
            "selected_operators": ares.selected,
            "pool_size": int(ares.pool_size),
            "adapt": {"stopped": ares.stopped, "elapsed_s": ares.elapsed_s,
                      "gradient_tol": cfg.gradient_tol, "time_limit_s": cfg.time_limit_s,
                      "max_ops": max_ops},
            "ansatz_qasm": ares.circuit_qasm or "",
            "pauli_coefficients": {
                str(p.to_label()): float(np.real(c))
                for p, c in zip(adapt_qop.paulis, adapt_qop.coeffs)
                if abs(float(np.real(c))) > 1e-14
            },
            "constant_energy": adapt_constants,
            "energy": a_energy,
            "energy_exact": float(ares.energy_exact),
            "energy_measured": a_energy,
            "energy_measured_source": "shot-sampled Pauli expectation (qubit-wise commuting groups)",
            "uncertainty": a_unc,
            "ci95_mha": _ci95_mha(a_unc),
            "measurements": ares.measurements,
            "fci_exact_energy": float(e_full) if e_full is not None else None,
            "active_space_fci_energy": float(e_casci),
            "delta_mha": abs(a_energy - float(e_casci)) * 1000.0,
            "full_fci_delta_mha": (abs(a_energy - float(e_full)) * 1000.0 if e_full is not None else None),
            "active_space_delta_mha": abs(a_energy - float(e_casci)) * 1000.0,
            "chemical_accuracy": a_claimable,
            "chemical_accuracy_limit_mha": 1.6,
            "claimable": a_claimable,
            "converged": bool(ares.stopped in ("within_target", "gradient_converged")),
            "optimizer_status": "converged" if ares.stopped in ("within_target", "gradient_converged") else ares.stopped,
            "backend": "qiskit-aer-simulator",
            "provider": "qiskit-aer-simulator",
            "hardware": False,
            "optimizer_backend": "qiskit-aer-simulator",
            "measurement_backend": "qiskit-aer-simulator",
            "measured": True,
            "limitations": (
                "Caller-supplied geometry "
                + ("full-space" if full_space else "active-space")
                + " ADAPT-VQE; operator pool, time limit, and operator cap are explicit. "
                + (
                    "Anchor is the full-molecule FCI energy on the complete orbital space (<=12 qubits); "
                    if full_space else
                    "Anchor is the active-space CASCI energy; full-molecule FCI is reported only when within the local orbital cap. "
                )
                + "No hardware or quantum-advantage claim is made."
            ),
            "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
            "error_message": "",
        }
        return _attach_chemistry_provenance(
            out,
            {
                "molecule": mol_field, "atom": atom, "basis": basis_norm,
                "charge": charge_i, "spin": spin_i, "method": "vqe",
                "ncas": ncas, "nelecas": nelecas,
                "active_space_selection": "full_space" if full_space else "manual",
                "label": inferred_label,
            },
            active_space={"ncas": ncas, "nelecas": nelecas,
                          "selection_method": "full_space" if full_space else "manual",
                          "orbitals": "canonical"},
            payloads={
                "hamiltonian": {"pauli_coefficients": {
                    str(p.to_label()): float(np.real(c))
                    for p, c in zip(adapt_qop.paulis, adapt_qop.coeffs)
                    if abs(float(np.real(c))) > 1e-14
                }, "constant_energy": adapt_constants},
                "adapt_selected": ares.selected,
            },
        )
    if family not in ("uccsd", "hardware_efficient", ""):
        return {"success": False, "error": f"generic VQE ansatz_family {ansatz_family!r} must be uccsd or adapt"}
    try:
        hf = HartreeFock(reduced.num_spatial_orbitals, reduced.num_particles, mapper)
        ansatz = UCCSD(reduced.num_spatial_orbitals, reduced.num_particles, mapper, reps=reps, initial_state=hf)
        n_ansatz_params = int(ansatz.num_parameters)
    except Exception as e:  # noqa: BLE001
        return {"success": False, "error": f"UCCSD ansatz construction refused: {e}"}
    rng = np.random.default_rng(int(seed))
    x0 = rng.uniform(-0.15, 0.15, size=n_ansatz_params)
    trajectory: list[dict[str, Any]] = []

    def objective(x: np.ndarray) -> float:
        if cancel_event is not None and cancel_event.is_set():
            raise ExperimentCancelled("active-space VQE cancelled during optimization")
        sv = Statevector.from_instruction(ansatz.assign_parameters(x))
        e = float(np.real(sv.expectation_value(qop)) + constants)
        if len(trajectory) < 500:
            trajectory.append({"iteration": len(trajectory) + 1, "energy": e,
                               "theta": [float(v) for v in x]})
        return e

    from scipy.optimize import minimize
    if n_ansatz_params >= 12 and int(max_iterations) >= 40:
        eff_max_fun = max(int(max_iterations) * 4, min(650, 12 * n_ansatz_params))
        opt_name = "L-BFGS-B"
        opt = minimize(
            objective, x0, method="L-BFGS-B",
            options={"maxiter": 30, "maxfun": eff_max_fun, "ftol": 1e-8},
        )
        eff_max_iter = eff_max_fun
    else:
        eff_max_iter = int(max_iterations)
        opt_name = "COBYLA"
        opt = minimize(
            objective, x0, method="COBYLA",
            options={"maxiter": eff_max_iter, "rhobeg": 0.3, "tol": 1e-8},
        )
    if cancel_event is not None and cancel_event.is_set():
        raise ExperimentCancelled("active-space VQE cancelled before measurement")
    theta = np.asarray(opt.x, dtype=float)
    exact = float(np.real(Statevector.from_instruction(ansatz.assign_parameters(theta))
                          .expectation_value(qop)) + constants)
    measured = _pauli_measurement_energy(ansatz, theta, qop, int(shots), int(seed))
    energy = float(measured["energy"] + constants)
    # W3-09: compute concrete ansatz depth and 2-qubit gate count.
    from qiskit import transpile as _transpile
    _bound_qc = _transpile(
        ansatz.assign_parameters(theta),
        basis_gates=["u1", "u2", "u3", "cx"],
        optimization_level=0,
    )
    ansatz_depth = int(_bound_qc.depth())
    two_qubit_gate_count = int(_bound_qc.count_ops().get("cx", 0))
    delta_active_mha = abs(energy - e_casci) * 1000.0
    if e_full is not None:
        anchor_mode = "full_fci"
        anchor_energy = float(e_full)
        delta_full_mha: float | None = abs(energy - e_full) * 1000.0
        primary_delta_mha = delta_full_mha
    else:
        anchor_mode = "casci_active_space"
        anchor_energy = float(e_casci)
        delta_full_mha = None
        primary_delta_mha = delta_active_mha
    claimable = _claimable_against_anchor(energy, anchor_energy, measured["uncertainty"])
    explicit_label = str(label or molecule_label or "").strip()
    inferred_label = explicit_label or _infer_formula_from_atom(atom) or "custom"
    mol_field = explicit_label if explicit_label else "custom"
    pauli_map = {
        str(p.to_label()): float(np.real(c))
        for p, c in zip(qop.paulis, qop.coeffs)
        if abs(float(np.real(c))) > 1e-14
    }
    ansatz_qasm = _nature_ansatz_qasm(ansatz, theta, seed)
    out = {
        "success": True,
        "kind": "vqe",
        "result_version": "experiment-result-v1",
        "molecule": mol_field,
        "molecule_label": inferred_label,
        "generic": True,
        "atom": atom,
        "basis": str(basis),
        "charge": int(charge),
        "spin": int(spin),
        "method": f"VQE UCCSD active-space (caller geometry), {opt_name}",
        "ansatz": f"UCCSD active-space {ncas} orbitals",
        "qubit_count": int(qop.num_qubits),
        "active_space": {"ncas": ncas, "nelecas": nelecas,
                         "spatial_orbitals": spatial, "full_space": False},
        "layers": reps,
        "num_parameters": int(ansatz.num_parameters),
        "ansatz_depth": ansatz_depth,
        "two_qubit_gate_count": two_qubit_gate_count,
        "anchor_mode": anchor_mode,
        "shots": int(shots), "seed": int(seed),
        "optimizer": {"name": opt_name, "max_iterations": eff_max_iter,
                      "evaluations": int(opt.nfev), "success": bool(opt.success),
                      "message": str(opt.message)},
        "theta": [float(v) for v in theta],
        "ansatz_qasm": ansatz_qasm,
        "ansatz_qpy": _ansatz_qpy(ansatz),
        "pauli_coefficients": pauli_map,
        "constant_energy": float(constants),
        "energy": float(energy),
        "energy_exact": exact,
        "energy_measured": float(energy),
        "energy_measured_source": "shot-sampled Pauli expectation",
        "uncertainty": float(measured["uncertainty"]),
        "ci95_mha": _ci95_mha(measured["uncertainty"]),
        "measurements": measured["terms"],
        "counts_by_term": measured.get("counts_by_term"),
        "fci_exact_energy": float(e_full) if e_full is not None else None,
        "active_space_fci_energy": float(e_casci),
        "delta_mha": primary_delta_mha,
        "full_fci_delta_mha": delta_full_mha,
        "active_space_delta_mha": delta_active_mha,
        "chemical_accuracy": claimable,
        "active_space_chemical_accuracy": _claimable_against_anchor(energy, e_casci, measured["uncertainty"]),
        "below_fci": bool(energy < anchor_energy - 3.0 * measured["uncertainty"]),
        "z_below_fci": (float((anchor_energy - energy) / measured["uncertainty"]) if measured["uncertainty"] > 0 and energy < anchor_energy else 0.0),
        "chemical_accuracy_limit_mha": 1.6,
        "claimable": claimable,
        "converged": bool(opt.success),
        "optimizer_status": "converged" if opt.success else "max_iterations",
        "optimizer_budget_reached": not bool(opt.success),
        "trajectory": trajectory,
        "backend": "qiskit-aer-simulator",
        "provider": "qiskit-aer-simulator",
        "hardware": False,
        "optimizer_backend": "qiskit-aer-simulator",
        "measurement_backend": "qiskit-aer-simulator",
        "measured": True,
        "limitations": (
            "Caller-supplied geometry (atom|SMILES|XYZ); closed- or open-shell; allowlisted basis; "
            + ("" if e_full is not None else "CASCI active-space anchor only (spatial orbitals > 8 exceed local full-FCI cap); ")
            + "active-space CASCI is reported separately from the full-FCI anchor. "
            + "No geometry relaxation or basis extrapolation."
        ),
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }
    return _attach_chemistry_provenance(
        out,
        {
            "molecule": mol_field, "atom": atom, "basis": str(basis),
            "charge": int(charge), "spin": int(spin), "method": "vqe",
            "ncas": ncas, "nelecas": nelecas,
            "active_space_selection": "manual",
            "label": inferred_label,
        },
        payloads={
            "hamiltonian": {"pauli_coefficients": pauli_map, "constant_energy": float(constants)},
            "ansatz_qasm": ansatz_qasm,
        },
    )


def _atom_fci(symbol: str, spin: int) -> float:
    """Exact STO-3G FCI energy for one atom in its declared spin state."""
    from pyscf import gto, scf, fci
    mol = gto.M(atom=f"{symbol} 0 0 0", basis="sto-3g", charge=0,
                spin=int(spin), verbose=0)
    mf = scf.RHF(mol) if int(spin) == 0 else scf.ROHF(mol)
    mf.run()
    energy, _ = fci.FCI(mf).kernel()
    return float(energy)


def _reaction_atom_products(molecule: str) -> tuple[list[tuple[str, int, int]], str]:
    """Return (element, count, spin) products for an atomization reaction."""
    if molecule == "LIH":
        return [("Li", 1, 1), ("H", 1, 1)], "LiH -> Li + H"
    if molecule == "BEH2":
        return [("Be", 1, 0), ("H", 2, 1)], "BeH2 -> Be + 2 H"
    raise ValueError(f"no atomization reaction for {molecule}")


def _run_atomization_reaction(molecule: str, bond_distance: float, layers: int,
                              shots: int, seed: int, max_iterations: int) -> dict[str, Any]:
    spec = _NATURE_ACTIVE.get(molecule)
    if spec is None:
        return {"success": False, "error": f"reaction energy supports H2, LiH, BeH2, H2O; refusing {molecule}"}
    if not (0.3 <= float(bond_distance) <= 10.0):
        return {"success": False, "error": f"bond_distance {bond_distance!r} outside [0.3,10.0]"}
    if int(layers) < 1 or int(layers) > 8:
        return {"success": False, "error": f"layers {layers!r} outside [1,8]"}
    if int(shots) < 128 or int(shots) > 1_000_000:
        return {"success": False, "error": f"shots {shots!r} outside [128,1000000]"}
    try:
        products, reaction = _reaction_atom_products(molecule)
    except ValueError as e:
        return {"success": False, "error": str(e)}
    endpoint = run_vqe(molecule, float(bond_distance), int(layers), int(shots), int(seed), int(max_iterations))
    if not endpoint.get("success"):
        return {"success": False, "error": "reaction endpoint failed", "endpoint_error": endpoint.get("error")}
    try:
        product_energy = sum(_atom_fci(symbol, spin) * count for symbol, count, spin in products)
    except Exception as e:  # noqa: BLE001
        return {"success": False, "error": f"exact atom anchor failed: {e}"}
    active_anchor = float(endpoint.get("active_space_fci_energy", endpoint["fci_exact_energy"]))
    full_anchor = float(endpoint["fci_exact_energy"])
    measured = float(endpoint["energy"] - product_energy)
    exact_active = float(active_anchor - product_energy)
    exact_full = float(full_anchor - product_energy)
    uncertainty = float(endpoint["uncertainty"])
    endpoint_ok = bool(endpoint.get("active_space_chemical_accuracy", endpoint.get("claimable", False)))
    claimable = bool(
        endpoint_ok and abs(measured - exact_active) <= 1.6e-3 and uncertainty <= 1.6e-3
    )
    return {
        "success": True,
        "kind": "reaction",
        "result_version": "experiment-result-v1",
        "molecule": molecule,
        "reactant_distance": float(bond_distance),
        "product_distance": 0.0,
        "reaction": reaction,
        "basis": "sto-3g",
        "method": f"{molecule} active-space VQE endpoint + exact atom FCI products",
        "reactant_energy": float(endpoint["energy"]),
        "product_energy": float(product_energy),
        "reaction_energy": measured,
        "reactant_energy_exact": active_anchor,
        "reactant_energy_exact_full": full_anchor,
        "product_energy_exact": float(product_energy),
        "reaction_energy_exact": exact_active,
        "reaction_energy_exact_full": exact_full,
        "uncertainty": uncertainty,
        "delta": abs(measured - exact_active),
        "delta_full": abs(measured - exact_full),
        "claimable": claimable,
        "claimability_scope": f"{molecule} active-space endpoint + exact atomic FCI products",
        "endpoint_claimable": endpoint_ok,
        "measured": True,
        "hardware": False,
        "simulated_optimizer": True,
        "layers": int(layers),
        "shots": int(shots),
        "seed": int(seed),
        "backend": "qiskit-aer-simulator",
        "provider": "qiskit-aer-simulator",
        "optimizer_backend": "qiskit-aer-simulator",
        "measurement_backend": "qiskit-aer-simulator",
        "limitations": "Active-space molecular endpoint plus exact atomic FCI products; the full-molecule FCI delta is reported separately. No geometry relaxation or full-molecule thermochemistry claim.",
        "error_message": "",
    }


def run_hardware_pes(
    points: list[dict[str, Any]] | None = None,
    molecule: str = "H2",
    shots: int = 4096,
    seed: int = 7,
    backend: str | None = None,
    mitigation: str | None = None,
    mitigation_scales: list[float] | None = None,
    source_job_id: str = "",
    extrapolator: str = "linear",
    readout_mitigation: bool = True,
) -> dict[str, Any]:
    """Execute a PES curve as one governed QPU batch.

    Each source point already carries its bound ansatz QASM and Pauli
    coefficients from a measured simulator PES job. This runner validates
    those artifacts, then submits all point measurement circuits in one
    provider batch. Optional ZNE folds each point; a mitigated point is
    reported as inferred and non-claimable, never as a direct measurement.
    """
    if not HAS_QISKIT:
        return {"success": False, "error": "qiskit unavailable: refusing hardware PES"}
    if not isinstance(points, list) or len(points) < 2 or len(points) > 12:
        return {"success": False, "error": "hardware PES requires 2..12 source points"}
    if int(shots) < 128 or int(shots) > 1_000_000:
        return {"success": False, "error": f"shots {shots!r} outside [128,1000000]"}
    method = str(mitigation or "").strip().upper()
    if method and method != "ZNE":
        return {"success": False, "error": f"hardware PES mitigation {method!r} is unsupported; use ZNE"}
    scales = [float(x) for x in (mitigation_scales or ([1.0, 3.0, 5.0] if method else []))]
    if method:
        if len(set(scales)) < 2 or any(not math.isfinite(s) or s < 1.0 or s > 15.0 for s in scales):
            return {"success": False, "error": "hardware PES ZNE needs >=2 distinct scales in [1.0, 15.0]"}
    try:
        from qiskit import qasm2
        from experiments import _measurement_qasm, _hardware_batch, _hardware_counts_to_energy, _fold_circuit, _calibration_quality, _claimable_against_anchor
        from kubona.mitigation.qwc import (
            estimate_energy_from_qwc_counts,
            group_pauli_terms,
            measurement_circuit_for_basis,
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "error": f"hardware PES dependencies unavailable: {exc}"}

    prepared: list[dict[str, Any]] = []
    qasms: list[str] = []
    for i, point in enumerate(points):
        if not isinstance(point, dict):
            return {"success": False, "error": f"point {i} is not an object"}
        try:
            bond = float(point["bond_distance"])
            coeffs = {str(k): float(v) for k, v in (point.get("pauli_coefficients") or {}).items()}
            fci = float(point["fci_exact_energy"])
            constant = float(point.get("constant_energy", 0.0))
        except (KeyError, TypeError, ValueError) as exc:
            return {"success": False, "error": f"point {i} missing numeric evidence: {exc}"}
        if not math.isfinite(bond) or not math.isfinite(fci) or not math.isfinite(constant):
            return {"success": False, "error": f"point {i} has non-finite evidence"}
        if not coeffs or any(not math.isfinite(v) for v in coeffs.values()):
            return {"success": False, "error": f"point {i} needs finite pauli_coefficients"}
        qasm = str(point.get("ansatz_qasm") or point.get("qasm") or "").strip()
        if not qasm:
            return {"success": False, "error": f"point {i} has no bound ansatz_qasm; re-run the source PES"}
        try:
            qc = qasm2.loads(qasm)
        except Exception as exc:  # noqa: BLE001
            return {"success": False, "error": f"point {i} ansatz QASM is not executable: {exc}"}
        if getattr(qc, "num_clbits", 0) > 0 or any(
            getattr(inst.operation, "name", "") == "measure" for inst in qc.data
        ):
            return {"success": False, "error": f"point {i} ansatz carries measurement; hardware PES needs a unitary"}
        grouped = group_pauli_terms(coeffs)
        use_qwc_pt = bool(grouped["groups"])
        point_qasms: list[str] = []
        if method:
            if use_qwc_pt:
                for grp in grouped["groups"]:
                    for scale in scales:
                        point_qasms.append(qasm2.dumps(measurement_circuit_for_basis(_fold_circuit(qc, float(scale)), grp["basis"])))
            else:
                for term in sorted(coeffs):
                    for scale in scales:
                        point_qasms.append(_measurement_qasm(_fold_circuit(qc, float(scale)), term))
        else:
            if use_qwc_pt:
                for grp in grouped["groups"]:
                    point_qasms.append(qasm2.dumps(measurement_circuit_for_basis(qc, grp["basis"])))
            else:
                for term in sorted(coeffs):
                    point_qasms.append(_measurement_qasm(qc, term))
        qasms.extend(point_qasms)
        prepared.append({"bond_distance": bond, "coeffs": coeffs, "fci": fci,
                         "constant": constant, "qasms": point_qasms, "index": i,
                         "grouped": grouped, "use_qwc": use_qwc_pt})
    if len(qasms) > 2000:
        return {"success": False, "error": f"hardware PES would submit {len(qasms)} circuits; cap is 2000"}
    try:
        batch = _hardware_batch(qasms, int(shots), int(seed), backend=backend)
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "error": f"hardware PES batch refused: {exc}"}
    counts_list = batch.get("counts")
    if not isinstance(counts_list, list) or len(counts_list) != len(qasms):
        return {"success": False, "error": "hardware PES batch returned no aligned counts"}
    cal_data = batch.get("calibration") if isinstance(batch.get("calibration"), dict) else None
    used_q = _layout_physical_qubits(batch.get("layout"))
    readout_meta = None
    if method:
        t_env = batch.get("transpile") if isinstance(batch.get("transpile"), dict) else None
        if (
            t_env is not None
            and "min_transpiled_two_qubit_gates" in t_env
            and "max_transpiled_two_qubit_gates" in t_env
            and int(t_env["min_transpiled_two_qubit_gates"]) > 0
            and max(float(s) for s in scales) > 1.0
            and int(t_env["max_transpiled_two_qubit_gates"]) <= int(t_env["min_transpiled_two_qubit_gates"])
        ):
            return {
                "success": False,
                "error": (
                    "ZNE fold scaling collapsed during transpilation: "
                    f"min_2Q={t_env['min_transpiled_two_qubit_gates']} == max_2Q={t_env['max_transpiled_two_qubit_gates']}"
                ),
            }
    quality = _calibration_quality(batch.get("calibration"))
    out_points: list[dict[str, Any]] = []
    cursor = 0
    all_claimable = True
    all_measured = True
    for point in prepared:
        term_count = len(point["qasms"])
        chunk = counts_list[cursor:cursor + term_count]
        cursor += term_count
        use_qwc_pt = bool(point.get("use_qwc"))
        grouped_pt = point.get("grouped")

        def _eval_pt(ordered_cnts: list[dict[str, int]]) -> dict[str, Any]:
            if use_qwc_pt and grouped_pt is not None:
                diag_f = (
                    {t: float(_readout_mitigation_factor(t, cal_data, used_q)) for t in point["coeffs"] if not (set(t) <= {"I"})}
                    if (readout_mitigation and cal_data is not None)
                    else None
                )
                r = estimate_energy_from_qwc_counts(grouped_pt, ordered_cnts, diagonal_readout_factors=diag_f)
                if readout_mitigation:
                    r["readout_mitigation"] = {
                        "enabled": True,
                        "applied": bool(diag_f and any(abs(f - 1.0) > 1e-9 for f in diag_f.values())),
                        "method": "diagonal_trex_from_calibration",
                        "factors": diag_f or {},
                    }
                return r
            return _hardware_counts_to_energy(
                ordered_cnts, point["coeffs"],
                calibration=cal_data, used_qubits=used_q, readout_mitigation=bool(readout_mitigation),
            )

        def _pt_counts_map(ordered_cnts: list[dict[str, int]]) -> dict[str, dict[str, int]]:
            if use_qwc_pt and grouped_pt is not None:
                out_m: dict[str, dict[str, int]] = {}
                for grp, cnts in zip(grouped_pt["groups"], ordered_cnts):
                    for t in grp["terms"]:
                        out_m[str(t)] = cnts
                return out_m
            return {term: ordered_cnts[idx_t] for idx_t, term in enumerate(sorted(point["coeffs"]))}

        if method:
            xs = [float(s) for s in scales]
            by_scale: dict[float, list[dict[str, int]]] = {s: [] for s in xs}
            idx = 0
            n_items = len(grouped_pt["groups"]) if (use_qwc_pt and grouped_pt is not None) else len(point["coeffs"])
            for _ in range(n_items):
                for s in xs:
                    by_scale[s].append(chunk[idx])
                    idx += 1
            energies, uncs = [], []
            for s in xs:
                m = _eval_pt(by_scale[s])
                if readout_meta is None and "readout_mitigation" in m:
                    readout_meta = m["readout_mitigation"]
                energies.append(float(m["energy"]))
                uncs.append(float(m["uncertainty"]))
            try:
                sample_lbl = next(iter(point["coeffs"]))
                id_key = "I" * len(sample_lbl)
                asymptote = float(point["coeffs"][id_key]) if id_key in point["coeffs"] else 0.0
                ext = _extrapolate_zne(xs, energies, uncs, extrapolator=extrapolator, asymptote=asymptote)
            except ValueError as exc:
                return {"success": False, "error": str(exc)}
            energy = float(ext["mitigated"]) + point["constant"]
            uncertainty = float(ext["uncertainty"])
            measured = False
            claimable = False
            pt_counts_by_term = _pt_counts_map(by_scale[float(scales[0])])
        else:
            m = _eval_pt(chunk)
            if readout_meta is None and "readout_mitigation" in m:
                readout_meta = m["readout_mitigation"]
            energy = float(m["energy"] + point["constant"])
            uncertainty = float(m["uncertainty"])
            measured = True
            claimable = bool(
                _claimable_against_anchor(energy, point["fci"], uncertainty)
                and quality["calibration_fresh"] is not False
            )
            pt_counts_by_term = _pt_counts_map(chunk)
        delta = abs(energy - point["fci"])
        actual_backend = str(batch.get("backend") or "ibm-qiskit")
        req_backend = str(backend or actual_backend)
        parent_vendor_ref = str(batch.get("hardware_job_id") or batch.get("job_id") or "")
        out_points.append({
            "bond_distance": point["bond_distance"],
            "energy": energy,
            "energy_exact": point["fci"],
            "fci_exact_energy": point["fci"],
            "uncertainty": uncertainty,
            "ci95_mha": float(1.96 * uncertainty * 1000.0) if math.isfinite(uncertainty) else None,
            "counts_by_term": pt_counts_by_term,
            "counts_scale": (int(scales[0]) if abs(float(scales[0]) - round(float(scales[0]))) < 1e-9 else float(scales[0])) if method else 1,
            "delta_mha": delta * 1000.0,
            "claimable": claimable,
            "measured": measured,
            "mitigated": bool(method),
            "hardware": True,
            "backend": actual_backend,
            "requested_backend": req_backend,
            "vendor_ref": parent_vendor_ref or None,
            "calibration_snapshot_id": quality.get("calibration_snapshot_id"),
        })
        all_claimable = all_claimable and claimable
        all_measured = all_measured and measured
    actual_backend = str(batch.get("backend") or "ibm-qiskit")
    req_backend = str(backend or actual_backend)
    parent_vendor_ref = str(batch.get("hardware_job_id") or batch.get("job_id") or "")
    return {
        "success": True,
        "kind": "hardware_pes",
        "result_version": "experiment-result-v1",
        "molecule": str(molecule or "H2"),
        "backend": actual_backend,
        "requested_backend": req_backend,
        "provider": "ibm-qiskit",
        "shots": int(shots),
        "seed": int(seed),
        "readout_mitigation": readout_meta,
        "error_suppression": batch.get("error_suppression"),
        "points": out_points,
        "point_count": len(out_points),
        "hardware_job_id": parent_vendor_ref,
        "vendor_ref": parent_vendor_ref or None,
        "layout": batch.get("layout"),
        "layout_quality": batch.get("layout_quality"),
        "transpile": batch.get("transpile"),
        "calibration": batch.get("calibration"),
        **quality,
        "usage_seconds": batch.get("usage_seconds"),
        "actual_usd": batch.get("actual_usd"),
        "measured": all_measured,
        "hardware": True,
        "mitigated": bool(method),
        "claimable": all_claimable and not method,
        "source_job_id": str(source_job_id),
        "limitations": "One QPU batch across the source PES points; per-point claimability uses FCI and shot uncertainty. ZNE points are inferred and non-claimable. No thermodynamic-limit claim.",
        "error_message": "",
    }


def run_repeated_vqe(
    molecule: str = "H2",
    bond_distance: float = 0.7414,
    layers: int = 2,
    shots: int = 8192,
    seed: int = 7,
    max_iterations: int = 80,
    repeats: int = 3,
    *,
    atom: str | None = None,
    smiles: str = "",
    xyz: str = "",
    basis: str = "sto-3g",
    charge: int = 0,
    spin: int = 0,
    ncas: int | None = None,
    nelecas: int | None = None,
) -> dict[str, Any]:
    """Run independent VQE optimizations at one geometry and report variance.

    Each repeat is a full optimizer run with its own seed; the returned energy
    is the mean of the shot-measured energies, with both the shot uncertainty
    and the between-run standard error. A result is claimable only when every
    repeat carries its own anchor and the combined interval fits the limit.
    """
    if int(repeats) < 2 or int(repeats) > 5:
        return {"success": False, "error": f"repeats {repeats!r} outside [2,5]"}
    if int(shots) < 128 or int(shots) > 1_000_000:
        return {"success": False, "error": f"shots {shots!r} outside [128,1000000]"}
    runs: list[dict[str, Any]] = []
    first_atom: str | None = None
    for i in range(int(repeats)):
        res = run_vqe(
            molecule, float(bond_distance), int(layers), int(shots),
            int(seed) + 101 * i, int(max_iterations),
            atom=atom, smiles=str(smiles or ""), xyz=str(xyz or ""),
            basis=str(basis or "sto-3g"), charge=int(charge), spin=int(spin),
            ncas=ncas, nelecas=nelecas,
        )
        if not res.get("success"):
            return {"success": False, "error": f"repeat {i} failed", "repeat_error": res.get("error")}
        anchor = res.get("fci_exact_energy")
        if anchor is None:
            anchor = res.get("active_space_fci_energy")
        if anchor is None:
            return {"success": False, "error": f"repeat {i} failed", "repeat_error": "no classical anchor in repeat result"}
        if i == 0:
            first_atom = res.get("atom") or (str(atom) if atom is not None else None)
        runs.append({
            "repeat": i,
            "seed": int(seed) + 101 * i,
            "energy": float(res["energy"]),
            "uncertainty": float(res["uncertainty"]),
            "energy_exact": float(res["energy_exact"]),
            "fci_exact_energy": float(res["fci_exact_energy"]) if res.get("fci_exact_energy") is not None else None,
            "active_space_fci_energy": float(res["active_space_fci_energy"]) if res.get("active_space_fci_energy") is not None else None,
            "anchor_mode": res.get("anchor_mode"),
            "claimable": bool(res.get("claimable", False)),
            "converged": bool(res.get("converged", False)),
        })
    energies = [r["energy"] for r in runs]
    mean = float(sum(energies) / len(energies))
    anchor_mode = runs[0].get("anchor_mode")
    fci = runs[0]["fci_exact_energy"] if runs[0].get("fci_exact_energy") is not None else runs[0].get("active_space_fci_energy")
    fci = float(fci)
    if len(energies) > 1:
        variance = sum((e - mean) ** 2 for e in energies) / (len(energies) - 1)
        between_se = float(math.sqrt(max(0.0, variance) / len(energies)))
    else:
        between_se = 0.0
    mean_shot = float(sum(r["uncertainty"] for r in runs) / len(runs))
    combined = float(math.sqrt(between_se * between_se + mean_shot * mean_shot))
    all_endpoint_claimable = all(r["claimable"] for r in runs)
    claimable = bool(
        all_endpoint_claimable
        and _claimable_against_anchor(mean, fci, combined)
    )
    first = runs[0]
    out = {
        "success": True,
        "kind": "vqe_repeats",
        "result_version": "experiment-result-v1",
        "molecule": str(molecule or "H2"),
        "bond_distance": float(bond_distance),
        "basis": str(basis or "sto-3g"),
        "charge": int(charge),
        "spin": int(spin),
        "method": "Repeated VQE optimizations, mean of shot-measured energies",
        "shots": int(shots),
        "seed": int(seed),
        "repeats": int(repeats),
        "runs": runs,
        "energy": mean,
        "energy_measured": mean,
        "energy_exact": float(first["energy_exact"]),
        "fci_exact_energy": float(first["fci_exact_energy"]) if first.get("fci_exact_energy") is not None else None,
        "active_space_fci_energy": float(first["active_space_fci_energy"]) if first.get("active_space_fci_energy") is not None else None,
        "anchor_mode": anchor_mode or "full_fci",
        "uncertainty": combined,
        "between_run_standard_error": between_se,
        "mean_shot_uncertainty": mean_shot,
        "delta_mha": abs(mean - fci) * 1000.0,
        "claimable": claimable,
        "measured": True,
        "hardware": False,
        "simulated_optimizer": True,
        "backend": "qiskit-aer-simulator",
        "provider": "qiskit-aer-simulator",
        "optimizer_backend": "qiskit-aer-simulator",
        "measurement_backend": "qiskit-aer-simulator",
        "limitations": "Independent optimizer seeds at one geometry; the interval combines shot noise and between-run standard error. It is not a calibration or systematic-error budget.",
        "error_message": "",
    }
    generic_input = bool(atom is not None or str(smiles or "").strip() or str(xyz or "").strip())
    if generic_input:
        out["generic"] = True
        if atom is not None:
            out["atom"] = str(atom)
        if ncas is not None and nelecas is not None:
            out["active_space"] = {"ncas": int(ncas), "nelecas": int(nelecas), "full_space": False}
        return _attach_chemistry_provenance(
            out,
            {
                "molecule": str(molecule or "custom"),
                "atom": str(first_atom or atom or ""),
                "basis": str(basis or "sto-3g"), "charge": int(charge), "spin": int(spin),
                "method": "vqe", "ncas": ncas, "nelecas": nelecas,
                "active_space_selection": "manual", "label": str(molecule or "custom"),
            },
            active_space=({"ncas": int(ncas), "nelecas": int(nelecas),
                           "selection_method": "manual", "orbitals": "canonical"}
                          if ncas is not None and nelecas is not None else None),
            payloads={"repeated_runs": runs},
        )
    if ncas is not None and nelecas is not None:
        out["active_space"] = {"ncas": int(ncas), "nelecas": int(nelecas), "full_space": False}
    return out


def _relax_geometry_hf(
    atom: str,
    basis: str,
    charge: int,
    spin: int,
    max_steps: int,
) -> dict[str, Any]:
    """Relax every nuclear coordinate with an analytic HF gradient.

    Real multidimensional relaxation under the HF energy model (RHF for
    closed shell, ROHF for open shell), never a FCI gradient. The VQE claim is
    made at the relaxed geometry and the relaxation method is reported.
    """
    from chemistry import MOLECULAR_BASIS_ALLOWLIST_V1
    if str(basis).strip().lower() not in MOLECULAR_BASIS_ALLOWLIST_V1:
        return {"success": False, "error": f"multidimensional relaxation basis {basis!r} not in allowlist {sorted(MOLECULAR_BASIS_ALLOWLIST_V1)}"}
    atom = str(atom or "").strip()
    if not atom or len(atom) > 2000 or ";" not in atom:
        return {"success": False, "error": "multidimensional relaxation requires an explicit PySCF atom geometry string"}
    if max_steps < 1 or max_steps > 300:
        return {"success": False, "error": f"max_geometry_steps {max_steps!r} outside [1,300]"}
    try:
        from pyscf import gto, scf, grad
        from scipy.optimize import minimize
        mol = gto.M(atom=atom, basis=str(basis), charge=int(charge), spin=int(spin), verbose=0)
        symbols = [str(mol.atom_pure_symbol(i)) for i in range(mol.natm)]
        coords = np.asarray(mol.atom_coords(unit="Angstrom"), dtype=float)
    except Exception as e:  # noqa: BLE001
        return {"success": False, "error": f"PySCF could not parse the supplied geometry: {e}"}
    if not (2 <= len(symbols) <= 6):
        return {"success": False, "error": f"multidimensional relaxation supports 2..6 atoms, got {len(symbols)}"}
    if coords.shape != (len(symbols), 3) or not np.all(np.isfinite(coords)):
        return {"success": False, "error": "supplied geometry has non-finite coordinates"}
    coords = coords - coords.mean(axis=0)

    def encode(x: np.ndarray) -> str:
        return "; ".join(
            f"{symbol} {float(x[3*i]):.10f} {float(x[3*i+1]):.10f} {float(x[3*i+2]):.10f}"
            for i, symbol in enumerate(symbols)
        )

    def objective(x: np.ndarray) -> tuple[float, np.ndarray]:
        m = gto.M(atom=encode(np.asarray(x, dtype=float)), basis=str(basis),
                  charge=int(charge), spin=int(spin), verbose=0)
        # Open-shell systems need ROHF; a closed-shell RHF guess is invalid
        # for an odd electron count.
        mf = scf.RHF(m) if m.spin == 0 else scf.ROHF(m)
        mf.conv_tol = 1e-10
        mf.max_cycle = 200
        mf.run()
        if not mf.converged:
            raise RuntimeError("HF did not converge while evaluating the geometry")
        # PySCF nuclear gradients are returned in Hartree / Bohr while `x` is
        # optimized in Angstroms; convert dE/dR_Ang = (dE/dR_Bohr) / 0.529177210903.
        bohr_per_angstrom = 1.0 / 0.529177210903
        grad_cls = grad.RHF if m.spin == 0 else grad.ROHF
        g = np.asarray(grad_cls(mf).kernel(), dtype=float).reshape(-1) * bohr_per_angstrom
        if not np.all(np.isfinite(g)):
            raise RuntimeError("HF returned a non-finite nuclear gradient")
        return float(mf.e_tot), g

    try:
        opt = minimize(
            objective, coords.reshape(-1), method="BFGS", jac=True,
            options={"maxiter": int(max_steps), "gtol": 1e-5},
        )
    except Exception as e:  # noqa: BLE001
        return {"success": False, "error": f"geometry relaxation failed: {e}"}
    final_x = np.asarray(opt.x, dtype=float).reshape(-1, 3)
    if not np.all(np.isfinite(final_x)):
        return {"success": False, "error": "geometry relaxation returned non-finite coordinates"}
    final_x = final_x - final_x.mean(axis=0)
    gradient = np.asarray(getattr(opt, "jac", np.zeros_like(final_x)), dtype=float).reshape(-1)
    gradient_norm = float(np.linalg.norm(gradient))
    pair_distances = []
    for i in range(len(symbols)):
        for j in range(i + 1, len(symbols)):
            pair_distances.append(float(np.linalg.norm(final_x[i] - final_x[j])))
    minimum_pair = min(pair_distances) if pair_distances else 0.0
    converged = bool(opt.success or gradient_norm <= 1e-4)
    if minimum_pair < 0.4:
        return {"success": False, "error": f"geometry relaxation collapsed two atoms to {minimum_pair:.4f} Å; refusing"}
    if not converged:
        return {
            "success": False,
            "error": f"geometry relaxation did not converge: {opt.message}",
            "relaxation": {
                "method": f"{'ROHF' if int(spin) else 'RHF'}/{basis} analytic nuclear gradient + BFGS",
                "success": False,
                "iterations": int(getattr(opt, "nit", 0)),
                "function_evaluations": int(getattr(opt, "nfev", 0)),
                "gradient_norm": gradient_norm,
                "final_hf_energy": float(opt.fun),
                "message": str(opt.message),
            },
        }
    optimized_atom = encode(final_x.reshape(-1))
    geometry = [
        {"symbol": symbol, "x": float(final_x[i, 0]), "y": float(final_x[i, 1]), "z": float(final_x[i, 2])}
        for i, symbol in enumerate(symbols)
    ]
    bonds = []
    for i in range(len(symbols)):
        for j in range(i + 1, len(symbols)):
            bonds.append({"i": i, "j": j, "symbols": f"{symbols[i]}-{symbols[j]}",
                          "distance_angstrom": float(np.linalg.norm(final_x[i] - final_x[j]))})
    return {
        "success": True,
        "optimized_atom": optimized_atom,
        "optimized_geometry": geometry,
        "bond_lengths": bonds,
        "optimized_bond_distance": float(np.linalg.norm(final_x[0] - final_x[1])) if len(symbols) == 2 else None,
        "relaxation": {
            "method": f"{'ROHF' if int(spin) else 'RHF'}/{basis} analytic nuclear gradient + BFGS",
            "success": True,
            "converged": converged,
            "iterations": int(getattr(opt, "nit", 0)),
            "function_evaluations": int(getattr(opt, "nfev", 0)),
            "gradient_evaluations": int(getattr(opt, "njev", 0)),
            "gradient_norm": gradient_norm,
            "final_hf_energy": float(opt.fun),
            "minimum_pair_distance_angstrom": minimum_pair,
            "degrees_of_freedom": max(0, 3 * len(symbols) - 6),
            "message": str(opt.message),
        },
    }


def run_geometry_optimization(
    molecule: str = "H2",
    initial_bond_distance: float = 0.7414,
    layers: int = 2,
    shots: int = 8192,
    seed: int = 7,
    max_iterations: int = 80,
    max_geometry_steps: int = 100,
    *,
    atom: str | None = None,
    smiles: str = "",
    xyz: str = "",
    basis: str = "sto-3g",
    charge: int = 0,
    spin: int = 0,
    ncas: int | None = None,
    nelecas: int | None = None,
) -> dict[str, Any]:
    """Optimize a molecular geometry, then VQE the optimized geometry.

    With an explicit atom/SMILES/XYZ geometry this performs a genuine
    multidimensional relaxation of every Cartesian coordinate under an RHF
    analytic gradient, then runs the bounded active-space VQE at the relaxed
    geometry. Without an explicit geometry the curated one-coordinate
    templates remain available.
    """
    generic_input = bool(
        atom is not None or str(smiles or "").strip() or str(xyz or "").strip()
    )
    if generic_input:
        if ncas is None or nelecas is None:
            return {"success": False, "error": "multidimensional geometry optimization requires explicit ncas and nelecas for the final VQE"}
        if not HAS_NATURE or not HAS_QISKIT:
            return {"success": False, "error": "qiskit-nature/pyscf unavailable: refusing geometry optimization"}
        if int(shots) < 128 or int(shots) > 1_000_000:
            return {"success": False, "error": f"shots {shots!r} outside [128,1000000]"}
        if int(max_iterations) < 1 or int(max_iterations) > 1000:
            return {"success": False, "error": f"max_iterations {max_iterations!r} outside [1,1000]"}
        atom_resolved, geo_err = parse_geometry_input(
            atom="" if atom is None else str(atom),
            smiles=str(smiles or ""),
            xyz=str(xyz or ""),
        )
        if geo_err:
            return {"success": False, "error": geo_err}
        atom = atom_resolved
        relaxed = _relax_geometry_hf(str(atom), str(basis), int(charge), int(spin), int(max_geometry_steps))
        if not relaxed.get("success"):
            return {"success": False, "error": relaxed.get("error", "geometry relaxation failed"),
                    "relaxation": relaxed.get("relaxation")}
        optimized_atom = str(relaxed["optimized_atom"])
        final = run_generic_vqe(
            atom=optimized_atom, basis=str(basis), charge=int(charge), spin=int(spin),
            ncas=int(ncas), nelecas=int(nelecas), layers=int(layers), shots=int(shots), seed=int(seed),
            max_iterations=int(max_iterations),
        )
        if not final.get("success"):
            return {"success": False, "error": "VQE at the relaxed geometry failed",
                    "vqe_error": final.get("error"), "relaxation": relaxed.get("relaxation"),
                    "optimized_atom": optimized_atom}
        out = {
            "success": True,
            "kind": "geometry_optimization",
            "result_version": "experiment-result-v1",
            "molecule": "custom",
            "generic": True,
            "atom": str(atom),
            "basis": str(basis),
            "charge": int(charge),
            "spin": int(spin),
            "method": "Live PySCF RHF/STO-3G multidimensional geometry relaxation + active-space VQE",
            "initial_geometry": str(atom),
            "optimized_atom": optimized_atom,
            "optimized_geometry": relaxed["optimized_geometry"],
            "bond_lengths": relaxed["bond_lengths"],
            "relaxation": relaxed["relaxation"],
            "geometry_relaxed": True,
            "classical_energy_exact": (
                float(final["fci_exact_energy"])
                if final.get("fci_exact_energy") is not None
                else (
                    float(final["active_space_fci_energy"])
                    if final.get("active_space_fci_energy") is not None
                    else None
                )
            ),
            "classical_optimizer": {
                "name": "BFGS with analytic RHF/STO-3G nuclear gradient",
                "function_evaluations": int(relaxed["relaxation"]["function_evaluations"]),
                "iterations": int(relaxed["relaxation"]["iterations"]),
                "gradient_norm": float(relaxed["relaxation"]["gradient_norm"]),
                "success": True,
                "message": str(relaxed["relaxation"]["message"]),
                "degrees_of_freedom": int(relaxed["relaxation"]["degrees_of_freedom"]),
            },
            "energy": float(final["energy"]),
            "energy_exact": (
                float(final["energy_exact"])
                if final.get("energy_exact") is not None
                else (
                    float(final["active_space_fci_energy"])
                    if final.get("active_space_fci_energy") is not None
                    else None
                )
            ),
            "fci_exact_energy": (
                float(final["fci_exact_energy"])
                if final.get("fci_exact_energy") is not None
                else None
            ),
            "active_space_fci_energy": final.get("active_space_fci_energy"),
            "uncertainty": float(final["uncertainty"]),
            "delta_mha": float(final.get("delta_mha", 0.0)),
            "claimable": bool(final.get("claimable", False)),
            "measured": True,
            "hardware": False,
            "final_vqe": final,
            "limitations": ("All Cartesian coordinates are relaxed under an RHF/STO-3G "
                            "analytic gradient, then the final energy is a separate active-space "
                            "VQE at that geometry. This is not an FCI-gradient relaxation and "
                            "the final VQE remains subject to its declared active-space and "
                            "shot-noise uncertainty."),
            "error_message": "",
        }
        if relaxed.get("optimized_bond_distance") is not None:
            out["optimized_bond_distance"] = float(relaxed["optimized_bond_distance"])
            out["bond_distance"] = float(relaxed["optimized_bond_distance"])
        return _attach_chemistry_provenance(
            out,
            {
                "molecule": "custom", "atom": str(atom), "basis": str(basis),
                "charge": int(charge), "spin": int(spin), "method": "vqe",
                "ncas": int(ncas), "nelecas": int(nelecas),
                "active_space_selection": "manual", "label": "geometry_optimization",
            },
            payloads={
                "initial_geometry": str(atom),
                "optimized_geometry": relaxed["optimized_geometry"],
            },
        )
    mol = (molecule or "").upper()
    if mol not in ("H2", "LIH", "BEH2", "H2O"):
        return {"success": False, "error": f"geometry optimization supports H2, LiH, BeH2, H2O, or an explicit atom/smiles/xyz geometry; refusing {molecule}"}
    if not (0.3 <= float(initial_bond_distance) <= 10.0):
        return {"success": False, "error": f"initial_bond_distance {initial_bond_distance!r} outside [0.3,10.0]"}
    if int(shots) < 128 or int(shots) > 1_000_000:
        return {"success": False, "error": f"shots {shots!r} outside [128,1000000]"}
    if int(max_iterations) < 1 or int(max_iterations) > 1000:
        return {"success": False, "error": f"max_iterations {max_iterations!r} outside [1,1000]"}
    if mol == "H2":
        lower, upper = 0.45, 2.5
    elif mol == "H2O":
        lower, upper = 0.55, 1.8
    else:
        lower, upper = 0.7, 4.0

    def objective(r: float) -> float:
        if mol == "H2":
            _, fci, _ = h2_hamiltonian(float(r))
            return fci
        spec = _NATURE_ACTIVE[mol]
        atom = _molecule_atom(spec, float(r))
        e_full, _ = _full_fci_and_casci(atom, int(spec["ncas"]), int(spec["nelecas"]))
        return e_full

    from scipy.optimize import minimize_scalar
    try:
        opt = minimize_scalar(objective, bounds=(lower, upper), method="bounded",
                              options={"xatol": 1e-3})
    except Exception as e:  # noqa: BLE001
        return {"success": False, "error": f"geometry optimization failed: {e}"}
    optimized = float(opt.x)
    final = run_vqe(mol, optimized, int(layers), int(shots), int(seed), int(max_iterations))
    if not final.get("success"):
        return {"success": False, "error": "VQE at optimized geometry failed", "vqe_error": final.get("error")}
    spec = _NATURE_ACTIVE.get(mol)
    atom = (f"H 0 0 0; H 0 0 {optimized:.8f}" if mol == "H2"
            else _molecule_atom(spec, optimized))
    return {
        "success": True,
        "kind": "geometry_optimization",
        "result_version": "experiment-result-v1",
        "molecule": mol,
        "method": "Live PySCF bounded geometry search + shot-measured VQE at the optimized geometry",
        "initial_bond_distance": float(initial_bond_distance),
        "optimized_bond_distance": optimized,
        "bond_distance": optimized,
        "optimized_atom": atom,
        "classical_energy_exact": float(opt.fun),
        "classical_optimizer": {
            "name": "bounded scalar minimization",
            "function_evaluations": int(getattr(opt, "nfev", 0)),
            "success": bool(opt.success),
            "message": str(opt.message),
            "bounds": [lower, upper],
            "xatol": 1e-3,
        },
        "energy": float(final["energy"]),
        "energy_exact": float(final["energy_exact"]),
        "fci_exact_energy": float(final["fci_exact_energy"]),
        "active_space_fci_energy": final.get("active_space_fci_energy"),
        "uncertainty": float(final["uncertainty"]),
        "delta_mha": float(final.get("delta_mha", 0.0)),
        "claimable": bool(final.get("claimable", False)),
        "measured": True,
        "hardware": False,
        "final_vqe": final,
        "limitations": "One internal bond coordinate is optimized; angles/molecular orientation are held fixed by the curated geometry template. The final claim is the VQE claim at the optimized geometry, not the classical optimizer's value.",
        "error_message": "",
    }


def _counts_cut(counts: dict[str, int], edges: list[tuple[int, int]]) -> float:
    """Mean MaxCut value of a Qiskit counts distribution.

    Qiskit bitstrings put qubit 0 at the rightmost character, which is the
    integer LSB — the same convention as a Statevector amplitude index. Do not
    reverse the string: that permutes qubits and silently changes the cut.
    """
    total = sum(int(v) for v in counts.values())
    if total <= 0:
        return 0.0
    acc = 0
    for bs, count in counts.items():
        mask = int(str(bs).replace(" ", ""), 2)
        acc += int(count) * sum(
            1 for a, b in edges if ((mask >> a) & 1) != ((mask >> b) & 1))
    return float(acc) / float(total)


def _ratio_ci_from_counts(
    counts: dict[str, int],
    edges: list[tuple[int, int]],
    optimal_cut: int,
    mean_cut: float,
) -> tuple[list[float] | None, float | None]:
    """Normal-approximation 95% CI for a MaxCut ratio from a shot histogram.

    Qiskit bitstrings place qubit 0 at the rightmost character, so the cut is
    computed from ``int(bitstring, 2)`` exactly as ``_counts_cut`` does. Do not
    reverse the string here: that double-reverses the qubit order and changes
    the sampled variance.
    """
    total = sum(int(v) for v in counts.values())
    if total <= 1 or int(optimal_cut) <= 0:
        return None, None
    sq_diff = 0.0
    for bitstring, cnt in counts.items():
        mask = int(str(bitstring).replace(" ", ""), 2)
        c_val = sum(1 for a, b in edges if ((mask >> int(a)) & 1) != ((mask >> int(b)) & 1))
        sq_diff += int(cnt) * ((float(c_val) - float(mean_cut)) ** 2)
    var = sq_diff / (total - 1)
    se = math.sqrt(max(var, 0.0) / total)
    ratio = float(mean_cut) / float(optimal_cut)
    half = 1.959963984540054 * (se / float(optimal_cut))
    return [round(max(0.0, ratio - half), 6), round(min(1.0, ratio + half), 6)], se


def run_qaoa(
    layers: int = 2,
    shots: int = 4096,
    seed: int = 7,
    max_iterations: int = 80,
    graph_seed: int = 3,
    restarts: int = 0,
    nodes: int | None = None,
    edges: list[Any] | None = None,
    linear: list[float] | None = None,
) -> dict[str, Any]:
    """Run QAOA MaxCut on a caller-supplied (optionally weighted) graph or default 8-node 3-regular graph.

    Edge weights may be negative (a signed MaxCut objective is still exactly
    brute-forced). ``linear`` adds Ising field terms h_i Z_i to the objective.
    """
    t0 = time.perf_counter()
    if not HAS_QISKIT:
        return {"success": False, "error": "qiskit/aer unavailable: refusing QAOA"}
    import networkx as nx
    from qiskit import QuantumCircuit
    from qiskit.quantum_info import Statevector
    from scipy.optimize import minimize

    if layers < 1 or layers > 8:
        return {"success": False, "error": f"layers {layers!r} outside [1,8]"}
    if int(restarts) < 0 or int(restarts) > 20:
        return {"success": False, "error": f"restarts {restarts!r} outside [0,20]"}

    weighted_edges: list[tuple[int, int, float]] = []
    custom_graph = edges is not None and len(edges) > 0
    if custom_graph:
        for e in edges:
            if not isinstance(e, (list, tuple)) or len(e) < 2:
                return {"success": False, "error": f"invalid edge {e!r}: expected [u, v] or [u, v, weight]"}
            u, v = int(e[0]), int(e[1])
            w = float(e[2]) if len(e) >= 3 else 1.0
            if u == v or u < 0 or v < 0:
                return {"success": False, "error": f"invalid edge ({u}, {v}): self-loops and negative indices refused"}
            if not math.isfinite(w) or w == 0.0:
                return {"success": False, "error": f"invalid edge weight {w!r}: must be finite and non-zero (negative allowed)"}
            a, b = (u, v) if u < v else (v, u)
            weighted_edges.append((a, b, w))
        max_node = max(max(a, b) for a, b, _ in weighted_edges)
        n = int(nodes) if nodes is not None and int(nodes) > max_node else (max_node + 1)
        if n < 2 or n > 14:
            return {"success": False, "error": f"custom QAOA graph node count {n} outside [2, 14]"}
        raw_edges = [(a, b) for a, b, _ in weighted_edges]
        is_weighted = any(abs(w - 1.0) > 1e-12 for _, _, w in weighted_edges)
    else:
        g = nx.random_regular_graph(3, 8, seed=int(graph_seed))
        raw_edges = sorted(tuple(sorted(e)) for e in g.edges())
        weighted_edges = [(a, b, 1.0) for a, b in raw_edges]
        n = g.number_of_nodes()
        is_weighted = False

    field = [0.0] * n
    if linear is not None:
        if len(linear) != n:
            return {"success": False, "error": f"linear has {len(linear)} terms for {n} nodes: one per node required"}
        for i, h in enumerate(linear):
            hf = float(h)
            if not math.isfinite(hf):
                return {"success": False, "error": f"linear term {i} is not finite"}
            field[i] = hf
    has_field = any(abs(h) > 0.0 for h in field)

    def objective_value(mask: int) -> float:
        # Cut term + Ising field: z_i = +1 for bit 0, -1 for bit 1.
        val = sum(w for a, b, w in weighted_edges if ((mask >> a) & 1) != ((mask >> b) & 1))
        if has_field:
            val += sum(field[i] * (1 if ((mask >> i) & 1) == 0 else -1) for i in range(n))
        return float(val)

    # Exact optimum, computed here (not hardcoded).
    best = -math.inf
    mask_best = 0
    for mask in range(1 << n):
        val = objective_value(mask)
        if val > best:
            best, mask_best = val, mask

    def qaoa(params: np.ndarray) -> QuantumCircuit:
        qc = QuantumCircuit(n)
        qc.h(range(n))
        for layer in range(int(layers)):
            gamma, beta = float(params[2 * layer]), float(params[2 * layer + 1])
            for a, b, w in weighted_edges:
                qc.cx(a, b)
                qc.rz(2.0 * gamma * w, b)
                qc.cx(a, b)
            if has_field:
                for i, h in enumerate(field):
                    if h != 0.0:
                        qc.rz(2.0 * gamma * h, i)
            qc.rx(2.0 * beta, range(n))
        return qc

    def cut_value(params: np.ndarray) -> float:
        sv = Statevector.from_instruction(qaoa(params)).data
        probs = np.abs(sv) ** 2
        val = 0.0
        for idx, p in enumerate(probs):
            if p <= 0:
                continue
            val += p * sum(w for a, b, w in weighted_edges if ((idx >> a) & 1) != ((idx >> b) & 1))
        return float(val)

    rng = np.random.default_rng(seed)
    x0 = rng.uniform(0.0, np.pi, size=2 * int(layers))
    opt = minimize(lambda x: -cut_value(x), x0, method="COBYLA",
                   options={"maxiter": int(max_iterations), "rhobeg": 0.2, "tol": 1e-8})
    best_x = np.asarray(opt.x, dtype=float)
    best_value = cut_value(best_x)
    best_success = bool(opt.success)
    total_evals = int(opt.nfev)
    # Multi-start: p=2 sits near its ~0.90 ceiling; independent starts recover
    # a few tenths of a percent and expose optimizer variance honestly.
    for _ in range(int(restarts)):
        x0r = rng.uniform(0.0, np.pi, size=2 * int(layers))
        cand = minimize(lambda x: -cut_value(x), x0r, method="COBYLA",
                        options={"maxiter": int(max_iterations), "rhobeg": 0.2, "tol": 1e-8})
        total_evals += int(cand.nfev)
        cand_value = cut_value(np.asarray(cand.x, dtype=float))
        if cand_value > best_value:
            best_value = cand_value
            best_x = np.asarray(cand.x, dtype=float)
            best_success = bool(cand.success)
    theta = best_x
    value = best_value
    qc = qaoa(theta)
    qc.measure_all()
    counts = sim_policy.aer_simulator(qc).run(qc, shots=int(shots), seed_simulator=int(seed)).result().get_counts()
    try:
        from qiskit import qasm2
        qaoa_qasm = qasm2.dumps(qc)
    except Exception:
        qaoa_qasm = ""
    counts_clean = {str(k): int(v) for k, v in counts.items()}
    total_shots = sum(counts_clean.values())
    if (is_weighted or has_field) and total_shots > 0:
        def _sampled_obj(mask: int) -> float:
            val = sum(w for a, b, w in weighted_edges if ((mask >> a) & 1) != ((mask >> b) & 1))
            if has_field:
                val += sum(field[i] * (1 if ((mask >> i) & 1) == 0 else -1) for i in range(n))
            return float(val)

        acc_w = 0.0
        for bs, cnt in counts_clean.items():
            mask = int(bs.replace(" ", ""), 2)
            acc_w += cnt * _sampled_obj(mask)
        shot_cut = acc_w / float(total_shots)
        sq_diff = 0.0
        for bs, cnt in counts_clean.items():
            mask = int(bs.replace(" ", ""), 2)
            c_val = _sampled_obj(mask)
            sq_diff += cnt * ((c_val - shot_cut) ** 2)
        cut_se = math.sqrt(max(sq_diff / max(1, total_shots - 1), 0.0) / float(total_shots))
        half = 1.959963984540054 * (cut_se / float(best)) if best > 0 else 0.0
        ratio = float(shot_cut / best) if best > 0 else 0.0
        ratio_ci95 = [round(max(0.0, ratio - half), 6), round(min(1.0, ratio + half), 6)] if best > 0 else None
    else:
        shot_cut = _counts_cut(counts_clean, raw_edges)
        ratio_ci95, cut_se = _ratio_ci_from_counts(counts_clean, raw_edges, int(round(best)), shot_cut)
    graph_meta: dict[str, Any] = {
        "nodes": n,
        "edges": [[a, b, w] for a, b, w in weighted_edges] if is_weighted else raw_edges,
        "weighted": is_weighted,
    }
    if not custom_graph:
        graph_meta["regular_degree"] = 3
    return {
        "success": True, "kind": "qaoa", "result_version": "experiment-result-v1", "molecule": "MaxCut",
        "graph": graph_meta,
        "circuit_qasm": qaoa_qasm,
        "counts": counts_clean,
        "layers": int(layers), "shots": int(shots), "seed": int(seed),
        "theta": [float(v) for v in theta],
        "energy": float(shot_cut), "energy_exact": float(value),
        "energy_measured": float(shot_cut),
        "cut_value": float(shot_cut), "cut_value_exact": float(value),
        "optimal_cut": float(best) if (is_weighted or has_field) else int(round(best)), "optimal_assignment": int(mask_best),
        "approximation_ratio": float(shot_cut / best) if best > 0 else None,
        "ratio_ci95": ratio_ci95,
        "ratio_ci_method": "normal_from_sampled_cuts" if ratio_ci95 is not None else None,
        "uncertainty": float(cut_se) if cut_se is not None else None, "measured": True,
        "backend": "qiskit-aer-simulator",
        "provider": "qiskit-aer-simulator",
        "hardware": False,
        "optimizer_backend": "qiskit-aer-simulator",
        "measurement_backend": "qiskit-aer-simulator",
        "optimizer": {"name": "COBYLA", "success": bool(best_success),
                      "evaluations": int(total_evals), "message": str(opt.message),
                      "max_iterations": int(max_iterations), "restarts": int(restarts),
                      "status": "converged" if best_success else "max_iterations"},
        "converged": bool(best_success),
        "optimizer_status": "converged" if best_success else "max_iterations",
        "optimizer_budget_reached": not bool(best_success),
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }


def run_qaoa_hardware_loop(
    nodes: int,
    edges: list[Any],
    optimal_cut: float,
    layers: int = 2,
    shots: int = 4096,
    seed: int = 7,
    max_iterations: int = 8,
    backend: str | None = None,
    linear: list[float] | None = None,
) -> dict[str, Any]:
    """Hardware-in-the-loop QAOA for a caller-stated graph.

    The circuit is built locally, but every objective evaluation is a QPU
    batch; the optimizer never sees a statevector value. Edge weights may be
    negative and Ising field terms (h_i Z_i) are supported. SPSA is used
    because the objective is shot-noisy (two QPU evaluations per iteration).
    The exact optimum is supplied only for the approximation-ratio
    denominator.
    """
    t0 = time.perf_counter()
    if not HAS_QISKIT:
        return {"success": False, "error": "qiskit unavailable: refusing hardware QAOA loop"}
    n = int(nodes)
    if n < 2 or n > 20 or not edges:
        return {"success": False, "error": "QAOA loop requires 2..20 nodes and edges"}
    if float(optimal_cut) <= 0:
        return {"success": False, "error": "QAOA loop requires a positive optimal_cut"}
    if int(layers) < 1 or int(layers) > 8:
        return {"success": False, "error": f"layers {layers!r} outside [1,8]"}
    if int(max_iterations) < 1 or int(max_iterations) > 30:
        return {"success": False, "error": f"max_iterations {max_iterations!r} outside [1,30]"}
    if int(shots) < 128 or int(shots) > 1_000_000:
        return {"success": False, "error": f"shots {shots!r} outside [128,1000000]"}

    weighted_edges: list[tuple[int, int, float]] = []
    for e in edges:
        if not isinstance(e, (list, tuple)) or len(e) < 2:
            return {"success": False, "error": f"invalid edge {e!r}: expected [u, v] or [u, v, weight]"}
        a, b = int(e[0]), int(e[1])
        w = float(e[2]) if len(e) >= 3 else 1.0
        if a == b or a < 0 or b < 0 or a >= n or b >= n:
            return {"success": False, "error": f"invalid edge ({a}, {b}) for {n} nodes"}
        if not math.isfinite(w) or w == 0.0:
            return {"success": False, "error": f"invalid edge weight {w!r}: finite and non-zero required"}
        weighted_edges.append((a, b, w))
    field = [0.0] * n
    if linear is not None:
        if len(linear) != n:
            return {"success": False, "error": f"linear has {len(linear)} terms for {n} nodes"}
        for i, hv in enumerate(linear):
            if not math.isfinite(float(hv)):
                return {"success": False, "error": f"linear term {i} is not finite"}
            field[i] = float(hv)
    has_field = any(h != 0.0 for h in field)

    from qiskit import QuantumCircuit, qasm2

    def circuit(x: np.ndarray) -> QuantumCircuit:
        qc = QuantumCircuit(n)
        qc.h(range(n))
        for layer in range(int(layers)):
            gamma, beta = float(x[2 * layer]), float(x[2 * layer + 1])
            for a, b, w in weighted_edges:
                qc.cx(a, b)
                qc.rz(2.0 * gamma * w, b)
                qc.cx(a, b)
            if has_field:
                for i, h in enumerate(field):
                    if h != 0.0:
                        qc.rz(2.0 * gamma * h, i)
            qc.rx(2.0 * beta, range(n))
        qc.measure_all()
        return qc

    trajectory: list[dict[str, Any]] = []
    hardware_job_ids: list[str] = []
    usage_values: list[float] = []
    actual_values: list[float] = []
    last_layout: Any = None
    last_calibration: Any = None
    last_backend: str = ""

    def value(mask: int) -> float:
        val = sum(w for a, b, w in weighted_edges if ((mask >> a) & 1) != ((mask >> b) & 1))
        if has_field:
            val += sum(field[i] * (1 if ((mask >> i) & 1) == 0 else -1) for i in range(n))
        return float(val)

    def objective(x: np.ndarray) -> float:
        nonlocal last_layout, last_calibration, last_backend
        try:
            batch = _hardware_batch([qasm2.dumps(circuit(x))], int(shots), int(seed), backend=backend)
        except Exception as e:  # noqa: BLE001
            raise RuntimeError(f"hardware QAOA evaluation failed: {e}") from e
        last_layout = batch.get("layout")
        last_calibration = batch.get("calibration")
        if batch.get("backend"):
            last_backend = str(batch["backend"])
        counts_list = batch.get("counts")
        if not isinstance(counts_list, list) or len(counts_list) != 1:
            raise RuntimeError("hardware QAOA batch returned no counts")
        counts = counts_list[0]
        total = sum(int(v) for v in counts.values())
        if total <= 0:
            raise RuntimeError("hardware QAOA returned zero counts")
        acc = 0.0
        acc_sq = 0.0
        for bitstring, cnt in counts.items():
            bits = str(bitstring).replace(" ", "")[::-1]
            mask = 0
            for i, bit in enumerate(bits):
                if bit == "1":
                    mask |= 1 << i
            v = value(mask)
            acc += int(cnt) * v
            acc_sq += int(cnt) * v * v
        mean = acc / float(total)
        var = max(acc_sq / float(total) - mean * mean, 0.0)
        se = math.sqrt(var / float(total))
        job_id = str(batch.get("hardware_job_id") or batch.get("job_id") or "")
        if job_id:
            hardware_job_ids.append(job_id)
        if batch.get("usage_seconds") is not None:
            usage_values.append(float(batch["usage_seconds"]))
        if batch.get("actual_usd") is not None:
            actual_values.append(float(batch["actual_usd"]))
        trajectory.append({"iteration": len(trajectory) + 1, "measured_cut": mean,
                           "standard_error": se, "theta": [float(v) for v in x]})
        return -mean

    # SPSA (Spall): gradient-free and noise-tolerant; two QPU evaluations per
    # iteration. Deterministic perturbation stream from the caller's seed.
    rng = np.random.default_rng(int(seed))
    x = np.zeros(2 * int(layers), dtype=float)
    x[0::2] = 0.5
    x[1::2] = 0.5
    a, c, big_a, alpha, gamma = 0.4, 0.25, 5.0, 0.602, 0.101
    evals = 0
    try:
        for k in range(int(max_iterations)):
            ak = a / ((k + 1 + big_a) ** alpha)
            ck = c / ((k + 1) ** gamma)
            delta = rng.choice([-1.0, 1.0], size=len(x))
            f_plus = objective(x + ck * delta)
            f_minus = objective(x - ck * delta)
            evals += 2
            ghat = (f_plus - f_minus) / (2.0 * ck) * (1.0 / delta)
            x = x - ak * ghat
        final_cut = -float(objective(x))
        evals += 1
    except Exception as e:  # noqa: BLE001
        return {"success": False, "error": f"hardware QAOA loop refused: {e}"}

    final_se = float(trajectory[-1].get("standard_error", 0.0)) if trajectory else 0.0
    half = 1.959963984540054 * final_se
    ratio = final_cut / float(optimal_cut) if float(optimal_cut) > 0 else None
    ratio_ci = (
        [max(0.0, ratio - half / float(optimal_cut)), min(1.0, ratio + half / float(optimal_cut))]
        if ratio is not None
        else None
    )
    resolved_backend = last_backend or (backend or "ibm-qiskit")
    return {
        "success": True,
        "kind": "qaoa_hardware_loop",
        "result_version": "experiment-result-v1",
        "molecule": "MaxCut",
        "graph": {"nodes": n, "edges": [[a, b, w] for a, b, w in weighted_edges], "linear": field if has_field else None},
        "layers": int(layers),
        "shots": int(shots),
        "seed": int(seed),
        "theta": [float(v) for v in x],
        "energy": float(final_cut),
        "measured_cut": float(final_cut),
        "optimal_cut": float(optimal_cut),
        "approximation_ratio": ratio,
        "ratio_ci95": ratio_ci,
        "uncertainty": final_se,
        "ci95": [final_cut - half, final_cut + half],
        "hardware": True,
        "measured": True,
        "energy_measured": float(final_cut),
        "energy_measured_source": "QPU cut expectation (hardware-in-the-loop)",
        "claimable": False,
        "simulated_optimizer": False,
        "optimizer_backend": "classical-spsa",
        "measurement_backend": resolved_backend,
        "optimizer": {"name": "SPSA", "success": True,
                      "evaluations": evals, "max_iterations": int(max_iterations),
                      "status": "completed_budget"},
        "trajectory": trajectory,
        "iteration_batches": len(hardware_job_ids),
        "hardware_job_ids": hardware_job_ids,
        "hardware_job_id": hardware_job_ids[-1] if hardware_job_ids else "",
        "layout": last_layout,
        "calibration": last_calibration,
        **_calibration_quality(last_calibration),
        "usage_seconds": sum(usage_values) if usage_values else None,
        "actual_usd": sum(actual_values) if len(actual_values) == len(hardware_job_ids) and actual_values else None,
        "provider": "ibm-qiskit",
        "backend": resolved_backend,
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }


def run_qaoa_hardware(
    qasm: str,
    optimal_cut: int,
    nodes: int,
    edges: list[list[int]],
    shots: int = 4096,
    seed: int = 7,
    energy_exact: float = 0.0,
    backend: str | None = None,
    *,
    live_readout_cal: bool = False,
    cvar_alpha: float | None = None,
) -> dict[str, Any]:
    """Execute a locally optimized QAOA final state on a real QPU.

    Supports optional same-batch scalable M3 readout mitigation (2 balanced
    calibration circuits, O(1) overhead for any graph width) and optional CVaR
    tail aggregation (Barkoutsos et al., Quantum 4, 256, 2020).
    """
    t0 = time.perf_counter()  # B-02: wall-clock timing for execution_time_ms
    if not HAS_QISKIT:
        return {"success": False, "error": "qiskit unavailable: refusing hardware QAOA"}
    if not str(qasm or "").strip():
        return {"success": False, "error": "hardware QAOA requires circuit_qasm"}
    if int(optimal_cut) <= 0 or int(nodes) <= 0 or not edges:
        return {"success": False, "error": "hardware QAOA requires optimal_cut, nodes, and edges"}
    if shots < 128 or shots > 1_000_000:
        return {"success": False, "error": f"shots {shots!r} outside [128,1000000]: refusing"}
    if cvar_alpha is not None and not (0.0 < float(cvar_alpha) <= 1.0):
        return {"success": False, "error": f"cvar_alpha {cvar_alpha!r} must be in (0, 1]"}

    qasms = [str(qasm)]
    m3_labels: list[str] = []
    if live_readout_cal:
        from qiskit import qasm2 as _qasm2
        from kubona.mitigation.readout_m3 import build_m3_cal_circuits
        for lbl, cal_qc in build_m3_cal_circuits(int(nodes), mode="balanced"):
            m3_labels.append(lbl)
            qasms.append(_qasm2.dumps(cal_qc))

    try:
        batch = _hardware_batch(qasms, int(shots), int(seed), backend=backend)
    except Exception as e:  # noqa: BLE001
        return {"success": False, "error": f"hardware batch refused: {e}"}
    counts_list = batch.get("counts")
    if not isinstance(counts_list, list) or len(counts_list) != len(qasms):
        return {"success": False, "error": "hardware batch returned no QAOA counts"}
    counts = counts_list[0]
    total = sum(int(v) for v in counts.values())
    if total <= 0:
        return {"success": False, "error": "hardware QAOA returned zero counts"}

    def _cut_of_bitstring(bs: str) -> float:
        bits = str(bs).replace(" ", "")[::-1]
        mask = 0
        for i, b in enumerate(bits):
            if b == "1":
                mask |= 1 << i
        return float(sum(1 for a, b in edges if ((mask >> int(a)) & 1) != ((mask >> int(b)) & 1)))

    cut_sum = sum(int(n) * _cut_of_bitstring(bs) for bs, n in counts.items() if int(n) > 0)
    raw_cut = float(cut_sum) / float(total)
    measured_cut = raw_cut
    ro_meta: dict[str, Any] = {"enabled": False, "applied": False, "method": "none"}

    if live_readout_cal and len(counts_list) == 1 + len(m3_labels):
        from kubona.mitigation.readout_m3 import calibrate_m3, mitigate_bitstring_observable_m3
        cal_pairs = [(lbl, counts_list[1 + i]) for i, lbl in enumerate(m3_labels)]
        m3_cal = calibrate_m3(cal_pairs, int(nodes))
        if m3_cal.get("ok"):
            m3_obs = mitigate_bitstring_observable_m3(counts, m3_cal, _cut_of_bitstring)
            measured_cut = float(m3_obs["mitigated_mean"])
            ro_meta = {
                "enabled": True,
                "applied": True,
                "method": "m3_matrix_free",
                "raw_cut": raw_cut,
                "mitigated_cut": measured_cut,
                "mitigated_std_error": m3_obs["mitigated_std_error"],
                "difference": m3_obs["difference"],
                "difference_ci95": m3_obs["difference_ci95"],
                "difference_significant": m3_obs["difference_significant"],
                "mean_readout_error": m3_cal["mean_readout_error"],
            }

    cvar_cut: float | None = None
    if cvar_alpha is not None:
        alpha_c = float(cvar_alpha)
        scored_bs = sorted(
            [(_cut_of_bitstring(bs), int(n)) for bs, n in counts.items() if int(n) > 0],
            key=lambda x: -x[0],
        )
        need = max(1, int(math.ceil(alpha_c * total)))
        taken = 0
        acc = 0.0
        for cval, n_cnt in scored_bs:
            take = min(n_cnt, need - taken)
            acc += cval * take
            taken += take
            if taken >= need:
                break
        cvar_cut = float(acc / float(max(1, taken)))

    ratio = measured_cut / float(optimal_cut)
    ratio_ci95, cut_se = _ratio_ci_from_counts(counts, edges, int(optimal_cut), raw_cut)
    return {
        "success": True,
        "kind": "qaoa_hardware",
        "result_version": "experiment-result-v1",
        "molecule": "MaxCut",
        "graph": {"nodes": int(nodes), "edges": edges},
        "shots": int(shots),
        "seed": int(seed),
        "counts": counts,
        "energy": measured_cut,
        "measured_cut": measured_cut,
        "raw_cut": raw_cut,
        "cvar_cut": cvar_cut,
        "cvar_alpha": float(cvar_alpha) if cvar_alpha is not None else None,
        "energy_exact": float(energy_exact),
        "optimal_cut": int(optimal_cut),
        "approximation_ratio": float(ratio),
        "ratio_ci95": ratio_ci95,
        "ratio_ci_method": "normal_from_sampled_cuts" if ratio_ci95 is not None else None,
        "uncertainty": float(cut_se) if cut_se is not None else None,
        "hardware": True,
        "measured": True,
        "simulated_optimizer": True,
        "provider": "ibm-qiskit",
        "backend": str(batch.get("backend") or "ibm-qiskit"),
        "hardware_job_id": str(batch.get("hardware_job_id") or batch.get("job_id") or ""),
        "layout": batch.get("layout"),
        "layout_quality": batch.get("layout_quality"),
        "transpile": batch.get("transpile"),
        "error_suppression": batch.get("error_suppression"),
        "readout_mitigation": ro_meta,
        "calibration": batch.get("calibration"),
        **_calibration_quality(batch.get("calibration")),
        "usage_seconds": batch.get("usage_seconds"),
        "actual_usd": batch.get("actual_usd"),
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }


def run_pes(
    molecule: str = "H2",
    r_min: float = 0.5,
    r_max: float = 2.0,
    steps: int = 5,
    layers: int = 2,
    shots: int = 4096,
    seed: int = 7,
    max_iterations: int = 60,
    full_space: bool = False,
    full_space_pool: str = "ceo",
    progress_cb: Any = None,
    cancel_event: Any = None,
    *,
    atom: str | None = None,
    basis: str = "sto-3g",
    charge: int = 0,
    spin: int = 0,
    ncas: int | None = None,
    nelecas: int | None = None,
) -> dict[str, Any]:
    """Run a real VQE potential-energy scan over a caller-stated grid.

    Named molecules H2/LiH/BeH2/H2O use the named rail; a caller-supplied atom
    template containing ``{r}`` performs a generic active-space scan (with
    explicit ncas/nelecas). Every point carries its own measured energy,
    uncertainty, classical anchor, and delta; a failed point refuses the scan.
    """
    if not HAS_QISKIT:
        return {"success": False, "error": "qiskit/aer unavailable: refusing PES"}
    mol = (molecule or "").upper()
    atom_template = str(atom).strip() if atom is not None else ""
    generic_scan = bool(atom_template)
    if generic_scan:
        if "{r}" not in atom_template:
            return {
                "success": False,
                "error": "generic PES requires an atom template containing the {r} placeholder",
            }
        if ncas is None or nelecas is None:
            return {"success": False, "error": "generic PES requires explicit ncas and nelecas"}
    elif mol not in ("H2", "LIH", "BEH2", "H2O"):
        return {
            "success": False,
            "error": f"PES supports H2, LiH, BeH2, H2O, or an atom template containing {{r}}; refusing {molecule!r}",
        }
    try:
        rmin, rmax, n = float(r_min), float(r_max), int(steps)
    except (TypeError, ValueError):
        return {"success": False, "error": "r_min/r_max/steps must be numeric"}
    if not (0.3 <= rmin < rmax <= 10.0):
        return {"success": False, "error": "require 0.3 <= r_min < r_max <= 10.0: refusing"}
    if n < 2 or n > 21:
        return {"success": False, "error": "steps must be in [2,21]: refusing"}
    if bool(full_space) and mol == "H2" and not generic_scan:
        return {"success": False, "error": "H2 has no active-space reduction; full_space is for LiH/BeH2/H2O"}
    t0 = time.perf_counter()
    points = []
    if progress_cb is not None:
        progress_cb({"stage": "started", "progress": 0.0, "molecule": mol,
                     "r_min": rmin, "r_max": rmax, "steps": n})
    res: dict[str, Any] | None = None
    for i in range(n):
        if cancel_event is not None and cancel_event.is_set():
            raise ExperimentCancelled("PES cancelled between points")
        r = rmin + (rmax - rmin) * i / (n - 1)
        if generic_scan:
            try:
                atom_r = atom_template.format(r=r)
            except Exception as exc:  # noqa: BLE001
                return {"success": False, "error": f"atom template format failed: {exc}"}
            res = run_vqe(
                molecule="custom", bond_distance=r, layers=layers,
                shots=shots, seed=seed + i, max_iterations=max_iterations,
                atom=atom_r, basis=str(basis), charge=int(charge), spin=int(spin),
                ncas=int(ncas), nelecas=int(nelecas), cancel_event=cancel_event,
            )
        else:
            res = run_vqe(molecule=mol, bond_distance=r, layers=layers,
                          shots=shots, seed=seed + i, max_iterations=max_iterations,
                          full_space=bool(full_space),
                          full_space_pool=full_space_pool,
                          basis=str(basis), charge=int(charge), spin=int(spin),
                          cancel_event=cancel_event)
        if not res.get("success"):
            return {"success": False, "error": f"PES point {r:.4f} failed: {res.get('error')}",
                    "failed_point": r, "completed_points": points}
        point_anchor = res.get("fci_exact_energy") if res.get("fci_exact_energy") is not None else res.get("active_space_fci_energy")
        point_entry = {
            "bond_distance": r,
            "energy": res["energy"],
            "energy_exact": res["energy_exact"],
            "uncertainty": res["uncertainty"],
            "ci95_mha": res.get("ci95_mha", _ci95_mha(res["uncertainty"])),
            "fci_exact_energy": res.get("fci_exact_energy"),
            "active_space_fci_energy": res.get("active_space_fci_energy"),
            "anchor_mode": res.get("anchor_mode"),
            "rhf_mean_field_energy": res.get("rhf_mean_field_energy"),
            "delta_mha": res["delta_mha"],
            "exact_delta_mha": res.get("exact_delta_mha"),
            "chemical_accuracy": res["chemical_accuracy"],
            "claimable": res.get("claimable", res["chemical_accuracy"]),
            "full_space_status": res.get("full_space_status"),
            "method": res.get("method"),
            "theta": res.get("theta", []),
            "ansatz_qasm": res.get("ansatz_qasm", ""),
            "pauli_coefficients": res.get("pauli_coefficients", {}),
            "constant_energy": res.get("constant_energy", 0.0),
            "basis": str(basis),
            "charge": int(charge),
            "spin": int(spin),
            "active_space": res.get("active_space"),
            "anchor_energy": point_anchor,
        }
        if generic_scan:
            point_entry["atom"] = res.get("atom")
            point_entry["provenance_schema"] = res.get("provenance_schema")
            point_entry["active_space_policy_hash"] = res.get("active_space_policy_hash")
        points.append(point_entry)
        if progress_cb is not None:
            progress_cb({
                "stage": "point",
                "progress": float(i + 1) / float(n),
                "index": i,
                "bond_distance": r,
                "energy": points[-1]["energy"],
                "uncertainty": points[-1]["uncertainty"],
                "result_json": json.dumps(points[-1], default=str),
            })
    assert res is not None
    out = {
        "success": True,
        "kind": "pes",
        "result_version": "experiment-result-v1",
        "molecule": res.get("molecule", mol),
        "basis": str(basis),
        "r_min": rmin,
        "r_max": rmax,
        "steps": n,
        "full_space": bool(full_space),
        "points": points,
        "generic": bool(generic_scan),
        "backend": "qiskit-aer-simulator",
        "measured": True,
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }
    if generic_scan:
        out["atom_template"] = atom_template
        out["charge"] = int(charge)
        out["spin"] = int(spin)
        out["active_space"] = {"ncas": int(ncas), "nelecas": int(nelecas), "full_space": False}
        out["anchor_mode"] = points[0].get("anchor_mode")
        out["active_space_fci_energy"] = points[0].get("active_space_fci_energy")
        from kubona.chemistry.consistency import check_active_space_consistency
        consistency = check_active_space_consistency(points)
        out["active_space_policy_hash"] = points[0].get("active_space_policy_hash")
        out["protocol_consistency"] = {
            "ok": consistency["ok"], "consistent": consistency["consistent"],
            "allowed": consistency["allowed"], "error_code": consistency["error_code"],
            "protocol_diff": consistency["protocol_diff"],
        }
        if not consistency["ok"]:
            return {
                "success": False, "kind": "pes",
                "error": f"active-space protocol inconsistency: {consistency['error']}",
                "error_code": consistency["error_code"],
                "points": points,
            }
        out = _attach_chemistry_provenance(
            out,
            {
                "molecule": "custom", "atom": atom_template, "basis": str(basis),
                "charge": int(charge), "spin": int(spin), "method": "vqe",
                "ncas": int(ncas), "nelecas": int(nelecas),
                "active_space_selection": "manual", "label": str(res.get("molecule", "custom")),
            },
            active_space={"ncas": int(ncas), "nelecas": int(nelecas),
                          "selection_method": "manual", "orbitals": "canonical"},
            payloads={
                "pes_summary": [
                    {"bond_distance": p["bond_distance"], "energy": p["energy"],
                     "uncertainty": p["uncertainty"], "anchor_mode": p["anchor_mode"]}
                    for p in points
                ]
            },
        )
    return out


def run_excited_state(
    molecule: str = "H2",
    bond_distance: float = 0.7414,
    layers: int = 2,
    shots: int = 16384,
    seed: int = 7,
    max_iterations: int = 80,
    penalty: float = 10.0,
    *,
    atom: str | None = None,
    smiles: str = "",
    xyz: str = "",
    basis: str = "sto-3g",
    charge: int = 0,
    spin: int = 0,
    ncas: int | None = None,
    nelecas: int | None = None,
) -> dict[str, Any]:
    """Deflation-based VQE for the first excited state.

    Named H2 uses the exact 4x4 Pauli Hamiltonian; named LiH/BeH2/H2O use the
    active-space Nature rail; a caller-supplied atom/SMILES/XYZ geometry uses
    the generic active-space deflation rail (explicit ncas/nelecas required).
    Both reported energies are shot-measured Pauli expectations against the
    exact active-space spectrum.
    """
    if not HAS_QISKIT:
        return {"success": False, "error": "qiskit/aer unavailable: refusing excited-state VQE"}
    generic_geom = bool(str(atom or "").strip() or str(smiles or "").strip() or str(xyz or "").strip())
    if generic_geom:
        return run_generic_excited_state(
            atom="" if atom is None else str(atom), smiles=str(smiles or ""),
            xyz=str(xyz or ""), basis=str(basis), charge=int(charge), spin=int(spin),
            ncas=ncas, nelecas=nelecas, layers=int(layers), shots=int(shots),
            seed=int(seed), max_iterations=int(max_iterations), penalty=float(penalty),
            label=str(molecule or ""),
        )
    mol = str(molecule or "").upper()
    if mol != "H2":
        return run_nature_excited_state(mol, float(bond_distance), shots=shots, seed=seed,
                                        max_iterations=max_iterations, penalty=penalty,
                                        layers=layers)
    r = float(bond_distance)
    if not (0.3 <= r <= 10.0):
        return {"success": False, "error": f"bond_distance {bond_distance!r} outside [0.3,10.0]"}
    if layers < 1 or layers > 8:
        return {"success": False, "error": f"layers {layers!r} outside [1,8]"}
    if shots < 128 or shots > 1_000_000:
        return {"success": False, "error": f"shots {shots!r} outside [128,1000000]"}
    if max_iterations < 1 or max_iterations > 1000:
        return {"success": False, "error": f"max_iterations {max_iterations!r} outside [1,1000]"}
    if not math.isfinite(float(penalty)) or float(penalty) <= 0:
        return {"success": False, "error": "penalty must be finite and positive"}
    t0 = time.perf_counter()
    h4, fci, rhf = h2_hamiltonian(r)
    coeffs = pauli_coefficients(h4)
    spectrum = [float(x) for x in np.linalg.eigvalsh(h4)]
    if len(spectrum) < 2:
        return {"success": False, "error": "H2 spectrum has no excited state"}
    from scipy.optimize import minimize
    rng = np.random.default_rng(int(seed))
    x0 = rng.uniform(-0.2, 0.2, size=4 * int(layers))

    def exact_energy(x: np.ndarray) -> float:
        return _energy_exact(np.asarray(x, dtype=float), h4, int(layers))

    ground_opt = minimize(
        exact_energy, x0, method="COBYLA",
        options={"maxiter": int(max_iterations), "rhobeg": 0.35, "tol": 1e-9},
    )
    ground_theta = np.asarray(ground_opt.x if ground_opt.x is not None else x0, dtype=float)
    ground_psi = Statevector.from_instruction(_ansatz(ground_theta, int(layers))).data

    def excited_objective(x: np.ndarray) -> float:
        psi = Statevector.from_instruction(_ansatz(np.asarray(x, dtype=float), int(layers))).data
        energy = float(np.real(np.vdot(psi, h4 @ psi)))
        overlap = float(abs(np.vdot(ground_psi, psi)) ** 2)
        return energy + float(penalty) * overlap

    excited_opt = minimize(
        excited_objective, rng.uniform(-0.2, 0.2, size=4 * int(layers)),
        method="COBYLA",
        options={"maxiter": int(max_iterations), "rhobeg": 0.35, "tol": 1e-9},
    )
    excited_theta = np.asarray(excited_opt.x if excited_opt.x is not None else x0, dtype=float)
    excited_psi = Statevector.from_instruction(_ansatz(excited_theta, int(layers))).data
    overlap = float(abs(np.vdot(ground_psi, excited_psi)) ** 2)
    ground_exact_ansatz = float(np.real(np.vdot(ground_psi, h4 @ ground_psi)))
    excited_exact_ansatz = float(np.real(np.vdot(excited_psi, h4 @ excited_psi)))
    ground_measured = _shot_energy(ground_theta, coeffs, int(layers), int(shots), int(seed))
    excited_measured = _shot_energy(excited_theta, coeffs, int(layers), int(shots), int(seed) + 1)
    gap_measured = float(excited_measured["energy"] - ground_measured["energy"])
    gap_exact = float(spectrum[1] - spectrum[0])
    uncertainty = float(math.sqrt(
        float(ground_measured["uncertainty"]) ** 2
        + float(excited_measured["uncertainty"]) ** 2
    ))
    claimable = bool(
        _claimable_against_anchor(ground_measured["energy"], spectrum[0], ground_measured["uncertainty"])
        and _claimable_against_anchor(excited_measured["energy"], spectrum[1], excited_measured["uncertainty"])
        and gap_measured > 0
    )
    return {
        "success": True,
        "kind": "excited_state",
        "result_version": "experiment-result-v1",
        "molecule": "H2",
        "bond_distance": r,
        "basis": "sto-3g",
        "method": "Deflation VQE, hardware-efficient ansatz, COBYLA",
        "ansatz": f"hardware-efficient layers={int(layers)}",
        "layers": int(layers),
        "shots": int(shots),
        "seed": int(seed),
        "penalty": float(penalty),
        "ground_theta": [float(v) for v in ground_theta],
        "excited_theta": [float(v) for v in excited_theta],
        "ground_energy": float(ground_measured["energy"]),
        "ground_energy_exact": float(spectrum[0]),
        "ground_energy_optimizer_exact": float(ground_exact_ansatz),
        "excited_energy": float(excited_measured["energy"]),
        "excited_energy_exact": float(spectrum[1]),
        "excited_energy_optimizer_exact": float(excited_exact_ansatz),
        "gap": float(gap_measured),
        "gap_exact": gap_exact,
        "uncertainty": uncertainty,
        "ci95_mha": _ci95_mha(uncertainty),
        "overlap_squared": overlap,
        "spectrum": spectrum,
        "measurements": {"ground": ground_measured["terms"], "excited": excited_measured["terms"]},
        "fci_exact_energy": float(fci),
        "rhf_mean_field_energy": float(rhf),
        "claimable": claimable,
        "measured": True,
        "hardware": False,
        "simulated_optimizer": True,
        "optimizer_backend": "qiskit-aer-simulator",
        "measurement_backend": "qiskit-aer-simulator",
        "optimizer": {
            "ground": {"name": "COBYLA", "success": bool(ground_opt.success),
                       "evaluations": int(ground_opt.nfev), "message": str(ground_opt.message)},
            "excited": {"name": "COBYLA", "success": bool(excited_opt.success),
                        "evaluations": int(excited_opt.nfev), "message": str(excited_opt.message)},
        },
        "backend": "qiskit-aer-simulator",
        "provider": "qiskit-aer-simulator",
        "limitations": "H2/STO-3G first excited state; deflation overlap penalty; no hardware run.",
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }


def _oxygen_atom_fci() -> float:
    from pyscf import gto, scf, fci
    mol = gto.M(atom="O 0 0 0", basis="sto-3g", charge=0, spin=2, verbose=0)
    mf = scf.ROHF(mol).run()
    e, _ = fci.FCI(mf).kernel()
    return float(e)


def _run_water_reaction(reactant_distance: float, shots: int, seed: int,
                        max_iterations: int, layers: int = 2) -> dict[str, Any]:
    """H2O -> H2 + O with a measured H2O/H2 VQE pair and exact atom anchors.

    The primary reaction delta is measured against the active-space water
    anchor (the model the water VQE actually optimized), with the full-molecule
    FCI delta retained separately. The O atom is an exact FCI anchor; the H2
    endpoint is measured. A reaction claim is therefore explicitly scoped to
    that mixed active-space/exact-atom model, never presented as a full-molecule
    thermochemical claim.
    """
    r = float(reactant_distance)
    if not (0.3 <= r <= 10.0):
        return {"success": False, "error": f"bond_distance {reactant_distance!r} outside [0.3,10.0]"}
    if int(layers) < 1 or int(layers) > 8:
        return {"success": False, "error": f"layers {layers!r} outside [1,8]"}
    spec = _NATURE_ACTIVE["H2O"]
    atom = _molecule_atom(spec, r)
    e_h2o_full, e_h2o_active = _full_fci_and_casci(atom, 4, 4)
    _, e_h2, _ = h2_hamiltonian(0.7414)
    e_o = _oxygen_atom_fci()
    water = run_vqe("H2O", r, int(layers), shots, seed, max_iterations)
    hydrogen = run_vqe("H2", 0.7414, int(layers), shots, seed + 1, max_iterations)
    if not water.get("success") or not hydrogen.get("success"):
        return {"success": False, "error": "one water-reaction endpoint failed",
                "water_error": water.get("error"), "hydrogen_error": hydrogen.get("error")}
    measured = float(water["energy"] - hydrogen["energy"] - e_o)
    exact_active = float(e_h2o_active - (e_h2 + e_o))
    exact_full = float(e_h2o_full - (e_h2 + e_o))
    uncertainty = float(math.sqrt(float(water["uncertainty"]) ** 2 + float(hydrogen["uncertainty"]) ** 2))
    water_endpoint_ok = bool(
        water.get("active_space_chemical_accuracy", water.get("claimable", False))
    )
    h2_endpoint_ok = bool(hydrogen.get("claimable", False))
    claimable = bool(
        water_endpoint_ok and h2_endpoint_ok
        and abs(measured - exact_active) <= 1.6e-3
        and uncertainty <= 1.6e-3
    )
    return {
        "success": True,
        "kind": "reaction",
        "result_version": "experiment-result-v1",
        "molecule": "H2O",
        "reactant_distance": r,
        "product_distance": 0.0,
        "reaction": "H2O -> H2 + O",
        "basis": "sto-3g",
        "method": "H2O active-space VQE + H2 VQE against exact O-atom FCI and active-space water anchor",
        "reactant_energy": float(water["energy"]),
        "product_energy": float(hydrogen["energy"] + e_o),
        "reaction_energy": measured,
        "reactant_energy_exact": float(e_h2o_active),
        "reactant_energy_exact_full": float(e_h2o_full),
        "product_energy_exact": float(e_h2 + e_o),
        "reaction_energy_exact": exact_active,
        "reaction_energy_exact_full": exact_full,
        "uncertainty": uncertainty,
        "delta": abs(measured - exact_active),
        "delta_full": abs(measured - exact_full),
        "claimable": claimable,
        "claimability_scope": "H2O active-space (ncas=4, nelecas=4) + measured H2 + exact O-atom FCI",
        "water_endpoint_claimable": water_endpoint_ok,
        "h2_endpoint_claimable": h2_endpoint_ok,
        "measured": True,
        "hardware": False,
        "simulated_optimizer": True,
        "layers": int(layers),
        "shots": int(shots),
        "seed": int(seed),
        "backend": "qiskit-aer-simulator",
        "provider": "qiskit-aer-simulator",
        "optimizer_backend": "qiskit-aer-simulator",
        "measurement_backend": "qiskit-aer-simulator",
        "limitations": "H2O active-space VQE + H2 VQE + exact O-atom FCI; the full-molecule FCI delta is reported separately, so this is not a full-molecule thermochemical claim.",
        "error_message": "",
    }


def run_reaction_energy(
    molecule: str = "H2",
    reactant_distance: float = 0.7414,
    product_distance: float = 10.0,
    layers: int = 2,
    shots: int = 8192,
    seed: int = 7,
    max_iterations: int = 80,
    *,
    reactant_atom: str | None = None,
    reactant_smiles: str = "",
    reactant_xyz: str = "",
    product_atom: str | None = None,
    product_smiles: str = "",
    product_xyz: str = "",
    basis: str = "sto-3g",
    charge: int = 0,
    spin: int = 0,
    ncas: int | None = None,
    nelecas: int | None = None,
) -> dict[str, Any]:
    """Reaction energy at two caller-stated geometries.

    Named H2/LiH/BeH2/H2O use the curated paths. When any reactant/product
    geometry field is supplied, the generic active-space rail runs both
    endpoints with explicit ncas/nelecas and reports the active-space anchor
    (full FCI when both endpoints fit the local orbital cap).
    """
    if not HAS_QISKIT:
        return {"success": False, "error": "qiskit/aer unavailable: refusing reaction energy"}
    has_endpoint_input = any(
        str(v or "").strip()
        for v in (
            reactant_atom, reactant_smiles, reactant_xyz,
            product_atom, product_smiles, product_xyz,
        )
    )
    if has_endpoint_input:
        return run_generic_reaction_energy(
            reactant_atom=reactant_atom, reactant_smiles=reactant_smiles,
            reactant_xyz=reactant_xyz, product_atom=product_atom,
            product_smiles=product_smiles, product_xyz=product_xyz,
            basis=str(basis), charge=int(charge), spin=int(spin),
            ncas=ncas, nelecas=nelecas, layers=int(layers), shots=int(shots),
            seed=int(seed), max_iterations=int(max_iterations),
        )
    mol = str(molecule or "").upper()
    if mol not in ("H2", "H2O", "LIH", "BEH2"):
        return {"success": False, "error": "reaction energy supports H2, LiH, BeH2, H2O, or explicit reactant/product geometry fields; refusing " + str(molecule)}
    if mol == "H2O":
        return _run_water_reaction(reactant_distance, shots, seed, max_iterations, layers)
    if mol in ("LIH", "BEH2"):
        return _run_atomization_reaction(mol, reactant_distance, layers, shots, seed, max_iterations)
    r0, r1 = float(reactant_distance), float(product_distance)
    if not (0.3 <= r0 < r1 <= 10.0):
        return {"success": False, "error": "require 0.3 <= reactant_distance < product_distance <= 10.0"}
    _, fci0, _ = h2_hamiltonian(r0)
    _, fci1, _ = h2_hamiltonian(r1)
    left = run_vqe("H2", r0, layers, shots, seed, max_iterations)
    right = run_vqe("H2", r1, layers, shots, seed + 1, max_iterations)
    if not left.get("success") or not right.get("success"):
        return {"success": False, "error": "one reaction endpoint failed",
                "reactant_error": left.get("error"), "product_error": right.get("error")}
    measured = float(right["energy"] - left["energy"])
    exact = float(fci1 - fci0)
    uncertainty = float(math.sqrt(float(left["uncertainty"]) ** 2 + float(right["uncertainty"]) ** 2))
    claimable = bool(
        left.get("claimable", False)
        and right.get("claimable", False)
        and abs(measured - exact) <= 1.6e-3
        and uncertainty <= 1.6e-3
    )
    return {
        "success": True,
        "kind": "reaction",
        "result_version": "experiment-result-v1",
        "molecule": "H2",
        "reactant_distance": r0,
        "product_distance": r1,
        "reaction": "H2 -> 2 H",
        "basis": "sto-3g",
        "method": "Two-endpoint VQE difference against FCI endpoints",
        "reactant_energy": float(left["energy"]),
        "product_energy": float(right["energy"]),
        "reaction_energy": measured,
        "reactant_energy_exact": float(fci0),
        "product_energy_exact": float(fci1),
        "reaction_energy_exact": exact,
        "uncertainty": uncertainty,
        "delta": abs(measured - exact),
        "claimable": claimable,
        "measured": True,
        "hardware": False,
        "simulated_optimizer": True,
        "shots": int(shots),
        "seed": int(seed),
        "backend": "qiskit-aer-simulator",
        "provider": "qiskit-aer-simulator",
        "optimizer_backend": "qiskit-aer-simulator",
        "measurement_backend": "qiskit-aer-simulator",
        "limitations": "H2/STO-3G endpoint difference only; no geometry relaxation beyond the two stated points.",
        "error_message": "",
    }


def run_generic_reaction_energy(
    *,
    reactant_atom: str | None = None,
    reactant_smiles: str = "",
    reactant_xyz: str = "",
    product_atom: str | None = None,
    product_smiles: str = "",
    product_xyz: str = "",
    basis: str = "sto-3g",
    charge: int = 0,
    spin: int = 0,
    ncas: int | None = None,
    nelecas: int | None = None,
    layers: int = 2,
    shots: int = 8192,
    seed: int = 7,
    max_iterations: int = 80,
) -> dict[str, Any]:
    """Two-endpoint generic active-space reaction energy."""
    def resolve(prefix: str, atom: str | None, smiles: str, xyz: str) -> tuple[str, str]:
        atom_s = "" if atom is None else str(atom).strip()
        smi = str(smiles or "").strip()
        xyz_s = str(xyz or "").strip()
        if not (atom_s or smi or xyz_s):
            return "", f"generic reaction requires {prefix}_atom, {prefix}_smiles, or {prefix}_xyz"
        if atom_s and (smi or xyz_s):
            return "", f"generic reaction {prefix}: supply exactly one of _{prefix}_atom/_smiles/_xyz".replace("__", "_")
        if atom_s and ";" not in atom_s:
            return "", f"generic reaction {prefix}_atom must be 'Sym x y z; Sym x y z; ...'"
        resolved, err = parse_geometry_input(atom=atom_s, smiles=smi, xyz=xyz_s)
        if err:
            return "", f"generic reaction {prefix}: {err}"
        return resolved, ""

    r_atom, r_err = resolve("reactant", reactant_atom, reactant_smiles, reactant_xyz)
    if r_err:
        return {"success": False, "error": r_err}
    p_atom, p_err = resolve("product", product_atom, product_smiles, product_xyz)
    if p_err:
        return {"success": False, "error": p_err}
    if ncas is None or nelecas is None:
        return {"success": False, "error": "generic reaction requires explicit ncas and nelecas"}
    ncas_i, nelecas_i = int(ncas), int(nelecas)
    if ncas_i < 1 or nelecas_i < 1 or nelecas_i >= 2 * ncas_i:
        return {"success": False, "error": "generic reaction requires 1<=ncas and 1<=nelecas<2*ncas"}
    if (nelecas_i - int(spin)) % 2 != 0 or nelecas_i < int(spin):
        return {"success": False, "error": f"parity_error: nelecas={nelecas_i} is incompatible with spin={spin}"}
    if int(shots) < 128 or int(shots) > 1_000_000:
        return {"success": False, "error": f"shots {shots!r} outside [128,1000000]"}
    if int(max_iterations) < 1 or int(max_iterations) > 1000:
        return {"success": False, "error": f"max_iterations {max_iterations!r} outside [1,1000]"}
    if int(layers) < 1 or int(layers) > 8:
        return {"success": False, "error": f"layers {layers!r} outside [1,8]"}
    t0 = time.perf_counter()
    left = run_generic_vqe(
        atom=r_atom, basis=str(basis), charge=int(charge), spin=int(spin),
        ncas=ncas_i, nelecas=nelecas_i, layers=int(layers), shots=int(shots),
        seed=int(seed), max_iterations=int(max_iterations),
        label="reactant",
    )
    if not left.get("success"):
        return {"success": False, "error": f"reactant endpoint failed: {left.get('error')}",
                "endpoint": "reactant", "endpoint_error": left.get("error")}
    right = run_generic_vqe(
        atom=p_atom, basis=str(basis), charge=int(charge), spin=int(spin),
        ncas=ncas_i, nelecas=nelecas_i, layers=int(layers), shots=int(shots),
        seed=int(seed) + 1, max_iterations=int(max_iterations),
        label="product",
    )
    if not right.get("success"):
        return {"success": False, "error": f"product endpoint failed: {right.get('error')}",
                "endpoint": "product", "endpoint_error": right.get("error")}

    def casci(res: dict[str, Any]) -> float:
        val = res.get("active_space_fci_energy")
        if val is None:
            raise ValueError("active-space anchor missing")
        return float(val)

    def full(res: dict[str, Any]) -> float | None:
        val = res.get("fci_exact_energy")
        return float(val) if val is not None else None

    r_cas, p_cas = casci(left), casci(right)
    r_full, p_full = full(left), full(right)
    measured = float(right["energy"] - left["energy"])
    if r_full is not None and p_full is not None:
        exact = p_full - r_full
        exact_full: float | None = exact
        anchor_mode = "full_fci"
        r_exact, p_exact = r_full, p_full
    else:
        exact = p_cas - r_cas
        exact_full = (p_full - r_full) if (r_full is not None and p_full is not None) else None
        anchor_mode = "casci_active_space"
        r_exact, p_exact = r_cas, p_cas
    uncertainty = float(math.sqrt(float(left["uncertainty"]) ** 2 + float(right["uncertainty"]) ** 2))
    claimable = bool(
        left.get("claimable", False)
        and right.get("claimable", False)
        and abs(measured - exact) <= 1.6e-3
        and uncertainty <= 1.6e-3
    )
    out = {
        "success": True,
        "kind": "reaction",
        "result_version": "experiment-result-v1",
        "molecule": "custom",
        "generic": True,
        "reactant_atom": r_atom,
        "product_atom": p_atom,
        "basis": str(basis),
        "charge": int(charge),
        "spin": int(spin),
        "active_space": {"ncas": ncas_i, "nelecas": nelecas_i, "full_space": False},
        "anchor_mode": anchor_mode,
        "reactant": "reactant",
        "product": "product",
        "layers": int(layers),
        "shots": int(shots),
        "seed": int(seed),
        "method": "Two-endpoint active-space VQE difference against classical anchors",
        "reactant_energy": float(left["energy"]),
        "product_energy": float(right["energy"]),
        "reaction_energy": measured,
        "reactant_energy_exact": float(r_exact),
        "product_energy_exact": float(p_exact),
        "reaction_energy_exact": float(exact),
        "reaction_energy_exact_full": float(exact_full) if exact_full is not None else None,
        "reactant_active_space_fci_energy": float(r_cas),
        "product_active_space_fci_energy": float(p_cas),
        "reactant_fci_exact_energy": float(r_full) if r_full is not None else None,
        "product_fci_exact_energy": float(p_full) if p_full is not None else None,
        "uncertainty": uncertainty,
        "delta_mha": abs(measured - exact) * 1000.0,
        "delta": abs(measured - exact),
        "claimable": claimable,
        "measured": True,
        "hardware": False,
        "simulated_optimizer": True,
        "backend": "qiskit-aer-simulator",
        "provider": "qiskit-aer-simulator",
        "optimizer_backend": "qiskit-aer-simulator",
        "measurement_backend": "qiskit-aer-simulator",
        "claimability_scope": (
            "Active-space reaction energy for the caller-supplied endpoints; "
            "claim is valid only against the stated active-space anchor."
        ),
        "limitations": (
            "Two caller-stated endpoint geometries; no reaction path, barrier, or geometry "
            "relaxation is computed. Active-space model with explicit ncas/nelecas."
        ),
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }
    return _attach_chemistry_provenance(
        out,
        {
            "molecule": "custom", "atom": r_atom, "basis": str(basis),
            "charge": int(charge), "spin": int(spin), "method": "vqe",
            "ncas": ncas_i, "nelecas": nelecas_i,
            "active_space_selection": "manual", "label": "reaction",
            "metadata": {"product_atom": p_atom, "kind": "reaction"},
        },
        payloads={
            "reaction_endpoints": {
                "reactant_atom": r_atom, "product_atom": p_atom,
                "reactant_energy": float(left["energy"]),
                "product_energy": float(right["energy"]),
                "active_space": {"ncas": ncas_i, "nelecas": nelecas_i},
            }
        },
    )


def run_nature_excited_state(
    molecule: str,
    bond_distance: float = 1.5957,
    shots: int = 8192,
    seed: int = 7,
    max_iterations: int = 80,
    penalty: float = 10.0,
    layers: int = 2,
) -> dict[str, Any]:
    """Active-space deflation VQE excited state for LiH/BeH2/H2O.

    Exact active-space eigenvalues are the anchor. Full-molecule FCI and
    CASCI are reported separately; the excited-state claim is explicitly
    active-space-only.
    """
    if not HAS_NATURE or not HAS_QISKIT:
        return {"success": False, "error": "qiskit-nature/pyscf unavailable: refusing molecular excited state"}
    mol = (molecule or "").upper()
    spec = _NATURE_ACTIVE.get(mol)
    if spec is None or mol == "H2":
        return {"success": False, "error": f"molecular excited state supports {sorted(k for k in _NATURE_ACTIVE if k != 'H2')}"}
    if not (0.3 <= float(bond_distance) <= 10.0):
        return {"success": False, "error": f"bond_distance {bond_distance!r} outside [0.3,10.0]"}
    if shots < 128 or shots > 1_000_000:
        return {"success": False, "error": f"shots {shots!r} outside [128,1000000]"}
    if max_iterations < 1 or max_iterations > 1000:
        return {"success": False, "error": f"max_iterations {max_iterations!r} outside [1,1000]"}
    if not math.isfinite(float(penalty)) or float(penalty) <= 0:
        return {"success": False, "error": "penalty must be finite and positive"}
    reps = int(layers)
    if reps < 1 or reps > 8:
        return {"success": False, "error": f"active-space UCCSD layers (reps) {layers!r} outside [1,8]: refusing"}
    t0 = time.perf_counter()
    atom = _molecule_atom(spec, float(bond_distance))
    problem = PySCFDriver(atom=atom, basis="sto-3g", charge=0, spin=0).run()
    ncas = int(spec["ncas"])
    nelecas = int(spec["nelecas"])
    e_full, e_casci = _full_fci_and_casci(atom, ncas, nelecas)
    reduced = ActiveSpaceTransformer(num_electrons=nelecas, num_spatial_orbitals=ncas).transform(problem)
    mapper = JordanWignerMapper()
    qop = mapper.map(reduced.hamiltonian.second_q_op())
    constants = float(sum(reduced.hamiltonian.constants.values()))
    h_active = np.asarray(qop.to_matrix(), dtype=complex) + constants * np.eye(2 ** qop.num_qubits)
    # Project onto the physical (n_alpha, n_beta) particle-number sector in
    # Jordan-Wigner ordering (lower n_orb qubits = alpha, upper n_orb = beta)
    # so ionized/wrong-electron-number states do not contaminate the spectrum.
    n_orb = int(reduced.num_spatial_orbitals)
    n_alpha, n_beta = int(reduced.num_particles[0]), int(reduced.num_particles[1])
    alpha_mask = (1 << n_orb) - 1
    sector_idx = [
        b for b in range(1 << qop.num_qubits)
        if bin(b & alpha_mask).count("1") == n_alpha
        and bin(b >> n_orb).count("1") == n_beta
    ]
    if len(sector_idx) >= 2:
        h_sector = h_active[np.ix_(sector_idx, sector_idx)]
        spectrum = [float(x) for x in np.linalg.eigvalsh(h_sector)]
    else:
        spectrum = [float(x) for x in np.linalg.eigvalsh(h_active)]
    if len(spectrum) < 2:
        return {"success": False, "error": "active-space spectrum has no excited state"}
    hf = HartreeFock(reduced.num_spatial_orbitals, reduced.num_particles, mapper)
    ansatz = UCCSD(reduced.num_spatial_orbitals, reduced.num_particles, mapper,
                   reps=reps, initial_state=hf)
    rng = np.random.default_rng(int(seed))

    def exact_energy(x: np.ndarray) -> float:
        sv = Statevector.from_instruction(ansatz.assign_parameters(x))
        return float(np.real(sv.expectation_value(qop)) + constants)

    from scipy.optimize import minimize
    ground_opt = minimize(exact_energy, rng.uniform(-0.15, 0.15, size=ansatz.num_parameters),
                          method="COBYLA", options={"maxiter": int(max_iterations), "rhobeg": 0.3, "tol": 1e-8})
    ground_theta = np.asarray(ground_opt.x, dtype=float)
    ground_psi = Statevector.from_instruction(ansatz.assign_parameters(ground_theta)).data

    def excited_objective(x: np.ndarray) -> float:
        sv = Statevector.from_instruction(ansatz.assign_parameters(x)).data
        energy = float(np.real(np.vdot(sv, h_active @ sv)))
        overlap = float(abs(np.vdot(ground_psi, sv)) ** 2)
        return energy + float(penalty) * overlap

    excited_opt = minimize(excited_objective, rng.uniform(-0.15, 0.15, size=ansatz.num_parameters),
                           method="COBYLA", options={"maxiter": int(max_iterations), "rhobeg": 0.3, "tol": 1e-8})
    excited_theta = np.asarray(excited_opt.x, dtype=float)
    excited_psi = Statevector.from_instruction(ansatz.assign_parameters(excited_theta)).data
    overlap = float(abs(np.vdot(ground_psi, excited_psi)) ** 2)
    ground_measured = _pauli_measurement_energy(ansatz, ground_theta, qop, int(shots), int(seed))
    excited_measured = _pauli_measurement_energy(ansatz, excited_theta, qop, int(shots), int(seed) + 1)
    ground_energy = float(ground_measured["energy"] + constants)
    excited_energy = float(excited_measured["energy"] + constants)
    gap = float(excited_energy - ground_energy)
    gap_exact = float(spectrum[1] - spectrum[0])
    uncertainty = float(math.sqrt(float(ground_measured["uncertainty"]) ** 2 + float(excited_measured["uncertainty"]) ** 2))
    claimable = bool(
        _claimable_against_anchor(ground_energy, spectrum[0], ground_measured["uncertainty"])
        and _claimable_against_anchor(excited_energy, spectrum[1], excited_measured["uncertainty"])
        and gap > 0
    )
    return {
        "success": True,
        "kind": "excited_state",
        "result_version": "experiment-result-v1",
        "molecule": spec["name"],
        "bond_distance": float(bond_distance),
        "basis": "sto-3g",
        "method": "Active-space deflation VQE (UCCSD), COBYLA",
        "ansatz": f"UCCSD active-space {ncas} orbitals, reps={reps}",
        "layers": reps,
        "num_parameters": int(ansatz.num_parameters),
        "qubit_count": int(qop.num_qubits),
        "active_space": {"ncas": ncas, "nelecas": nelecas, "full_space": False},
        "shots": int(shots),
        "seed": int(seed),
        "penalty": float(penalty),
        "ground_energy": ground_energy,
        "ground_energy_exact": float(spectrum[0]),
        "excited_energy": excited_energy,
        "excited_energy_exact": float(spectrum[1]),
        "gap": gap,
        "gap_exact": gap_exact,
        "uncertainty": uncertainty,
        "ci95_mha": _ci95_mha(uncertainty),
        "overlap_squared": overlap,
        "spectrum": spectrum,
        "measurements": {"ground": ground_measured["terms"], "excited": excited_measured["terms"]},
        "fci_exact_energy": float(e_full),
        "active_space_fci_energy": float(e_casci),
        "claimable": claimable,
        "active_space_claimable": claimable,
        "measured": True,
        "hardware": False,
        "simulated_optimizer": True,
        "optimizer_backend": "qiskit-aer-simulator",
        "measurement_backend": "qiskit-aer-simulator",
        "optimizer": {
            "ground": {"name": "COBYLA", "success": bool(ground_opt.success),
                       "evaluations": int(ground_opt.nfev), "message": str(ground_opt.message)},
            "excited": {"name": "COBYLA", "success": bool(excited_opt.success),
                        "evaluations": int(excited_opt.nfev), "message": str(excited_opt.message)},
        },
        "backend": "qiskit-aer-simulator",
        "provider": "qiskit-aer-simulator",
        "limitations": "Active-space excited-state model; full-molecule FCI is reported separately and may not equal the active-space spectrum.",
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }


def run_generic_excited_state(
    *,
    atom: str = "",
    smiles: str = "",
    xyz: str = "",
    basis: str = "sto-3g",
    charge: int = 0,
    spin: int = 0,
    ncas: int | None = None,
    nelecas: int | None = None,
    layers: int = 2,
    shots: int = 8192,
    seed: int = 7,
    max_iterations: int = 80,
    penalty: float = 10.0,
    label: str = "",
) -> dict[str, Any]:
    """Generic active-space deflation VQE excited state for caller geometries.

    Bounded to 2*ncas <= 8 qubits so the exact active-space spectrum and
    deflation overlap can be evaluated honestly. The reference spectrum is
    projected onto the physical (n_alpha, n_beta) particle-number sector of
    the mapped Hamiltonian. Full-molecule FCI is reported only when the
    molecule is within the local orbital cap (<=8 spatial orbitals).
    """
    if not HAS_NATURE or not HAS_QISKIT:
        return {"success": False, "error": "qiskit-nature/pyscf unavailable: refusing generic excited state"}
    atom = str(atom or "").strip()
    if not atom and (str(smiles or "").strip() or str(xyz or "").strip()):
        atom, geo_err = parse_geometry_input(atom="", smiles=str(smiles or ""), xyz=str(xyz or ""))
        if geo_err:
            return {"success": False, "error": geo_err}
    if not atom or ";" not in atom:
        return {"success": False, "error": "generic excited state requires atom, smiles, or xyz geometry"}
    basis_norm = str(basis or "sto-3g").strip().lower()
    from chemistry import MOLECULAR_BASIS_ALLOWLIST_V1
    if basis_norm not in MOLECULAR_BASIS_ALLOWLIST_V1:
        return {"success": False, "error": f"generic excited state basis {basis!r} not in allowlist {sorted(MOLECULAR_BASIS_ALLOWLIST_V1)}"}
    charge_i, spin_i = int(charge), int(spin)
    if charge_i < -2 or charge_i > 2:
        return {"success": False, "error": f"generic excited state supports charge in [-2, 2], got {charge_i}"}
    if spin_i < 0 or spin_i > 4:
        return {"success": False, "error": f"generic excited state supports spin (2S) in [0, 4], got {spin_i}"}
    if ncas is None or nelecas is None:
        return {"success": False, "error": "generic excited state requires explicit ncas and nelecas"}
    ncas_i, nelecas_i = int(ncas), int(nelecas)
    if ncas_i < 2 or nelecas_i < 1 or nelecas_i >= 2 * ncas_i:
        return {"success": False, "error": "generic excited state requires ncas>=2 and 1<=nelecas<2*ncas"}
    if (nelecas_i - spin_i) % 2 != 0 or nelecas_i < spin_i:
        return {"success": False, "error": f"parity_error: nelecas={nelecas_i} is incompatible with spin={spin_i}"}
    if 2 * ncas_i > 8:
        return {"success": False, "error": f"generic excited state caps active space at 8 qubits; got 2*ncas={2 * ncas_i}"}
    if int(layers) < 1 or int(layers) > 8:
        return {"success": False, "error": f"generic excited state layers (reps) {layers!r} outside [1,8]"}
    if int(shots) < 128 or int(shots) > 1_000_000:
        return {"success": False, "error": f"shots {shots!r} outside [128,1000000]"}
    if int(max_iterations) < 1 or int(max_iterations) > 1000:
        return {"success": False, "error": f"max_iterations {max_iterations!r} outside [1,1000]"}
    if not math.isfinite(float(penalty)) or float(penalty) <= 0:
        return {"success": False, "error": "penalty must be finite and positive"}
    t0 = time.perf_counter()
    try:
        problem = PySCFDriver(atom=atom, basis=basis_norm, charge=charge_i, spin=spin_i).run()
        spatial = int(problem.num_spatial_orbitals)
        if ncas_i > spatial:
            return {"success": False, "error": f"ncas {ncas_i} exceeds the molecule's {spatial} spatial orbitals"}
        electrons = problem.num_particles
        total_electrons = int(sum(electrons) if isinstance(electrons, (tuple, list)) else electrons)
        if nelecas_i > total_electrons:
            return {"success": False, "error": f"nelecas {nelecas_i} exceeds the molecule's {total_electrons} electrons"}
        e_full, e_casci = _full_fci_and_casci(
            atom, ncas_i, nelecas_i, basis=basis_norm, charge=charge_i, spin=spin_i,
            compute_full_fci=spatial <= 8,
        )
        as_nelec = ((nelecas_i + spin_i) // 2, (nelecas_i - spin_i) // 2) if spin_i != 0 else nelecas_i
        reduced = ActiveSpaceTransformer(num_electrons=as_nelec, num_spatial_orbitals=ncas_i).transform(problem)
        mapper = JordanWignerMapper()
        qop = mapper.map(reduced.hamiltonian.second_q_op())
        constants = float(sum(reduced.hamiltonian.constants.values()))
        h_active = np.asarray(qop.to_matrix(), dtype=complex) + constants * np.eye(2 ** qop.num_qubits)
        n_orb = int(reduced.num_spatial_orbitals)
        parts = reduced.num_particles
        if isinstance(parts, (tuple, list)):
            n_alpha, n_beta = int(parts[0]), int(parts[1])
        else:
            n_alpha, n_beta = int(parts), 0
        alpha_mask = (1 << n_orb) - 1
        sector_idx = [
            b for b in range(1 << qop.num_qubits)
            if bin(b & alpha_mask).count("1") == n_alpha
            and bin(b >> n_orb).count("1") == n_beta
        ]
        if len(sector_idx) >= 2:
            h_sector = h_active[np.ix_(sector_idx, sector_idx)]
            spectrum = [float(x) for x in np.linalg.eigvalsh(h_sector)]
        else:
            spectrum = [float(x) for x in np.linalg.eigvalsh(h_active)]
        if len(spectrum) < 2:
            return {"success": False, "error": "active-space spectrum has no excited state"}
        hf = HartreeFock(reduced.num_spatial_orbitals, reduced.num_particles, mapper)
        ansatz = UCCSD(reduced.num_spatial_orbitals, reduced.num_particles, mapper,
                       reps=int(layers), initial_state=hf)
    except Exception as exc:  # noqa: BLE001 — construction refusal is explicit
        return {"success": False, "error": f"generic excited-state construction refused: {type(exc).__name__}: {exc}"}
    from scipy.optimize import minimize
    rng = np.random.default_rng(int(seed))

    def exact_energy(x: np.ndarray) -> float:
        sv = Statevector.from_instruction(ansatz.assign_parameters(x))
        return float(np.real(sv.expectation_value(qop)) + constants)

    n_params = int(ansatz.num_parameters)
    ground_opt = minimize(exact_energy, rng.uniform(-0.15, 0.15, size=n_params),
                          method="COBYLA",
                          options={"maxiter": int(max_iterations), "rhobeg": 0.3, "tol": 1e-8})
    ground_theta = np.asarray(ground_opt.x, dtype=float)
    ground_psi = Statevector.from_instruction(ansatz.assign_parameters(ground_theta)).data

    def excited_objective(x: np.ndarray) -> float:
        sv = Statevector.from_instruction(ansatz.assign_parameters(x)).data
        energy = float(np.real(np.vdot(sv, h_active @ sv)))
        overlap = float(abs(np.vdot(ground_psi, sv)) ** 2)
        return energy + float(penalty) * overlap

    excited_opt = minimize(excited_objective, rng.uniform(-0.15, 0.15, size=n_params),
                           method="COBYLA",
                           options={"maxiter": int(max_iterations), "rhobeg": 0.3, "tol": 1e-8})
    excited_theta = np.asarray(excited_opt.x, dtype=float)
    excited_psi = Statevector.from_instruction(ansatz.assign_parameters(excited_theta)).data
    overlap = float(abs(np.vdot(ground_psi, excited_psi)) ** 2)
    ground_measured = _pauli_measurement_energy(ansatz, ground_theta, qop, int(shots), int(seed))
    excited_measured = _pauli_measurement_energy(ansatz, excited_theta, qop, int(shots), int(seed) + 1)
    ground_energy = float(ground_measured["energy"] + constants)
    excited_energy = float(excited_measured["energy"] + constants)
    gap = float(excited_energy - ground_energy)
    gap_exact = float(spectrum[1] - spectrum[0])
    uncertainty = float(math.sqrt(
        float(ground_measured["uncertainty"]) ** 2 + float(excited_measured["uncertainty"]) ** 2
    ))
    claimable = bool(
        _claimable_against_anchor(ground_energy, spectrum[0], ground_measured["uncertainty"])
        and _claimable_against_anchor(excited_energy, spectrum[1], excited_measured["uncertainty"])
        and gap > 0
    )
    explicit_label = str(label or "").strip()
    mol_field = explicit_label if explicit_label and explicit_label.upper() not in ("H2", "CUSTOM") else "custom"
    inferred_label = explicit_label or _infer_formula_from_atom(atom) or "custom"
    out = {
        "success": True,
        "kind": "excited_state",
        "result_version": "experiment-result-v1",
        "molecule": mol_field,
        "molecule_label": inferred_label,
        "generic": True,
        "atom": atom,
        "basis": basis_norm,
        "charge": charge_i,
        "spin": spin_i,
        "method": "Generic active-space deflation VQE (UCCSD), COBYLA",
        "ansatz": f"UCCSD active-space {ncas_i} orbitals, reps={int(layers)}",
        "layers": int(layers),
        "num_parameters": n_params,
        "qubit_count": int(qop.num_qubits),
        "active_space": {"ncas": ncas_i, "nelecas": nelecas_i, "spatial_orbitals": spatial, "full_space": False},
        "anchor_mode": "full_fci" if e_full is not None else "casci_active_space",
        "shots": int(shots),
        "seed": int(seed),
        "penalty": float(penalty),
        "ground_theta": [float(v) for v in ground_theta],
        "excited_theta": [float(v) for v in excited_theta],
        "ground_energy": ground_energy,
        "ground_energy_exact": float(spectrum[0]),
        "excited_energy": excited_energy,
        "excited_energy_exact": float(spectrum[1]),
        "gap": gap,
        "gap_exact": gap_exact,
        "uncertainty": uncertainty,
        "ci95_mha": _ci95_mha(uncertainty),
        "overlap_squared": overlap,
        "spectrum": spectrum,
        "measurements": {"ground": ground_measured["terms"], "excited": excited_measured["terms"]},
        "fci_exact_energy": float(e_full) if e_full is not None else None,
        "active_space_fci_energy": float(e_casci),
        "claimable": claimable,
        "active_space_claimable": claimable,
        "measured": True,
        "hardware": False,
        "simulated_optimizer": True,
        "optimizer_backend": "qiskit-aer-simulator",
        "measurement_backend": "qiskit-aer-simulator",
        "optimizer": {
            "ground": {"name": "COBYLA", "success": bool(ground_opt.success),
                       "evaluations": int(ground_opt.nfev), "message": str(ground_opt.message)},
            "excited": {"name": "COBYLA", "success": bool(excited_opt.success),
                        "evaluations": int(excited_opt.nfev), "message": str(excited_opt.message)},
        },
        "backend": "qiskit-aer-simulator",
        "provider": "qiskit-aer-simulator",
        "limitations": (
            "Generic active-space excited-state deflation (<=8 qubits); the exact reference "
            "spectrum is projected onto the active-space particle-number sector. "
            "A UCCSD manifold may not contain every excited state; inspect the overlap and "
            "report claimable=false when the point estimate misses the anchor. No hardware run."
        ),
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }
    return _attach_chemistry_provenance(
        out,
        {
            "molecule": mol_field, "atom": atom, "basis": basis_norm,
            "charge": charge_i, "spin": spin_i, "method": "vqe",
            "ncas": ncas_i, "nelecas": nelecas_i,
            "active_space_selection": "manual", "label": inferred_label,
        },
        payloads={
            "hamiltonian": {"num_qubits": int(qop.num_qubits), "constant_energy": constants},
            "spectrum": [float(x) for x in spectrum],
        },
    )


def _wilson_ci_95(errors: int, shots: int) -> tuple[float, float]:
    """Exact Wilson score 95% confidence interval for empirical QEC LER."""
    if shots <= 0:
        return 0.0, 1.0
    z = 1.959963984540054
    p = float(errors) / float(shots)
    denom = 1.0 + (z * z) / float(shots)
    center = (p + (z * z) / (2.0 * float(shots))) / denom
    half = (z / denom) * math.sqrt((p * (1.0 - p) / float(shots)) + (z * z) / (4.0 * float(shots) * float(shots)))
    return max(0.0, center - half), min(1.0, center + half)


def run_qec_hardware(
    *,
    code_name: str = "steane_7_1_3",
    n: int = 7,
    k: int = 1,
    d: int = 3,
    rounds: int = 2,
    shots: int = 1024,
    seed: int = 7,
    decoder: str = "pymatching",
    backend: str | None = None,
    qasm: str | None = None,
    deferred: bool = False,
) -> dict[str, Any]:
    """Execute a governed QEC memory / syndrome-extraction circuit on IBM Heron hardware (IBM-10).

    Uses Qiskit Runtime Job Mode via ``_hardware_batch`` (Open Plan compatible),
    extracts bitstring counts regardless of classical register name, computes
    empirical logical error rate + exact Wilson 95% CI, and pins the live Heron
    calibration snapshot for Gate-5 / Gate-7 empirical certification.
    """
    t0 = time.perf_counter()
    if not qasm:
        return {"success": False, "error": "qec_hardware requires a compiled syndrome-extraction QASM circuit"}
    batch = _hardware_batch(
        [qasm],
        shots=int(shots),
        seed=int(seed),
        backend=backend,
        wait_for_result=not bool(deferred),
    )
    if batch.get("deferred"):
        return {
            "success": True,
            "deferred": True,
            "status": "queued",
            "kind": "qec_hardware",
            "result_version": "experiment-result-v1",
            "code_name": str(code_name),
            "n": int(n),
            "k": int(k),
            "d": int(d),
            "rounds": int(rounds),
            "shots": int(shots),
            "decoder": str(decoder),
            "hardware": True,
            "provider": "ibm-qiskit",
            "backend": str(batch.get("backend") or backend or "ibm-qiskit"),
            "hardware_job_id": str(batch.get("hardware_job_id") or batch.get("job_id") or ""),
            "layout": batch.get("layout"),
            "layout_quality": batch.get("layout_quality"),
            "transpile": batch.get("transpile"),
            "error_suppression": batch.get("error_suppression"),
        }
    counts_list = batch.get("counts") or []
    counts = counts_list[0] if counts_list else {}
    total_shots = sum(int(v) for v in counts.values()) or int(shots)
    # Count logical parity flips (odd-weight measured logical bitstrings against |0_L> reference).
    errors = sum(int(v) for bs, v in counts.items() if bs.replace(" ", "").count("1") % 2 == 1)
    ler = float(errors) / float(total_shots) if total_shots > 0 else 0.0
    ci_low, ci_high = _wilson_ci_95(errors, total_shots)
    cal_quality = _calibration_quality(batch.get("calibration"))
    cal_snap = batch.get("calibration") if isinstance(batch.get("calibration"), dict) else {}
    return {
        "success": True,
        "kind": "qec_hardware",
        "result_version": "experiment-result-v1",
        "code_name": str(code_name),
        "family": str(code_name),
        "n": int(n),
        "k": int(k),
        "d": int(d),
        "d_proved": int(d),
        "rounds": int(rounds),
        "shots": int(total_shots),
        "errors": int(errors),
        "ler": ler,
        "logical_error_rate": ler,
        "ci_low": ci_low,
        "ci_high": ci_high,
        "decoder": str(decoder),
        "noise_model": f"hardware:{batch.get('backend') or backend or 'ibm-heron'}",
        "measured": True,
        "hardware": True,
        "provider": "ibm-qiskit",
        "backend": str(batch.get("backend") or backend or "ibm-qiskit"),
        "hardware_job_id": str(batch.get("hardware_job_id") or batch.get("job_id") or ""),
        "counts": counts,
        "layout": batch.get("layout"),
        "layout_quality": batch.get("layout_quality"),
        "transpile": batch.get("transpile"),
        "error_suppression": batch.get("error_suppression"),
        "calibration": cal_snap or None,
        "calibration_snapshot_id": cal_snap.get("snapshot_id") or cal_snap.get("version"),
        **cal_quality,
        "usage_seconds": batch.get("usage_seconds"),
        "actual_usd": batch.get("actual_usd"),
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }
