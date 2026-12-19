"""C4.7 chemistry literature grounding local eval + default-off tests."""

from __future__ import annotations

from kubona.chemistry import (
    build_chemistry_query,
    evaluate_chemistry_grounding,
    search_chemistry_grounding,
)


def test_query_builder_and_grounding_eval_requires_canonical_refs(monkeypatch):
    monkeypatch.delenv("KUBONA_LACUNA_ENABLED", raising=False)
    q = build_chemistry_query({"system": {"formula": "N2"}, "method": {"driver": "casci", "basis": "sto-3g",
                                                                        "active_space": {"ncas": 4, "nelecas": 4}}})
    assert "N2" in q and "sto-3g" in q and "CAS(4,4)" in q
    off = search_chemistry_grounding(q)
    assert off["ok"] is False and off["error_code"] == "lacuna_disabled"
    gold = [{"paper_id": "lacuna:paper:1"}, {"doi": "10.1000/xyz"}]
    retrieved = [
        {"paper_id": "lacuna:paper:1", "title": "Paper One", "url": "https://lacuna.example/paper/1", "license": "CC-BY-4.0"},
        {"doi": "10.1000/xyz", "title": "Paper Two", "url": "https://doi.org/10.1000/xyz", "license": "MIT"},
        {"title": "Generated tldr only", "summary": "No canonical id"},
    ]
    ev = evaluate_chemistry_grounding(retrieved, gold)
    assert ev["ok"] is True
    assert ev["precision"] == 1.0
    assert ev["recall"] == 1.0
    assert ev["tlrd_only_without_canonical_ref"] == 1
    assert ev["canonical_urls_required"] is True
    # Fixture with partial recall and an irrelevant cited item.
    partial = [
        {"paper_id": "lacuna:paper:1", "title": "Paper One", "url": "https://lacuna.example/paper/1"},
        {"paper_id": "lacuna:other", "title": "Other", "url": "https://lacuna.example/other"},
    ]
    pe = evaluate_chemistry_grounding(partial, gold)
    assert pe["recall"] == 0.5
    assert pe["precision"] == 0.5
    assert pe["citation_correctness"] == 0.5
    bad = evaluate_chemistry_grounding([], [{"title": "no id"}])
    assert bad["ok"] is False and bad["error_code"] == "invalid_problem"
