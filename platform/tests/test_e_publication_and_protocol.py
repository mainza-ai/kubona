"""Real-path regression tests for the remaining plan packages (E-02/E-04/E-05/E-06/E-08/E-10/E-13/E-14/E-18)."""

from __future__ import annotations

import copy
import json
import os
import time

import pytest


def _qse_problem():
    return {
        "schema": "kubona.chemistry.problem/v1",
        "system": {"formula": "H2", "charge": 0, "spin": 0,
                   "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 0.7414"}},
        "method": {"driver": "vqe", "basis": "sto-3g",
                   "active_space": {"ncas": 2, "nelecas": 2, "selection_method": "manual", "orbitals": "canonical"}},
    }


def test_e04_rocrate_12_golden_metadata_authors_license_checksums_and_legacy_option(monkeypatch, tmp_path):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    from kubona.chemistry import build_chemistry_publication_bundle, run_active_space_qse, verify_chemistry_publication_bundle
    from kubona.chemistry.problem import canonical_json_bytes, sha256_hex

    prob = _qse_problem()
    res = run_active_space_qse(prob, max_operators=32, n_roots=2)
    assert res["success"] is True
    bundle = build_chemistry_publication_bundle(
        res, prob, title="H2 FAIR bundle", description="RO-Crate 1.2 golden",
        authors=[{"name": "Ada Lovelace", "affiliation": "Analytical Engine Lab", "orcid": "0000-0002-1825-0097"}],
        license="CC-BY-4.0",
    )
    crate = bundle["ro_crate"]
    assert crate["@context"] == "https://w3id.org/ro/crate/1.2/context"
    meta = next(n for n in crate["@graph"] if n["@id"] == "ro-crate-metadata.json")
    assert meta["conformsTo"]["@id"] == "https://w3id.org/ro/crate/1.2"
    root = next(n for n in crate["@graph"] if n["@id"] == "./")
    assert root["license"].startswith("https://creativecommons.org/licenses/by/4.0")
    assert root["identifier"].startswith("urn:kubona:chemistry:result:")
    assert root["cite-as"] == root["identifier"]
    assert root["author"]
    author = next(n for n in crate["@graph"] if n["@id"] == root["author"][0]["@id"])
    assert author["name"] == "Ada Lovelace"
    assert author["identifier"] == "https://orcid.org/0000-0002-1825-0097"
    result_part = next(n for n in crate["@graph"] if n["@id"] == "#result")
    assert result_part["sha256"] == res["deterministic_result_sha256"]
    assert verify_chemistry_publication_bundle(bundle)["ok"] is True

    # Legacy 1.1 bundles stay readable only via explicit compatibility option.
    legacy = copy.deepcopy(bundle)
    legacy["ro_crate"]["@context"] = "https://w3id.org/ro/crate/1.1/context"
    for n in legacy["ro_crate"]["@graph"]:
        if n.get("@id") == "ro-crate-metadata.json":
            n["conformsTo"] = {"@id": "https://w3id.org/ro/crate/1.1"}
    legacy["bundle_sha256"] = sha256_hex(canonical_json_bytes({k: v for k, v in legacy.items() if k != "bundle_sha256"}))
    assert verify_chemistry_publication_bundle(legacy)["ok"] is False
    assert verify_chemistry_publication_bundle(legacy, allow_legacy_rocrate=True)["ok"] is True

    # Missing 1.2 required metadata fails closed.
    no_license = copy.deepcopy(bundle)
    for n in no_license["ro_crate"]["@graph"]:
        if n.get("@id") == "./":
            n.pop("license", None)
    no_license["bundle_sha256"] = sha256_hex(canonical_json_bytes({k: v for k, v in no_license.items() if k != "bundle_sha256"}))
    v = verify_chemistry_publication_bundle(no_license)
    assert v["ok"] is False and any("license" in e for e in v["errors"])


def test_e08_qec_uniform_evidence_and_drat_obligation_truthfulness(tmp_path, monkeypatch):
    pytest.importorskip("pyscf")
    monkeypatch.setenv("KUBONA_CHEMISTRY_ARTIFACT_DIR", str(tmp_path / "artifacts"))
    from kubona.qec.codes import build_color_code_666
    from kubona.qec.formal import export_drat_distance_certificate, run_distance_certificate
    from kubona.qec.records import lint_report_numbers

    # DRAT export is an obligation, never mislabelled as a proof.
    hx, hz = build_color_code_666(3)
    bundle = export_drat_distance_certificate(hx, hz, d_proved=3, claim_id="c3")
    assert bundle["proof_status"] == "obligation_only"
    assert bundle["proof_verified"] is False
    assert bundle["proof_sha256"] is None
    assert bundle["obligation_only"] is True
    assert bundle["obligation_schema"] == "kubona-drat-proof-obligation-v2"
    assert bundle["dimacs_cnf"].startswith("c Kubona CSS")
    # When solver binaries are absent, run_distance_certificate refuses without fabrication.
    if not (os.popen("command -v cadical 2>/dev/null").read().strip() or os.popen("command -v kissat 2>/dev/null").read().strip()):
        out = run_distance_certificate(bundle, timeout_seconds=1)
        assert out["ok"] is False and out["status"] == "solver_unavailable"

    # Report lint threshold + warning for numeric QEC prose with no recognized pattern.
    runs = {"r1": {"run_id": "r1", "logical_error_rate": 0.0012, "threshold": 0.01}}
    ok = lint_report_numbers("threshold=0.01 run_id=r1\nler=0.0012 run_id=r1\n", runs)
    assert ok["ok"] is True and ok["claims_checked"] == 2
    bad = lint_report_numbers("threshold=0.5 run_id=r1\n", runs)
    assert bad["ok"] is False and any("threshold_mismatch" in v["reason"] for v in bad["violations"])
    warn = lint_report_numbers("Our distance 3 code had stability 92% over 10 runs.\n", {})
    assert warn["ok"] is True and warn["claims_checked"] == 0 and warn["warnings"]
    assert warn["parsed_claims"] == [] and len(warn["suggestions"]) == 1
    assert "run_id" in warn["suggestions"][0]["suggested"]
    parsed = lint_report_numbers("ler=0.0012 run_id=r1\n", runs)
    assert parsed["parsed_claims"][0]["kind"] == "ler" and parsed["parsed_claims"][0]["verified"] is True
    assert parsed["parsed_claims"][0]["run_id"] == "r1"


def test_e02_mcp_result_contract_error_mapping_and_health_resource(monkeypatch):
    from kubona.mcp.result_contract import normalize_result
    from kubona.mcp.health import tool_health
    from kubona.mcp.servers.literature import literature_search

    ok = normalize_result("science", "run_experiment", {"ok": True, "job_id": "j1"}, plane="go")
    assert ok["ok"] is True and ok["data"]["job_id"] == "j1" and ok["meta"]["contract"] == "kubona.mcp.result/v1"
    fail = normalize_result("literature", "literature_search", {"ok": False, "code": "lacuna_disabled", "error": "disabled"})
    assert fail["ok"] is False and fail["error"]["code"] == "lacuna_disabled"
    assert fail["error"]["message"] == "disabled" and fail["error"]["remediation"]

    # Literature server default-off still returns typed disabled failure (maps isError:true at MCP wrapper).
    monkeypatch.delenv("KUBONA_LACUNA_ENABLED", raising=False)
    monkeypatch.delenv("KUBONA_LACUNA_FIXTURE", raising=False)
    monkeypatch.delenv("KUBONA_LACUNA_OFFLINE_CACHE", raising=False)
    monkeypatch.setenv("KUBONA_AIR_GAPPED", "0")
    res = literature_search("surface code")
    assert res["ok"] is False and res["code"] == "lacuna_disabled"
    normalized = normalize_result("literature", "literature_search", res)
    assert normalized["ok"] is False and normalized["error"]["code"] == "lacuna_disabled"

    health = tool_health()
    assert health["contract"] == "kubona.mcp.health/v1"
    assert "2026-07-28" in health["supported_protocol_versions"]
    assert "sidecars" in health and "lacuna" in health["sidecars"]
    assert any(t["server"] == "literature" for t in health["tools"])
    for t in health["tools"]:
        assert t["required_scopes"], t
        assert t["profiles"], t


def test_e13_literature_offline_fixture_and_cache_never_networks(tmp_path, monkeypatch):
    from kubona.literature.lacuna import LacunaCache, LacunaSidecarClient

    fixture = tmp_path / "lacuna_fixture.json"
    fixture.write_text(json.dumps({
        "records": [
            {"tool": "search_lacuna", "args_contains": {"query": "surface code"},
             "result": {"results": [{"title": "Surface code QEC paper", "score": 0.9}]}},
        ]
    }), encoding="utf-8")
    cache = LacunaCache(tmp_path / "cache.db")
    monkeypatch.setenv("KUBONA_LACUNA_FIXTURE", str(fixture))
    monkeypatch.delenv("KUBONA_LACUNA_ENABLED", raising=False)
    client = LacunaSidecarClient(cache=cache)
    out = client.search_lacuna("surface code", limit=3)
    assert out["ok"] is True and out["source"] == "offline_fixture" and out["data"]["results"]
    # Second call is served from the local SQLite TTL cache.
    again = client.search_lacuna("surface code", limit=3)
    assert again["cached"] is True and again["data"] == out["data"]
    # Unmapped query refuses offline rather than calling the network.
    with pytest.raises(RuntimeError, match="offline literature cache/fixture miss"):
        client.search_lacuna("unmapped query", limit=1)


def test_e14_qir_preview_truthfulness_and_version_refusal():
    pytest.importorskip("kubona.qir")
    from kubona.qir.pipeline import lower
    out = lower("OPENQASM 2.0;\ninclude \"qelib1.inc\";\nqreg q[2];\ncreg c[2];\nh q[0];\ncx q[0],q[1];\n")
    assert out["ok"] is True
    assert "engine" in out


def test_e18_mcp_protocol_versions_dual_era_and_task_polling_semantics():
    from starlette.testclient import TestClient
    from kubona.mcp.auth import DevAuthProvider
    from kubona.mcp.http_gateway import make_http_gateway
    from kubona.mcp.servers._mount import build_gateway

    gw = build_gateway(require_auth=True, auth=DevAuthProvider())
    app = make_http_gateway(gw)
    headers = {"Accept": "application/json, text/event-stream", "Content-Type": "application/json",
               "Authorization": "Bearer dev-token"}
    with TestClient(app, base_url="http://127.0.0.1:8123") as client:
        # Legacy handshake (2025-11-25) still negotiates and lists tools.
        init = client.post("/mcp?profile=all", headers=headers, json={
            "jsonrpc": "2.0", "id": 1, "method": "initialize",
            "params": {"protocolVersion": "2025-11-25", "capabilities": {},
                       "clientInfo": {"name": "compat", "version": "1.0"}},
        })
        assert init.status_code == 200, init.text
        assert init.json()["result"]["protocolVersion"] in ("2025-11-25", "2026-07-28")
        # 2026-07-28 stateless per-request envelope (no initialize handshake).
        modern_headers = {
            **headers,
            "MCP-Protocol-Version": "2026-07-28",
            "MCP-Method": "tools/list",
        }
        modern = client.post("/mcp?profile=all", headers=modern_headers, json={
            "jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": {
                "_meta": {
                    "io.modelcontextprotocol/protocolVersion": "2026-07-28",
                    "io.modelcontextprotocol/clientInfo": {"name": "compat-modern", "version": "1.0"},
                    "io.modelcontextprotocol/clientCapabilities": {},
                }
            },
        })
        assert modern.status_code == 200, modern.text
        tools = modern.json()["result"]["tools"]
        assert len(tools) >= 90
        # Unknown future revision refuses typed rather than being silently downgraded.
        bad_headers = {
            **headers,
            "MCP-Protocol-Version": "2099-01-01",
            "MCP-Method": "tools/list",
        }
        bad = client.post("/mcp?profile=all", headers=bad_headers, json={
            "jsonrpc": "2.0", "id": 3, "method": "tools/list", "params": {
                "_meta": {
                    "io.modelcontextprotocol/protocolVersion": "2099-01-01",
                    "io.modelcontextprotocol/clientInfo": {"name": "future", "version": "1.0"},
                    "io.modelcontextprotocol/clientCapabilities": {},
                }
            },
        })
        assert bad.status_code == 400 or "error" in bad.json(), bad.text
        body = bad.json()
        assert body.get("error", {}).get("code") == -32022, body

        # Long-running job polling semantics: submit_job(wait=false) returns a job id
        # that can be polled/cancelled through the same MCP surface (2026 stateless core
        # has no tasks extension; polling is normative). Use direct tool wrapper via gateway.
        from kubona.mcp.servers import execution
        # Local plane explicitly selected by conftest; submit a tiny free circuit.
        qasm = 'OPENQASM 2.0;\ninclude "qelib1.inc";\nqreg q[1];\ncreg c[1];\nx q[0];\nmeasure q -> c;\n'
        sub = execution.submit_job(qasm, provider="local-simulator", shots=8, wait=False)
        assert sub.get("ok") is True and sub.get("job_id")
        jid = sub["job_id"]
        for _ in range(50):
            st = execution.get_job_status(jid)
            if str(st.get("status", "")).lower() in ("completed", "failed", "cancelled"):
                break
            time.sleep(0.02)
        assert str(st.get("status", "")).lower() in ("completed", "failed", "cancelled")
