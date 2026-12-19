"""Bounded k-point periodic Gaussian-basis DFT/HF lane tests (C2.7 extension)."""

from __future__ import annotations

import pytest

from kubona.chemistry import run_pbc_dft


def _spec(driver="dft", functional="lda,vwn", mesh=(2, 1, 1), spin=0):
    method = {"driver": driver, "basis": "sto-3g"}
    if driver == "dft":
        method["functional"] = functional
    return {
        "schema": "kubona.chemistry.problem/v1",
        "system": {
            "formula": "H2_chain", "charge": 0, "spin": spin,
            "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414", "units": "angstrom"},
            "periodic": {
                "cell": [[1.8, 0.0, 0.0], [0.0, 12.0, 0.0], [0.0, 0.0, 12.0]],
                "pbc": [True, False, False],
                "kpoints": {"mesh": list(mesh)},
            },
        },
        "method": method,
    }


def test_pbc_kpoint_dft_reports_real_band_gap_with_explicit_basis_kind(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    res = run_pbc_dft(_spec())
    assert res["success"] is True, res
    assert res["kind"] == "periodic_pbc_dft" and res["schema_version"] == "kubona.chemistry.pbc_dft/v1"
    assert res["driver"] == "dft" and res["functional"] == "lda,vwn"
    assert res["n_atoms"] == 2 and res["n_electrons"] == 2 and res["n_occupied_spatial"] == 1
    assert res["n_orbitals"] == 2 and res["n_kpoints"] == 2
    assert res["kpoints_mesh"] == [2, 1, 1]
    assert res["basis_kind"] == "atom_centered_gaussian" and res["plane_wave"] is False
    assert res["converged"] is True
    assert res["band_gap_hartree"] > 0.0
    assert res["band_gap_ev"] == pytest.approx(res["band_gap_hartree"] * 27.211386245988)
    assert res["direct_band_gap_hartree"] >= res["band_gap_hartree"] - 1e-12
    assert res["gap_type"] in ("direct", "indirect")
    assert len(res["kpoint_bands"]) == 2
    assert res["kpoint_bands"][0]["scaled_kpoint"] == [0.0, 0.0, 0.0]
    assert res["kpoint_bands"][1]["scaled_kpoint"][0] == pytest.approx(0.5)
    assert res["measured"] is False and res["hardware"] is False and res["claimable"] is False
    assert res["evidence_class"] == "periodic_kpoint_dft"
    assert "not plane-wave" in res["limitations"].lower()
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert res["provenance"]["problem_hash"]
    assert res["total_energy_hartree"] < 0.0


def test_pbc_refusals_are_fail_closed(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    no_periodic = _spec()
    no_periodic["system"].pop("periodic")
    # Molecular require_supported_problem refuses periodic; periodic lane requires cell.
    out = run_pbc_dft(no_periodic)
    assert out["success"] is False
    vqe = _spec()
    vqe["method"]["driver"] = "vqe"
    out = run_pbc_dft(vqe)
    assert out["success"] is False and out["error_code"] == "unsupported_method"
    spin = _spec(spin=1)
    out = run_pbc_dft(spin)
    assert out["success"] is False and out["error_code"] == "unsupported_input"
    bad_mesh = _spec(mesh=(5, 2, 2))
    out = run_pbc_dft(bad_mesh)
    assert out["success"] is False and out["error_code"] == "invalid_problem"
    bad_xc = _spec(functional="made-up-xc")
    out = run_pbc_dft(bad_xc)
    assert out["success"] is False and out["error_code"] == "unsupported_input"
    singular = _spec()
    singular["system"]["periodic"]["cell"] = [[1.0, 0.0, 0.0], [2.0, 0.0, 0.0], [0.0, 0.0, 12.0]]
    out = run_pbc_dft(singular)
    assert out["success"] is False and out["error_code"] == "invalid_problem"
