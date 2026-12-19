"""C2.7 periodic toy-model band-gap tests (exact diagonalization)."""

from __future__ import annotations

import pytest

from kubona.chemistry import run_periodic_band_gap


def test_noninteracting_hubbard_matches_tight_binding_anchor(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    spec = {"model": "hubbard_1d", "sites": 4, "boundary": "open", "hopping": 1.0,
            "onsite": 0.0, "electrons": 4}
    res = run_periodic_band_gap(spec)
    assert res["success"] is True, res
    assert res["kind"] == "periodic_band_gap"
    assert res["measured"] is False and res["hardware"] is False and res["claimable"] is False
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert res["half_filling"] is True
    # In the non-interacting limit the ED charge gap equals the finite-chain
    # tight-binding HOMO-LUMO gap.
    assert res["interacting_charge_gap_hartree"] == pytest.approx(
        res["tight_binding_homo_lumo_gap_hartree"], abs=1e-8)
    assert res["tight_binding_homo_lumo_gap_hartree"] > 0


def test_repulsive_hubbard_opens_gap_and_refusals():
    nonint = run_periodic_band_gap({"model": "hubbard_1d", "sites": 4, "onsite": 0.0, "electrons": 4})
    inter = run_periodic_band_gap({"model": "hubbard_1d", "sites": 4, "onsite": 4.0, "electrons": 4})
    assert nonint["success"] and inter["success"]
    assert inter["interacting_charge_gap_hartree"] > nonint["interacting_charge_gap_hartree"] + 0.1
    assert inter["onsite"] == 4.0
    bad_sites = run_periodic_band_gap({"model": "hubbard_1d", "sites": 7, "onsite": 1.0})
    assert bad_sites["success"] is False and bad_sites["error_code"] == "unsupported_input"
    bad_model = run_periodic_band_gap({"model": "plane_wave_dft", "sites": 4})
    assert bad_model["success"] is False and bad_model["error_code"] == "unsupported_method"
    bad_u = run_periodic_band_gap({"model": "hubbard_1d", "sites": 4, "onsite": -1.0})
    assert bad_u["success"] is False and bad_u["error_code"] == "invalid_problem"
