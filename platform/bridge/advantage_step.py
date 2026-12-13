"""Advantage mission step: certify ledger-derived challenger intervals.

A-05: the Go server extracts the hardware and classical metric intervals from
settled ledger jobs and marks the payload ``evidence_basis=ledger_jobs``.
This module builds the real ``AdvantageInstance``/``MetricResult`` dataclasses
and certifies. Caller-supplied metrics without the marker are never certified
as measured: an interval is evidence only when it came from a settled job.
"""

from __future__ import annotations

import hashlib
import json
from typing import Any


def _blocked(step_index: int, reason: str, layer: str, action: str) -> dict[str, Any]:
    return {
        "success": True,
        "status": "blocked",
        "summary": f"advantage step #{step_index} blocked: {reason}",
        "reason": reason,
        "evidence": {"domain": "advantage", "measured": False, "evidence_mode": "in_process"},
        "blame": {
            "layer": layer,
            "action": action,
            "confidence": 1.0,
            "should_mutate_code": False,
            "should_retry_identical": False,
        },
        "folded_card": {
            "folded": True,
            "step_index": step_index,
            "domain": "advantage",
            "outcome": "blocked",
            "reason": reason,
        },
    }


def _cert_dict(cert: Any) -> dict[str, Any]:
    if hasattr(cert, "to_dict"):
        return cert.to_dict()
    try:
        from dataclasses import asdict

        return asdict(cert)
    except Exception:  # noqa: BLE001 - non-dataclass certifier shapes
        return dict(vars(cert))


def run_advantage_step(payload: dict, step_index: int) -> dict[str, Any]:
    inst = payload.get("instance") if isinstance(payload.get("instance"), dict) else None
    hw_m = payload.get("hardware") if isinstance(payload.get("hardware"), dict) else None
    cl_m = payload.get("classical") if isinstance(payload.get("classical"), dict) else None
    basis = str(payload.get("evidence_basis") or "")
    if not (inst and hw_m and cl_m):
        return _blocked(
            step_index,
            "no advantage certifier / measured hardware & classical challenger intervals provided",
            "missing_challenger",
            "supply_classical_challenger",
        )
    if basis != "ledger_jobs":
        return _blocked(
            step_index,
            "advantage certification requires ledger-derived intervals (evidence_basis=ledger_jobs); caller-supplied metrics are not measured",
            "unmeasured_interval",
            "supply_settled_job_ids",
        )

    from kubona.mission.advantage import AdvantageInstance, MetricResult
    from kubona.mission.advantage import certify as certify_advantage

    try:
        a_inst = AdvantageInstance(
            instance_id=str(inst.get("instance_id") or f"adv_{step_index}"),
            circuit_hash=str(inst.get("circuit_hash") or f"mission-step-{step_index}"),
            backend=str(inst.get("backend") or hw_m.get("backend") or "unknown"),
            layout=str(inst.get("layout") or "default"),
            shots=int(inst.get("shots") or hw_m.get("shots") or 1),
            metric=str(inst.get("metric") or hw_m.get("quantity") or "energy"),
            assumptions=list(inst.get("assumptions") or ["server-extracted ledger intervals"]),
            classical_budget_seconds=int(inst.get("classical_budget_seconds") or 3600),
            boundary=str(inst.get("boundary") or "unclassified"),
            direction=str(inst.get("direction") or "lower"),
        )
        hw_r = MetricResult(
            value=float(hw_m["value"]),
            ci_low=float(hw_m["ci_low"]),
            ci_high=float(hw_m["ci_high"]),
            seconds=float(hw_m.get("wall_seconds", 0.0)),
            cost_usd=float(hw_m.get("cost_usd", 0.0)),
        )
        cl_r = MetricResult(
            value=float(cl_m["value"]),
            ci_low=float(cl_m["ci_low"]),
            ci_high=float(cl_m["ci_high"]),
            seconds=float(cl_m.get("wall_seconds", 0.0)),
            cost_usd=float(cl_m.get("cost_usd", 0.0)),
        )
        cert = certify_advantage(a_inst, hw_r, cl_r)
    except (KeyError, TypeError, ValueError) as exc:
        return _blocked(
            step_index,
            f"advantage certification refused malformed evidence: {exc}",
            "malformed_evidence",
            "fix_job_result",
        )

    cert_dict = _cert_dict(cert)
    cert_sha = str(
        getattr(cert, "certificate_sha256", "")
        or hashlib.sha256(json.dumps(cert_dict, sort_keys=True, default=str).encode()).hexdigest()
    )
    verdict_s = str(cert_dict.get("verdict") or "")
    st = "completed" if verdict_s == "advantage" else "blocked"
    return {
        "success": True,
        "status": st,
        "summary": f"Advantage certification verdict: {verdict_s}",
        "reason": "" if st == "completed" else f"classical challenger not outperformed (verdict={verdict_s})",
        "evidence": {
            "domain": "advantage",
            "measured": True,
            "evidence_basis": "ledger_jobs",
            "verdict": verdict_s,
            "certificate_sha256": cert_sha,
            "certificate": cert_dict,
            "hardware_job_id": hw_m.get("job_id"),
            "classical_job_id": cl_m.get("job_id"),
        },
        "folded_card": {
            "folded": True,
            "step_index": step_index,
            "domain": "advantage",
            "outcome": st,
            "verdict": verdict_s,
        },
    }
