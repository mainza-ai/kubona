"""C3.8 QEC-chemistry repetition-code logical/physical energy simulation tests."""

from __future__ import annotations

import pytest

from kubona.chemistry import run_qec_chemistry


def test_qec_repetition_code_suppresses_logical_error_and_energy_error(tmp_path, monkeypatch):
    pytest.importorskip("stim")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    res = run_qec_chemistry({
        "code": "repetition", "distance": 3, "error_rate": 0.05,
        "shots": 20000, "seed": 11, "logical_state": "1",
        "pauli_coefficients": {"I": -0.1, "Z": 0.5},
        "constant_energy": -0.2,
    })
    assert res["success"] is True, res
    assert res["kind"] == "qec_chemistry"
    assert res["code"] == "repetition_bit_flip" and res["distance"] == 3
    assert res["measured"] is True and res["simulated"] is True and res["hardware"] is False
    assert res["claimable"] is False
    assert res["physical_data_qubits"] == 3
    assert res["resource_accounting"]["encoding_cnots"] == 2
    # Majority decoding reduces the logical error rate below the physical bit-flip rate.
    assert res["physical_error_rate"] == pytest.approx(0.05, abs=0.03)
    assert res["logical_error_rate"] < res["physical_error_rate"]
    assert res["logical_energy_error_mha"] < res["physical_energy_error_mha"]
    assert res["exact_z_expectation"] == -1.0
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert res["provenance"]["active_space_policy_hash"] is None
    # Deterministic seed reproduces samples/energy.
    res2 = run_qec_chemistry({
        "code": "repetition", "distance": 3, "error_rate": 0.05,
        "shots": 20000, "seed": 11, "logical_state": "1",
        "pauli_coefficients": {"I": -0.1, "Z": 0.5}, "constant_energy": -0.2,
    })
    assert res2["logical_energy_hartree"] == res["logical_energy_hartree"]
    assert res2["logical_error_rate"] == res["logical_error_rate"]
    # Zero noise is exact within statistical tolerance.
    zero = run_qec_chemistry({"code": "repetition", "distance": 5, "error_rate": 0.0,
                              "shots": 512, "seed": 7, "logical_state": "0",
                              "pauli_coefficients": {"Z": 1.0}})
    assert zero["success"] is True and zero["physical_data_qubits"] == 5
    assert zero["logical_error_rate"] == 0.0 and zero["physical_error_rate"] == 0.0
    assert zero["logical_energy_error_hartree"] == 0.0


def test_qec_chemistry_refusals():
    pytest.importorskip("stim")
    bad_code = run_qec_chemistry({"code": "steane"})
    assert bad_code["success"] is False and bad_code["error_code"] == "unsupported_method"
    bad_d = run_qec_chemistry({"distance": 4})
    assert bad_d["success"] is False and bad_d["error_code"] == "unsupported_input"
    bad_p = run_qec_chemistry({"error_rate": 0.9})
    assert bad_p["success"] is False and bad_p["error_code"] == "invalid_problem"
    bad_shots = run_qec_chemistry({"shots": 50})
    assert bad_shots["success"] is False and bad_shots["error_code"] == "invalid_problem"
    bad_pauli = run_qec_chemistry({"pauli_coefficients": {"X": 1.0}})
    assert bad_pauli["success"] is False and bad_pauli["error_code"] == "unsupported_method"
