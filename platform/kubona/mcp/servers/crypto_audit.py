"""Crypto audit MCP server (advisory, read-only, deterministic).

Tools: scan_repo (local path or archive), verify_report (dual signature),
policy_summary. Never modifies files, never executes scanned code, never
uses network; secret-shaped findings are redacted by the scanner.
"""
from __future__ import annotations

from kubona.mcp.schemas import (
    CryptoCBOMResult,
    CryptoExplainFindingResult,
    CryptoPolicySummaryResult,
    CryptoScanResult,
    CryptoVerifyReportResult,
)

import json

from mcp.server.mcpserver import MCPServer

from kubona.crypto_audit import explain_finding as _explain_finding
from kubona.crypto_audit import export_cbom as _export_cbom
from kubona.crypto_audit import scan_archive, scan_path
from kubona.crypto_audit.scanner import POLICY_PACK_PATH, POLICY_PATH, _sha256_bytes
from kubona.crypto import verify_dual_raw
from kubona.security.tenant import CrossTenantRefusal  # noqa: F401

mcp = MCPServer(
    "kubona-crypto-audit",
    instructions=(
        "Advisory deterministic cryptographic audit. scan_repo inspects a local "
        "directory or archive read-only and reports findings/CBOM diff with "
        "redacted evidence; verify_report verifies a dual Ed25519+ML-DSA-65 "
        "signed report; policy_summary returns the policy pack digest."
    ),
)


def scan_repo(path: str, archive: bool = False, max_files: int = 500) -> CryptoScanResult:
    """Advisory read-only crypto audit of a local directory or archive.

    Does not modify or execute scanned content; evidence is redacted. Returns
    a deterministic report plus CBOM diff; coverage gaps are explicit.
    """
    try:
        if not isinstance(path, str) or not path.strip():
            return {"ok": False, "error": "path is required"}
        if max_files < 1 or max_files > 2000:
            return {"ok": False, "error": "max_files must be in 1..2000"}
        if archive:
            report = scan_archive(path, max_files=max_files)
        else:
            report = scan_path(path, max_files=max_files)
        return {"ok": True, "report": report}
    except Exception as e:  # noqa: BLE001 - typed refusal, never crash server
        return {"ok": False, "error": str(e)}


def verify_report(report_text: str, signature_text: str,
                  ed25519_pubkey_hex: str, mldsa65_pubkey_hex: str) -> CryptoVerifyReportResult:
    """Verify a dual-signed report against raw public keys."""
    import base64
    try:
        env = json.loads(signature_text) if isinstance(signature_text, str) else signature_text
        payload = report_text.encode("utf-8") if isinstance(report_text, str) else bytes(report_text)
        ed_raw = bytes.fromhex(ed25519_pubkey_hex.strip())
        ml_raw = bytes.fromhex(mldsa65_pubkey_hex.strip())
        verify_dual_raw(env, payload, ed_raw, ml_raw)
        return {"ok": True, "verified": True, "alg": env.get("alg", [])}
    except Exception as e:  # noqa: BLE001
        return {"ok": False, "verified": False, "error": str(e)}
    finally:
        _ = base64


def policy_summary() -> CryptoPolicySummaryResult:
    """Return the crypto policy digest and approved/forbidden sets."""
    try:
        pack = json.loads(POLICY_PACK_PATH.read_text())
    except Exception as e:  # noqa: BLE001
        return {"ok": False, "error": f"policy pack unavailable: {e}"}
    if not POLICY_PATH.exists():
        return {"ok": False, "error": f"policy markdown unavailable: {POLICY_PATH}"}
    return {
        "ok": True,
        "policy_path": pack["policy_path"],
        "policy_sha256": pack["policy_sha256"],
        "approved": pack["approved"],
        "forbidden": pack["forbidden"],
        "metadata_required": pack["metadata_required"],
        "current_policy_matches": pack["policy_sha256"] == "sha256:" + _sha256_bytes(POLICY_PATH.read_bytes()),
    }


def export_cbom() -> CryptoCBOMResult:
    """Return the tracked CycloneDX CBOM with digest and count."""
    try:
        return _export_cbom()
    except Exception as e:  # noqa: BLE001
        return {"ok": False, "error": str(e)}


def explain_finding(finding: dict, include_local_llm: bool = False) -> CryptoExplainFindingResult:
    """Explain one finding; optional local-LLM enrichment is opt-in."""
    try:
        return _explain_finding(finding, include_llm=include_local_llm)
    except Exception as e:  # noqa: BLE001
        return {"ok": False, "error": str(e)}


mcp.add_tool(scan_repo, name="scan_repo",
             description="Advisory read-only crypto audit of a local directory or archive (redacted evidence, explicit coverage gaps).")
mcp.add_tool(verify_report, name="verify_report",
             description="Verify a dual Ed25519+ML-DSA-65 signed crypto audit report.")
mcp.add_tool(policy_summary, name="policy_summary",
             description="Return the tracked crypto policy pack digest and approved/forbidden algorithms.")
mcp.add_tool(export_cbom, name="export_cbom",
             description="Return the tracked CycloneDX CBOM with sha256 digest and component count.")
mcp.add_tool(explain_finding, name="explain_finding",
             description="Explain one redacted audit finding with remediation; optional local LLM enrichment is opt-in.")
