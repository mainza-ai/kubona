"""QEC decoder lab: measured logical error, latency, and distance scaling.

Wraps the existing Kubona QEC simulator (Stim + PyMatching/BP-OSD) so decoder
claims are measured, not asserted. The lab never claims a hardware result.
"""

from __future__ import annotations

import math
from typing import Any

from kubona.qec.circuits import build_surface_code_memory_circuit, uniform_depolarizing_noise
from kubona.qec.sim import simulate_memory_circuit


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
    import numpy as np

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
    obs_vec = np.asarray(obs[:, 0], dtype=np.uint8)

    def _wilson(k: int, n: int) -> tuple[float, float, float]:
        p = k / max(n, 1)
        z = 1.959963984540054
        denom = 1.0 + (z * z) / n
        center = (p + (z * z) / (2.0 * n)) / denom
        half = (z * math.sqrt((p * (1.0 - p) + (z * z) / (4.0 * n)) / n)) / denom
        return p, max(0.0, center - half), min(1.0, center + half)

    def _run_decoder_per_shot(dec_name: str) -> tuple[str, np.ndarray, np.ndarray]:
        norm = dec_name.strip().lower()
        lat_us = np.empty(shots, dtype=float)
        preds = np.empty(shots, dtype=np.uint8)
        if norm in ("pymatching", "mwpm"):
            import pymatching
            matcher = pymatching.Matching.from_detector_error_model(dem)
            for i in range(shots):
                t0 = time.perf_counter()
                pred = matcher.decode(dets[i])
                lat_us[i] = (time.perf_counter() - t0) * 1e6
                preds[i] = int(np.asarray(pred).reshape(-1)[0]) & 1
            return "pymatching", preds, lat_us
        if norm in ("bposd", "bp_osd", "bplsd", "bp_lsd"):
            from kubona.qec.decoders import build_dem_matrices
            h_mat, obs_mat, priors = build_dem_matrices(dem)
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
            for i in range(shots):
                t0 = time.perf_counter()
                corr = solver.decode(dets[i].astype(np.uint8))
                lat_us[i] = (time.perf_counter() - t0) * 1e6
                logical = int((obs_mat @ np.asarray(corr, dtype=np.uint8)).reshape(-1)[0]) & 1
                preds[i] = logical
            return label, preds, lat_us
        raise ValueError(f"unsupported coset ensemble decoder: {dec_name}")

    rows: list[dict[str, Any]] = []
    member_preds: list[np.ndarray] = []
    member_lats: list[np.ndarray] = []
    member_weights: list[float] = []
    for dec in candidate_decoders:
        try:
            label, preds, lats = _run_decoder_per_shot(dec)
            failures = int(np.sum(preds != obs_vec))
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
            member_preds.append(preds)
            member_lats.append(lats)
            member_weights.append(1.0 / max(ler, 1.0 / (shots + 1)))
        except Exception as exc:  # noqa: BLE001 - optional decoder backend
            rows.append({
                "decoder": dec,
                "available": False,
                "error": str(exc),
            })

    valid = [r for r in rows if r.get("available")]
    if not valid:
        raise RuntimeError("No QEC decoders succeeded for coset ensemble benchmark")

    # Genuine per-shot weighted coset majority vote across the shared Stim batch,
    # with empirical parallel-member wall latency (max member latency per shot).
    pred_stack = np.vstack(member_preds).astype(float)  # (M, shots)
    w_arr = np.asarray(member_weights, dtype=float).reshape(-1, 1)
    vote_score = np.sum(w_arr * pred_stack, axis=0) / float(np.sum(w_arr))
    ens_preds = (vote_score >= 0.5).astype(np.uint8)
    ens_failures = int(np.sum(ens_preds != obs_vec))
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
