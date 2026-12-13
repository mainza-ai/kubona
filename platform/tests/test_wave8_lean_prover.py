"""Tests for Wave 8: Sandboxed Lean 4.36 Prover Service, Graph Premise Search,
Deep Semantic Auditor, AXLE sorry2lemma/merge & KubonaLibrary QecCore (LN-01..LN-06).
"""

from __future__ import annotations

import json
import sys
from pathlib import Path
from types import SimpleNamespace

BRIDGE_DIR = Path(__file__).resolve().parents[1] / "bridge"
if str(BRIDGE_DIR) not in sys.path:
    sys.path.insert(0, str(BRIDGE_DIR))

import server  # noqa: E402
from kubona.mission.lean_prover import (  # noqa: E402
    GuidanceMemory,
    LeanProverService,
    PremiseGraphIndex,
    audit_formalization_deep,
    export_comparator_bundle,
    merge_proofs,
    sorry2lemma,
)


def _call_pra(worker_kind: str, payload: dict) -> dict:
    svc = server.QuantumBridgeServicer()
    req = SimpleNamespace(
        spec_json=json.dumps({"kind": "pra_worker", "worker_kind": worker_kind, "payload": payload}),
        session_id="",
    )
    resp = svc.RunExperiment(req, None)
    assert resp.ok, f"{worker_kind} failed: {resp.error_message}"
    return json.loads(resp.result_json)


def test_axle_sorry2lemma_merge_and_comparator_bundle() -> None:
    src = """
theorem css_check (a b : Bool) : xor a b = xor b a := by
  sorry
"""
    split = sorry2lemma(src)
    assert split["extracted_count"] == 1
    sub_name = split["lemmas"][0]["lemma_name"]
    assert sub_name in split["skeleton"]

    merged = merge_proofs(
        split["skeleton"],
        {sub_name: f"lemma {sub_name} (a b : Bool) : xor a b = xor b a := by cases a <;> cases b <;> rfl"},
    )
    assert "sorry" not in merged
    bundle = export_comparator_bundle("css_check", merged)
    assert bundle["zero_sorry"] is True
    assert bundle["comparator_ready"] is True

    # Forbidden axiom rejected fail-closed before touching subprocess/docker.
    svc = LeanProverService(use_docker=False)
    bad = svc.verify_proof("theorem bad : True := by sorry")
    assert bad["ok"] is False and "sorry" in bad["forbidden_axioms"]


def test_graph_premise_search_and_guidance_memory() -> None:
    idx = PremiseGraphIndex.from_kubona_library()
    assert len(idx.nodes) >= 9
    res = idx.retrieve("prove cssOrthogonal symmetry via gf2Dot commutation", top_k=3)
    names = [r["name"] for r in res]
    assert "KubonaLibrary.cssOrthogonal_symm" in names or "KubonaLibrary.gf2Dot_comm" in names

    mem = GuidanceMemory()
    mem.record_failure("xor a b = xor b a", "simp", "simp made no progress")
    assert mem.is_known_dead_end("xor a b = xor b a", "simp") is True
    assert mem.is_known_dead_end("xor a b = xor b a", "cases a <;> cases b <;> rfl") is False


def test_deep_semantic_auditor_and_bridge_rpcs() -> None:
    good = audit_formalization_deep(
        "For all x in Real, x <= x",
        "theorem refl_real (x : Real) : forall _ : Unit, x <= x := by intro _; exact le_rfl",
        semantic_critic=lambda _inf, _src: (True, "faithful"),
        plausible_probe=lambda _src: None,
    )
    assert good["pass_audit"] is True
    assert good["semantic_critic_checked"] is True
    assert good["counterexample_checked"] is True

    bad_sem = audit_formalization_deep(
        "For all x in Real, x <= x",
        "theorem refl_real (x : Real) : forall _ : Unit, x <= x := by intro _; exact le_rfl",
        semantic_critic=lambda _inf, _src: (False, "unused Unit quantifier"),
    )
    assert bad_sem["pass_audit"] is False

    # Bridge RPC wiring
    prem = _call_pra("lean_premise_search", {"goal": "cssOrthogonal gf2Dot", "top_k": 4})
    assert len(prem["premises"]) == 4

    s2l = _call_pra("lean_sorry2lemma", {"lean_source": "theorem t (a : Bool) : a = a := by sorry"})
    assert s2l["extracted_count"] == 1

    merged = _call_pra("lean_merge", {"skeleton": s2l["skeleton"], "lemma_proofs": {"l1": "lemma t_subgoal_1 (a : Bool) : a = a := rfl"}})
    assert "lemma t_subgoal_1" in merged["merged_source"]

    # Production default toolchain remains 4.34.1 per Q-136!
    prod_tc = (Path(__file__).resolve().parents[1] / "contracts" / "lean-toolchain").read_text(encoding="utf-8").strip()
    assert "4.34.1" in prod_tc


def test_qualified_theorems_respects_section_end() -> None:
    """B-08: a section `end` must not pop the enclosing namespace."""
    from kubona.mission.lean_prover import _qualified_theorems

    src = "namespace A\nsection\ntheorem t1 : True := trivial\nend\ntheorem t2 : True := trivial\n"
    assert _qualified_theorems(src) == ["A.t1", "A.t2"]
    nested = "namespace A\nnamespace B\ntheorem t : True := trivial\nend B\nend A\ntheorem z : True := trivial\n"
    assert _qualified_theorems(nested) == ["A.B.t", "z"]


def test_sorry2lemma_forwards_explicit_binders_only() -> None:
    """B-08: the skeleton call passes the parent's explicit binders."""
    split = sorry2lemma(
        "theorem t (h : P) (x y : Nat) {a : Bool} [inst : Inhabited Nat] : Q := by sorry\n"
    )
    skeleton = split["skeleton"]
    assert "t_subgoal_1 h x y" in skeleton
    assert "t_subgoal_1 h x y a" not in skeleton
    stub = split["lemmas"][0]["stub"]
    assert "(h : P)" in stub and "{a : Bool}" in stub


def test_deep_audit_reports_skipped_instead_of_false() -> None:
    """B-08: an unconfigured critic/probe is 'skipped', not a False check."""
    out = audit_formalization_deep(
        "For all x in Real, x <= x",
        "theorem refl_real (x : Real) : x <= x := by exact le_rfl",
    )
    assert out["semantic_critic_checked"] is False
    assert out["semantic_critic_status"].startswith("skipped")
    assert out["counterexample_probe_status"].startswith("skipped")
