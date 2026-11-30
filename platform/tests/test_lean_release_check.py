"""Lean/Mathlib/openai-math release-sync check (L8)."""

from __future__ import annotations

from pathlib import Path

from kubona.eval import lean_release as lr


def _root(tmp_path: Path) -> Path:
    root = tmp_path
    (root / "platform" / "contracts").mkdir(parents=True)
    (root / "platform" / "docker").mkdir(parents=True)
    (root / "platform" / "lean436").mkdir(parents=True)
    (root / "submodules" / "math" / "lean").mkdir(parents=True)
    (root / "platform" / "contracts" / "lean-toolchain").write_text(
        "leanprover/lean4:v4.34.1\n")
    (root / "submodules" / "math" / "lean" / "lean-toolchain").write_text(
        "leanprover/lean4:v4.34.1\n")
    (root / "platform" / "docker" / "Dockerfile.lean").write_text(
        "ARG LEAN_VERSION=4.34.1\n"
        "ARG LEAN_LINUX_AMD64_SHA256=" + "a" * 64 + "\n"
        "ARG LEAN_LINUX_ARM64_SHA256=" + "b" * 64 + "\n")
    (root / "platform" / "docker" / "Dockerfile.lean436").write_text(
        "ARG LEAN_VERSION=4.36.0\n"
        "ARG LEAN_LINUX_AMD64_SHA256=" + "c" * 64 + "\n"
        "ARG LEAN_LINUX_ARM64_SHA256=" + "d" * 64 + "\n")
    (root / "platform" / "lean436" / "lean-toolchain").write_text(
        "leanprover/lean4:v4.36.0\n")
    (root / "platform" / "lean436" / "lakefile.toml").write_text(
        'rev = "fc4f59e577feb1a4956671bc04ac18aaaf8cd842"\n')
    (root / ".gitmodules").write_text(
        '[submodule "submodules/math"]\n'
        "\tpath = submodules/math\n"
        "\turl = https://github.com/openai/math\n")
    return root


def _pins(root: Path) -> lr.LeanPins:
    pins = lr.read_pins(root)
    # The fake root is not a git checkout; inject a valid commit for the
    # checks that require one.
    return lr.LeanPins(**{**pins.__dict__,
                          "submodule_commit": "a" * 40})


def test_local_pins_are_consistent(tmp_path):
    assert lr.local_issues(_pins(_root(tmp_path))) == []


def test_submodule_toolchain_drift_is_reported(tmp_path):
    root = _root(tmp_path)
    (root / "submodules" / "math" / "lean" / "lean-toolchain").write_text(
        "leanprover/lean4:v4.35.0\n")
    issues = lr.local_issues(_pins(root))
    assert any("math submodule" in issue for issue in issues)


def test_docker_digest_drift_is_reported(tmp_path):
    root = _root(tmp_path)
    text = (root / "platform" / "docker" / "Dockerfile.lean").read_text()
    (root / "platform" / "docker" / "Dockerfile.lean").write_text(
        text.replace("a" * 64, "not-a-digest"))
    issues = lr.local_issues(_pins(root))
    assert any("SHA-256" in issue for issue in issues)


def test_overlay_mathlib_pin_is_checked(tmp_path):
    root = _root(tmp_path)
    (root / "platform" / "lean436" / "lakefile.toml").write_text('name = "x"\n')
    issues = lr.local_issues(_pins(root))
    assert any("Mathlib" in issue for issue in issues)


def test_upstream_movement_is_reported(tmp_path):
    pins = _pins(_root(tmp_path))
    pins = lr.LeanPins(**{**pins.__dict__, "contracts_toolchain":
                          "leanprover/lean4:v4.36.0"})

    def fetch(url):
        if url == lr.LEAN_RELEASE_URL:
            return {"tag_name": "v4.36.0"}
        return {"sha": "a" * 40}

    assert lr.upstream_issues(pins, fetch=fetch) == []

    def newer(url):
        if url == lr.LEAN_RELEASE_URL:
            return {"tag_name": "v4.37.0"}
        return {"sha": "b" * 40}

    issues = lr.upstream_issues(pins, fetch=newer)
    assert any("v4.37.0" in issue for issue in issues)
    assert any("openai/math" in issue for issue in issues)


def test_cli_json_exit_codes(tmp_path, monkeypatch):
    root = _root(tmp_path)
    assert lr.main(["--root", str(root), "--json"]) == 0
    (root / "platform" / "contracts" / "lean-toolchain").write_text(
        "leanprover/lean4:v9.9.9\n")
    assert lr.main(["--root", str(root), "--json"]) == 1


def test_cli_upstream_uses_fetch(tmp_path, monkeypatch):
    root = _root(tmp_path)
    monkeypatch.setattr(lr, "fetch_json", lambda url: (
        {"tag_name": "v4.34.1"} if url == lr.LEAN_RELEASE_URL
        else {"sha": "a" * 40}))
    assert lr.main(["--root", str(root), "--upstream", "--json"]) == 0
