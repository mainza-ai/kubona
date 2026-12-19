"""C2.6 fragment active-space embedding tests."""

from __future__ import annotations

import pytest

from kubona.chemistry import run_fragment_embedding


def _water(**extra):
    spec = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2O", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "O 0 0 0; H 0.757 0.586 0; H -0.757 0.586 0"}},
        "method": {"driver": "rhf", "basis": "sto-3g",
                   "active_space": {"ncas": 4, "nelecas": 4}},
        "fragment_atoms": [1, 2],
    }
    spec.update(extra)
    return spec


def test_fragment_embedding_compares_to_canonical_and_full_fci(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    res = run_fragment_embedding(_water())
    assert res["success"] is True, res
    assert res["kind"] == "embedding_offline"
    assert res["embedding_scheme"] == "fragment_boys_localized_active_space_v1"
    assert res["active_space"] == {"ncas": 4, "nelecas": 4, "full_space": False}
    assert res["selected_orbitals"]["n_frozen_core"] == 3
    assert len(res["selected_orbitals"]["occupied"]) == 2
    assert len(res["selected_orbitals"]["virtual"]) == 2
    assert res["fragment_energy_hartree"] < 0
    assert res["canonical_active_space_energy_hartree"] < 0
    assert res["full_system_fci_energy_hartree"] is not None
    assert res["anchor_mode"] == "full_fci"
    assert res["delta_vs_canonical_mha"] >= 0
    assert res["delta_vs_full_fci_mha"] >= 0
    assert res["measured"] is False and res["hardware"] is False and res["claimable"] is False
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    # Deterministic repeat.
    res2 = run_fragment_embedding(_water())
    assert res2["selected_orbitals"] == res["selected_orbitals"]
    # BLAS reductions can differ in the last few ulps across thread schedules;
    # the replay harness contract is 1e-9 Ha (not bitwise float equality).
    assert res2["fragment_energy_hartree"] == pytest.approx(res["fragment_energy_hartree"], abs=1e-9)


def test_fragment_embedding_pcm_and_refusals(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    gas = run_fragment_embedding(_water())
    pcm_spec = _water()
    pcm_spec["method"] = {**pcm_spec["method"], "solvent": "water"}
    pcm = run_fragment_embedding(pcm_spec)
    assert pcm["success"] is True, pcm
    assert pcm["environment_model"] == "IEF-PCM" and pcm["solvent"] == "water"
    assert pcm["fragment_energy_hartree"] != gas["fragment_energy_hartree"]
    bad_solvent = run_fragment_embedding(_water(method={
        "driver": "rhf", "basis": "sto-3g",
        "active_space": {"ncas": 4, "nelecas": 4}, "solvent": "unobtainium",
    }))
    assert bad_solvent["success"] is False and bad_solvent["error_code"] == "unsupported_input"
    open_shell = run_fragment_embedding({
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "OH", "charge": 0, "spin": 1,
                   "geometry": {"format": "atom", "data": "O 0 0 0; H 0 0 0.97"}},
        "method": {"driver": "rhf", "basis": "sto-3g",
                   "active_space": {"ncas": 2, "nelecas": 2}},
        "fragment_atoms": [1],
    })
    assert open_shell["success"] is False and open_shell["error_code"] == "unsupported_input"
    bad_frag = run_fragment_embedding(_water(fragment_atoms=[9]))
    assert bad_frag["success"] is False and bad_frag["error_code"] == "invalid_problem"
