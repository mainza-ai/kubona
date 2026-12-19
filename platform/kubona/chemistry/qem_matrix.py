"""Offline no-spend QEM matrix runner + evidence archive (C3.1/C3.9).

Executes real, reproducible noisy simulations on bounded circuits for
``NONE`` (raw) and ``ZNE`` via ``kubona.mitigation.run_zne`` using the
trace-preserving density-matrix depolarizing backend, real readout-bitflip
``M3`` calibration/mitigation via Qiskit Aer + ``readout_m3``, noisy Aer
executions for CDR/VNCDR/VD/EV/PEA/PEC, and real H2 active-space chemistry
benchmark executions for QSE (noisy QWC expectations) and SQD (noisy
computational-basis counts + S-CORE). Optional configured methods without an
executor still produce explicit ``estimate_only`` rows from
``assess_statistical_power`` (never synthetic measurements). Every run
(including failures/negative results) can be archived content-addressed with
seed/device/units/cost/claim verdict in the artifact store and a local
budget/spend register.
"""

from __future__ import annotations

import json
import math
import os
import time
from pathlib import Path
from typing import Any

from .artifacts import ArtifactStore
from .problem import canonical_json_bytes, sha256_hex


DEFAULT_MATRIX_CONFIG = Path(__file__).resolve().parents[3] / "benchmarks" / "qem" / "matrix_v1.json"


def _load_config(config: dict[str, Any] | None = None, path: str | Path | None = None) -> dict[str, Any]:
    if config is None:
        p = Path(path) if path is not None else DEFAULT_MATRIX_CONFIG
        if not p.exists():
            raise ValueError(f"QEM matrix config not found: {p}")
        try:
            config = json.loads(p.read_text(encoding="utf-8"))
        except Exception as exc:  # noqa: BLE001
            raise ValueError(f"QEM matrix config invalid JSON: {exc}") from exc
    if not isinstance(config, dict) or config.get("schema") != "kubona.chemistry.qem_matrix_config/v1":
        raise ValueError("QEM matrix config schema must be kubona.chemistry.qem_matrix_config/v1")
    circuits = config.get("circuits")
    if not isinstance(circuits, list) or not circuits:
        raise ValueError("QEM matrix requires non-empty circuits")
    noise_rates = config.get("noise_rates")
    if not isinstance(noise_rates, list) or not noise_rates:
        raise ValueError("QEM matrix requires non-empty noise_rates")
    for n in noise_rates:
        if not isinstance(n, (int, float)) or not math.isfinite(float(n)) or float(n) < 0 or float(n) > 1:
            raise ValueError(f"QEM noise_rate {n!r} must be in [0,1]")
    shots = config.get("shots")
    if isinstance(shots, bool) or not isinstance(shots, int) or shots < 128 or shots > 1_000_000:
        raise ValueError("QEM matrix shots must be an integer in [128,1000000]")
    chem = config.get("chemistry_benchmark")
    if chem is not None:
        if not isinstance(chem, dict) or str(chem.get("id") or "").strip() == "":
            raise ValueError("QEM matrix chemistry_benchmark must be an object with an id")
    return config


def _parse_circuit(qasm: str) -> Any:
    from kubona.circuits import parse_qasm2

    return parse_qasm2(str(qasm))


def _run_m3_readout(
    qasm: str, *, observable: str, qubit: int, true_value: float,
    noise_rate: float, shots: int, seed: int,
) -> dict[str, Any]:
    """Execute real symmetric readout-bitflip simulation + M3 mitigation."""
    from qiskit import qasm2
    from qiskit_aer import AerSimulator
    from qiskit_aer.noise import NoiseModel, ReadoutError
    from kubona.mitigation.readout_m3 import (
        build_m3_cal_circuits, calibrate_m3, mitigate_counts_m3,
    )
    if observable != "z":
        raise ValueError(f"M3 matrix helper supports observable 'z' only, got {observable!r}")
    if "include" not in qasm.lower():
        head, _, tail = qasm.partition("\n")
        if head.strip().startswith("OPENQASM"):
            qasm = head + '\ninclude "qelib1.inc";' + tail
    qc = qasm2.loads(qasm)
    n_qubits = int(qc.num_qubits)
    if n_qubits < 1 or n_qubits > 8:
        raise ValueError(f"M3 matrix supports 1..8 qubits, got {n_qubits}")
    if qubit < 0 or qubit >= n_qubits:
        raise ValueError(f"qubit {qubit} outside circuit width {n_qubits}")
    if not (0.0 <= float(noise_rate) < 0.35):
        raise ValueError("M3 readout bit-flip probability must be in [0, 0.35)")
    p_err = float(noise_rate)
    noisemodel = NoiseModel()
    noisemodel.add_all_qubit_readout_error(ReadoutError([[1.0 - p_err, p_err], [p_err, 1.0 - p_err]]))
    sim = AerSimulator(noise_model=noisemodel, seed_simulator=int(seed))
    raw_obj = sim.run(qc, shots=int(shots), seed_simulator=int(seed)).result().get_counts()
    raw_counts = {str(k).replace(" ", ""): int(v) for k, v in raw_obj.items() if int(v) > 0}
    cal_pairs: list[tuple[str, dict[str, int]]] = []
    for idx, (label, cal_qc) in enumerate(build_m3_cal_circuits(n_qubits, mode="balanced")):
        cal_raw = sim.run(cal_qc, shots=int(shots), seed_simulator=int(seed) + 17 + idx).result().get_counts()
        cal_pairs.append((label, {str(k).replace(" ", ""): int(v) for k, v in cal_raw.items() if int(v) > 0}))
    m3_cal = calibrate_m3(cal_pairs, n_qubits)
    if not m3_cal.get("ok"):
        raise ValueError(f"M3 calibration refused: {m3_cal.get('error')}")
    mitigated = mitigate_counts_m3(raw_counts, m3_cal, project_to_simplex=False)
    bitstrings = [str(x) for x in mitigated["bitstrings"]]
    probs_raw = [float(x) for x in mitigated["p_raw"]]
    probs_mit = [float(x) for x in mitigated["p_mitigated"]]
    # Qiskit prints c[n-1]..c[0] left-to-right; qubit q is bit index -(q+1).
    pos = -(int(qubit) + 1)
    def z_sign(bs: str) -> float:
        padded = bs.zfill(n_qubits)
        return 1.0 if padded[pos] == "0" else -1.0
    diag = [z_sign(bs) for bs in bitstrings]
    raw_value = float(sum(v * w for v, w in zip(diag, probs_raw)))
    mit_value = float(sum(v * w for v, w in zip(diag, probs_mit)))
    return {
        "raw_value": raw_value,
        "mitigated_value": mit_value,
        "mitigated_abs_error": abs(mit_value - true_value),
        "raw_abs_error": abs(raw_value - true_value),
        "calibration": {
            "method": "M3 balanced readout calibration",
            "n_qubits": n_qubits,
            "shots_per_state": int(shots),
            "readout_error_rate": p_err,
            "fidelities": m3_cal.get("fidelities"),
        },
        "mitigation_ok": True,
    }


# ---------------------------------------------------------------------------
# Wider executed offline QEM methods (Aer noisy simulation, no QPU spend)
# ---------------------------------------------------------------------------

_AER_BASIS = ["rx", "ry", "rz", "h", "x", "sdg", "cx", "cz"]


def _ensure_qelib(qasm: str) -> str:
    if "include" not in qasm.lower():
        head, _, tail = qasm.partition("\n")
        if head.strip().startswith("OPENQASM"):
            qasm = head + '\ninclude "qelib1.inc";' + tail
    return qasm


def _aer_unitary_circuit(qasm: str):
    """Parse OpenQASM into a measurement-free Qiskit circuit for mitigation methods."""
    from qiskit import QuantumCircuit, qasm2
    raw = qasm2.loads(_ensure_qelib(qasm))
    qc = QuantumCircuit(raw.num_qubits)
    for inst in raw.data:
        name = str(inst.operation.name)
        if name in ("measure", "barrier"):
            continue
        qc.append(inst.operation, [qc.qubits[qc.find_bit(q).index] for q in inst.qubits])
    return qc


def _aer_noise_model(noise_rate: float, scale: float = 1.0):
    """Bounded depolarizing gate + symmetric readout-bitflip Aer noise model."""
    from qiskit_aer.noise import NoiseModel, ReadoutError, depolarizing_error
    p = max(0.0, min(0.20, float(noise_rate) * float(scale)))
    if p <= 0.0:
        return None
    nm = NoiseModel()
    nm.add_all_qubit_quantum_error(depolarizing_error(p, 1), ["rx", "ry", "h", "x", "sdg"])
    nm.add_all_qubit_quantum_error(depolarizing_error(p, 2), ["cx", "cz"])
    nm.add_all_qubit_readout_error(ReadoutError([[1.0 - p, p], [p, 1.0 - p]]))
    return nm


def _aer_counts_batch(circuits: list[Any], *, noise_rate: float, scale: float,
                      shots: int, seed: int) -> list[dict[str, int]]:
    """Run a bounded circuit batch on Aer with deterministic per-circuit seeds."""
    from qiskit import transpile
    from qiskit_aer import AerSimulator
    nm = _aer_noise_model(noise_rate, scale)
    kwargs: dict[str, Any] = {"seed_simulator": int(seed)}
    if nm is not None:
        kwargs["noise_model"] = nm
    sim = AerSimulator(**kwargs)
    out: list[dict[str, int]] = []
    for idx, circ in enumerate(circuits):
        tc = transpile(circ, basis_gates=_AER_BASIS, optimization_level=0,
                       seed_transpiler=int(seed) + idx)
        raw = sim.run(tc, shots=int(shots),
                      seed_simulator=int(seed) + 1009 * (idx + 1)).result().get_counts()
        out.append({str(k).replace(" ", ""): int(v) for k, v in raw.items() if int(v) > 0})
    return out


def _z_coeffs(observable: str) -> dict[str, float]:
    if str(observable).strip().lower() != "z":
        raise ValueError(f"wider matrix mitigation helpers support observable 'z' only, got {observable!r}")
    return {"Z": 1.0}


def _run_cdr(qasm: str, observable: str, *, noise_rate: float, shots: int, seed: int) -> dict[str, Any]:
    from kubona.mitigation.cdr import (
        build_readout_cal_circuits, evaluate_cdr_batch, generate_cdr_training_circuits,
    )
    from kubona.mitigation.qwc import group_pauli_terms, measurement_circuit_for_basis
    coeffs = _z_coeffs(observable)
    qc = _aer_unitary_circuit(qasm)
    grouped = group_pauli_terms(coeffs)
    groups = grouped["groups"]
    if float(noise_rate) <= 0.0:
        target_counts = _aer_counts_batch(
            [measurement_circuit_for_basis(qc, g["basis"]) for g in groups],
            noise_rate=0.0, scale=1.0, shots=shots, seed=seed,
        )
        from kubona.mitigation.qwc import estimate_energy_from_qwc_counts
        raw = estimate_energy_from_qwc_counts(grouped, target_counts)
        return {
            "raw_value": float(raw["energy"]), "value": float(raw["energy"]),
            "uncertainty": float(raw["uncertainty"]), "ci95_mha": float(1.96 * raw["uncertainty"] * 1000.0),
            "model_adequate": True, "zero_noise_control": True,
            "training_circuits": 0, "readout_calibration": {"method": "skipped_zero_noise"},
            "details": {"precision_hint_mha": None, "zero_noise_control": True},
        }
    n_train = 8
    pkg = generate_cdr_training_circuits(
        qc, coeffs, n_circuits=n_train, seed=int(seed), symmetries=None,
        min_distinct_energies=min(4, n_train),
    )
    target_counts = _aer_counts_batch(
        [measurement_circuit_for_basis(qc, g["basis"]) for g in groups],
        noise_rate=noise_rate, scale=1.0, shots=shots, seed=seed,
    )
    train_counts: list[list[dict[str, int]]] = []
    for idx, tqc in enumerate(pkg["circuits"]):
        meas = [measurement_circuit_for_basis(tqc, g["basis"]) for g in groups]
        train_counts.append(_aer_counts_batch(
            meas, noise_rate=noise_rate, scale=1.0, shots=shots, seed=int(seed) + 31 * (idx + 1),
        ))
    cal_qcs = [c for _, c in build_readout_cal_circuits(int(qc.num_qubits))]
    cal_counts = _aer_counts_batch(
        cal_qcs, noise_rate=noise_rate, scale=1.0, shots=max(256, int(shots)), seed=int(seed) + 7,
    )
    ev = evaluate_cdr_batch(
        grouped, coeffs, target_counts, train_counts, pkg["exact_energies"],
        fci_exact_energy=float(pkg.get("target_exact_energy", 0.0)),
        readout_cal_counts=cal_counts, symmetries=None,
        train_sector_aligned=bool(pkg.get("sector_aligned", False)),
    )
    if not ev.get("ok"):
        raise ValueError(str(ev.get("error") or "CDR evaluation failed"))
    raw = ev["ablation_layers"]["raw_unmitigated"]
    cdr = ev["cdr"]
    return {
        "raw_value": float(raw["energy"]),
        "value": float(cdr["mitigated"]),
        "uncertainty": float(cdr["uncertainty"]),
        "ci95_mha": float(cdr["ci95_mha"]),
        "model_adequate": bool(cdr.get("model_adequate", False)),
        "condition_number": float(cdr.get("condition_number", 0.0)),
        "r_squared": float(cdr.get("r_squared", 0.0)),
        "training_circuits": n_train,
        "readout_calibration": ev.get("readout_calibration"),
        "details": {
            "precision_hint_mha": None,
            "model_adequate": bool(cdr.get("model_adequate", False)),
            "condition_number": float(cdr.get("condition_number", 0.0)),
            "r_squared": float(cdr.get("r_squared", 0.0)),
        },
    }


def _run_vncdr(qasm: str, observable: str, *, noise_rate: float, shots: int, seed: int) -> dict[str, Any]:
    from kubona.mitigation.cdr import fit_vncdr, generate_cdr_training_circuits
    from kubona.mitigation.qwc import (
        estimate_energy_from_qwc_counts, group_pauli_terms, measurement_circuit_for_basis,
    )
    coeffs = _z_coeffs(observable)
    qc = _aer_unitary_circuit(qasm)
    grouped = group_pauli_terms(coeffs)
    groups = grouped["groups"]
    scales = [1.0, 2.0, 3.0]
    if float(noise_rate) <= 0.0:
        target_counts = _aer_counts_batch(
            [measurement_circuit_for_basis(qc, g["basis"]) for g in groups],
            noise_rate=0.0, scale=1.0, shots=shots, seed=seed,
        )
        raw = estimate_energy_from_qwc_counts(grouped, target_counts)
        return {
            "raw_value": float(raw["energy"]), "value": float(raw["energy"]),
            "uncertainty": float(raw["uncertainty"]), "ci95_mha": float(1.96 * raw["uncertainty"] * 1000.0),
            "model_adequate": True, "zero_noise_control": True, "scales": scales,
            "training_circuits": 0,
            "details": {"zero_noise_control": True},
        }
    n_train = 6
    pkg = generate_cdr_training_circuits(
        qc, coeffs, n_circuits=n_train, seed=int(seed), symmetries=None,
        min_distinct_energies=min(4, n_train),
    )
    target_noisy: list[float] = []
    target_ses: list[float] = []
    train_noisy_matrix: list[list[float]] = []
    train_ses_matrix: list[list[float]] = []
    raw_energy_at_scale1: float | None = None
    raw_unc_at_scale1: float | None = None
    for scale in scales:
        target_counts = _aer_counts_batch(
            [measurement_circuit_for_basis(qc, g["basis"]) for g in groups],
            noise_rate=noise_rate, scale=scale, shots=shots, seed=seed,
        )
        raw_est = estimate_energy_from_qwc_counts(grouped, target_counts)
        target_noisy.append(float(raw_est["energy"]))
        target_ses.append(float(raw_est["uncertainty"]))
        if scale == scales[0]:
            raw_energy_at_scale1 = float(raw_est["energy"])
            raw_unc_at_scale1 = float(raw_est["uncertainty"])
    for idx, tqc in enumerate(pkg["circuits"]):
        row_e: list[float] = []
        row_se: list[float] = []
        for scale in scales:
            meas = [measurement_circuit_for_basis(tqc, g["basis"]) for g in groups]
            counts = _aer_counts_batch(
                meas, noise_rate=noise_rate, scale=scale, shots=shots,
                seed=int(seed) + 37 * (idx + 1),
            )
            est = estimate_energy_from_qwc_counts(grouped, counts)
            row_e.append(float(est["energy"]))
            row_se.append(float(est["uncertainty"]))
        train_noisy_matrix.append(row_e)
        train_ses_matrix.append(row_se)
    fit = fit_vncdr(
        train_noisy_matrix, pkg["exact_energies"], train_ses_matrix,
        target_noisy, target_ses, scales,
        raw_baseline_energy=raw_energy_at_scale1,
        raw_baseline_uncertainty=raw_unc_at_scale1,
    )
    return {
        "raw_value": float(raw_energy_at_scale1),
        "value": float(fit["mitigated"]),
        "uncertainty": float(fit["uncertainty"]),
        "ci95_mha": float(fit.get("ci95_mha", 1.96 * fit["uncertainty"] * 1000.0)),
        "model_adequate": bool(fit.get("model_adequate", False)),
        "condition_number": float(fit.get("condition_number", 0.0)),
        "r_squared": float(fit.get("r_squared", 0.0)),
        "training_circuits": n_train,
        "scales": scales,
        "details": {
            "model_adequate": bool(fit.get("model_adequate", False)),
            "chi2_reduced": family_float(fit.get("chi2_reduced")),
            "r_squared": family_float(fit.get("r_squared")),
            "loo_cv_mha": family_float(fit.get("loo_cv_mha")),
            "scales": scales,
        },
    }


def family_float(v: Any) -> float | None:
    try:
        f = float(v)
        return f if math.isfinite(f) else None
    except (TypeError, ValueError):
        return None




def _raw_readout_counts(qasm: str, *, noise_rate: float, shots: int, seed: int) -> tuple[dict[str, int], int]:
    """Run one bounded circuit on Aer with symmetric readout-bitflip noise."""
    from qiskit import qasm2
    from qiskit_aer import AerSimulator
    from qiskit_aer.noise import NoiseModel, ReadoutError
    qc = qasm2.loads(_ensure_qelib(qasm))
    n_qubits = int(qc.num_qubits)
    if n_qubits < 1 or n_qubits > 8:
        raise ValueError(f"readout matrix methods support 1..8 qubits, got {n_qubits}")
    p = float(noise_rate)
    if not math.isfinite(p) or p < 0.0 or p >= 0.35:
        raise ValueError("readout-bitflip probability must be in [0, 0.35)")
    kwargs: dict[str, Any] = {"seed_simulator": int(seed)}
    if p > 0.0:
        nm = NoiseModel()
        nm.add_all_qubit_readout_error(ReadoutError([[1.0 - p, p], [p, 1.0 - p]]))
        kwargs["noise_model"] = nm
    raw = AerSimulator(**kwargs).run(qc, shots=int(shots), seed_simulator=int(seed)).result().get_counts()
    counts = {str(k).replace(" ", ""): int(v) for k, v in raw.items() if int(v) > 0}
    if not counts:
        raise ValueError("Aer returned no readout counts")
    return counts, n_qubits


def _z_expectation(counts: dict[str, int], n_qubits: int, qubit: int) -> float:
    if qubit < 0 or qubit >= n_qubits:
        raise ValueError(f"qubit {qubit} outside circuit width {n_qubits}")
    total = int(sum(counts.values()))
    if total <= 0:
        raise ValueError("zero shots in readout counts")
    pos = -(int(qubit) + 1)
    acc = 0.0
    for bs, cnt in counts.items():
        padded = str(bs).replace(" ", "").zfill(n_qubits)
        sign = 1.0 if padded[pos] == "0" else -1.0
        acc += sign * float(int(cnt))
    return acc / float(total)


def _run_pea(qasm: str, observable: str, *, noise_rate: float, shots: int, seed: int,
             qubit: int = 0) -> dict[str, Any]:
    """Readout-bitflip probabilistic amplification + zero-noise extrapolation.

    For each amplification factor in (1, 2, 3), the readout channel is scaled
    to p_s = min(p*s, 0.35 - eps) and sampled with Aer; the Z expectation is
    extrapolated to zero with a linear fit. This is a readout-only PEA/EM
    simulation, not gate-level PEA.
    """
    if str(observable).strip().lower() != "z":
        raise ValueError("PEA matrix helper supports observable 'z' only")
    if float(noise_rate) <= 0.0:
        counts, n = _raw_readout_counts(qasm, noise_rate=0.0, shots=shots, seed=seed)
        val = _z_expectation(counts, n, qubit)
        return {"raw_value": val, "value": val, "uncertainty": math.sqrt(max(0.0, 1.0 - val * val) / shots),
                "details": {"noise_model": "readout_bitflip_amplification", "scales": [1.0],
                            "zero_noise_control": True, "qubit": qubit}}
    scales = [1.0, 2.0, 3.0]
    values: list[float] = []
    p = float(noise_rate)
    for idx, scale in enumerate(scales):
        p_s = min(0.349, p * scale)
        counts, n = _raw_readout_counts(qasm, noise_rate=p_s, shots=shots, seed=int(seed) + 17 * idx)
        values.append(_z_expectation(counts, n, qubit))
    import numpy as np
    coeffs = np.polyfit(np.asarray(scales, dtype=float), np.asarray(values, dtype=float), deg=1)
    value = float(np.polyval(coeffs, 0.0))
    raw_value = float(values[0])
    # Shot-noise propagation through linear extrapolation weights.
    try:
        weights = np.linalg.pinv(np.vander(scales, N=2, increasing=True))[0]
    except Exception:
        weights = np.array([0.5, 0.0, -0.5])
    var = sum(float(w) ** 2 * max(0.0, 1.0 - v * v) / shots for w, v in zip(weights, values))
    unc = math.sqrt(max(0.0, var))
    return {
        "raw_value": raw_value, "value": value, "uncertainty": unc,
        "details": {
            "noise_model": "readout_bitflip_amplification",
            "scales": scales,
            "scale_readout_rates": [min(0.349, p * s) for s in scales],
            "scale_values": values,
            "extrapolator": "linear",
            "qubit": qubit,
        },
    }


def _run_pec(qasm: str, observable: str, *, noise_rate: float, shots: int, seed: int,
             qubit: int = 0) -> dict[str, Any]:
    """Readout-bitflip probabilistic error cancellation via quasiprobability sampling.

    For symmetric bitflip readout error p, the inverse channel has quasiprobability
    masses q0=(1-p)/(1-2p), q1=-p/(1-2p) per qubit and sampling overhead
    gamma=(1/(1-2p))^n. Raw Aer noisy shots are post-processed by sampling a
    sign-weighted bitflip mask (probability p per qubit) and unscaling by gamma.
    """
    if str(observable).strip().lower() != "z":
        raise ValueError("PEC matrix helper supports observable 'z' only")
    p = float(noise_rate)
    if p >= 0.45:
        raise ValueError("readout PEC requires p < 0.45 for finite overhead")
    counts, n = _raw_readout_counts(qasm, noise_rate=p, shots=shots, seed=seed)
    if qubit < 0 or qubit >= n:
        raise ValueError(f"qubit {qubit} outside circuit width {n}")
    raw_value = _z_expectation(counts, n, qubit)
    if p <= 0.0:
        return {
            "raw_value": raw_value, "value": raw_value,
            "uncertainty": math.sqrt(max(0.0, 1.0 - raw_value * raw_value) / shots),
            "details": {"noise_model": "readout_bitflip_pec", "sampling_overhead": 1.0,
                        "shots": int(shots), "qubit": qubit, "zero_noise_control": True},
        }
    import numpy as np
    gamma = (1.0 / (1.0 - 2.0 * p)) ** n
    items = sorted(counts.items())
    strings = [str(k).replace(" ", "").zfill(n) for k, _ in items]
    probs = np.asarray([int(v) for _, v in items], dtype=float)
    probs = probs / float(np.sum(probs))
    rng = np.random.default_rng(int(seed) + 991)
    raw_idx = rng.choice(len(strings), size=int(shots), p=probs)
    masks = (rng.random(size=(int(shots), n)) < p).astype(np.int64)
    pos = n - 1 - int(qubit)
    est_samples = np.empty(int(shots), dtype=float)
    for i in range(int(shots)):
        bs = strings[int(raw_idx[i])]
        bits = [(ord(ch) - 48) ^ int(masks[i, j]) for j, ch in enumerate(bs)]
        sign = -1.0 if (int(np.sum(masks[i])) % 2 == 1) else 1.0
        z = 1.0 if bits[pos] == 0 else -1.0
        est_samples[i] = sign * z
    mean_samples = float(np.mean(est_samples))
    value = float(gamma * mean_samples)
    sample_std = float(np.std(est_samples, ddof=1)) if int(shots) > 1 else 0.0
    unc = float(gamma * sample_std / math.sqrt(max(1, int(shots))))
    return {
        "raw_value": raw_value, "value": value, "uncertainty": unc,
        "details": {
            "noise_model": "readout_bitflip_pec",
            "sampling_overhead": float(gamma),
            "shots": int(shots),
            "qubit": qubit,
            "bitflip_probability": p,
            "raw_counts_shots": int(sum(counts.values())),
        },
    }


def _run_vd(qasm: str, observable: str, *, noise_rate: float, shots: int, seed: int) -> dict[str, Any]:
    from kubona.mitigation.qwc import (
        estimate_energy_from_qwc_counts, group_pauli_terms, measurement_circuit_for_basis,
    )
    from kubona.mitigation.virtual_distillation import build_vd_circuits, evaluate_vd_counts
    coeffs = _z_coeffs(observable)
    qc = _aer_unitary_circuit(qasm)
    grouped = group_pauli_terms(coeffs)
    target_counts = _aer_counts_batch(
        [measurement_circuit_for_basis(qc, g["basis"]) for g in grouped["groups"]],
        noise_rate=noise_rate, scale=1.0, shots=shots, seed=seed,
    )
    raw = estimate_energy_from_qwc_counts(grouped, target_counts)
    plan = build_vd_circuits(qc, coeffs, symmetries=None)
    counts = _aer_counts_batch(plan["circuits"], noise_rate=noise_rate, scale=1.0,
                               shots=shots, seed=int(seed) + 13)
    ev = evaluate_vd_counts(
        plan, counts,
        raw_baseline_energy=float(raw["energy"]),
        raw_baseline_uncertainty=float(raw["uncertainty"]),
    )
    if not ev.get("ok"):
        raise ValueError(str(ev.get("error") or "VD evaluation failed"))
    return {
        "raw_value": float(raw["energy"]),
        "value": float(ev["energy"]),
        "uncertainty": float(ev["uncertainty"]),
        "ci95_mha": float(ev.get("ci95_mha", 1.96 * ev["uncertainty"] * 1000.0)),
        "model_adequate": bool(ev.get("model_adequate", False)),
        "mean_purity": family_float(ev.get("mean_purity")),
        "details": {
            "mean_purity": family_float(ev.get("mean_purity")),
            "min_purity": family_float(ev.get("min_purity")),
            "model_adequate": bool(ev.get("model_adequate", False)),
        },
    }


def _run_ev(qasm: str, observable: str, *, noise_rate: float, shots: int, seed: int) -> dict[str, Any]:
    from kubona.mitigation.echo_verification import (
        build_echo_verification_circuits, evaluate_echo_verification_counts,
    )
    from kubona.mitigation.qwc import (
        estimate_energy_from_qwc_counts, group_pauli_terms, measurement_circuit_for_basis,
    )
    coeffs = _z_coeffs(observable)
    qc = _aer_unitary_circuit(qasm)
    grouped = group_pauli_terms(coeffs)
    target_counts = _aer_counts_batch(
        [measurement_circuit_for_basis(qc, g["basis"]) for g in grouped["groups"]],
        noise_rate=noise_rate, scale=1.0, shots=shots, seed=seed,
    )
    raw = estimate_energy_from_qwc_counts(grouped, target_counts)
    plan = build_echo_verification_circuits(qc, coeffs, symmetries=None)
    counts = _aer_counts_batch(plan["circuits"], noise_rate=noise_rate, scale=1.0,
                               shots=shots, seed=int(seed) + 17)
    ev = evaluate_echo_verification_counts(
        plan, counts,
        raw_baseline_energy=float(raw["energy"]),
        raw_baseline_uncertainty=float(raw["uncertainty"]),
    )
    if not ev.get("ok"):
        raise ValueError(str(ev.get("error") or "EV evaluation failed"))
    return {
        "raw_value": float(raw["energy"]),
        "value": float(ev["energy"]),
        "uncertainty": float(ev["uncertainty"]),
        "ci95_mha": float(ev.get("ci95_mha", 1.96 * ev["uncertainty"] * 1000.0)),
        "model_adequate": bool(ev.get("model_adequate", False)),
        "echo_fidelity": family_float(ev.get("echo_fidelity")),
        "details": {
            "echo_fidelity": family_float(ev.get("echo_fidelity")),
            "model_adequate": bool(ev.get("model_adequate", False)),
        },
    }




# ---------------------------------------------------------------------------
# Executable chemistry energy benchmark rows (QSE and SQD on H2 active space)
# ---------------------------------------------------------------------------

_AER_CHEM_BASIS = ["rx", "ry", "rz", "h", "x", "sdg", "cx"]
_AER_CHEM_NOISE_GATES_1Q = ["rx", "ry", "rz", "h", "x", "sdg"]


def _chemistry_h2_inputs(benchmark: dict[str, Any]) -> dict[str, Any]:
    """Build tested H2 active-space integrals, reduced matrix, and exact FCI energy."""
    from pyscf import ao2mo, fci, gto, scf

    r = float(benchmark.get("bond_distance_angstrom", 0.7414))
    if not math.isfinite(r) or not (0.3 <= r <= 10.0):
        raise ValueError("chemistry benchmark bond_distance_angstrom must be in [0.3,10.0]")
    basis = str(benchmark.get("basis") or "sto-3g")
    mol = gto.M(atom=f"H 0 0 0; H 0 0 {r}", basis=basis, charge=0, spin=0, verbose=0)
    mf = scf.RHF(mol)
    mf.conv_tol = 1e-10
    mf.max_cycle = 200
    mf.kernel()
    if not mf.converged:
        raise RuntimeError("H2 chemistry benchmark RHF did not converge")
    h1e = mf.mo_coeff.T @ mf.get_hcore() @ mf.mo_coeff
    eri = ao2mo.restore(1, ao2mo.kernel(mol, mf.mo_coeff), mf.mo_coeff.shape[1])
    e_core = float(mol.energy_nuc())
    e_fci, ci = fci.FCI(mf).kernel()
    import numpy as np
    h4 = np.zeros((4, 4), dtype=complex)
    h4[0, 0] = 2.0 * h1e[0, 0] + eri[0, 0, 0, 0] + e_core
    h4[1, 1] = h1e[0, 0] + h1e[1, 1] + eri[0, 0, 1, 1] - eri[0, 1, 1, 0] + e_core
    h4[2, 2] = h4[1, 1]
    h4[3, 3] = 2.0 * h1e[1, 1] + eri[1, 1, 1, 1] + e_core
    h4[0, 3] = h4[3, 0] = eri[0, 1, 0, 1]
    return {
        "h1e": h1e, "eri": eri, "e_core": e_core, "e_fci": float(e_fci),
        "ci": ci, "h4": h4,
    }


def _pauli_2q_coefficients(h4: Any) -> dict[str, float]:
    import numpy as np
    i2 = np.eye(2, dtype=complex)
    x2 = np.array([[0, 1], [1, 0]], dtype=complex)
    y2 = np.array([[0, -1j], [1j, 0]], dtype=complex)
    z2 = np.array([[1, 0], [0, -1]], dtype=complex)
    paulis = {"I": i2, "X": x2, "Y": y2, "Z": z2}
    out: dict[str, float] = {}
    for term in ("II", "IZ", "ZI", "ZZ", "XX", "YY"):
        mat = np.kron(paulis[term[0]], paulis[term[1]])
        c = float(np.real(np.trace(mat @ h4)) / 4.0)
        if abs(c) > 1e-12:
            out[term] = c
    return out


def _chemistry_noise_model(noise_rate: float):
    from qiskit_aer.noise import NoiseModel, ReadoutError, depolarizing_error
    p = max(0.0, min(0.20, float(noise_rate)))
    if p <= 0.0:
        return None
    nm = NoiseModel()
    nm.add_all_qubit_quantum_error(depolarizing_error(p, 1), _AER_CHEM_NOISE_GATES_1Q)
    nm.add_all_qubit_quantum_error(depolarizing_error(p, 2), ["cx"])
    nm.add_all_qubit_readout_error(ReadoutError([[1.0 - p / 2.0, p / 2.0], [p / 2.0, 1.0 - p / 2.0]]))
    return nm


def _run_qse_h2(benchmark: dict[str, Any], *, noise_rate: float, shots: int, seed: int) -> dict[str, Any]:
    """Execute QSE on the bounded 2-qubit H2 reduced Hamiltonian with noisy QWC measurements."""
    from qiskit import transpile
    from qiskit_aer import AerSimulator
    from kubona.mitigation.ansatz import build_h2_givens_ansatz
    from kubona.mitigation.qse import build_qse_plan, solve_qse_from_expectations
    from kubona.mitigation.qwc import measurement_circuit_for_basis, pauli_parity_eigenvalue

    inputs = _chemistry_h2_inputs(benchmark)
    coeffs = _pauli_2q_coefficients(inputs["h4"])
    plan = build_qse_plan(coeffs)
    theta = float(benchmark.get("theta", -0.22354))
    qc = build_h2_givens_ansatz([theta])
    nm = _chemistry_noise_model(noise_rate)
    kwargs: dict[str, Any] = {"seed_simulator": int(seed)}
    if nm is not None:
        kwargs["noise_model"] = nm
    sim = AerSimulator(**kwargs)
    exps: dict[str, float] = {}
    ses: dict[str, float] = {}
    for gi, grp in enumerate(plan["grouped"]["groups"]):
        mc = measurement_circuit_for_basis(qc, grp["basis"])
        tq = transpile(mc, basis_gates=_AER_CHEM_BASIS, optimization_level=0,
                       seed_transpiler=int(seed) + gi)
        counts = sim.run(tq, shots=int(shots), seed_simulator=int(seed) + 131 * (gi + 1)).result().get_counts()
        clean = {str(k).replace(" ", ""): int(v) for k, v in counts.items() if int(v) > 0}
        total = int(sum(clean.values()))
        if total <= 0:
            raise ValueError("QSE chemistry measurement returned no counts")
        for term in grp["terms"]:
            acc = 0.0
            for bs, n in clean.items():
                acc += float(n) * float(pauli_parity_eigenvalue(term, bs))
            exp = acc / float(total)
            exps[term] = exp
            ses[term] = math.sqrt(max(0.0, 1.0 - exp * exp) / float(total))
    # Raw noisy Hamiltonian expectation before QSE.
    raw = float(coeffs.get("II", 0.0))
    for term, c in coeffs.items():
        if term != "II":
            raw += float(c) * float(exps.get(term, 0.0))
    qse = solve_qse_from_expectations(
        plan, exps, pauli_std_errors=ses, s_min=1e-2,
        n_bootstrap=32, seed=int(seed),
    )
    if not qse.get("ok"):
        raise ValueError(str(qse.get("error") or "QSE solve failed"))
    return {
        "raw_value": raw,
        "value": float(qse["energy"]),
        "uncertainty": float(qse.get("uncertainty") or 0.0),
        "true_value": float(inputs["e_fci"]),
        "model_adequate": bool(qse.get("model_adequate", False)),
        "details": {
            "chemistry_benchmark": "h2_active_space_sto3g",
            "pauli_expectations": exps,
            "s_min": 1e-2,
            "subspace_dim": qse.get("subspace_dim"),
            "effective_rank": qse.get("effective_rank"),
        },
    }


def _run_sqd_h2(benchmark: dict[str, Any], *, noise_rate: float, shots: int, seed: int) -> dict[str, Any]:
    """Execute SQD/S-CORE on noisy computational-basis counts for the H2 active space."""
    from qiskit import QuantumCircuit, transpile
    from qiskit_aer import AerSimulator
    from kubona.mitigation.sqd import run_sqd_from_counts
    import numpy as np

    inputs = _chemistry_h2_inputs(benchmark)
    ci = np.asarray(inputs["ci"], dtype=float)
    # FCI ci is (alpha determinants x beta determinants); map to JW 4-qubit basis.
    vec = np.zeros(16, dtype=complex)
    masks = [1, 2]
    for ia, a in enumerate(masks):
        for ib, b in enumerate(masks):
            vec[a | (b << 2)] = float(ci[ia, ib])
    norm = float(np.linalg.norm(vec))
    if norm <= 1e-12:
        raise ValueError("H2 FCI state vector is zero")
    vec = vec / norm
    qc = QuantumCircuit(4)
    qc.initialize(vec, range(4))
    qc.measure_all()
    tqc = transpile(qc, basis_gates=_AER_CHEM_BASIS, optimization_level=0,
                    seed_transpiler=int(seed))
    nm = _chemistry_noise_model(noise_rate)
    kwargs: dict[str, Any] = {"seed_simulator": int(seed)}
    if nm is not None:
        kwargs["noise_model"] = nm
    raw = AerSimulator(**kwargs).run(tqc, shots=int(shots), seed_simulator=int(seed)).result().get_counts()
    counts = {str(k).replace(" ", ""): int(v) for k, v in raw.items() if int(v) > 0}
    if not counts:
        raise ValueError("SQD chemistry sampling returned no counts")
    sqd = run_sqd_from_counts(
        counts, inputs["h1e"], inputs["eri"], float(inputs["e_core"]),
        n_alpha=1, n_beta=1, n_iterations=3, n_batches=1,
        max_subspace_dim=16, seed=int(seed),
    )
    if not sqd.get("ok"):
        raise ValueError(str(sqd.get("error") or "SQD solve failed"))
    return {
        "raw_value": None,
        "value": float(sqd["energy"]),
        "uncertainty": float(sqd.get("uncertainty") or 0.0),
        "true_value": float(inputs["e_fci"]),
        "model_adequate": bool(sqd.get("model_adequate", False)),
        "details": {
            "chemistry_benchmark": "h2_active_space_sto3g",
            "subspace_dim": sqd.get("subspace_dim"),
            "raw_valid_fraction": sqd.get("raw_valid_fraction"),
            "batches": len(sqd.get("batch_energies") or []) or 1,
            "iterations": len(sqd.get("iterations") or []),
        },
    }


def run_qem_matrix(
    *,
    config: dict[str, Any] | None = None,
    config_path: str | Path | None = None,
    seed_override: int | None = None,
    shots_override: int | None = None,
    store: ArtifactStore | None = None,
    archive: bool = True,
) -> dict[str, Any]:
    """Run the fixed offline QEM matrix and optionally archive the report."""
    from kubona.mitigation.power_gate import assess_statistical_power
    from kubona.mitigation.zne import run_zne

    t0 = time.perf_counter()
    cfg = _load_config(config, config_path)
    shots = int(shots_override if shots_override is not None else cfg.get("shots", 4096))
    if shots < 128 or shots > 1_000_000:
        raise ValueError("shots_override must be in [128,1000000]")
    scales = tuple(int(s) for s in cfg.get("scales", [1, 3, 5]))
    seeds = [int(s) for s in cfg.get("seeds", [7])]
    if seed_override is not None:
        seeds = [int(seed_override)]
    executed_methods = [str(m).upper() for m in cfg.get("executed_methods", ["NONE", "ZNE", "M3"])]
    estimated_methods = [str(m).upper() for m in cfg.get("estimated_methods", [])]
    runs: list[dict[str, Any]] = []
    failure_modes: list[dict[str, Any]] = []

    for circuit_cfg in cfg["circuits"]:
        cid = str(circuit_cfg.get("id") or "")
        qasm = str(circuit_cfg.get("qasm") or "")
        true_value = float(circuit_cfg.get("true_value"))
        qubit = int(circuit_cfg.get("qubit", 0))
        if not cid or not qasm:
            raise ValueError("each QEM circuit requires id and qasm")
        try:
            circuit = _parse_circuit(qasm)
            n_qubits = int(circuit.num_qubits)
        except Exception as exc:  # noqa: BLE001
            failure_modes.append({"circuit": cid, "stage": "parse", "error": f"{type(exc).__name__}: {exc}"})
            continue
        for noise_rate in [float(n) for n in cfg["noise_rates"]]:
            for seed in seeds:
                if "ZNE" in executed_methods or "NONE" in executed_methods:
                    try:
                        zne = run_zne(circuit, observable=str(circuit_cfg.get("observable") or "z"),
                                      qubit=qubit, shots=shots, noise_rate=noise_rate,
                                      scales=scales, seed=seed, extrapolator="richardson")
                        if "NONE" in executed_methods:
                            raw = float(zne.raw_value)
                            raw_err = abs(raw - true_value)
                            runs.append({
                                "circuit": cid, "regime": circuit_cfg.get("regime", ""),
                                "method": "NONE", "status": "executed_noisy_simulation",
                                "noise_rate": noise_rate, "seed": seed, "shots": shots,
                                "device": "noise-aware-density-matrix-simulator",
                                "true_value": true_value, "value": raw, "abs_error": raw_err,
                                "abs_error_mha": raw_err * 1000.0,
                                "units": "dimensionless_expectation",
                                "cost_usd": 0.0, "qpu_seconds": 0.0,
                                "claim_verdict": "not_claimable_offline_simulation",
                                "measured": False, "hardware": False,
                            })
                        if "ZNE" in executed_methods:
                            mit = float(zne.mitigated_value)
                            mit_err = abs(mit - true_value)
                            raw_err = abs(float(zne.raw_value) - true_value)
                            runs.append({
                                "circuit": cid, "regime": circuit_cfg.get("regime", ""),
                                "method": "ZNE", "status": "executed_noisy_simulation",
                                "noise_rate": noise_rate, "seed": seed, "shots": shots,
                                "device": "noise-aware-density-matrix-simulator",
                                "true_value": true_value, "value": mit, "abs_error": mit_err,
                                "abs_error_mha": mit_err * 1000.0,
                                "raw_value": float(zne.raw_value), "raw_abs_error": raw_err,
                                "interval_95": list(zne.interval_95),
                                "condition_number": float(zne.condition_number),
                                "extrapolator": zne.extrapolator, "clip": bool(zne.clip),
                                "units": "dimensionless_expectation",
                                "cost_usd": 0.0, "qpu_seconds": 0.0,
                                "claim_verdict": ("not_claimable_offline_simulation"
                                                  if not (mit_err < raw_err) else
                                                  "offline_simulation_improved_not_claimable"),
                                "measured": False, "hardware": False,
                            })
                    except Exception as exc:  # noqa: BLE001 — archive failure modes
                        failure_modes.append({
                            "circuit": cid, "method": "ZNE/NONE", "noise_rate": noise_rate,
                            "seed": seed, "error": f"{type(exc).__name__}: {exc}",
                        })
                if "M3" in executed_methods:
                    try:
                        m3 = _run_m3_readout(
                            qasm, observable=str(circuit_cfg.get("observable") or "z"),
                            qubit=qubit, true_value=true_value, noise_rate=noise_rate,
                            shots=shots, seed=seed,
                        )
                        runs.append({
                            "circuit": cid, "regime": circuit_cfg.get("regime", ""),
                            "method": "M3", "status": "executed_noisy_simulation",
                            "noise_rate": noise_rate, "seed": seed, "shots": shots,
                            "device": "aer-readout-bitflip-simulator",
                            "true_value": true_value, "value": m3["mitigated_value"],
                            "abs_error": m3["mitigated_abs_error"],
                            "abs_error_mha": m3["mitigated_abs_error"] * 1000.0,
                            "raw_value": m3["raw_value"],
                            "raw_abs_error": m3["raw_abs_error"],
                            "calibration": m3["calibration"],
                            "units": "dimensionless_expectation",
                            "cost_usd": 0.0, "qpu_seconds": 0.0,
                            "claim_verdict": ("not_claimable_offline_simulation"
                                              if not (m3["mitigated_abs_error"] < m3["raw_abs_error"]) else
                                              "offline_simulation_improved_not_claimable"),
                            "measured": False, "hardware": False,
                        })
                    except Exception as exc:  # noqa: BLE001
                        failure_modes.append({
                            "circuit": cid, "method": "M3", "noise_rate": noise_rate,
                            "seed": seed, "error": f"{type(exc).__name__}: {exc}",
                        })
                for wider_method, wider_fn in (
                    ("CDR", _run_cdr), ("VNCDR", _run_vncdr),
                    ("VD", _run_vd), ("EV", _run_ev),
                    ("PEA", _run_pea), ("PEC", _run_pec),
                ):
                    if wider_method not in executed_methods:
                        continue
                    try:
                        obs = str(circuit_cfg.get("observable") or "z")
                        wres = wider_fn(qasm, obs, noise_rate=noise_rate, shots=shots, seed=seed)
                        raw_val = float(wres["raw_value"])
                        mit_val = float(wres["value"])
                        raw_err = abs(raw_val - true_value)
                        mit_err = abs(mit_val - true_value)
                        runs.append({
                            "circuit": cid, "regime": circuit_cfg.get("regime", ""),
                            "method": wider_method, "status": "executed_noisy_simulation",
                            "noise_rate": noise_rate, "seed": seed, "shots": shots,
                            "device": ("aer-readout-bitflip-simulator" if wider_method in ("PEA", "PEC") else "aer-depolarizing-readout-simulator"),
                            "true_value": true_value, "value": mit_val,
                            "abs_error": mit_err, "abs_error_mha": mit_err * 1000.0,
                            "raw_value": raw_val, "raw_abs_error": raw_err,
                            "uncertainty": float(wres.get("uncertainty", 0.0)),
                            "ci95_mha": float(wres.get("ci95_mha", 0.0)),
                            "model_adequate": bool(wres.get("model_adequate", False)),
                            "details": wres.get("details", {}),
                            "units": "dimensionless_expectation",
                            "cost_usd": 0.0, "qpu_seconds": 0.0,
                            "claim_verdict": ("offline_simulation_improved_not_claimable"
                                              if mit_err < raw_err else "not_claimable_offline_simulation"),
                            "measured": False, "hardware": False,
                        })
                    except Exception as exc:  # noqa: BLE001 — archive failure modes
                        failure_modes.append({
                            "circuit": cid, "method": wider_method,
                            "noise_rate": noise_rate, "seed": seed,
                            "error": f"{type(exc).__name__}: {exc}",
                        })
                for method in estimated_methods:
                    try:
                        est = assess_statistical_power(
                            method=method, n_qubits=n_qubits, n_2q_gates=max(0, n_qubits - 1),
                            shots=shots, tolerance_mha=1.6, hamiltonian_l1_ha=1.0,
                        )
                        runs.append({
                            "circuit": cid, "regime": circuit_cfg.get("regime", ""),
                            "method": method, "status": "estimate_only_not_executed",
                            "estimate_only": True, "noise_rate": noise_rate,
                            "seed": seed, "shots": shots,
                            "device": "pre_dispatch_power_model",
                            "units": "millihartree_predicted",
                            "predicted_se_mha": est.get("predicted_se_mha"),
                            "predicted_bias_bound_mha": est.get("predicted_bias_bound_mha"),
                            "predicted_single_pass_prob": est.get("predicted_single_pass_prob"),
                            "predicted_consecutive_2x_pass_prob": est.get("predicted_consecutive_2x_pass_prob"),
                            "power_ok": est.get("power_ok"),
                            "estimated_qpu_seconds": est.get("estimated_qpu_seconds"),
                            "estimated_ru": est.get("estimated_ru"),
                            "estimated_total_shots": est.get("estimated_total_shots"),
                            "cost_usd": 0.0, "qpu_seconds": 0.0,
                            "claim_verdict": "estimate_only_not_claimable",
                            "measured": False, "hardware": False,
                            "failure_modes": ["offline_matrix_v1_does_not_execute_this_method"],
                        })
                    except Exception as exc:  # noqa: BLE001
                        failure_modes.append({
                            "circuit": cid, "method": method, "noise_rate": noise_rate,
                            "seed": seed, "error": f"{type(exc).__name__}: {exc}",
                        })
    # Executable chemistry energy-benchmark rows (QSE/SQD on bounded H2 active space).
    chem_cfg = cfg.get("chemistry_benchmark")
    if chem_cfg is not None:
        chem_shots = max(int(shots), 4096)
        for noise_rate in [float(n) for n in cfg["noise_rates"]]:
            for seed in seeds:
                for method, chem_fn in (("QSE", _run_qse_h2), ("SQD", _run_sqd_h2)):
                    if method not in executed_methods:
                        continue
                    try:
                        cres = chem_fn(chem_cfg, noise_rate=noise_rate, shots=chem_shots, seed=seed)
                        true_v = float(cres["true_value"])
                        mit_v = float(cres["value"])
                        raw_v = cres.get("raw_value")
                        mit_err = abs(mit_v - true_v)
                        raw_err = abs(float(raw_v) - true_v) if raw_v is not None else None
                        improved = raw_err is not None and mit_err < raw_err
                        runs.append({
                            "circuit": str(chem_cfg.get("id") or "h2_active_space"),
                            "regime": str(chem_cfg.get("label") or "H2 active-space ground energy"),
                            "method": method, "status": "executed_noisy_simulation",
                            "noise_rate": noise_rate, "seed": seed, "shots": chem_shots,
                            "device": "aer-depolarizing-readout-simulator",
                            "true_value": true_v, "value": mit_v,
                            "abs_error": mit_err, "abs_error_mha": mit_err * 1000.0,
                            **({"raw_value": float(raw_v), "raw_abs_error": raw_err}
                               if raw_v is not None else {"raw_value": None}),
                            "uncertainty": float(cres.get("uncertainty", 0.0)),
                            "model_adequate": bool(cres.get("model_adequate", False)),
                            "details": cres.get("details", {}),
                            "units": "hartree",
                            "cost_usd": 0.0, "qpu_seconds": 0.0,
                            "claim_verdict": ("offline_simulation_improved_not_claimable"
                                              if improved else "not_claimable_offline_simulation"),
                            "measured": False, "hardware": False,
                        })
                    except Exception as exc:  # noqa: BLE001 — archive failure modes
                        failure_modes.append({
                            "method": method, "noise_rate": noise_rate, "seed": seed,
                            "error": f"{type(exc).__name__}: {exc}",
                        })
    elif any(m in executed_methods for m in ("QSE", "SQD")):
        failure_modes.append({
            "method": "QSE/SQD",
            "error": "executed_methods requests QSE/SQD but config has no chemistry_benchmark",
        })

    # Aggregate per-method summary (mean executed error, counts, failures).
    summary: dict[str, dict[str, Any]] = {}
    for r in runs:
        m = r["method"]
        entry = summary.setdefault(m, {"count": 0, "executed_count": 0, "estimate_count": 0,
                                       "mean_abs_error": None, "claim_verdicts": {}})
        entry["count"] += 1
        if r["status"] == "executed_noisy_simulation":
            entry["executed_count"] += 1
            errs = [x["abs_error"] for x in runs if x["method"] == m and x["status"] == "executed_noisy_simulation"]
            entry["mean_abs_error"] = float(sum(errs) / len(errs))
        else:
            entry["estimate_count"] += 1
        v = r["claim_verdict"]
        entry["claim_verdicts"][v] = entry["claim_verdicts"].get(v, 0) + 1
    out: dict[str, Any] = {
        "success": True,
        "kind": "chemistry_qem_matrix",
        "matrix_schema": cfg.get("schema"),
        "matrix_hash": sha256_hex(canonical_json_bytes(cfg)),
        "executed_methods": executed_methods,
        "estimated_methods": estimated_methods,
        "shots": shots, "scales": list(scales), "seeds": seeds,
        "noise_rates": [float(n) for n in cfg["noise_rates"]],
        "run_count": len(runs),
        "failure_modes": failure_modes,
        "runs": runs,
        "summary": summary,
        "units": {"energy": "hartree", "error_reported": "millihartree for energy rows; dimensionless expectation error x1000 labeled abs_error_mha",
                  "cost": "USD", "qpu_time": "seconds", "ru": "runtime_units_estimate"},
        "budget_spend": {"usd_spent": 0.0, "qpu_seconds_spent": 0.0, "note": "offline simulation only; no QPU/cloud spend"},
        "claim_verdict": "not_claimable_offline_benchmark",
        "measured": False, "hardware": False,
        "limitations": (
            "Offline no-spend matrix: NONE/ZNE are real noisy density-matrix simulations; M3 is a real "
            "Aer symmetric readout-bitflip simulation + calibration/mitigation; CDR/VNCDR/VD/EV are real "
            "Aer depolarizing+readout noisy-simulation executions and PEA/PEC are real readout-bitflip "
            "amplification/extrapolation and quasiprobability-sampling cancellations on bounded circuits "
            "(some may degrade at bounded shots). QSE/SQD execute on the bounded H2 active-space chemistry "
            "benchmark (QSE via noisy QWC expectations; SQD via noisy computational-basis counts + S-CORE) "
            "and are labeled separately with Hartree units. No hardware/QPU result or chemical-accuracy claim."
        ),
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
    }
    if archive:
        try:
            st = store or ArtifactStore()
            artifact = st.put_json(out, kind="qem_matrix_report")
            out["archive_artifact"] = artifact
            out["archive_sha256"] = artifact["sha256"]
        except Exception as exc:  # noqa: BLE001
            return {"success": False, "kind": "chemistry_qem_matrix",
                    "error": f"QEM archive failed: {type(exc).__name__}: {exc}",
                    "error_code": getattr(exc, "code", "artifact_error"),
                    "matrix": out}
    return out


def _budget_register_path() -> Path:
    env = os.environ.get("KUBONA_CHEMISTRY_QEM_BUDGET_FILE", "").strip()
    if env:
        return Path(env).expanduser()
    store = ArtifactStore()
    return store.root / "qem_budget_register.json"


def record_qem_budget(event: dict[str, Any]) -> dict[str, Any]:
    """Append one local budget/spend entry with validation and hash-chained register."""
    if not isinstance(event, dict):
        raise ValueError("QEM budget event must be a JSON object")
    try:
        amount = float(event.get("amount_usd", 0.0))
    except (TypeError, ValueError) as exc:
        raise ValueError("amount_usd must be numeric") from exc
    if not math.isfinite(amount) or amount < 0:
        raise ValueError("amount_usd must be finite and >= 0")
    kind = str(event.get("kind") or "").strip()
    if kind not in ("budget_requested", "spend_recorded", "refusal", "attempt_blocked"):
        raise ValueError("budget event kind must be budget_requested|spend_recorded|refusal|attempt_blocked")
    path = _budget_register_path()
    path.parent.mkdir(parents=True, exist_ok=True)
    entries: list[dict[str, Any]] = []
    if path.exists():
        try:
            raw = json.loads(path.read_text(encoding="utf-8"))
            entries = raw.get("entries", []) if isinstance(raw, dict) else []
        except Exception as exc:  # noqa: BLE001
            raise ValueError(f"existing QEM budget register is unreadable: {exc}") from exc
    prev_hash = entries[-1].get("entry_hash", "") if entries else ""
    payload = {
        "index": len(entries), "timestamp": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "kind": kind, "amount_usd": amount,
        "note": str(event.get("note") or "")[:500],
        "attempt_id": str(event.get("attempt_id") or "")[:128],
        "prev_hash": prev_hash,
    }
    entry_hash = sha256_hex(canonical_json_bytes(payload))
    entry = {**payload, "entry_hash": entry_hash}
    entries.append(entry)
    if len(entries) > 5000:
        raise ValueError("QEM budget register exceeds 5000 entries cap")
    doc = {"schema": "kubona.chemistry.qem_budget_register/v1",
           "entries": entries, "head_hash": entry_hash,
           "total_spend_recorded_usd": sum(e["amount_usd"] for e in entries if e["kind"] == "spend_recorded"),
           "note": "Local append-only budget/spend register; no QPU spend occurs in offline matrix runs."}
    tmp = path.with_name(path.name + f".tmp.{os.getpid()}")
    tmp.write_text(canonical_json_bytes(doc).decode("utf-8"), encoding="utf-8")
    os.replace(tmp, path)
    return {"ok": True, "entry": entry, "total_spend_recorded_usd": doc["total_spend_recorded_usd"],
            "entries_count": len(entries)}


__all__ = ["DEFAULT_MATRIX_CONFIG", "record_qem_budget", "run_qem_matrix"]
