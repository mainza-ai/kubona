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
    # Refusals: open-shell/solvent DMET and unknown scheme/solver.
    oh = dict(h2)
    oh["system"] = {"formula": "OH", "charge": 0, "spin": 1,
                    "geometry": {"format": "atom", "data": "O 0 0 0; H 0 0 0.97"}}
    assert run_fragment_embedding(oh)["error_code"] == "unsupported_input"
    solv = dict(h2)
    solv["method"] = {"driver": "rhf", "basis": "sto-3g", "solvent": "water"}
    assert run_fragment_embedding(solv)["error_code"] == "unsupported_input"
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
