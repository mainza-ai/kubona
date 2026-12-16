"""Deterministic, advisory-only crypto audit agent (MVP).

Grounded in CRYPTO_POLICY.md and the tracked CBOM. Read-only: never writes to
the scanned tree, never executes scanned code, never makes network calls.
"""
from .scanner import (
    evaluate_fixture_corpus, explain_finding, export_cbom, render_markdown,
    scan_archive, scan_path, sign_report,
)

__all__ = [
    "evaluate_fixture_corpus", "explain_finding", "export_cbom", "render_markdown",
    "scan_archive", "scan_path", "sign_report",
]
