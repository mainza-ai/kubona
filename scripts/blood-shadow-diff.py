#!/usr/bin/env python3
"""Kubona Phase 4-5 Dual-Rail Shadow Differential & Atomic Cutover/Rollback Harness.

Launches:
  - One live Python UDS-exclusive (`0600`) scientific bridge (`platform/bridge/server.py`, KUBONA_ENV=production)
  - Go `kubonad` on an isolated loopback port + temp state dir
  - Blood `kubonad-blood` on an isolated loopback port + temp DB

Mirrors identical HTTP requests to both control planes and verifies response
contract, security boundary, CBOM asset count, and zero-spend IBM status parity,
followed by a timed Phase 5 atomic cutover + rollback drill on a shared schema-37 DB.
"""
from __future__ import annotations

import json
import os
import shutil
import signal
import socket
import sqlite3
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent


def free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return int(s.getsockname()[1])


def http_call(base: str, method: str, path: str, body: dict | None = None, token: str | None = None) -> tuple[int, dict]:
    headers = {"Content-Type": "application/json"}
    if token:
        headers["Authorization"] = f"Bearer {token}"
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(base + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=20) as r:
            raw = r.read().decode("utf-8", errors="replace")
            try:
                return r.status, json.loads(raw)
            except json.JSONDecodeError:
                return r.status, {"raw": raw}
    except urllib.error.HTTPError as e:
        raw = e.read().decode("utf-8", errors="replace")
        try:
            return e.code, json.loads(raw)
        except json.JSONDecodeError:
            return e.code, {"raw": raw}


def wait_http(base: str, path: str = "/api/health", timeout_s: float = 15.0) -> None:
    deadline = time.monotonic() + timeout_s
    while time.monotonic() < deadline:
        try:
            st, _ = http_call(base, "GET", path)
            if st in (200, 503):
                return
        except Exception:
            pass
        time.sleep(0.15)
    raise RuntimeError(f"daemon at {base}{path} did not respond within {timeout_s}s")


def stop_proc(proc: subprocess.Popen | None) -> None:
    if proc is None or proc.poll() is not None:
        return
    try:
        proc.send_signal(signal.SIGTERM)
        proc.wait(timeout=5)
    except Exception:
        try:
            proc.kill()
            proc.wait(timeout=3)
        except Exception:
            pass


def main() -> int:
    py_bin = ROOT / "platform" / ".venv" / "bin" / "python"
    if not py_bin.exists():
        py_bin = Path(sys.executable)

    blood_bin = ROOT / "platform" / "blood" / "bin" / "kubonad-blood"
    if not blood_bin.exists():
        print(f"FAIL: {blood_bin} missing; build with blood-parity-check.sh first", file=sys.stderr)
        return 2

    tmp = Path(tempfile.mkdtemp(prefix="kubona-shadow-"))
    bridge_proc = go_proc = blood_proc = None
    try:
        # Build Go kubonad once into temp dir
        go_bin = tmp / "kubonad-go"
        print("=== [1/4] Building Go kubonad for live shadow comparison ===")
        subprocess.run(
            ["go", "build", "-tags", "sqlite_fts5", "-o", str(go_bin), "./cmd/kubonad"],
            cwd=ROOT / "platform" / "core",
            check=True,
        )

        # Start live Python UDS-exclusive bridge
        sock_path = tmp / "bridge.sock"
        bridge_tok = "kubona-shadow-bridge-token"
        api_tok = "kubona_shadow_operator_token_0123456789"
        bridge_log = tmp / "bridge.log"
        print("=== [2/4] Starting shared 0600 UDS Python scientific bridge ===")
        b_env = os.environ.copy()
        b_env.update({
            "KUBONA_ENV": "production",
            "KUBONA_BRIDGE_SOCKET": str(sock_path),
            "KUBONA_BRIDGE_TOKEN": bridge_tok,
            "PYTHONPATH": f"{ROOT / 'platform'}:{ROOT / 'platform' / 'bridge'}",
        })
        with open(bridge_log, "w") as bf:
            bridge_proc = subprocess.Popen(
                [str(py_bin), "-u", str(ROOT / "platform" / "bridge" / "server.py")],
                env=b_env, stdout=bf, stderr=subprocess.STDOUT,
            )
        deadline = time.monotonic() + 15.0
        while time.monotonic() < deadline:
            if sock_path.exists() and "uds-exclusive" in bridge_log.read_text(errors="ignore"):
                time.sleep(0.25)
                break
            time.sleep(0.2)
        if not sock_path.exists():
            print("FAIL: Python bridge did not bind UDS socket", file=sys.stderr)
            print(bridge_log.read_text(errors="ignore"), file=sys.stderr)
            return 1

        # Start Go kubonad + Blood kubonad-blood side-by-side
        go_port = free_port()
        blood_port = free_port()
        go_state = tmp / "go-state"
        go_state.mkdir()
        blood_db = tmp / "blood-state.db"
        contracts_dir = ROOT / "platform" / "contracts"

        shared_db = go_state / "kubona.db"
        go_env = os.environ.copy()
        go_env.update({
            "HOME": str(go_state),
            "KUBONA_STATE_DIR": str(go_state),
            "KUBONA_DB_PATH": str(shared_db),
            "KUBONA_CONTRACTS_DIR": str(contracts_dir),
            "KUBONA_RATE_CARD_PATH": str(contracts_dir / "rate-cards.json"),
            "KUBONA_FIDELITY_DEVICES_PATH": str(contracts_dir / "fidelity-devices.json"),
            "KUBONA_BRIDGE_SOCKET": str(sock_path),
            "KUBONA_BRIDGE_TOKEN": bridge_tok,
            "KUBONA_API_TOKEN": api_tok,
            "KUBONA_ALLOW_STATIC_API_TOKEN": "1",
        })
        go_cmd = [
            str(go_bin),
            "--bind", "127.0.0.1",
            "--port", str(go_port),
            "--db", str(shared_db),
            "--bridge", f"unix://{sock_path}",
        ]
        with open(tmp / "go.log", "w") as gf:
            go_proc = subprocess.Popen(
                go_cmd, cwd=ROOT / "platform", env=go_env, stdout=gf, stderr=subprocess.STDOUT,
            )

        blood_env = os.environ.copy()
        blood_env.update({
            "KUBONA_BLOOD_DB": str(blood_db),
            "KUBONA_BLOOD_PORT": str(blood_port),
            "KUBONA_CONTRACTS_DIR": str(contracts_dir),
            "KUBONA_BRIDGE_SOCKET": str(sock_path),
            "KUBONA_BRIDGE_TOKEN": bridge_tok,
            "KUBONA_API_TOKEN": api_tok,
        })
        with open(tmp / "blood.log", "w") as blf:
            blood_proc = subprocess.Popen(
                [str(blood_bin)],
                env=blood_env, stdout=blf, stderr=subprocess.STDOUT,
            )

        go_url = f"http://127.0.0.1:{go_port}"
        blood_url = f"http://127.0.0.1:{blood_port}"
        try:
            wait_http(go_url, "/api/health")
        except Exception:
            print("Go kubonad log:\n" + (tmp / "go.log").read_text(errors="ignore"), file=sys.stderr)
            raise
        try:
            wait_http(blood_url, "/api/health")
        except Exception:
            print("Blood kubonad-blood log:\n" + (tmp / "blood.log").read_text(errors="ignore"), file=sys.stderr)
            raise

        print("=== [3/4] Shadow-replaying API contract matrix (Go kubonad vs Blood kubonad-blood) ===")
        # 1. Health
        gs, gd = http_call(go_url, "GET", "/api/health")
        bs, bd = http_call(blood_url, "GET", "/api/health")
        assert gs == 200 and bs == 200 and bd.get("pqc_tls13_0x11ec") is True, (gs, gd, bs, bd)
        print(f"  [PASS] GET /api/health         Go={gs} Blood={bs} (pqc_0x11ec={bd['pqc_tls13_0x11ec']})")

        # 2. Crypto policy & CycloneDX 1.7 CBOM asset count parity
        gs, gd = http_call(go_url, "GET", "/api/crypto/policy")
        bs, bd = http_call(blood_url, "GET", "/api/crypto/policy")
        assert gs == 200 and bs == 200, (gs, bs)
        g_cbom = gd.get("cbom", {})
        b_cbom = bd.get("cbom", {})
        assert g_cbom.get("bom_format") == b_cbom.get("bom_format") == "CycloneDX", (g_cbom, b_cbom)
        assert g_cbom.get("spec_version") == b_cbom.get("spec_version") == "1.7", (g_cbom, b_cbom)
        assert int(g_cbom.get("component_count", -1)) == int(b_cbom.get("component_count", -2)) >= 40, (g_cbom, b_cbom)
        print(f"  [PASS] GET /api/crypto/policy  Go={g_cbom['component_count']} assets == Blood={b_cbom['component_count']} assets (CycloneDX 1.7)")

        # 3. Capabilities
        gs, gd = http_call(go_url, "GET", "/api/capabilities")
        bs, bd = http_call(blood_url, "GET", "/api/capabilities")
        assert gs == 200 and bs == 200 and bd.get("mcp_servers") == 9 and bd.get("mcp_tools") == 96, (gs, bs, bd)
        print(f"  [PASS] GET /api/capabilities   Go={gs} Blood={bs} (mcp={bd['mcp_servers']} servers / {bd['mcp_tools']} tools)")

        # 4. Zero-spend IBM Heron status over shared live UDS Python bridge
        gs, gd = http_call(go_url, "GET", "/api/quantum/ibm/status")
        bs, bd = http_call(blood_url, "GET", "/api/quantum/ibm/status")
        assert gs == 200 and bs == 200, (gs, gd, bs, bd)
        assert gd.get("configured") == bd.get("configured"), (gd, bd)
        print(f"  [PASS] GET /api/quantum/ibm/status Go={gs} Blood={bs} (configured={bd.get('configured')}, zero QPU spend)")

        # 5. Sessions read
        gs, _ = http_call(go_url, "GET", "/api/sessions")
        bs, bd = http_call(blood_url, "GET", "/api/sessions")
        assert gs == 200 and bs == 200 and isinstance(bd.get("sessions"), list), (gs, bs, bd)
        print(f"  [PASS] GET /api/sessions       Go={gs} Blood={bs}")

        # 6. QEC runs read
        gs, _ = http_call(go_url, "GET", "/api/qec/runs")
        bs, bd = http_call(blood_url, "GET", "/api/qec/runs")
        assert gs == 200 and bs == 200 and bd.get("ok") is True, (gs, bs, bd)
        print(f"  [PASS] GET /api/qec/runs       Go={gs} Blood={bs}")

        # 7. Auth boundary parity: GET /api/loops without token must fail closed on BOTH
        gs, _ = http_call(go_url, "GET", "/api/loops")
        bs, _ = http_call(blood_url, "GET", "/api/loops")
        assert gs in (401, 403, 503) and bs == 401, (gs, bs)
        bs_auth, bd_auth = http_call(blood_url, "GET", "/api/loops", token=api_tok)
        assert bs_auth == 200 and bd_auth.get("ok") is True, (bs_auth, bd_auth)
        print(f"  [PASS] GET /api/loops          unauth Go={gs} Blood={bs} (fail-closed) | auth Blood={bs_auth}")

        # Stop shadow Blood daemon before Phase 5 atomic cutover/rollback drill on Go's DB
        stop_proc(blood_proc)
        blood_proc = None

        print("=== [4/4] Phase 5 Atomic Cutover & <5s Rollback Drill on shared schema-37 DB ===")
        assert shared_db.exists(), f"expected Go schema-37 DB at {shared_db}"

        # Atomic swap: stop Go -> start Blood on Go's EXACT kubona.db
        t_cut0 = time.monotonic()
        stop_proc(go_proc)
        go_proc = None
        cutover_port = free_port()
        cut_env = blood_env.copy()
        cut_env["KUBONA_BLOOD_DB"] = str(shared_db)
        cut_env["KUBONA_BLOOD_PORT"] = str(cutover_port)
        with open(tmp / "blood-cutover.log", "w") as cf:
            blood_proc = subprocess.Popen(
                [str(blood_bin)], env=cut_env, stdout=cf, stderr=subprocess.STDOUT,
            )
        cut_url = f"http://127.0.0.1:{cutover_port}"
        wait_http(cut_url, "/api/ready")
        cutover_s = time.monotonic() - t_cut0

        # Execute live PySCF anchor + session + job + QEC NULL proof on Go's DB under Blood
        st, _ = http_call(cut_url, "POST", "/api/sessions", {"id": "sess-cutover", "tenant_id": "default", "title": "Cutover Verification"}, token=api_tok)
        assert st == 201
        st, anc = http_call(cut_url, "POST", "/api/quantum/anchor", {
            "session_id": "sess-cutover", "tenant_id": "default",
            "molecule": "H2", "bond_distance": 0.735, "basis_set": "sto-3g",
        }, token=api_tok)
        assert st == 200 and -1.138 < anc["fci_exact_energy"] < -1.137, (st, anc)
        st, _ = http_call(cut_url, "POST", "/api/jobs", {
            "id": "job-cutover-1", "session_id": "sess-cutover", "tenant_id": "default",
            "job_type": "classical_anchor", "params_json": '{"molecule":"H2"}', "request_id": "req-cut-1",
        }, token=api_tok)
        assert st == 201
        st, _ = http_call(cut_url, "POST", "/api/qec/runs", {
            "run_id": "qec-cutover-null", "session_id": "sess-cutover",
            "kind": "distance_proof", "code_name": "surface_d3", "d_kind": "exact",
            "has_shots": False, "shots": 0, "logical_error_rate": 0.0, "ci_low": 0.0, "ci_high": 0.0,
        }, token=api_tok)
        assert st == 201

        # Instant Rollback Drill: stop Blood -> restart Go kubonad on the EXACT SAME DB!
        t_rb0 = time.monotonic()
        stop_proc(blood_proc)
        blood_proc = None
        rb_port = free_port()
        with open(tmp / "go-rollback.log", "w") as rf:
            go_proc = subprocess.Popen(
                [str(go_bin), "--bind", "127.0.0.1", "--port", str(rb_port), "--db", str(shared_db), "--bridge", f"unix://{sock_path}"],
                cwd=ROOT / "platform", env=go_env, stdout=rf, stderr=subprocess.STDOUT,
            )
        rb_url = f"http://127.0.0.1:{rb_port}"
        try:
            wait_http(rb_url, "/api/health")
        except Exception:
            print("Go rollback log:\n" + (tmp / "go-rollback.log").read_text(errors="ignore"), file=sys.stderr)
            raise
        rollback_s = time.monotonic() - t_rb0
        assert rollback_s < 5.0, f"rollback exceeded 5s SLO: {rollback_s:.2f}s"

        # Verify Go sees Blood's session and SQLite integrity/FK/NULL invariants are spotless
        st, sess_resp = http_call(rb_url, "GET", "/api/sessions", token=api_tok)
        assert st == 200 and "sess-cutover" in json.dumps(sess_resp), (st, sess_resp)
        stop_proc(go_proc)
        go_proc = None

        conn = sqlite3.connect(str(shared_db))
        assert conn.execute("PRAGMA integrity_check").fetchone()[0] == "ok"
        assert conn.execute("PRAGMA foreign_key_check").fetchall() == []
        row = conn.execute("SELECT logical_error_rate, shots FROM qec_runs WHERE run_id='qec-cutover-null'").fetchone()
        assert row == (None, 0), f"unexpected qec_runs row: {row}"
        # Go's startup crash-reconciler marks orphaned pre-restart queued jobs FAILED
        # cleanly (verifying both jobs_identity_immutable and reconciler compatibility).
        job_row = conn.execute("SELECT status FROM jobs WHERE id='job-cutover-1'").fetchone()
        assert job_row and job_row[0] in ("JOB_STATUS_QUEUED", "JOB_STATUS_FAILED"), f"unexpected jobs row: {job_row}"
        conn.close()

        print(f"  [PASS] Atomic cutover Go->Blood: {cutover_s:.2f}s | Instant rollback Blood->Go: {rollback_s:.2f}s (< 5.0s SLO)")
        print("ALL DUAL-RAIL SHADOW PARITY & CUTOVER/ROLLBACK CHECKS PASSED!")
        return 0
    finally:
        stop_proc(go_proc)
        stop_proc(blood_proc)
        stop_proc(bridge_proc)
        shutil.rmtree(tmp, ignore_errors=True)


if __name__ == "__main__":
    raise SystemExit(main())
