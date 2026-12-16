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
from kubona.crypto import hash_sha256_hex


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

PERMITTED_KERNEL_AXIOMS = frozenset({"propext", "Quot.sound", "Classical.choice"})

_FORBIDDEN_PROOF_AXIOMS = (
    "sorryAx",
    "sorry",
    "admit",
    "axiom",
    "constant",
    "native_decide",
    "unsafe",
    "implemented_by",
    "extern",
    "csimp",
    "macro",
    "elab",
    "syntax",
    "run_cmd",
)

_FORBIDDEN_DIRECTIVES_RE = (
    ("eval_directive", re.compile(r"#eval\b")),
    ("import_lean_meta", re.compile(r"(?m)^\s*import\s+Lean(?:\.|\b)")),
)

_THEOREM_DECL_RE = re.compile(
    r"(?m)^\s*(?:private\s+|protected\s+)?(?:theorem|lemma)\s+([A-Za-z_][A-Za-z0-9_'.]*)"
)

def _qualified_theorems(clean: str) -> list[str]:
    """Fully-qualified theorem/lemma names, honoring namespace/section blocks.

    Lean closes the innermost block with `end` (optionally named). A section
    `end` must not pop the enclosing namespace: the old single stack did
    exactly that and mis-qualified every theorem declared afterwards.
    """
    theorems: list[str] = []
    blocks: list[tuple[str, str]] = []  # (kind, name) in open order
    ns_open_re = re.compile(r"^\s*namespace\s+([A-Za-z_][A-Za-z0-9_'.]*)")
    sec_open_re = re.compile(r"^\s*section(?:\s+([A-Za-z_][A-Za-z0-9_'.]*))?\s*$")
    end_re = re.compile(r"^\s*end(?:\s+([A-Za-z_][A-Za-z0-9_'.]*))?\s*$")
    for line in clean.splitlines():
        if m_open := ns_open_re.match(line):
            blocks.append(("namespace", m_open.group(1)))
            continue
        if m_sec := sec_open_re.match(line):
            blocks.append(("section", m_sec.group(1) or ""))
            continue
        if m_end := end_re.match(line):
            if blocks:
                closing = m_end.group(1)
                _kind, name = blocks[-1]
                if not closing or closing == name:
                    blocks.pop()
            continue
        for thm_name in _THEOREM_DECL_RE.findall(line):
            ns = [n for k, n in blocks if k == "namespace" and n]
            fq = ".".join([*ns, thm_name]) if ns else thm_name
            if fq not in theorems:
                theorems.append(fq)
    return theorems


_AXIOMS_LINE_RE = re.compile(
    r"^'([^']+)'\s+depends\s+on\s+axioms:\s*\[([^\]]*)\]\s*$"
)
_NO_AXIOMS_LINE_RE = re.compile(
    r"^'([^']+)'\s+does\s+not\s+depend\s+on\s+any\s+axioms\s*$"
)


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
        candidates: list[Path] = []
        if index_path:
            candidates.append(Path(index_path))
        env_idx = (os.environ.get("KUBONA_LEAN_LIBRARY_INDEX") or "").strip()
        if env_idx:
            candidates.append(Path(env_idx))
        candidates.extend([
            DEFAULT_LIBRARY_INDEX,
            Path("/app/lean/KubonaLibrary/index.json"),
            Path.cwd() / "lean" / "KubonaLibrary" / "index.json",
            Path.cwd().parent / "lean" / "KubonaLibrary" / "index.json",
        ])
        p = next((c for c in candidates if c.exists()), candidates[0])
        idx = cls()
        idx.source_path = p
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


def _explicit_binder_names(signature: str) -> list[str]:
    """Names bound by explicit ``(...)`` binders, in order.

    Implicit ``{...}`` and instance ``[...]`` binders are inferred at the call
    site, so they must not be passed positionally. Nested parentheses in types
    are skipped by depth, not by a naive regex.
    """
    names: list[str] = []
    depth = 0
    start = -1
    for i, ch in enumerate(signature):
        if ch == "(":
            if depth == 0:
                start = i + 1
            depth += 1
        elif ch == ")" and depth > 0:
            depth -= 1
            if depth == 0 and start >= 0:
                head = signature[start:i].split(":", 1)[0]
                for tok in head.split():
                    if re.fullmatch(r"[A-Za-z_][A-Za-z0-9_']*", tok):
                        names.append(tok)
                start = -1
    return names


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
            # B-08: forward the parent's explicit binders into the sub-lemma
            # call; dropping them produced an unprovable skeleton.
            call_args = " ".join(_explicit_binder_names(sig))
            call = f"{sub_name} {call_args}".strip()
            skeleton_parts.append(f"{m.group('kind')} {name} {sig} :=\n  {call}")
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
    digest = hash_sha256_hex(source.encode("utf-8"))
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
    # B-08: an unconfigured critic is REPORTED as skipped, not as a False
    # boolean that reads like a failed check.
    semantic_status = "skipped: no semantic critic configured"
    if semantic_critic is not None and lean_source.strip():
        semantic_checked = True
        semantic_status = "checked"
        ok_sem, sem_reason = semantic_critic(informal, lean_source)
        conds["independent_semantic_critic"] = bool(ok_sem)
        if not ok_sem:
            reasons.append(f"semantic critic flagged faithfulness gap: {sem_reason}")

    return {
        "pass_audit": len(reasons) == 0,
        "reasons": reasons,
        "conditions": conds,
        "counterexample_checked": base.counterexample_checked,
        "counterexample_probe_status": "checked" if plausible_probe is not None else "skipped: no counterexample probe configured",
        "semantic_critic_checked": semantic_checked,
        "semantic_critic_status": semantic_status,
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

    def _docker_image_present(self) -> bool:
        try:
            proc = subprocess.run(
                ["docker", "image", "inspect", self.image],
                capture_output=True, text=True, timeout=15,
            )
            return proc.returncode == 0
        except Exception:
            return False

    def verify_proof(self, source: str, *, allow_sorry: bool = False) -> dict[str, Any]:
        """Verify Lean proof in sandboxed mode with kernel-level axiom inspection
        (RT-11, RT-12, NEW-P0-1, NEW-P0-2).

        Refuses forbidden constructs (including custom `axiom`, `constant`,
        `sorry`, `admit`, `native_decide`, `unsafe`, metaprogramming), requires
        at least one declared theorem/lemma, compiles in an isolated read-only
        `--network=none` container with `--entrypoint lean`, and verifies via
        kernel `#print axioms` that EVERY declared theorem depends only on
        `{propext, Quot.sound, Classical.choice}`.
        """
        t0 = time.monotonic()
        clean = _strip_lean_comments(source)
        forbidden = [
            tok for tok in _FORBIDDEN_PROOF_AXIOMS
            if (not allow_sorry or tok != "sorry") and re.search(rf"\b{tok}\b", clean)
        ]
        for label, pat in _FORBIDDEN_DIRECTIVES_RE:
            if pat.search(clean):
                forbidden.append(label)
        if forbidden:
            return {
                "ok": False,
                "kernel_verified": False,
                "forbidden_axioms": forbidden,
                "errors": f"forbidden proof constructs detected: {', '.join(forbidden)}",
                "seconds": round(time.monotonic() - t0, 3),
            }

        theorems = _qualified_theorems(clean)
        if not theorems and not allow_sorry:
            return {
                "ok": False,
                "kernel_verified": False,
                "verified_theorems": [],
                "axioms_by_theorem": {},
                "errors": "no theorem or lemma declaration found in submitted Lean source",
                "seconds": round(time.monotonic() - t0, 3),
            }

        # Server-owned axiom audit appendix evaluated by the Lean kernel after
        # the submitted file compiles. Because `#print axioms` is run by the
        # kernel over every declared theorem, custom axioms / trustCompiler /
        # sorryAx cannot slip past exit code 0 (RT-12).
        audit_lines = ["", "-- KUBONA_SERVER_AXIOM_AUDIT"]
        for thm in theorems:
            # `_root_.` defeats namespace-relative resolution: a bare name is
            # looked up relative to the enclosing namespace and fails.
            audit_lines.append(f"#print axioms _root_.{thm}")
        combined_source = source.rstrip() + "\n" + "\n".join(audit_lines) + "\n"

        cid = f"kubona-lean-{hash_sha256_hex(f'{time.time_ns()}:{len(source)}'.encode())[:12]}"
        with tempfile.TemporaryDirectory(prefix="kubona-lean436-") as td:
            src_path = Path(td) / "Main.lean"
            src_path.write_text(combined_source, encoding="utf-8")
            if self.use_docker:
                if shutil.which("docker") is None or not self._docker_image_present():
                    return {
                        "ok": False,
                        "kernel_verified": False,
                        "unavailable": True,
                        "sandboxed_docker": True,
                        "errors": f"pinned Lean sandbox image {self.image!r} is unavailable locally (fail-closed, no pull)",
                        "seconds": round(time.monotonic() - t0, 3),
                    }
                cmd = [
                    "docker", "run", "--rm",
                    "--name", cid,
                    "--entrypoint", "lean",
                    "--network=none", "--read-only",
                    "--cap-drop=ALL", "--security-opt=no-new-privileges",
                    "--pids-limit=128", "--memory=2g", "--memory-swap=2g", "--cpus=2.0",
                    "--tmpfs", "/tmp:rw,noexec,nosuid,size=256m",
                    "-e", "HOME=/tmp",
                    "-v", f"{td}:/work:ro",
                    self.image, "/work/Main.lean",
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

            try:
                proc = subprocess.run(cmd, capture_output=True, text=True, timeout=self.timeout)
            except subprocess.TimeoutExpired:
                if self.use_docker:
                    subprocess.run(["docker", "rm", "-f", cid], capture_output=True, timeout=10)
                return {
                    "ok": False,
                    "kernel_verified": False,
                    "sandboxed_docker": self.use_docker,
                    "timed_out": True,
                    "errors": f"Lean kernel timed out after {self.timeout}s",
                    "seconds": round(time.monotonic() - t0, 3),
                }

            stdout = (proc.stdout or "").strip()
            stderr = (proc.stderr or "").strip()
            err = (stderr or stdout).strip()
            goals = re.findall(r"unsolved goals\n(.+)", err, flags=re.S)

            if proc.returncode != 0:
                return {
                    "ok": False,
                    "kernel_verified": False,
                    "sandboxed_docker": self.use_docker,
                    "verified_theorems": [],
                    "axioms_by_theorem": {},
                    "errors": err[-8000:],
                    "goals": [goals[0].strip()] if goals else [],
                    "seconds": round(time.monotonic() - t0, 3),
                }

            # Parse `#print axioms` lines emitted on stdout/stderr by the kernel.
            axioms_by_theorem: dict[str, list[str]] = {}
            unpermitted: list[str] = []
            for raw_line in (stdout + "\n" + stderr).splitlines():
                line = raw_line.strip()
                m = _AXIOMS_LINE_RE.match(line)
                if m:
                    tname = m.group(1).strip()
                    ax_list = [a.strip() for a in m.group(2).split(",") if a.strip()]
                    axioms_by_theorem[tname] = ax_list
                    for ax in ax_list:
                        if ax not in PERMITTED_KERNEL_AXIOMS and ax not in unpermitted:
                            unpermitted.append(ax)
                    continue
                m0 = _NO_AXIOMS_LINE_RE.match(line)
                if m0:
                    axioms_by_theorem[m0.group(1).strip()] = []

            if not allow_sorry:
                if len(axioms_by_theorem) < len(theorems):
                    return {
                        "ok": False,
                        "kernel_verified": False,
                        "sandboxed_docker": self.use_docker,
                        "verified_theorems": list(axioms_by_theorem.keys()),
                        "axioms_by_theorem": axioms_by_theorem,
                        "unpermitted_axioms": unpermitted,
                        "errors": (
                            f"kernel axiom audit incomplete: expected {len(theorems)} theorem(s) "
                            f"{theorems}, observed {list(axioms_by_theorem.keys())}"
                        ),
                        "seconds": round(time.monotonic() - t0, 3),
                    }
                if unpermitted:
                    return {
                        "ok": False,
                        "kernel_verified": False,
                        "sandboxed_docker": self.use_docker,
                        "verified_theorems": [],
                        "axioms_by_theorem": axioms_by_theorem,
                        "unpermitted_axioms": unpermitted,
                        "errors": f"unpermitted kernel axioms detected: {', '.join(unpermitted)}",
                        "seconds": round(time.monotonic() - t0, 3),
                    }

            return {
                "ok": True,
                "kernel_verified": not allow_sorry and not unpermitted and bool(axioms_by_theorem),
                "sandboxed_docker": self.use_docker,
                "verified_theorems": list(axioms_by_theorem.keys()),
                "axioms_by_theorem": axioms_by_theorem,
                "unpermitted_axioms": unpermitted,
                "errors": stderr[-8000:],
                "goals": [goals[0].strip()] if goals else [],
                "seconds": round(time.monotonic() - t0, 3),
            }
