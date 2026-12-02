"""Wave 5 verification tests: Lean 4.36 hardening, release pin checks & doctor lock sync."""

from __future__ import annotations

from pathlib import Path
from unittest import mock

from kubona.eval import comparator_eval as ce
from kubona.eval import lean_release as lr
from kubona import run as kubona_run


def test_comparator_refuses_unsandboxed_host_lake_fallback(tmp_path: Path) -> None:
    """P1-11: Even when host `lake` exists, verify_challenge never runs unsandboxed."""
    eng = ce.ComparatorChallengeRegistry()
    fake_lake = tmp_path / "lake"
    fake_lake.write_text("#!/bin/sh\necho ok\n", encoding="utf-8")
    fake_lake.chmod(0o755)

    with mock.patch.dict("os.environ", {"LAKE_BIN": str(fake_lake)}), mock.patch(
        "kubona.eval.comparator_eval.subprocess.run"
    ) as run_mock:
        res = eng.verify_lean4_live(
            "ThreeStateSupercritical",
            lean_source_path=str(tmp_path),
            sandbox=None,
        )
        assert res.ok is False
        assert res.verification_mode == "verification_unavailable"
        assert res.kernel_execution_skipped is True
        run_mock.assert_not_called()


def test_lean_release_validates_dockerfile_436_digests() -> None:
    """P2-09: local_issues must validate Dockerfile.lean436 amd64/arm64 SHA-256 digests."""
    root = Path(__file__).resolve().parents[2]
    pins = lr.read_pins(root)
    assert lr.local_issues(pins) == []

    bad = lr.LeanPins(
        contracts_toolchain=pins.contracts_toolchain,
        submodule_toolchain=pins.submodule_toolchain,
        docker_version=pins.docker_version,
        docker_amd64_sha=pins.docker_amd64_sha,
        docker_arm64_sha=pins.docker_arm64_sha,
        docker436_version="4.36.0",
        docker436_amd64_sha="not-a-sha256",
        docker436_arm64_sha=pins.docker436_arm64_sha,
        overlay_toolchain="4.36.0",
        mathlib_rev=pins.mathlib_rev,
        submodule_commit=pins.submodule_commit,
        gitmodules_url=pins.gitmodules_url,
    )
    issues = lr.local_issues(bad)
    assert any("Dockerfile.lean436 amd64 SHA-256" in i for i in issues)


def test_doctor_uv_lock_sync_reports_clean_or_drift() -> None:
    """P3-01: _doctor_uv_lock_sync returns a (text, ok) tuple without raising."""
    text, ok = kubona_run._doctor_uv_lock_sync()
    assert isinstance(text, str) and len(text) > 0
    assert isinstance(ok, bool)
