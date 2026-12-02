"""Lean proof service, proof-attempt loop, and formalization auditor.

The daemon is intentionally Dockerless. This module is host/CI-side: it wraps a
Lean CLI/REPL, runs bounded proof attempts with compiler feedback, and separates
kernel acceptance from formalization faithfulness.
"""

from __future__ import annotations

import os
import re
import shutil
import subprocess
import tempfile
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, Callable


@dataclass
class CompileResult:
    ok: bool
    errors: str = ""
    goals: list[str] = field(default_factory=list)
    seconds: float = 0.0


class LeanCLI:
    """Bounded Lean CLI runner; refuses if Lean is absent."""

    def __init__(self, binary: str | None = None, timeout: int = 120):
        self.binary = binary or os.environ.get("KUBONA_LEAN_BIN", "lean")
        self.timeout = timeout
        if shutil.which(self.binary) is None:
            raise RuntimeError(f"Lean binary {self.binary!r} is unavailable")

    def compile(self, source: str) -> CompileResult:
        with tempfile.TemporaryDirectory(prefix="kubona-lean-") as td:
            path = Path(td) / "Main.lean"
            path.write_text(source)
            proc = subprocess.run([self.binary, str(path)], capture_output=True, text=True, timeout=self.timeout)
            err = (proc.stderr or proc.stdout or "").strip()
            goals = re.findall(r"unsolved goals\n(.+)", err, flags=re.S)
            return CompileResult(ok=proc.returncode == 0, errors=err[-8000:], goals=[goals[0].strip()] if goals else [])


@dataclass
class ProofAttempt:
    attempt: int
    ok: bool
    source: str
    errors: str
    cost_usd: float = 0.0
    seconds: float = 0.0


def proof_loop(
    initial_source: str,
    propose: Callable[[str, CompileResult], str],
    compiler: Any,
    *,
    max_attempts: int = 5,
    max_cost_usd: float = 10.0,
    cost_per_attempt: float = 0.0,
) -> tuple[bool, list[ProofAttempt], str]:
    """Generate/edit → compile → feedback loop. Never marks success without a clean compile."""
    if max_attempts < 1:
        raise ValueError("max_attempts must be positive")
    source = initial_source
    history: list[ProofAttempt] = []
    spent = 0.0
    for i in range(1, max_attempts + 1):
        result = compiler.compile(source)
        history.append(ProofAttempt(i, result.ok, source, result.errors, cost_per_attempt, result.seconds))
        if result.ok:
            return True, history, source
        spent += cost_per_attempt
        if spent >= max_cost_usd:
            break
        source = propose(source, result)
    return False, history, source


@dataclass
class FormalizationVerdict:
    pass_audit: bool
    reasons: list[str] = field(default_factory=list)
    conditions: dict[str, bool] = field(default_factory=dict)
    counterexample_checked: bool = False


_QUANTIFIERS = ("forall", "∀", "exists", "∃")
_EXISTENTIAL_QUANTIFIERS = ("exists", "∃")
_UNIVERSAL_QUANTIFIERS = ("forall", "∀")


def _strip_lean_comments(src: str) -> str:
    """Remove Lean 4 line comments (`-- ...`) and nested block comments (`/- ... -/`)."""
    out: list[str] = []
    i, n, depth = 0, len(src), 0
    while i < n:
        if depth == 0 and src[i:i + 2] == "--":
            nl = src.find("\n", i)
            if nl == -1:
                break
            out.append("\n")
            i = nl + 1
            continue
        if src[i:i + 2] == "/-":
            depth += 1
            i += 2
            continue
        if depth > 0 and src[i:i + 2] == "-/":
            depth -= 1
            i += 2
            continue
        if depth == 0:
            out.append(src[i])
        i += 1
    return "".join(out)


_FORBIDDEN_LEAN_TOKENS = (
    ("sorry", r"\bsorry\b"),
    ("admit", r"\badmit\b"),
    ("axiom", r"\baxiom\b"),
    ("native_decide", r"\bnative_decide\b"),
    ("unsafe", r"\bunsafe\b"),
    ("implemented_by", r"\bimplemented_by\b"),
)


def _check_pistis_five_conditions(informal: str, code: str) -> tuple[dict[str, bool], list[str]]:
    """Pistis 5-condition formalization faithfulness audit (arXiv:2608.15432)."""
    reasons: list[str] = []
    conds = {
        "forbidden_constructs": True,
        "theorem_declaration": True,
        "quantifier_polarity": True,
        "domain_type_fidelity": True,
        "non_vacuous_hypothesis": True,
    }
    if not informal.strip():
        reasons.append("informal claim is empty")
        conds["theorem_declaration"] = False
    if not code.strip():
        reasons.append("Lean statement is empty")
        conds["theorem_declaration"] = False
        return conds, reasons

    for label, pat in _FORBIDDEN_LEAN_TOKENS:
        if re.search(pat, code):
            conds["forbidden_constructs"] = False
            reasons.append(f"Lean source contains forbidden construct {label}")

    if not re.search(r"\b(?:theorem|lemma)\s+[A-Za-z_][A-Za-z0-9_']*", code):
        conds["theorem_declaration"] = False
        reasons.append("Lean source has no named theorem/lemma statement")

    inf = informal.lower()
    lean = (
        code.lower()
        .replace("≥", ">=")
        .replace("≤", "<=")
        .replace("≠", "!=")
        .replace("→", "->")
    )
    if any(q in inf for q in ("for all", "every", "all ")) and not any(q in lean for q in _UNIVERSAL_QUANTIFIERS):
        conds["quantifier_polarity"] = False
        reasons.append("informal claim is universal but Lean has no forall/∀")
    if any(q in inf for q in ("there exists", "some ", "exists ")) and not any(q in lean for q in _EXISTENTIAL_QUANTIFIERS):
        conds["quantifier_polarity"] = False
        reasons.append("informal claim is existential but Lean has no exists/∃")
    for op in ("<=", ">=", "=", "<", ">"):
        if op in informal and op not in lean:
            conds["domain_type_fidelity"] = False
            reasons.append(f"operator {op!r} appears informal but not in Lean")
    if ("real" in inf or "ℝ" in informal) and not any(tok in code for tok in ("Real", "ℝ", "Rat", "ℚ", "Float")):
        conds["domain_type_fidelity"] = False
        reasons.append("informal claim specifies real numbers but Lean omits Real/ℝ domain")
    if re.search(r"\bFalse\s*(?:→|->)", code) or re.search(r":\s*True\s*:=", code):
        conds["non_vacuous_hypothesis"] = False
        reasons.append("Lean statement is vacuously true (False -> ... or : True)")
    if re.search(r":\s*0\s*=\s*0\b", code) and "0 = 0" not in informal:
        conds["non_vacuous_hypothesis"] = False
        reasons.append("Lean statement collapses to trivial 0 = 0")
    return conds, reasons


def audit_formalization(
    informal: str,
    lean_source: str,
    *,
    counterexample_probe: Callable[[str], str | None] | None = None,
) -> FormalizationVerdict:
    """Pistis 5-condition formalization-faithfulness audit + optional counterexample hook."""
    code = _strip_lean_comments(lean_source)
    conds, reasons = _check_pistis_five_conditions(informal, code)
    ce_checked = False
    if counterexample_probe is not None and code.strip():
        ce_checked = True
        witness = counterexample_probe(code)
        if witness:
            conds["non_vacuous_hypothesis"] = False
            reasons.append(f"counterexample refutation found: {witness}")
    return FormalizationVerdict(
        pass_audit=len(reasons) == 0,
        reasons=reasons,
        conditions=conds,
        counterexample_checked=ce_checked,
    )
