"""C2.5 offline active-space QSE multi-root tests."""

from __future__ import annotations

import pytest

from kubona.chemistry import run_active_space_qse


def _prob(formula, atom, ncas=2, nelecas=2, spin=0):
    return {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": formula, "charge": 0, "spin": spin,
                   "geometry": {"format": "atom", "data": atom}},
        "method": {"driver": "vqe", "basis": "sto-3g",
                   "active_space": {"ncas": ncas, "nelecas": nelecas}},
    }


def test_qse_h2_matches_exact_active_space_ground_and_multiple_roots(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    res = run_active_space_qse(
        _prob("H2", "H 0 0 0; H 0 0 0.7414"),
        max_operators=64, n_roots=4,
    )
    assert res["success"] is True, res
    assert res["kind"] == "qse_offline"
    assert res["measured"] is False and res["hardware"] is False and res["claimable"] is False
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert res["active_space"] == {"ncas": 2, "nelecas": 2, "full_space": False}
    assert len(res["energies_hartree"]) == 4
    assert res["ground_energy"] == pytest.approx(res["casci_ground_energy_hartree"], abs=1e-8)
    assert res["excited_energies"][0] == pytest.approx(res["exact_energies_hartree"][1], abs=1e-7)
    assert res["gap_exact_hartree"] > 0
    assert res["operator_count"] >= 2
    assert res["expansion_basis"][0]["label"] == "identity"
    assert all(e <= 1e-5 for e in res["root_errors_mha"]), res["root_errors_mha"]
    # Deterministic across repeated runs.
    res2 = run_active_space_qse(_prob("H2", "H 0 0 0; H 0 0 0.7414"),
                                max_operators=64, n_roots=4)
    assert res2["energies_hartree"] == res["energies_hartree"]
    assert res2["expansion_basis"] == res["expansion_basis"]


def test_qse_refusals_and_open_shell_oh():
    pytest.importorskip("pyscf")
    oh = run_active_space_qse(
        _prob("OH", "O 0 0 0; H 0 0 0.97", ncas=2, nelecas=3, spin=1),
        max_operators=48, n_roots=3,
    )
    assert oh["success"] is True, oh
    assert oh["spin"] == 1 and oh["active_space"]["nelecas"] == 3
    assert oh["ground_energy"] == pytest.approx(oh["casci_ground_energy_hartree"], abs=1e-8)
    too_big = run_active_space_qse(_prob("N2", "N 0 0 0; N 0 0 1.1", ncas=5, nelecas=4))
    assert too_big["success"] is False and too_big["error_code"] == "unsupported_active_space"
    bad_spin = run_active_space_qse(_prob("H2", "H 0 0 0; H 0 0 0.74", spin=1, nelecas=2))
    assert bad_spin["success"] is False and bad_spin["error_code"] == "unsupported_active_space"
