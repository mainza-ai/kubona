"""C2.1 bounded offline SQD workflow tests (UCCSD prep + S-CORE recovery)."""

from __future__ import annotations

import pytest

from kubona.chemistry import run_offline_sqd


def _n2_problem():
    return {
        "schema": "kubona.chemistry.problem/v1",
        "system": {
            "formula": "N2", "charge": 0, "spin": 0,
            "geometry": {"format": "atom", "data": "N 0 0 0; N 0 0 1.1", "units": "angstrom"},
        },
        "method": {
            "driver": "vqe", "basis": "sto-3g",
            "active_space": {"ncas": 2, "nelecas": 2,
                             "selection_method": "manual", "orbitals": "canonical"},
        },
    }


def test_offline_sqd_n2_reaches_active_space_casci_within_chemical_accuracy(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    pytest.importorskip("qiskit_nature")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    res = run_offline_sqd(_n2_problem(), shots=512, max_iterations=50, sqd_iterations=3)
    assert res["success"] is True, res
    assert res["kind"] == "sqd_offline"
    assert res["active_space"]["ncas"] == 2 and res["active_space"]["nelecas"] == 2
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert res["measured"] is True and res["hardware"] is False
    assert res["provenance"]["active_space_policy_hash"]
    assert res["optional_backends"]["selected"] == "clean_room_s_core"
    # Deterministic seed reproduces counts and the SQD energy.
    res2 = run_offline_sqd(_n2_problem(), shots=512, max_iterations=50, sqd_iterations=3)
    assert res2["success"] is True
    assert res2["counts"] == res["counts"]
    # Same sampled determinant counts and numerical energy within the replay
    # contract tolerance (1e-9 Ha); bitwise equality across BLAS threads is not
    # guaranteed for eigensolver reductions.
    assert res2["energy"] == pytest.approx(res["energy"], abs=1e-9)
    assert res2["energy_exact"] == pytest.approx(res["energy_exact"], abs=1e-9)
    assert res["delta_mha"] <= 1.6
    assert res["chemical_accuracy"] is True
    assert res["claimable"] is False and res["measured"] is True and res["hardware"] is False


def test_offline_sqd_refusals_are_explicit(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    no_active = dict(_n2_problem())
    no_active["method"] = {"driver": "vqe", "basis": "sto-3g"}
    res = run_offline_sqd(no_active)
    assert res["success"] is False and res["error_code"] == "unsupported_active_space"
    too_many = dict(_n2_problem())
    too_many["method"] = {"driver": "vqe", "basis": "sto-3g",
                          "active_space": {"ncas": 5, "nelecas": 6}}
    big = run_offline_sqd(too_many)
    assert big["success"] is False and big["error_code"] == "unsupported_active_space"
    bad_basis = dict(_n2_problem())
    bad_basis["method"] = {"driver": "vqe", "basis": "nope",
                           "active_space": {"ncas": 2, "nelecas": 2}}
    bad = run_offline_sqd(bad_basis)
    assert bad["success"] is False and bad["error_code"] == "unsupported_basis"


def test_offline_sqd_ext_sqd_method_on_h2(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    pytest.importorskip("qiskit_nature")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    problem = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414"}},
        "method": {"driver": "vqe", "basis": "sto-3g",
                   "active_space": {"ncas": 2, "nelecas": 2}},
    }
    res = run_offline_sqd(problem, shots=256, max_iterations=8, sqd_iterations=2,
                          subspace_method="ext", seed=7)
    assert res["success"] is True, res
    assert res["subspace_method"] == "ext"
    assert res["sqd"]["method"] in ("SQD-ExtSQD", "SQD-base")
    assert res["sqd"]["variational_upper_bound"] is True
    assert res["delta_mha"] <= 1.6
    bad = run_offline_sqd(problem, subspace_method="made-up")
    assert bad["success"] is False and bad["error_code"] == "invalid_problem"


def test_sqd_optional_ai_recovery_absent_and_present_worker(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    pytest.importorskip("qiskit_nature")
    import sys
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    monkeypatch.delenv("KUBONA_CHEMISTRY_SQD_AI_WORKER_CMD", raising=False)
    problem = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414"}},
        "method": {"driver": "vqe", "basis": "sto-3g",
                   "active_space": {"ncas": 2, "nelecas": 2}},
    }
    base = run_offline_sqd(problem, shots=256, max_iterations=8, sqd_iterations=2, seed=7)
    assert base["success"] is True, base
    assert base["ai_recovery"]["available"] is False and base["ai_recovery"]["used"] is False
    assert base["ai_recovery"]["fallback"] == "S-CORE"
    # Present deterministic worker that returns the same counts preserves energy and records model metadata.
    worker_src = tmp_path / "sqd_ai_worker.py"
    worker_src.write_text(
        "import json,sys\n"
        "req=json.load(sys.stdin)\n"
        "print(json.dumps({'ok': True, 'recovered_counts': req['counts'], 'method': 'sesd_test',"
        " 'model_hash': 'a'*64, 'model_version': '1', 'license': 'MIT', 'network_used': False}))\n",
        encoding="utf-8",
    )
    monkeypatch.setenv("KUBONA_CHEMISTRY_SQD_AI_WORKER_CMD", f"{sys.executable} {worker_src}")
    recovered = run_offline_sqd(problem, shots=256, max_iterations=8, sqd_iterations=2, seed=7)
    assert recovered["success"] is True, recovered
    meta = recovered["ai_recovery"]
    assert meta["available"] is True and meta["used"] is True
    assert meta["method"] == "sesd_test" and len(meta["model_hash"]) == 64 and meta["license"] == "MIT"
    assert meta["network_used"] is False and meta["preserved_or_improved"] is True
    assert recovered["energy"] == pytest.approx(base["energy"], abs=1e-12)
    assert recovered["provenance_schema"] == "kubona.chemistry.provenance/v1"
    # Worker reporting network_used=true is refused and falls back to S-CORE.
    network_src = tmp_path / "sqd_ai_network.py"
    network_src.write_text(
        "import json,sys\n"
        "req=json.load(sys.stdin)\n"
        "print(json.dumps({'ok': True, 'recovered_counts': req['counts'], 'network_used': True}))\n",
        encoding="utf-8",
    )
    monkeypatch.setenv("KUBONA_CHEMISTRY_SQD_AI_WORKER_CMD", f"{sys.executable} {network_src}")
    fallback = run_offline_sqd(problem, shots=256, max_iterations=8, sqd_iterations=2, seed=7)
    assert fallback["success"] is True
    assert fallback["ai_recovery"]["used"] is False
    assert "network_used=true" in fallback["ai_recovery"]["error"]
    assert fallback["energy"] == pytest.approx(base["energy"], abs=1e-12)


def test_offline_sqd_lucj_state_prep_reaches_active_space_anchor(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    pytest.importorskip("qiskit_nature")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    problem = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414"}},
        "method": {"driver": "vqe", "basis": "sto-3g",
                   "active_space": {"ncas": 2, "nelecas": 2}},
    }
    res = run_offline_sqd(problem, shots=512, max_iterations=40, sqd_iterations=2,
                          seed=7, state_prep="lucj", lucj_reps=2)
    assert res["success"] is True, res
    assert res["state_prep_method"] == "lucj" and res["lucj_reps"] == 2
    assert "LUCJ reps=2" in res["state_prep"]["ansatz"]
    assert res["state_prep"]["num_parameters"] == 16
    assert res["state_prep"]["optimizer"].startswith("BFGS")
    assert res["state_prep"]["energy_statevector"] < -1.13
    assert res["state_prep"]["energy_statevector"] >= res["energy_exact"] - 1e-6
    assert "LUCJ" in res["method"]
    assert res["counts"]
    assert res["delta_mha"] <= 1.6 and res["chemical_accuracy"] is True
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    # Invalid state-prep / reps refuse before optimization.
    assert run_offline_sqd(problem, state_prep="made-up")["error_code"] == "invalid_problem"
    assert run_offline_sqd(problem, state_prep="lucj", lucj_reps=4)["error_code"] == "invalid_problem"
