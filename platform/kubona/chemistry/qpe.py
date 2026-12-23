"""Executable Quantum Phase Estimation circuit for bounded active-space chemistry.

This module implements a real, executable QPE circuit on a canonical chemistry
problem's active-space Hamiltonian:

  * Builds the Jordan-Wigner active-space qubit Hamiltonian through the same
    Qiskit-Nature / PySCF bridge used by the SKQD lane (ncas <= 2 => <= 4
    system qubits, <= 512 Pauli terms).
  * Prepares the Hartree-Fock reference state.
  * Applies QPE with an adaptive phase window taken from *classical processor
    bounds* only: a Gershgorin interval of the active-space Hamiltonian matrix
    (`lo, hi`) maps all eigenvalues into [0, 1) without using an exact-energy
    shortcut. Control powers use exact matrix-exponential unitaries synthesized
    as circuits (`scipy.linalg.expm` -> ``UnitaryGate``), so the QPE phase is
    not contaminated by Trotter approximation error.
  * Samples the evaluation register on Qiskit Aer and reports the modal phase
    energy, phase resolution, top phase outcomes, and an independent PySCF
    CASCI active-space anchor. Simulator only: no hardware/QPU claim.
"""

from __future__ import annotations

import math
from typing import Any

from .constants import MOLECULAR_BASIS_ALLOWLIST_V1
from .geometry import atom_from_problem
from .problem import ProblemValidationError, require_supported_problem
from .provenance import attach_provenance

QPE_SCHEMA = "kubona.chemistry.qpe/v1"
MAX_QPE_ACTIVE_ORBITALS = 2       # <= 4 Jordan-Wigner qubits (matrix dim <= 16)
MAX_QPE_EVALUATION_QUBITS = 12
MIN_QPE_EVALUATION_QUBITS = 3
MAX_QPE_TERMS = 512


def _timing() -> float:
    import time
    return time.perf_counter()


def _gershgorin_interval(matrix: Any) -> tuple[float, float]:
    """Certified eigenvalue interval for a dense Hermitian matrix."""
    import numpy as np

    n = int(matrix.shape[0])
    lo = float("inf")
    hi = float("-inf")
    for i in range(n):
        diag = float(np.real(matrix[i, i]))
        off = float(np.sum(np.abs(matrix[i, :]))) - abs(float(matrix[i, i]))
        lo = min(lo, diag - off)
        hi = max(hi, diag + off)
    if not (math.isfinite(lo) and math.isfinite(hi)) or hi - lo <= 0.0:
        raise ValueError(f"ill-defined Gershgorin interval [{lo}, {hi}]")
    return lo, hi


def _extract_active_space(spec: dict[str, Any], norm: dict[str, Any]) -> tuple[int, int]:
    active = norm["method"].get("active_space") or {}
    ncas = active.get("ncas") if active.get("ncas") is not None else spec.get("ncas")
    nelecas = active.get("nelecas") if active.get("nelecas") is not None else spec.get("nelecas")
    if ncas is None or nelecas is None:
        raise ProblemValidationError(
            "unsupported_active_space",
            "executable QPE requires explicit ncas and nelecas",
        )
    if isinstance(ncas, bool) or isinstance(nelecas, bool):
        raise ProblemValidationError("invalid_problem", "ncas and nelecas must be integers")
    try:
        ncas_i = int(ncas)
        nelecas_i = int(nelecas)
    except (TypeError, ValueError) as exc:
        raise ProblemValidationError("invalid_problem", "ncas and nelecas must be integers") from exc
    if ncas_i < 1 or ncas_i > MAX_QPE_ACTIVE_ORBITALS:
        raise ProblemValidationError(
            "unsupported_active_space",
            f"executable QPE caps active space at {MAX_QPE_ACTIVE_ORBITALS} spatial orbitals "
            f"(<= {2 * MAX_QPE_ACTIVE_ORBITALS} system qubits), got ncas={ncas_i}",
        )
    if nelecas_i < 1 or nelecas_i > 2 * ncas_i:
        raise ProblemValidationError(
            "unsupported_active_space",
            f"nelecas={nelecas_i} incompatible with ncas={ncas_i}",
        )
    return ncas_i, nelecas_i


def _casci_anchor(
    *,
    atom: str,
    basis: str,
    charge: int,
    spin: int,
    ncas: int,
    nelecas: int,
) -> float:
    """Independent PySCF CASCI active-space total-energy anchor."""
    from pyscf import gto, mcscf, scf

    mol = gto.M(atom=atom, basis=basis, charge=charge, spin=spin, verbose=0)
    mf = scf.RHF(mol) if spin == 0 else scf.ROHF(mol)
    mf.conv_tol = 1e-10
    mf.max_cycle = 200
    mf.kernel()
    if not mf.converged:
        raise RuntimeError("reference SCF did not converge while computing QPE anchor")
    nelecas_spec: Any = nelecas if spin == 0 else ((nelecas + spin) // 2, (nelecas - spin) // 2)
    cas = mcscf.CASCI(mf, ncas, nelecas_spec)
    return float(cas.kernel()[0])


def run_qpe(
    spec: dict[str, Any],
    *,
    n_eval: int | None = None,
    shots: int = 2048,
    seed: int = 7,
    target_accuracy_mha: float | None = None,
    preflight: bool = False,
    store: Any | None = None,
) -> dict[str, Any]:
    """Execute bounded active-space QPE and compare with the CASCI anchor.

    With ``preflight=True`` only the certified Gershgorin phase window and
    resolution/accuracy advisor are computed before any circuit is built or
    executed; the returned envelope is explicitly marked as a preflight
    estimate with no energy estimate or claim.
    """
    t0 = _timing()
    if not isinstance(spec, dict):
        return {"success": False, "kind": "chemistry_qpe",
                "error": "QPE spec must be a JSON object", "error_code": "invalid_problem"}
    if "preflight" in spec:
        preflight = spec.get("preflight")
    if not isinstance(preflight, bool):
        return {"success": False, "kind": "chemistry_qpe",
                "error": "preflight must be a boolean", "error_code": "invalid_problem"}
    try:
        norm = require_supported_problem(spec)
        basis = str(norm["method"]["basis"])
        if basis not in MOLECULAR_BASIS_ALLOWLIST_V1:
            raise ProblemValidationError("unsupported_basis", f"basis {basis!r} not allowlisted")
        charge = int(norm["system"]["charge"])
        spin = int(norm["system"]["spin"])
        if not (-2 <= charge <= 2):
            raise ProblemValidationError("unsupported_input", "executable QPE supports charge in [-2,2]")
        if not (0 <= spin <= 4):
            raise ProblemValidationError("unsupported_input", "executable QPE supports spin in [0,4]")
        ncas, nelecas = _extract_active_space(spec, norm)
        if (nelecas - spin) % 2 != 0 or nelecas < spin:
            raise ProblemValidationError(
                "unsupported_active_space",
                f"active space nelecas={nelecas} incompatible with spin={spin}",
            )
        _, atom = atom_from_problem(norm)
    except ProblemValidationError as exc:
        return {"success": False, "kind": "chemistry_qpe",
                "error": str(exc), "error_code": exc.code}

    explicit_n_eval = n_eval is not None or spec.get("n_eval") is not None
    raw_n_eval = n_eval if n_eval is not None else spec.get("n_eval", 10)
    if isinstance(raw_n_eval, bool) or not isinstance(raw_n_eval, int):
        return {"success": False, "kind": "chemistry_qpe",
                "error": "n_eval must be an integer", "error_code": "invalid_problem"}
    if not (MIN_QPE_EVALUATION_QUBITS <= raw_n_eval <= MAX_QPE_EVALUATION_QUBITS):
        return {"success": False, "kind": "chemistry_qpe",
                "error": f"n_eval must be in [{MIN_QPE_EVALUATION_QUBITS},{MAX_QPE_EVALUATION_QUBITS}]",
                "error_code": "invalid_problem"}
    raw_target = target_accuracy_mha if target_accuracy_mha is not None else spec.get("target_accuracy_mha")
    target_mha: float | None = None
    if raw_target is not None:
        if isinstance(raw_target, bool) or not isinstance(raw_target, (int, float)):
            return {"success": False, "kind": "chemistry_qpe",
                    "error": "target_accuracy_mha must be a number in [0.01, 1000]", "error_code": "invalid_problem"}
        target_mha = float(raw_target)
        if not (math.isfinite(target_mha) and 0.01 <= target_mha <= 1000.0):
            return {"success": False, "kind": "chemistry_qpe",
                    "error": "target_accuracy_mha must be a finite number in [0.01, 1000]", "error_code": "invalid_problem"}
    if isinstance(shots, bool) or not isinstance(shots, int) or shots < 128 or shots > 50000:
        return {"success": False, "kind": "chemistry_qpe",
                "error": "shots must be an integer in [128,50000]", "error_code": "invalid_problem"}
    if isinstance(seed, bool) or not isinstance(seed, int):
        return {"success": False, "kind": "chemistry_qpe",
                "error": "seed must be an integer", "error_code": "invalid_problem"}

    try:
        from qiskit import QuantumCircuit, transpile
        from qiskit.circuit.library import QFTGate, UnitaryGate
        from qiskit.quantum_info import Statevector
        from qiskit_aer import AerSimulator
        from qiskit_nature.second_q.circuit.library import HartreeFock
        from qiskit_nature.second_q.drivers import PySCFDriver
        from qiskit_nature.second_q.transformers import ActiveSpaceTransformer
        from kubona.mitigation.ansatz import taper_fermionic_hamiltonian
        from scipy.linalg import expm
        import numpy as np
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_qpe",
                "error": f"QPE dependencies unavailable: {type(exc).__name__}: {exc}",
                "error_code": "unsupported_method"}

    try:
        qproblem = PySCFDriver(atom=atom, basis=basis, charge=charge, spin=spin).run()
        as_nelec: Any = nelecas if spin == 0 else ((nelecas + spin) // 2, (nelecas - spin) // 2)
        reduced = ActiveSpaceTransformer(
            num_electrons=as_nelec, num_spatial_orbitals=ncas,
        ).transform(qproblem)
        mapped = taper_fermionic_hamiltonian(reduced, mode="jordan_wigner")
        mapper = mapped["mapper"]
        qop = mapped["qubit_op"]
        n_qubits = int(qop.num_qubits)
        if n_qubits != 2 * ncas:
            return {"success": False, "kind": "chemistry_qpe",
                    "error": f"Jordan-Wigner operator has {n_qubits} qubits, expected {2 * ncas}",
                    "error_code": "numerical_error"}
        term_count = int(len(qop))
        if term_count > MAX_QPE_TERMS:
            return {"success": False, "kind": "chemistry_qpe",
                    "error": f"active-space Hamiltonian has {term_count} Pauli terms (> {MAX_QPE_TERMS} cap)",
                    "error_code": "unsupported_active_space"}
        hf_state = HartreeFock(reduced.num_spatial_orbitals, reduced.num_particles, mapper)
        nuclear_repulsion = float(getattr(reduced, "nuclear_repulsion_energy", 0.0) or 0.0)
        if not math.isfinite(nuclear_repulsion):
            raise ValueError("non-finite nuclear repulsion energy")
    except ProblemValidationError as exc:
        return {"success": False, "kind": "chemistry_qpe", "error": str(exc), "error_code": exc.code}
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_qpe",
                "error": f"active-space Hamiltonian preparation failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}

    try:
        mat = qop.to_matrix()
        arr = mat.toarray() if hasattr(mat, "toarray") else np.asarray(mat)
        arr = np.asarray(arr, dtype=complex)
        if arr.shape != (1 << n_qubits, 1 << n_qubits):
            raise ValueError(f"unexpected Hamiltonian shape {arr.shape}")
        if float(np.max(np.abs(arr - arr.conj().T))) > 1e-8:
            raise ValueError("active-space Hamiltonian is not Hermitian")
        if float(np.max(np.abs(arr.imag))) > 1e-8:
            raise ValueError("active-space Hamiltonian has unexpected imaginary entries")
        hmat = np.asarray(arr.real, dtype=float)
        hf_vec = np.asarray(Statevector.from_instruction(hf_state).data, dtype=complex)
        hf_energy = float(np.real(hf_vec.conj() @ (hmat @ hf_vec)))
        lo, hi = _gershgorin_interval(hmat)
        # Slight widening ensures every eigenvalue lies strictly inside the
        # phase window and avoids edge wrap at 0/1.
        margin = max(1e-9, 1e-6 * (hi - lo))
        window_shift = float(lo - margin)
        window_width = float((hi - lo) + 2.0 * margin)
        if window_width <= 0.0 or not math.isfinite(window_width):
            raise ValueError("invalid QPE phase window")
        # Resolution advisor (computed before the Aer circuit runs): the
        # phase bin width is window_width / 2^n_eval and the worst-case
        # quantization error is half a bin (accuracy_bound_mha), both derived
        # from the certified Gershgorin window — never an exact-energy shortcut.
        def _resolution_mha(n_eval_bits: int) -> float:
            return float(window_width / float(1 << n_eval_bits) * 1000.0)

        def _accuracy_bound_mha(n_eval_bits: int) -> float:
            return _resolution_mha(n_eval_bits) / 2.0

        min_n_eval_chem = int(max(
            MIN_QPE_EVALUATION_QUBITS,
            math.ceil(math.log2(window_width / (2.0 * 0.0016))) if window_width > 2.0 * 0.0016 else 0,
        ))
        if target_mha is not None:
            target_ha = target_mha / 1000.0
            required_n_eval = int(max(
                MIN_QPE_EVALUATION_QUBITS,
                math.ceil(math.log2(window_width / (2.0 * target_ha))) if window_width > 2.0 * target_ha else 0,
            ))
            if required_n_eval > MAX_QPE_EVALUATION_QUBITS:
                return {"success": False, "kind": "chemistry_qpe",
                        "error": (f"target_accuracy_mha={target_mha} requires n_eval>={required_n_eval}, "
                                  f"above max {MAX_QPE_EVALUATION_QUBITS}: refusing before circuit execution"),
                        "error_code": "invalid_problem"}
            if explicit_n_eval and raw_n_eval < required_n_eval and not preflight:
                return {"success": False, "kind": "chemistry_qpe",
                        "error": (f"requested n_eval={raw_n_eval} accuracy bound {_accuracy_bound_mha(raw_n_eval):.4f} mHa "
                                  f"cannot meet target_accuracy_mha={target_mha}; use n_eval>={required_n_eval} "
                                  "or omit n_eval for auto-selection"),
                        "error_code": "invalid_problem"}
            raw_n_eval = raw_n_eval if explicit_n_eval else required_n_eval
        if not (MIN_QPE_EVALUATION_QUBITS <= raw_n_eval <= MAX_QPE_EVALUATION_QUBITS):
            return {"success": False, "kind": "chemistry_qpe",
                    "error": f"selected n_eval={raw_n_eval} outside [{MIN_QPE_EVALUATION_QUBITS},{MAX_QPE_EVALUATION_QUBITS}]",
                    "error_code": "invalid_problem"}
        min_n_eval_for_target = (
            None if target_mha is None else int(max(
                MIN_QPE_EVALUATION_QUBITS,
                math.ceil(math.log2(window_width / (2.0 * (target_mha / 1000.0))))
                if window_width > 2.0 * (target_mha / 1000.0) else 0,
            ))
        )
        m = int(raw_n_eval)
        resolution_mha = float(_resolution_mha(m))
        accuracy_bound_mha = float(_accuracy_bound_mha(m))
        accuracy_warning = None
        if target_mha is not None:
            if accuracy_bound_mha > target_mha + 1e-12:
                accuracy_warning = (
                    f"requested n_eval={m} yields phase-bin accuracy bound {accuracy_bound_mha:.4f} mHa, "
                    f"above target_accuracy_mha={target_mha}; use n_eval>={min_n_eval_for_target}"
                )
            target_met = bool(accuracy_bound_mha <= target_mha + 1e-12)
        else:
            target_met = None
            if accuracy_bound_mha > 1.6:
                accuracy_warning = (
                    f"requested n_eval={m} yields phase-bin accuracy bound {accuracy_bound_mha:.4f} mHa, "
                    f"above the 1.6 mHa chemical-accuracy limit; use n_eval>={min_n_eval_chem}"
                )
        if preflight:
            return {
                "success": True,
                "ok": True,
                "kind": "chemistry_qpe",
                "preflight": True,
                "result_version": "experiment-result-v1",
                "schema_version": QPE_SCHEMA,
                "molecule": norm["system"].get("formula") or "custom",
                "basis": basis,
                "charge": charge,
                "spin": spin,
                "active_space": {"ncas": ncas, "nelecas": nelecas, "full_space": False},
                "n_system_qubits": int(n_qubits),
                "n_evaluation_qubits": int(m),
                "total_qubits": int(n_qubits + m),
                "pauli_term_count": int(term_count),
                "shots": int(shots),
                "seed": int(seed),
                "phase_window_width": float(window_width),
                "phase_window_width_hartree": float(window_width),
                "resolution_mha": resolution_mha,
                "accuracy_bound_mha": accuracy_bound_mha,
                "min_n_eval_for_chemical_accuracy": int(min_n_eval_chem),
                "min_n_eval_for_target_accuracy": min_n_eval_for_target,
                "target_accuracy_mha": target_mha,
                "target_accuracy_met": target_met,
                "meets_chemical_accuracy_resolution": bool(accuracy_bound_mha <= 1.6),
                "accuracy_warning": accuracy_warning,
                "warning": accuracy_warning,
                "phase_window": {
                    "unit": "hartree",
                    "gershgorin_lower_hartree": float(lo),
                    "gershgorin_upper_hartree": float(hi),
                    "shift_hartree": float(window_shift),
                    "width_hartree": float(window_width),
                    "phase_window_width": float(window_width),
                    "bound_policy": "classical_gershgorin_bound_no_anchor_shortcut",
                    "resolution_hartree": resolution_mha / 1000.0,
                    "resolution_mha": resolution_mha,
                    "accuracy_bound_hartree": resolution_mha / 2000.0,
                    "accuracy_bound_mha": accuracy_bound_mha,
                    "min_n_eval_for_chemical_accuracy": int(min_n_eval_chem),
                    "meets_chemical_accuracy": bool(accuracy_bound_mha <= 1.6),
                    "accuracy_warning": accuracy_warning,
                },
                "evidence_class": "qpe_preflight_resolution_estimate",
                "claimable": False,
                "measured": False,
                "simulated": True,
                "hardware": False,
                "backend": "classical-gershgorin-preflight",
                "provider": "classical-gershgorin-preflight",
                "limitations": (
                    "Preflight resolution/accuracy estimate from the certified Gershgorin phase window only; "
                    "no QPE circuit was built or executed, no energy estimate is reported, and no hardware/claimable evidence exists."
                ),
                "execution_time_ms": (_timing() - t0) * 1000.0,
                "error_message": "",
            }
        time_unit = 2.0 * math.pi / window_width
        e_casci = _casci_anchor(
            atom=atom, basis=basis, charge=charge, spin=spin,
            ncas=ncas, nelecas=nelecas,
        )
        # Independent cross-check that the qubit Hamiltonian describes the same
        # active-space problem as the PySCF CASCI anchor.
        hmat_eigs = np.linalg.eigvalsh(hmat)
        e_from_qop = float(hmat_eigs[0] + nuclear_repulsion)
        if not math.isclose(e_from_qop, e_casci, rel_tol=0.0, abs_tol=1e-5):
            raise ValueError(
                f"active-space qubit Hamiltonian ground {e_from_qop:.8f} disagrees with "
                f"PySCF CASCI anchor {e_casci:.8f}"
            )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_qpe",
                "error": f"QPE classical preparation failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}

    try:
        shifted = hmat - window_shift * np.eye(1 << n_qubits)
        qc = QuantumCircuit(n_qubits + m, m)
        for j in range(m):
            qc.h(n_qubits + j)
        qc.compose(hf_state, qubits=list(range(n_qubits)), inplace=True)
        for j in range(m):
            # exp(+i (H-shift) t 2^j) maps eigenvalue E to phase (E-shift)/W.
            unitary = expm(1j * shifted * time_unit * (2 ** j))
            qc.append(UnitaryGate(unitary, label=f"U^{2 ** j}").control(1),
                      [n_qubits + j] + list(range(n_qubits)))
        qc.append(QFTGate(m).inverse(), list(range(n_qubits, n_qubits + m)))
        for j in range(m):
            qc.measure(n_qubits + j, j)
        transpiled = transpile(
            qc, basis_gates=["rx", "ry", "rz", "h", "cx"],
            optimization_level=1, seed_transpiler=int(seed),
        )
        sim = AerSimulator(seed_simulator=int(seed))
        raw_counts = sim.run(transpiled, shots=int(shots)).result().get_counts()
        counts = {str(k).replace(" ", ""): int(v) for k, v in raw_counts.items() if int(v) > 0}
        if not counts:
            raise RuntimeError("Aer returned no QPE counts")
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_qpe",
                "error": f"QPE circuit execution failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}

    total_shots = int(sum(counts.values()))
    resolution_ha = resolution_mha / 1000.0

    def _energy_for_bits(bits: str) -> tuple[int, float, float]:
        clean = str(bits).replace(" ", "")[-m:]
        k = int(clean, 2)
        phase = float(k) / float(1 << m)
        electronic = window_shift + phase * window_width
        return k, phase, float(electronic + nuclear_repulsion)

    ranked = sorted(
        counts.items(),
        key=lambda item: (-item[1], item[0]),
    )
    top_outcomes: list[dict[str, Any]] = []
    for bits, count in ranked[:16]:
        k, phase, energy_est = _energy_for_bits(bits)
        top_outcomes.append({
            "phase_bits": bits, "phase_integer": int(k), "phase": float(phase),
            "shots": int(count), "probability": float(count) / float(total_shots),
            "energy_estimate_hartree": float(energy_est),
            "abs_error_mha": abs(energy_est - e_casci) * 1000.0,
        })
    modal = top_outcomes[0]
    energy_estimate = float(modal["energy_estimate_hartree"])
    delta_ha = abs(energy_estimate - e_casci)
    chemical_accuracy = bool(math.isfinite(energy_estimate) and delta_ha <= 1.6e-3)
    out: dict[str, Any] = {
        "success": True,
        "kind": "chemistry_qpe",
        "result_version": "experiment-result-v1",
        "schema_version": QPE_SCHEMA,
        "molecule": norm["system"].get("formula") or "custom",
        "atom": atom,
        "basis": basis,
        "charge": charge,
        "spin": spin,
        "active_space": {"ncas": ncas, "nelecas": nelecas, "full_space": False},
        "method": "Circuit-level QPE with exact active-space unitary synthesis and Hartree-Fock state preparation",
        "n_system_qubits": int(n_qubits),
        "n_evaluation_qubits": int(m),
        "total_qubits": int(n_qubits + m),
        "pauli_term_count": int(term_count),
        "shots": int(shots),
        "total_shots": int(total_shots),
        "seed": int(seed),
        "circuit_depth": int(transpiled.depth()),
        "circuit_gate_count": int(len(transpiled.data)),
        "phase_window_width": float(window_width),
        "phase_window_width_hartree": float(window_width),
        "resolution_hartree": float(resolution_ha),
        "resolution_mha": float(resolution_mha),
        "accuracy_bound_hartree": float(resolution_ha / 2.0),
        "accuracy_bound_mha": float(accuracy_bound_mha),
        "min_n_eval_for_chemical_accuracy": int(min_n_eval_chem),
        "min_n_eval_for_target_accuracy": min_n_eval_for_target,
        "target_accuracy_mha": target_mha,
        "target_accuracy_met": target_met,
        "meets_chemical_accuracy_resolution": bool(accuracy_bound_mha <= 1.6),
        "accuracy_warning": accuracy_warning,
        "warning": accuracy_warning,
        "phase_window": {
            "unit": "hartree",
            "gershgorin_lower_hartree": float(lo),
            "gershgorin_upper_hartree": float(hi),
            "shift_hartree": float(window_shift),
            "width_hartree": float(window_width),
            "phase_window_width": float(window_width),
            "bound_policy": "classical_gershgorin_bound_no_anchor_shortcut",
            "resolution_hartree": float(resolution_ha),
            "resolution_mha": float(resolution_mha),
            "accuracy_bound_hartree": float(resolution_ha / 2.0),
            "accuracy_bound_mha": float(accuracy_bound_mha),
            "min_n_eval_for_chemical_accuracy": int(min_n_eval_chem),
            "meets_chemical_accuracy": bool(accuracy_bound_mha <= 1.6),
            "accuracy_warning": accuracy_warning,
        },
        "reference_state": "hartree_fock",
        "hf_energy_hartree": float(hf_energy + nuclear_repulsion),
        "nuclear_repulsion_energy_hartree": float(nuclear_repulsion),
        "phase_estimate": float(modal["phase"]),
        "phase_bits": str(modal["phase_bits"]),
        "modal_probability": float(modal["probability"]),
        "energy_estimate_hartree": energy_estimate,
        "electronic_energy_estimate_hartree": float(window_shift + modal["phase"] * window_width),
        "energy": energy_estimate,
        "energy_exact": float(e_casci),
        "active_space_fci_energy": float(e_casci),
        "casci_anchor_hartree": float(e_casci),
        "fci_exact_energy": None,
        "anchor_mode": "casci_active_space",
        "delta_mha": float(delta_ha * 1000.0),
        "delta_within_phase_resolution": bool(delta_ha <= resolution_ha / 2.0),
        "chemical_accuracy": chemical_accuracy,
        "chemical_accuracy_limit_mha": 1.6,
        "claimable": False,
        "measured": False,
        "simulated": True,
        "hardware": False,
        "backend": "qiskit-aer-simulator",
        "provider": "qiskit-aer-simulator",
        "evidence_class": "qpe_circuit_simulation",
        "top_outcomes": top_outcomes,
        "unique_outcomes": len(counts),
        "limitations": (
            "Bounded offline QPE circuit simulation (ncas<=2 -> <=4 system qubits, n_eval<=12, "
            "Gershgorin phase window, exact matrix-exponential controlled unitaries compiled to "
            "circuits, Aer shots). Simulator only: no hardware execution, no QPE/advantage claim; "
            "resolution is window_width/2^n_eval and accuracy is limited to the modal phase bin."
        ),
        "execution_time_ms": (_timing() - t0) * 1000.0,
        "error_message": "",
    }
    try:
        return attach_provenance(
            out, norm, store=store,
            payloads={"qpe_summary": {
                "active_space": out["active_space"],
                "n_system_qubits": int(n_qubits),
                "n_evaluation_qubits": int(m),
                "shots": int(shots),
                "seed": int(seed),
                "phase_window": out["phase_window"],
                "phase_bits": out["phase_bits"],
                "phase_estimate": out["phase_estimate"],
                "modal_probability": out["modal_probability"],
                "energy_estimate_hartree": energy_estimate,
                "casci_anchor_hartree": float(e_casci),
                "delta_mha": out["delta_mha"],
                "top_outcomes": top_outcomes,
            }},
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_qpe",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal")}


__all__ = [
    "QPE_SCHEMA", "MAX_QPE_ACTIVE_ORBITALS", "MAX_QPE_EVALUATION_QUBITS",
    "MIN_QPE_EVALUATION_QUBITS", "MAX_QPE_TERMS", "run_qpe",
]
