"""Deterministic, advisory-only crypto audit agent (MVP).

Grounded in CRYPTO_POLICY.md and the tracked CBOM. Read-only: never writes to
the scanned tree, never executes scanned code, never makes network calls.
"""
from .scanner import scan_archive, scan_path, render_markdown, sign_report

__all__ = ["scan_path", "scan_archive", "render_markdown", "sign_report"]
