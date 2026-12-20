"""C2.6 fragment active-space embedding tests."""

from __future__ import annotations

import pytest

from kubona.chemistry import run_fragment_embedding


def _assert_nested_close(actual, expected, *, abs_tol=1e-7):
    if isinstance(actual, dict) and isinstance(expected, dict):
        assert set(actual) == set(expected)
        for key in actual:
            _assert_nested_close(actual[key], expected[key], abs_tol=abs_tol)
    elif isinstance(actual, list) and isinstance(expected, list):
        assert len(actual) == len(expected)
        for a, b in zip(actual, expected):
            _assert_nested_close(a, b, abs_tol=abs_tol)
    elif isinstance(actual, bool) or isinstance(expected, bool) or actual is None or expected is None or isinstance(actual, str) or isinstance(expected, str):
        assert actual == expected
    elif isinstance(actual, (int, float)) and isinstance(expected, (int, float)):
        assert actual == pytest.approx(expected, abs=abs_tol)
    else:
        assert actual == expected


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


def test_dmet_oneshot_fci_embedding_on_water_and_exact_h2(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    water = _water(embedding_scheme="dmet_oneshot")
    res = run_fragment_embedding(water)
    assert res["success"] is True, res
    assert res["kind"] == "embedding_offline"
    assert res["embedding_scheme"] == "dmet_oneshot_fci_v1"
    assert res["solver"] == "exact_fci_impurity"
    assert res["evidence_class"] == "dmet_oneshot_fci"
    assert res["dmet"]["mode"] == "one_shot"
    assert res["dmet"]["n_fragment_orbitals"] == 2
    assert res["dmet"]["n_bath_orbitals"] == 2
    assert res["dmet"]["n_core_orbitals"] == 3
    assert res["dmet"]["n_impurity_orbitals"] == 4
    assert res["dmet"]["impurity_electrons"] == 4
    assert res["selected_orbitals"]["bath_occupations"] == [
        pytest.approx(0.5504390944, abs=1e-6), pytest.approx(0.5762176996, abs=1e-6)
    ]
    assert res["fragment_energy_hartree"] == pytest.approx(res["dmet"]["impurity_energy_hartree"])
    assert res["fragment_energy_hartree"] < res["dmet"]["rhf_energy_hartree"]
    assert res["full_system_fci_energy_hartree"] is not None
    assert res["delta_vs_full_fci_mha"] <= 15.0
    assert res["canonical_active_space_energy_hartree"] is not None
    assert res["delta_vs_canonical_mha"] >= 0.0
    assert res["measured"] is False and res["hardware"] is False and res["claimable"] is False
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert "one-shot" in res["limitations"].lower()
    # H2 split into one atomic fragment recovers exact full-system FCI.
    h2 = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414"}},
        "method": {"driver": "rhf", "basis": "sto-3g"},
        "fragment_atoms": [0],
        "embedding_scheme": "dmet",
    }
    h2res = run_fragment_embedding(h2)
    assert h2res["success"] is True, h2res
    assert h2res["dmet"]["n_bath_orbitals"] == 1 and h2res["dmet"]["n_impurity_orbitals"] == 2
    assert h2res["fragment_energy_hartree"] == pytest.approx(h2res["full_system_fci_energy_hartree"], abs=1e-8)
    assert h2res["delta_vs_full_fci_mha"] < 1e-6
    # Refusals: solvent DMET and unknown scheme/solver refuse; open-shell DMET is supported.
    solv = dict(h2)
    solv["method"] = {"driver": "rhf", "basis": "sto-3g", "solvent": "water"}
    assert run_fragment_embedding(solv)["error_code"] == "unsupported_input"
    oh = dict(h2)
    oh["system"] = {"formula": "OH", "charge": 0, "spin": 1,
                    "geometry": {"format": "atom", "data": "O 0 0 0; H 0 0 0.97"}}
    oh_dmet = run_fragment_embedding(oh)
    assert oh_dmet["success"] is True, oh_dmet
    assert oh_dmet["spin"] == 1 and oh_dmet["reference_method"] == "rohf"
    assert oh_dmet["evidence_class"] == "dmet_oneshot_fci_open_shell"
    assert oh_dmet["embedding_scheme"] == "dmet_oneshot_fci_open_shell_v1"
    assert oh_dmet["solver"] == "exact_fci_impurity"
    assert oh_dmet["full_system_fci_energy_hartree"] is not None
    assert oh_dmet["delta_vs_full_fci_mha"] < 10.0
    assert oh_dmet["energy"] < oh_dmet["dmet"]["reference_energy_hartree"]
    badscheme = _water(embedding_scheme="not-a-scheme")
    assert run_fragment_embedding(badscheme)["error_code"] == "unsupported_method"
    badsolver = _water(solver="not-a-solver")
    assert run_fragment_embedding(badsolver)["error_code"] == "unsupported_method"


def test_ccsd_active_space_fragment_embedding(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    res = run_fragment_embedding(_water(solver="ccsd"))
    assert res["success"] is True, res
    assert res["embedding_scheme"] == "fragment_boys_localized_active_space_ccsd_v1"
    assert res["solver"] == "ccsd_active_space_frozen_environment"
    assert res["fragment_ccsd_energy_hartree"] is not None
    assert res["fragment_ccsd_correlation_hartree"] is not None
    assert res["fragment_ccsd_correlation_hartree"] < 0.0
    assert res["fragment_energy_hartree"] == pytest.approx(res["fragment_ccsd_energy_hartree"])
    assert res["fragment_casci_energy_hartree"] is not None
    assert abs(res["fragment_energy_hartree"] - res["fragment_casci_energy_hartree"]) * 1000.0 < 1.0
    assert res["canonical_active_space_energy_hartree"] is not None
    assert res["full_system_fci_energy_hartree"] is not None
    assert res["measured"] is False and res["claimable"] is False
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert "ccsd" in res["evidence_class"].lower() or "embedding" in res["evidence_class"].lower()


def test_dmet_ccsd_impurity_and_self_consistent_modes(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    pytest.importorskip("scipy")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    water = _water()
    one_fci = run_fragment_embedding({**water, "embedding_scheme": "dmet", "impurity_solver": "fci"})
    one_ccsd = run_fragment_embedding({**water, "embedding_scheme": "dmet", "impurity_solver": "ccsd"})
    assert one_fci["success"] and one_ccsd["success"], (one_fci, one_ccsd)
    assert one_ccsd["embedding_scheme"] == "dmet_one_shot_ccsd_v1"
    assert one_ccsd["dmet"]["mode"] == "one_shot"
    assert one_ccsd["dmet"]["impurity_solver"] == "ccsd_impurity"
    assert one_ccsd["dmet"]["impurity_ccsd_converged"] is True
    assert one_ccsd["dmet"]["impurity_correlation_energy_hartree"] < 0.0
    assert one_ccsd["dmet"]["impurity_hf_energy_hartree"] is not None
    assert abs(one_ccsd["fragment_energy_hartree"] - one_fci["fragment_energy_hartree"]) * 1000.0 < 1.0
    assert one_ccsd["evidence_class"] == "dmet_one_shot_ccsd"

    sc_fci = run_fragment_embedding({**water, "embedding_scheme": "dmet_self_consistent_fci"})
    sc_ccsd = run_fragment_embedding({**water, "embedding_scheme": "dmet_self_consistent_ccsd"})
    for res, scheme, solver, evidence in (
        (sc_fci, "dmet_self_consistent_fci_v1", "exact_fci_impurity", "dmet_self_consistent_fci"),
        (sc_ccsd, "dmet_self_consistent_ccsd_v1", "ccsd_impurity", "dmet_self_consistent_ccsd"),
    ):
        assert res["success"] is True, res
        assert res["embedding_scheme"] == scheme and res["solver"] == solver
        assert res["evidence_class"] == evidence
        assert res["dmet"]["mode"] == "self_consistent"
        sc = res["dmet"]["self_consistency"]
        assert sc["converged"] is True
        assert sc["residual_frobenius"] <= res["dmet"]["self_consistency"]["tolerance"]
        assert len(sc["correlation_potential_fragment_hartree"]) == 2
        assert len(sc["fragment_global_spin_1rdm"]) == 2
        assert sc["evaluations"] >= 2
        assert res["full_system_fci_energy_hartree"] is not None
        assert res["delta_vs_full_fci_mha"] >= 0.0
        assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    # Self-consistency is a modest correction to the one-shot DMET energy.
    assert abs(sc_fci["fragment_energy_hartree"] - one_fci["fragment_energy_hartree"]) * 1000.0 < 2.0
    assert abs(sc_ccsd["fragment_energy_hartree"] - one_ccsd["fragment_energy_hartree"]) * 1000.0 < 2.0

    # Refusals: invalid mode/solver; self-consistent fragment AO cap.
    assert run_fragment_embedding({**water, "embedding_scheme": "dmet", "dmet_mode": "bogus"})["error_code"] == "invalid_problem"
    assert run_fragment_embedding({**water, "embedding_scheme": "dmet", "impurity_solver": "bogus"})["error_code"] == "invalid_problem"
    big_fragment = _water(fragment_atoms=[0], embedding_scheme="dmet_self_consistent_fci")
    out = run_fragment_embedding(big_fragment)
    assert out["success"] is False and out["error_code"] == "unsupported_active_space"


def test_dmet_multifragment_closed_shell_one_shot_and_self_consistent(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    h2 = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414"}},
        "method": {"driver": "rhf", "basis": "sto-3g"},
        "fragment_groups": [[0], [1]],
    }
    fci = run_fragment_embedding({**h2, "embedding_scheme": "dmet", "dmet_mode": "one_shot", "impurity_solver": "fci"})
    assert fci["success"] is True, fci
    assert fci["n_fragments"] == 2 and fci["fragment_groups"] == [[0], [1]]
    assert fci["embedding_scheme"] == "dmet_multifragment_one_shot_fci_v1"
    assert fci["evidence_class"] == "dmet_multifragment_one_shot_fci"
    assert fci["dmet"]["energy_expression"] == "democratic_interacting_bath_eq28"
    assert len(fci["dmet"]["fragments"]) == 2
    assert fci["total_energy_hartree"] == fci["fragment_energy_hartree"] == fci["energy"]
    assert fci["full_system_fci_energy_hartree"] is not None
    assert abs(fci["total_energy_hartree"] - fci["full_system_fci_energy_hartree"]) < 1e-7
    assert fci["delta_vs_full_fci_mha"] < 1e-5
    assert all(fr["fragment_energy_hartree"] < 0.0 for fr in fci["dmet"]["fragments"])
    assert sum(fr["fragment_energy_hartree"] for fr in fci["dmet"]["fragments"]) + 0.7137539936876182 == pytest.approx(
        fci["total_energy_hartree"], abs=1e-8)
    assert fci["provenance_schema"] == "kubona.chemistry.provenance/v1"

    ccsd = run_fragment_embedding({**h2, "embedding_scheme": "dmet", "dmet_mode": "one_shot", "impurity_solver": "ccsd"})
    assert ccsd["success"] is True, ccsd
    assert ccsd["embedding_scheme"] == "dmet_multifragment_one_shot_ccsd_v1"
    assert ccsd["dmet"]["impurity_solver"] == "ccsd_impurity"
    assert abs(ccsd["total_energy_hartree"] - ccsd["full_system_fci_energy_hartree"]) < 1e-6

    sc = run_fragment_embedding({**h2, "embedding_scheme": "dmet", "dmet_mode": "self_consistent", "impurity_solver": "fci"})
    assert sc["success"] is True, sc
    assert sc["embedding_scheme"] == "dmet_multifragment_self_consistent_fci_v1"
    assert sc["dmet"]["self_consistency"]["converged"] is True
    assert sc["dmet"]["self_consistency"]["residual_frobenius"] <= sc["dmet"]["self_consistency"]["tolerance"]
    assert len(sc["dmet"]["self_consistency"]["correlation_potentials_fragment_hartree"]) == 2
    assert sc["dmet"]["self_consistency"]["n_parameters"] == 2
    assert abs(sc["total_energy_hartree"] - sc["full_system_fci_energy_hartree"]) < 1e-7

    water = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2O", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "O 0 0 0; H 0.757 0.586 0; H -0.757 0.586 0"}},
        "method": {"driver": "rhf", "basis": "sto-3g"},
        "fragment_groups": [[0], [1], [2]],
    }
    w1 = run_fragment_embedding({**water, "embedding_scheme": "dmet", "dmet_mode": "one_shot", "impurity_solver": "fci"})
    assert w1["success"] is True, w1
    assert w1["n_fragments"] == 3 and len(w1["dmet"]["fragments"]) == 3
    assert w1["total_energy_hartree"] < w1["dmet"]["rhf_energy_hartree"] - 0.01
    assert 0.0 < w1["delta_vs_full_fci_mha"] < 15.0
    full = run_fragment_embedding({**water, "fragment_groups": [[0, 1, 2]],
                                   "embedding_scheme": "dmet", "dmet_mode": "one_shot", "impurity_solver": "fci"})
    assert full["success"] is True, full
    assert full["n_fragments"] == 1
    assert abs(full["total_energy_hartree"] - full["full_system_fci_energy_hartree"]) < 1e-5
    full_cc = run_fragment_embedding({**water, "fragment_groups": [[0, 1, 2]],
                                      "embedding_scheme": "dmet", "dmet_mode": "one_shot", "impurity_solver": "ccsd"})
    assert full_cc["success"] is True, full_cc
    assert abs(full_cc["total_energy_hartree"] - full_cc["full_system_fci_energy_hartree"]) * 1000.0 < 1.0

    # Refusals fail closed: incomplete/overlapping/out-of-range partitions,
    # malformed groups, and self-consistent per-fragment AO cap.
    for bad_groups in ([[0], [2]], [[0, 1], [1, 2]], [[0], [3]], [], [[0], "x"]):
        out = run_fragment_embedding({**water, "fragment_groups": bad_groups,
                                      "embedding_scheme": "dmet"})
        assert out["success"] is False and out["error_code"] == "invalid_problem", (bad_groups, out)
    cap = run_fragment_embedding({**water, "embedding_scheme": "dmet",
                                  "dmet_mode": "self_consistent", "impurity_solver": "fci"})
    assert cap["success"] is False and cap["error_code"] == "unsupported_active_space"


def _open_shell_spec(atom, *, spin, charge=0, driver="rohf", **extra):
    spec = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "open-shell", "charge": charge, "spin": spin,
                   "geometry": {"format": "atom", "data": atom, "units": "angstrom"}},
        "method": {"driver": driver, "basis": "sto-3g"},
        "embedding_scheme": "dmet",
    }
    spec.update(extra)
    return spec


def test_dmet_open_shell_single_fragment_one_shot_and_self_consistent(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    oh = _open_shell_spec("O 0 0 0; H 0 0 0.97", spin=1, fragment_atoms=[1])

    oneshot = run_fragment_embedding({**oh, "dmet_mode": "one_shot", "impurity_solver": "fci"})
    assert oneshot["success"] is True, oneshot
    assert oneshot["spin"] == 1 and oneshot["reference_method"] == "rohf"
    assert oneshot["embedding_scheme"] == "dmet_oneshot_fci_open_shell_v1"
    assert oneshot["evidence_class"] == "dmet_oneshot_fci_open_shell"
    assert oneshot["solver"] == "exact_fci_impurity"
    assert oneshot["dmet"]["impurity_solver"] == "exact_spin_orbital_fci_impurity"
    assert oneshot["dmet"]["impurity_determinant_dim"] == 4
    assert oneshot["dmet"]["n_spin_orbitals"] == 4
    assert oneshot["dmet"]["rhf_energy_hartree"] == pytest.approx(oneshot["dmet"]["reference_energy_hartree"])
    assert oneshot["dmet"]["spin_squared"] == pytest.approx(0.75, abs=1e-3)
    assert oneshot["energy"] < oneshot["dmet"]["reference_energy_hartree"]
    assert oneshot["full_system_fci_energy_hartree"] is not None
    assert 0.0 < oneshot["delta_vs_full_fci_mha"] < 10.0
    sel = oneshot["selected_orbitals"]["spin_resolved"]
    assert sel["alpha"]["n_core_orbitals"] == 4 and sel["beta"]["n_core_orbitals"] == 3
    assert sel["alpha"]["n_bath_orbitals"] == 1 and sel["beta"]["n_bath_orbitals"] == 1
    assert sel["alpha"]["n_fragment_electrons"] == 1 and sel["beta"]["n_fragment_electrons"] == 1
    assert sel["alpha"]["bath_occupations"] == [pytest.approx(0.5549746556, abs=1e-6)]
    assert sel["beta"]["bath_occupations"] == [pytest.approx(0.5549746556, abs=1e-6)]
    assert oneshot["provenance_schema"] == "kubona.chemistry.provenance/v1"
    # Deterministic replay within chemistry tolerance.
    repeat = run_fragment_embedding({**oh, "dmet_mode": "one_shot", "impurity_solver": "fci"})
    assert repeat["success"] is True
    assert repeat["energy"] == pytest.approx(oneshot["energy"], abs=1e-9)
    _assert_nested_close(repeat["selected_orbitals"]["spin_resolved"], sel, abs_tol=1e-8)

    sc = run_fragment_embedding({**oh, "dmet_mode": "self_consistent", "impurity_solver": "fci"})
    assert sc["success"] is True, sc
    assert sc["embedding_scheme"] == "dmet_self_consistent_fci_open_shell_v1"
    assert sc["evidence_class"] == "dmet_self_consistent_fci_open_shell"
    meta = sc["dmet"]["self_consistency"]
    assert meta["converged"] is True and meta["optimizer_success"] is True
    assert meta["residual_frobenius"] <= meta["tolerance"]
    assert meta["n_parameters"] == 2
    assert len(meta["correlation_potential_fragment_hartree_alpha"]) == 1
    assert len(meta["correlation_potential_fragment_hartree_beta"]) == 1
    assert meta["correlation_potential_fragment_hartree_alpha"][0][0] != pytest.approx(0.0, abs=1e-5)
    assert meta["correlation_potential_fragment_hartree_beta"][0][0] != pytest.approx(0.0, abs=1e-5)
    for sp in ("alpha", "beta"):
        glob_rdm = meta[f"fragment_global_spin_1rdm_{sp}"][0][0]
        imp_rdm = meta[f"fragment_impurity_spin_1rdm_{sp}"][0][0]
        assert abs(glob_rdm - imp_rdm) <= meta["tolerance"] * 0.2
    assert abs(sc["energy"] - oneshot["energy"]) * 1000.0 < 1.0
    assert sc["delta_vs_full_fci_mha"] < 10.0
    assert sc["provenance_schema"] == "kubona.chemistry.provenance/v1"

    # UHF reference selects a lower broken-symmetry mean-field and reaches a similar embedded energy.
    uhf = run_fragment_embedding(_open_shell_spec(
        "O 0 0 0; H 0 0 0.97", spin=1, driver="uhf", fragment_atoms=[1], dmet_mode="one_shot",
    ))
    assert uhf["success"] is True, uhf
    assert uhf["reference_method"] == "uhf"
    assert uhf["dmet"]["reference_energy_hartree"] < oneshot["dmet"]["reference_energy_hartree"]
    assert uhf["delta_vs_full_fci_mha"] < 10.0

    # Spin=2 (O2) exercises differing alpha/beta bath/core dimensions and a larger FCI space.
    o2 = run_fragment_embedding(_open_shell_spec(
        "O 0 0 0; O 0 0 1.21", spin=2, fragment_atoms=[0], dmet_mode="one_shot",
    ))
    assert o2["success"] is True, o2
    assert o2["spin"] == 2 and o2["dmet"]["impurity_determinant_dim"] == 336
    o2_sel = o2["selected_orbitals"]["spin_resolved"]
    assert o2_sel["alpha"]["n_bath_orbitals"] == 1 and o2_sel["beta"]["n_bath_orbitals"] == 3
    assert o2_sel["alpha"]["n_core_orbitals"] == 4 and o2_sel["beta"]["n_core_orbitals"] == 2
    assert o2["energy"] < o2["dmet"]["reference_energy_hartree"]
    assert 0.0 < o2["delta_vs_full_fci_mha"] < 15.0

    # Generalized spin-orbital CCSD impurity (one-shot and self-consistent).
    ccsd = run_fragment_embedding(_open_shell_spec(
        "O 0 0 0; H 0 0 0.97", spin=1, fragment_atoms=[1], dmet_mode="one_shot", impurity_solver="ccsd",
    ))
    assert ccsd["success"] is True, ccsd
    assert ccsd["embedding_scheme"] == "dmet_oneshot_ccsd_open_shell_v1"
    assert ccsd["evidence_class"] == "dmet_oneshot_ccsd_open_shell"
    assert ccsd["solver"] == "spin_orbital_ccsd_impurity"
    assert ccsd["dmet"]["impurity_solver"] == "spin_orbital_ccsd_impurity"
    assert ccsd["dmet"]["impurity_ccsd_converged"] is True
    assert ccsd["dmet"]["impurity_fci_converged"] is None
    assert ccsd["dmet"]["impurity_hf_energy_hartree"] is not None
    assert ccsd["dmet"]["impurity_correlation_energy_hartree"] < 0.0
    assert ccsd["dmet"]["impurity_hf_energy_hartree"] + ccsd["dmet"]["impurity_correlation_energy_hartree"] == pytest.approx(
        ccsd["energy"], abs=1e-8)
    # The two-electron OH impurity is exactly represented by CCSD and reproduces FCI.
    assert ccsd["energy"] == pytest.approx(oneshot["energy"], abs=1e-8)
    assert 0.0 < ccsd["delta_vs_full_fci_mha"] < 10.0
    ccsd_sc = run_fragment_embedding(_open_shell_spec(
        "O 0 0 0; H 0 0 0.97", spin=1, fragment_atoms=[1], dmet_mode="self_consistent", impurity_solver="ccsd",
    ))
    assert ccsd_sc["success"] is True, ccsd_sc
    assert ccsd_sc["embedding_scheme"] == "dmet_self_consistent_ccsd_open_shell_v1"
    assert ccsd_sc["evidence_class"] == "dmet_self_consistent_ccsd_open_shell"
    assert ccsd_sc["solver"] == "spin_orbital_ccsd_impurity"
    ccsd_sc_meta = ccsd_sc["dmet"]["self_consistency"]
    assert ccsd_sc_meta["converged"] is True and ccsd_sc_meta["optimizer_success"] is True
    assert ccsd_sc_meta["residual_frobenius"] <= ccsd_sc_meta["tolerance"]
    assert abs(ccsd_sc["energy"] - ccsd["energy"]) * 1000.0 < 1.5
    assert ccsd_sc["delta_vs_full_fci_mha"] < 15.0
    assert ccsd_sc["provenance_schema"] == "kubona.chemistry.provenance/v1"

    # Refusals: invalid open-shell solver, solvent DMET, self-consistent fragment cap.
    assert run_fragment_embedding(_open_shell_spec(
        "O 0 0 0; H 0 0 0.97", spin=1, fragment_atoms=[1], impurity_solver="bogus",
    ))["error_code"] == "invalid_problem"
    assert run_fragment_embedding(_open_shell_spec(
        "O 0 0 0; H 0 0 0.97", spin=1, fragment_atoms=[1],
        method={"driver": "rohf", "basis": "sto-3g", "solvent": "water"},
    ))["error_code"] == "unsupported_input"
    cap = run_fragment_embedding(_open_shell_spec(
        "O 0 0 0; O 0 0 1.21", spin=2, fragment_atoms=[0], dmet_mode="self_consistent",
    ))
    assert cap["success"] is False and cap["error_code"] == "unsupported_active_space"


def test_dmet_open_shell_multifragment_one_shot_and_self_consistent(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    from pyscf import gto

    h3 = _open_shell_spec(
        "H 0 0 0; H 0 0 1.0; H 0 0 2.5", spin=1,
        fragment_groups=[[0], [1], [2]], dmet_mode="one_shot",
    )
    res = run_fragment_embedding(h3)
    assert res["success"] is True, res
    assert res["embedding_scheme"] == "dmet_multifragment_oneshot_fci_open_shell_v1"
    assert res["evidence_class"] == "dmet_multifragment_oneshot_fci_open_shell"
    assert res["n_fragments"] == 3 and res["fragment_groups"] == [[0], [1], [2]]
    assert res["spin"] == 1 and res["reference_method"] == "rohf"
    assert res["dmet"]["energy_expression"] == "democratic_eq28_spin_resolved"
    assert len(res["dmet"]["fragments"]) == 3
    assert all(fr["fragment_energy_hartree"] < 0.0 for fr in res["dmet"]["fragments"])
    assert all(fr["impurity_determinant_dim"] == 4 for fr in res["dmet"]["fragments"])
    enuc = float(gto.M(atom="H 0 0 0; H 0 0 1.0; H 0 0 2.5", basis="sto-3g", charge=0, spin=1, verbose=0).energy_nuc())
    assert sum(fr["fragment_energy_hartree"] for fr in res["dmet"]["fragments"]) + enuc == pytest.approx(
        res["total_energy_hartree"], abs=1e-9)
    assert res["total_energy_hartree"] == res["fragment_energy_hartree"] == res["energy"]
    assert res["full_system_fci_energy_hartree"] is not None
    assert 0.0 < res["delta_vs_full_fci_mha"] < 2.0
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"

    # Complete single-group partition [[0, 1]] (OH) reproduces the full FCI limit.
    oh_full = run_fragment_embedding(_open_shell_spec(
        "O 0 0 0; H 0 0 0.97", spin=1, fragment_groups=[[0, 1]], dmet_mode="one_shot",
    ))
    assert oh_full["success"] is True, oh_full
    assert oh_full["n_fragments"] == 1 and oh_full["fragment_groups"] == [[0, 1]]
    assert oh_full["full_system_fci_energy_hartree"] is not None
    assert abs(oh_full["total_energy_hartree"] - oh_full["full_system_fci_energy_hartree"]) < 1e-6
    assert oh_full["delta_vs_full_fci_mha"] < 1e-3

    # H2+ with two one-AO fragments: one-shot and self-consistent multi-fragment.
    h2p = _open_shell_spec("H 0 0 0; H 0 0 1.06", spin=1, charge=1, fragment_groups=[[0], [1]])
    one = run_fragment_embedding({**h2p, "dmet_mode": "one_shot"})
    assert one["success"] is True, one
    assert abs(one["total_energy_hartree"] - one["full_system_fci_energy_hartree"]) < 1e-8
    sc = run_fragment_embedding({**h2p, "dmet_mode": "self_consistent"})
    assert sc["success"] is True, sc
    assert sc["embedding_scheme"] == "dmet_multifragment_self_consistent_fci_open_shell_v1"
    meta = sc["dmet"]["self_consistency"]
    assert meta["converged"] is True and meta["optimizer_success"] is True
    assert meta["residual_frobenius"] <= meta["tolerance"]
    assert meta["n_parameters"] == 4
    assert len(meta["correlation_potentials_fragment_hartree_alpha"]) == 2
    assert len(meta["correlation_potentials_fragment_hartree_beta"]) == 2
    assert len(meta["fragment_global_spin_1rdms_alpha"]) == 2
    assert len(meta["fragment_impurity_spin_1rdms_beta"]) == 2
    assert abs(sc["total_energy_hartree"] - sc["full_system_fci_energy_hartree"]) < 1e-8
    assert abs(sc["total_energy_hartree"] - one["total_energy_hartree"]) < 1e-8
    assert sc["provenance_schema"] == "kubona.chemistry.provenance/v1"

    # Multi-fragment generalized spin-orbital CCSD (one-shot and self-consistent).
    h3_ccsd = run_fragment_embedding(_open_shell_spec(
        "H 0 0 0; H 0 0 1.0; H 0 0 2.5", spin=1,
        fragment_groups=[[0], [1], [2]], dmet_mode="one_shot", impurity_solver="ccsd",
    ))
    assert h3_ccsd["success"] is True, h3_ccsd
    assert h3_ccsd["embedding_scheme"] == "dmet_multifragment_oneshot_ccsd_open_shell_v1"
    assert h3_ccsd["evidence_class"] == "dmet_multifragment_oneshot_ccsd_open_shell"
    assert h3_ccsd["solver"] == "spin_orbital_ccsd_impurity"
    assert h3_ccsd["dmet"]["impurity_solver"] == "spin_orbital_ccsd_impurity"
    assert h3_ccsd["dmet"]["impurity_ccsd_converged"] is True
    assert h3_ccsd["dmet"]["impurity_fci_converged"] is None
    assert all(fr["impurity_solver"] == "spin_orbital_ccsd_impurity" for fr in h3_ccsd["dmet"]["fragments"])
    assert all(fr["impurity_ccsd_converged"] is True for fr in h3_ccsd["dmet"]["fragments"])
    assert abs(h3_ccsd["total_energy_hartree"] - h3_ccsd["full_system_fci_energy_hartree"]) < 2.5e-3
    assert h3_ccsd["total_energy_hartree"] == pytest.approx(
        enuc + sum(fr["fragment_energy_hartree"] for fr in h3_ccsd["dmet"]["fragments"]), abs=1e-8)

    oh_full_ccsd = run_fragment_embedding(_open_shell_spec(
        "O 0 0 0; H 0 0 0.97", spin=1, fragment_groups=[[0, 1]], dmet_mode="one_shot", impurity_solver="ccsd",
    ))
    assert oh_full_ccsd["success"] is True, oh_full_ccsd
    assert oh_full_ccsd["full_system_fci_energy_hartree"] is not None
    assert abs(oh_full_ccsd["total_energy_hartree"] - oh_full_ccsd["full_system_fci_energy_hartree"]) < 1e-5
    assert oh_full_ccsd["delta_vs_full_fci_mha"] < 0.01

    h2p_ccsd = run_fragment_embedding({**h2p, "dmet_mode": "one_shot", "impurity_solver": "ccsd"})
    assert h2p_ccsd["success"] is True, h2p_ccsd
    assert abs(h2p_ccsd["total_energy_hartree"] - h2p_ccsd["full_system_fci_energy_hartree"]) < 1e-8
    sc_ccsd = run_fragment_embedding({**h2p, "dmet_mode": "self_consistent", "impurity_solver": "ccsd"})
    assert sc_ccsd["success"] is True, sc_ccsd
    assert sc_ccsd["embedding_scheme"] == "dmet_multifragment_self_consistent_ccsd_open_shell_v1"
    assert sc_ccsd["evidence_class"] == "dmet_multifragment_self_consistent_ccsd_open_shell"
    assert sc_ccsd["solver"] == "spin_orbital_ccsd_impurity"
    assert sc_ccsd["dmet"]["self_consistency"]["converged"] is True
    assert sc_ccsd["dmet"]["self_consistency"]["residual_frobenius"] <= sc_ccsd["dmet"]["self_consistency"]["tolerance"]
    assert abs(sc_ccsd["total_energy_hartree"] - sc_ccsd["full_system_fci_energy_hartree"]) < 1e-8

    # Raised open-shell impurity cap: H2O+ full partition (735 determinants > previous 512 cap).
    h2o_plus = _open_shell_spec(
        "O 0 0 0; H 0.757 0.586 0; H -0.757 0.586 0", spin=1, charge=1,
        fragment_groups=[[0, 1, 2]], dmet_mode="one_shot", impurity_solver="fci",
    )
    h2o_plus_fci = run_fragment_embedding(h2o_plus)
    assert h2o_plus_fci["success"] is True, h2o_plus_fci
    assert h2o_plus_fci["dmet"]["impurity_determinant_dim"] == 735
    assert h2o_plus_fci["full_system_fci_energy_hartree"] is not None
    assert abs(h2o_plus_fci["total_energy_hartree"] - h2o_plus_fci["full_system_fci_energy_hartree"]) < 1e-6
    h2o_plus_ccsd = run_fragment_embedding({**h2o_plus, "impurity_solver": "ccsd"})
    assert h2o_plus_ccsd["success"] is True, h2o_plus_ccsd
    assert h2o_plus_ccsd["dmet"]["impurity_ccsd_converged"] is True
    assert h2o_plus_ccsd["dmet"]["impurity_determinant_dim"] == 735
    assert abs(h2o_plus_ccsd["total_energy_hartree"] - h2o_plus_fci["total_energy_hartree"]) < 1e-3

    # Spin-orbital and determinant caps (20 spin orbitals / 2048 determinants) fail closed.
    oh_big = run_fragment_embedding(_open_shell_spec(
        "O 0 0 0; H 0 0 0.97", spin=1, fragment_groups=[[0, 1]],
        method={"driver": "rohf", "basis": "6-31g"}, dmet_mode="one_shot",
    ))
    assert oh_big["success"] is False and oh_big["error_code"] == "unsupported_active_space"
    assert "22 spin orbitals" in oh_big["error"] and "cap 20" in oh_big["error"]
    o2_plus = run_fragment_embedding(_open_shell_spec(
        "O 0 0 0; O 0 0 1.21", spin=1, charge=1, fragment_groups=[[0, 1]], dmet_mode="one_shot",
    ))
    assert o2_plus["success"] is False and o2_plus["error_code"] == "unsupported_active_space"
    assert "5400" in o2_plus["error"] and "cap 2048" in o2_plus["error"]

    # Self-consistency parameter/fragment caps fail closed.
    cap = run_fragment_embedding(_open_shell_spec(
        "O 0 0 0; H 0 0 0.97", spin=1, fragment_groups=[[0], [1]], dmet_mode="self_consistent",
    ))
    assert cap["success"] is False and cap["error_code"] == "unsupported_active_space"
