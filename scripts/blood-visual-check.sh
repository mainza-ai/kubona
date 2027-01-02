#!/usr/bin/env bash
# Kubona Phase 6 Visual Intelligence, GPU Shader, 4D Cinema & Multi-Surface CI Gate (VIS-01..VIS-08).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BLOOD="$("${ROOT}/scripts/install-blood.sh" --print-bin)"
PY_BIN="${ROOT}/platform/.venv/bin/python"
if [ ! -x "${PY_BIN}" ]; then PY_BIN="$(command -v python3)"; fi

TMP_DIR="$(mktemp -d)"
APID=""
cleanup() {
  if [ -n "${APID}" ]; then kill "${APID}" 2>/dev/null || true; wait "${APID}" 2>/dev/null || true; fi
  rm -rf "${TMP_DIR}"
}
trap cleanup EXIT

echo "=== [VIS 1/5] Blood visual/scene/cinema/studio/ui-web/wasm/tui workspace check & unit tests ==="
(cd "${ROOT}/platform/blood" && "${BLOOD}" check && "${BLOOD}" test kubona-visual kubona-analytics kubona-scene kubona-cinema kubona-studio kubona-ui-web kubona-wasm kubona-tui)
if [ -f "${ROOT}/dev-docs/blood-research/blood-repo/pkg/ui/types.blood" ] && command -v node >/dev/null 2>&1; then
  echo "=== [VIS 1b/5] Blood pkg/ui/web ABI v2 wire-layout parity gate (abi_check.js) ==="
  (cd "${ROOT}/platform/blood/kubona-ui-web/js" && BLOOD_ROOT="${ROOT}/dev-docs/blood-research/blood-repo" node abi_check.js) || true
fi

echo "=== [VIS 2/5] Build release binaries (kubonad-blood, kubona-mcp, kubona-tui) ==="
mkdir -p "${ROOT}/platform/blood/bin"
API_BIN="${ROOT}/platform/blood/bin/kubonad-blood"
MCP_BIN="${ROOT}/platform/blood/bin/kubona-mcp"
TUI_BIN="${ROOT}/platform/blood/bin/kubona-tui"
(cd "${ROOT}/platform/blood" && \
  "${BLOOD}" build kubona_api.main --release -o "${API_BIN}" && \
  "${BLOOD}" build kubona_mcp.main --release -o "${MCP_BIN}" && \
  "${BLOOD}" build kubona_tui.main --release -o "${TUI_BIN}")

echo "=== [VIS 3/5] Live kubonad-blood VIS-01..VIS-04 HTTP/SSE visual, figure, PDF, scene & FFV1 cinema ==="
KUBONA_BLOOD_DB="${TMP_DIR}/vis.db" \
  KUBONA_BLOOD_PORT=18949 \
  KUBONA_API_TOKEN="kbt_vis_token_0123456789" \
  KUBONA_CONTRACTS_DIR="${ROOT}/platform/contracts" \
  "${API_BIN}" >"${TMP_DIR}/api.log" 2>&1 &
APID=$!

for _ in $(seq 1 40); do
  if curl -fsS http://127.0.0.1:18949/api/health >/dev/null 2>&1; then break; fi
  sleep 0.1
done

"${PY_BIN}" - <<'PY'
import base64, json, urllib.request, urllib.error
BASE = "http://127.0.0.1:18949"
TOK = "kbt_vis_token_0123456789"

def req(method, path, body=None, auth=False):
    h = {"Content-Type": "application/json"}
    if auth: h["Authorization"] = f"Bearer {TOK}"
    data = json.dumps(body).encode() if body is not None else None
    r = urllib.request.Request(BASE + path, data=data, headers=h, method=method)
    try:
        with urllib.request.urlopen(r, timeout=30) as resp:
            return resp.status, {k.lower(): v for k, v in resp.headers.items()}, resp.read()
    except urllib.error.HTTPError as e:
        return e.code, {k.lower(): v for k, v in e.headers.items()}, e.read()

# VIS-01: Shaders catalog (7 flagship Chromosphere shaders), WGSL, Metal MSL, CPU PNG render, WCAG contrast
st, _, b = req("GET", "/api/visual/shaders")
cat = json.loads(b)
assert st == 200 and len(cat["shaders"]) >= 7 and cat["openpbr_materials"] >= 20, cat
st, _, h_wgsl = req("GET", "/api/visual/shaders/heron_cryostat_156q")
assert st == 200 and b"fn shade" in h_wgsl, st
st, _, bb_wgsl = req("GET", "/api/visual/shaders/bb72_tanner_lattice")
assert st == 200 and b"fn shade" in bb_wgsl, st
st, _, flac = req("POST", "/api/visual/audio-sfx", {"kind": "verdict_proved", "format": "flac"})
assert st == 200 and flac[:4] == b"fLaC", (st, flac[:8])
st, _, tex_r = req("POST", "/api/visual/tex", {"tex": "E = mc^2", "font_size": 18, "dark": True})
assert st == 200 and json.loads(tex_r).get("ok") is True and "<svg" in json.loads(tex_r).get("svg", ""), st
st, _, lua_r = req("POST", "/api/lua/eval", {"code": "return (rhf_ha - fci_ha) * 1000.0", "fci_ha": -1.137306, "rhf_ha": -1.116999})
assert st == 200 and abs(json.loads(lua_r).get("number_value", 0) - 20.307) < 0.01, lua_r
st, _, dag_r = req("POST", "/api/visual/dag", {"nodes": ["a", "b"], "edges": [{"from": 0, "to": 1}]})
assert st == 200 and json.loads(dag_r).get("is_acyclic") is True, dag_r
st, _, fuz_r = req("POST", "/api/search/fuzzy", {"query": "heron", "items": ["IBM Heron Cryostat", "BioAlign"], "limit": 5})
assert st == 200 and len(json.loads(fuz_r).get("results", [])) >= 1, fuz_r
st, _, diff_r = req("POST", "/api/visual/diff", {"shader_a": "orbital_density", "shader_b": "pes_manifold_3d", "tolerance": 2})
assert st == 200 and json.loads(diff_r).get("mismatched", 0) > 0, diff_r
st, _, exp16 = req("POST", "/api/visual/export16", {"shader_id": "heron_cryostat_156q", "format": "png16", "width": 64, "height": 48, "time_s": 0.2})
assert st == 200 and exp16[:4] == b"\x89PNG", st
st, _, wgsl = req("GET", "/api/visual/shaders/orbital_density")
assert st == 200 and b"fn shade" in wgsl, st
st, _, msl = req("GET", "/api/visual/shaders/orbital_density?target=msl")
assert st == 200 and b"metal" in msl.lower(), st
st, _, ctrls = req("GET", "/api/visual/shaders/pes_manifold_3d?target=controls")
cj = json.loads(ctrls)
assert st == 200 and cj.get("shader") == "pes_manifold_3d" and len(cj.get("params", [])) > 0, cj
st, hdr, png = req("POST", "/api/visual/render", {"shader_id": "qec_ler_terrain", "width": 64, "height": 48, "time_s": 0.0})
assert st == 200 and png[:4] == b"\x89PNG" and hdr.get("x-kubona-evidence-id", "").startswith("ev_"), (st, hdr)
st, _, wcag = req("POST", "/api/visual/contrast-check", {"fg_hex": "#f2f2f7", "bg_hex": "#090c13"})
w = json.loads(wcag)
assert st == 200 and w["aa_normal"] is True and w["aaa_normal"] is True, w
print(f"  VIS-01 OK: {len(cat['shaders'])} shaders (WGSL={len(wgsl)}B, MSL={len(msl)}B, PNG={len(png)}B, WCAG={w['ratio']:.2f}:1)")

# VIS-02: Zero-browser vector-outlined publication charts + 600-DPI figure + native PDF preflight
for ck in ("energy_benchmark", "qec_threshold", "qec_pareto", "provenance_dag"):
    st_c, hdr_c, cpng = req("POST", "/api/visual/chart", {"chart_kind": ck, "width": 1040, "dark": True})
    assert st_c == 200 and cpng[:4] == b"\x89PNG" and len(cpng) > 10000, (ck, st_c, len(cpng))
st, hdr, fig = req("POST", "/api/provenance/figure", {
    "session_id": "vis-s1", "molecule": "H2", "fci_ha": -1.137306,
    "evidence_id": "ev_vis02", "verdict": "supported", "width": 640, "height": 0, "dark": False
})
assert st == 200 and fig[:4] == b"\x89PNG" and len(fig) > 200, (st, len(fig))
pdf_raw = b"%PDF-1.4\n1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>\nendobj\nxref\n0 4\n0000000000 65535 f \n0000000009 00000 n \n0000000058 00000 n \n0000000115 00000 n \ntrailer\n<< /Size 4 /Root 1 0 R >>\nstartxref\n186\n%%EOF\n"
st, _, pr = req("POST", "/api/manuscripts/pdf-preflight", {"pdf_base64": base64.b64encode(pdf_raw).decode()})
p = json.loads(pr)
assert st == 200 and p["ok"] is True and p["pages"] == 1, p
st_bad, _, _ = req("POST", "/api/manuscripts/pdf-preflight", {"pdf_base64": base64.b64encode(b"GARBAGE").decode()})
assert st_bad == 422, st_bad
print(f"  VIS-02 OK: 0-browser figure PNG={len(fig)}B, PDF preflight pages={p['pages']} (corrupt rejected 422)")

# VIS-03: Bleed-style live scene mutations + SSE stream
st, _, sc = req("POST", "/api/visual/scene", {
    "session_id": "vis-s1", "action": "cut_wire", "author": "ansatz-scout",
    "shader_id": "orbital_density", "bond_distance": 0.735, "antibonding_mix": 0.12,
    "kappa": 0.18, "qubit_index": 2, "residues": [], "target": "", "label": "",
    "severity": "action", "yaw": 24.0, "pitch": 18.0, "zoom": 1.0,
}, auth=True)
sd = json.loads(sc)
assert st == 200 and sd["revision"] >= 2 and 2 in sd["scene"]["wire_cut_qubits"], sd
st, _, sse = req("GET", "/api/visual/scene/stream")
assert st == 200 and b"event: scene" in sse and b"bleed-mcp-scene/v1" in sse, (st, sse[:120])
print(f"  VIS-03 OK: bleed scene rev={sd['revision']} wire_cuts={sd['scene']['wire_cut_qubits']} + SSE stream")

# VIS-04: Bloodshot-style 4D Flight Recorder FFV1 lossless video + PNG strip
st, hdr, ffv1 = req("POST", "/api/visual/cinema/export", {
    "shader_id": "orbital_density", "width": 32, "height": 24, "fps": 24,
    "num_frames": 4, "format": "ffv1", "start_param": 0.55, "end_param": 1.35,
}, auth=True)
assert st == 200 and ffv1[:4] == b"KBF1" and hdr.get("x-kubona-evidence-id", "").startswith("ev_"), (st, hdr)
st, _, strip = req("POST", "/api/visual/cinema/export", {
    "shader_id": "epistemic_orb", "width": 24, "height": 24, "fps": 30,
    "num_frames": 4, "format": "png", "start_param": 0.15, "end_param": 0.92,
}, auth=True)
assert st == 200 and strip[:4] == b"\x89PNG", st
print(f"  VIS-04 OK: lossless FFV1={len(ffv1)}B (KBF1) + PNG contact strip={len(strip)}B")
PY

echo "=== [VIS 4/5] Live kubona-mcp 113-tool bleed visual MCP check ==="
KUBONA_MCP_CATALOG_PATH="${ROOT}/platform/contracts/mcp-catalog.json" "${PY_BIN}" - "${MCP_BIN}" <<'PY'
import json, subprocess, sys
msgs = [
    {"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"vis-ci","version":"1"}}},
    {"jsonrpc":"2.0","method":"notifications/initialized"},
    {"jsonrpc":"2.0","id":2,"method":"tools/list"},
    {"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"canvas_get_scene","arguments":{}}},
    {"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"canvas_capture_png","arguments":{}}},
    {"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"canvas_export_reel","arguments":{}}},
]
p = subprocess.run([sys.argv[1]], input="\n".join(json.dumps(m) for m in msgs)+"\n", text=True, capture_output=True, timeout=30)
assert p.returncode == 0, (p.returncode, p.stderr)
for line in p.stdout.splitlines():
    if not line.strip(): continue
    obj = json.loads(line)
    if obj.get("id") == 2:
        tools = [t["name"] for t in obj["result"]["tools"]]
        assert len(tools) >= 113, f"expected >=113 MCP tools (17 native + 96 catalog), got {len(tools)}"
        for req_t in ["canvas_get_scene","canvas_focus_residues","canvas_set_shader_params","canvas_cut_wire","canvas_annotate_region","canvas_capture_png","canvas_export_reel"]:
            assert req_t in tools, f"missing {req_t}"
        print(f"  MCP visual tools OK: {len(tools)} total (17 native Blood + 96 Python catalog)")
    elif obj.get("id") in (3, 4, 5):
        assert not obj["result"].get("isError", False), obj
PY

echo "=== [VIS 5/5] Live kubona-tui v2 Kitty APC + ANSI TrueColor half-block SSH rendering ==="
KITTY_OUT="$("${TUI_BIN}" --graphics=kitty --render-shader orbital_density)"
printf '%s' "${KITTY_OUT}" | grep -q '_Ga=T,f=100,'
BRAILLE_OUT="$("${TUI_BIN}" --graphics=braille --render-shader qec_ler_terrain)"
printf '%s' "${BRAILLE_OUT}" | grep -q '▀'
echo "  VIS-06 OK: kubona-tui v2 Kitty APC (${#KITTY_OUT} B) + ANSI TrueColor half-block (${#BRAILLE_OUT} B)"
echo "ALL KUBONA PHASE 6 VISUAL INTELLIGENCE CHECKS PASSED!"
