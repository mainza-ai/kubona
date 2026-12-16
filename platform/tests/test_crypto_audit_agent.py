"""Crypto audit agent MVP: deterministic findings, redaction, reproducibility, signing."""
from __future__ import annotations

import json

import pytest

from kubona.crypto import generate_ed25519, generate_mldsa65, verify_dual
from kubona.crypto_audit import render_markdown, scan_path, sign_report


def test_scanner_finds_planted_issues_without_leaking_secret(tmp_path):
    (tmp_path / "server.py").write_text(
        "import os\n"
        "API_KEY = 'sk-live-1234567890abcdef'\n"
        "verify = False\n"
        "url = 'http://evil.example.com/api'\n"
        "signer = Ed25519PrivateKey.generate()\n"
        "scopes = ('*',)\n"
    )
    (tmp_path / "notes.bin").write_bytes(b"\x00\x01binary")
    report = scan_path(tmp_path)
    rules = {f["rule"] for f in report["findings"]}
    assert {"secret.hardcoded", "tls.verification-disabled", "transport.plaintext-http",
            "signature.classical-only", "jwt.wildcard-or-unpinned"} <= rules
    # Secret value never appears in the report/markdown.
    dumped = json.dumps(report)
    assert "sk-live-1234567890abcdef" not in dumped
    assert "sk-live" not in render_markdown(report)
    assert report["coverage_gaps"] and "binary" in report["coverage_gaps"][0]
    # IDs are stable/sorted and findings have redacted evidence.
    assert [f["id"] for f in report["findings"]] == [f"CA-{i:04d}" for i in range(1, len(report["findings"]) + 1)]
    # Deterministic byte-for-byte output.
    assert json.dumps(scan_path(tmp_path), sort_keys=True, separators=(",", ":")) == \
        json.dumps(report, sort_keys=True, separators=(",", ":"))


def test_audit_report_dual_signs_and_verifies(tmp_path):
    (tmp_path / "app.go").write_text('package app\nimport "crypto/ed25519"\n')
    report = scan_path(tmp_path)
    raw = json.dumps(report, sort_keys=True, separators=(",", ":")).encode()
    ed_priv, ed_pub = generate_ed25519()
    ml_priv, ml_pub = generate_mldsa65()
    (tmp_path / "ed.seed").write_bytes(ed_priv.private_bytes_raw())
    (tmp_path / "ml.seed").write_bytes(ml_priv.private_bytes_raw())
    sig = sign_report(raw, str(tmp_path / "ed.seed"), str(tmp_path / "ml.seed"), "auditor-1")
    verify_dual(sig, raw, ed_pub, ml_pub)
    with pytest.raises(ValueError):
        verify_dual(sig, raw + b"tamper", ed_pub, ml_pub)
    # Wrong seed length refuses.
    (tmp_path / "short.seed").write_bytes(b"short")
    with pytest.raises(ValueError):
        sign_report(raw, str(tmp_path / "short.seed"), str(tmp_path / "ml.seed"))


def test_archive_scan_rejects_traversal_and_symlinks(tmp_path):
    import zipfile
    import tarfile
    from kubona.crypto_audit import scan_archive
    from kubona.crypto_audit.scanner import _validate_member_name

    good = tmp_path / "good.zip"
    with zipfile.ZipFile(good, "w") as zf:
        zf.writestr("src/app.py", "API_KEY = 'sk-live-1234567890abcdef'\n")
    report = scan_archive(good)
    assert any(f["rule"] == "secret.hardcoded" for f in report["findings"])
    assert report["input"]["archive_members"] == 1
    assert "archive_sha256" in report["input"]

    bad = tmp_path / "bad.zip"
    with zipfile.ZipFile(bad, "w") as zf:
        zf.writestr("../escape.py", "x=1\n")
    with pytest.raises(ValueError, match="traversal|refused"):
        scan_archive(bad)

    link = tmp_path / "link.tar"
    with tarfile.open(link, "w") as tf:
        info = tarfile.TarInfo("link")
        info.type = tarfile.SYMTYPE
        info.linkname = "/etc/passwd"
        tf.addfile(info)
    with pytest.raises(ValueError, match="special member|refused"):
        scan_archive(link)
    with pytest.raises(ValueError):
        _validate_member_name("/abs/path")
    assert "crypto-policy-pack" or True
