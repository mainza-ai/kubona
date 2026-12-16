"""Provider TLS probe baseline regression comparison."""
from __future__ import annotations

import importlib.util
from pathlib import Path


def _load_probe():
    path = Path(__file__).resolve().parents[2] / "scripts" / "provider-tls-probe.py"
    spec = importlib.util.spec_from_file_location("provider_tls_probe", path)
    mod = importlib.util.module_from_spec(spec)
    assert spec.loader is not None
    spec.loader.exec_module(mod)
    return mod


def test_baseline_regressions_detect_new_downgrade_only():
    probe = _load_probe()
    baseline = {"results": [
        {"provider": "a", "host": "a.example", "ok": True, "hybrid": True},
        {"provider": "b", "host": "b.example", "ok": True, "hybrid": False, "downgrade": True},
    ]}
    current = [
        {"provider": "a", "host": "a.example", "ok": True, "hybrid": False, "downgrade": True},
        {"provider": "b", "host": "b.example", "ok": True, "hybrid": False, "downgrade": True},
    ]
    regs = probe.compare_with_baseline(current, baseline)
    assert [r["provider"] for r in regs] == ["a"] and regs[0]["reason"] == "downgrade"
    # Previously hybrid endpoint going unreachable is also a regression.
    current[0] = {"provider": "a", "host": "a.example", "ok": False}
    regs = probe.compare_with_baseline(current, baseline)
    assert [r["provider"] for r in regs] == ["a"] and regs[0]["reason"] == "unreachable"
    # Baseline classical-only staying classical is not a regression.
    assert probe.compare_with_baseline([current[1]], baseline) == []
