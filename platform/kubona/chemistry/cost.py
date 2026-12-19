"""Classical cost and first-pass QPU break-even comparison.

All prices are explicit caller inputs (default 0.0 for local compute). These
are deterministic cost-model estimates, never measured cloud bills or quantum
advantage claims.
"""

from __future__ import annotations

import math
from typing import Any


def _finite_nonneg(value: Any, name: str) -> float:
    try:
        out = float(value)
    except (TypeError, ValueError) as exc:
        raise ValueError(f"{name} must be a finite non-negative number") from exc
    if not math.isfinite(out) or out < 0:
        raise ValueError(f"{name} must be a finite non-negative number")
    return out


def estimate_classical_cost(
    *,
    cpu_seconds: float,
    wall_seconds: float | None = None,
    cpu_usd_per_hour: float = 0.0,
    wall_usd_per_hour: float | None = None,
) -> dict[str, Any]:
    """Cost estimate for a local classical run from measured CPU/wall seconds."""
    cpu_s = _finite_nonneg(cpu_seconds, "cpu_seconds")
    wall_s = _finite_nonneg(wall_seconds if wall_seconds is not None else cpu_s, "wall_seconds")
    cpu_price = _finite_nonneg(cpu_usd_per_hour, "cpu_usd_per_hour")
    wall_price = _finite_nonneg(
        wall_usd_per_hour if wall_usd_per_hour is not None else cpu_price,
        "wall_usd_per_hour",
    )
    cpu_usd = cpu_s / 3600.0 * cpu_price
    wall_usd = wall_s / 3600.0 * wall_price
    # Conservative estimate: the larger of CPU-billed and wall-billed cost.
    estimate = max(cpu_usd, wall_usd)
    return {
        "model": "classical_cpu_wall_cost_v1_estimate",
        "estimate_only": True,
        "cpu_seconds": cpu_s,
        "wall_seconds": wall_s,
        "cpu_usd_per_hour": cpu_price,
        "wall_usd_per_hour": wall_price,
        "cpu_cost_usd": cpu_usd,
        "wall_cost_usd": wall_usd,
        "estimated_usd": estimate,
    }


def estimate_qpu_cost(
    *,
    shots: int,
    seconds_per_shot: float,
    usd_per_second: float,
    overhead_seconds: float = 0.0,
) -> dict[str, Any]:
    """Simple explicit QPU cost estimate from shots, per-shot time, and price."""
    if isinstance(shots, bool) or int(shots) != shots or int(shots) < 1:
        raise ValueError("shots must be a positive integer")
    shots_i = int(shots)
    sec_per = _finite_nonneg(seconds_per_shot, "seconds_per_shot")
    price = _finite_nonneg(usd_per_second, "usd_per_second")
    overhead = _finite_nonneg(overhead_seconds, "overhead_seconds")
    total_seconds = shots_i * sec_per + overhead
    return {
        "model": "simple_qpu_shot_cost_v1_estimate",
        "estimate_only": True,
        "shots": shots_i,
        "seconds_per_shot": sec_per,
        "overhead_seconds": overhead,
        "total_seconds_estimate": total_seconds,
        "usd_per_second": price,
        "estimated_usd": total_seconds * price,
        "assumptions": [
            "seconds_per_shot is a caller-supplied effective per-shot runtime including reset/readout",
            "usd_per_second is a caller-supplied price; no live quote or QPU spend is implied",
        ],
    }


def compare_classical_to_qpu(
    *,
    classical_cpu_seconds: float,
    classical_wall_seconds: float | None = None,
    qpu_shots: int,
    qpu_seconds_per_shot: float,
    cpu_usd_per_hour: float = 0.0,
    qpu_usd_per_second: float = 0.0,
    qpu_overhead_seconds: float = 0.0,
) -> dict[str, Any]:
    """First-pass break-even comparison from explicit cost fixtures."""
    classical = estimate_classical_cost(
        cpu_seconds=classical_cpu_seconds,
        wall_seconds=classical_wall_seconds,
        cpu_usd_per_hour=cpu_usd_per_hour,
    )
    qpu = estimate_qpu_cost(
        shots=qpu_shots,
        seconds_per_shot=qpu_seconds_per_shot,
        usd_per_second=qpu_usd_per_second,
        overhead_seconds=qpu_overhead_seconds,
    )
    c_cost = classical["estimated_usd"]
    q_cost = qpu["estimated_usd"]
    qpu_seconds = qpu["total_seconds_estimate"]
    if q_cost == 0.0 and c_cost == 0.0:
        cheaper = "both_zero_priced"
        break_even_price = None
    elif q_cost < c_cost:
        cheaper = "qpu_lower_cost_estimate"
        break_even_price = None
    elif q_cost > c_cost:
        cheaper = "classical_lower_cost_estimate"
        break_even_price = None
    else:
        cheaper = "tie"
        break_even_price = None
    if qpu_seconds > 0 and c_cost > 0:
        break_even_price = c_cost / qpu_seconds
    elif qpu_seconds == 0 and c_cost > 0:
        break_even_price = None
    return {
        "model": "chemistry_break_even_v1_estimate",
        "estimate_only": True,
        "classical": classical,
        "qpu": qpu,
        "cheaper_estimate": cheaper,
        "break_even_qpu_usd_per_second": break_even_price,
        "verdict": (
            "classical_sufficient"
            if cheaper in ("classical_lower_cost_estimate", "both_zero_priced")
            else "quantum_benchmark_only"
        ),
        "limitations": (
            "First-pass deterministic cost-model comparison only. It is not a resource estimate for a "
            "specific fault-tolerant algorithm and implies no quantum advantage."
        ),
    }



def break_even_gate_v2(
    *,
    classical_cpu_seconds: float,
    qpu_shots: int,
    qpu_seconds_per_shot: float,
    classical_wall_seconds: float | None = None,
    cpu_usd_per_hour: float = 0.0,
    qpu_usd_per_second: float = 0.0,
    qpu_overhead_seconds: float = 0.0,
    classical_accuracy_reached: bool = True,
    quantum_claimable: bool = False,
    resource_estimate_valid: bool = True,
    blocked_reason: str = "",
) -> dict[str, Any]:
    """C3.6 break-even gate v2: cost curve + classification.

    Closed verdict vocabulary: ``classical_sufficient`` |
    ``quantum_benchmark_only`` | ``quantum_plausible`` | ``blocked``.
    A quantum claim is never promoted to ``quantum_plausible`` unless the
    caller's measured evidence says ``quantum_claimable`` and the classical
    challenger reached the target accuracy.
    """
    base = compare_classical_to_qpu(
        classical_cpu_seconds=classical_cpu_seconds,
        classical_wall_seconds=classical_wall_seconds,
        qpu_shots=qpu_shots,
        qpu_seconds_per_shot=qpu_seconds_per_shot,
        cpu_usd_per_hour=cpu_usd_per_hour,
        qpu_usd_per_second=qpu_usd_per_second,
        qpu_overhead_seconds=qpu_overhead_seconds,
    )
    c_cost = base["classical"]["estimated_usd"]
    q_cost = base["qpu"]["estimated_usd"]
    assumptions = [
        "Costs are deterministic caller-price estimates, not live cloud bills or QPU spends.",
        "classical_accuracy_reached and quantum_claimable are caller-supplied evidence flags; the gate does not invent them.",
        "break_even_qpu_usd_per_second = classical_estimate_usd / qpu_total_seconds_estimate when positive.",
    ]
    if not resource_estimate_valid:
        verdict = "blocked"
        rationale = "Resource/cost estimate inputs are marked invalid; refusing to classify."
    elif blocked_reason.strip():
        verdict = "blocked"
        rationale = f"Caller recorded blocker: {blocked_reason.strip()}"
    elif not classical_accuracy_reached:
        verdict = "blocked"
        rationale = "Classical challenger has not reached the target accuracy; break-even comparison is not actionable."
    elif not quantum_claimable:
        verdict = "quantum_benchmark_only"
        rationale = "Quantum result is not claimable; cost comparison is benchmark-only."
    elif q_cost < c_cost:
        verdict = "quantum_plausible"
        rationale = "Quantum claim is claimable and its explicit cost estimate is below the classical estimate; requires independent verification."
    else:
        verdict = "classical_sufficient"
        rationale = "Classical challenger reached target accuracy at equal or lower estimated cost."
    return {
        **base,
        "gate_version": "chemistry_break_even_gate_v2",
        "estimate_only": True,
        "verdict": verdict,
        "classical_cost_usd_estimate": c_cost,
        "quantum_cost_usd_estimate": q_cost,
        "qpu_total_seconds_estimate": base["qpu"]["total_seconds_estimate"],
        "break_even_qpu_usd_per_second": base["break_even_qpu_usd_per_second"],
        "classical_accuracy_reached": bool(classical_accuracy_reached),
        "quantum_claimable": bool(quantum_claimable),
        "resource_estimate_valid": bool(resource_estimate_valid),
        "blocked_reason": str(blocked_reason or ""),
        "rationale": rationale,
        "assumptions": assumptions,
        "limitations": "Deterministic break-even gate v2; no measured runtime or hardware claim is manufactured.",
    }

__all__ = ["break_even_gate_v2", "estimate_classical_cost", "estimate_qpu_cost", "compare_classical_to_qpu"]
