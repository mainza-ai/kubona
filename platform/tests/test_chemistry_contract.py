"""C0.5/C0.6/C0.7/C0.8/C0.9/C0.10 chemistry contracts, provenance, artifacts, exports."""

from __future__ import annotations

import json
import math

import pytest

from kubona.chemistry import (
    ArtifactError,
    ArtifactStore,
    ProblemValidationError,
    active_space_policy_hash,
    attach_provenance,
    build_environment_manifest,
    convert_energy,
    convert_length,
    deterministic_result_sha256,
    environment_hash,
    export_fcidump,
    export_qcschema_projection,
    normalize_problem,
    normalize_manifest,
    problem_hash,
    require_supported_periodic_problem,
    require_supported_problem,
    validate_fcidump_roundtrip,
)


def test_unit_conversions_are_exact_and_refuse_bad_units():
    assert convert_energy(1.0, "hartree", "mha") == pytest.approx(1000.0)
    assert convert_energy(1000.0, "mha", "hartree") == pytest.approx(1.0)
    assert convert_energy(1.0, "hartree", "kcal/mol") == pytest.approx(627.5094740631)
    assert convert_length(1.0, "angstrom", "bohr") == pytest.approx(1.0 / 0.529177210903)
    assert convert_length(1.0, "bohr", "angstrom") == pytest.approx(0.529177210903)
    with pytest.raises(ValueError, match="unknown energy unit"):
        convert_energy(1.0, "hartree", "furlong")
    with pytest.raises(ValueError, match="finite"):
        convert_energy(float("nan"), "hartree", "mha")
    with pytest.raises(ValueError, match="finite"):
        convert_length(True, "angstrom", "bohr")


def test_problem_normalization_and_hashes():
    canonical = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {
            "formula": "N2", "charge": 0, "spin": 0,
            "geometry": {"format": "atom", "data": "N 0 0 0; N 0 0 1.1", "units": "angstrom"},
        },
        "method": {
            "driver": "vqe", "basis": "sto-3g",
            "active_space": {"ncas": 4, "nelecas": 4, "selection_method": "manual", "rationale": "first"},
        },
    }
    norm = normalize_problem(canonical)
    assert norm["schema"] == "kubona.chemistry.problem/v1"
    h1 = problem_hash(canonical)
    assert h1 == problem_hash(norm)
    # Rationale is prose, not model identity: policy hash stays stable.
    changed_rationale = json.loads(json.dumps(canonical))
    changed_rationale["method"]["active_space"]["rationale"] = "different prose"
    assert active_space_policy_hash(norm["method"]["active_space"]) == active_space_policy_hash(
        normalize_problem(changed_rationale)["method"]["active_space"]
    )
    # Model identity changes with ncas/basis/driver.
    changed_ncas = json.loads(json.dumps(canonical))
    changed_ncas["method"]["active_space"]["ncas"] = 6
    assert problem_hash(canonical) != problem_hash(changed_ncas)
    assert active_space_policy_hash(norm["method"]["active_space"]) != active_space_policy_hash(
        normalize_problem(changed_ncas)["method"]["active_space"]
    )
    changed_basis = json.loads(json.dumps(canonical))
    changed_basis["method"]["basis"] = "cc-pvdz"
    assert problem_hash(canonical) != problem_hash(changed_basis)

    legacy = {
        "molecule": "H2", "bond_distance": 0.7414, "basis": "sto-3g",
        "charge": 0, "spin": 0,
    }
    legacy_norm = normalize_problem(legacy)
    assert legacy_norm["system"]["geometry"]["format"] == "named"
    assert legacy_norm["system"]["geometry"]["data"] == "H2"
    assert legacy_norm["method"]["basis"] == "sto-3g"

    custom = {"atom": "H 0 0 0; H 0 0 0.74", "ncas": 2, "nelecas": 2, "basis": "sto-3g"}
    custom_norm = normalize_problem(custom)
    assert custom_norm["system"]["geometry"]["format"] == "atom"
    assert custom_norm["method"]["active_space"]["ncas"] == 2


def test_problem_refusals_are_structured():
    base = normalize_problem({"atom": "H 0 0 0; H 0 0 0.74", "ncas": 2, "nelecas": 2})
    with pytest.raises(ProblemValidationError) as ei:
        normalize_problem({**base, "method": {**base["method"], "basis": "aug-cc-pvqz"}})
    assert ei.value.code == "unsupported_basis"
    with pytest.raises(ProblemValidationError) as ei:
        normalize_problem({"atom": "H 0 0 0; H 0 0 0.74", "ncas": 1, "nelecas": 3})
    assert ei.value.code == "invalid_problem"
    with pytest.raises(ProblemValidationError) as ei:
        normalize_problem({"atom": "H 0 0 0; H 0 0 0.74", "smiles": "O"})
    assert ei.value.code == "invalid_problem"
    with pytest.raises(ProblemValidationError) as ei:
        normalize_problem({"atom": "H 0 0 0", "ncas": 2, "nelecas": 2})
    assert ei.value.code == "invalid_problem"
    with pytest.raises(ProblemValidationError) as ei:
        normalize_problem({"xyz": "2\nc\nH 0 0 0\nH 0 0 0.74\n", "basis": "made-up"})
    assert ei.value.code == "unsupported_basis"
    periodic = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {
            "formula": "LiH", "charge": 0, "spin": 0,
            "geometry": {"format": "atom", "data": "Li 0 0 0; H 0 0 1.6"},
            "periodic": {"cell": [[4, 0, 0], [0, 4, 0], [0, 0, 4]], "pbc": [True, True, True]},
        },
        "method": {"driver": "rhf", "basis": "sto-3g"},
    }
    with pytest.raises(ProblemValidationError) as ei:
        require_supported_problem(periodic)
    assert ei.value.code == "unsupported_periodic"


def test_plane_wave_basis_is_scoped_to_plane_wave_lane():
    base = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {
            "formula": "LiH", "charge": 0, "spin": 0,
            "geometry": {"format": "atom", "data": "Li 0 0 0; H 0 0 1.6"},
            "periodic": {"cell": [[4, 0, 0], [0, 4, 0], [0, 0, 4]], "pbc": [True, True, True]},
        },
        "method": {"driver": "dft", "basis": "plane-wave"},
    }
    norm = normalize_problem(base)
    assert norm["method"]["basis"] == "plane-wave"
    with pytest.raises(ProblemValidationError) as ei:
        require_supported_problem(base)
    assert ei.value.code == "unsupported_basis"
    with pytest.raises(ProblemValidationError) as ei2:
        require_supported_periodic_problem(base)
    assert ei2.value.code == "unsupported_basis"


def test_artifact_store_content_addressed_and_tamper_evident(tmp_path):
    store = ArtifactStore(tmp_path / "artifacts")
    a = store.put_json({"b": 2, "a": 1}, kind="problem")
    b = store.put_json({"a": 1, "b": 2}, kind="problem")
    assert a["sha256"] == b["sha256"]
    assert store.get_json(a["sha256"]) == {"a": 1, "b": 2}
    entries, digest = normalize_manifest([b, a])
    assert len(entries) == 1
    assert len(digest) == 64
    store.verify_manifest(entries)

    # Tamper refusal.
    p = tmp_path / "artifacts" / a["sha256"][:2] / a["sha256"]
    p.write_bytes(b'{"tampered":true}')
    with pytest.raises(ArtifactError) as ei:
        store.get_json(a["sha256"])
    assert ei.value.code == "artifact_corrupt"
    with pytest.raises(ArtifactError) as ei:
        store.verify_manifest(entries)
    assert ei.value.code == "artifact_corrupt"
    # Missing + path traversal refusal.
    with pytest.raises(ArtifactError) as ei:
        store.get_bytes("0" * 64)
    assert ei.value.code == "artifact_missing"
    with pytest.raises(ArtifactError):
        store.get_bytes("../../etc/passwd")
    # Cap refusal.
    small = ArtifactStore(tmp_path / "small", max_bytes=8)
    with pytest.raises(ArtifactError):
        small.put_bytes(b"0123456789", kind="blob")


def test_attach_provenance_is_complete_and_deterministic(tmp_path):
    problem = {
        "molecule": "H2", "bond_distance": 0.7414, "basis": "sto-3g",
        "charge": 0, "spin": 0, "ncas": 2, "nelecas": 2,
    }
    store = ArtifactStore(tmp_path / "artifacts")
    env = build_environment_manifest(("pyscf", "qiskit", "does-not-exist-kubona"))
    r1 = {"success": True, "energy": -1.137, "execution_time_ms": 1.0}
    r2 = {"success": True, "energy": -1.137, "execution_time_ms": 999.0}
    attach_provenance(r1, problem, store=store, payloads={"hamiltonian": {"ZZ": 0.25}}, environment=env)
    attach_provenance(r2, problem, store=store, payloads={"hamiltonian": {"ZZ": 0.25}}, environment=env)
    for key in (
        "provenance_schema", "problem_schema", "problem_hash", "active_space_policy_hash",
        "environment_hash", "artifact_manifest_hash", "artifact_manifest", "environment",
        "units", "provenance", "deterministic_result_sha256",
    ):
        assert key in r1, key
    assert r1["units"] == {"energy": "hartree", "length": "angstrom"}
    assert r1["problem_hash"] == r2["problem_hash"]
    assert r1["artifact_manifest_hash"] == r2["artifact_manifest_hash"]
    assert r1["environment_hash"] == r2["environment_hash"] == environment_hash(env)[0]
    assert r1["deterministic_result_sha256"] == r2["deterministic_result_sha256"]
    assert deterministic_result_sha256({"energy": -1.137, "execution_time_ms": 4}) == deterministic_result_sha256(
        {"energy": -1.137, "execution_time_ms": 5}
    )
    # Manifest entries resolve and verify.
    store.verify_manifest(r1["artifact_manifest"])
    kinds = sorted(e["kind"] for e in r1["artifact_manifest"])
    assert kinds == ["payload_hamiltonian", "problem"]


def test_fcidump_export_and_roundtrip_energy():
    pytest.importorskip("pyscf")
    problem = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {
            "formula": "H2", "charge": 0, "spin": 0,
            "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414", "units": "angstrom"},
        },
        "method": {"driver": "rhf", "basis": "sto-3g"},
    }
    exp = export_fcidump(problem)
    assert exp["format"] == "fcidump"
    assert "&FCI" in exp["content"]
    assert exp["parsed"]["norb"] == 2 and exp["parsed"]["nelec"] == 2
    rt = validate_fcidump_roundtrip(problem)
    assert rt["roundtrip_ok"] is True
    assert math.isfinite(rt["fci_energy_hartree"])
    # H2 STO-3G FCI at equilibrium is about -1.13727 Ha.
    assert rt["fci_energy_hartree"] == pytest.approx(-1.13727, abs=1e-4)


def test_qcschema_projection_converts_to_bohr():
    problem = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {
            "formula": "H2", "charge": 0, "spin": 0,
            "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 1.0", "units": "angstrom"},
        },
        "method": {"driver": "rhf", "basis": "sto-3g"},
    }
    out = export_qcschema_projection(problem, energy_hartree=-1.1, name="h2")
    assert out["molecule"]["symbols"] == ["H", "H"]
    assert out["molecule"]["molecular_multiplicity"] == 1
    assert out["molecule"]["geometry"][5] == pytest.approx(1.0 / 0.529177210903, rel=1e-12)
    assert out["return_result"] == -1.1
    assert out["model"] == {"method": "rhf", "basis": "sto-3g"}


def test_fcidump_and_qcschema_import_roundtrip(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    from kubona.chemistry import (
        export_fcidump,
        export_qcschema_projection,
        import_fcidump_content,
        import_qcschema_projection,
    )

    problem = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {
            "formula": "H2", "charge": 0, "spin": 0,
            "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414", "units": "angstrom"},
        },
        "method": {"driver": "rhf", "basis": "sto-3g"},
    }
    fd = export_fcidump(problem)
    imported = import_fcidump_content(fd["content"], validate_fci=True)
    assert imported["norb"] == 2 and imported["nelec"] == 2
    assert imported["fci_energy_hartree"] == pytest.approx(-1.1372701747, abs=1e-6)
    with pytest.raises(Exception):
        import_fcidump_content("not a fcidump")
    with pytest.raises(Exception):
        import_fcidump_content("")

    proj = export_qcschema_projection(problem, energy_hartree=-1.1372)
    assert proj["molecule"]["units"] == "bohr"
    back = import_qcschema_projection(proj)
    assert back["system"]["formula"] == "H2"
    assert back["system"]["charge"] == 0 and back["system"]["spin"] == 0
    # Bohr -> Angstrom round-trip returns the same geometry within 1e-6 Å.
    assert "0.741400" in back["system"]["geometry"]["data"]
    with pytest.raises(Exception):
        import_qcschema_projection({**proj, "schema_name": "wrong"})
