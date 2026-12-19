"""C1.2 classical challenger ladder tests (real PySCF methods)."""

from __future__ import annotations

import pytest

from kubona.chemistry import CLASSICAL_METHODS, run_classical_challenger


def _h2_spec(**extra):
    base = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {
            "formula": "H2", "charge": 0, "spin": 0,
            "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414", "units": "angstrom"},
        },
        "method": {"driver": "rhf", "basis": "sto-3g"},
        "methods": ["rhf", "mp2"],
    }
    base.update(extra)
    return base


def test_classical_ladder_h2_methods_and_provenance(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    res = run_classical_challenger({**_h2_spec(), "methods": ["rhf", "mp2", "ccsd", "ccsd(t)", "dft", "fci"]})
    assert res["success"] is True, res
    assert res["kind"] == "classical_challenger"
    assert res["measured"] is False and res["hardware"] is False and res["claimable"] is False
    assert res["primary_method"] == "fci"
    assert res["basis"] == "sto-3g"
    assert "provenance_schema" in res and "problem_hash" in res
    by_method = {e["method"]: e for e in res["methods"]}
    assert set(by_method) == {"rhf", "mp2", "ccsd", "ccsd(t)", "dft", "fci"}
    assert all(e["success"] is True for e in by_method.values()), by_method
    assert by_method["rhf"]["energy_hartree"] == pytest.approx(-1.116684, abs=1e-4)
    assert by_method["fci"]["energy_hartree"] == pytest.approx(-1.137270, abs=1e-4)
    assert by_method["ccsd"]["energy_hartree"] == pytest.approx(-1.137270, abs=1e-5)
    assert by_method["ccsd(t)"]["energy_kind"] == "correlated_nonvariational"
    assert by_method["fci"]["energy_kind"] == "exact_in_basis"
    assert by_method["dft"]["converged"] is True
    assert all(e["cost_usd_estimate"] == 0.0 for e in by_method.values())


def test_classical_ladder_active_space_and_failure_entries(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    spec = _h2_spec(
        methods=["rhf", "casci", "casscf", "rhf"],
        ncas=2, nelecas=2,
        system={
            "formula": "H2", "charge": 0, "spin": 0,
            "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414"},
        },
    )
    res = run_classical_challenger(spec)
    assert res["success"] is True, res
    casci = [e for e in res["methods"] if e["method"] == "casci"][0]
    casscf = [e for e in res["methods"] if e["method"] == "casscf"][0]
    assert casci["success"] and casscf["success"]
    assert casci["ncas"] == 2 and casscf["nelecas"] == 2
    assert res["active_space_policy_hash"] == res["provenance"]["active_space_policy_hash"]


def test_classical_ladder_refuses_unsupported_methods_and_missing_anchor():
    pytest.importorskip("pyscf")
    bad = run_classical_challenger({**_h2_spec(), "methods": ["rhf", "magic"]})
    assert bad["success"] is False
    assert bad["error_code"] == "unsupported_method"
    bad_basis = run_classical_challenger({
        **_h2_spec(),
        "method": {"driver": "rhf", "basis": "aug-cc-pv5z"},
    })
    assert bad_basis["success"] is False
    assert bad_basis["error_code"] == "unsupported_basis"
    missing_cas = run_classical_challenger({**_h2_spec(), "methods": ["casci"]})
    assert missing_cas["success"] is False
    assert missing_cas["error_code"] == "numerical_error"


def test_classical_ladder_open_shell_rohf_uhf_and_mp2(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    spec = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {
            "formula": "OH", "charge": 0, "spin": 1,
            "geometry": {"format": "atom", "data": "O 0 0 0; H 0 0 0.97", "units": "angstrom"},
        },
        "method": {"driver": "rohf", "basis": "sto-3g"},
        "methods": ["rohf", "uhf", "mp2"],
    }
    res = run_classical_challenger(spec)
    assert res["success"] is True, res
    by_method = {e["method"]: e for e in res["methods"]}
    assert by_method["rohf"]["success"] is True
    assert by_method["uhf"]["success"] is True
    assert by_method["mp2"]["success"] is True
    assert by_method["rohf"]["spin"] == 1


def _oh_spec(**overrides):
    spec = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {
            "formula": "OH", "charge": 0, "spin": 1,
            "geometry": {"format": "atom", "data": "O 0 0 0; H 0 0 0.97"},
        },
        "method": {"driver": "rohf", "basis": "sto-3g"},
        "methods": ["rohf", "uhf", "mp2", "casci"],
        "ncas": 2, "nelecas": 3,
    }
    spec.update(overrides)
    return spec


def test_open_shell_oh_ch3_o2_diagnostics_and_casci(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    oh = run_classical_challenger(_oh_spec())
    assert oh["success"] is True, oh
    by = {m["method"]: m for m in oh["methods"]}
    assert all(m["success"] for m in oh["methods"]), by
    assert by["rohf"]["energy_hartree"] == pytest.approx(-74.36156, abs=1e-4)
    assert by["uhf"]["energy_hartree"] == pytest.approx(-74.36267, abs=1e-4)
    assert by["rohf"]["spin_squared"] == pytest.approx(0.75, abs=1e-8)
    assert by["rohf"]["spin_contamination"] == pytest.approx(0.0, abs=1e-8)
    assert by["uhf"]["spin_squared"] >= 0.75
    assert by["uhf"]["spin_contamination"] >= 0.0
    assert by["casci"]["energy_hartree"] <= by["rohf"]["energy_hartree"] + 1e-9
    o2 = run_classical_challenger({
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "O2", "charge": 0, "spin": 2,
                   "geometry": {"format": "atom", "data": "O 0 0 0; O 0 0 1.21"}},
        "method": {"driver": "rohf", "basis": "sto-3g"},
        "methods": ["rohf", "uhf", "mp2"],
    })
    assert o2["success"] is True and {m["method"] for m in o2["methods"] if m["success"]} == {"rohf", "uhf", "mp2"}
    ch3 = run_classical_challenger({
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "CH3", "charge": 0, "spin": 1,
                   "geometry": {"format": "atom", "data": "C 0 0 0; H 0 0 1.08; H 0.93 0 -0.54; H -0.93 0 -0.54"}},
        "method": {"driver": "rohf", "basis": "sto-3g"},
        "methods": ["rohf", "uhf"],
    })
    assert ch3["success"] is True
    assert all(m["success"] for m in ch3["methods"])
    assert all(m["spin_squared"] >= 0.75 for m in ch3["methods"])


def test_pcm_solvent_is_explicit_and_unsupported_refuses(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    spec = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2O", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "O 0 0 0; H 0 0 0.96; H 0 0.96 0"}},
        "method": {"driver": "rhf", "basis": "sto-3g", "solvent": "water"},
        "methods": ["rhf", "mp2", "casci"], "ncas": 2, "nelecas": 2,
    }
    res = run_classical_challenger(spec)
    assert res["success"] is True, res
    assert res["solvent"] == "water" and res["environment_model"] == "IEF-PCM"
    assert all(m["success"] for m in res["methods"])
    assert all(m["solvent"]["name"] == "water" and m["solvent"]["pcm_method"] == "IEF-PCM" for m in res["methods"])
    gas_spec = {**spec, "method": {"driver": "rhf", "basis": "sto-3g"}}
    gas = run_classical_challenger(gas_spec)
    assert gas["environment_model"] == "gas_phase"
    assert gas["methods"][0]["energy_hartree"] != res["methods"][0]["energy_hartree"]
    bad = run_classical_challenger({**spec, "method": {"driver": "rhf", "basis": "sto-3g", "solvent": "unobtainium"}})
    assert bad["success"] is False and bad["error_code"] == "unsupported_input"
    custom = run_classical_challenger({**spec, "method": {"driver": "rhf", "basis": "sto-3g", "solvent": {"eps": 40.0}}})
    assert custom["success"] is True and custom["solvent"] == "custom"
    bad_eps = run_classical_challenger({**spec, "method": {"driver": "rhf", "basis": "sto-3g", "solvent": {"eps": 0.5}}})
    assert bad_eps["success"] is False and bad_eps["error_code"] == "unsupported_input"
