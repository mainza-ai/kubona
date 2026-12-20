"""C2.4 circuit-level SKQD sampling tests."""

from __future__ import annotations

import pytest

from kubona.chemistry import run_skqd


def _h2_spec():
    return {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414"}},
        "method": {"driver": "vqe", "basis": "sto-3g",
                   "active_space": {"ncas": 2, "nelecas": 2}},
    }


def test_skqd_circuit_sampling_evolves_and_reaches_active_space_anchor(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    pytest.importorskip("qiskit")
    pytest.importorskip("qiskit_aer")
    pytest.importorskip("qiskit_nature")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    res = run_skqd(_h2_spec(), shots=256, seed=11, time_values=[0.4, 1.0], trotter_reps=1)
    assert res["success"] is True, res
    assert res["kind"] == "chemistry_skqd"
    assert res["schema_version"] == "kubona.chemistry.skqd/v1"
    assert res["active_space"] == {"ncas": 2, "nelecas": 2, "full_space": False}
    assert res["time_values"] == [0.4, 1.0]
    assert res["shots_per_time"] == 256 and res["total_shots"] == 512
    assert len(res["samples_by_time"]) == 2
    assert res["pauli_term_count"] >= 1 and res["counts"]
    assert res["measured"] is True and res["simulated"] is True and res["hardware"] is False
    assert res["evidence_class"] == "skqd_circuit_sampling"
    assert res["energy_exact"] == pytest.approx(res["active_space_fci_energy"])
    assert res["delta_mha"] == pytest.approx(abs(res["energy"] - res["energy_exact"]) * 1000.0)
    assert res["delta_mha"] <= 1.6 and res["chemical_accuracy"] is True
    assert res["claimable"] is False and res["measured"] is True and res["hardware"] is False
    assert res["subspace"]["method"] == "skqd_time_evolution_samples"
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert res["provenance"]["active_space_policy_hash"]
    # Deterministic seed reproduces sampled counts and subspace energy.
    res2 = run_skqd(_h2_spec(), shots=256, seed=11, time_values=[0.4, 1.0], trotter_reps=1)
    assert res2["success"] is True, res2
    assert res2["counts"] == res["counts"]
    assert res2["energy"] == pytest.approx(res["energy"], abs=1e-9)


def test_skqd_refuses_invalid_bounds_without_fabrication(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    no_active = _h2_spec()
    no_active["method"] = {"driver": "vqe", "basis": "sto-3g"}
    out = run_skqd(no_active)
    assert out["success"] is False and out["error_code"] == "unsupported_active_space"
    too_big = _h2_spec()
    too_big["method"]["active_space"] = {"ncas": 5, "nelecas": 2}
    assert run_skqd(too_big)["success"] is False
    assert run_skqd(_h2_spec(), shots=64)["error_code"] == "invalid_problem"
    assert run_skqd(_h2_spec(), time_values=[0.0])["error_code"] == "invalid_problem"
    assert run_skqd(_h2_spec(), time_values=[0.5] * 7)["error_code"] == "invalid_problem"
    assert run_skqd(_h2_spec(), trotter_reps=5)["error_code"] == "invalid_problem"
    assert run_skqd({"schema": "wrong"})["error_code"] == "unsupported_input"
