"""C1.1/C1.3/C1.6/C1.7 generic molecular paths through the bridge runners."""

from __future__ import annotations

import sys
from pathlib import Path

import pytest

BRIDGE = Path(__file__).resolve().parents[1] / "bridge"
if str(BRIDGE) not in sys.path:
    sys.path.insert(0, str(BRIDGE))


@pytest.fixture(autouse=True)
def _artifact_dir(tmp_path, monkeypatch):
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))


def test_generic_excited_state_n2_and_smiles():
    pytest.importorskip("pyscf")
    from experiments import run_excited_state

    res = run_excited_state(
        molecule="N2", atom="N 0 0 0; N 0 0 1.1",
        ncas=2, nelecas=2, layers=1, shots=128, max_iterations=20,
    )
    assert res["success"] is True, res
    assert res["generic"] is True
    assert res["kind"] == "excited_state"
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert res["anchor_mode"] == "casci_active_space"
    assert len(res["spectrum"]) >= 2
    assert res["gap_exact"] == pytest.approx(res["spectrum"][1] - res["spectrum"][0])
    assert res["measured"] is True and res["hardware"] is False
    # SMILES path uses deterministic RDKit geometry and records provenance.
    water = run_excited_state(
        molecule="custom", smiles="O", ncas=2, nelecas=2,
        layers=1, shots=128, max_iterations=20,
    )
    assert water["success"] is True, water
    assert water["generic"] is True and "atom" in water
    # Parity/size refusals fail closed before solver work.
    bad = run_excited_state(molecule="N2", atom="N 0 0 0; N 0 0 1.1",
                            ncas=2, nelecas=3, spin=0, shots=128)
    assert bad["success"] is False and "parity_error" in bad["error"]
    too_big = run_excited_state(molecule="N2", atom="N 0 0 0; N 0 0 1.1",
                                ncas=5, nelecas=6, spin=0, shots=128)
    assert too_big["success"] is False and "8 qubits" in too_big["error"]


def test_generic_reaction_two_endpoints_and_missing_side_refusal():
    pytest.importorskip("pyscf")
    from experiments import run_reaction_energy

    res = run_reaction_energy(
        "custom",
        reactant_atom="H 0 0 0; H 0 0 0.74",
        product_atom="H 0 0 0; H 0 0 2.0",
        ncas=2, nelecas=2, layers=1, shots=128, max_iterations=15,
    )
    assert res["success"] is True, res
    assert res["generic"] is True and res["kind"] == "reaction"
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert res["reaction_energy"] == pytest.approx(res["product_energy"] - res["reactant_energy"])
    assert res["anchor_mode"] == "full_fci"
    assert res["reaction_energy_exact_full"] == pytest.approx(res["reaction_energy_exact"])
    missing = run_reaction_energy(
        "custom", reactant_atom="H 0 0 0; H 0 0 0.74",
        ncas=2, nelecas=2, shots=128,
    )
    assert missing["success"] is False and "product" in missing["error"]
    no_active = run_reaction_energy(
        "custom", reactant_atom="H 0 0 0; H 0 0 0.74",
        product_atom="H 0 0 0; H 0 0 1.5", shots=128,
    )
    assert no_active["success"] is False and "ncas" in no_active["error"]


def test_generic_pes_provenance_and_protocol_consistency():
    pytest.importorskip("pyscf")
    from experiments import run_pes

    res = run_pes(
        molecule="custom", atom="H 0 0 0; H 0 0 {r}",
        r_min=0.7, r_max=0.9, steps=2, ncas=2, nelecas=2,
        layers=1, shots=128, max_iterations=12,
    )
    assert res["success"] is True, res
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert res["protocol_consistency"]["ok"] is True
    assert res["protocol_consistency"]["consistent"] is True
    hashes = [p["active_space_policy_hash"] for p in res["points"]]
    assert all(isinstance(h, str) and len(h) == 64 for h in hashes)
    assert len(set(hashes)) == 1
    assert hashes[0] == res["active_space_policy_hash"]


def test_generic_repeated_vqe_and_adapt_attach_provenance():
    pytest.importorskip("pyscf")
    from experiments import run_repeated_vqe, run_generic_vqe

    rep = run_repeated_vqe(
        molecule="custom", atom="H 0 0 0; H 0 0 0.7414",
        ncas=2, nelecas=2, layers=1, shots=128,
        max_iterations=10, repeats=2,
    )
    assert rep["success"] is True, rep
    assert rep["generic"] is True
    assert rep["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert rep["fci_exact_energy"] == pytest.approx(rep["active_space_fci_energy"], abs=1e-4)
    adapt = run_generic_vqe(
        atom="H 0 0 0; H 0 0 0.7414", ncas=2, nelecas=2,
        layers=1, shots=128, max_iterations=10, ansatz_family="adapt",
    )
    assert adapt["success"] is True, adapt
    assert adapt["ansatz_family"] == "adapt"
    assert adapt["anchor_mode"] == "casci_active_space"
    assert adapt["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert adapt["adapt"]["max_ops"] >= 4
    bad = run_generic_vqe(
        atom="H 0 0 0; H 0 0 0.7414", ncas=2, nelecas=2,
        shots=128, ansatz_family="made_up",
    )
    assert bad["success"] is False and "ansatz_family" in bad["error"]


def test_generic_geometry_optimization_accepts_smiles():
    pytest.importorskip("pyscf")
    from experiments import run_geometry_optimization

    res = run_geometry_optimization(
        "custom", smiles="[H][H]", ncas=2, nelecas=2,
        layers=1, shots=128, max_iterations=10, max_geometry_steps=15,
    )
    assert res["success"] is True, res
    assert res["generic"] is True
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert res["optimized_atom"]


def test_generic_full_space_adapt_and_refusals():
    pytest.importorskip("pyscf")
    from experiments import run_vqe, run_generic_vqe
    res = run_vqe(
        molecule="custom", atom="H 0 0 0; H 0 0 0.7414",
        full_space=True, ansatz_family="adapt", shots=128, max_iterations=4, seed=7,
    )
    assert res["success"] is True, res
    assert res["generic"] is True and res["ansatz_family"] == "adapt"
    assert res["active_space"] == {"ncas": 2, "nelecas": 2, "spatial_orbitals": 2, "full_space": True}
    assert res["qubit_count"] == 4
    assert res["anchor_mode"] == "full_fci"
    assert res["fci_exact_energy"] == pytest.approx(res["active_space_fci_energy"])
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    assert res["provenance"]["active_space_policy"]["selection_method"] == "full_space"
    assert "full-space ADAPT-VQE" in res["method"] and "full-space" in res["ansatz"]
    # LiH (6 spatial orbitals / 12 qubits) is the full-space cap boundary.
    lih = run_generic_vqe(
        atom="Li 0 0 0; H 0 0 1.5957", full_space=True, ansatz_family="adapt",
        shots=128, max_iterations=1, seed=7,
    )
    assert lih["success"] is True, lih
    assert lih["active_space"]["ncas"] == 6 and lih["active_space"]["nelecas"] == 4
    assert lih["active_space"]["full_space"] is True and lih["qubit_count"] == 12
    assert lih["anchor_mode"] == "full_fci"
    assert lih["fci_exact_energy"] == pytest.approx(lih["active_space_fci_energy"])
    # Refusals: full-space requires adapt, no explicit ncas/nelecas, and stays
    # under the 12-qubit cap (H2O STO-3G has 7 spatial -> 14 qubits).
    bad_family = run_generic_vqe(
        atom="H 0 0 0; H 0 0 0.7414", full_space=True, ansatz_family="uccsd",
        shots=128, max_iterations=2,
    )
    assert bad_family["success"] is False and "adapt" in bad_family["error"]
    explicit = run_generic_vqe(
        atom="H 0 0 0; H 0 0 0.7414", full_space=True, ansatz_family="adapt",
        ncas=2, nelecas=2, shots=128, max_iterations=2,
    )
    assert explicit["success"] is False and "ncas/nelecas" in explicit["error"]
    # Open-shell full-space ADAPT is supported when the full electron/spin
    # sector fits the 12-qubit cap; H2+ (1 electron, 2 spatial orbitals) uses 4.
    opened = run_generic_vqe(
        atom="H 0 0 0; H 0 0 1.06", charge=1, spin=1, full_space=True,
        ansatz_family="adapt", shots=128, max_iterations=4, seed=7,
    )
    assert opened["success"] is True, opened
    assert opened["spin"] == 1 and opened["qubit_count"] == 4
    assert opened["active_space"] == {"ncas": 2, "nelecas": 1, "spatial_orbitals": 2, "full_space": True}
    assert opened["anchor_mode"] == "full_fci"
    assert opened["fci_exact_energy"] == pytest.approx(-0.582696559794708, abs=1e-8)
    assert opened["provenance"]["active_space_policy"]["selection_method"] == "full_space"
    assert opened["measured"] is True and opened["hardware"] is False and opened["claimable"] is False
    too_big = run_generic_vqe(
        atom="O 0 0 0; H 0.757 0.586 0; H -0.757 0.586 0",
        full_space=True, ansatz_family="adapt", shots=128, max_iterations=2,
    )
    assert too_big["success"] is False and "12" in too_big["error"]
