"""I-06: the benchmark suite runs real code and fails on an injected regression."""

from __future__ import annotations

import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))

from kubona.benchmarks.suite import run_full_benchmark_suite  # noqa: E402


def test_suite_is_green_and_reports_real_qec_module():
    report = run_full_benchmark_suite()
    assert report.all_passed is True
    assert report.passed_count == report.total_count == 4
    qec = next(r for r in report.results if r.name == "pre2023_qec_rediscovery")
    assert "rotated_surface_d3_module" in qec.details["codes"]
    assert qec.details["codes"]["rotated_surface_d3_module"] is True
    assert report.qpu_spend_usd == 0.0


def test_injected_regression_turns_the_suite_red():
    report = run_full_benchmark_suite(inject_regression=True)
    assert report.all_passed is False
    assert any(r.name == "regression_injection_probe" and not r.passed for r in report.results)
