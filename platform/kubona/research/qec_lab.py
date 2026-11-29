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
