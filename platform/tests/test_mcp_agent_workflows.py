"""Phase 1/3/5 end-to-end tests for Kubona's standard MCP Streamable HTTP (/mcp),
profile scoping, MCP Resources, MCP Prompts, server instructions, science tools,
and mcp-config generator."""

from __future__ import annotations

import json
import re
from pathlib import Path

from starlette.testclient import TestClient

from kubona.mcp.auth import DevAuthProvider
from kubona.mcp.http_gateway import make_http_gateway
from kubona.mcp.servers import science
from kubona.mcp.servers._mount import build_gateway
from kubona.mcp.unified import PROFILES
from kubona.run import _cli

BELL_QASM = (
    "OPENQASM 2.0;\n"
    'include "qelib1.inc";\n'
    "qreg q[2];\n"
    "creg c[2];\n"
    "h q[0];\n"
    "cx q[0],q[1];\n"
    "measure q -> c;\n"
)


def _rpc_post(client: TestClient, path: str, method: str, params: dict | None = None,
              token: str | None = "dev-token", req_id: int = 1):
    headers = {
        "Accept": "application/json, text/event-stream",
        "Content-Type": "application/json",
    }
    if token is not None:
        headers["Authorization"] = f"Bearer {token}"
    payload: dict = {"jsonrpc": "2.0", "id": req_id, "method": method}
    if params is not None:
        payload["params"] = params
    return client.post(path, headers=headers, json=payload)


def _make_client():
    auth = DevAuthProvider()
    gw = build_gateway(require_auth=True, auth=auth)
    app = make_http_gateway(gw)
    return TestClient(app, base_url="http://127.0.0.1:8123")


def test_mcp_auth_and_profile_fail_closed():
    with _make_client() as client:
        # Unauthenticated -> 401
        r = _rpc_post(client, "/mcp", "initialize", {
            "protocolVersion": "2025-03-26",
            "capabilities": {},
            "clientInfo": {"name": "test", "version": "1.0"},
        }, token=None)
        assert r.status_code == 401

        # Unknown profile -> 400
        r = _rpc_post(client, "/mcp?profile=bogus", "tools/list", {})
        assert r.status_code == 400
        assert "unknown MCP profile" in r.json()["error"]


def test_mcp_initialize_resources_prompts_and_profiles():
    with _make_client() as client:
        # Initialize carries Kubona instructions
        r = _rpc_post(client, "/mcp?profile=science", "initialize", {
            "protocolVersion": "2025-03-26",
            "capabilities": {},
            "clientInfo": {"name": "test-agent", "version": "1.0"},
        })
        assert r.status_code == 200, r.text
        res = r.json()["result"]
        assert "classical anchor" in res.get("instructions", "").lower()
        assert res["serverInfo"]["name"] == "kubona-science"

        # Profile scoping: read-only excludes mutating tools; all exposes the catalog tool set.
        r_ro = _rpc_post(client, "/mcp?profile=read-only", "tools/list", {})
        assert r_ro.status_code == 200
        ro_names = {t["name"] for t in r_ro.json()["result"]["tools"]}
        assert "estimate_cost" in ro_names
        assert "get_classical_anchor" in ro_names
        assert "submit_job" not in ro_names
        assert "kill_loop" not in ro_names
        assert "write_record" not in ro_names

        r_all = _rpc_post(client, "/mcp?profile=all", "tools/list", {})
        assert r_all.status_code == 200
        all_names = {t["name"] for t in r_all.json()["result"]["tools"]}
        catalog_tools = json.loads((Path(__file__).resolve().parents[1] / "contracts" / "mcp-catalog.json").read_text())["tools"]
        assert len(all_names) == len(catalog_tools)

        # Resources: index + skill body + error catalog
        r_res = _rpc_post(client, "/mcp", "resources/list", {})
        assert r_res.status_code == 200
        uris = {item["uri"] for item in r_res.json()["result"]["resources"]}
        assert "kubona://skills" in uris
        assert "kubona://contracts/error-catalog" in uris
        assert "kubona://contracts/mcp-catalog" in uris

        r_sk = _rpc_post(client, "/mcp", "resources/read", {"uri": "kubona://skills"})
        assert r_sk.status_code == 200
        skills_idx = json.loads(r_sk.json()["result"]["contents"][0]["text"])
        skill_names = {s["name"] for s in skills_idx["skills"]}
        assert {"kubona", "kubona-connect", "kubona-experiments", "kubona-governance", "kubona-research", "kubona-ops"} <= skill_names

        r_body = _rpc_post(client, "/mcp", "resources/read", {"uri": "kubona://skills/kubona"})
        assert r_body.status_code == 200
        assert "Three Non-Negotiable Invariants" in r_body.json()["result"]["contents"][0]["text"]

        # Prompts: all 5 canonical prompts registered
        r_pr = _rpc_post(client, "/mcp", "prompts/list", {})
        assert r_pr.status_code == 200
        pnames = {p["name"] for p in r_pr.json()["result"]["prompts"]}
        assert {
            "vqe-with-anchor",
            "hardware-readiness-check",
            "cost-governed-submit",
            "audit-session-provenance",
            "debug-failed-job",
        } <= pnames

        r_pg = _rpc_post(client, "/mcp", "prompts/get", {
            "name": "vqe-with-anchor",
            "arguments": {"molecule": "LiH", "bond_distance_angstrom": "1.6"},
        })
        assert r_pg.status_code == 200
        prompt_text = r_pg.json()["result"]["messages"][0]["content"]["text"]
        assert "LiH" in prompt_text and "get_classical_anchor" in prompt_text


def test_mcp_streamable_http_end_to_end_simulator_workflow():
    with _make_client() as client:
        # 1. Provider registry discovery
        r = _rpc_post(client, "/mcp?profile=science", "tools/call", {
            "name": "list_provider_registry",
            "arguments": {},
        })
        assert r.status_code == 200
        assert not r.json()["result"].get("isError", False)

        # 2. Transpile canonical QASM
        r = _rpc_post(client, "/mcp?profile=science", "tools/call", {
            "name": "transpile_circuit",
            "arguments": {"circuit_qasm": BELL_QASM},
        })
        assert r.status_code == 200
        tr = json.loads(r.json()["result"]["content"][0]["text"])
        assert tr["ok"] is True
        assert tr["num_qubits"] == 2
        canon = tr["canonical_qasm"]

        # 3. Create ceilinged session (owner matches DevAuthProvider's default principal)
        r = _rpc_post(client, "/mcp?profile=science", "tools/call", {
            "name": "create_session",
            "arguments": {"name": "bell-smoke", "owner": "researcher@kubona.local", "budget_ceiling_usd": 10.0},
        })
        assert r.status_code == 200
        sess = json.loads(r.json()["result"]["content"][0]["text"])
        sid = sess["session_id"]

        # 4. Estimate cost before dispatch
        r = _rpc_post(client, "/mcp?profile=science", "tools/call", {
            "name": "estimate_cost",
            "arguments": {
                "circuit_qasm": canon,
                "provider": "local-simulator",
                "shots": 128,
                "session_id": sid,
            },
        })
        assert r.status_code == 200
        est = json.loads(r.json()["result"]["content"][0]["text"])
        assert est["preflight_ok"] is True
        assert est["estimate"]["pricing_model"] == "free"
        assert est["estimate"]["estimated_usd"] == 0.0

        # 5. Submit on free local-simulator -> poll status -> fetch result
        r = _rpc_post(client, "/mcp?profile=science", "tools/call", {
            "name": "submit_job",
            "arguments": {
                "circuit_qasm": canon,
                "provider": "local-simulator",
                "shots": 128,
                "session_id": sid,
            },
        })
        assert r.status_code == 200
        sub = json.loads(r.json()["result"]["content"][0]["text"])
        assert sub.get("ok") is True or "job_id" in sub
        jid = sub["job_id"]

        r_st = _rpc_post(client, "/mcp?profile=science", "tools/call", {
            "name": "get_job_status",
            "arguments": {"job_id": jid},
        })
        assert r_st.status_code == 200
        st = json.loads(r_st.json()["result"]["content"][0]["text"])
        assert st.get("job_id") == jid

        # 5. Legacy /rpc still works alongside /mcp
        r_legacy = client.post(
            "/rpc",
            headers={"Authorization": "Bearer dev-token"},
            json={"server": "compiler", "tool": "transpile_circuit", "args": {"circuit_qasm": BELL_QASM}},
        )
        assert r_legacy.status_code == 200
        assert r_legacy.json()["ok"] is True


def test_wire_descriptions_match_the_reviewed_catalog():
    """Agents over /mcp must see the reviewed description, not a docstring
    summary. The unified wrapper used the first docstring line, which dropped
    the QEC kinds and every trust/scope note the catalog pins."""
    catalog_path = Path(__file__).resolve().parents[1] / "contracts/mcp-catalog.json"
    reviewed = {
        (t["server"], t["name"]): t["description"]
        for t in json.loads(catalog_path.read_text())["tools"]
    }
    with _make_client() as client:
        r = _rpc_post(client, "/mcp?profile=all", "tools/list", {})
        tools = r.json()["result"]["tools"]
    assert len(tools) == len(reviewed)
    by_name = {t["name"]: t for t in tools}
    assert by_name["run_experiment"]["description"] == reviewed[("science", "run_experiment")]
    assert "qec_memory_sim" in by_name["run_experiment"]["description"]
    for name in ("get_classical_anchor", "submit_job", "estimate_cost"):
        matches = [desc for (_server, tool), desc in reviewed.items() if tool == name]
        assert len(matches) == 1
        assert by_name[name]["description"] == matches[0]


def test_science_experiment_kinds_match_the_go_rail(monkeypatch):
    """The MCP allowlist must equal the Go experiment switch.

    A kind the Go rail executes but the MCP tool refuses is an agent-visible
    capability gap (the QEC kinds shipped that way). Parse the Go source so
    either side drifting fails this test, then prove each kind is forwarded.
    """
    go = (Path(__file__).resolve().parents[1] / "core/pkg/api/experiments.go").read_text()
    body = go.split("func experimentJobType(", 1)[1].split("\n}", 1)[0]
    go_kinds = set(re.findall(r'case "([a-z0-9_]+)"', body))
    assert go_kinds, "failed to parse experimentJobType"
    assert go_kinds == set(science.ALLOWED_EXPERIMENT_KINDS)

    captured: dict = {}

    def fake_request(method, path, *, params=None, payload=None, timeout=30):
        captured["method"] = method
        captured["path"] = path
        captured["payload"] = payload
        return {"ok": True, "job_id": "job_kind_probe"}

    monkeypatch.setattr(science, "_request", fake_request)
    for kind in sorted(go_kinds):
        assert science.run_experiment("s1", kind)["ok"] is True
        assert captured["path"] == "/api/experiments"
        assert captured["payload"]["kind"] == kind
        assert captured["payload"]["spec"]["kind"] == kind


def test_science_tools_fail_closed_unconfigured(monkeypatch):
    monkeypatch.delenv("KUBONA_API_TOKEN", raising=False)
    res = science.get_classical_anchor("H2", 0.74)
    assert res["ok"] is False
    assert res["error_code"] == "server_misconfigured"

    res_bad = science.run_experiment("s1", "not_a_real_kind")
    assert res_bad["ok"] is False
    assert res_bad["error_code"] == "bad_request"

    res_id = science.list_hypotheses("../escape")
    assert res_id["ok"] is False
    assert res_id["error_code"] == "bad_request"


def test_mcp_config_cli_never_leaks_secrets(capsys, monkeypatch):
    monkeypatch.setenv("KUBONA_API_TOKEN", "SUPER_SECRET_DO_NOT_PRINT")
    assert _cli(["kubona.run", "mcp-config", "--client", "claude-code", "--transport", "http", "--profile", "science"]) == 0
    out = capsys.readouterr().out
    assert "SUPER_SECRET_DO_NOT_PRINT" not in out
    parsed = json.loads(out)
    assert parsed["mcpServers"]["kubona"]["url"].endswith("/mcp?profile=science")

    assert _cli(["kubona.run", "mcp-config", "--client", "codex", "--transport", "stdio", "--profile", "read-only"]) == 0
    toml_out = capsys.readouterr().out
    assert "SUPER_SECRET_DO_NOT_PRINT" not in toml_out
    assert "[mcp_servers.kubona]" in toml_out
    assert sorted(PROFILES)  # profiles exported



def test_mcp_resources_read_all_contract_documents(monkeypatch, tmp_path):
    """Resources must return actual contract bytes (flat container layout)."""
    import base64
    import json
    import shutil
    from pathlib import Path
    from kubona.mcp import resources

    root = Path(__file__).resolve().parents[2]
    contracts = tmp_path / "contracts"
    contracts.mkdir()
    for name in ("error-catalog.csv", "mcp-catalog.json",
                 "experiment-result-v1.schema.json", "rate-cards.json"):
        shutil.copy2(root / "platform" / "contracts" / name, contracts / name)
    monkeypatch.setenv("KUBONA_CONTRACTS_DIR", str(contracts))
    monkeypatch.setenv("KUBONA_EXTERNAL_SKILLS_DIR", str(root / "skills"))
    from kubona.mcp.catalog import catalog_path

    assert catalog_path() == contracts / "mcp-catalog.json"

    captured: dict[str, object] = {}

    class FakeServer:
        def resource(self, uri, **_kwargs):
            def deco(fn):
                captured[uri] = fn
                return fn
            return deco

    resources.register_resources(FakeServer())
    out = {uri: fn() for uri, fn in captured.items() if uri != "kubona://skills/{name}"}
    assert "unauthorized" in out["kubona://contracts/error-catalog"]
    for uri in ("kubona://contracts/mcp-catalog",
                "kubona://contracts/experiment-kinds",
                "kubona://contracts/rate-cards"):
        assert isinstance(json.loads(out[uri]), dict), uri
    skills = json.loads(out["kubona://skills"])
    assert {"kubona", "kubona-connect"} <= {s["name"] for s in skills["skills"]}
    assert "Three Non-Negotiable Invariants" in captured["kubona://skills/{name}"]("kubona")
    _ = base64
