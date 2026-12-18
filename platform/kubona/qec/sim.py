"""Circuit-level QEC memory simulator with Wilson 95% CIs and baseline comparison (Phase 2)."""

from __future__ import annotations

import math
from typing import Any

import numpy as np
import stim

from kubona.qec.circuits import (
    CircuitNoiseModel,
    build_css_memory_circuit,
    build_surface_code_memory_circuit,
    compute_dem_proximity,
    verify_circuit_distance,
)
from kubona.qec.decoders import decode_bplsd, decode_bposd, decode_pymatching, tune_ebposd_weights


def wilson_ci(errors: int, shots: int, *, confidence: float = 0.99) -> tuple[float, float]:
    """Exact Wilson score confidence interval (supports 0.95 and 0.99 levels)."""
    if shots <= 0:
        return 0.0, 1.0
    z = 2.5758293035489004 if confidence >= 0.985 else 1.959963984540054
    p = errors / shots
    denom = 1.0 + (z * z) / shots
    center = (p + (z * z) / (2.0 * shots)) / denom
    half = (z * math.sqrt((p * (1.0 - p) + (z * z) / (4.0 * shots)) / shots)) / denom
    return max(0.0, center - half), min(1.0, center + half)


def wilson_ci_95(errors: int, shots: int) -> tuple[float, float]:
    """Exact 95% Wilson score interval for a binomial proportion."""
    return wilson_ci(errors, shots, confidence=0.95)


def matched_surface_distance_for_budget(total_qubits: int) -> int:
    """Return the largest odd rotated surface code distance d >= 3 fitting within total_qubits (2*d^2 - 1 <= budget)."""
    best = 3
    d = 3
    while 2 * d * d - 1 <= int(total_qubits):
        best = d
        d += 2
    return best


def simulate_memory_circuit(
    circuit: stim.Circuit,
    *,
    shots: int = 1000,
    rounds: int = 3,
    num_logicals: int = 1,
    decoder: str = "auto",
    seed: int = 7,
    code_name: str = "qec_circuit",
    noise_meta: dict[str, Any] | None = None,
    degree_weights: dict[int, float] | None = None,
    max_iter: int = 32,
    basis: str = "z",
) -> dict[str, Any]:
    """Sample a Stim memory circuit, decode with PyMatching or BP-OSD, and emit experiment-result-v1."""
    if shots < 1:
        raise ValueError(f"shots must be >= 1, got {shots}")
    basis_norm = str(basis or "z").strip().lower()
    if basis_norm not in ("x", "z"):
        basis_norm = "z"
    sampler = circuit.compile_detector_sampler(seed=seed)
    dets, obs = sampler.sample(shots=shots, separate_observables=True)
    obs = np.asarray(obs, dtype=np.uint8)
    if obs.ndim == 1:
        obs = obs.reshape(-1, 1)

    chosen = decoder
    if chosen == "auto":
        try:
            dem = circuit.detector_error_model(decompose_errors=True)
            chosen = "pymatching"
        except Exception:
            dem = circuit.detector_error_model(decompose_errors=False)
            chosen = "bposd"
    elif chosen == "pymatching":
        dem = circuit.detector_error_model(decompose_errors=True)
    else:
        dem = circuit.detector_error_model(decompose_errors=False)

    tuned_weights = degree_weights
    if chosen == "ebposd" and tuned_weights is None and shots >= 32:
        # Held-out calibration split using an independent seed (never touching test shots!)
        cal_sampler = circuit.compile_detector_sampler(seed=int(seed) + 100_003)
        cal_dets, cal_obs = cal_sampler.sample(shots=min(128, max(32, shots // 4)), separate_observables=True)
        cal_obs = np.asarray(cal_obs, dtype=np.uint8)
        if cal_obs.ndim == 1:
            cal_obs = cal_obs.reshape(-1, 1)
        try:
            tune_res = tune_ebposd_weights(dem, cal_dets, cal_obs, max_iter=5 if max_iter == 32 else max_iter)
            tuned_weights = tune_res.get("degree_weights")
        except Exception:
            tuned_weights = None

    if chosen == "pymatching":
        preds, lat_us = decode_pymatching(dem, dets)
    elif chosen in ("bposd", "ebposd"):
        eff_iter = 5 if (chosen == "ebposd" and max_iter == 32) else max_iter
        preds, lat_us = decode_bposd(dem, dets, max_iter=eff_iter, degree_weights=tuned_weights)
    elif chosen == "bplsd":
        preds, lat_us = decode_bplsd(dem, dets, max_iter=max_iter, degree_weights=tuned_weights)
    else:
        raise ValueError(f"unknown decoder {decoder!r}: use auto, pymatching, bposd, bplsd, or ebposd")

    if preds.ndim == 1:
        preds = preds.reshape(-1, 1)
    logical_failures = np.any(preds != obs, axis=1)
    n_errors = int(np.sum(logical_failures))
    ler = n_errors / shots
    ci_lo, ci_hi = wilson_ci_95(n_errors, shots)
    ci99_lo, ci99_hi = wilson_ci(n_errors, shots, confidence=0.99)
    ler_per_round = 1.0 - ((1.0 - min(0.999999, ler)) ** (1.0 / max(1, rounds)))
    ler_per_logical_per_round = ler_per_round / max(1, num_logicals)
    d_circ_info = verify_circuit_distance(circuit)
    prox = compute_dem_proximity(circuit)

    return {
        "result_version": "experiment-result-v1",
        "success": True,
        "kind": "qec_memory_sim",
        "code_name": code_name,
        "total_qubits": int(circuit.num_qubits),
        "k": int(num_logicals),
        "rounds": int(rounds),
        "shots": int(shots),
        "errors": n_errors,
        "seed": int(seed),
        "basis": basis_norm,
        "metric_kind": "ler_any_logical_per_round",
        "ler": round(ler, 6),
        "ci_low": round(ci_lo, 6),
        "ci_high": round(ci_hi, 6),
        "ci_level": 0.95,
        "ci99_low": round(ci99_lo, 6),
        "ci99_high": round(ci99_hi, 6),
        "ler_per_round": round(ler_per_round, 6),
        "ler_per_logical_per_round": round(ler_per_logical_per_round, 6),
        "decoder": chosen,
        "decoder_latency_us": lat_us,
        "d_circ": d_circ_info.get("d_circ"),
        "d_circ_method": d_circ_info.get("method"),
        "dem_proximity": prox,
        "noise": noise_meta or {},
        "measured": True,
        "hardware": False,
    }


def benchmark_css_vs_surface(
    hx: np.ndarray,
    hz: np.ndarray,
    *,
    noise: CircuitNoiseModel,
    shots: int = 1000,
    rounds: int = 3,
    surface_distance: int | None = None,
    seed: int = 7,
    code_name: str = "css_candidate",
    decoder: str = "bposd",
) -> dict[str, Any]:
    """Compare a CSS/BB code against an equal-qubit-budget rotated surface-code baseline."""
    c_css, meta_css = build_css_memory_circuit(hx, hz, rounds=rounds, noise=noise)
    surf_d = surface_distance if surface_distance is not None else matched_surface_distance_for_budget(meta_css["total_qubits"])
    res_css = simulate_memory_circuit(
        c_css,
        shots=shots,
        rounds=rounds,
        num_logicals=meta_css["k"],
        decoder=decoder,
        seed=seed,
        code_name=code_name,
        noise_meta=meta_css["noise"],
    )

    c_surf, meta_surf = build_surface_code_memory_circuit(surf_d, rounds=rounds, noise=noise)
    res_surf = simulate_memory_circuit(
        c_surf,
        shots=shots,
        rounds=rounds,
        num_logicals=1,
        decoder="pymatching",
        seed=seed,
        code_name=f"surface_d{surf_d}",
        noise_meta=meta_surf["noise"],
    )

    non_overlapping_win = bool(res_css["ci_high"] < res_surf["ci_low"])
    non_overlapping_win_99 = bool(res_css["ci99_high"] < res_surf["ci99_low"])
    return {
        "candidate": res_css,
        "surface_baseline": res_surf,
        "matched_surface_distance": surf_d,
        "noise": noise.to_dict(),
        "non_overlapping_win": non_overlapping_win,
        "non_overlapping_win_99": non_overlapping_win_99,
    }
