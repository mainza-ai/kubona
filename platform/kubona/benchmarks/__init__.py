"""External scientific & security benchmark harness (P4.3 — strictly $0.00 QPU spend)."""

from .suite import (
    BenchmarkResult,
    BenchmarkSuiteReport,
    run_asb_injection_resistance_benchmark,
    run_exploration_eig_benchmark,
    run_full_benchmark_suite,
    run_paperbenchx_repro_benchmark,
    run_pre2023_qec_rediscovery_benchmark,
)

__all__ = [
    "BenchmarkResult",
    "BenchmarkSuiteReport",
    "run_asb_injection_resistance_benchmark",
    "run_exploration_eig_benchmark",
    "run_full_benchmark_suite",
    "run_paperbenchx_repro_benchmark",
    "run_pre2023_qec_rediscovery_benchmark",
]
