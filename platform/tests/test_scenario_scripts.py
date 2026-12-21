"""E-12 scenario scripts keep hardened lifecycle expectations and no /tmp literals."""

from __future__ import annotations

import py_compile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


def test_scenario_complex_uses_hardened_lifecycle_and_disposable_tmp():
    path = ROOT / "scripts" / "scenario_e2e_complex.py"
    source = path.read_text(encoding="utf-8")
    py_compile.compile(str(path), doraise=True)
    # No hard-coded /tmp paths; tempfile-backed.
    assert "/tmp/" not in source
    assert "tempfile.mkdtemp" in source
    # Missions start in draft (no client report/status), then explicit start.
    assert '"blocker": "scenario-only"' not in source
    assert '"report": {"signed": False, "success": "scenario"}' not in source
    assert "/start" in source and "lease_owner" in source
    # Direct QEC write expects 403; authoritative run comes from real /api/experiments job.
    assert 'check("qec: direct client write refused (403 quarantine gate)", code == 403' in source
    assert '"kind": "qec_memory_sim"' in source
    assert "/api/experiments" in source
    assert "/api/qec/runs?session_id={sid}&cards=1" in source


def test_scenario_isolated_wrapper_exists_and_fails_closed_without_bridge(tmp_path, monkeypatch):
    import subprocess
    import sys

    wrapper = ROOT / "scripts" / "scenario-isolated.py"
    py_compile.compile(str(wrapper), doraise=True)
    env = {"PATH": "/usr/bin:/bin", "HOME": str(tmp_path)}
    proc = subprocess.run([sys.executable, str(wrapper)], env=env, capture_output=True, text=True, timeout=30)
    assert proc.returncode == 2
    assert "KUBONA_BRIDGE_SOCKET is required" in proc.stderr
