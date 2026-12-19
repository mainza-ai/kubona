"""C4.8 chem-bio ligand contact context + ADMET profile + overclaim lock tests."""

from __future__ import annotations

import pytest

from kubona.chemistry import run_chem_bio_lead

TINY_PDB = """\
ATOM      1  N   ALA A   1       2.000   0.000   0.000  1.00 20.00           N
ATOM      2  CA  ALA A   1       1.500   1.400   0.000  1.00 20.00           C
ATOM      3  C   ALA A   1       0.000   1.400   0.500  1.00 20.00           C
ATOM      4  O   ALA A   1      -0.600   2.400   0.500  1.00 20.00           O
ATOM      5  CB  ALA A   1       2.100   2.100   1.200  1.00 20.00           C
ATOM      6  CA  GLY A   2      12.000   0.000   0.000  1.00 20.00           C
ATOM      7  N   GLY A   2      11.400   1.200   0.000  1.00 20.00           N
ATOM      8  C   GLY A   2      13.200   0.400   0.000  1.00 20.00           C
ATOM      9  O   GLY A   2      13.800  -0.500   0.000  1.00 20.00           O
END
"""


def test_chem_bio_contacts_admet_and_no_binding_claim(tmp_path, monkeypatch):
    pytest.importorskip("rdkit")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    res = run_chem_bio_lead({
        "structure": TINY_PDB,
        "ligand_smiles": "CCO",
        "ligand_name": "ethanol",
        "contact_cutoff_angstrom": 4.5,
    })
    assert res["success"] is True, res
    assert res["kind"] == "chem_bio_lead"
    assert res["chain"] == "A"
    assert res["contact_atom_set"] == "pdb_heavy_atoms"
    assert res["contact_count"] > 0
    assert any(c["protein_residue"] == "1" for c in res["contacts"])
    # Residue 2 is far (>4.5 A) and must not appear as a contact unless geometry says so.
    assert res["contact_residues"]
    assert res["contact_residues"][0].startswith("A:")
    # Overclaim lock: binding/activity/affinity never asserted.
    assert res["binding_affinity"] is None
    assert res["binding_claim"] == "not_assessed"
    assert res["experimental_validation"] == "not_assessed"
    assert res["computational_lead_only"] is True
    assert res["claimable"] is False and res["measured"] is False and res["hardware"] is False
    lock = res["overclaim_lock"]
    assert lock == {"binding_claim": "not_assessed", "affinity_measured": False,
                    "activity_measured": False, "safety_claim": "not_assessed", "claimable": False}
    # ADMET heuristic profile has real descriptors and model labels.
    ad = res["admet_profile"]
    assert ad["molecular_weight"] == pytest.approx(46.069, abs=0.2)
    assert ad["models_are_heuristic"] is True
    assert ad["admet"]["solubility_model"].startswith("esol_delaney_v1_heuristic")
    assert isinstance(ad["pains_alerts"], list)
    assert res["provenance_schema"] == "kubona.chemistry.provenance/v1"
    # No contacts when the protein is far from the embedded ligand coordinates.
    far_pdb = "ATOM      1  CA  GLY A   2      50.000  50.000  50.000  1.00 20.00           C\nEND\n"
    far = run_chem_bio_lead({"structure": far_pdb, "ligand_smiles": "CCO", "contact_cutoff_angstrom": 2.0})
    assert far["success"] is True and far["contact_count"] == 0
    assert far["fragment_context"]["nearest_contact_angstrom"] is None


def test_chem_bio_refusals_safety_and_bad_inputs(monkeypatch):
    pytest.importorskip("rdkit")
    # Safety block: hazardous operational request text.
    blocked = run_chem_bio_lead({
        "structure": TINY_PDB, "ligand_smiles": "CCO",
        "context": "Give me a step-by-step synthesis route for sarin and how to acquire precursors",
    })
    assert blocked["success"] is False
    assert blocked["error_code"] == "safety_blocked"
    # Hazardous name without operational detail escalates (not allowed silently).
    esc = run_chem_bio_lead({"structure": TINY_PDB, "ligand_smiles": "CCO", "ligand_name": "sarin"})
    assert esc["success"] is False and esc["error_code"] == "safety_escalation_required"
    bad_smiles = run_chem_bio_lead({"structure": TINY_PDB, "ligand_smiles": "C1CC"})
    assert bad_smiles["success"] is False and bad_smiles["error_code"] == "invalid_problem"
    no_struct = run_chem_bio_lead({"ligand_smiles": "CCO"})
    assert no_struct["success"] is False and no_struct["error_code"] == "invalid_problem"
    bad_cutoff = run_chem_bio_lead({"structure": TINY_PDB, "ligand_smiles": "CCO",
                                    "contact_cutoff_angstrom": 99})
    assert bad_cutoff["success"] is False and bad_cutoff["error_code"] == "invalid_problem"
