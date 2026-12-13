"""F-12: focus_atom_ids constrains alien sampling to the pinned atoms."""

from kubona.sampler.sampler import extract_experiment_atoms, sample_alien_hypotheses


def test_focus_atom_ids_constrain_sampling():
    records = [
        {"id": "j1", "tenant_id": "t", "source_kind": "qec_run", "status": "completed", "code_family": "surface", "decoder": "bpmatching"},
        {"id": "j2", "tenant_id": "t", "source_kind": "qec_run", "status": "completed", "code_family": "color", "decoder": "bplsd"},
    ]
    atoms, _ = extract_experiment_atoms(records, tenant_id="t")
    assert atoms, "fixture must extract at least one atom"
    target = atoms[0].atom_id
    out = sample_alien_hypotheses(records, tenant_id="t", k=2, focus_atom_ids=[target])
    assert [a["atom_id"] for a in out["atoms"]] == [target]
    for proposal in out["proposals"]:
        assert [a["atom_id"] for a in proposal["atoms"]] == [target]


def test_unknown_focus_returns_empty_not_fabricated():
    records = [{"id": "j1", "tenant_id": "t", "source_kind": "qec_run", "status": "completed", "code_family": "surface"}]
    out = sample_alien_hypotheses(records, tenant_id="t", k=2, focus_atom_ids=["atm_missing"])
    assert out["atoms"] == []
    assert out["proposals"] == []
    assert "matched no extracted atom" in out["note"]
