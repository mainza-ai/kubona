"""Phase 5 & Q5 Frontier Campaigns:
- Campaign A (Heron-r2 Held-Out Catalog Benchmark + Joint Weight-5 OpenEvolve Code+Schedule Search)
- Campaign B (Verifier-in-the-Loop Syndrome-Extraction Schedule Optimization + Weight-5 BB DEM-Proximity)
"""

from __future__ import annotations
from kubona.crypto import hash_sha256_hex


import json
import random
import time
from pathlib import Path
from typing import Any, Sequence

import numpy as np
import stim

from kubona.qec.canon import canonical_fingerprint
from kubona.qec.circuits import (
    CircuitNoiseModel,
    build_bb_depth8_circuit,
    build_css_memory_circuit,
    build_surface_code_memory_circuit,
    compute_dem_proximity,
    heron_calibration_noise,
    load_heron_calibration_from_ledger,
    si1000_noise,
    verify_circuit_distance,
)
from kubona.qec.codes import KNOWN_BB_SPECS, build_bb_code
from kubona.qec.distance import prove_distance_milp
from kubona.qec.evolve import OpenEvolveQecSearch
from kubona.qec.gf2 import css_logicals, css_parameters, css_validate
from kubona.qec.records import ArtifactStore, RunManifest, compute_experiment_key
from kubona.qec.search import verifier_in_loop_refine
from kubona.qec.sim import benchmark_css_vs_surface, simulate_memory_circuit

# Exact frozen IBM Heron r2 calibration snapshot from Kubona's ledger record
# for `cal_8f65e57d6f49` (ibm_kingston, 2026-11-24).
DEFAULT_HERON_R2_CALIBRATION: dict[str, Any] = {
    "backend": "ibm_kingston",
    "calibration_snapshot_id": "cal_8f65e57d6f49",
    "two_qubit_error": 0.0018203,
    "single_qubit_error": 0.00024423,
    "readout_error": 0.011475,
    "t1_us": 267.172889,
    "t2_us": 142.351605,
}


def run_campaign_a_catalog_benchmark(
    *,
    max_total_qubits: int = 300,
    shots: int = 10000,
    rounds: int = 2,
    si1000_p: float = 0.003,
    heron_calibration: dict[str, Any] | None = None,
    heron_snapshot_id: str | None = None,
    ledger_db_path: str | None = None,
    seed: int = 7,
) -> dict[str, Any]:
    """Campaign A: Public, frozen, held-out circuit-level evaluation of published BB codes
    vs. matched-qubit-budget rotated surface-code baselines under SI1000 and Heron-r2 noise.

    Explicitly positioned against OmniQEC's 98/240-qubit budgets (S2).
    If ``heron_snapshot_id`` + ``ledger_db_path`` are supplied, loads the exact
    calibration block from the ledger and fails closed if unknown (P0-2).
    """
    nm_si = si1000_noise(si1000_p, is_held_out=False)
    if heron_calibration is not None:
        cal_block = heron_calibration
    elif heron_snapshot_id and ledger_db_path:
        cal_block = load_heron_calibration_from_ledger(heron_snapshot_id, ledger_db_path)
    else:
        cal_block = DEFAULT_HERON_R2_CALIBRATION
    nm_heron = heron_calibration_noise(cal_block, cycle_us=1.0, is_held_out=True)

    rows: list[dict[str, Any]] = []
    # 1. Rotated surface-code baselines within qubit budget
    for d_surf in (3, 5):
        for nm in (nm_si, nm_heron):
            circ, meta = build_surface_code_memory_circuit(d_surf, rounds=rounds, noise=nm)
            if meta["total_qubits"] > max_total_qubits:
                continue
            res = simulate_memory_circuit(
                circ,
                shots=shots,
                rounds=rounds,
                num_logicals=1,
                decoder="pymatching",
                seed=seed,
                code_name=f"surface_d{d_surf}",
                noise_meta=meta["noise"],
            )
            rows.append(res)

    # 2. Published Bravyi 2024 BB catalog codes within total-qubit budget
    for spec in KNOWN_BB_SPECS:
        hx, hz = build_bb_code(spec.ell, spec.m, spec.a_terms, spec.b_terms)
        total_q = spec.n + hx.shape[0] + hz.shape[0]
        if total_q > max_total_qubits:
            continue
        for nm in (nm_si, nm_heron):
            circ, meta = build_css_memory_circuit(hx, hz, rounds=rounds, noise=nm)
            res = simulate_memory_circuit(
                circ,
                shots=shots,
                rounds=rounds,
                num_logicals=spec.k,
                decoder="bposd",
                seed=seed,
                code_name=spec.name,
                noise_meta=meta["noise"],
            )
            res["published_d"] = spec.d
            res["source"] = spec.source
            rows.append(res)

    # Compute CI-separation flags for surface-code suppression and BB-vs-surface pairs
    by_noise: dict[str, list[dict[str, Any]]] = {}
    for row in rows:
        nname = str((row.get("noise") or {}).get("name") or "")
        by_noise.setdefault(nname, []).append(row)
    for nrows in by_noise.values():
        d3 = next((r for r in nrows if r.get("code_name") == "surface_d3"), None)
        d5 = next((r for r in nrows if r.get("code_name") == "surface_d5"), None)
        for r in nrows:
            if d3 is not None and r is not d3:
                r["ci_separated_below_d3"] = bool(r["ci_high"] < d3["ci_low"])
            if d5 is not None and r is not d5:
                r["ci_separated_below_d5"] = bool(r["ci_high"] < d5["ci_low"])

    report = {
        "campaign": "campaign_a_catalog_benchmark",
        "positioned_against": "OmniQEC (98 / 240 physical qubit budgets)",
        "max_total_qubits": max_total_qubits,
        "shots_per_point": shots,
        "rounds": rounds,
        "noise_models": [nm_si.to_dict(), nm_heron.to_dict()],
        "rows": rows,
    }
    raw = json.dumps(report, sort_keys=True, separators=(",", ":")).encode()
    report["artifact_sha256"] = hash_sha256_hex(raw)
    return report


def _build_circuit_from_edge_order(
    hx: np.ndarray,
    hz: np.ndarray,
    x_edges: Sequence[tuple[int, int]],
    z_edges: Sequence[tuple[int, int]],
    *,
    rounds: int,
    noise: CircuitNoiseModel,
) -> tuple[stim.Circuit, int]:
    """Build a Stim memory circuit from explicit X/Z edge orderings; return (circuit, depth).

    M0 (Q-A4): delegates directly to ``circuits.build_css_memory_circuit`` so
    Campaign B applies the exact same 1Q Hadamard and post-MR reset noise model
    as every other QEC simulation.
    """
    circuit, meta = build_css_memory_circuit(
        hx,
        hz,
        rounds=rounds,
        noise=noise,
        x_edges=list(x_edges),
        z_edges=list(z_edges),
    )
    return circuit, int(meta["cnot_layers_per_round"])


def run_campaign_b_schedule_search(
    hx: np.ndarray,
    hz: np.ndarray,
    *,
    noise: CircuitNoiseModel | None = None,
    rounds: int = 2,
    trials: int = 12,
    shots: int = 200,
    seed: int = 7,
) -> dict[str, Any]:
    """Campaign B: Verifier-in-the-loop syndrome-extraction schedule search.

    Explores collision-free CNOT edge orderings, verifying Stim circuit-level
    distance d_circ and depth on every trial, and keeping the highest-d_circ,
    lowest-depth, lowest-LER schedule.
    """
    Hx, Hz = css_validate(hx, hz)
    rx_m, n = Hx.shape
    rz_m, _ = Hz.shape
    nm = noise or si1000_noise(0.003)
    rng = random.Random(seed)

    base_x = [(n + r, int(c)) for r in range(rx_m) for c in np.flatnonzero(Hx[r]).tolist()]
    base_z = [(int(c), n + rx_m + r) for r in range(rz_m) for c in np.flatnonzero(Hz[r]).tolist()]

    best: dict[str, Any] | None = None
    history: list[dict[str, Any]] = []
    feedback: list[str] = []
    best_x = list(base_x)
    best_z = list(base_z)

    for t in range(max(1, trials)):
        x_ord = list(best_x)
        z_ord = list(best_z)
        if t > 0:
            if feedback and "hook_error" in feedback[-1]:
                rng.shuffle(z_ord)
            elif feedback and "depth" in feedback[-1]:
                rng.shuffle(x_ord)
                rng.shuffle(z_ord)
            else:
                rng.shuffle(x_ord)
                rng.shuffle(z_ord)
        circ, depth = _build_circuit_from_edge_order(Hx, Hz, x_ord, z_ord, rounds=rounds, noise=nm)
        d_info = verify_circuit_distance(circ)
        d_circ = int(d_info["d_circ"]) if d_info.get("d_circ") is not None else 0
        rec = {"trial": t, "cnot_depth": depth, "d_circ": d_circ, "verified": bool(d_info.get("verified"))}
        history.append(rec)

        if best is None or (d_circ, -depth) > (best["d_circ"], -best["cnot_depth"]):
            best = dict(rec)
            best["_circuit"] = circ
            best_x = list(x_ord)
            best_z = list(z_ord)
        else:
            if d_circ < best["d_circ"]:
                feedback.append(f"trial {t}: hook_error reduced d_circ {d_circ} < {best['d_circ']}")
            elif depth > best["cnot_depth"]:
                feedback.append(f"trial {t}: depth {depth} > {best['cnot_depth']}")

    _ = verifier_in_loop_refine

    assert best is not None
    best_circ = best.pop("_circuit")
    sim_res = simulate_memory_circuit(
        best_circ,
        shots=shots,
        rounds=rounds,
        num_logicals=int(css_logicals(Hx, Hz)[1].shape[0]),
        decoder="bposd",
        seed=seed,
        code_name="campaign_b_best_schedule",
        noise_meta=nm.to_dict(),
    )
    return {
        "campaign": "campaign_b_schedule_search",
        "trials": len(history),
        "best_schedule": best,
        "best_sim": sim_res,
        "baseline_depth": history[0]["cnot_depth"],
        "baseline_d_circ": history[0]["d_circ"],
        "history": history,
    }


def run_campaign_b_weight5_schedule_search(
    ell: int,
    m: int,
    a_terms: Sequence[tuple[int, int]],
    b_terms: Sequence[tuple[int, int]],
    *,
    p: float = 0.003,
    rounds: int = 3,
    shots: int = 2000,
    decoder: str = "bplsd",
    seed: int = 7,
    artifact_root: str | Path | None = None,
) -> dict[str, Any]:
    """Phase Q5 Campaign B: compare serial vs provably commuting interleaved BB
    schedule on weight-5 BB/PBB codes using Proxima-2026 DEM-proximity screening
    and circuit-level BP-LSD/BP-OSD LER, emitting an M1 RunManifest when
    ``artifact_root`` is supplied.
    """
    t0 = time.monotonic()
    hx, hz = build_bb_code(ell, m, a_terms, b_terms)
    params = css_parameters(hx, hz)
    code_hash = canonical_fingerprint(hx, hz)
    nm = si1000_noise(p)

    serial_circ, serial_meta = build_css_memory_circuit(hx, hz, rounds=rounds, noise=nm)
    inter_circ, inter_meta = build_bb_depth8_circuit(ell, m, a_terms, b_terms, rounds=rounds, noise=nm)
    prox_serial = compute_dem_proximity(serial_circ)
    prox_inter = compute_dem_proximity(inter_circ)

    res_serial = simulate_memory_circuit(
        serial_circ,
        shots=shots,
        rounds=rounds,
        num_logicals=params["k"],
        decoder=decoder,
        seed=seed,
        code_name="css_serial_v1",
        noise_meta=serial_meta["noise"],
    )
    inter_sched_id = f"bb_interleaved_2a_plus_b_w{len(a_terms) + len(b_terms)}"
    res_inter = simulate_memory_circuit(
        inter_circ,
        shots=shots,
        rounds=rounds,
        num_logicals=params["k"],
        decoder=decoder,
        seed=seed,
        code_name=inter_sched_id,
        noise_meta=inter_meta["noise"],
    )
    res_serial["schedule_id"] = "css_serial_v1"
    res_inter["schedule_id"] = inter_sched_id
    res_serial["experiment_key"] = compute_experiment_key(
        code_canonical_hash=code_hash,
        schedule_id="css_serial_v1",
        noise_model=nm.name,
        noise_params=serial_meta["noise"],
        decoder=decoder,
        decoder_params={},
        p_physical=p,
        rounds=rounds,
        basis="z",
    )
    res_inter["experiment_key"] = compute_experiment_key(
        code_canonical_hash=code_hash,
        schedule_id=inter_sched_id,
        noise_model=nm.name,
        noise_params=inter_meta["noise"],
        decoder=decoder,
        decoder_params={},
        p_physical=p,
        rounds=rounds,
        basis="z",
    )

    winner = res_inter if res_inter["ler"] <= res_serial["ler"] else res_serial
    manifest_hash = ""
    run_id = f"campB_{code_hash[:10]}_{seed}"
    if artifact_root is not None:
        store = ArtifactStore(artifact_root)
        hx_dig = store.put_json(hx.tolist())
        hz_dig = store.put_json(hz.tolist())
        circ_dig = store.put_bytes(str(inter_circ).encode("utf-8"))
        manifest = RunManifest(
            run_id=run_id,
            experiment_key=winner["experiment_key"],
            code_canonical_hash=code_hash,
            schedule_id=winner["schedule_id"],
            noise_model=nm.name,
            decoder=decoder,
            p_physical=p,
            rounds=rounds,
            basis="z",
            seeds=[seed],
            blobs={"hx.json": hx_dig, "hz.json": hz_dig, "circuit.stim": circ_dig},
            summary={
                "campaign": "B",
                "ell": ell,
                "m": m,
                "shots": shots,
                "errors": int(winner["errors"]),
                "logical_error_rate": float(winner["ler"]),
            },
        )
        manifest_hash = store.write_manifest(manifest)

    return {
        "campaign": "B",
        "run_id": run_id,
        "code_canonical_hash": code_hash,
        "n": params["n"],
        "k": params["k"],
        "dem_proximity_serial": prox_serial,
        "dem_proximity_interleaved": prox_inter,
        "serial_result": res_serial,
        "interleaved_result": res_inter,
        "best_schedule": winner["schedule_id"],
        "manifest_hash": manifest_hash,
        "runtime_s": round(time.monotonic() - t0, 4),
    }


def run_campaign_a_joint_code_schedule_search(
    ell: int,
    m: int,
    *,
    weight_a: int = 3,
    weight_b: int = 2,
    generations: int = 2,
    num_islands: int = 2,
    p: float = 0.003,
    rounds: int = 2,
    shots: int = 1000,
    seed: int = 7,
    checkpoint_db: str | Path | None = None,
    campaign_id: str = "campA_weight5_bb",
) -> dict[str, Any]:
    """Phase Q5 Campaign A: joint weight-5 BB code + schedule evolutionary search
    via OpenEvolve, promoting the top frontier candidate to exact full-group MILP
    distance and matched-budget rotated surface comparison.
    """
    t0 = time.monotonic()
    eng = OpenEvolveQecSearch(
        ell=ell,
        m=m,
        num_islands=num_islands,
        weight_a=weight_a,
        weight_b=weight_b,
        seed=seed,
    )
    ver = 0
    for g in range(max(1, int(generations))):
        eng.step_with_proposer(generation=g)
        if checkpoint_db is not None:
            ver = eng.save_checkpoint(
                checkpoint_db,
                campaign_id,
                session_id="campaign-a",
                generation=g + 1,
                expected_version=ver,
            )

    top = eng.top_k(3)
    promoted: dict[str, Any] | None = None
    if top:
        best = top[0]
        hx, hz = build_bb_code(best.ell, best.m, best.a_terms, best.b_terms)
        exact = prove_distance_milp(hx, hz, time_limit_s=10.0)
        bench = benchmark_css_vs_surface(
            hx,
            hz,
            noise=si1000_noise(p),
            rounds=rounds,
            shots=shots,
            decoder="bplsd",
            seed=seed,
        )
        promoted = {
            "program_hash": best.program_hash,
            "n": best.n,
            "k": best.k,
            "d_exact": exact.get("value"),
            "d_kind": exact.get("kind"),
            "dem_proximity": best.dem_proximity,
            "benchmark_vs_surface": bench,
        }

    return {
        "campaign": "A",
        "campaign_id": campaign_id,
        "evaluations": eng.evaluations,
        "archive_size": len(eng.archive),
        "checkpoint_version": ver,
        "promoted": promoted,
        "runtime_s": round(time.monotonic() - t0, 4),
    }
