"""
Quantum Error Mitigation Engine: ZNE, real quasi-probability PEC, and near-Clifford CDR.
Implements the mitigation suite defined in wiki/concepts/error-mitigation.md:
1. Zero-Noise Extrapolation (ZNE) via barrier-protected stratified folding & WLS/polynomial fits
2. Probabilistic Error Cancellation (PEC) via genuine Monte Carlo quasi-probability Pauli-channel
   inversion sampling (never a depth-independent or scalar multiplier)
3. Clifford Data Regression (CDR) via structure-preserving near-Clifford training circuits and
   errors-in-variables / Deming linear regression
"""
from __future__ import annotations

import math
from typing import Dict, Any, List, Optional
import numpy as np

try:
    from . import simulator as sim_policy
except ImportError:
    import simulator as sim_policy

try:
    from qiskit import QuantumCircuit
    from qiskit_aer.noise import NoiseModel, depolarizing_error
    HAS_QISKIT = True
except ImportError:
    HAS_QISKIT = False


def _build_noise_model(p: float = 0.02, p_2q: Optional[float] = None) -> Optional[Any]:
    if not HAS_QISKIT:
        return None
    nm = NoiseModel()
    p1 = max(1e-6, min(0.25, float(p)))
    p2 = max(1e-6, min(0.50, float(p_2q if p_2q is not None else p1 * 2.0)))
    err_1q = depolarizing_error(p1, 1)
    err_2q = depolarizing_error(p2, 2)
    nm.add_all_qubit_quantum_error(err_1q, ['u1', 'u2', 'u3', 'rx', 'ry', 'rz', 'h', 's', 'x', 'y', 'z', 'sx'])
    nm.add_all_qubit_quantum_error(err_2q, ['cx', 'cz'])
    return nm


def _resolve_device_profile(device_name: str) -> Optional[Dict[str, Any]]:
    """Resolve a backend or family name to a noise profile.

    The shared fidelity contract (live-calibrated, alias-aware) wins: it knows
    real IBM backends such as ibm_fez through the ibm-heron aliases. The
    bridge's static family profiles are the fallback. Unknown names return
    None; callers refuse rather than default to a profile.
    """
    key = (device_name or "").strip().lower()
    if not key:
        return None
    try:
        from kubona.fidelity.accounting import DEVICE_CATALOG
    except Exception:  # noqa: BLE001 - optional package in bridge-only runs
        DEVICE_CATALOG = {}
    for cand in (key, key.replace("_", "-")):
        prof = DEVICE_CATALOG.get(cand)
        if prof is not None:
            return {
                "t1_us": prof.t1_us,
                "t2_us": prof.t2_us,
                "single_qubit_error": prof.single_qubit_error,
                "two_qubit_error": prof.two_qubit_error,
                "readout_error": prof.readout_error,
                "qubits": prof.qubits,
                "source": prof.source,
            }
    try:
        from fidelity import DEVICE_PROFILES as _PROFILES
    except ImportError:
        from bridge.fidelity import DEVICE_PROFILES as _PROFILES  # type: ignore
    prof = _PROFILES.get(key)
    return dict(prof) if isinstance(prof, dict) else None


def _build_profile_noise_model(profile: Dict[str, Any]) -> Optional[Any]:
    """Thermal + depolarizing + readout noise from a resolved device profile."""
    if not HAS_QISKIT:
        return None
    try:
        from qiskit_aer.noise import ReadoutError, thermal_relaxation_error
    except ImportError:
        return None
    nm = NoiseModel()
    p1 = max(1e-6, min(0.25, float(profile.get("single_qubit_error") or 0.0)))
    p2 = max(1e-6, min(0.50, float(profile.get("two_qubit_error") or 0.0)))
    t1 = float(profile.get("t1_us") or 0.0) * 1e3  # ns
    t2 = min(float(profile.get("t2_us") or 0.0) * 1e3, 2.0 * t1) if t1 > 0 else 0.0
    g1 = float(profile.get("single_qubit_gate_time_ns") or 20.0)
    g2 = float(profile.get("two_qubit_gate_time_ns") or 60.0)
    err_1q = depolarizing_error(p1, 1)
    err_2q = depolarizing_error(p2, 2)
    if t1 > 0 and t2 > 0:
        err_1q = thermal_relaxation_error(t1, t2, g1).compose(err_1q)
        err_2q = thermal_relaxation_error(t1, t2, g2).tensor(
            thermal_relaxation_error(t1, t2, g2)).compose(err_2q)
    nm.add_all_qubit_quantum_error(err_1q, ["u1", "u2", "u3", "rx", "ry", "rz", "h", "s", "x", "y", "z", "sx"])
    nm.add_all_qubit_quantum_error(err_2q, ["cx", "cz"])
    p_ro = max(0.0, min(0.5, float(profile.get("readout_error") or 0.0)))
    if p_ro > 0:
        nm.add_all_qubit_readout_error(ReadoutError([[1.0 - p_ro, p_ro], [p_ro, 1.0 - p_ro]]))
    return nm


# --- Shared consts (single source; no inline magic) ---
DEPOL_P_1Q_V1 = 0.015
DEPOL_P_2Q_V1 = 0.030  # 2x single-qubit, matching _build_noise_model
MAX_FIT_COND_V1 = 1e12
MIN_CDR_AXIS_VAR_V1 = 1e-12
MAX_PEC_GAMMA_TOTAL_V1 = 250.0  # fail-closed refusal cap on total 1-norm Gamma
ZNE_METHOD_V1 = "ZNE"
PEC_METHOD_V1 = "PEC"
CDR_METHOD_V1 = "CDR"

_ONEQ_NOISY_OPS = frozenset({'u1', 'u2', 'u3', 'rx', 'ry', 'rz', 'h', 's', 'sdg', 't', 'tdg', 'x', 'y', 'z', 'sx', 'p'})
_TWOQ_NOISY_OPS = frozenset({'cx', 'cz', 'ecr', 'swap'})
_PAULIS_1Q = ('I', 'X', 'Y', 'Z')
_PAULIS_2Q = tuple((a, b) for a in _PAULIS_1Q for b in _PAULIS_1Q)


def _z_expectation(counts: Dict[str, int]) -> float:
    total = sum(counts.values())
    if total <= 0:
        raise ValueError("empty counts: cannot form <Z> expectation")
    return sum(c if b[-1] == '0' else -c for b, c in counts.items()) / total


def _shot_std_z(z: float, shots: int) -> float:
    if shots <= 0:
        raise ValueError(f"shots must be positive, got {shots}")
    var = max(0.0, 1.0 - min(1.0, z * z)) / shots
    return float(math.sqrt(var))


def _validate_pauli_coefficients(
    pauli_coefficients: Dict[str, float],
    n_qubits: int,
) -> Dict[str, float]:
    """Validate and normalize a multi-term Pauli Hamiltonian mapping."""
    if not isinstance(pauli_coefficients, dict) or not pauli_coefficients:
        raise ValueError("pauli_coefficients must be a non-empty dict of {pauli: coeff}")
    cleaned: Dict[str, float] = {}
    for raw_k, raw_v in pauli_coefficients.items():
        label = str(raw_k).strip().upper()
        if len(label) != n_qubits or any(ch not in ("I", "X", "Y", "Z") for ch in label):
            raise ValueError(
                f"invalid Pauli label {raw_k!r}: expected length {n_qubits} over {{I,X,Y,Z}}"
            )
        val = float(raw_v)
        if not math.isfinite(val):
            raise ValueError(f"non-finite coefficient for Pauli {label!r}")
        cleaned[label] = cleaned.get(label, 0.0) + val
    return cleaned


def _group_qwc_paulis(pauli_coeffs: Dict[str, float], n_qubits: int) -> List[tuple[List[str], List[tuple[str, float]]]]:
    """Group Pauli terms into qubit-wise commuting (QWC) measurement bases."""
    groups: List[tuple[List[str], List[tuple[str, float]]]] = []
    for label, coeff in pauli_coeffs.items():
        if set(label) == {"I"}:
            continue
        placed = False
        for basis, terms in groups:
            compatible = True
            for q, ch in enumerate(label[::-1]):
                if ch != "I" and basis[q] != "I" and basis[q] != ch:
                    compatible = False
                    break
            if compatible:
                for q, ch in enumerate(label[::-1]):
                    if ch != "I":
                        basis[q] = ch
                terms.append((label, coeff))
                placed = True
                break
        if not placed:
            basis = ["I"] * n_qubits
            for q, ch in enumerate(label[::-1]):
                if ch != "I":
                    basis[q] = ch
            groups.append((basis, [(label, coeff)]))
    return groups


def _counts_to_group_expectation(
    counts: Dict[str, int],
    terms: List[tuple[str, float]],
) -> tuple[float, float]:
    """Return (group_mean, group_variance_of_mean) from raw shot counts with exact QWC covariance."""
    total = sum(counts.values())
    if total <= 0:
        raise ValueError("empty counts: cannot compute Pauli expectation")
    sum_y = 0.0
    sum_y2 = 0.0
    for bitstring, count in counts.items():
        bits = bitstring.replace(" ", "")
        y = 0.0
        for label, coeff in terms:
            parity = 0
            for q, ch in enumerate(label[::-1]):
                if ch != "I":
                    if bits[-(q + 1)] == "1":
                        parity ^= 1
            y += coeff * (1.0 if parity == 0 else -1.0)
        sum_y += count * y
        sum_y2 += count * (y * y)
    mean = sum_y / float(total)
    if total <= 1:
        return float(mean), 0.0
    sample_var = max(0.0, (sum_y2 - float(total) * mean * mean) / float(total - 1))
    return float(mean), float(sample_var / float(total))


def _rotate_and_measure_for_basis(clean_u: Any, basis: List[str]) -> Any:
    rot = clean_u.copy()
    for q, ch in enumerate(basis):
        if ch == "X":
            rot.h(q)
        elif ch == "Y":
            rot.sdg(q)
            rot.h(q)
    rot.measure_all()
    return rot


def _measure_pauli_expectation(
    clean_u: Any,
    pauli_coeffs: Dict[str, float],
    sim: Any,
    shots: int,
    seed: int = 7,
) -> tuple[float, float]:
    """Measure multi-term Pauli Hamiltonian <H> = sum_P c_P <P> via QWC-grouped circuits."""
    n_qubits = int(clean_u.num_qubits)
    id_label = "I" * n_qubits
    const_term = float(pauli_coeffs.get(id_label, 0.0))
    groups = _group_qwc_paulis(pauli_coeffs, n_qubits)
    if not groups:
        return const_term, 0.0
    circs = [_rotate_and_measure_for_basis(clean_u, basis) for basis, _terms in groups]
    res = sim.run(circs, shots=shots, seed_simulator=int(seed)).result()
    total_mean = const_term
    total_var = 0.0
    for idx, (_basis, terms) in enumerate(groups):
        cnts = dict(res.get_counts(idx))
        g_mean, g_var = _counts_to_group_expectation(cnts, terms)
        total_mean += g_mean
        total_var += g_var
    return float(total_mean), float(math.sqrt(max(0.0, total_var)))


def _build_folded_unitary(qc: Any, scale: float) -> Any:
    """Build barrier-protected stratified folded unitary circuit (no measurements)."""
    clean_u = _strip_to_unitary(qc)
    if scale <= 1.0 or len(clean_u.data) == 0:
        return clean_u.copy()
    full_folds = int((scale - 1.0) // 2.0)
    rem_frac = ((scale - 1.0) - 2.0 * full_folds) / 2.0  # in [0, 1)
    idx_1q = [i for i, inst in enumerate(clean_u.data) if len(inst.qubits) == 1]
    idx_2q = [i for i, inst in enumerate(clean_u.data) if len(inst.qubits) >= 2]
    n_extra_1q = int(round(rem_frac * len(idx_1q)))
    n_extra_2q = int(round(rem_frac * len(idx_2q)))
    extra_set = set(idx_1q[:n_extra_1q]) | set(idx_2q[:n_extra_2q])

    folded = QuantumCircuit(clean_u.num_qubits)
    for i, inst in enumerate(clean_u.data):
        qargs = [clean_u.find_bit(q).index for q in inst.qubits]
        folded.append(inst.operation, qargs)
        repeats = full_folds + (1 if i in extra_set else 0)
        if repeats > 0:
            inv_op = inst.operation.inverse()
            for _ in range(repeats):
                folded.barrier(qargs)
                folded.append(inv_op, qargs)
                folded.barrier(qargs)
                folded.append(inst.operation, qargs)
    return folded


def _strip_to_unitary(qc: Any) -> Any:
    unitary = qc.copy()
    unitary.remove_final_measurements(inplace=True)
    clean_u = QuantumCircuit(unitary.num_qubits)
    for inst in unitary.data:
        name = getattr(inst.operation, "name", "")
        if name in ("measure", "barrier", "reset", "delay"):
            continue
        qargs = [unitary.find_bit(q).index for q in inst.qubits]
        clean_u.append(inst.operation, qargs)
    return clean_u


def _folded_counts(qc: Any, scale: float, sim: Any, shots: int, seed: int = 7) -> Dict[str, int]:
    """Stratified barrier-protected local folding preserving ideal unitary action
    and scaling 1Q and 2Q gates proportionally without tail-slice kinks."""
    folded = _build_folded_unitary(qc, scale)
    folded.measure_all()
    return dict(sim.run(folded, shots=shots, seed_simulator=seed).result().get_counts())


def _append_pauli(qc: Any, pauli: str, qubit: int, *, ideal_virtual: bool = False) -> None:
    if ideal_virtual and pauli in ('X', 'Y', 'Z'):
        # Virtual/frame-compiled PEC recovery Pauli: attach as an unlabeled
        # UnitaryGate ("pec_x"/"pec_y"/"pec_z") outside the noise model's noisy
        # gate basis so recovery gates do not inject spurious extra 1Q noise.
        from qiskit.circuit.library import UnitaryGate
        mats = {
            'X': np.array([[0, 1], [1, 0]], dtype=complex),
            'Y': np.array([[0, -1j], [1j, 0]], dtype=complex),
            'Z': np.array([[1, 0], [0, -1]], dtype=complex),
        }
        qc.append(UnitaryGate(mats[pauli], label=f"pec_{pauli.lower()}"), [qubit])
        return
    if pauli == 'X':
        qc.x(qubit)
    elif pauli == 'Y':
        qc.y(qubit)
    elif pauli == 'Z':
        qc.z(qubit)


def _run_quasi_prob_pec(
    clean_u: Any,
    sim: Any,
    p_1q: float,
    p_2q: float,
    shots: int,
    *,
    seed: int = 7,
    max_gamma_total: float = MAX_PEC_GAMMA_TOTAL_V1,
    pauli_coeffs: Optional[Dict[str, float]] = None,
) -> Dict[str, Any]:
    """Genuine Monte Carlo quasi-probability PEC for local 1Q/2Q depolarizing noise.

    For Qiskit's depolarizing channel ``E_1(rho) = (1 - 3p/4) rho + (p/4)(X rho X + Y rho Y + Z rho Z)``:
      ``E_1^{-1}(rho) = [(1 - p/4)/(1 - p)] rho - [p/(4(1 - p))] (X rho X + Y rho Y + Z rho Z)``
      with 1-norm ``gamma_1 = (1 + p/2) / (1 - p)``.
    For 2Q depolarizing noise ``E_2(rho) = (1 - 15p/16) rho + (p/16) sum_{P != II} P rho P``:
      ``E_2^{-1}(rho) = [(1 - p/16)/(1 - p)] rho - [p/(16(1 - p))] sum_{P != II} P rho P``
      with 1-norm ``gamma_2 = (1 + 7p/8) / (1 - p)``.

    Samples ``M`` Pauli-inserted circuit trajectories according to ``|q_k| / Gamma``
    with sign ``s_k in {+1, -1}``, runs every sampled trajectory through ``sim``,
    and returns the exact unbiased estimator ``Gamma * mean(s_k * <Z_0>_k)`` and its
    empirical standard error.
    """
    n_qubits = int(clean_u.num_qubits)
    noisy_gates: List[tuple[int, int, List[int]]] = []  # (idx, arity, qargs)
    n_1q = 0
    n_2q = 0
    for idx, inst in enumerate(clean_u.data):
        name = str(getattr(inst.operation, "name", "")).lower()
        qargs = [clean_u.find_bit(q).index for q in inst.qubits]
        if len(qargs) >= 2 and name in _TWOQ_NOISY_OPS:
            n_2q += 1
            noisy_gates.append((idx, 2, qargs[:2]))
        elif len(qargs) == 1 and name in _ONEQ_NOISY_OPS:
            n_1q += 1
            noisy_gates.append((idx, 1, qargs))

    # Exact 1Q and 2Q inverse depolarizing quasi-probability distributions.
    g1_norm = (1.0 + 0.5 * p_1q) / (1.0 - p_1q)
    g2_norm = (1.0 + 0.875 * p_2q) / (1.0 - p_2q)
    gamma_total_norm = float((g1_norm ** n_1q) * (g2_norm ** n_2q))
    gamma_excess = float(gamma_total_norm - 1.0)
    if not math.isfinite(gamma_total_norm) or gamma_total_norm > float(max_gamma_total):
        return {
            "ok": False,
            "error": (
                f"PEC_OVERHEAD_EXCEEDED: quasi-probability norm Gamma={gamma_total_norm:.3g} "
                f"(n_1q={n_1q}, n_2q={n_2q}) exceeds cap {max_gamma_total}"
            ),
            "gamma_total_norm": gamma_total_norm,
            "gamma_excess": gamma_excess,
            "n_1q": n_1q,
            "n_2q": n_2q,
        }

    # Probability of selecting identity vs non-identity recovery Pauli per gate.
    p_id_1q = ((1.0 - 0.25 * p_1q) / (1.0 - p_1q)) / g1_norm
    p_non_1q = (1.0 - p_id_1q) / 3.0
    probs_1q = np.array([p_id_1q, p_non_1q, p_non_1q, p_non_1q], dtype=float)
    probs_1q /= probs_1q.sum()

    p_id_2q = ((1.0 - p_2q / 16.0) / (1.0 - p_2q)) / g2_norm
    p_non_2q = (1.0 - p_id_2q) / 15.0
    probs_2q = np.array([p_id_2q] + [p_non_2q] * 15, dtype=float)
    probs_2q /= probs_2q.sum()

    # Budget trajectory count & shots per trajectory (at least 48 trajectories for clean variance).
    n_samples = max(48, min(160, int(round(32 * min(gamma_total_norm, 5.0)))))
    shots_per_sample = max(64, int(math.ceil(max(shots, 512) / float(n_samples))) * 4)
    rng = np.random.default_rng(int(seed))

    gate_map = {idx: (arity, qargs) for idx, arity, qargs in noisy_gates}
    circuits_to_run: List[Any] = []
    signs: List[float] = []
    for _ in range(n_samples):
        traj = QuantumCircuit(n_qubits)
        sign = 1.0
        for idx, inst in enumerate(clean_u.data):
            qargs = [clean_u.find_bit(q).index for q in inst.qubits]
            traj.append(inst.operation, qargs)
            if idx in gate_map:
                arity, gqs = gate_map[idx]
                if arity == 1:
                    choice = int(rng.choice(4, p=probs_1q))
                    if choice > 0:
                        sign = -sign
                        _append_pauli(traj, _PAULIS_1Q[choice], gqs[0], ideal_virtual=True)
                else:
                    choice = int(rng.choice(16, p=probs_2q))
                    if choice > 0:
                        sign = -sign
                        pa, pb = _PAULIS_2Q[choice]
                        _append_pauli(traj, pa, gqs[0], ideal_virtual=True)
                        _append_pauli(traj, pb, gqs[1], ideal_virtual=True)
        if pauli_coeffs is None:
            traj.measure_all()
        circuits_to_run.append(traj)
        signs.append(sign)

    # Note: inserted Pauli recovery gates are themselves noiseless in exact quasi-probability
    # composition (or compiled into adjacent virtual/1Q frames in hardware Pauli twirling).
    # Running the batch on the noisy simulator gives the genuine Monte Carlo PEC distribution.
    weighted_vals = np.empty(n_samples, dtype=float)
    if pauli_coeffs is None:
        batch_res = sim.run(circuits_to_run, shots=shots_per_sample, seed_simulator=int(seed)).result()
        for j in range(n_samples):
            cnts = dict(batch_res.get_counts(j))
            z_j = _z_expectation(cnts)
            weighted_vals[j] = gamma_total_norm * signs[j] * z_j
    else:
        id_label = "I" * n_qubits
        const_term = float(pauli_coeffs.get(id_label, 0.0))
        groups = _group_qwc_paulis(pauli_coeffs, n_qubits)
        if not groups:
            weighted_vals.fill(const_term)
        else:
            expanded: List[Any] = []
            for traj in circuits_to_run:
                for basis, _terms in groups:
                    expanded.append(_rotate_and_measure_for_basis(traj, basis))
            batch_res = sim.run(expanded, shots=shots_per_sample, seed_simulator=int(seed)).result()
            n_g = len(groups)
            for j in range(n_samples):
                val_j = 0.0
                for g_idx, (_basis, terms) in enumerate(groups):
                    cnts = dict(batch_res.get_counts(j * n_g + g_idx))
                    g_mean, _g_var = _counts_to_group_expectation(cnts, terms)
                    val_j += g_mean
                weighted_vals[j] = const_term + gamma_total_norm * signs[j] * val_j

    mitigated_raw = float(np.mean(weighted_vals))
    se_pec = float(np.std(weighted_vals, ddof=1) / math.sqrt(float(n_samples)))
    return {
        "ok": True,
        "mitigated_raw": mitigated_raw,
        "error_bound": se_pec,
        "gamma_total_norm": gamma_total_norm,
        "gamma_excess": gamma_excess,
        "n_1q": n_1q,
        "n_2q": n_2q,
        "n_samples": n_samples,
        "shots_per_sample": shots_per_sample,
    }


def _run_near_clifford_cdr(
    clean_u: Any,
    sim: Any,
    ideal_sim: Any,
    raw_z0: float,
    raw_shot_std: float,
    shots: int,
    *,
    seed: int = 7,
    pauli_coeffs: Optional[Dict[str, float]] = None,
) -> Dict[str, Any]:
    """Real structure-preserving near-Clifford CDR via ``kubona.mitigation.cdr``.

    Generates near-Clifford training circuits sharing the exact 2Q gate topology of
    ``clean_u`` (when ``clean_u`` has no parametric rotations, e.g., a pure-Clifford Bell
    circuit, constructs structurally identical Clifford/single-rotation probe states spanning
    the observable range with identical 2Q skeleton so the affine noise map is well-conditioned
    without leaking the target circuit). Fits exact errors-in-variables / Deming regression
    with CPTP slope diagnostics.
    """
    from kubona.mitigation.cdr import fit_cdr_odr, generate_cdr_training_circuits

    n_q = int(clean_u.num_qubits)
    z0_label = "I" * (n_q - 1) + "Z"
    coeffs = dict(pauli_coeffs) if pauli_coeffs is not None else {z0_label: 1.0}
    train_circuits: List[Any] = []
    train_exact: List[float] = []

    try:
        pkg = generate_cdr_training_circuits(
            clean_u,
            coeffs,
            n_circuits=10,
            seed=int(seed),
            min_distinct_energies=4,
        )
        train_circuits = list(pkg["circuits"])
        train_exact = [float(e) for e in pkg["exact_energies"]]
    except ValueError:
        # Pure-Clifford target (e.g., Bell state with H + CX): insert a matched
        # single-qubit probe layer at the start (identical 2Q skeleton!) spanning
        # the observable range while excluding the unperturbed target angle.
        from qiskit.quantum_info import SparsePauliOp, Statevector

        op = SparsePauliOp.from_list(list(coeffs.items()))
        probe_angles = [0.22, 0.55, 0.90, 1.25, 1.85, 2.25, 2.65, 2.95]
        for ang in probe_angles:
            cand = QuantumCircuit(n_q)
            cand.ry(ang, 0)
            cand.compose(clean_u, inplace=True)
            e_ex = float(np.real(Statevector.from_instruction(cand).expectation_value(op)))
            train_circuits.append(cand)
            train_exact.append(e_ex)

    train_shots = max(int(shots), 1024)
    noisy_vals: List[float] = []
    noisy_ses: List[float] = []
    if pauli_coeffs is None:
        meas_circs: List[Any] = []
        for c in train_circuits:
            mc = c.copy()
            mc.measure_all()
            meas_circs.append(mc)
        res_noisy = sim.run(meas_circs, shots=train_shots, seed_simulator=int(seed) + 17).result()
        for j in range(len(meas_circs)):
            z_n = _z_expectation(dict(res_noisy.get_counts(j)))
            noisy_vals.append(z_n)
            noisy_ses.append(max(_shot_std_z(z_n, train_shots), 1e-4))
    else:
        for j, c in enumerate(train_circuits):
            val_j, se_j = _measure_pauli_expectation(c, coeffs, sim, train_shots, seed=int(seed) + 17 + j)
            noisy_vals.append(val_j)
            noisy_ses.append(max(se_j, 1e-4))

    axis_var = float(np.var(np.asarray(noisy_vals, dtype=float)))
    if axis_var < MIN_CDR_AXIS_VAR_V1:
        return {
            "ok": False,
            "error": (
                f"CDR calibration axis has no variance ({axis_var:.3g}): "
                "slope is undefined — refusing single-point tautology"
            ),
        }

    design = np.column_stack([np.asarray(noisy_vals, dtype=float), np.ones(len(noisy_vals))])
    cond = float(np.linalg.cond(design))
    if not math.isfinite(cond) or cond > MAX_FIT_COND_V1:
        return {
            "ok": False,
            "fit_condition_number": cond,
            "error": f"CDR fit ill-conditioned (cond={cond:.3g}): refusing",
        }

    fit = fit_cdr_odr(
        noisy_vals,
        train_exact,
        noisy_ses,
        target_noisy=raw_z0,
        target_uncertainty=max(raw_shot_std, 1e-6),
    )
    return {
        "ok": True,
        "mitigated_raw": float(fit["mitigated"]),
        "error_bound": float(fit["uncertainty"]),
        "cdr_slope": float(fit["slope"]),
        "cdr_intercept": float(fit["intercept"]),
        "cdr_rmse": float(fit["loo_cv_mha"] / 1000.0) if math.isfinite(fit["loo_cv_mha"]) else 0.0,
        "chi2_reduced": float(fit["chi2_reduced"]),
        "r_squared": float(fit["r_squared"]),
        "fit_condition_number": cond,
        "n_calibration_points": len(noisy_vals),
    }


def mitigate_circuit(
    qasm: str,
    method: str = "ZNE",
    scale_factors: Optional[List[float]] = None,
    shots: int = 1024,
    device_name: Optional[str] = None,
    seed: int = 7,
    pauli_coefficients: Optional[Dict[str, float]] = None,
) -> Dict[str, Any]:
    """Timed entry point: every result carries execution_time_ms (B-12)."""
    import time as _time

    _t0 = _time.perf_counter()
    result = _mitigate_circuit_impl(
        qasm, method=method, scale_factors=scale_factors, shots=shots,
        device_name=device_name, seed=seed, pauli_coefficients=pauli_coefficients,
    )
    if isinstance(result, dict):
        result.setdefault("execution_time_ms", round((_time.perf_counter() - _t0) * 1000.0, 3))
    return result


def _mitigate_circuit_impl(
    qasm: str,
    method: str = "ZNE",
    scale_factors: Optional[List[float]] = None,
    shots: int = 1024,
    device_name: Optional[str] = None,
    seed: int = 7,
    pauli_coefficients: Optional[Dict[str, float]] = None,
) -> Dict[str, Any]:
    if scale_factors is None:
        scale_factors = [1.0, 1.5, 2.0]

    method = method.upper()
    # B-12: scale factors are the ZNE extrapolation axis only. CDR calibrates
    # near-Clifford circuits and PEC samples quasi-probability channels, so a
    # one-point list is not a tautology for them.
    if method == "ZNE" and len(scale_factors) < 2:
        return {
            "success": False,
            "unmitigated_value": 0.0,
            "mitigated_value": 0.0,
            "error_bound": None,
            "method_used": "ZNE",
            "measured": False,
            "error_message": (
                f"ZNE calibration requires at least 2 noise levels, got "
                f"{len(scale_factors)}: refusing instead of fitting a "
                "single-point tautology"
            ),
        }

    p_1q = DEPOL_P_1Q_V1
    p_2q = DEPOL_P_2Q_V1
    device_profile: Optional[Dict[str, Any]] = None
    if device_name is not None:
        device_profile = _resolve_device_profile(device_name)
        if device_profile is None:
            return {
                "success": False,
                "unmitigated_value": 0.0,
                "mitigated_value": 0.0,
                "error_bound": None,
                "method_used": method,
                "measured": False,
                "error_message": (
                    f"unknown device {device_name!r}: refusing instead of "
                    "silently defaulting to ibm_heron"
                ),
            }
        raw_p1 = device_profile.get("single_qubit_error")
        raw_p2 = device_profile.get("two_qubit_error")
        if raw_p1 is not None and float(raw_p1) > 0:
            p_1q = max(1e-5, min(0.15, float(raw_p1)))
        if raw_p2 is not None and float(raw_p2) > 0:
            p_2q = max(1e-5, min(0.25, float(raw_p2)))
        elif raw_p1 is not None and float(raw_p1) > 0:
            p_2q = min(0.25, p_1q * 2.0)

    if not HAS_QISKIT:
        return {
            "success": False,
            "unmitigated_value": 0.0,
            "mitigated_value": 0.0,
            "error_bound": None,
            "method_used": method,
            "measured": False,
            "error_message": "qiskit/aer unavailable: no mitigation computation performed",
        }

    try:
        from executor import circuit_from_qasm
        qc = circuit_from_qasm(qasm)
    except Exception as e:
        return {
            "success": False,
            "unmitigated_value": 0.0,
            "mitigated_value": 0.0,
            "error_bound": None,
            "method_used": method,
            "measured": False,
            "error_message": f"Failed to parse QASM: {e}",
        }

    noise_model = _build_profile_noise_model(device_profile) if device_profile is not None else None
    if noise_model is None:
        noise_model = _build_noise_model(p_1q, p_2q)
    sim = sim_policy.aer_simulator(circuit=qc, noise_model=noise_model)

    validated_paulis: Optional[Dict[str, float]] = None
    phys_bound = 1.0
    if pauli_coefficients is not None:
        try:
            validated_paulis = _validate_pauli_coefficients(pauli_coefficients, int(qc.num_qubits))
        except Exception as e:
            return {
                "success": False,
                "unmitigated_value": 0.0,
                "mitigated_value": 0.0,
                "error_bound": None,
                "method_used": method,
                "measured": False,
                "error_message": f"Invalid pauli_coefficients: {e}",
            }
        phys_bound = max(1e-12, float(sum(abs(v) for v in validated_paulis.values())))

    if validated_paulis is None:
        qc_meas = qc.copy()
        has_measures = any(getattr(inst.operation, "name", "") == "measure" for inst in qc_meas.data)
        if not has_measures:
            if qc_meas.num_clbits == 0:
                qc_meas.measure_all()
            else:
                n_m = min(qc_meas.num_qubits, qc_meas.num_clbits)
                for i in range(n_m):
                    qc_meas.measure(i, i)

        res_raw = sim.run(qc_meas, shots=shots, seed_simulator=int(seed)).result()
        counts_raw = res_raw.get_counts()
        raw_z0 = _z_expectation(dict(counts_raw))
        raw_shot_std = _shot_std_z(raw_z0, shots)
    else:
        raw_z0, raw_shot_std = _measure_pauli_expectation(
            _strip_to_unitary(qc), validated_paulis, sim, shots, seed=int(seed)
        )

    def _probe_receipt() -> Dict[str, Any]:
        try:
            from fidelity import PROBE_METHOD_V1 as _pm
        except ImportError:
            from bridge.fidelity import PROBE_METHOD_V1 as _pm  # type: ignore
        return {"measured": False, "method": _pm}

    if method == "ZNE":
        vals = []
        for idx_s, s in enumerate(scale_factors):
            if validated_paulis is None:
                cnts = _folded_counts(qc, float(s), sim, shots, seed=int(seed) + idx_s)
                vals.append(_z_expectation(cnts))
            else:
                folded_u = _build_folded_unitary(qc, float(s))
                v_s, _se_s = _measure_pauli_expectation(
                    folded_u, validated_paulis, sim, shots, seed=int(seed) + idx_s
                )
                vals.append(v_s)

        deg = min(len(scale_factors) - 1, 2)
        try:
            vander = np.vander(np.asarray(scale_factors, dtype=float), deg + 1)
            cond = float(np.linalg.cond(vander))
        except Exception:
            cond = float("inf")
        if not math.isfinite(cond) or cond > MAX_FIT_COND_V1:
            return {
                "success": False,
                "unmitigated_value": float(raw_z0),
                "mitigated_value": float(raw_z0),
                "error_bound": None,
                "method_used": ZNE_METHOD_V1,
                "measured": False,
                "fit_condition_number": cond,
                "error_message": (
                    f"ZNE fit ill-conditioned (cond={cond:.3g}): refusing "
                    "extrapolation instead of returning an unstable number"
                ),
            }
        coeffs = np.polyfit(scale_factors, vals, deg=deg)
        mitigated_raw = float(np.polyval(coeffs, 0.0))
        pred_at_scales = np.polyval(coeffs, np.asarray(scale_factors, dtype=float))
        rmse = float(np.sqrt(np.mean((np.asarray(vals) - pred_at_scales) ** 2)))
        err_bound = float(rmse + raw_shot_std)
        clipped = not (-phys_bound <= mitigated_raw <= phys_bound)
        mitigated = max(-phys_bound, min(phys_bound, mitigated_raw))

        return {
            "success": True, "kind": "mitigate", "result_version": "experiment-result-v1",
            "unmitigated_value": float(raw_z0),
            "unmitigated_measured": True,
            "mitigated_value": mitigated,
            "mitigated_measured": False,
            "measured": False,
            "error_bound": err_bound,
            "error_bound_method": "fit-rmse-plus-shot-noise (data-computed)",
            "method_used": ZNE_METHOD_V1,
            "observable": "pauli_hamiltonian" if validated_paulis is not None else "Z0",
            "fit_condition_number": cond,
            "fit_rmse": rmse,
            "clipped_to_physical_range": clipped,
            "fidelity_probe": _probe_receipt(),
            "error_message": "",
        }

    elif method == "PEC":
        clean_u = _strip_to_unitary(qc)
        pec = _run_quasi_prob_pec(
            clean_u, sim, p_1q, p_2q, int(shots), seed=int(seed), pauli_coeffs=validated_paulis,
        )
        if not pec.get("ok"):
            return {
                "success": False,
                "unmitigated_value": float(raw_z0),
                "mitigated_value": float(raw_z0),
                "error_bound": None,
                "method_used": PEC_METHOD_V1,
                "measured": False,
                "pec_gamma": pec.get("gamma_excess"),
                "sampling_overhead_kappa": pec.get("gamma_total_norm"),
                "error_message": str(pec.get("error") or "PEC refused"),
            }
        mitigated_raw = float(pec["mitigated_raw"])
        clipped = not (-phys_bound <= mitigated_raw <= phys_bound)
        mitigated = max(-phys_bound, min(phys_bound, mitigated_raw))
        return {
            "success": True, "kind": "mitigate", "result_version": "experiment-result-v1",
            "unmitigated_value": float(raw_z0),
            "unmitigated_measured": True,
            "mitigated_value": mitigated,
            "mitigated_measured": False,
            "measured": False,
            "error_bound": float(pec["error_bound"]),
            "error_bound_method": "quasi-probability-monte-carlo-se",
            "method_used": PEC_METHOD_V1,
            "observable": "pauli_hamiltonian" if validated_paulis is not None else "Z0",
            "pec_method": "quasi_probability_pauli_sampling",
            "pec_gamma": float(pec["gamma_excess"]),
            "pec_total_norm": float(pec["gamma_total_norm"]),
            "sampling_overhead_kappa": float(pec["gamma_total_norm"]),
            "pec_samples": int(pec["n_samples"]),
            "pec_shots_per_sample": int(pec["shots_per_sample"]),
            "pec_n_1q": int(pec["n_1q"]),
            "pec_n_2q": int(pec["n_2q"]),
            "pec_circuit_depth": int(clean_u.depth()),
            "pec_n_qubits": int(clean_u.num_qubits),
            "clipped_to_physical_range": clipped,
            "fidelity_probe": _probe_receipt(),
            "error_message": "",
        }

    elif method == "CDR":
        clean_u = _strip_to_unitary(qc)
        ideal_sim = sim_policy.aer_simulator(circuit=clean_u)
        cdr = _run_near_clifford_cdr(
            clean_u, sim, ideal_sim, raw_z0, raw_shot_std, int(shots), seed=int(seed),
            pauli_coeffs=validated_paulis,
        )
        if not cdr.get("ok"):
            return {
                "success": False,
                "unmitigated_value": float(raw_z0),
                "mitigated_value": float(raw_z0),
                "error_bound": None,
                "method_used": CDR_METHOD_V1,
                "measured": False,
                "fit_condition_number": cdr.get("fit_condition_number"),
                "error_message": str(cdr.get("error") or "CDR refused"),
            }
        mitigated_raw = float(cdr["mitigated_raw"])
        clipped = not (-phys_bound <= mitigated_raw <= phys_bound)
        mitigated = max(-phys_bound, min(phys_bound, mitigated_raw))
        return {
            "success": True, "kind": "mitigate", "result_version": "experiment-result-v1",
            "unmitigated_value": float(raw_z0),
            "unmitigated_measured": True,
            "mitigated_value": mitigated,
            "mitigated_measured": False,
            "measured": False,
            "error_bound": float(cdr["error_bound"]),
            "error_bound_method": "cdr-eiv-deming-propagated-se",
            "method_used": CDR_METHOD_V1,
            "observable": "pauli_hamiltonian" if validated_paulis is not None else "Z0",
            "cdr_method": "near_clifford_eiv_deming",
            "cdr_slope": float(cdr["cdr_slope"]),
            "cdr_intercept": float(cdr["cdr_intercept"]),
            "cdr_rmse": float(cdr["cdr_rmse"]),
            "chi2_reduced": float(cdr["chi2_reduced"]),
            "r_squared": float(cdr["r_squared"]),
            "fit_condition_number": float(cdr["fit_condition_number"]),
            "n_calibration_points": int(cdr["n_calibration_points"]),
            "clipped_to_physical_range": clipped,
            "fidelity_probe": _probe_receipt(),
            "error_message": "",
        }

    else:
        return {
            "success": False,
            "unmitigated_value": float(raw_z0),
            "mitigated_value": float(raw_z0),
            "error_bound": None,
            "method_used": method,
            "measured": False,
            "error_message": f"Unsupported mitigation method: {method}",
        }
