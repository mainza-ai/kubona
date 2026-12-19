"""Bounded GIAO-RHF nuclear magnetic shielding tests."""

from __future__ import annotations

import pytest

from kubona.chemistry import run_nmr_shielding


def _spec(formula: str, data: str, **extra):
    spec = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": formula, "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": data}},
        "method": {"driver": "rhf", "basis": "sto-3g"},
    }
    spec.update(extra)
    return spec


def test_nmr_shielding_nh3_matches_reference_tensors_and_provenance(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    spec = _spec("NH3", "N 0 0 0; H 0 1 0.2; H 0.1 0.3 1.5; H 0.9 0.4 -0.2")
    res = run_nmr_shielding(spec)
    assert res["success"] is True, res
    assert res["kind"] == "chemistry_nmr"
    assert res["schema_version"] == "kubona.chemistry.nmr_shielding/v1"
    assert res["n_atoms"] == 4 and res["n_ao"] == 8
    assert res["gauge"] == "GIAO" and res["environment_model"] == "gas_phase"
    assert res["cphf_converged"] is True and res["cphf_residual"] <= 1e-5
    assert res["measured"] is False and res["hardware"] is False and res["claimable"] is False
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert res["evidence_class"] == "nmr_shielding_giao_rhf"
    n = res["atoms"][0]
    assert n["symbol"] == "N" and n["atom_index"] == 0
    # Reference GIAO-RHF/STO-3G PySCF values (ppm) for this exact geometry.
    expected = [
        [305.25641, 22.67382, 12.29714],
        [-22.38193, 180.11491, -2.84064],
        [13.65836, -28.07439, 383.02872],
    ]
    for i in range(3):
        for j in range(3):
            assert n["shielding_tensor_ppm"][i][j] == pytest.approx(expected[i][j], abs=0.05)
    assert n["isotropic_shielding_ppm"] == pytest.approx(
        sum(n["shielding_tensor_ppm"][i][i] for i in range(3)) / 3.0)
    assert n["diamagnetic_isotropic_ppm"] + n["paramagnetic_isotropic_ppm"] == pytest.approx(
        n["isotropic_shielding_ppm"], abs=1e-9)
    assert len(n["principal_values_ppm"]) == 3
    assert n["span_ppm"] >= 0.0 and n["principal_values_ppm"] == sorted(n["principal_values_ppm"])
    # Hydrogens are tens of ppm; all positive absolute shielding at this level.
    assert all(10.0 < h["isotropic_shielding_ppm"] < 50.0 for h in res["atoms"][1:])
    assert res["shielding_isotropic_ppm"] == [a["isotropic_shielding_ppm"] for a in res["atoms"]]
    repeat = run_nmr_shielding(spec)
    assert repeat["success"] is True
    assert repeat["shielding_isotropic_ppm"] == pytest.approx(res["shielding_isotropic_ppm"], abs=1e-8)


def test_nmr_shielding_giao_origin_invariance_and_refusals(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    h2 = _spec("H2", "H 0 0 0; H 0 0 0.7414")
    res = run_nmr_shielding(h2)
    assert res["success"] is True, res
    assert res["shielding_isotropic_ppm"][0] == pytest.approx(27.748575, abs=1e-3)
    assert res["shielding_isotropic_ppm"][0] == pytest.approx(res["shielding_isotropic_ppm"][1], abs=1e-8)
    moved = run_nmr_shielding(_spec("H2", "H 1 -2 0.5; H 1 -2 1.2414"))
    assert moved["success"] is True
    # GIAO makes the shielding invariant to rigid translation of the molecule.
    assert moved["shielding_isotropic_ppm"][0] == pytest.approx(res["shielding_isotropic_ppm"][0], abs=1e-5)
    # Refusals: open-shell, PCM-NMR, non-allowlisted basis, atom cap, bad geometry.
    oh = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "OH", "charge": 0, "spin": 1,
                   "geometry": {"format": "atom", "data": "O 0 0 0; H 0 0 0.97"}},
        "method": {"driver": "rohf", "basis": "sto-3g"},
    }
    assert run_nmr_shielding(oh)["error_code"] == "unsupported_input"
    pcm = _spec("H2", "H 0 0 0; H 0 0 0.7414", method={"driver": "rhf", "basis": "sto-3g", "solvent": "water"})
    assert run_nmr_shielding(pcm)["error_code"] == "unsupported_input"
    bad_basis = _spec("H2", "H 0 0 0; H 0 0 0.7414", method={"driver": "rhf", "basis": "made-up"})
    assert run_nmr_shielding(bad_basis)["error_code"] == "unsupported_basis"
    five = _spec("CH4", "C 0 0 0; H 0.63 0.63 0.63; H 0.63 -0.63 -0.63; H -0.63 0.63 -0.63; H -0.63 -0.63 0.63")
    assert run_nmr_shielding(five)["error_code"] == "unsupported_input"
