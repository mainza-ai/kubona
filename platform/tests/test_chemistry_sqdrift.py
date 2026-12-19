"""C2.4 SqDRIFT stochastic compilation sampling tests."""

from __future__ import annotations

import pytest

from kubona.chemistry import run_sqdrift


def _spec(**overrides):
    spec = {
        "pauli_coefficients": {"ZZ": -1.0, "XX": 0.4, "ZI": 0.3},
        "n_qubits": 2, "time": 0.4, "steps": 96, "trajectories": 12,
        "seed": 7, "initial_state": "00",
    }
    spec.update(overrides)
    return spec


def test_sqdrift_evolves_pauli_hamiltonian_and_is_deterministic(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    res = run_sqdrift(_spec())
    assert res["success"] is True, res
    assert res["kind"] == "chemistry_sqdrift"
    assert res["schema_version"] == "kubona.chemistry.sqdrift/v1"
    assert res["measured"] is False and res["simulated"] is True and res["hardware"] is False
    assert res["claimable"] is False
    assert len(res["trajectory_energies_hartree"]) == 12
    assert res["pauli_lambda"] == pytest.approx(1.7)
    assert res["tau"] == pytest.approx(0.4 * 1.7 / 96)
    assert res["energy_initial"] == pytest.approx(-0.7, abs=1e-9)  # -1*ZZ + 0.3*ZI on |00>
    assert res["energy_exact_evolved"] < 0
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert res["energy_error_mha"] == pytest.approx(res["energy_error_hartree"] * 1000)
    res2 = run_sqdrift(_spec())
    assert res2["energy"] == res["energy"]
    assert res2["trajectory_energies_hartree"] == res["trajectory_energies_hartree"]


def test_sqdrift_refusals_and_parameter_validation():
    assert run_sqdrift({"pauli_coefficients": {"Z": 1}, "n_qubits": 5})["success"] is False
    badlabel = run_sqdrift({"pauli_coefficients": {"ZX": 1.0}, "n_qubits": 1})
    assert badlabel["success"] is False and badlabel["error_code"] == "invalid_problem"
    badtime = run_sqdrift(_spec(time=99.0))
    assert badtime["success"] is False and badtime["error_code"] == "invalid_problem"
    badsteps = run_sqdrift(_spec(steps=1))
    assert badsteps["success"] is False and badsteps["error_code"] == "invalid_problem"
    badinit = run_sqdrift(_spec(initial_state="2"))
    assert badinit["success"] is False and badinit["error_code"] == "invalid_problem"
