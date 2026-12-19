"""C4.3/C4.4 anchored MLIP screening + deterministic active-learning tests."""

from __future__ import annotations

import math

import pytest

from kubona.chemistry import (
    fit_and_predict_chem_mlip,
    predict_with_optional_external_worker,
    run_active_learning_loop,
    validate_graph,
)


def _h2_graph(r: float, idx: int = 0) -> dict:
    return validate_graph({
        "id": f"h2-{r:.3f}",
        "coords": [[0.0, 0.0, 0.0], [0.0, 0.0, r]],
        "charges": [1, 1],
    })


def _h2_reference(graph: dict) -> float:
    pytest.importorskip("pyscf")
    from pyscf import gto, scf
    (x0, y0, z0), (x1, y1, z1) = graph["coords"]
    atom = f"H {x0} {y0} {z0}; H {x1} {y1} {z1}"
    mol = gto.M(atom=atom, basis="sto-3g", verbose=0)
    return float(scf.RHF(mol).run().e_tot)


def test_mlip_screening_is_advisory_until_anchored_and_validates():
    graphs = [_h2_graph(0.6), _h2_graph(0.8), _h2_graph(1.0), _h2_graph(1.2)]
    energies = [-0.98, -1.10, -1.12, -1.07]
    res = fit_and_predict_chem_mlip(graphs, energies, [_h2_graph(0.9), _h2_graph(1.4)], hidden=8, seed=7)
    assert res["ok"] is True, res
    assert res["model"] == "random_feature_graph_mlip_v1"
    assert res["advisory_only"] is True and res["anchored"] is False
    assert res["claimable"] is False and res["measured"] is False
    assert len(res["predictions"]) == 2
    assert all(p["advisory"] and not p["anchored"] for p in res["predictions"])
    assert len(res["model_hash"]) == 64
    # Deterministic.
    res2 = fit_and_predict_chem_mlip(graphs, energies, [_h2_graph(0.9), _h2_graph(1.4)], hidden=8, seed=7)
    assert res2["model_hash"] == res["model_hash"]
    assert res2["predictions"] == res["predictions"]
    # Validation refusals.
    bad = fit_and_predict_chem_mlip([{"coords": [[0, 0, 0]], "charges": [0]}], [0.0], [])
    assert bad["ok"] is False
    bad_energy = fit_and_predict_chem_mlip(graphs, [-0.98, float("nan"), -1.1, -1.0], [])
    assert bad_energy["ok"] is False


def test_external_mlip_worker_absent_fails_closed(monkeypatch):
    monkeypatch.delenv("KUBONA_CHEMISTRY_MLIP_WORKER_CMD", raising=False)
    out = predict_with_optional_external_worker({"schema": "kubona.chemistry.mlip_worker/v1", "graphs": []})
    assert out["ok"] is False and out["error_code"] == "worker_unavailable"
    monkeypatch.setenv("KUBONA_CHEMISTRY_MLIP_WORKER_CMD", "/nonexistent/mlip-worker")
    out = predict_with_optional_external_worker({"schema": "kubona.chemistry.mlip_worker/v1", "graphs": []})
    assert out["ok"] is False and out["error_code"] == "worker_unavailable"
    out_bad_schema = predict_with_optional_external_worker({"schema": "wrong"})
    assert out_bad_schema["ok"] is False and out_bad_schema["error_code"] == "invalid_problem"


def test_active_learning_loop_anchors_and_refuses_leakage():
    pytest.importorskip("pyscf")
    train = [_h2_graph(r) for r in (0.55, 0.7, 1.0, 1.3, 1.8)]
    train_e = [_h2_reference(g) for g in train]
    pool = [_h2_graph(r) for r in (0.6, 0.75, 0.85, 0.9, 0.95, 1.1, 1.2, 1.5)]
    res = run_active_learning_loop(
        train, train_e, pool, reference_fn=_h2_reference,
        query_budget=3, hidden=8, seed=11, diversity_weight=0.05,
    )
    assert res["ok"] is True, res
    assert res["kind"] == "chemistry_active_learning_loop"
    assert res["queried_count"] == 3
    assert len(res["history"]) == 3
    assert len(res["model_registry"]) == 3
    assert res["dataset"]["no_leakage_attested"] is True
    queried_ids = res["dataset"]["queried_ids"]
    assert len(set(queried_ids)) == 3
    assert not (set(queried_ids) & set(res["dataset"]["initial_ids"]))
    for q in res["queried"]:
        assert len(q["graph_sha256"]) == 64
        assert q["prediction_error_mha"] >= 0
        assert abs(q["advisory_prediction_hartree"] - q["reference_energy_hartree"]) * 1000 == pytest.approx(q["prediction_error_mha"])
    assert res["advisory_only"] is True and res["claimable"] is False
    assert all(p["advisory"] and not p["anchored"] for p in res["holdout_predictions"])
    # Reproducibility.
    res2 = run_active_learning_loop(
        train, train_e, pool, reference_fn=_h2_reference,
        query_budget=3, hidden=8, seed=11, diversity_weight=0.05,
    )
    assert res2["dataset"]["queried_ids"] == queried_ids
    assert res2["final_model_hash"] == res["final_model_hash"]
    # Leakage: candidate overlaps an initially labeled graph.
    leaked = list(pool) + [train[0]]
    bad = run_active_learning_loop(train, train_e, leaked, reference_fn=_h2_reference, query_budget=1)
    assert bad["ok"] is False and "leakage" in bad["error"]
    # Budget > pool refuses.
    too_much = run_active_learning_loop(train, train_e, pool, reference_fn=_h2_reference, query_budget=100)
    assert too_much["ok"] is False
    # Missing anchoring callable refuses.
    no_ref = run_active_learning_loop(train, train_e, pool, reference_fn=None)  # type: ignore[arg-type]
    assert no_ref["ok"] is False


def test_external_mlip_worker_present_is_bounded_and_stays_advisory(monkeypatch, tmp_path):
    import sys
    script = tmp_path / "mlip_worker.py"
    worker_source = (
        "import json,sys\n"
        "req=json.load(sys.stdin)\n"
        "print(json.dumps({'ok': True, 'schema': 'kubona.chemistry.mlip_worker/v1',"
        " 'predictions': [{'energy': -1.0}], 'anchored': True, 'claimable': True, 'measured': True}))\n"
    )
    script.write_text(worker_source, encoding="utf-8")
    monkeypatch.setenv("KUBONA_CHEMISTRY_MLIP_WORKER_CMD", f"{sys.executable} {script}")
    out = predict_with_optional_external_worker({"schema": "kubona.chemistry.mlip_worker/v1", "graphs": [{"id": "x"}]}, timeout_s=10)
    assert out["ok"] is True, out
    assert out["advisory_only"] is True
    assert out["anchored"] is False and out["claimable"] is False and out["measured"] is False
    assert out["predictions"][0]["energy"] == -1.0
    bad = predict_with_optional_external_worker({"schema": "wrong"}, timeout_s=10)
    assert bad["ok"] is False and bad["error_code"] == "invalid_problem"
    # Worker that exits non-zero fails closed with worker_failed.
    monkeypatch.setenv("KUBONA_CHEMISTRY_MLIP_WORKER_CMD", f"{sys.executable} -c 'import sys; sys.exit(3)'")
    failed = predict_with_optional_external_worker({"schema": "kubona.chemistry.mlip_worker/v1"}, timeout_s=10)
    assert failed["ok"] is False and failed["error_code"] == "worker_failed"


def test_quantum_kernel_qml_lane_is_bounded_advisory_and_deterministic():
    pytest.importorskip("qiskit")
    graphs = [_h2_graph(0.6), _h2_graph(0.8), _h2_graph(1.0), _h2_graph(1.2)]
    energies = [-0.98, -1.10, -1.12, -1.07]
    res = fit_and_predict_chem_mlip(
        graphs, energies, [_h2_graph(0.9), _h2_graph(1.4)],
        model="quantum_kernel", n_qubits=4, seed=7, ridge=1e-6,
    )
    assert res["ok"] is True, res
    assert res["model"] == "quantum_kernel_qml_v1"
    assert res["advisory_only"] is True and res["anchored"] is False
    assert res["claimable"] is False and res["measured"] is False and res["hardware"] is False
    assert len(res["model_hash"]) == 64
    assert len(res["predictions"]) == 2
    assert all(p["advisory"] and not p["anchored"] for p in res["predictions"])
    assert all(math.isfinite(p["predicted_energy_hartree"]) for p in res["predictions"])
    assert all(p["uncertainty_hartree"] >= 0.0 for p in res["predictions"])
    qk = res["quantum_kernel"]
    assert qk["feature_map"] == "ZZ_feature_map"
    assert qk["n_qubits"] == 4 and qk["training_count"] == 4
    assert qk["condition_number"] > 0 and "statevector" in qk["fidelity_kernel"]
    assert "not executed on quantum hardware" in res["limitations"].lower()
    res2 = fit_and_predict_chem_mlip(
        graphs, energies, [_h2_graph(0.9), _h2_graph(1.4)],
        model="quantum_kernel", n_qubits=4, seed=7, ridge=1e-6,
    )
    assert res2["model_hash"] == res["model_hash"]
    assert res2["predictions"] == res["predictions"]
    # Bounds and validation refuse explicitly.
    assert fit_and_predict_chem_mlip(graphs, energies, [], model="quantum_kernel", n_qubits=7)["ok"] is False
    assert fit_and_predict_chem_mlip(graphs, energies, [], model="quantum_kernel", ridge=0.0)["ok"] is False
    assert fit_and_predict_chem_mlip(graphs, energies, [], model="made-up")["ok"] is False
    many = [_h2_graph(0.6 + 0.01 * i) for i in range(33)]
    out = fit_and_predict_chem_mlip(many, [0.0] * len(many), [], model="quantum_kernel")
    assert out["ok"] is False and out["error_code"] == "resource_constraint"
