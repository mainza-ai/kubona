"""Track B Phase Q2 acceptance tests:
- Sparse CSC DEM matrix conversion & BP-LSD decoding
- Native sinter.Decoder plugins (SinterBpOsdDecoder & SinterBpLsdDecoder) running
  multi-worker sinter.collect with CSV resume on [[72,12,6]] BB code
- Structured depth-8 BB circuit, X-basis memory, held-out biased noise, DEM-proximity
- Equal-qubit-budget surface matching & 99% Wilson CI
"""

from __future__ import annotations

import numpy as np
import pytest
from scipy.sparse import issparse

from kubona.qec.batch import LocalSinterBackend, build_css_sinter_tasks
from kubona.qec.circuits import (
    biased_noise,
    build_bb_depth8_circuit,
    build_css_memory_circuit,
    compute_dem_proximity,
    si1000_noise,
)
from kubona.qec.codes import build_bb_code
from kubona.qec.decoders import decode_bplsd, dem_to_sparse_matrices
from kubona.qec.sim import (
    benchmark_css_vs_surface,
    matched_surface_distance_for_budget,
    simulate_memory_circuit,
    wilson_ci,
)


def test_q2_sparse_dem_bplsd_and_sinter_qldpc_csv_resume(tmp_path):
    hx, hz = build_bb_code(6, 6, ((3, 0), (0, 1), (0, 2)), ((0, 3), (1, 0), (2, 0)))
    nm = si1000_noise(0.005)
    circ, meta = build_css_memory_circuit(hx, hz, rounds=2, noise=nm, basis="z")
    dem = circ.detector_error_model(decompose_errors=False)

    H_sp, obs_sp, priors = dem_to_sparse_matrices(dem)
    assert issparse(H_sp) and issparse(obs_sp)
    assert H_sp.shape[1] == len(priors) > 0

    # Direct BP-LSD decode
    sim = simulate_memory_circuit(circ, shots=40, rounds=2, num_logicals=meta["k"], decoder="bplsd", seed=7, noise_meta=meta["noise"])
    assert sim["decoder"] == "bplsd"
    assert sim["seed"] == 7
    assert "ci99_low" in sim and "dem_proximity" in sim

    # Native sinter multi-worker collection with bposd + bplsd on a BB code + CSV resume
    tasks = build_css_sinter_tasks([("bb_72_12_6", hx, hz)], [0.005], rounds=2)
    csv_path = tmp_path / "sinter_bb.csv"
    backend = LocalSinterBackend(num_workers=2, max_iter=16, osd_order=2, lsd_order=2)
    rows = backend.run(tasks, decoders=("bposd", "bplsd"), max_shots=64, max_errors=20, save_resume_filepath=csv_path)
    assert len(rows) == 2
    assert {r["decoder"] for r in rows} == {"bposd", "bplsd"}
    assert csv_path.is_file()


def test_q2_bb_depth8_x_basis_biased_noise_dem_proximity_and_equal_budget():
    nm = biased_noise(0.003, eta=10.0)
    assert nm.is_held_out is True

    c_d8, meta_d8 = build_bb_depth8_circuit(
        6, 6, ((3, 0), (0, 1), (0, 2)), ((0, 3), (1, 0), (2, 0)), rounds=2, noise=nm, basis="x"
    )
    assert meta_d8["basis"] == "x"
    assert meta_d8["cnot_layers_per_round"] == 9  # 2|A|+|B| commuting interleaved (< 12 serial)
    assert meta_d8["schedule_id"] == "bb_interleaved_depth11"

    prox = compute_dem_proximity(c_d8)
    assert prox["total_dem_mechanisms"] > 0
    assert prox["d_circ_upper"] is not None and prox["d_circ_upper"] >= 1
    assert prox["min_seed_proximity"] == prox["d_circ_upper"] - 1

    # Equal-qubit-budget surface distance selector: 288q gross code -> d=11 (241q), 144q -> d=7 (97q)
    assert matched_surface_distance_for_budget(288) == 11
    assert matched_surface_distance_for_budget(144) == 7
    assert matched_surface_distance_for_budget(20) == 3

    # 99% Wilson CI is strictly wider than 95% Wilson CI
    lo95, hi95 = wilson_ci(10, 1000, confidence=0.95)
    lo99, hi99 = wilson_ci(10, 1000, confidence=0.99)
    assert lo99 < lo95 and hi99 > hi95

    # benchmark_css_vs_surface auto-selects equal-budget surface distance when omitted
    H_steane = np.array([[1, 0, 1, 0, 1, 0, 1], [0, 1, 1, 0, 0, 1, 1], [0, 0, 0, 1, 1, 1, 1]], dtype=np.uint8)
    bench = benchmark_css_vs_surface(H_steane, H_steane, noise=si1000_noise(0.005), shots=50, rounds=2, seed=7)
    assert bench["matched_surface_distance"] == 3
    assert "non_overlapping_win_99" in bench
