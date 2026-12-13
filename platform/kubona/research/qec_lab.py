"""QEC decoder lab: measured logical error, latency, and distance scaling.

Wraps the existing Kubona QEC simulator (Stim + PyMatching/BP-OSD) so decoder
claims are measured, not asserted. The lab never claims a hardware result.
"""

from __future__ import annotations

import math
from typing import Any

from kubona.qec.circuits import build_surface_code_memory_circuit, uniform_depolarizing_noise
from kubona.qec.sim import simulate_memory_circuit

import numpy as np


def _shot_failures(preds: np.ndarray, observed: np.ndarray) -> int:
    """Shots where ANY logical observable is mispredicted (multi-logical safe).

    The old scalar code compared only logical 0, so a k>1 code silently
    under-counted failures.
    """
    return int(np.sum(np.any(preds != observed, axis=1)))


def _weighted_coset_vote(pred_stack: np.ndarray, weights: list[float]) -> np.ndarray:
    """Per-logical weighted majority vote over members.

    pred_stack is (members, shots, logicals); the result is (shots, logicals).
    Voting per logical bit keeps a single decoder's wrong logical from
    discarding the other logicals' correct votes.
    """
    arr = np.stack(pred_stack, axis=0).astype(float)
    w = np.asarray(weights, dtype=float).reshape(-1, 1, 1)
    score = np.sum(w * arr, axis=0) / float(np.sum(weights))
    return (score >= 0.5).astype(np.uint8)


def run_decoder_lab(
    distances: list[int] | None = None,
    *,
    rounds: int = 3,
    shots: int = 100,
    physical_error: float = 0.001,
    seed: int = 7,
    decoder: str = "pymatching",
) -> dict[str, Any]:
    """Run a bounded surface-code memory sweep.

    Returns per-distance LER/CIs and decoder latency; `lambda_fit` is only
    computed when at least two distances are present. Every row is marked
    `measured: True, hardware: False`.
    """
    distances = distances or [3, 5]
    if any(d < 3 or d % 2 == 0 for d in distances):
        raise ValueError("distances must be odd integers >= 3")
    if shots < 1 or rounds < 1:
        raise ValueError("shots and rounds must be >= 1")
    noise = uniform_depolarizing_noise(physical_error)
    rows = []
    for d in sorted(set(distances)):
        circuit, meta = build_surface_code_memory_circuit(d, rounds=rounds, noise=noise)
        row = simulate_memory_circuit(
            circuit,
            shots=shots,
            rounds=rounds,
            num_logicals=1,
            decoder=decoder,
            seed=seed + d,
            code_name=f"surface_d{d}",
            noise_meta=meta["noise"],
        )
        rows.append({
            "distance": d,
            "logical_error": row["ler"],
            "ci_low": row["ci_low"],
            "ci_high": row["ci_high"],
            "decoder_latency_us": row["decoder_latency_us"],
            "decoder": row["decoder"],
            "qubits": row["total_qubits"],
            "measured": True,
            "hardware": False,
        })
    lam = None
    if len(rows) >= 2:
        # Fit log(LER) = a - (t+1)*log(d) style suppression for the common
        # surface-code exponent; report the empirical slope only.
        xs = [math.log(r["distance"]) for r in rows]
        ys = [math.log(max(r["logical_error"], 1e-12)) for r in rows]
        n = len(xs)
        mx, my = sum(xs) / n, sum(ys) / n
        den = sum((x - mx) ** 2 for x in xs)
        if den > 0:
            lam = sum((x - mx) * (y - my) for x, y in zip(xs, ys)) / den
    return {
        "schema_version": 1,
        "kind": "qec_decoder_lab",
        "rows": rows,
        "lambda_fit": round(lam, 6) if lam is not None else None,
        "lambda_interpretation": "empirical log(LER) vs log(d) slope; not a hardware claim",
        "measured": True,
        "hardware": False,
    }


def run_coset_ensemble_benchmark(
    *,
    distance: int = 3,
    rounds: int = 3,
    shots: int = 256,
    physical_error: float = 0.003,
    decoders: list[str] | None = None,
    seed: int = 11,
) -> dict[str, Any]:
    """Coset Ensemble QEC Decoder benchmark & accuracy-vs-latency Pareto frontier (F-06).

    References:
      - Coset Ensemble Decoder for QEC (arXiv:2606.11076)
      - Rethink the Role of Neural Decoders in QEC (ICML 2026)

    Runs multiple classical decoders over the SAME Stim detector-error-model
    shots, combines their logical predictions by inverse-variance-weighted
    coset majority vote, and computes the non-dominated Pareto frontier of
    (logical_error, p99_latency_us) across individual decoders + ensemble.
    """
    import math
    import time

    if distance < 3 or distance % 2 == 0:
        raise ValueError("distance must be an odd integer >= 3")
    if shots < 16 or rounds < 1:
        raise ValueError("shots >= 16 and rounds >= 1 required")

    candidate_decoders = decoders or ["pymatching", "bposd", "bplsd"]
    noise = uniform_depolarizing_noise(physical_error)
    circuit, meta = build_surface_code_memory_circuit(distance, rounds=rounds, noise=noise)

    # Sample ONE shared (detector_events, observable_flips) batch from Stim so
    # every decoder and the coset ensemble vote are evaluated on the exact same
    # shots (true paired per-shot decoding, never separate seeds or averaged LERs).
    dem = circuit.detector_error_model(decompose_errors=True)
    sampler = circuit.compile_detector_sampler(seed=seed)
    dets, obs = sampler.sample(shots=shots, separate_observables=True)
    obs_mat = np.asarray(obs, dtype=np.uint8)
    if obs_mat.ndim == 1:
        obs_mat = obs_mat.reshape(-1, 1)

    # A-12: ensemble weights come from an independent calibration batch, never
    # from the evaluated batch (weights fitted on the test labels leak them).
    calibration_seed = int(seed) + 1
    cal_sampler = circuit.compile_detector_sampler(seed=calibration_seed)
    cal_dets, cal_obs = cal_sampler.sample(shots=shots, separate_observables=True)
    cal_obs = np.asarray(cal_obs, dtype=np.uint8)
    if cal_obs.ndim == 1:
        cal_obs = cal_obs.reshape(-1, 1)

    def _wilson(k: int, n: int) -> tuple[float, float, float]:
        p = k / max(n, 1)
        z = 1.959963984540054
        denom = 1.0 + (z * z) / n
        center = (p + (z * z) / (2.0 * n)) / denom
        half = (z * math.sqrt((p * (1.0 - p) + (z * z) / (4.0 * n)) / n)) / denom
        return p, max(0.0, center - half), min(1.0, center + half)

    def _run_decoder_per_shot(dec_name: str, det_batch: np.ndarray, obs_batch: np.ndarray) -> tuple[str, np.ndarray, np.ndarray]:
        norm = dec_name.strip().lower()
        n_shots = det_batch.shape[0]
        k_obs = obs_batch.shape[1]
        lat_us = np.empty(n_shots, dtype=float)
        preds = np.empty((n_shots, k_obs), dtype=np.uint8)
        if norm in ("pymatching", "mwpm"):
            import pymatching
            matcher = pymatching.Matching.from_detector_error_model(dem)
            for i in range(n_shots):
                t0 = time.perf_counter()
                pred = np.asarray(matcher.decode(det_batch[i])).reshape(-1) & 1
                lat_us[i] = (time.perf_counter() - t0) * 1e6
                preds[i, : min(len(pred), k_obs)] = pred[:k_obs]
            return "pymatching", preds, lat_us
        if norm in ("bposd", "bp_osd", "bplsd", "bp_lsd"):
            from kubona.qec.decoders import dem_to_sparse_matrices
            h_mat, obs_dec, priors = dem_to_sparse_matrices(dem)
            if norm in ("bplsd", "bp_lsd"):
                from ldpc.bplsd_decoder import BpLsdDecoder
                solver = BpLsdDecoder(
                    h_mat, error_channel=list(priors), max_iter=30,
                    bp_method="minimum_sum", lsd_method="lsd_cs", lsd_order=0,
                )
                label = "bplsd"
            else:
                from ldpc.bposd_decoder import BpOsdDecoder
                solver = BpOsdDecoder(
                    h_mat, error_channel=list(priors), max_iter=30,
                    bp_method="minimum_sum", osd_method="osd_cs", osd_order=0,
                )
                label = "bposd"
            for i in range(n_shots):
                t0 = time.perf_counter()
                corr = solver.decode(det_batch[i].astype(np.uint8))
                logical = np.asarray(obs_dec @ np.asarray(corr, dtype=np.uint8)).reshape(-1) & 1
                lat_us[i] = (time.perf_counter() - t0) * 1e6
                preds[i, : min(len(logical), k_obs)] = logical[:k_obs]
            return label, preds, lat_us
        raise ValueError(f"unsupported coset ensemble decoder: {dec_name}")

    rows: list[dict[str, Any]] = []
    member_preds: list[np.ndarray] = []
    member_lats: list[np.ndarray] = []
    member_weights: list[float] = []
    for dec in candidate_decoders:
        try:
            label, preds, lats = _run_decoder_per_shot(dec, dets, obs_mat)
            failures = _shot_failures(preds, obs_mat)
            ler, ci_lo, ci_hi = _wilson(failures, shots)
            p50 = float(np.percentile(lats, 50))
            p99 = float(np.percentile(lats, 99))
            rows.append({
                "decoder": label,
                "logical_error": round(ler, 6),
                "failures": failures,
                "ci_low": round(ci_lo, 6),
                "ci_high": round(ci_hi, 6),
                "p50_latency_us": round(p50, 3),
                "p99_latency_us": round(p99, 3),
                "available": True,
            })
            # Weight from the independent calibration batch only.
            _, cal_preds, _ = _run_decoder_per_shot(dec, cal_dets, cal_obs)
            cal_ler = _shot_failures(cal_preds, cal_obs) / max(shots, 1)
            member_preds.append(preds)
            member_lats.append(lats)
            member_weights.append(1.0 / max(cal_ler, 1.0 / (shots + 1)))
        except Exception as exc:  # noqa: BLE001 - optional decoder backend
            rows.append({
                "decoder": dec,
                "available": False,
                "error": str(exc),
            })

    valid = [r for r in rows if r.get("available")]
    if len(valid) < 2:
        raise RuntimeError(
            f"coset ensemble needs at least 2 available decoders; got {len(valid)} "
            f"({', '.join(str(r.get('decoder')) for r in valid) or 'none'})"
        )

    # Genuine per-shot weighted coset majority vote across the shared Stim batch,
    # with empirical parallel-member wall latency (max member latency per shot).
    # Shapes are (members, shots, logicals): the vote is per logical bit and a
    # shot fails if ANY logical is wrong.
    ens_preds = _weighted_coset_vote(np.stack(member_preds, axis=0), member_weights)
    ens_failures = _shot_failures(ens_preds, obs_mat)
    ens_ler, ens_ci_low, ens_ci_high = _wilson(ens_failures, shots)
    lat_stack = np.vstack(member_lats)
    ens_shot_lats = np.max(lat_stack, axis=0)
    ens_p50 = float(np.percentile(ens_shot_lats, 50))
    ens_p99 = float(np.percentile(ens_shot_lats, 99))
    ensemble_row = {
        "decoder": "coset_ensemble",
        "members": [r["decoder"] for r in valid],
        "logical_error": round(ens_ler, 6),
        "failures": ens_failures,
        "ci_low": round(ens_ci_low, 6),
        "ci_high": round(ens_ci_high, 6),
        "p50_latency_us": round(ens_p50, 3),
        "p99_latency_us": round(ens_p99, 3),
        "shared_batch_seed": seed,
        "test_seed": seed,
        "calibration_seed": calibration_seed,
        "logicals": int(obs_mat.shape[1]),
        "available": True,
    }
    all_valid = [*valid, ensemble_row]

    # Compute accuracy-vs-p99-latency Pareto frontier (minimize both LER and p99 latency).
    pareto: list[dict[str, Any]] = []
    for cand in all_valid:
        dominated = any(
            other is not cand
            and other["logical_error"] <= cand["logical_error"]
            and other["p99_latency_us"] <= cand["p99_latency_us"]
            and (
                other["logical_error"] < cand["logical_error"]
                or other["p99_latency_us"] < cand["p99_latency_us"]
            )
            for other in all_valid
        )
        if not dominated:
            pareto.append({
                "decoder": cand["decoder"],
                "logical_error": cand["logical_error"],
                "p99_latency_us": cand["p99_latency_us"],
            })

    return {
        "schema_version": 1,
        "kind": "qec_coset_ensemble_lab",
        "distance": distance,
        "rounds": rounds,
        "shots": shots,
        "physical_error": physical_error,
        "decoders": rows,
        "ensemble": ensemble_row,
        "pareto_frontier": sorted(pareto, key=lambda x: x["p99_latency_us"]),
        "measured": True,
        "hardware": False,
    }
