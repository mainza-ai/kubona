#!/usr/bin/env bash
# Kubona x Blood Dual-Rail Differential Parity, Schema-37 Handoff & Policy Gate.
#
# Verifies:
#   1. Blood facade/security lint (no tls.Unaudited, no unaudited BLAKE3 cookies).
#   2. `blood check` + `blood test` across all 20 packages in `platform/blood/`.
#   3. Live drop-in parity for `kubona-qir-core` (6/6) & `kubona-bioalign-core` (25/25).
#   4. Live `kubona-mcp` stdio JSON-RPC (4 tools) & `kubona-tui --snapshot`.
#   5. Live bidirectional Go <-> Blood schema-37 DB handoff (`TestGoBloodSchema37BidirectionalHandoff`).
#   6. Live UDS-exclusive (`0600`) HTTP/2 gRPC <-> Python PySCF bridge via BOTH
#      `kubona-bridge-cli` (exact H2 FCI anchor + wrong-token exit 16) AND
#      `kubonad-blood` (`POST /api/quantum/anchor` + ledger persistence + `/api/qir/lower`).
#   7. Optional live Cloud OpenCode Go LLM (`deepseek-v4.1-flash`) via BOTH
#      `kubona-llm-cli` AND `kubonad-blood` `POST /api/llm/chemistry-problem`
#      validated against `platform/contracts/chemistry-problem-v1.schema.json`.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BLOOD="$("${ROOT}/scripts/install-blood.sh --print-bin" 2>/dev/null || "${ROOT}/scripts/install-blood.sh" --print-bin)"
RUN_CLOUD_LLM=0

for arg in "$@"; do
  case "$arg" in
    --cloud-llm) RUN_CLOUD_LLM=1 ;;
    -h|--help)
      echo "Usage: $0 [--cloud-llm]"
      exit 0
      ;;
    *)
      echo "blood-parity-check: unknown argument: $arg" >&2
      exit 2
      ;;
  esac
done

TMP_DIR="$(mktemp -d)"
BPID=""
APID=""
cleanup() {
  if [ -n "${APID}" ]; then
    kill "${APID}" 2>/dev/null || true
    wait "${APID}" 2>/dev/null || true
  fi
  if [ -n "${BPID}" ]; then
    kill "${BPID}" 2>/dev/null || true
    wait "${BPID}" 2>/dev/null || true
  fi
  rm -rf "${TMP_DIR}"
}
trap cleanup EXIT

echo "=== [1/7] Blood crypto-policy, import-lint, 20/20 RPC & 233/233 Go route parity check ==="
python3 "${ROOT}/scripts/crypto-import-lint.py"
python3 "${ROOT}/scripts/blood-route-parity.py" --strict
python3 - "${ROOT}" <<'PY'
import re, sys
from pathlib import Path
root = Path(sys.argv[1])
proto = (root / "platform/bridge/proto/kubona.proto").read_text()
client = (root / "platform/blood/kubona-bridge-client/src/client.blood").read_text()
rpcs = re.findall(r"^\s*rpc\s+(\w+)\s*\(", proto, re.M)
assert len(rpcs) == 20, f"expected 20 RPCs in kubona.proto, got {len(rpcs)}"
missing = [r for r in rpcs if f"/kubona.QuantumBridgeService/{r}" not in client]
assert not missing, f"kubona-bridge-client missing RPCs from kubona.proto: {missing}"
print(f"OK: kubona-bridge-client covers all {len(rpcs)}/{len(rpcs)} kubona.proto RPCs (0 drift)")
PY
echo "OK: Blood crypto-policy & import lint clean (0 forbidden unaudited crypto/TLS imports)"

echo "=== [2/7] Blood workspace check & unit/formal/PQC/SQLite/crash/ledger/auth test suite ==="
(cd "${ROOT}/platform/blood" && "${BLOOD}" check && "${BLOOD}" test)

echo "=== [3/7] Live Blood kubona-qir-core & kubona-bioalign-core drop-in parity ==="
mkdir -p "${ROOT}/platform/blood/bin"
QIR_BIN="${ROOT}/platform/blood/bin/kubona-qir-core"
BIO_BIN="${ROOT}/platform/blood/bin/kubona-bioalign-core"
MCP_BIN="${ROOT}/platform/blood/bin/kubona-mcp"
TUI_BIN="${ROOT}/platform/blood/bin/kubona-tui"
API_BIN="${ROOT}/platform/blood/bin/kubonad-blood"
(cd "${ROOT}/platform/blood" && "${BLOOD}" build kubona_qir_cli.main --release -o "${QIR_BIN}")
(cd "${ROOT}/platform/blood" && "${BLOOD}" build kubona_bioalign_cli.main --release -o "${BIO_BIN}")
(cd "${ROOT}/platform/blood" && "${BLOOD}" build kubona_mcp.main --release -o "${MCP_BIN}")
(cd "${ROOT}/platform/blood" && "${BLOOD}" build kubona_tui.main --release -o "${TUI_BIN}")
(cd "${ROOT}/platform/blood" && "${BLOOD}" build kubona_api.main --release -o "${API_BIN}")

PY_BIN="${ROOT}/platform/.venv/bin/python"
if [ ! -x "${PY_BIN}" ]; then
  PY_BIN="$(command -v python3)"
fi
(cd "${ROOT}/platform" && KUBONA_CORE_ENGINE=blood "${PY_BIN}" -m pytest -q tests/test_qir.py)
(cd "${ROOT}/platform" && KUBONA_CORE_ENGINE=blood "${PY_BIN}" -m pytest -q tests/test_bioalign.py)
echo "OK: Unified KUBONA_CORE_ENGINE=blood passed QIR (6/6) & BioAlign (25/25) suites"

echo "=== [4/7] Live Blood kubona-mcp stdio JSON-RPC & kubona-tui --snapshot ==="
"${TUI_BIN}" --snapshot
"${PY_BIN}" - "${MCP_BIN}" <<'PY'
import json, subprocess, sys
mcp_bin = sys.argv[1]
msgs = [
    {"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"kubona-parity","version":"1.0"}}},
    {"jsonrpc":"2.0","method":"notifications/initialized"},
    {"jsonrpc":"2.0","id":2,"method":"tools/list"},
    {"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"kubona_evidence_id","arguments":{"payload_json":"{\"z\":1,\"a\":\"H2\"}"}}},
    {"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"kubona_ifc_can_flow","arguments":{"src_universe":"lab","src_readers":["alice","bob"],"src_everyone":False,"dst_universe":"lab","dst_readers":["alice"],"dst_everyone":False}}},
    {"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"kubona_qir_analyze","arguments":{"qasm":"OPENQASM 2.0;\nqreg q[2];\nh q[0];\ncx q[0],q[1];","opaque_pointers":True}}},
    {"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"kubona_pqc_tls_status","arguments":{}}},
    {"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"kubona_bioalign_tokenize","arguments":{"coords":[[0,0,0],[3.8,0,0],[5.2,3.5,0.4],[2.0,5.1,1.8],[0.1,2.3,3.2]]}}},
    {"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"kubona_bioalign_align","arguments":{"query":[[0,0,0],[3.8,0,0],[5.2,3.5,0.4],[2.0,5.1,1.8],[0.1,2.3,3.2],[3.7,1.1,4.1]],"target":[[0,0,0],[3.8,0,0],[5.2,3.5,0.4],[2.0,5.1,1.8],[0.1,2.3,3.2],[3.7,1.1,4.1]],"alignment_mode":"rigid"}}},
    {"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"kubona_lua_eval","arguments":{"script":"return (fci_ha - rhf_ha) * HA_TO_KCAL","fci_ha":-1.137306,"rhf_ha":-1.116999,"max_steps":5000}}},
    {"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"kubona_provenance_diagram","arguments":{"session_id":"s1","molecule":"H2","fci_ha":-1.137306,"evidence_id":"ev_1","verdict":"supported","format":"svg"}}},
    {"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"kubona_parquet_qec_check","arguments":{}}},
    {"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"kubona_job_transition_check","arguments":{"from_status":"JOB_STATUS_QUEUED","to_status":"JOB_STATUS_RUNNING"}}},
]
inp = "\n".join(json.dumps(m) for m in msgs) + "\n"
p = subprocess.run([mcp_bin], input=inp, text=True, capture_output=True, timeout=20)
assert p.returncode == 0, f"mcp exit={p.returncode} stderr={p.stderr}"
seen = set()
for line in p.stdout.strip().splitlines():
    obj = json.loads(line)
    rid = obj.get("id")
    res = obj.get("result", {})
    if rid == 2:
        tools = [t["name"] for t in res.get("tools", [])]
        tset = set(tools)
        required_native = {
            "kubona_evidence_id", "kubona_ifc_can_flow", "kubona_qir_analyze",
            "kubona_pqc_tls_status", "kubona_bioalign_tokenize", "kubona_bioalign_align",
            "kubona_lua_eval", "kubona_provenance_diagram", "kubona_parquet_qec_check",
            "kubona_job_transition_check",
        }
        required_catalog = {"compile_circuit", "get_classical_anchor", "export_cbom", "world_anchor"}
        assert required_native.issubset(tset), f"missing native tools: {required_native - tset}"
        assert required_catalog.issubset(tset) and len(tools) >= 106, f"expected >=106 catalog+native tools, got {len(tools)}"
        print(f"  mcp tools/list: {len(tools)} tools (10 native Blood + {len(tools) - 10} reviewed Python catalog)")
        seen.add(2)
    elif rid in range(3, 13):
        assert not res.get("isError", False), f"tool {rid} error: {res}"
        txt = res["content"][0]["text"]
        print(f"  mcp tool id={rid}: {txt}")
        seen.add(rid)
assert seen == set(range(2, 13)), f"missing tool responses: {seen}"
print("OK: Blood kubona-mcp stdio JSON-RPC (all 10 tools) passed")
PY

echo "=== [5/7] Live bidirectional Go <-> Blood schema-37 DB handoff + 1,000+1,000 soak ==="
(cd "${ROOT}/platform/core" && KUBONAD_BLOOD_BIN="${API_BIN}" go test -v -count=1 ./pkg/ledger -run TestGoBloodSchema37)
echo "OK: Bidirectional Go <-> Blood schema-37 handoff & 2,000-event soak passed"

echo "=== [6/7] Live Blood UDS-exclusive HTTP/2 gRPC <-> Python PySCF bridge + kubonad-blood /api/quantum/anchor ==="
BRIDGE_BIN="${TMP_DIR}/kubona-bridge-client"
(cd "${ROOT}/platform/blood" && "${BLOOD}" build kubona_bridge_cli.main -o "${BRIDGE_BIN}")

SOCK="${TMP_DIR}/bridge.sock"
BRIDGE_TOKEN="kubona-blood-parity-token"

KUBONA_ENV=production KUBONA_BRIDGE_SOCKET="${SOCK}" KUBONA_BRIDGE_TOKEN="${BRIDGE_TOKEN}" \
  PYTHONPATH="${ROOT}/platform:${ROOT}/platform/bridge" \
  "${PY_BIN}" -u "${ROOT}/platform/bridge/server.py" >"${TMP_DIR}/bridge.log" 2>&1 &
BPID=$!

for _ in $(seq 1 40); do
  if [ -S "${SOCK}" ] && grep -q "uds-exclusive" "${TMP_DIR}/bridge.log" 2>/dev/null; then
    sleep 0.3
    break
  fi
  sleep 0.25
done

if [ ! -S "${SOCK}" ]; then
  echo "FAIL: Python bridge did not bind UDS socket ${SOCK}" >&2
  cat "${TMP_DIR}/bridge.log" >&2
  exit 1
fi

KUBONA_BRIDGE_SOCKET="${SOCK}" KUBONA_BRIDGE_TOKEN="${BRIDGE_TOKEN}" "${BRIDGE_BIN}"
KUBONA_BRIDGE_SOCKET="${SOCK}" KUBONA_BRIDGE_TOKEN="${BRIDGE_TOKEN}" "${BRIDGE_BIN}" --stream

# REM-01: Verify Blood kubona-mcp proxies reviewed Python catalog tools live over 0600 UDS
KUBONA_BRIDGE_SOCKET="${SOCK}" KUBONA_BRIDGE_TOKEN="${BRIDGE_TOKEN}" KUBONA_MCP_CATALOG_PATH="${ROOT}/platform/contracts/mcp-catalog.json" \
"${PY_BIN}" - "${MCP_BIN}" <<'PY'
import json, subprocess, sys
msgs = [
    {"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"rem01-ci","version":"1"}}},
    {"jsonrpc":"2.0","method":"notifications/initialized"},
    {"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"compile_circuit","arguments":{"circuit_qasm":"OPENQASM 2.0;\ninclude \"qelib1.inc\";\nqreg q[2];\nh q[0];\ncx q[0],q[1];"}}},
    {"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"policy_summary","arguments":{}}},
]
p = subprocess.run([sys.argv[1]], input="\n".join(json.dumps(m) for m in msgs)+"\n", text=True, capture_output=True, timeout=30)
assert p.returncode == 0, (p.returncode, p.stderr)
got = 0
for line in p.stdout.splitlines():
    if not line.strip(): continue
    obj = json.loads(line)
    if obj.get("id") in (2, 3):
        assert not obj["result"].get("isError", False), obj
        got += 1
assert got == 2, f"expected 2 catalog MCP UDS responses, got {got}"
print("OK: Blood kubona-mcp live UDS catalog proxy (compile_circuit + policy_summary) passed")
PY

set +e
KUBONA_BRIDGE_SOCKET="${SOCK}" KUBONA_BRIDGE_TOKEN="wrong-token" "${BRIDGE_BIN}" >/dev/null 2>&1
BAD_RC=$?
set -e
if [ "${BAD_RC}" -ne 16 ]; then
  echo "FAIL: expected UNAUTHENTICATED exit 16 on wrong Bearer token, got ${BAD_RC}" >&2
  exit 1
fi

if [ "${RUN_CLOUD_LLM}" -eq 1 ] && [ -z "${OPENCODE_API_KEY:-}" ] && [ -f "${ROOT}/.env" ]; then
  set -a
  # shellcheck disable=SC1091
  . "${ROOT}/.env"
  set +a
fi

KUBONA_BLOOD_DB="${TMP_DIR}/kubonad-e2e.db" \
  KUBONA_BLOOD_PORT=18942 \
  KUBONA_API_TOKEN="kbt_parity_token_0123456789" \
  KUBONA_CONTRACTS_DIR="${ROOT}/platform/contracts" \
  KUBONA_BRIDGE_SOCKET="${SOCK}" \
  KUBONA_BRIDGE_TOKEN="${BRIDGE_TOKEN}" \
  "${API_BIN}" >"${TMP_DIR}/api.log" 2>&1 &
APID=$!

for _ in $(seq 1 40); do
  if curl -fsS http://127.0.0.1:18942/api/health >/dev/null 2>&1; then break; fi
  sleep 0.1
done

"${PY_BIN}" - "${ROOT}/platform/contracts/chemistry-problem-v1.schema.json" "${RUN_CLOUD_LLM}" <<'PY'
import json, sys, urllib.request, urllib.error, jsonschema
schema_path, run_llm = sys.argv[1], int(sys.argv[2])
BASE = "http://127.0.0.1:18942"
TOK = "kbt_parity_token_0123456789"
def call(method, path, body=None, auth=False):
    h = {"Content-Type": "application/json"}
    if auth: h["Authorization"] = f"Bearer {TOK}"
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, headers=h, method=method)
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            return r.status, json.loads(r.read().decode())
    except urllib.error.HTTPError as e:
        return e.code, json.loads(e.read().decode())

st, d = call("GET", "/api/health")
assert st == 200 and d["engine"] == "kubonad-blood" and d["pqc_tls13_0x11ec"] and d["bridge_configured"], d

st, d = call("GET", "/api/ready")
assert st == 200 and d["ready"], d

st, d = call("GET", "/api/crypto/policy")
assert st == 200 and d["pqc_tls13_0x11ec"] and d["cbom"]["available"] and d["cbom"]["spec_version"] == "1.7" and d["cbom"]["component_count"] >= 40, d
print(f"  /api/crypto/policy CBOM={d['cbom']['bom_format']} {d['cbom']['spec_version']} assets={d['cbom']['component_count']}")

# End-to-end: kubonad-blood -> 0600 UDS HTTP/2 gRPC -> Python PySCF -> schema-37 ledger
st, d = call("POST", "/api/quantum/anchor", {
    "session_id": "sess-e2e", "tenant_id": "lab-a",
    "molecule": "H2", "bond_distance": 0.735, "basis_set": "sto-3g",
}, auth=True)
assert st == 200 and d["ok"] and -1.138 < d["fci_exact_energy"] < -1.137 and d["evidence_id"].startswith("ev_"), d
print(f"  /api/quantum/anchor H2 FCI={d['fci_exact_energy']:.6f} Ha evidence_id={d['evidence_id']}")

st, d = call("POST", "/api/qir/lower", {"qasm":"OPENQASM 2.0;\nqreg q[2];\nh q[0];\ncx q[0],q[1];","opaque_pointers":True}, auth=True)
assert st == 200 and d["gate_depth"] == 2, d

# Live RDKit ADMET & Qiskit/LocalSimulator ExecuteCircuit over 0600 UDS + BioAlign CAS
st, admet = call("POST", "/api/chemistry/admet", {"smiles": "CC(=O)Oc1ccccc1C(=O)O"}, auth=True)
assert st == 200, (st, admet)
print(f"  /api/chemistry/admet (aspirin RDKit over UDS) keys={sorted(list(admet.keys()))[:5]}")

st, qexec = call("POST", "/api/quantum/execute", {
    "job_id": "job-bell-1", "session_id": "sess-e2e",
    "qasm": "OPENQASM 2.0;\ninclude \"qelib1.inc\";\nqreg q[2];\ncreg c[2];\nh q[0];\ncx q[0],q[1];\nmeasure q -> c;",
    "shots": 128, "requested_backend": "local-simulator"
}, auth=True)
assert st == 200 and qexec["ok"] and qexec["num_bitstrings"] >= 1, (st, qexec)
print(f"  /api/quantum/execute backend={qexec['resolved_backend']} bitstrings={qexec['num_bitstrings']}")

st, bio_up = call("POST", "/api/bio/structures", {
    "tenant_id": "default", "name": "mini.cif", "content": "data_mini\n_entry.id MINI\n"
}, auth=True)
assert st == 201 and bio_up["ok"] and len(bio_up["sha256"]) == 64, (st, bio_up)
st, bio_ls = call("GET", "/api/bio/structures")
assert st == 200 and bio_ls["stored_count"] == 1, (st, bio_ls)
print(f"  /api/bio/structures CAS sha256={bio_up['sha256'][:16]}... stored={bio_ls['stored_count']}")

st, d = call("GET", "/api/integrity")
assert st == 200 and d["sqlite_ok"] and d["event_count"] == 1, d

# Phase 4-5 endpoints: PRA-01..24, replay-verified receipt, BioAlign Table D lint, dual-signed checkpoint
st, pra = call("GET", "/api/research/pra")
assert st == 200 and pra["count"] == 24, (st, pra)
st, p_seal = call("POST", "/api/research/pra/seal", {
    "pra_id": "PRA-24", "session_id": "sess-e2e", "tenant_id": "lab-a",
    "input_json": '{"b":2,"a":1}', "output_json": '{"fci":-1.1373}'
}, auth=True)
assert st == 201 and p_seal["replay_verified"] is True, (st, p_seal)
st, lint_r = call("POST", "/api/manuscripts/lint-bio", {"text": "Experimentally validated in vivo confirmed.", "has_wet_lab_evidence": False})
assert st == 200 and lint_r["ok"] is False and lint_r["violation_count"] == 2, (st, lint_r)
st, cp_r = call("POST", "/api/transparency/checkpoints", {"kid": "kid_ci_1", "slhdsa_cosig_json": ""}, auth=True)
assert st == 201 and cp_r["alg"] == "Ed25519+ML-DSA-65" and cp_r["size"] >= 2, (st, cp_r)
print(f"  /api/research/pra rules={pra['count']} | /api/transparency/checkpoints size={cp_r['size']} alg={cp_r['alg']}")

# Phase 5 endpoints: Apache Parquet export, deterministic Mermaid SVG, bounded Lua 5.1 sandbox
def call_raw(method, path, body=None, auth=False):
    h = {"Content-Type": "application/json"}
    if auth: h["Authorization"] = f"Bearer {TOK}"
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, headers=h, method=method)
    with urllib.request.urlopen(req, timeout=15) as r:
        return r.status, r.headers.get("Content-Type", ""), r.read()

pst, pct, pq = call_raw("POST", "/api/analytics/parquet", {
    "rows": [
        {"run_id": "proof_1", "code_name": "surface_d3", "kind": "distance_proof", "shots": 0, "has_ler": False, "logical_error_rate": 0.0},
        {"run_id": "mem_1", "code_name": "surface_d3", "kind": "qec_memory", "shots": 10000, "has_ler": True, "logical_error_rate": 0.0025},
    ]
}, auth=True)
assert pst == 200 and "parquet" in pct and pq[:4] == b"PAR1" and pq[-4:] == b"PAR1", (pst, pct, len(pq))
print(f"  /api/analytics/parquet bytes={len(pq)} magic=PAR1 (NULL QEC proof preserved)")

sst, sct, svg = call_raw("POST", "/api/provenance/diagram", {
    "session_id": "sess-e2e", "molecule": "H2", "fci_ha": -1.137306,
    "evidence_id": "ev_c9b8cf02", "verdict": "supported", "format": "svg", "dark": False
}, auth=False)
assert sst == 200 and "image/svg+xml" in sct and b"<svg" in svg, (sst, sct, len(svg))
print(f"  /api/provenance/diagram bytes={len(svg)} ct={sct}")

st, d = call("POST", "/api/scripts/eval", {
    "script": "return (fci_ha - rhf_ha) * HA_TO_KCAL",
    "fci_ha": -1.137306, "rhf_ha": -1.116999, "max_steps": 10000
}, auth=True)
assert st == 200 and d["is_number"] and -12.8 < d["number_value"] < -12.7, d
st_dos, d_dos = call("POST", "/api/scripts/eval", {
    "script": "pcall(function() while true do end end); return 1",
    "fci_ha": 0.0, "rhf_ha": 0.0, "max_steps": 2000
}, auth=True)
assert st_dos == 422 and d_dos["error"] == "lua_step_or_memory_limit_exceeded", (st_dos, d_dos)
print(f"  /api/scripts/eval corr_kcal={d['number_value']:.3f} kcal/mol | infinite-loop DoS refused (422)")

# Standalone REM-03 full 233/233 route parity verification (Go completely OFF)
st, aj = call("GET", "/.well-known/agent.json")
assert st == 200 and aj.get("protocol") == "a2a+mcp" and aj["capabilities"]["native_routes"] == 233, (st, aj)
st, oa = call("GET", "/api/openapi.json")
assert st == 200 and oa.get("openapi") == "3.1.0", (st, oa)
st, fam = call("GET", "/api/codesign/families")
assert st == 200 and fam["ok"] and len(fam["families"]) >= 4, (st, fam)
st, qr = call("POST", "/api/qec/runs", {
    "run_id": "qec_proof_1", "session_id": "sess-e2e", "kind": "distance_proof",
    "code_name": "surface_d3", "d_kind": "exact", "has_shots": False, "shots": 0,
    "logical_error_rate": 0.0, "ci_low": 0.0, "ci_high": 0.0,
}, auth=True)
assert st == 201 and qr["ok"] and qr["metrics_null"] is True, (st, qr)
st, qget = call("GET", "/api/qec/runs/qec_proof_1")
assert st == 200 and qget["ok"] and qget["run"]["logical_error_rate"] is None, (st, qget)
st, qrl = call("POST", "/api/qec/report-lint", {"text": "We achieved below-threshold fault-tolerant proof.", "has_shot_data": False})
assert st == 200 and qrl["ok"] is False, (st, qrl)
st, ten = call("POST", "/api/tenants", {
    "id": "tenant-rem03", "display_name": "Lab REM03", "admin_pubkey_hex": "00" * 32,
    "autonomy_level": "supervised", "spend_ceiling_micro_usd": 25000000,
}, auth=True)
assert st == 201 and ten["ok"], (st, ten)
st, tceil = call("POST", "/api/tenants/ceiling", {"tenant_id": "tenant-rem03", "value": "", "ceiling_micro_usd": 50000000}, auth=True)
assert st == 200 and tceil["ok"], (st, tceil)
st, gr = call("POST", "/api/grants/register", {"id": "ucan_1", "tenant_id": "tenant-rem03", "scope": "quantum:run", "envelope_hex": "deadbeef"}, auth=True)
assert st == 201 and gr["ok"], (st, gr)
st, x402 = call("POST", "/api/a2a/v1/challenge", {"tenant_id": "tenant-rem03", "amount_micro_usd": 500000, "resource": "/api/quantum/anchor"}, auth=True)
assert st == 402 and x402["payment_required"] is True, (st, x402)
st, msig = call("POST", "/api/mandates/sign", {"domain": "kubona.mandate.v1", "payload": "{\"spend_usd\":5.0}"}, auth=True)
assert st == 200 and msig["alg"] == "Ed25519+ML-DSA-65" and len(msig["mldsa_signature_hex"]) == 6618, (st, msig)
st, bf_deny = call("POST", "/api/bio/fetch", {"source": "rcsb", "accession": "1MBO", "allow_external_fetch": False}, auth=True)
assert st == 403 and bf_deny["error"] == "external_bio_fetch_opt_in_required", (st, bf_deny)
st, bio_get_st, _, bio_get_raw = 0, *call_raw("GET", f"/api/bio/structures/{bio_up['sha256']}")
assert bio_get_st == 200 and b"data_mini" in bio_get_raw, (bio_get_st, bio_get_raw)
st, qirc = call("POST", "/api/qir/compile", {"qasm": "OPENQASM 2.0;\nqreg q[2];\nh q[0];\ncx q[0],q[1];", "opaque_pointers": True})
assert st == 200 and qirc["gate_depth"] == 2, (st, qirc)
# Standard Webhooks v1a Ed25519 signature verification (valid 200 + tampered 401)
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
from cryptography.hazmat.primitives import serialization
wh_sk = Ed25519PrivateKey.generate()
wh_pk_hex = wh_sk.public_key().public_bytes(serialization.Encoding.Raw, serialization.PublicFormat.Raw).hex()
wh_msg = b"msg_1.1700000000.{\"event\":\"done\"}"
wh_sig_hex = wh_sk.sign(wh_msg).hex()
st, wh_ok = call("POST", "/api/observatory/webhooks", {"webhook_id": "msg_1", "webhook_timestamp": "1700000000", "payload": "{\"event\":\"done\"}", "signature_hex": wh_sig_hex, "pubkey_hex": wh_pk_hex})
assert st == 200 and wh_ok["verified"] is True, (st, wh_ok)
st, wh_bad = call("POST", "/api/observatory/webhooks", {"webhook_id": "msg_1", "webhook_timestamp": "1700000000", "payload": "{\"event\":\"tampered\"}", "signature_hex": wh_sig_hex, "pubkey_hex": wh_pk_hex})
assert st == 401 and wh_bad["error"] == "webhook_signature_invalid", (st, wh_bad)
st, meta_deny = call("POST", "/api/metasearch/apply", {"proposal_id": "prop_1", "hypothesis": "H2 STO-3G variational FCI <= RHF at 0.735 A", "human_approved": False}, auth=True)
assert st == 403, (st, meta_deny)
st, meta_ok = call("POST", "/api/metasearch/apply", {"proposal_id": "prop_1", "hypothesis": "H2 STO-3G variational FCI <= RHF at 0.735 A", "human_approved": True}, auth=True)
assert st == 200 and meta_ok["ok"], (st, meta_ok)
st, cmsg = call("POST", "/api/chat/messages", {"id": "m1", "session_id": "sess-e2e", "role": "user", "content": "Verify H2"}, auth=True)
assert st == 201 and cmsg["ok"], (st, cmsg)
st, cv_save = call("POST", "/api/canvas/layout", {"nodes": [{"id": "n1"}], "edges": []})
assert st == 200 and cv_save["saved"], (st, cv_save)
st, trib = call("POST", "/api/chat/tribunal", {
    "session_id": "sess-e2e", "tenant_id": "tenant-rem03", "molecule": "H2",
    "bond_distance": 0.735, "basis_set": "sto-3g", "rhf_ha": -1.116999, "fci_ha": -1.137306,
    "budget_usd": 10.0, "estimated_cost_usd": 0.01, "num_qubits": 4, "use_bridge_anchor": False,
}, auth=True)
assert st == 200 and trib["ok"], (st, trib)
st, camp = call("POST", "/api/campaigns/synthesize", {
    "session_id": "sess-e2e", "tenant_id": "tenant-rem03", "molecule": "H2",
    "bond_distance": 0.735, "basis": "sto-3g", "rhf_ha": -1.116999, "fci_ha": -1.137306,
    "num_qubits": 4, "use_bridge_anchor": False,
}, auth=True)
assert st == 201 and camp["ok"] and camp["variational_valid"] and camp["notebook"]["hardware_measured"] is False, (st, camp)
print("  REM-03 standalone 233/233 parity smoke (QEC NULL, x402 402, Ed25519+ML-DSA mandate, Webhook v1a 200/401, Metasearch 403/200, Tribunal, Campaigns): OK")

if run_llm == 1:
    # Full autonomous scientific discovery cycle:
    # kubonad-blood -> OpenCode Go (deepseek-v4.1-flash) -> kubona.chemistry.problem/v1 ->
    # durable schema-37 job + loop -> 0600 UDS PySCF gRPC -> variational verdict -> Merkle ledger
    st, d = call("POST", "/api/research/run", {
        "loop_id": "loop_h2_variational_1",
        "session_id": "sess-e2e",
        "tenant_id": "lab-a",
        "hypothesis": "H2 STO-3G at 0.735 A satisfies variational bound E_FCI <= E_RHF",
        "formula": "H2",
        "bond_distance_angstrom": 0.735,
        "basis": "sto-3g",
    }, auth=True)
    assert st == 200 and d["ok"] and d["verdict"] == "supported", d
    assert -1.138 < d["fci_exact_energy"] < -1.137 and d["correlation_energy_ha"] < -0.015, d
    assert d["evidence_id"].startswith("ev_") and len(d["merkle_leaf"]) == 64, d
    schema = json.load(open(schema_path))
    jsonschema.validate(json.loads(d["problem_json"]), schema)
    print(f"  /api/research/run verdict={d['verdict']} model={d['served_model']} FCI={d['fci_exact_energy']:.6f} Ha corr={d['correlation_energy_ha']:.6f} Ha cost=${d['list_cost_usd']} ev={d['evidence_id'][:18]}...")

    st, js = call("GET", "/api/jobs")
    assert st == 200 and js["completed"] == 1 and js["total"] == 1, js

    st, d = call("POST", "/api/llm/chemistry-problem", {
        "formula": "H2", "bond_distance_angstrom": 0.735, "basis": "sto-3g", "driver": "fci"
    }, auth=True)
    assert st == 200 and d["ok"], d
    jsonschema.validate(json.loads(d["problem_json"]), schema)
    print(f"  /api/llm/chemistry-problem model={d['served_model']} latency={d['latency_ms']}ms cost=${d['list_cost_usd']}")
PY
"${TUI_BIN}" --snapshot --url http://127.0.0.1:18942
echo "OK: Blood <-> Python PySCF UDS gRPC bridge, 233/233-route kubonad-blood v1.0.0 & live TUI passed"

echo "=== [7/7] Standalone Cloud OpenCode Go LLM CLI (unary + SSE stream) + Kubona JSON Schema validation ==="
if [ "${RUN_CLOUD_LLM}" -eq 1 ]; then
  if [ -z "${OPENCODE_API_KEY:-}" ]; then
    echo "FAIL: --cloud-llm requested but OPENCODE_API_KEY is unset" >&2
    exit 1
  fi
  LLM_BIN="${TMP_DIR}/kubona-llm"
  OUT_JSON="${TMP_DIR}/chem-problem.json"
  (cd "${ROOT}/platform/blood" && "${BLOOD}" build kubona_llm_cli.main -o "${LLM_BIN}")
  KUBONA_LLM_OUT_PATH="${OUT_JSON}" "${LLM_BIN}"
  "${LLM_BIN}" --stream
  "${PY_BIN}" -c "
import json, jsonschema
schema = json.load(open('${ROOT}/platform/contracts/chemistry-problem-v1.schema.json'))
inst = json.load(open('${OUT_JSON}'))
jsonschema.validate(inst, schema)
print('OK: Standalone kubona-llm-cli OpenCode Go JSON passed chemistry-problem-v1.schema.json')
"
else
  echo "SKIP: Live cloud LLM call (pass --cloud-llm with OPENCODE_API_KEY to execute)"
fi

echo "ALL BLOOD DUAL-RAIL PARITY CHECKS PASSED!"
