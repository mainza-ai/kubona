"""Sandboxed Lean 4.36 Prover Service, Graph Premise Search & Deep Semantic Auditor (LN-01..LN-04).

Grounded in:
  - AXLE (arXiv:2602.07570): `verify_proof`, `sorry2lemma`, `merge_proofs`, and
    paranoid comparator bundle export.
  - Lean Graph Search: Mathlib / KubonaLibrary dependency-graph + Sparse
    Personalized PageRank (PPR) premise retrieval + tactic failure memory.
  - CircuitProver (arXiv:2607.27259): dual lemma + tactic-guidance accumulation.
  - Pistis (arXiv:2608.15432): 5-condition formalization faithfulness +
    independent semantic critic + Plausible counterexample probe.

Production default remains Lean 4.34.1 (`platform/contracts/lean-toolchain`, Q-136);
the 4.36 prover service runs on the opt-in 4.36 rail (`kubona-lean:4.36.0`) with
`--network=none --read-only --cap-drop=ALL` when containerized, while `kubonad`
remains strictly Dockerless.
"""

from __future__ import annotations

import hashlib
import json
import os
import re
import shutil
import subprocess
import tempfile
import time
from collections import defaultdict
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Callable

from kubona.mission.math_service import (
    FormalizationVerdict,
    _strip_lean_comments,
    audit_formalization,
)

DEFAULT_PROVER_IMAGE = "kubona-lean:4.36.0"
DEFAULT_LIBRARY_INDEX = Path(__file__).resolve().parents[2] / "lean" / "KubonaLibrary" / "index.json"

_FORBIDDEN_PROOF_AXIOMS = ("sorryAx", "sorry", "admit", "native_decide", "unsafe", "implemented_by")


@dataclass
class PremiseNode:
    name: str
    module: str
    statement: str
    guidance: str = ""
    dependencies: tuple[str, ...] = ()


class PremiseGraphIndex:
    """Dependency-graph + Sparse Personalized PageRank (PPR) premise retriever."""

    def __init__(self, nodes: list[PremiseNode] | None = None) -> None:
        self.nodes: dict[str, PremiseNode] = {}
        self.adj: dict[str, set[str]] = defaultdict(set)
        self.tokens: dict[str, set[str]] = {}
        for n in nodes or []:
            self.add_node(n)

    @staticmethod
    def _tokenize(text: str) -> set[str]:
        return {tok for tok in re.findall(r"[a-zA-Z0-9_]+", (text or "").lower()) if len(tok) >= 2}

    def add_node(self, node: PremiseNode) -> None:
        self.nodes[node.name] = node
        self.tokens[node.name] = self._tokenize(f"{node.name} {node.module} {node.statement} {node.guidance}")
        for dep in node.dependencies:
            self.adj[node.name].add(dep)
            self.adj[dep].add(node.name)

    @classmethod
    def from_kubona_library(cls, index_path: str | Path | None = None) -> "PremiseGraphIndex":
        p = Path(index_path) if index_path else DEFAULT_LIBRARY_INDEX
        idx = cls()
        if not p.exists():
            return idx
        data = json.loads(p.read_text(encoding="utf-8"))
        lemmas = data.get("lemmas") or []
        names = [str(lemma.get("name") or "") for lemma in lemmas]
        for lemma in lemmas:
            name = str(lemma.get("name") or "").strip()
            if not name:
                continue
            stmt = str(lemma.get("statement") or "")
            guid = str(lemma.get("guidance") or "")
            explicit_deps = [str(d) for d in (lemma.get("dependencies") or [])]
            # Infer implicit edges from shared symbol mentions in statement/guidance
            inferred = [other for other in names if other and other != name and other.split(".")[-1] in (stmt + " " + guid)]
            idx.add_node(
                PremiseNode(
                    name=name,
                    module=str(lemma.get("module") or "KubonaLibrary.QecCore"),
                    statement=stmt,
                    guidance=guid,
                    dependencies=tuple(dict.fromkeys(explicit_deps + inferred)),
                )
            )
        return idx

    def retrieve(self, goal_text: str, *, top_k: int = 5, alpha: float = 0.25, iters: int = 12) -> list[dict[str, Any]]:
        """Rank premises by Sparse Personalized PageRank seeded from goal token overlap."""
        if not self.nodes:
            return []
        q_toks = self._tokenize(goal_text)
        seed_scores: dict[str, float] = {}
        for name, n_toks in self.tokens.items():
            overlap = len(q_toks.intersection(n_toks))
            if overlap > 0:
                seed_scores[name] = overlap / max(1.0, len(q_toks) ** 0.5)

        if not seed_scores:
            # Uniform small seed when goal has unseen identifiers
            seed_scores = {name: 1.0 / len(self.nodes) for name in self.nodes}
        else:
            tot = sum(seed_scores.values())
            seed_scores = {k: v / tot for k, v in seed_scores.items()}

        ppr = dict(seed_scores)
        for _ in range(iters):
            nxt: dict[str, float] = {k: alpha * seed_scores.get(k, 0.0) for k in self.nodes}
            for u, mass in ppr.items():
                nbrs = [v for v in self.adj.get(u, ()) if v in self.nodes]
                if not nbrs:
                    nxt[u] = nxt.get(u, 0.0) + (1.0 - alpha) * mass
                else:
                    share = (1.0 - alpha) * mass / len(nbrs)
                    for v in nbrs:
                        nxt[v] = nxt.get(v, 0.0) + share
            ppr = nxt

        ranked = sorted(ppr.items(), key=lambda kv: (-kv[1], kv[0]))[: max(1, int(top_k))]
        return [
            {
                "name": name,
                "module": self.nodes[name].module,
                "statement": self.nodes[name].statement,
                "guidance": self.nodes[name].guidance,
                "ppr_score": round(float(score), 5),
            }
            for name, score in ranked
        ]


class GuidanceMemory:
    """CircuitProver proof-guidance & failure memory to avoid repeating dead tactics."""

    def __init__(self) -> None:
        self.failures: list[dict[str, str]] = []
        self.successes: list[dict[str, str]] = []

    def record_failure(self, goal: str, tactic: str, error: str) -> None:
        self.failures.append({"goal": goal[:240], "tactic": tactic[:160], "error": error[:240]})

    def record_success(self, lemma_name: str, tactic: str) -> None:
        self.successes.append({"lemma": lemma_name, "tactic": tactic[:240]})

    def is_known_dead_end(self, goal: str, tactic: str) -> bool:
        g, t = goal[:240], tactic[:160]
        return any(f["goal"] == g and f["tactic"] == t for f in self.failures)


def sorry2lemma(source: str) -> dict[str, Any]:
    """AXLE-style ``sorry2lemma``: split ``sorry`` declarations into standalone sub-lemmas."""
    clean = _strip_lean_comments(source)
    decl_pat = re.compile(
        r"(?m)^(?P<kind>theorem|lemma)\s+(?P<name>[A-Za-z_][A-Za-z0-9_']*)\s*(?P<sig>.*?):=\s*(?P<body>.*?)(?=(?:\n(?:theorem|lemma|def|end|namespace)\b)|\Z)",
        flags=re.S,
    )
    extracted: list[dict[str, str]] = []
    skeleton_parts: list[str] = []
    last = 0
    for m in decl_pat.finditer(clean):
        body = m.group("body")
        if re.search(r"\bsorry\b", body):
            name = m.group("name")
            sub_name = f"{name}_subgoal_{len(extracted) + 1}"
            sig = m.group("sig").strip()
            extracted.append({
                "parent": name,
                "lemma_name": sub_name,
                "signature": sig,
                "stub": f"lemma {sub_name} {sig} := by\n  sorry",
            })
            skeleton_parts.append(clean[last : m.start()])
            skeleton_parts.append(f"{m.group('kind')} {name} {sig} :=\n  {sub_name}")
            last = m.end()
    skeleton_parts.append(clean[last:])
    return {
        "extracted_count": len(extracted),
        "lemmas": extracted,
        "skeleton": "".join(skeleton_parts).strip(),
    }


def merge_proofs(skeleton: str, lemma_proofs: dict[str, str]) -> str:
    """AXLE-style ``merge``: prepend verified sub-lemma proofs above the skeleton."""
    blocks = [src.strip() for src in lemma_proofs.values() if src and src.strip()]
    blocks.append(skeleton.strip())
    return "\n\n".join(blocks).strip() + "\n"


def export_comparator_bundle(
    theorem_name: str,
    source: str,
    *,
    toolchain: str = "leanprover/lean4:v4.36.0",
) -> dict[str, Any]:
    """Build a paranoid comparator export envelope with zero-sorry axiom check."""
    clean = _strip_lean_comments(source)
    forbidden_found = [tok for tok in _FORBIDDEN_PROOF_AXIOMS if re.search(rf"\b{tok}\b", clean)]
    digest = hashlib.sha256(source.encode("utf-8")).hexdigest()
    return {
        "schema_version": 1,
        "theorem_name": theorem_name,
        "lean_toolchain": toolchain,
        "source_sha256": digest,
        "zero_sorry": len(forbidden_found) == 0,
        "forbidden_axioms_found": forbidden_found,
        "comparator_ready": len(forbidden_found) == 0 and bool(re.search(rf"\b(?:theorem|lemma)\s+{re.escape(theorem_name)}\b", clean)),
    }


def audit_formalization_deep(
    informal: str,
    lean_source: str,
    *,
    semantic_critic: Callable[[str, str], tuple[bool, str]] | None = None,
    plausible_probe: Callable[[str], str | None] | None = None,
) -> dict[str, Any]:
    """Deep formalization faithfulness audit (LN-03):
      1. Pistis 5-condition structural/polarity/vacuity gate.
      2. Independent semantic critic (separate from the formalizer!).
      3. Plausible / QuickCheck counterexample refutation probe.
    """
    base: FormalizationVerdict = audit_formalization(
        informal,
        lean_source,
        counterexample_probe=plausible_probe,
    )
    reasons = list(base.reasons)
    conds = dict(base.conditions)
    semantic_checked = False
    if semantic_critic is not None and lean_source.strip():
        semantic_checked = True
        ok_sem, sem_reason = semantic_critic(informal, lean_source)
        conds["independent_semantic_critic"] = bool(ok_sem)
        if not ok_sem:
            reasons.append(f"semantic critic flagged faithfulness gap: {sem_reason}")

    return {
        "pass_audit": len(reasons) == 0,
        "reasons": reasons,
        "conditions": conds,
        "counterexample_checked": base.counterexample_checked,
        "semantic_critic_checked": semantic_checked,
    }


class LeanProverService:
    """Sandboxed Lean 4.36 prover service supporting local CLI or network-none Docker."""

    def __init__(
        self,
        *,
        image: str | None = None,
        lean_bin: str | None = None,
        timeout: int = 90,
        use_docker: bool | None = None,
    ) -> None:
        self.image = (image or os.environ.get("KUBONA_LEAN436_IMAGE") or DEFAULT_PROVER_IMAGE).strip()
        self.lean_bin = (lean_bin or os.environ.get("KUBONA_LEAN_BIN") or "lean").strip()
        self.timeout = int(timeout)
        if use_docker is None:
            self.use_docker = shutil.which(self.lean_bin) is None and shutil.which("docker") is not None
        else:
            self.use_docker = bool(use_docker)

    def verify_proof(self, source: str, *, allow_sorry: bool = False) -> dict[str, Any]:
        """Verify Lean proof in sandboxed mode; refuses forbidden axioms unless allow_sorry=True."""
        t0 = time.monotonic()
        clean = _strip_lean_comments(source)
        forbidden = [
            tok for tok in _FORBIDDEN_PROOF_AXIOMS
            if (not allow_sorry or tok != "sorry") and re.search(rf"\b{tok}\b", clean)
        ]
        if forbidden:
            return {
                "ok": False,
                "kernel_verified": False,
                "forbidden_axioms": forbidden,
                "errors": f"forbidden proof constructs detected: {', '.join(forbidden)}",
                "seconds": round(time.monotonic() - t0, 3),
            }

        with tempfile.TemporaryDirectory(prefix="kubona-lean436-") as td:
            src_path = Path(td) / "Main.lean"
            src_path.write_text(source, encoding="utf-8")
            if self.use_docker:
                cmd = [
                    "docker", "run", "--rm", "--network=none", "--read-only",
                    "--cap-drop=ALL", "--security-opt=no-new-privileges",
                    "--pids-limit=128", "--memory=2g",
                    "-v", f"{td}:/work:ro",
                    self.image, "lean", "/work/Main.lean",
                ]
            else:
                if shutil.which(self.lean_bin) is None:
                    return {
                        "ok": False,
                        "kernel_verified": False,
                        "unavailable": True,
                        "errors": f"Lean binary {self.lean_bin!r} unavailable on host and Docker disabled",
                        "seconds": round(time.monotonic() - t0, 3),
                    }
                cmd = [self.lean_bin, str(src_path)]

            proc = subprocess.run(cmd, capture_output=True, text=True, timeout=self.timeout)
            err = (proc.stderr or proc.stdout or "").strip()
            goals = re.findall(r"unsolved goals\n(.+)", err, flags=re.S)
            return {
                "ok": proc.returncode == 0,
                "kernel_verified": proc.returncode == 0,
                "sandboxed_docker": self.use_docker,
                "errors": err[-8000:],
                "goals": [goals[0].strip()] if goals else [],
                "seconds": round(time.monotonic() - t0, 3),
            }
