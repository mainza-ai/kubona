"""Gateway persistent audit export (G11) — audit survives restart."""

from kubona.mcp.gateway import KubonaGateway


def test_audit_export_persists_across_restart(tmp_path):
    path = str(tmp_path / "audit.jsonl")

    gw1 = KubonaGateway(require_auth=False, audit_path=path)
    from kubona.mcp.servers import compiler
    gw1.mount("compiler", {"transpile_circuit": compiler.transpile_circuit})
    gw1.call("compiler", "transpile_circuit",
             {"circuit_qasm": "OPENQASM 2.0;\nqreg q[1];\nh q[0];"})
    gw1.call("compiler", "transpile_circuit",
             {"circuit_qasm": "OPENQASM 2.0;\nqreg q[1];\nx q[0];"})

    # a fresh gateway (new instance = restart) reading the same audit path
    gw2 = KubonaGateway(require_auth=False, audit_path=path)
    export = gw2.audit_export()
    assert len(export) == 2
    assert {e["tool"] for e in export} == {"transpile_circuit"}
    assert all("sub" in e for e in export)


def test_audit_export_with_ledger(tmp_path):
    from kubona.provenance import Ledger
    ledger = Ledger(path=str(tmp_path / "ledger.jsonl"))
    gw = KubonaGateway(require_auth=False, ledger=ledger, audit_path=str(tmp_path / "audit.jsonl"))
    from kubona.mcp.servers import compiler
    gw.mount("compiler", {"transpile_circuit": compiler.transpile_circuit})
    gw.call("compiler", "transpile_circuit", {"circuit_qasm": "OPENQASM 2.0;\nqreg q[1];\nx q[0];"})
    assert any(r.kind == "audit" for r in ledger)
    assert ledger.validate_chain()[0]


def test_audit_entry_links_to_authoritative_ledger_receipt(tmp_path):
    seen = []
    def link(payload):
        seen.append(payload)
        return {"ok": True, "record_hash": "a" * 64, "record_id": "prov-1", "event_id": 42}
    path = str(tmp_path / "audit.jsonl")
    gw = KubonaGateway(require_auth=False, audit_path=path, audit_link=link)
    from kubona.mcp.servers import compiler
    gw.mount("compiler", {"transpile_circuit": compiler.transpile_circuit})
    gw.call("compiler", "transpile_circuit",
            {"circuit_qasm": "OPENQASM 2.0;\nqreg q[1];\nx q[0];"})
    entries = gw.audit_export()
    assert entries[-1]["call_id"]
    assert entries[-1]["ledger_record_hash"] == "a" * 64
    assert entries[-1]["ledger_record_id"] == "prov-1"
    assert entries[-1]["ledger_event_id"] == 42
    assert seen and seen[0]["tool"] == "transpile_circuit" and seen[0]["sub"] == "anon"


def test_audit_link_failure_is_recorded_not_hidden():
    def broken(_payload):
        return {"ok": False, "error": "ledger unavailable"}
    gw = KubonaGateway(require_auth=False, audit_link=broken)
    from kubona.mcp.servers import compiler
    gw.mount("compiler", {"transpile_circuit": compiler.transpile_circuit})
    out = gw.call("compiler", "transpile_circuit",
                  {"circuit_qasm": "OPENQASM 2.0;\nqreg q[1];\nx q[0];"})
    assert out["ok"] is True
    entry = gw.audit_export()[-1]
    assert entry["ledger_error"] == "ledger unavailable"
    assert gw.audit_failures == 1
