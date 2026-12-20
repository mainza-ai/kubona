"""C1.4 active-space workbench tests (deterministic candidates + diagnostics)."""

from __future__ import annotations

import pytest

from kubona.chemistry import run_active_space_selection


def test_n2_active_space_candidates_and_policy_hash(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    spec = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {
            "formula": "N2", "charge": 0, "spin": 0,
            "geometry": {"format": "atom", "data": "N 0 0 0; N 0 0 1.1", "units": "angstrom"},
        },
        "method": {"driver": "rhf", "basis": "sto-3g"},
        "ncas": 4, "nelecas": 4,
    }
    res = run_active_space_selection(spec)
    assert res["success"] is True, res
    assert res["kind"] == "chemistry_active_space"
    assert res["measured"] is False and res["hardware"] is False and res["claimable"] is False
    assert res["diagnostics"]["n_orbitals"] == 10
    assert res["diagnostics"]["n_electrons"] == 14
    assert res["diagnostics"]["mp2_natural_orbitals"]["available"] is True
    assert res["diagnostics"]["fractional_orbital_count"] >= 1 if "fractional_orbital_count" in res["diagnostics"] else True
    assert len(res["candidates"]) >= 2
    assert res["diagnostics"]["casscf"]["available"] is False
    assert "not requested" in res["diagnostics"]["casscf"]["reason"]
    methods = [c["selection_method"] for c in res["candidates"]]
    assert "mp2_natural_orbital" in methods
    assert "canonical_frontier" in methods
    rec = res["recommended"]
    assert rec["recommended"] is True
    assert rec["ncas"] == 4 and rec["nelecas"] == 4
    assert len(rec["selected_mo_indices"]) == 4
    assert len(set(rec["selected_mo_indices"])) == 4
    assert res["suggested_active_space"]["selection_method"] == rec["selection_method"]
    assert len(res["active_space_policy_hash"]) == 64
    assert res["active_space_policy_hash"] == res["provenance"]["active_space_policy_hash"]
    # Deterministic across repeated runs.
    res2 = run_active_space_selection(spec)
    assert res2["active_space_policy_hash"] == res["active_space_policy_hash"]
    assert [c["selected_mo_indices"] for c in res2["candidates"]] == [c["selected_mo_indices"] for c in res["candidates"]]


def test_active_space_workbench_defaults_and_refusals(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    # H2O default selection chooses ncas=4, nelecas=4; no explicit target.
    spec = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {
            "formula": "H2O", "charge": 0, "spin": 0,
            "geometry": {"format": "atom", "data": "O 0 0 0; H 0 0.757 0.586; H 0 -0.757 0.586"},
        },
        "method": {"driver": "rhf", "basis": "sto-3g"},
    }
    res = run_active_space_selection(spec)
    assert res["success"] is True, res
    assert res["recommended"]["ncas"] == 4
    assert res["recommended"]["nelecas"] == 4
    # Open-shell spin parity respected (OH radical: 9 electrons, spin 1).
    oh = run_active_space_selection({
        "schema": "kubona.chemistry.problem/v1",
        "system": {
            "formula": "OH", "charge": 0, "spin": 1,
            "geometry": {"format": "atom", "data": "O 0 0 0; H 0 0 0.97"},
        },
        "method": {"driver": "rohf", "basis": "sto-3g"},
    })
    assert oh["success"] is True, oh
    assert (oh["recommended"]["nelecas"] - 1) % 2 == 0
    assert oh["diagnostics"]["mp2_natural_orbitals"]["available"] is False
    # Bad basis refuses before any solver.
    bad = run_active_space_selection({
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.74"}},
        "method": {"driver": "rhf", "basis": "made-up"},
    })
    assert bad["success"] is False and bad["error_code"] == "unsupported_basis"
    # Requested invalid size refuses structurally.
    too_big = run_active_space_selection({
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.74"}},
        "method": {"driver": "rhf", "basis": "sto-3g"},
        "target_ncas": 99,
    })
    assert too_big["success"] is False and too_big["error_code"] == "unsupported_active_space"


def test_avas_candidate_matches_target_or_reports_mismatch(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    n2 = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "N2", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "N 0 0 0; N 0 0 1.1"}},
        "method": {"driver": "rhf", "basis": "sto-3g"},
        "ncas": 6, "nelecas": 8, "avas_labels": "N 2p", "avas_threshold": 0.3,
    }
    res = run_active_space_selection(n2)
    assert res["success"] is True, res
    assert res["diagnostics"]["avas"]["available"] is True
    assert res["diagnostics"]["avas"]["avas_ncas"] == 6
    assert res["diagnostics"]["avas"]["avas_nelecas"] == 8
    avas = [c for c in res["candidates"] if c["selection_method"] == "avas"]
    assert len(avas) == 1
    assert len(avas[0]["selected_mo_indices"]) == 6
    assert avas[0]["avas_labels"] == "N 2p"
    assert res["recommended"]["selection_method"] == "avas"
    # Mismatched target size reports diagnostic unavailability instead of substituting.
    mismatched = dict(n2, ncas=4, nelecas=4)
    res2 = run_active_space_selection(mismatched)
    assert res2["success"] is True, res2
    assert res2["diagnostics"]["avas"]["available"] is False
    assert "!= target CAS(4,4)" in res2["diagnostics"]["avas"]["reason"]
    assert not any(c["selection_method"] == "avas" for c in res2["candidates"])


def test_boys_localized_and_casscf_candidates_are_real_and_deterministic(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    spec = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2O", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "O 0 0 0; H 0 0.757 0.586; H 0 -0.757 0.586"}},
        "method": {"driver": "rhf", "basis": "sto-3g"},
        "ncas": 4, "nelecas": 4, "include_casscf": True,
    }
    res = run_active_space_selection(spec)
    assert res["success"] is True, res
    assert res["diagnostics"]["boys_localized"]["available"] is True
    assert res["diagnostics"]["casscf"]["available"] is True
    assert res["diagnostics"]["casscf"]["converged"] is True
    assert res["diagnostics"]["casscf"]["casscf_energy_hartree"] < 0
    methods = [c["selection_method"] for c in res["candidates"]]
    assert "boys_localized_frontier" in methods
    assert "casscf_optimized" in methods
    boys = next(c for c in res["candidates"] if c["selection_method"] == "boys_localized_frontier")
    casscf = next(c for c in res["candidates"] if c["selection_method"] == "casscf_optimized")
    assert len(boys["selected_mo_indices"]) == 4 and len(set(boys["selected_mo_indices"])) == 4
    assert boys["localized_mo_coeff_sha256"] and len(boys["localized_mo_coeff_sha256"]) == 64
    assert len(casscf["selected_mo_indices"]) == 4 and len(set(casscf["selected_mo_indices"])) == 4
    assert casscf["casscf_converged"] is True and casscf["casscf_energy_hartree"] < 0
    assert len(casscf["natural_occupations"]) == 4
    assert 0.0 <= min(casscf["natural_occupations"]) and max(casscf["natural_occupations"]) <= 2.0 + 1e-6
    assert sum(casscf["natural_occupations"]) == pytest.approx(4.0, abs=1e-5)
    assert casscf["casscf_invariants_sha256"] and len(casscf["casscf_invariants_sha256"]) == 64
    res2 = run_active_space_selection(spec)
    assert [(c["selection_method"], c["selected_mo_indices"], c.get("localized_mo_coeff_sha256"), c.get("casscf_invariants_sha256")) for c in res2["candidates"]] == [
        (c["selection_method"], c["selected_mo_indices"], c.get("localized_mo_coeff_sha256"), c.get("casscf_invariants_sha256")) for c in res["candidates"]
    ]
    # Open-shell ROHF: CASSCF candidate is real/deterministic; Boys stays closed-shell-only.
    oh = run_active_space_selection({
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "OH", "charge": 0, "spin": 1,
                   "geometry": {"format": "atom", "data": "O 0 0 0; H 0 0 0.97"}},
        "method": {"driver": "rohf", "basis": "sto-3g"},
        "ncas": 3, "nelecas": 3, "include_casscf": True,
    })
    assert oh["success"] is True, oh
    assert oh["diagnostics"]["boys_localized"]["available"] is False
    assert "closed-shell" in oh["diagnostics"]["boys_localized"]["reason"]
    assert oh["diagnostics"]["casscf"]["available"] is True
    assert oh["diagnostics"]["casscf"]["converged"] is True
    assert oh["diagnostics"]["casscf"]["reference_driver"] == "rohf"
    assert oh["diagnostics"]["casscf"]["casscf_energy_hartree"] < oh["diagnostics"]["scf_energy_hartree"]
    oh_casscf = next(c for c in oh["candidates"] if c["selection_method"] == "casscf_optimized")
    assert oh_casscf["casscf_converged"] is True
    assert len(oh_casscf["selected_mo_indices"]) == 3 and len(set(oh_casscf["selected_mo_indices"])) == 3
    assert len(oh_casscf["natural_occupations"]) == 3
    assert sum(oh_casscf["natural_occupations"]) == pytest.approx(3.0, abs=1e-5)
    assert all(0.0 <= x <= 2.0 + 1e-6 for x in oh_casscf["natural_occupations"])
    assert oh_casscf["casscf_invariants_sha256"] and len(oh_casscf["casscf_invariants_sha256"]) == 64
    assert sum(1 for c in oh["candidates"] if c["selection_method"] == "casscf_optimized") == 1
    oh_repeat = run_active_space_selection({
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "OH", "charge": 0, "spin": 1,
                   "geometry": {"format": "atom", "data": "O 0 0 0; H 0 0 0.97"}},
        "method": {"driver": "rohf", "basis": "sto-3g"},
        "ncas": 3, "nelecas": 3, "include_casscf": True,
    })
    assert oh_repeat["success"] is True
    assert oh_repeat["diagnostics"]["casscf"]["casscf_invariants_sha256"] == oh["diagnostics"]["casscf"]["casscf_invariants_sha256"]
    # Electron-count parity mismatch is refused by the CASSCF candidate helper.
    from pyscf import gto, scf
    from kubona.chemistry.active_space import _casscf_candidate
    mol = gto.M(atom="O 0 0 0; H 0 0 0.97", basis="sto-3g", charge=0, spin=1, verbose=0)
    mf = scf.ROHF(mol)
    mf.verbose = 0
    mf.kernel()
    cand, diag = _casscf_candidate(mf, int(mol.nao_nr()), int(mol.nelectron), 1, 2, 2)
    assert cand is None and diag["available"] is False
    assert "parity" in diag["reason"]


def test_active_space_orbital_grid_view_real_amplitudes_and_refusals(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    import numpy as np
    from pyscf import gto, scf
    from kubona.chemistry.units import ANGSTROM_TO_BOHR

    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    spec = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2O", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "O 0 0 0; H 0.757 0.586 0; H -0.757 0.586 0",
                                "units": "angstrom"}},
        "method": {"driver": "rhf", "basis": "sto-3g", "active_space": {"ncas": 4, "nelecas": 4}},
        "include_orbital_grid": True, "orbital_grid_dim": 5, "orbital_index": 3,
    }
    res = run_active_space_selection(spec)
    assert res["success"] is True, res
    view = res["orbital_view"]
    assert view["orbital_index"] == 3 and view["grid_shape"] == [5, 5, 5]
    assert view["grid_points"] == 125 and len(view["values_normalized"]) == 125
    assert view["occupied"] is True and view["orbital_occupation"] == pytest.approx(2.0)
    assert view["orbital_energy_hartree"] == pytest.approx(
        res["diagnostics"]["orbital_energies_hartree"][3], abs=1e-8)
    assert view["normalized_by_max_abs"] is True and view["max_abs_amplitude"] > 0
    assert max(view["values_normalized"]) == pytest.approx(1.0, abs=1e-6)
    assert min(view["values_normalized"]) >= -1.0
    assert len(set(view["values_normalized"])) > 10  # real spatially varying MO, not constant
    # Independently re-evaluate one boundary grid point with PySCF and verify the stored normalized value.
    mol = gto.M(atom=spec["system"]["geometry"]["data"], basis="sto-3g", charge=0, spin=0, verbose=0)
    mf = scf.RHF(mol)
    mf.conv_tol = 1e-10
    mf.kernel()
    origin = np.asarray(view["origin_angstrom"], dtype=float)
    spacing = np.asarray(view["spacing_angstrom"], dtype=float)
    point_ang = origin + np.asarray([4, 2, 1], dtype=float) * spacing
    ao = np.asarray(mol.eval_gto("GTOval_sph", (point_ang * ANGSTROM_TO_BOHR).reshape(1, 3)), dtype=float)
    raw = float((ao @ np.asarray(mf.mo_coeff)[:, 3]).reshape(-1)[0])
    idx = int(np.ravel_multi_index((4, 2, 1), (5, 5, 5)))
    assert raw / view["max_abs_amplitude"] == pytest.approx(view["values_normalized"][idx], abs=2e-6)
    assert "payload_active_space_diagnostics" in {a["kind"] for a in res["artifact_manifest"]}
    # Default without include_orbital_grid adds no orbital_view; invalid index/dim refuse.
    plain = run_active_space_selection({k: v for k, v in spec.items()
                                        if k not in ("include_orbital_grid", "orbital_grid_dim", "orbital_index")})
    assert plain["success"] is True and "orbital_view" not in plain
    bad_index = run_active_space_selection({**spec, "orbital_index": 99})
    assert bad_index["success"] is False and bad_index["error_code"] == "invalid_problem"
    bad_dim = run_active_space_selection({**spec, "orbital_grid_dim": 13})
    assert bad_dim["success"] is False and bad_dim["error_code"] == "invalid_problem"
    bad_bool = run_active_space_selection({**spec, "orbital_index": True})
    assert bad_bool["success"] is False and bad_bool["error_code"] == "invalid_problem"
