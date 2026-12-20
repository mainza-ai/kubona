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


def _h2o_active_spec():
    return {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2O", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom",
                                "data": "O 0 0 0; H 0.757 0.586 0; H -0.757 0.586 0",
                                "units": "angstrom"}},
        "method": {"driver": "rhf", "basis": "sto-3g",
                   "active_space": {"ncas": 2, "nelecas": 2}},
    }


def test_surface_hopping_helpers_conserve_energy_and_flux_sign():
    pytest.importorskip("numpy")
    import numpy as np
    from kubona.chemistry.dynamics import (
        _coupling_matrix, _electronic_propagate, _fssh_attempt_hop,
        _fssh_hop_probabilities, _rescale_velocity_after_hop,
    )

    # Unitary midpoint propagator with large eigenphases stays norm-preserving.
    c = _electronic_propagate(
        np.asarray([1.0, 0.0], dtype=complex),
        e0=np.asarray([1.0, 2.0]), e1=np.asarray([1.0, 2.0]),
        d0=np.zeros((2, 2)), d1=np.zeros((2, 2)), dt_au=40.0, n_substeps=2,
    )
    assert np.linalg.norm(c) == pytest.approx(1.0, abs=1e-12)
    assert c[0].real == pytest.approx(math.cos(40.0), abs=1e-10)
    assert c[0].imag == pytest.approx(-math.sin(40.0), abs=1e-10)
    assert abs(c[1]) < 1e-12
    # PySCF NAC state=(i,j) is <j|grad i>; D_ij = v . <i|grad j> is the negative dot product.
    nac = {(0, 1): np.asarray([[0.0, 0.0, 2.0]]), (1, 0): np.asarray([[0.0, 0.0, -2.0]])}
    dmat = _coupling_matrix(np.asarray([[0.0, 0.0, 1.0]]), nac, 2)
    assert dmat[0, 1] == pytest.approx(-2.0) and dmat[1, 0] == pytest.approx(2.0)

    # Fewest-switches leaving flux matches the analytic decay rate.
    amp = np.asarray([math.sqrt(0.7), math.sqrt(0.3)], dtype=complex)
    d_syn = np.asarray([[0.0, 0.1], [-0.1, 0.0]])
    probs = _fssh_hop_probabilities(0, amp, d_syn, 2.0)
    expected = 2.0 * math.sqrt(0.7 * 0.3) * 0.1 * 2.0 / 0.7
    assert probs[1] == pytest.approx(expected, abs=1e-15)
    assert probs[1] > 0.2

    # Energy-conserving velocity rescaling solves the exact kinetic-energy condition.
    masses = np.asarray([1836.0])
    vel = np.asarray([[0.0, 0.0, 0.01]])
    dvec = np.asarray([[0.0, 0.0, 1.0]])
    v_hop, mu, refusal = _rescale_velocity_after_hop(vel, dvec, masses, 0.001)
    assert refusal is None and v_hop is not None and math.isfinite(mu)
    ke_delta = 0.5 * float(np.sum(masses[:, None] * (v_hop * v_hop - vel * vel)))
    assert ke_delta == pytest.approx(0.001, abs=1e-9)
    assert v_hop[0, 2] > vel[0, 2]
    assert _rescale_velocity_after_hop(vel, np.zeros((1, 3)), masses, 0.001)[2] == "zero_derivative_coupling"
    # Upward hop needs 0.1 Ha of kinetic energy but only 0.0918 Ha is available.
    assert _rescale_velocity_after_hop(vel, dvec, masses, -0.1)[2] == "insufficient_kinetic_energy"
    # Hop attempt: no selected target, accepted downward/upward, and frustrated upward.
    nac_hop = {(0, 1): dvec, (1, 0): -dvec}
    st, v_same, dec_none = _fssh_attempt_hop(
        active=0, probabilities={1: 0.1}, draw=0.5, step=1,
        energies=np.asarray([-1.0, -0.9999]), velocity_new_pre=vel,
        nac_new=nac_hop, masses_me=masses,
    )
    assert st == 0 and dec_none is None and np.array_equal(v_same, vel)
    st, v_acc, dec_acc = _fssh_attempt_hop(
        active=0, probabilities={1: 0.9}, draw=0.5, step=2,
        energies=np.asarray([-1.0, -1.0001]), velocity_new_pre=vel,
        nac_new=nac_hop, masses_me=masses,
    )
    assert st == 1 and dec_acc and dec_acc["accepted"] is True
    assert dec_acc["reason"] == "energy_rescaled"
    assert dec_acc["kinetic_after_hartree"] == pytest.approx(
        dec_acc["kinetic_before_hartree"] + 0.0001, abs=1e-9)
    st, v_fr, dec_fr = _fssh_attempt_hop(
        active=0, probabilities={1: 0.9}, draw=0.5, step=3,
        energies=np.asarray([-1.0, -0.9]), velocity_new_pre=vel,
        nac_new=nac_hop, masses_me=masses,
    )
    assert st == 0 and dec_fr and dec_fr["accepted"] is False
    assert dec_fr["reason"] == "insufficient_kinetic_energy"
    assert np.array_equal(v_fr, vel)


def test_surface_hopping_aimd_sa_casscf_couplings_and_refusals(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    spec = _h2o_active_spec()
    res = run_aimd(
        spec, steps=2, timestep_fs=0.5, temperature_k=3000.0, seed=7,
        surface_hopping=True, n_states=3, initial_state=0, ncas=2, nelecas=2,
    )
    assert res["success"] is True, res
    assert res["kind"] == "chemistry_aimd" and res["surface_hopping"] is True
    assert res["integrator"] == "velocity_verlet_fssh_sa_casscf"
    assert res["n_states"] == 3 and res["initial_state"] == 0 and res["final_active_state"] == 0
    assert res["evidence_class"] == "surface_hopping_sa_casscf_fssh"
    assert res["active_space"] == {"ncas": 2, "nelecas": 2, "full_space": False}
    assert "FSSH" in res["method"] and "SA-CASSCF(3 states" in res["method"]
    assert res["spin_penalty_shift"] == 0.5 and res["spin_target_s_squared"] == 0.0
    assert len(res["state_spin_squared_initial"]) == 3
    assert all(abs(x) < 1e-3 for x in res["state_spin_squared_initial"])
    assert all(abs(x) < 1e-3 for x in res["state_spin_squared_final"])
    assert res["accepted_hop_count"] == 0 and res["frustrated_hop_count"] == 0
    assert res["hop_events"] == []
    assert len(res["trajectory"]) == 3
    assert res["trajectory"][0]["step"] == 0 and res["trajectory"][0]["hop_probabilities"] == {}
    saw_positive_probability = False
    for row in res["trajectory"]:
        assert row["time_fs"] == pytest.approx(row["step"] * 0.5)
        assert len(row["state_energies_hartree"]) == 3
        assert len(row["state_spin_squared"]) == 3
        assert all(abs(x) < 1e-3 for x in row["state_spin_squared"])
        assert sum(row["populations"]) == pytest.approx(1.0, abs=1e-6)
        # State 0 and state 1 are coupled by PySCF derivative couplings with ETFs.
        if row["step"] > 0:
            assert set(row["hop_probabilities"]) == {"1", "2"}
            assert all(0.0 <= p <= 1.0 for p in row["hop_probabilities"].values())
            saw_positive_probability = saw_positive_probability or row["hop_probabilities"]["1"] > 0.0
        assert math.isfinite(row["potential_energy_hartree"])
        assert math.isfinite(row["kinetic_energy_hartree"])
        assert math.isfinite(row["total_energy_hartree"])
    assert saw_positive_probability
    assert abs(res["total_energy_drift_mha"]) < 5.0
    assert res["total_energy_initial_hartree"] == pytest.approx(
        res["trajectory"][0]["total_energy_hartree"], abs=1e-12)
    assert res["total_energy_final_hartree"] == pytest.approx(
        res["trajectory"][-1]["total_energy_hartree"], abs=1e-12)
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    from kubona.chemistry.artifacts import ArtifactStore
    summary_entry = next(e for e in res["artifact_manifest"] if e["kind"] == "payload_aimd_summary")
    summary = ArtifactStore().get_json(summary_entry["sha256"])
    assert summary["surface_hopping"] is True and summary["n_states"] == 3
    assert summary["initial_state"] == 0 and summary["final_active_state"] == 0
    assert summary["hop_events"] == []
    assert summary["total_energy_drift_mha"] == pytest.approx(res["total_energy_drift_mha"], abs=1e-12)
    assert res["measured"] is False and res["hardware"] is False and res["claimable"] is False
    assert "electron translation factors" in res["limitations"].lower()
    assert "single stochastic trajectory" in res["limitations"].lower()

    # Deterministic replay for same seed produces matching nuclear/electronic observables.
    repeat = run_aimd(
        spec, steps=2, timestep_fs=0.5, temperature_k=3000.0, seed=7,
        surface_hopping=True, n_states=3, initial_state=0, ncas=2, nelecas=2,
    )
    assert repeat["success"] is True
    assert repeat["final_active_state"] == res["final_active_state"]
    assert len(repeat["trajectory"]) == len(res["trajectory"])
    for a, b in zip(repeat["trajectory"], res["trajectory"]):
        assert a["active_state"] == b["active_state"]
        assert a["populations"] == pytest.approx(b["populations"], abs=1e-6)
        assert a["potential_energy_hartree"] == pytest.approx(b["potential_energy_hartree"], abs=1e-7)
        assert a["kinetic_energy_hartree"] == pytest.approx(b["kinetic_energy_hartree"], abs=1e-7)
        assert a["total_energy_hartree"] == pytest.approx(b["total_energy_hartree"], abs=1e-7)
        assert a["hop_probabilities"] == pytest.approx(b["hop_probabilities"], abs=1e-6)

    # Refusals are fail-closed and occur before heavy dynamics.
    no_cas = _h2o_active_spec()
    no_cas["method"].pop("active_space")
    assert run_aimd(no_cas, surface_hopping=True)["error_code"] == "invalid_problem"
    assert run_aimd(spec, surface_hopping="yes")["error_code"] == "invalid_problem"
    assert run_aimd(spec, surface_hopping=True, n_states=4)["error_code"] == "invalid_problem"
    assert run_aimd(spec, surface_hopping=True, n_states=2, initial_state=2)["error_code"] == "invalid_problem"
    assert run_aimd(spec, surface_hopping=True, electronic_state=1)["error_code"] == "invalid_problem"
    assert run_aimd(spec, surface_hopping=True, ncas=2, nelecas=2, temperature_k=5001.0)["error_code"] == "invalid_problem"
    pcm = _h2o_active_spec()
    pcm["method"]["solvent"] = "water"
    assert run_aimd(pcm, surface_hopping=True)["error_code"] == "unsupported_input"
    oh = {"schema": "kubona.chemistry.problem/v1",
          "system": {"formula": "OH", "charge": 0, "spin": 1,
                     "geometry": {"format": "atom", "data": "O 0 0 0; H 0 0 0.97"}},
          "method": {"driver": "rhf", "basis": "sto-3g", "active_space": {"ncas": 2, "nelecas": 2}}}
    assert run_aimd(oh, surface_hopping=True)["error_code"] == "unsupported_input"
    big_cas = _h2o_active_spec()
    big_cas["method"]["active_space"] = {"ncas": 5, "nelecas": 2}
    assert run_aimd(big_cas, surface_hopping=True)["error_code"] == "unsupported_active_space"
    odd_cas = _h2o_active_spec()
    odd_cas["method"]["active_space"] = {"ncas": 2, "nelecas": 3}
    assert run_aimd(odd_cas, surface_hopping=True)["error_code"] == "unsupported_active_space"

def test_surface_hopping_ensemble_aggregates_and_is_deterministic(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    spec = _h2o_active_spec()
    kwargs = dict(
        steps=2, timestep_fs=0.5, temperature_k=3000.0, seed=7,
        surface_hopping=True, n_states=2, initial_state=0, ncas=2, nelecas=2,
        n_trajectories=2,
    )
    res = run_aimd(spec, **kwargs)
    assert res["success"] is True, res
    assert res["n_trajectories"] == 2
    assert len(res["trajectory_seeds"]) == 2
    assert res["trajectory_seeds"][0] == 7
    assert res["trajectory_seeds"][0] != res["trajectory_seeds"][1]
    assert len(res["trajectories"]) == 2
    assert [t["trajectory_index"] for t in res["trajectories"]] == [0, 1]
    assert [t["trajectory_seed"] for t in res["trajectories"]] == res["trajectory_seeds"]
    for t in res["trajectories"]:
        assert len(t["trajectory"]) == 3
        assert t["final_geometry_angstrom"] is not None
        assert 0.0 <= t["total_energy_drift_mha"] < 5.0
    assert res["evidence_class"] == "surface_hopping_sa_casscf_fssh_ensemble"
    assert "ensemble" in res["method"] and "2 independent" in res["method"]
    assert res["final_active_state"] is None and res["final_geometry_angstrom"] is None
    assert len(res["final_geometries_angstrom"]) == 2
    assert res["trajectory"] is None and len(res["trajectories"]) == 2
    ens = res["ensemble"]
    assert ens["n_trajectories"] == 2 and ens["trajectory_seeds"] == res["trajectory_seeds"]
    assert ens["all_trajectories_succeeded"] is True
    assert sum(ens["final_active_state_counts"].values()) == 2
    assert ens["accepted_hop_count_total"] == res["accepted_hop_count"]
    assert ens["frustrated_hop_count_total"] == res["frustrated_hop_count"]
    assert ens["total_energy_drift_mha_max_abs"] == pytest.approx(
        max(abs(t["total_energy_drift_mha"]) for t in res["trajectories"]), abs=1e-9)
    assert ens["total_energy_drift_mha_mean"] == pytest.approx(
        sum(t["total_energy_drift_mha"] for t in res["trajectories"]) / 2.0, abs=1e-9)
    assert res["total_energy_drift_mha"] == pytest.approx(ens["total_energy_drift_mha_mean"], abs=1e-9)
    assert res["total_energy_drift_mha_max_abs"] == pytest.approx(ens["total_energy_drift_mha_max_abs"], abs=1e-9)
    pops = [t["state_populations_final"] for t in res["trajectories"]]
    for s_idx in range(2):
        mean = sum(p[s_idx] for p in pops) / 2.0
        assert ens["state_populations_mean"][s_idx] == pytest.approx(mean, abs=1e-10)
        assert res["state_populations_final"][s_idx] == pytest.approx(mean, abs=1e-10)
        assert ens["state_populations_std"][s_idx] == pytest.approx(
            math.sqrt(sum((p[s_idx] - mean) ** 2 for p in pops) / 2.0), abs=1e-10)
        assert res["state_populations_final"][s_idx] + ens["state_populations_mean"][s_idx] == pytest.approx(
            2.0 * mean, abs=1e-10)
    assert sum(res["state_populations_final"]) == pytest.approx(1.0, abs=1e-6)
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    from kubona.chemistry.artifacts import ArtifactStore
    summary_entry = next(e for e in res["artifact_manifest"] if e["kind"] == "payload_aimd_summary")
    summary = ArtifactStore().get_json(summary_entry["sha256"])
    assert summary["ensemble"] is True and summary["n_trajectories"] == 2
    assert summary["ensemble_summary"] == ens
    assert len(summary["trajectory_summaries"]) == 2
    assert summary["trajectory_summaries"][0]["trajectory_seed"] == res["trajectory_seeds"][0]
    assert res["measured"] is False and res["hardware"] is False and res["claimable"] is False

    repeat = run_aimd(spec, **kwargs)
    assert repeat["success"] is True
    assert repeat["trajectory_seeds"] == res["trajectory_seeds"]
    assert repeat["ensemble"]["final_active_state_counts"] == ens["final_active_state_counts"]
    assert repeat["ensemble"]["state_populations_mean"] == pytest.approx(ens["state_populations_mean"], abs=1e-6)
    assert repeat["ensemble"]["total_energy_drift_mha_mean"] == pytest.approx(
        ens["total_energy_drift_mha_mean"], abs=1e-6)
    for a, b in zip(repeat["trajectories"], res["trajectories"]):
        assert a["final_active_state"] == b["final_active_state"]
        assert a["state_populations_final"] == pytest.approx(b["state_populations_final"], abs=1e-6)

    # Different base seed gives different derived trajectory seeds.
    other_seed = run_aimd(spec, **{**kwargs, "seed": 11})
    assert other_seed["success"] is True
    assert other_seed["trajectory_seeds"] != res["trajectory_seeds"]

    # Backward-compatible single trajectory retains the non-ensemble shape.
    single = run_aimd(spec, **{**kwargs, "n_trajectories": 1})
    assert single["success"] is True
    assert "trajectories" not in single and single["evidence_class"] == "surface_hopping_sa_casscf_fssh"
    assert single["trajectory"][-1]["step"] == 2

    # Langevin thermostat works for FSSH ensembles too and is reported explicitly.
    thermal = run_aimd(spec, **{**kwargs, "thermostat": "langevin", "friction_per_fs": 0.2})
    assert thermal["success"] is True, thermal
    assert thermal["evidence_class"] == "surface_hopping_sa_casscf_fssh_ensemble_langevin"
    assert thermal["thermostat"] == "langevin" and thermal["friction_per_fs"] == 0.2
    assert thermal["ensemble"]["thermostat"] == "langevin"
    assert "Langevin" in thermal["method"] and "not conserved" in thermal["limitations"]
    assert all(math.isfinite(t["total_energy_drift_mha"]) for t in thermal["trajectories"])

    # Validation/refusals are fail-closed before dynamics.
    for bad_n in (0, 9, True, False, 1.5, "2", None):
        out = run_aimd(spec, **{**kwargs, "n_trajectories": bad_n})
        assert out["success"] is False and out["error_code"] == "invalid_problem", (bad_n, out)
    assert run_aimd(spec, n_trajectories=2)["error_code"] == "unsupported_input"
    for bad_thermo in ("bogus", "Langevin2", 1, True, None):
        out = run_aimd(spec, **{**kwargs, "thermostat": bad_thermo})
        assert out["success"] is False and out["error_code"] == "invalid_problem", (bad_thermo, out)
    for bad_fric in (0.0, -0.1, 11.0, True, "fast", float("nan")):
        out = run_aimd(spec, **{**kwargs, "thermostat": "langevin", "friction_per_fs": bad_fric})
        assert out["success"] is False and out["error_code"] == "invalid_problem", (bad_fric, out)

def test_aimd_langevin_thermostat_is_deterministic_and_fail_closed(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    spec = _h2_spec()
    kwargs = dict(steps=4, timestep_fs=0.25, temperature_k=300.0, seed=7,
                  thermostat="langevin", friction_per_fs=2.0)
    res = run_aimd(spec, **kwargs)
    assert res["success"] is True, res
    assert res["thermostat"] == "langevin" and res["friction_per_fs"] == 2.0
    assert res["integrator"] == "velocity_verlet_nve"
    assert res["evidence_class"] == "born_oppenheimer_aimd_rhf_gradients_langevin"
    assert "Langevin AIMD" in res["method"] and "Langevin thermostat" in res["method"]
    assert "not conserved" in res["limitations"] and "Ornstein-Uhlenbeck" in res["limitations"]
    assert len(res["trajectory"]) == 5
    for row in res["trajectory"]:
        assert math.isfinite(row["total_energy_hartree"]) and math.isfinite(row["temperature_kelvin"])
        assert row["kinetic_energy_hartree"] >= 0.0
    assert math.isfinite(res["total_energy_drift_mha"])
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    from kubona.chemistry.artifacts import ArtifactStore
    summary_entry = next(e for e in res["artifact_manifest"] if e["kind"] == "payload_aimd_summary")
    summary = ArtifactStore().get_json(summary_entry["sha256"])
    assert summary["thermostat"] == "langevin" and summary["friction_per_fs"] == 2.0

    repeat = run_aimd(spec, **kwargs)
    assert repeat["success"] is True
    _assert_trajectories_close(repeat["trajectory"], res["trajectory"], abs_tol=2e-8)
    other_seed = run_aimd(spec, **{**kwargs, "seed": 11})
    assert other_seed["success"] is True
    assert other_seed["trajectory"][-1]["positions_angstrom"] != res["trajectory"][-1]["positions_angstrom"]
    # Default remains the NVE lane without a thermostat.
    nve = run_aimd(spec, steps=2, timestep_fs=0.25, temperature_k=300.0, seed=7)
    assert nve["thermostat"] == "none" and nve["evidence_class"] == "born_oppenheimer_aimd_rhf_gradients"
    # Excited-state Langevin is also explicit and keeps its state label.
    exc = run_aimd(spec, steps=2, timestep_fs=0.25, temperature_k=300.0, seed=7,
                   electronic_state=1, excitation_method="tda", thermostat="langevin", friction_per_fs=1.0)
    assert exc["success"] is True, exc
    assert exc["evidence_class"] == "born_oppenheimer_aimd_tda_state_1_langevin"
    assert exc["thermostat"] == "langevin"
    assert "Langevin thermostat" in exc["method"]
    # FSSH single trajectory thermostat.
    fssh = run_aimd(_h2o_active_spec(), steps=2, timestep_fs=0.5, temperature_k=3000.0, seed=7,
                    surface_hopping=True, n_states=2, initial_state=0, ncas=2, nelecas=2,
                    thermostat="langevin", friction_per_fs=0.5)
    assert fssh["success"] is True, fssh
    assert fssh["evidence_class"] == "surface_hopping_sa_casscf_fssh_langevin"
    assert fssh["thermostat"] == "langevin" and fssh["friction_per_fs"] == 0.5
    assert "Langevin AIMD" in fssh["method"] and "Langevin thermostat" in fssh["limitations"]
    fssh_repeat = run_aimd(_h2o_active_spec(), steps=2, timestep_fs=0.5, temperature_k=3000.0, seed=7,
                           surface_hopping=True, n_states=2, initial_state=0, ncas=2, nelecas=2,
                           thermostat="langevin", friction_per_fs=0.5)
    assert fssh_repeat["success"] is True
    for a, b in zip(fssh_repeat["trajectory"], fssh["trajectory"]):
        assert a["populations"] == pytest.approx(b["populations"], abs=1e-6)
        assert a["total_energy_hartree"] == pytest.approx(b["total_energy_hartree"], abs=1e-6)
    # Refusals: invalid thermostat/friction fail closed before dynamics.
    for bad_thermo in ("bogus", "Langevin2", 1, True, None):
        out = run_aimd(spec, **{**kwargs, "thermostat": bad_thermo})
        assert out["success"] is False and out["error_code"] == "invalid_problem"
    for bad_fric in (0.0, -0.1, 11.0, True, "fast", float("nan")):
        out = run_aimd(spec, **{**kwargs, "friction_per_fs": bad_fric})
        assert out["success"] is False and out["error_code"] == "invalid_problem"
