"""Versioned quantum-advantage instance registry and certificate.

A certificate is only `advantage` when a classical challenger ran, the
instance is pre-registered, the metric has a confidence interval, and the
hardware result separates from the classical baseline. Otherwise the verdict is
`no_advantage` or `inconclusive`; it is never inferred from hardware alone.
"""

from __future__ import annotations
from kubona.crypto import hash_sha256_hex


import json
import os
import shlex
import subprocess
from dataclasses import asdict, dataclass
from pathlib import Path
from typing import Any


@dataclass
class AdvantageInstance:
    instance_id: str
    circuit_hash: str
    backend: str
    layout: str
    shots: int
    metric: str
    assumptions: list[str]
    classical_budget_seconds: int = 3600
    boundary: str = "unclassified"
    direction: str = "higher"  # higher | lower (e.g. energy error / runtime)

    def validate(self) -> None:
        if not self.instance_id or not self.circuit_hash or not self.backend:
            raise ValueError("instance_id, circuit_hash, backend are required")
        if self.shots <= 0 or self.classical_budget_seconds <= 0:
            raise ValueError("shots and classical_budget_seconds must be positive")
        if not self.metric or not self.assumptions:
            raise ValueError("metric and assumptions are required")
        if self.boundary not in {"unclassified", "classically_easy", "certifiable"}:
            raise ValueError("invalid boundary classification")
        if self.direction not in {"higher", "lower"}:
            raise ValueError("direction must be 'higher' or 'lower'")


@dataclass
class MetricResult:
    value: float
    ci_low: float
    ci_high: float
    seconds: float
    cost_usd: float = 0.0
    fidelity: float | None = None


@dataclass
class Certificate:
    instance_id: str
    verdict: str  # advantage | no_advantage | inconclusive
    reason: str
    hardware: dict[str, Any]
    classical: dict[str, Any]
    assumptions: list[str]
    boundary: str
    certificate_sha256: str = ""

    def seal(self) -> "Certificate":
        body = json.dumps(asdict(self), sort_keys=True, separators=(",", ":")).encode()
        self.certificate_sha256 = hash_sha256_hex(body)
        return self


def certify(instance: AdvantageInstance, hardware: MetricResult, classical: MetricResult) -> Certificate:
    instance.validate()
    hw = asdict(hardware)
    cl = asdict(classical)
    if instance.boundary == "classically_easy":
        return Certificate(instance.instance_id, "no_advantage",
                           "pre-registered boundary marks this instance classically easy",
                           hw, cl, instance.assumptions, instance.boundary).seal()
    if instance.boundary != "certifiable":
        return Certificate(instance.instance_id, "inconclusive",
                           "instance boundary is unclassified; mark 'certifiable' before certifying advantage",
                           hw, cl, instance.assumptions, instance.boundary).seal()
    if classical.seconds <= 0:
        return Certificate(instance.instance_id, "inconclusive",
                           "classical challenger did not run", hw, cl,
                           instance.assumptions, instance.boundary).seal()
    # Directional interval separation: higher-is-better vs lower-is-better.
    if instance.direction == "lower":
        if hardware.ci_high < classical.ci_low:
            return Certificate(instance.instance_id, "advantage",
                               "hardware interval separates strictly below the classical challenger",
                               hw, cl, instance.assumptions, instance.boundary).seal()
        if classical.ci_high <= hardware.ci_low:
            return Certificate(instance.instance_id, "no_advantage",
                               "classical challenger interval meets or improves upon hardware",
                               hw, cl, instance.assumptions, instance.boundary).seal()
    else:
        if hardware.ci_low > classical.ci_high:
            return Certificate(instance.instance_id, "advantage",
                               "hardware interval separates above the classical challenger",
                               hw, cl, instance.assumptions, instance.boundary).seal()
        if classical.ci_low >= hardware.ci_high:
            return Certificate(instance.instance_id, "no_advantage",
                               "classical challenger interval meets or exceeds hardware",
                               hw, cl, instance.assumptions, instance.boundary).seal()
    return Certificate(instance.instance_id, "inconclusive",
                       "hardware and classical intervals overlap",
                       hw, cl, instance.assumptions, instance.boundary).seal()


def run_classical_challenger(command: str, timeout: int = 3600) -> MetricResult:
    if not command.strip():
        raise ValueError("classical challenger command is required")
    proc = subprocess.run(shlex.split(command), capture_output=True, text=True, timeout=timeout)
    if proc.returncode != 0:
        raise RuntimeError(f"classical challenger failed: {proc.stderr.strip()[:500]}")
    raw = json.loads(proc.stdout)
    return MetricResult(value=float(raw["value"]), ci_low=float(raw["ci_low"]),
                        ci_high=float(raw["ci_high"]), seconds=float(raw["seconds"]),
                        cost_usd=float(raw.get("cost_usd", 0)),
                        fidelity=raw.get("fidelity"))


class InstanceRegistry:
    def __init__(self, root: str | Path | None = None):
        base = root or os.environ.get("KUBONA_ADVANTAGE_DIR") or (Path.home() / ".kubona" / "advantage")
        self.root = Path(base)
        self.root.mkdir(parents=True, exist_ok=True)

    def _path(self, instance_id: str) -> Path:
        import re
        if not re.fullmatch(r"adv_[A-Za-z0-9_-]{1,64}", instance_id):
            raise ValueError(f"invalid advantage instance id {instance_id!r}")
        return self.root / f"{instance_id}.json"

    def save(self, instance: AdvantageInstance) -> None:
        instance.validate()
        path = self._path(instance.instance_id)
        tmp = self.root / f".{instance.instance_id}.tmp"
        tmp.write_text(json.dumps(asdict(instance), indent=2, sort_keys=True))
        os.replace(tmp, path)

    def load(self, instance_id: str) -> AdvantageInstance:
        raw = json.loads(self._path(instance_id).read_text())
        return AdvantageInstance(**raw)
