"""A-05: advantage mission steps certify only ledger-derived intervals.

The Go server extracts hardware/classical metric intervals from settled ledger
jobs and marks the payload ``evidence_basis=ledger_jobs``. Caller-supplied
metric dicts without that marker must never be certified as measured.
"""

from __future__ import annotations

from advantage_step import run_advantage_step


def _metric(value: float, unc: float, job: str) -> dict:
    return {
        "value": value,
        "ci_low": value - unc,
        "ci_high": value + unc,
        "wall_seconds": 1.5,
        "cost_usd": 0.0,
        "job_id": job,
        "quantity": "energy",
        "backend": "test",
    }


def _payload(basis: str = "ledger_jobs", boundary: str = "certifiable") -> dict:
    return {
        "instance": {
            "instance_id": "adv-test",
            "circuit_hash": "hash-test",
            "backend": "hardware:vendor-1",
            "layout": "default",
            "shots": 1024,
            "metric": "energy",
            "assumptions": ["server-extracted ledger intervals"],
            "boundary": boundary,
            "direction": "lower",
        },
        # lower is better: hardware 0.9±0.05 separates below classical 1.5±0.1
        "hardware": _metric(0.9, 0.05, "job-hw"),
        "classical": _metric(1.5, 0.1, "job-cl"),
        "evidence_basis": basis,
    }


def test_caller_intervals_without_ledger_basis_are_not_certified():
    out = run_advantage_step(_payload(basis=""), 1)
    assert out["status"] == "blocked"
    assert out["evidence"]["measured"] is False
    assert "ledger-derived" in out["reason"]


def test_ledger_intervals_certify_advantage():
    out = run_advantage_step(_payload(), 1)
    assert out["status"] == "completed", out
    assert out["evidence"]["evidence_basis"] == "ledger_jobs"
    assert out["evidence"]["certificate"]["verdict"] == "advantage"
    assert out["evidence"]["certificate_sha256"]


def test_unclassified_boundary_is_inconclusive_not_advantage():
    out = run_advantage_step(_payload(boundary="unclassified"), 1)
    assert out["status"] == "blocked"
    assert out["evidence"]["certificate"]["verdict"] == "inconclusive"


def test_overlapping_intervals_do_not_claim_advantage():
    payload = _payload()
    payload["hardware"] = _metric(1.5, 0.2, "job-hw")
    payload["classical"] = _metric(1.5, 0.2, "job-cl")
    out = run_advantage_step(payload, 1)
    assert out["status"] == "blocked"
    assert out["evidence"]["certificate"]["verdict"] != "advantage"


def test_missing_instance_metadata_defaults_without_crashing():
    payload = _payload()
    payload["instance"] = {"instance_id": "adv-partial"}
    out = run_advantage_step(payload, 3)
    # Defaults fill the dataclass; the verdict is honest, never a TypeError.
    assert out["status"] in ("completed", "blocked")
    assert out["evidence"]["certificate"]["verdict"] in ("advantage", "no_advantage", "inconclusive")
