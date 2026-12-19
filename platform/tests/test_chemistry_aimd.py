"""Bounded Born-Oppenheimer NVE AIMD tests (C2.8 dynamics lane)."""

from __future__ import annotations

import math

import pytest

from kubona.chemistry import run_aimd


def _assert_trajectories_close(actual, expected, *, abs_tol=1e-8):
    """BLAS/SCF reductions can differ in low-order bits across hosts; replay tolerance is 1e-8 Ha."""
    assert len(actual) == len(expected)
    for a, b in zip(actual, expected):
        assert a["step"] == b["step"] and a["time_fs"] == pytest.approx(b["time_fs"], abs=1e-12)
        assert a["electronic_state"] == b["electronic_state"]
        assert a["potential_energy_hartree"] == pytest.approx(b["potential_energy_hartree"], abs=abs_tol)
        assert a["kinetic_energy_hartree"] == pytest.approx(b["kinetic_energy_hartree"], abs=abs_tol)
        assert a["total_energy_hartree"] == pytest.approx(b["total_energy_hartree"], abs=abs_tol)
        assert a["temperature_kelvin"] == pytest.approx(b["temperature_kelvin"], abs=1e-6)
        assert a["max_force_hartree_per_bohr"] == pytest.approx(b["max_force_hartree_per_bohr"], abs=1e-7)
        assert a["max_displacement_angstrom"] == pytest.approx(b["max_displacement_angstrom"], abs=1e-7)
        assert len(a["positions_angstrom"]) == len(b["positions_angstrom"])
        for row_a, row_b in zip(a["positions_angstrom"], b["positions_angstrom"]):
            assert row_a == pytest.approx(row_b, abs=1e-7)
        assert a["vertical_excitation_energy_ev"] == pytest.approx(b["vertical_excitation_energy_ev"], abs=1e-6)


def _h2_spec():
    return {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414"}},
        "method": {"driver": "vqe", "basis": "sto-3g"},
    }


def test_aimd_h2_runs_conservative_velocity_verlet_with_provenance(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    res = run_aimd(_h2_spec(), steps=4, timestep_fs=0.25, temperature_k=300.0, seed=7)
    assert res["success"] is True, res
    assert res["kind"] == "chemistry_aimd" and res["integrator"] == "velocity_verlet_nve"
    assert res["n_atoms"] == 2 and res["symbols"] == ["H", "H"]
    assert res["masses_amu"] == [pytest.approx(1.008), pytest.approx(1.008)]
    assert res["timestep_fs"] == 0.25 and res["steps"] == 4
    assert len(res["trajectory"]) == 5
    assert res["trajectory"][0]["step"] == 0
    assert res["trajectory"][-1]["step"] == 4
    assert res["trajectory"][-1]["time_fs"] == pytest.approx(1.0)
    assert res["initial_geometry_angstrom"][1] == [0.0, 0.0, pytest.approx(0.7414, abs=1e-6)]
    for row in res["trajectory"]:
        assert set(row) >= {"step", "time_fs", "positions_angstrom", "potential_energy_hartree",
                            "kinetic_energy_hartree", "total_energy_hartree", "temperature_kelvin",
                            "max_force_hartree_per_bohr", "max_displacement_angstrom"}
        assert math.isfinite(row["total_energy_hartree"])
        assert row["kinetic_energy_hartree"] >= 0.0
        assert row["temperature_kelvin"] >= 0.0
    assert res["total_energy_drift_mha"] == pytest.approx(
        (res["trajectory"][-1]["total_energy_hartree"] - res["trajectory"][0]["total_energy_hartree"]) * 1000.0
    )
    # Small timestep over 1 fs conserves total energy to well under chemical accuracy.
    assert abs(res["total_energy_drift_mha"]) < 0.5
    assert res["max_displacement_angstrom"] > 0.0
    assert res["measured"] is False and res["hardware"] is False and res["claimable"] is False
    assert res["evidence_class"] == "born_oppenheimer_aimd_rhf_gradients"
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert res["provenance"]["problem_hash"] and len(res["provenance"]["problem_hash"]) == 64
    # Zero temperature starts from rest (no kinetic energy) and reproduces exactly.
    res0 = run_aimd(_h2_spec(), steps=2, timestep_fs=0.25, temperature_k=0.0, seed=7)
    assert res0["success"] is True and res0["temperature_initial_kelvin"] == 0.0
    assert res0["trajectory"][0]["kinetic_energy_hartree"] == 0.0
    res2 = run_aimd(_h2_spec(), steps=4, timestep_fs=0.25, temperature_k=300.0, seed=7)
    assert res2["trajectory"] == res["trajectory"]
    assert res2["total_energy_initial_hartree"] == res["total_energy_initial_hartree"]


def test_aimd_refuses_bounds_and_invalid_solvent(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    spec = _h2_spec()
    assert run_aimd(spec, steps=1)["error_code"] == "invalid_problem"
    assert run_aimd(spec, steps=17)["error_code"] == "invalid_problem"
    assert run_aimd(spec, timestep_fs=0.0)["error_code"] == "invalid_problem"
    assert run_aimd(spec, timestep_fs=3.0)["error_code"] == "invalid_problem"
    assert run_aimd(spec, temperature_k=-1.0)["error_code"] == "invalid_problem"
    assert run_aimd(spec, temperature_k=2000.0)["error_code"] == "invalid_problem"
    solv = _h2_spec()
    solv["method"]["solvent"] = "unobtainium"
    out = run_aimd(solv)
    assert out["success"] is False and out["error_code"] == "unsupported_input"
    four = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H4", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 1; H 1 0 0; H 1 0 1"}},
        "method": {"driver": "vqe", "basis": "sto-3g"},
    }
    assert run_aimd(four)["error_code"] == "unsupported_input"


def _water_spec():
    return {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2O", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "O 0 0 0; H 0.757 0.586 0; H -0.757 0.586 0"}},
        "method": {"driver": "rhf", "basis": "sto-3g"},
    }


def test_aimd_ief_pcm_water_conserves_energy_against_gas_phase(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    gas = run_aimd(_water_spec(), steps=2, timestep_fs=0.25, temperature_k=300.0, seed=7)
    aqueous_spec = _water_spec()
    aqueous_spec["method"]["solvent"] = "water"
    aqueous = run_aimd(aqueous_spec, steps=2, timestep_fs=0.25, temperature_k=300.0, seed=7)
    assert gas["success"] is True and aqueous["success"] is True, (gas, aqueous)
    assert gas["environment_model"] == "gas_phase" and gas["solvent"] is None
    assert aqueous["environment_model"] == "IEF-PCM"
    assert aqueous["solvent"] == "water" and aqueous["solvent_eps"] == pytest.approx(78.3553)
    assert "IEF-PCM" in aqueous["method"] and "IEF-PCM" in aqueous["limitations"]
    assert len(aqueous["trajectory"]) == 3
    assert aqueous["total_energy_initial_hartree"] < gas["total_energy_initial_hartree"] - 1e-4
    # Velocity-Verlet on the PCM gradient conserves the total energy over 0.5 fs.
    assert abs(aqueous["total_energy_drift_mha"]) < 5.0
    for row in aqueous["trajectory"]:
        assert math.isfinite(row["potential_energy_hartree"])
        assert math.isfinite(row["total_energy_hartree"])
    assert aqueous["provenance"]["normalized_method"]["basis"] == "sto-3g"
    assert aqueous["measured"] is False and aqueous["hardware"] is False and aqueous["claimable"] is False
    # Deterministic repeat for the same seed/geometry.
    repeat = run_aimd(aqueous_spec, steps=2, timestep_fs=0.25, temperature_k=300.0, seed=7)
    assert repeat["success"] is True
    _assert_trajectories_close(repeat["trajectory"], aqueous["trajectory"])

def test_aimd_adiabatic_excited_state_tda_tdhf_and_refusals(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    ground = run_aimd(_h2_spec(), steps=2, timestep_fs=0.25, temperature_k=300.0, seed=7)
    for meth, expected_ev in (("tda", 25.7632778), ("tdhf", 25.2865736)):
        res = run_aimd(_h2_spec(), steps=2, timestep_fs=0.25, temperature_k=300.0, seed=7,
                       electronic_state=1, excitation_method=meth)
        assert res["success"] is True, res
        assert res["electronic_state"] == 1 and res["excitation_method"] == meth
        assert res["environment_model"] == "gas_phase" and res["solvent"] is None
        assert res["vertical_excitation_energy_initial_ev"] == pytest.approx(expected_ev, abs=0.05)
        assert res["vertical_excitation_energy_final_ev"] == pytest.approx(
            res["trajectory"][-1]["vertical_excitation_energy_ev"])
        assert res["evidence_class"] == f"born_oppenheimer_aimd_{meth}_state_1"
        assert "Adiabatic excited-state" in res["method"]
        assert "surface hopping" in res["limitations"].lower()
        assert "nonadiabatic" in res["limitations"].lower()
        assert abs(res["total_energy_drift_mha"]) < 5.0
        assert res["trajectory"][0]["potential_energy_hartree"] != ground["trajectory"][0]["potential_energy_hartree"]
        assert len(res["trajectory"]) == 3
        for row in res["trajectory"]:
            assert row["electronic_state"] == 1
            assert row["vertical_excitation_energy_ev"] > 0.0
            assert math.isfinite(row["potential_energy_hartree"]) and math.isfinite(row["total_energy_hartree"])
        assert res["measured"] is False and res["hardware"] is False and res["claimable"] is False
        repeat = run_aimd(_h2_spec(), steps=2, timestep_fs=0.25, temperature_k=300.0, seed=7,
                          electronic_state=1, excitation_method=meth)
        assert repeat["success"] is True
        _assert_trajectories_close(repeat["trajectory"], res["trajectory"])

    # Refusals: invalid root/method, open-shell excited state, excited PCM gradients.
    assert run_aimd(_h2_spec(), electronic_state=5)["error_code"] == "invalid_problem"
    assert run_aimd(_h2_spec(), electronic_state=-1)["error_code"] == "invalid_problem"
    assert run_aimd(_h2_spec(), electronic_state=1, excitation_method="bogus")["error_code"] == "invalid_problem"
    oh = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "OH", "charge": 0, "spin": 1,
                   "geometry": {"format": "atom", "data": "O 0 0 0; H 0 0 0.97"}},
        "method": {"driver": "vqe", "basis": "sto-3g"},
    }
    assert run_aimd(oh, electronic_state=1)["error_code"] == "unsupported_input"
    pcm_excited = _h2_spec()
    pcm_excited["method"]["solvent"] = "water"
    assert run_aimd(pcm_excited, electronic_state=1)["error_code"] == "unsupported_input"
