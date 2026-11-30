"""Pin and overlay checks for the opt-in Lean 4.36 rail (L1/L2/L7)."""

from __future__ import annotations

import importlib.util
import json
import re
from pathlib import Path

from kubona.eval.comparator_eval import LeanSandboxConfig

ROOT = Path(__file__).resolve().parents[2]
DOCKER436 = ROOT / "platform" / "docker" / "Dockerfile.lean436"
DOCKER434 = ROOT / "platform" / "docker" / "Dockerfile.lean"
BUILD436 = ROOT / "scripts" / "build-lean-sandbox-436.sh"
OVERLAY = ROOT / "platform" / "lean436"
PREP = ROOT / "scripts" / "prepare-lean-436-corpus.py"


def test_436_dockerfile_pins_the_checksummed_assets():
    text = DOCKER436.read_text(encoding="utf-8")
    assert re.search(r"^ARG LEAN_VERSION=4\.36\.0$", text, re.M)
    assert "ARG LEAN_LINUX_AMD64_SHA256=2b7ab1ed8b92d2e6abfaf41344823b510064dbc9c0260cac73eb496ab2dea6eb" in text
    assert "ARG LEAN_LINUX_ARM64_SHA256=35471998152191ef809418ce5bf61f8fc5f209e5e3be05b48bdc4949fdb3e726" in text
    assert "sha256sum -c -" in text
    assert 'arm64) LEAN_ASSET_ARCH="_aarch64"' in text
    assert 'amd64) LEAN_ASSET_ARCH=""' in text
    assert "unsupported TARGETARCH" in text


def test_436_dockerfile_uses_the_bundled_comparator_stack():
    text = DOCKER436.read_text(encoding="utf-8")
    assert "bubblewrap" in text
    assert "/run/user" in text
    assert "lake comparator --help" in text
    assert "lake check --help" in text
    assert "leanexport" in text
    assert "lean-beam-mcp" in text
    assert "git clone" not in text, "4.36 must not build the archived comparator"
    assert "lean4export" not in text or "leanexport" in text
    assert not re.search(r"^FROM\s+leanprover/lean4", text, re.M)


def test_legacy_434_pin_is_unchanged():
    text = DOCKER434.read_text(encoding="utf-8")
    assert re.search(r"^ARG LEAN_VERSION=4\.34\.1$", text, re.M)
    assert "lean-${LEAN_VERSION}-linux${LEAN_ASSET_ARCH}.tar.zst" in text
    assert LeanSandboxConfig().image == "kubona-lean:4.34.1"


def test_overlay_pins_436_and_mathlib():
    assert (OVERLAY / "lean-toolchain").read_text().strip() == "leanprover/lean4:v4.36.0"
    lakefile = (OVERLAY / "lakefile.toml").read_text(encoding="utf-8")
    assert "fc4f59e577feb1a4956671bc04ac18aaaf8cd842" in lakefile
    assert 'name = "mathlib"' in lakefile
    assert 'name = "ComparatorChallenges"' in lakefile


def test_oai_436_pins_record_the_dependency_overlay():
    data = json.loads((OVERLAY / "oai-436-pins.json").read_text())
    assert data["mathlib"]["rev"] == "fc4f59e577feb1a4956671bc04ac18aaaf8cd842"
    assert data["core_pins_from_mathlib_436_manifest"]["batteries"].startswith("b4b25a")
    assert data["core_pins_from_mathlib_436_manifest"]["aesop"].startswith("66ff77")
    assert data["measured"]["jobs"] == 18303


def test_build_script_verifies_the_436_stack():
    text = BUILD436.read_text(encoding="utf-8")
    assert "Dockerfile.lean436" in text
    assert "4.36.0" in text
    assert "comparator --help" in text
    assert "check --help" in text
    assert "lean-beam-mcp" in text


def test_lean_beam_mcp_is_sandboxed_and_opt_in():
    script = ROOT / "scripts" / "lean-beam-mcp.sh"
    text = script.read_text(encoding="utf-8")
    assert "lean-beam-mcp" in text
    assert "--network none" in text
    assert "--cap-drop ALL" in text
    assert "--read-only" in text
    assert "KUBONA_LEAN436_IMAGE" in text
    assert "assistant" in text.lower()


def test_corpus_summarizer_classifies_failures(tmp_path):
    script = ROOT / "scripts" / "summarize-lean436-corpus.py"
    spec = importlib.util.spec_from_file_location("summarize436", script)
    module = importlib.util.module_from_spec(spec)
    assert spec and spec.loader
    spec.loader.exec_module(module)
    text = (
        "PASS ComparatorChallenges/A.lean\n"
        "FAIL ComparatorChallenges/B.lean rc=1\n"
        "ComparatorChallenges/B.lean:1:0: error: Type mismatch\n"
        "FAIL ComparatorChallenges/C.lean rc=124\n"
        "ComparatorChallenges/C.lean:1:0: error: (deterministic) timeout at `whnf`\n"
        "PASS ComparatorChallenges/D.lean\n")
    passed, failures = module.parse(text)
    assert len(passed) == 2 and len(failures) == 2
    assert {f["category"] for f in failures} == {
        "Mathlib API/elaboration", "heartbeat/timeout"}
    markdown = module.render(passed, failures, total=4)
    assert "Passed: **2**" in markdown and "Failed: **2**" in markdown


def test_prepare_script_materializes_the_overlay(tmp_path):
    source = tmp_path / "source"
    overlay = tmp_path / "overlay"
    out = tmp_path / "out"
    source.mkdir()
    overlay.mkdir()
    (source / "Demo.lean").write_text("theorem demo : 1 = 1 := rfl\n")
    (source / "Demo.json").write_text('{"challenge_module":"Demo"}\n')
    for name, body in (
        ("lean-toolchain", "leanprover/lean4:v4.36.0\n"),
        ("lakefile.toml", 'name = "x"\n'),
        ("README.md", "# x\n"),
    ):
        (overlay / name).write_text(body)
    spec = importlib.util.spec_from_file_location("prepare436", PREP)
    module = importlib.util.module_from_spec(spec)
    assert spec and spec.loader
    spec.loader.exec_module(module)
    manifest = module.prepare(source, overlay, out, force=True)
    assert manifest["lean_files"] == 1 and manifest["json_files"] == 1
    assert (out / "ComparatorChallenges" / "Demo.lean").is_file()
    assert (out / "ComparatorChallenges" / "Demo.json").is_file()
    assert (out / "lean-toolchain").read_text().strip() == "leanprover/lean4:v4.36.0"
    stored = json.loads((out / "manifest.json").read_text())
    assert stored["mathlib_rev"] == "fc4f59e577feb1a4956671bc04ac18aaaf8cd842"
    assert len(stored["files"]) == 2


def test_prepare_applies_overlay_patches(tmp_path):
    source = tmp_path / "source"
    overlay = tmp_path / "overlay"
    out = tmp_path / "out"
    source.mkdir()
    overlay.mkdir()
    (source / "Demo.lean").write_text("theorem demo : 1 = 1 := by sorry\n")
    for name in ("lean-toolchain", "lakefile.toml", "README.md"):
        (overlay / name).write_text("x\n")
    patches = overlay / "patches"
    patches.mkdir()
    (patches / "Demo.patch").write_text(
        "--- a/ComparatorChallenges/Demo.lean\n"
        "+++ b/ComparatorChallenges/Demo.lean\n"
        "@@ -1 +1 @@\n"
        "-theorem demo : 1 = 1 := by sorry\n"
        "+theorem demo : 1 = 1 := rfl\n")
    spec = importlib.util.spec_from_file_location("prepare436c", PREP)
    module = importlib.util.module_from_spec(spec)
    assert spec and spec.loader
    spec.loader.exec_module(module)
    manifest = module.prepare(source, overlay, out, force=True)
    assert manifest["patches"] == ["Demo.patch"]
    assert "rfl" in (out / "ComparatorChallenges" / "Demo.lean").read_text()


def test_prepare_script_refuses_nonempty_without_force(tmp_path):
    source = tmp_path / "source"
    overlay = tmp_path / "overlay"
    out = tmp_path / "out"
    source.mkdir()
    overlay.mkdir()
    (source / "Demo.lean").write_text("theorem demo : 1 = 1 := rfl\n")
    for name in ("lean-toolchain", "lakefile.toml", "README.md"):
        (overlay / name).write_text("x\n")
    out.mkdir()
    (out / "existing").write_text("x")
    spec = importlib.util.spec_from_file_location("prepare436b", PREP)
    module = importlib.util.module_from_spec(spec)
    assert spec and spec.loader
    spec.loader.exec_module(module)
    try:
        module.prepare(source, overlay, out, force=False)
    except SystemExit as exc:
        assert "not empty" in str(exc)
    else:  # pragma: no cover
        raise AssertionError("non-empty output must be refused without --force")
