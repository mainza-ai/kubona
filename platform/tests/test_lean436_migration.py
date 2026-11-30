"""Lean 4.36 migration rail (L1/L4/L7/L8).

These are fast unit tests; the live image/comparator tests are separate and
skip when the opt-in `kubona-lean:4.36.0` image is absent.
"""

from __future__ import annotations

import importlib.util
import json
from pathlib import Path

import pytest
from nacl.signing import SigningKey

from kubona.eval import comparator_eval as ce
from kubona.eval.comparator_cli import build_attestation, main
from kubona.eval.comparator_eval import (
    ComparatorChallengeRegistry,
    LeanSandboxConfig,
    _is_infra_failure,
    sandbox_docker_cmd,
    sandbox_export_build_cmd,
    sandbox_export_leanexport_cmd,
    sandbox_export_verify_cmd,
)



def _challenge(tmp_path: Path) -> Path:
    (tmp_path / "Demo.json").write_text(json.dumps({
        "challenge_module": "Demo",
        "solution_module": "DemoSolution",
        "theorem_names": ["demo"],
        "definition_names": [],
        "permitted_axioms": ["propext", "Quot.sound", "Classical.choice"],
    }), encoding="utf-8")
    return tmp_path


def test_default_rail_remains_434(monkeypatch):
    monkeypatch.delenv("KUBONA_LEAN_VERSION", raising=False)
    monkeypatch.delenv("KUBONA_LEAN_IMAGE", raising=False)
    cfg = LeanSandboxConfig.from_env()
    assert cfg.image == "kubona-lean:4.34.1"
    assert cfg.resolved_toolchain() == "4.34.1"
    assert cfg.uses_lake_comparator() is False


def test_env_selects_436(monkeypatch):
    monkeypatch.setenv("KUBONA_LEAN_VERSION", "4.36.0")
    monkeypatch.delenv("KUBONA_LEAN_IMAGE", raising=False)
    cfg = LeanSandboxConfig.from_env()
    assert cfg.image == "kubona-lean:4.36.0"
    assert cfg.resolved_toolchain() == "4.36.0"
    assert cfg.uses_lake_comparator() is True


def test_env_image_override(monkeypatch):
    monkeypatch.setenv("KUBONA_LEAN_VERSION", "4.36.0")
    monkeypatch.setenv("KUBONA_LEAN_IMAGE", "kubona-lean:4.36.0-test")
    cfg = LeanSandboxConfig.from_env()
    assert cfg.image == "kubona-lean:4.36.0-test"
    assert cfg.uses_lake_comparator() is True


def test_env_image_only_infers_toolchain(monkeypatch):
    monkeypatch.delenv("KUBONA_LEAN_VERSION", raising=False)
    monkeypatch.setenv("KUBONA_LEAN_IMAGE", "kubona-lean:4.36.0")
    cfg = LeanSandboxConfig.from_env()
    assert cfg.resolved_toolchain() == "4.36.0"
    assert cfg.uses_lake_comparator() is True


def test_436_source_cmd_uses_lake_comparator(tmp_path):
    cfg = LeanSandboxConfig(image="kubona-lean:4.36.0", toolchain="4.36.0")
    cmd = sandbox_docker_cmd(cfg, tmp_path, "Heisenberg")
    assert cmd[-3:] == [
        "comparator", "--config", "ComparatorChallenges/Heisenberg.json",
    ]
    assert "kubona-lean:4.36.0" in cmd
    assert "--read-only" in cmd and "none" in cmd and "ALL" in cmd


def test_434_source_cmd_still_legacy(tmp_path):
    cmd = sandbox_docker_cmd(LeanSandboxConfig(), tmp_path, "Heisenberg")
    assert cmd[-3:] == [
        "env", "comparator", "ComparatorChallenges/Heisenberg.json",
    ]


def test_export_build_and_replay_cmds(tmp_path):
    cfg = LeanSandboxConfig(image="kubona-lean:4.36.0", toolchain="4.36.0")
    build = sandbox_export_build_cmd(cfg, tmp_path, ["Challenge", "Solution"])
    assert build[-3:] == ["build", "Challenge", "Solution"]
    assert f"{tmp_path}:/workspace:rw" in build
    leanexport = sandbox_export_leanexport_cmd(
        cfg, tmp_path, "Challenge", ["demo", "propext"])
    assert "leanexport" in leanexport
    assert "Challenge" in leanexport and "--" in leanexport
    assert leanexport[-2:] == ["demo", "propext"]
    verify = sandbox_export_verify_cmd(
        cfg, tmp_path, tmp_path / "ComparatorChallenges" / "Demo.json",
        tmp_path / "work" / "Challenge.export",
        tmp_path / "work" / "Solution.export")
    assert f"{tmp_path}:/workspace:ro" in verify
    assert verify[-1] == "--inadvisably-no-sandbox"
    assert "--read-only" in verify and "--network" in verify


def test_export_replay_rejects_outside_workspace(tmp_path):
    cfg = LeanSandboxConfig(image="kubona-lean:4.36.0", toolchain="4.36.0")
    with pytest.raises(ValueError, match="outside the workspace"):
        sandbox_export_verify_cmd(
            cfg, tmp_path, tmp_path / "Demo.json",
            Path("/tmp/not-in-workspace.export"), tmp_path / "S.export")


def test_export_requires_436(tmp_path):
    reg = ComparatorChallengeRegistry(_challenge(tmp_path))
    res = reg.verify_lean4_export(
        "Demo", work_dir=tmp_path,
        challenge_export=tmp_path / "c.export",
        solution_export=tmp_path / "s.export",
        sandbox=LeanSandboxConfig())
    assert res.verification_mode == "verification_unavailable"
    assert res.ok is False
    assert "4.35+" in (res.error_message or "")


def test_export_missing_inputs_fail_closed(tmp_path):
    reg = ComparatorChallengeRegistry(_challenge(tmp_path))
    cfg = LeanSandboxConfig(image="kubona-lean:4.36.0", toolchain="4.36.0")
    orig_avail, orig_present = ce.docker_available, ce.docker_image_present
    ce.docker_available = lambda: True
    ce.docker_image_present = lambda image: True
    try:
        res = reg.verify_lean4_export(
            "Demo", work_dir=tmp_path,
            challenge_export=tmp_path / "missing-c.export",
            solution_export=tmp_path / "missing-s.export",
            sandbox=cfg)
    finally:
        ce.docker_available, ce.docker_image_present = orig_avail, orig_present
    assert res.verification_mode == "verification_unavailable"
    assert "missing" in (res.error_message or "")


def test_bwrap_is_an_infra_failure():
    assert _is_infra_failure("bwrap: Can't mount proc on /proc: Operation not permitted")
    assert _is_infra_failure("bwrap: No permissions to create a new namespace")
    assert _is_infra_failure("error: unknown tactic 'sorryAx'") is False


def test_illegal_axiom_parser():
    from kubona.eval.comparator_eval import _illegal_axiom
    assert _illegal_axiom("error: Illegal axiom detected: 'sorryAx'") == "sorryAx"
    assert _illegal_axiom("error: Illegal axiom detected: 'cheat'") == "cheat"
    assert _illegal_axiom("error: statement do not match") is None


def test_attestation_records_436_toolchain():
    payload = build_attestation(
        ce.VerificationResult(
            challenge_name="Demo", ok=True, axioms_used=["propext"],
            unpermitted_axioms=[], theorem_names=["demo"],
            verification_mode="live_kernel_proven", kernel_execution_skipped=False),
        session_id="s1", challenge="Demo", lean_toolchain="4.36.0")
    assert payload["lean_toolchain"] == "4.36.0"


def test_export_verify_script_refuses_legacy_rail(tmp_path):
    script = Path(__file__).resolve().parents[2] / "scripts" / "comparator-export-verify.py"
    spec = importlib.util.spec_from_file_location("export_verify", script)
    module = importlib.util.module_from_spec(spec)
    assert spec and spec.loader
    spec.loader.exec_module(module)
    assert module.main([
        "--lean-dir", str(tmp_path), "--challenge", "C", "--solution", "S",
        "--theorems", "t", "--toolchain", "4.34.1",
    ]) == 2


def test_cli_export_mode_requires_exports(monkeypatch):
    monkeypatch.setenv("KUBONA_COMPARATOR_PRIVKEY_HEX", SigningKey.generate().encode().hex())
    monkeypatch.setattr("kubona.eval.comparator_cli.docker_available", lambda: True)
    monkeypatch.setattr("kubona.eval.comparator_cli.docker_image_present", lambda image: True)
    assert main(["--challenge", "QuasiRiemannHypothesis", "--session", "s1",
                 "--mode", "export"]) == 2
