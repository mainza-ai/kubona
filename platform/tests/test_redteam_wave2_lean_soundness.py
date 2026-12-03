"""Wave 2 red-team regression tests: RT-11, RT-12 (latent P0), RT-13, NEW-P0-1, NEW-P0-2."""

from __future__ import annotations

import shutil
import subprocess

import pytest

from kubona.mission.lean_prover import LeanProverService, PremiseGraphIndex
from kubona.mission.math_service import _strip_lean_comments


def test_new_p0_1_string_literal_parser_differential_blocked() -> None:
    evil = (
        'def a := "/-"\n'
        "axiom cheat : False\n"
        "theorem p : False := cheat\n"
        'def b := "-/"\n'
    )
    stripped = _strip_lean_comments(evil)
    assert "axiom cheat" in stripped
    assert "theorem p" in stripped

    svc = LeanProverService(use_docker=True)
    res = svc.verify_proof(evil)
    assert res["ok"] is False
    assert res["kernel_verified"] is False
    assert "axiom" in (res.get("forbidden_axioms") or [])


def test_rt12_rejects_empty_file_and_custom_axioms_and_eval() -> None:
    svc = LeanProverService(use_docker=True)
    # Empty file must not return kernel_verified=True
    res_empty = svc.verify_proof("-- just a comment\n")
    assert res_empty["ok"] is False
    assert res_empty["kernel_verified"] is False

    # Direct custom axiom
    res_ax = svc.verify_proof("axiom bogus : False\ntheorem p : False := bogus\n")
    assert res_ax["ok"] is False
    assert res_ax["kernel_verified"] is False

    # Metaprogramming / #eval
    res_meta = svc.verify_proof("import Lean\n#eval 1 + 1\ntheorem t : 1 = 1 := rfl\n")
    assert res_meta["ok"] is False
    assert res_meta["kernel_verified"] is False


def test_rt13_premise_index_loads_kubona_library() -> None:
    idx = PremiseGraphIndex.from_kubona_library()
    assert len(idx.nodes) > 0
    hits = idx.retrieve("CSS orthogonality stabilizer", top_k=3)
    assert len(hits) > 0


def _has_lean436_image() -> bool:
    if shutil.which("docker") is None:
        return False
    try:
        p = subprocess.run(
            ["docker", "image", "inspect", "kubona-lean:4.36.0"],
            capture_output=True, timeout=10,
        )
        return p.returncode == 0
    except Exception:
        return False


@pytest.mark.skipif(not _has_lean436_image(), reason="kubona-lean:4.36.0 image not present locally")
def test_rt11_and_rt12_live_lean436_kernel_verification() -> None:
    svc = LeanProverService(use_docker=True)
    good = "theorem kubona_add_comm_nat (a b : Nat) : a + b = b + a := Nat.add_comm a b\n"
    res = svc.verify_proof(good)
    assert res["ok"] is True, res
    assert res["kernel_verified"] is True
    assert "kubona_add_comm_nat" in res["verified_theorems"]
    assert res["unpermitted_axioms"] == []
