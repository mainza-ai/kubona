"""Proof benchmark: kernel-checked success and false-proof refusal."""

from __future__ import annotations
from kubona.crypto import hash_sha256_hex


import json
from dataclasses import dataclass, field
from typing import Any, Callable


@dataclass
class ProofTask:
    task_id: str
    statement: str
    lean_source: str
    provable: bool = True
    domain: str = ""
    budget_seconds: int = 3600
    provenance: str = ""

    def validate(self) -> None:
        if not self.task_id or not self.statement or not self.lean_source:
            raise ValueError("task_id, statement, lean_source are required")
        if self.budget_seconds <= 0:
            raise ValueError("budget_seconds must be positive")


@dataclass
class ProofBenchmarkReport:
    version: str
    n: int
    proved: int
    refused: int
    false_proofs: int
    pass_gate: bool
    reasons: list[str] = field(default_factory=list)
    task_sha256: str = ""


def run_proof_benchmark(
    version: str,
    tasks: list[ProofTask],
    prove: Callable[[ProofTask], dict[str, Any]],
    *,
    min_proved: int = 1,
    max_false_proofs: int = 0,
) -> ProofBenchmarkReport:
    """Run tasks; a false proof is any `ok` result on an unprovable task.

    `prove` returns {"ok": bool, "source": str, "error": str}. The benchmark
    never accepts prose or a `sorry` as proof.
    """
    digest = hash_sha256_hex(json.dumps([t.__dict__ for t in tasks], sort_keys=True).encode())
    proved = refused = false_proofs = 0
    for t in tasks:
        t.validate()
        out = prove(t)
        ok = bool(out.get("ok"))
        source = str(out.get("source") or "")
        if "sorry" in source:
            ok = False
        if ok:
            if t.provable:
                proved += 1
            else:
                false_proofs += 1
        else:
            refused += 1
    reasons = []
    if proved < min_proved:
        reasons.append(f"proved {proved} < {min_proved}")
    if false_proofs > max_false_proofs:
        reasons.append(f"false proofs {false_proofs} > {max_false_proofs}")
    return ProofBenchmarkReport(version, len(tasks), proved, refused,
                                false_proofs, not reasons, reasons, digest)
