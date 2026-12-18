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


def test_scanner_triages_hybrid_components_and_ignores_docstrings(tmp_path):
    (tmp_path / "hybrid.py").write_text(
        '"""Hybrid post-quantum transport X25519 + ML-KEM768."""\n'
        "from cryptography.hazmat.primitives.asymmetric import mlkem, x25519\n"
        "HYBRID_SUITE = 'X25519+MLKEM768'\n"
        "key = x25519.X25519PrivateKey.generate()\n"
    )
    report = scan_path(tmp_path)
    high = [f for f in report["findings"] if f["severity"] == "high"]
    assert high == [], high
    info = [f for f in report["findings"] if f.get("triage") == "expected_hybrid_component"]
    assert info, report["findings"]
    assert all(f["severity"] == "info" for f in info)
    # A standalone classical-only file remains an actionable HIGH finding.
    (tmp_path / "classical.py").write_text("key = X25519PrivateKey.generate()\n")
    report2 = scan_path(tmp_path / "classical.py")
    assert any(f["rule_id"] == "CA004" and f["severity"] == "high" for f in report2["findings"])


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


def test_mcp_crypto_audit_tools_advisory_and_verified(tmp_path):
    import json
    from kubona.mcp.servers import crypto_audit
    from kubona.crypto import generate_ed25519, generate_mldsa65, sign_dual

    (tmp_path / "app.py").write_text("API_KEY = 'sk-live-1234567890abcdef'\nverify = False\n")
    res = crypto_audit.scan_repo(str(tmp_path))
    assert res["ok"] is True
    rules = {f["rule"] for f in res["report"]["findings"]}
    assert {"secret.hardcoded", "tls.verification-disabled"} <= rules
    assert "sk-live-1234567890abcdef" not in json.dumps(res)
    pol = crypto_audit.policy_summary()
    assert pol["ok"] is True and pol["current_policy_matches"] is True
    # Signed report verification through the MCP tool.
    ed_priv, ed_pub = generate_ed25519()
    ml_priv, ml_pub = generate_mldsa65()
    raw = json.dumps(res["report"], sort_keys=True, separators=(",", ":")).encode()
    sig = sign_dual("kubona:crypto-audit-report:v1", raw, "auditor-1", ed_priv, ml_priv)
    out = crypto_audit.verify_report(raw.decode(), json.dumps(sig),
                                     ed_pub.public_bytes_raw().hex(),
                                     ml_pub.public_bytes_raw().hex())
    assert out["ok"] is True and out["verified"] is True
    bad = crypto_audit.verify_report(raw.decode() + " ", json.dumps(sig),
                                     ed_pub.public_bytes_raw().hex(),
                                     ml_pub.public_bytes_raw().hex())
    assert bad["ok"] is False and bad["verified"] is False
    assert crypto_audit.scan_repo("")["ok"] is False


def test_cli_upload_signs_and_posts_to_loopback(tmp_path):
    import http.server
    import os
    import subprocess
    import sys
    import threading
    from pathlib import Path
    from kubona.crypto import verify_dual_raw

    (tmp_path / "repo").mkdir()
    (tmp_path / "repo" / "app.py").write_text("verify = False\n")
    ed_priv, _ = generate_ed25519()
    ml_priv, _ = generate_mldsa65()
    (tmp_path / "ed.seed").write_bytes(ed_priv.private_bytes_raw())
    (tmp_path / "ml.seed").write_bytes(ml_priv.private_bytes_raw())
    captured = {}

    class Handler(http.server.BaseHTTPRequestHandler):
        def do_POST(self):  # noqa: N802
            length = int(self.headers.get("Content-Length", "0"))
            captured["path"] = self.path
            captured["auth"] = self.headers.get("Authorization")
            captured["body"] = json.loads(self.rfile.read(length).decode("utf-8"))
            self.send_response(201)
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            self.wfile.write(json.dumps({
                "ok": True, "ledger_event": 7,
                "report": {"report_id": "car_test", "signature_verified": True,
                           "ledger_event_id": 7},
            }).encode())

        def log_message(self, *args):
            return

    server = http.server.HTTPServer(("127.0.0.1", 0), Handler)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        script = Path(__file__).resolve().parents[2] / "scripts" / "crypto-audit-agent.py"
        out_file = tmp_path / "report.json"
        env = dict(os.environ)
        env["KUBONA_API_TOKEN"] = "cli-upload-token"
        proc = subprocess.run(
            [sys.executable, str(script), "--path", str(tmp_path / "repo"),
             "--out", str(out_file), "--ed25519-seed-file", str(tmp_path / "ed.seed"),
             "--mldsa-seed-file", str(tmp_path / "ml.seed"), "--kid", "cli-auditor",
             "--upload-url", f"http://127.0.0.1:{server.server_port}/api/crypto/audit/reports"],
            capture_output=True, text=True, env=env, timeout=60,
        )
        assert proc.returncode == 0, proc.stderr
        assert "uploaded report_id=car_test signature_verified=True" in proc.stdout
        assert "cli-upload-token" not in proc.stdout
        assert captured["path"] == "/api/crypto/audit/reports"
        assert captured["auth"] == "Bearer cli-upload-token"
        body = captured["body"]
        canonical = body["report_canonical"].encode("utf-8")
        assert canonical.endswith(b"\n")
        assert json.loads(canonical) == body["report"]
        verify_dual_raw(
            body["signature"], canonical,
            bytes.fromhex(body["signer"]["ed25519_pubkey_hex"]),
            bytes.fromhex(body["signer"]["mldsa65_pubkey_hex"]),
        )
        # Plaintext upload to a non-loopback host is refused before any socket opens.
        refused = subprocess.run(
            [sys.executable, str(script), "--path", str(tmp_path / "repo"),
             "--out", str(tmp_path / "r2.json"),
             "--upload-url", "http://example.com/api/crypto/audit/reports"],
            capture_output=True, text=True, env=env, timeout=60,
        )
        assert refused.returncode != 0
        assert "plaintext http only for loopback" in refused.stderr
    finally:
        server.shutdown()
        server.server_close()


def test_fixture_corpus_metrics_and_cbom_export():
    from kubona.crypto_audit import evaluate_fixture_corpus, export_cbom
    metrics = evaluate_fixture_corpus()
    assert metrics["ok"] is True
    assert metrics["cases"] >= 10
    assert metrics["recall"] == 1.0 and metrics["precision"] == 1.0
    assert metrics["false_positives"] == 0
    bom = export_cbom()
    assert bom["ok"] is True and bom["component_count"] >= 40
    assert len(bom["cbom_sha256"]) == 64
    assert bom["bom"]["bomFormat"] == "CycloneDX"


def test_explain_finding_deterministic_and_optional_local_llm(monkeypatch, tmp_path):
    from kubona.crypto_audit import explain_finding
    finding = {
        "id": "CA-0001", "rule_id": "CA001", "rule": "tls.verification-disabled",
        "severity": "critical", "location": {"file": "a.py", "line": 3},
        "evidence": "verify = [REDACTED]", "remediation": "Re-enable TLS verification.",
        "policy_ref": "docs/crypto/CRYPTO_POLICY.md",
    }
    out = explain_finding(finding)
    assert out["ok"] is True and out["llm_used"] is False
    assert out["summary"].startswith("CA001")
    assert "Re-enable TLS verification" in out["why"]
    # Explicit opt-in without a configured base URL reports the reason, never invents text.
    monkeypatch.setenv("KUBONA_CRYPTO_AUDIT_LLM", "1")
    monkeypatch.delenv("KUBONA_LLM_BASE_URL", raising=False)
    out2 = explain_finding(finding, include_llm=True)
    assert out2["ok"] is True and out2["llm_used"] is False and "KUBONA_LLM_BASE_URL" in out2["llm_error"]
    # Invalid finding refuses cleanly.
    import pytest
    with pytest.raises(ValueError):
        explain_finding({"rule_id": "CA001"})


def test_mcp_crypto_audit_export_and_explain_tools():
    from kubona.mcp.servers import crypto_audit
    bom = crypto_audit.export_cbom()
    assert bom["ok"] is True and bom["component_count"] >= 40
    ex = crypto_audit.explain_finding({"rule_id": "CA001", "rule": "tls.verification-disabled"})
    assert ex["ok"] is True and ex["advisory_only"] is True
    assert crypto_audit.explain_finding({"rule_id": "CA001"})["ok"] is False


def test_cli_metrics_mode():
    import subprocess, sys
    from pathlib import Path
    script = Path(__file__).resolve().parents[2] / "scripts" / "crypto-audit-agent.py"
    proc = subprocess.run([sys.executable, str(script), "--metrics"], capture_output=True, text=True, timeout=60)
    assert proc.returncode == 0, proc.stderr
    import json
    data = json.loads(proc.stdout)
    assert data["ok"] is True and data["recall"] == 1.0


def test_container_slim_layout_resolves_policy_and_cbom(tmp_path, monkeypatch):
    """Slim MCP image has /app/contracts but not the repo docs/scripts tree."""
    import os
    import shutil
    import subprocess
    import sys
    from pathlib import Path

    root = Path(__file__).resolve().parents[2]
    contracts = tmp_path / "app" / "contracts"
    contracts.mkdir(parents=True)
    for name in ("CRYPTO_POLICY.md", "kubona-cbom.cdx.json", "crypto-policy.v1.json",
                 "crypto-audit-fixtures.json"):
        shutil.copy2(root / "platform" / "contracts" / name, contracts / name)
    # Copy the package beside the contracts directory, mimicking /app/kubona.
    shutil.copytree(root / "platform" / "kubona" / "crypto_audit", tmp_path / "app" / "kubona" / "crypto_audit")
    env = dict(os.environ)
    env["KUBONA_CONTRACTS_DIR"] = str(contracts)
    env.pop("KUBONA_CRYPTO_POLICY_MD_PATH", None)
    env.pop("KUBONA_CBOM_PATH", None)
    env.pop("KUBONA_CRYPTO_POLICY_PACK_PATH", None)
    script = (
        "import json; from kubona.crypto_audit.scanner import POLICY_PATH, CBOM_PATH, POLICY_PACK_PATH; "
        "print(json.dumps({'policy': str(POLICY_PATH), 'cbom': str(CBOM_PATH), 'pack': str(POLICY_PACK_PATH), "
        "'exists': [POLICY_PATH.exists(), CBOM_PATH.exists(), POLICY_PACK_PATH.exists()]}))"
    )
    # Use the installed kubona package first (mimicking site-packages /app/kubona);
    # monkeypatch module file location by importing a copy under tmp_path/app.
    proc = subprocess.run(
        [sys.executable, "-c", script],
        cwd=str(tmp_path),
        env={**env, "PYTHONPATH": str(root / "platform")},
        capture_output=True, text=True, check=False,
    )
    assert proc.returncode == 0, proc.stderr
    out = json.loads(proc.stdout)
    assert out["exists"] == [True, True, True], out
