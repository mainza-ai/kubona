"""Phase Q3: Sandboxed Generator-Program Evolution, OpenEvolve QEC Search & Ablation Baselines.

Implements:
1. ``run_generator_program_sandboxed`` — AST-screened, subprocess-isolated Python
   execution returning validated binary ``(Hx, Hz)`` and ``generator_program_hash``.
2. ``OpenEvolveQecSearch`` — multi-island evolutionary search over BB/weight-5 BB/
   generator-program spaces with 5D MAP-Elites niches ``(n_bucket, k, d_bucket,
   check_weight, ler_bucket)``, M1 SQLite durable CAS checkpointing, rich frontier +
   failure-signature prompts, Proxima-2026 DEM-proximity screening, and wired
   ``verifier_in_loop_refine``.
3. Three explicit ablation baselines required before claiming search superiority:
   - ``enumerate_bb_space``
   - ``random_bb_search``
   - ``oneshot_proposer_baseline``
"""

from __future__ import annotations

import ast
import hashlib
import itertools
import json
import math
import random
import subprocess
import sys
from dataclasses import asdict, dataclass, field
from pathlib import Path
from typing import Any, Callable, Sequence, Tuple

import numpy as np

from kubona.qec.catalog import CatalogEntry, build_builtin_catalog, lookup_catalog
from kubona.qec.circuits import build_bb_depth8_circuit, build_css_memory_circuit, compute_dem_proximity, si1000_noise
from kubona.qec.codes import build_bb_code
from kubona.qec.distance import estimate_distance_bposd, prove_distance_milp
from kubona.qec.gf2 import css_parameters, css_validate, is_decomposable_css
from kubona.qec.search import Island, IslandSearchPool, QecCandidate, evaluate_bb_candidate_fast, mutate_bb_terms, verifier_in_loop_refine

_FORBIDDEN_IMPORTS = frozenset({
    "os", "sys", "subprocess", "socket", "urllib", "http", "shutil", "pathlib",
    "ctypes", "importlib", "builtins", "multiprocessing", "threading", "signal",
    "pickle", "marshal", "tempfile", "glob", "pty", "fcntl", "resource",
})

_FORBIDDEN_CALLS = frozenset({
    "open", "eval", "exec", "compile", "__import__", "getattr", "setattr",
    "delattr", "globals", "locals", "vars", "breakpoint", "input",
})


def validate_generator_ast(source_code: str) -> None:
    """Fail-closed static AST check for candidate QEC generator programs."""
    try:
        tree = ast.parse(source_code)
    except SyntaxError as exc:
        raise ValueError(f"generator program syntax error: {exc}") from exc

    has_generate = False
    for node in ast.walk(tree):
        if isinstance(node, ast.FunctionDef) and node.name == "generate":
            has_generate = True
        elif isinstance(node, ast.Import):
            for alias in node.names:
                root = alias.name.split(".")[0]
                if root in _FORBIDDEN_IMPORTS:
                    raise ValueError(f"forbidden import in generator program: {alias.name!r}")
        elif isinstance(node, ast.ImportFrom):
            mod = (node.module or "").split(".")[0]
            if mod in _FORBIDDEN_IMPORTS:
                raise ValueError(f"forbidden import-from in generator program: {node.module!r}")
        elif isinstance(node, ast.Call):
            if isinstance(node.func, ast.Name) and node.func.id in _FORBIDDEN_CALLS:
                raise ValueError(f"forbidden builtin call in generator program: {node.func.id!r}")
        elif isinstance(node, ast.Attribute) and node.attr.startswith("__") and node.attr.endswith("__"):
            raise ValueError(f"forbidden dunder attribute access: {node.attr!r}")

    if not has_generate:
        raise ValueError("generator program must define def generate() -> (Hx, Hz)")


def run_generator_program_sandboxed(
    source_code: str,
    *,
    timeout_s: float = 5.0,
    max_n: int = 512,
    memory_limit_mb: int = 512,
) -> tuple[np.ndarray, np.ndarray, str]:
    """Execute a candidate Python generator program in an isolated child process.

    The source must define ``generate()`` returning ``(hx, hz)``. Returns
    ``(Hx, Hz, generator_program_hash)`` after strict parent-side CSS validation.
    """
    validate_generator_ast(source_code)
    prog_hash = hashlib.sha256(source_code.encode("utf-8")).hexdigest()

    repo_platform_dir = str(Path(__file__).resolve().parents[2])
    runner = (
        "import json, sys\n"
        f"sys.path.insert(0, {repo_platform_dir!r})\n"
        "try:\n"
        "    import resource\n"
        f"    lim = {int(memory_limit_mb) * 1024 * 1024}\n"
        "    try:\n"
        "        resource.setrlimit(resource.RLIMIT_CPU, (max(1, int(round(float(sys.argv[2])))), max(2, int(round(float(sys.argv[2]))) + 1)))\n"
        "    except Exception:\n"
        "        pass\n"
        "except Exception:\n"
        "    pass\n"
        "import numpy as np\n"
        "ns = {'np': np}\n"
        "exec(sys.argv[1], ns, ns)\n"
        "hx, hz = ns['generate']()\n"
        "hx_a = (np.asarray(hx, dtype=np.uint8) & 1)\n"
        "hz_a = (np.asarray(hz, dtype=np.uint8) & 1)\n"
        "print(json.dumps({'hx': hx_a.tolist(), 'hz': hz_a.tolist()}))\n"
    )

    try:
        proc = subprocess.run(
            [sys.executable, "-I", "-c", runner, source_code, str(float(timeout_s))],
            capture_output=True,
            text=True,
            timeout=max(0.5, float(timeout_s)),
            check=False,
        )
    except subprocess.TimeoutExpired as exc:
        raise TimeoutError(f"generator program timed out after {timeout_s}s") from exc

    if proc.returncode != 0:
        err_tail = (proc.stderr or proc.stdout or "").strip()[-400:]
        raise RuntimeError(f"generator program exited with {proc.returncode}: {err_tail}")

    raw_out = (proc.stdout or "").strip().splitlines()
    if not raw_out:
        raise RuntimeError("generator program produced empty stdout")
    payload = json.loads(raw_out[-1])
    hx = np.asarray(payload["hx"], dtype=np.uint8) & 1
    hz = np.asarray(payload["hz"], dtype=np.uint8) & 1
    if hx.ndim != 2 or hz.ndim != 2 or hx.shape[1] > max_n:
        raise ValueError(f"invalid matrix dimensions hx={hx.shape}, hz={hz.shape} (max_n={max_n})")
    Hx, Hz = css_validate(hx, hz)
    return Hx, Hz, prog_hash


@dataclass
class EvolvedQecProgram:
    program_hash: str
    family: str
    source_code: str = ""
    ell: int = 0
    m: int = 0
    a_terms: tuple[tuple[int, int], ...] = ()
    b_terms: tuple[tuple[int, int], ...] = ()
    n: int = 0
    k: int = 0
    d: int | None = None
    d_kind: str = "upper_bound"
    check_weight: int = 0
    dem_proximity: float | None = None
    ler: float | None = None
    fom: float = 0.0
    novel: bool = False
    valid: bool = False
    failure_reason: str = ""
    generation: int = 0
    island_id: int = 0

    def niche(self) -> tuple[int, int, int, int, int]:
        """5D MAP-Elites niche: (n_bucket, k, d_bucket, check_weight, ler_bucket)."""
        n_b = self.n // 24
        d_b = (self.d or 0) // 2
        if self.ler is not None and self.ler > 0:
            ler_b = int(max(0, min(10, round(-math.log10(max(self.ler, 1e-10))))))
        elif self.dem_proximity is not None and self.dem_proximity > 0:
            ler_b = int(max(0, min(10, round(self.dem_proximity * 5))))
        else:
            ler_b = 0
        return (n_b, self.k, d_b, self.check_weight, ler_b)


class OpenEvolveQecSearch:
    """Thin OpenEvolve-compatible multi-island QEC evolutionary search engine.

    Supports both polynomial-tuple proposals (BB / weight-5 BB) and arbitrary
    sandboxed Python generator programs, backed by 5D MAP-Elites, Proxima-2026
    DEM-proximity screening, verifier-in-the-loop refinement, and durable
    SQLite CAS checkpoints.
    """

    def __init__(
        self,
        ell: int,
        m: int,
        *,
        num_islands: int = 4,
        weight_a: int = 3,
        weight_b: int = 2,
        catalog: Sequence[CatalogEntry] | None = None,
        seed: int = 7,
    ):
        self.ell = int(ell)
        self.m = int(m)
        self.weight_a = int(weight_a)
        self.weight_b = int(weight_b)
        self.rng = random.Random(seed)
        self.catalog = list(catalog) if catalog is not None else build_builtin_catalog()
        self.num_islands = max(1, int(num_islands))
        self.archive: dict[tuple[int, int, int, int, int], EvolvedQecProgram] = {}
        self.island_bests: list[list[EvolvedQecProgram]] = [[] for _ in range(self.num_islands)]
        self.recent_failures: list[str] = []
        self.evaluations = 0

    def build_mutation_prompt(self, island_id: int) -> str:
        """Rich prompt carrying Pareto top-K, island frontier, and last 6 failures."""
        top = self.top_k(5)
        lines = [
            f"Target space: bivariate bicycle / weight-{self.weight_a + self.weight_b} qLDPC on (ell={self.ell}, m={self.m}).",
            "Objective: maximize k*d^2/n and DEM-proximity while remaining indecomposable and novel to catalog.",
        ]
        if top:
            lines.append("Current MAP-Elites frontier:")
            for p in top:
                lines.append(
                    f"  - [[{p.n},{p.k},{p.d}]] ({p.d_kind}) w={p.check_weight} fom={p.fom:.3f} "
                    f"dem_prox={p.dem_proximity} A={list(p.a_terms)} B={list(p.b_terms)}"
                )
        if self.recent_failures:
            lines.append("Recent failures to avoid repeating:")
            for f in self.recent_failures[-6:]:
                lines.append(f"  - {f}")
        return "\n".join(lines)

    def _record_failure(self, reason: str) -> None:
        r = str(reason).strip()
        if r and (not self.recent_failures or self.recent_failures[-1] != r):
            self.recent_failures.append(r)
            if len(self.recent_failures) > 12:
                self.recent_failures = self.recent_failures[-12:]

    def evaluate_matrices(
        self,
        hx: np.ndarray,
        hz: np.ndarray,
        *,
        program_hash: str,
        family: str = "generator_program",
        source_code: str = "",
        ell: int = 0,
        m: int = 0,
        a_terms: tuple[tuple[int, int], ...] = (),
        b_terms: tuple[tuple[int, int], ...] = (),
        bposd_trials: int = 12,
        compute_proximity: bool = True,
        prove_exact_if_fom_ge: float | None = None,
        island_id: int = 0,
        generation: int = 0,
    ) -> EvolvedQecProgram:
        """Multi-fidelity Rung 0 -> 1 -> 2 -> 3 (BP-OSD + DEM-proximity) -> 4 (MILP)."""
        self.evaluations += 1
        rec = EvolvedQecProgram(
            program_hash=program_hash,
            family=family,
            source_code=source_code,
            ell=ell,
            m=m,
            a_terms=a_terms,
            b_terms=b_terms,
            island_id=island_id,
            generation=generation,
        )
        # Rung 0: CSS validity & k > 0
        try:
            Hx, Hz = css_validate(hx, hz)
            params = css_parameters(Hx, Hz)
        except Exception as exc:
            rec.failure_reason = f"rung0_invalid_css: {exc}"
            self._record_failure(rec.failure_reason)
            return rec
        rec.n = int(params["n"])
        rec.k = int(params["k"])
        rec.check_weight = int(max(int(Hx.sum(axis=1).max()), int(Hz.sum(axis=1).max())))
        if rec.k <= 0:
            rec.failure_reason = f"rung0_k_zero: n={rec.n}"
            self._record_failure(rec.failure_reason)
            return rec

        # Rung 1: Indecomposability
        decomp = is_decomposable_css(Hx, Hz)
        if decomp["decomposable"]:
            rec.failure_reason = f"rung1_decomposable: {decomp['component_qubit_sizes']}"
            self._record_failure(rec.failure_reason)
            return rec

        # Rung 2: Canonical novelty vs catalog
        cat = lookup_catalog(Hx, Hz, catalog=self.catalog)
        rec.novel = not bool(cat["known"])

        # Rung 3a: Fast BP-OSD distance upper bound
        dist = estimate_distance_bposd(Hx, Hz, num_trials=bposd_trials, seed=7 + self.evaluations)
        d_val = dist.get("value")
        if d_val is None or int(d_val) <= 1:
            rec.failure_reason = f"rung3_trivial_distance: d={d_val}"
            self._record_failure(rec.failure_reason)
            return rec
        rec.d = int(d_val)
        rec.d_kind = "upper_bound"
        rec.fom = round((rec.k * (rec.d ** 2)) / rec.n, 6)

        # Rung 3b: Proxima-2026 fast DEM-proximity circuit screening (no shots needed)
        if compute_proximity and rec.n <= 200:
            try:
                nm = si1000_noise(0.003)
                if ell > 0 and m > 0 and a_terms and b_terms:
                    circ, _ = build_bb_depth8_circuit(ell, m, a_terms, b_terms, rounds=2, noise=nm)
                else:
                    circ, _ = build_css_memory_circuit(Hx, Hz, rounds=2, noise=nm)
                prox = compute_dem_proximity(circ)
                msp = prox.get("min_seed_proximity")
                rec.dem_proximity = float(msp) if msp is not None else 0.0
            except Exception:
                rec.dem_proximity = None

        # Rung 4: Optional exact full-group MILP distance proof
        if prove_exact_if_fom_ge is not None and rec.fom >= prove_exact_if_fom_ge:
            exact = prove_distance_milp(Hx, Hz, time_limit_s=10.0)
            if exact.get("value") is not None:
                rec.d = int(exact["value"])
                rec.d_kind = str(exact.get("kind") or "upper_bound")
                rec.fom = round((rec.k * (rec.d ** 2)) / rec.n, 6)

        rec.valid = True
        niche = rec.niche()
        inc = self.archive.get(niche)
        score_new = rec.fom + (0.2 * rec.dem_proximity if rec.dem_proximity else 0.0)
        score_inc = (inc.fom + (0.2 * inc.dem_proximity if inc.dem_proximity else 0.0)) if inc else -1.0
        if inc is None or score_new > score_inc:
            self.archive[niche] = rec
        isl_pop = self.island_bests[island_id % self.num_islands]
        isl_pop.append(rec)
        isl_pop.sort(key=lambda c: (c.fom, c.dem_proximity or 0.0), reverse=True)
        self.island_bests[island_id % self.num_islands] = isl_pop[:8]
        return rec

    def evaluate_generator_program(
        self,
        source_code: str,
        *,
        timeout_s: float = 5.0,
        island_id: int = 0,
        generation: int = 0,
        prove_exact_if_fom_ge: float | None = None,
    ) -> EvolvedQecProgram:
        try:
            hx, hz, prog_hash = run_generator_program_sandboxed(source_code, timeout_s=timeout_s)
        except Exception as exc:
            self.evaluations += 1
            reason = f"sandbox_rejected: {exc}"
            self._record_failure(reason)
            return EvolvedQecProgram(
                program_hash=hashlib.sha256(source_code.encode()).hexdigest(),
                family="generator_program",
                source_code=source_code,
                valid=False,
                failure_reason=reason,
                island_id=island_id,
                generation=generation,
            )
        return self.evaluate_matrices(
            hx,
            hz,
            program_hash=prog_hash,
            family="generator_program",
            source_code=source_code,
            island_id=island_id,
            generation=generation,
            prove_exact_if_fom_ge=prove_exact_if_fom_ge,
        )

    def step_with_proposer(
        self,
        generation: int,
        proposer_fn: Callable[[str, list[str]], tuple[tuple[tuple[int, int], ...], tuple[tuple[int, int], ...]]] | None = None,
        *,
        max_refine_retries: int = 2,
    ) -> list[EvolvedQecProgram]:
        """Run one evolutionary generation across all islands using verifier-in-the-loop refinement."""
        results: list[EvolvedQecProgram] = []
        for isl_id in range(self.num_islands):
            prompt = self.build_mutation_prompt(isl_id)

            def _wrapped_proposer(feedback: list[str]) -> tuple[tuple[tuple[int, int], ...], tuple[tuple[int, int], ...]]:
                if proposer_fn is not None:
                    return proposer_fn(prompt, feedback)
                pop = self.island_bests[isl_id]
                if pop and pop[0].a_terms and pop[0].b_terms:
                    a_t, b_t = mutate_bb_terms(self.ell, self.m, pop[0].a_terms, pop[0].b_terms, self.rng, term_count=self.weight_a)
                    return a_t[: self.weight_a], b_t[: self.weight_b]
                a_set: set[tuple[int, int]] = set()
                b_set: set[tuple[int, int]] = set()
                while len(a_set) < self.weight_a:
                    a_set.add((self.rng.randrange(self.ell), self.rng.randrange(self.m)))
                while len(b_set) < self.weight_b:
                    b_set.add((self.rng.randrange(self.ell), self.rng.randrange(self.m)))
                return tuple(sorted(a_set)), tuple(sorted(b_set))

            cand, _fb = verifier_in_loop_refine(
                _wrapped_proposer,
                self.ell,
                self.m,
                max_retries=max_refine_retries,
                seed=7 + self.evaluations + isl_id,
            )
            if cand.valid:
                hx, hz = build_bb_code(self.ell, self.m, cand.a_terms, cand.b_terms)
                phash = hashlib.sha256(f"bb:{self.ell}:{self.m}:{cand.a_terms}:{cand.b_terms}".encode()).hexdigest()
                rec = self.evaluate_matrices(
                    hx,
                    hz,
                    program_hash=phash,
                    family=f"weight{self.weight_a + self.weight_b}_bb",
                    ell=self.ell,
                    m=self.m,
                    a_terms=cand.a_terms,
                    b_terms=cand.b_terms,
                    island_id=isl_id,
                    generation=generation,
                )
            else:
                self.evaluations += 1
                self._record_failure(cand.failure_reason)
                rec = EvolvedQecProgram(
                    program_hash="",
                    family=f"weight{self.weight_a + self.weight_b}_bb",
                    ell=self.ell,
                    m=self.m,
                    a_terms=cand.a_terms,
                    b_terms=cand.b_terms,
                    valid=False,
                    failure_reason=cand.failure_reason,
                    island_id=isl_id,
                    generation=generation,
                )
            results.append(rec)
        return results

    def top_k(self, k: int = 5) -> list[EvolvedQecProgram]:
        return sorted(
            self.archive.values(),
            key=lambda p: (p.fom, p.dem_proximity or 0.0, p.k),
            reverse=True,
        )[:k]

    def save_checkpoint(
        self,
        db_path: str | Path,
        campaign_id: str,
        *,
        session_id: str = "",
        generation: int = 0,
        expected_version: int = 0,
    ) -> int:
        """Persist OpenEvolve archive & island state to SQLite qec_search_checkpoints (CAS)."""
        import sqlite3
        from datetime import datetime, timezone

        state = {
            "kind": "openevolve_qec_v1",
            "ell": self.ell,
            "m": self.m,
            "weight_a": self.weight_a,
            "weight_b": self.weight_b,
            "num_islands": self.num_islands,
            "evaluations": self.evaluations,
            "recent_failures": list(self.recent_failures),
            "archive": {":".join(map(str, k)): asdict(v) for k, v in self.archive.items()},
        }
        conn = sqlite3.connect(str(db_path))
        try:
            conn.execute(
                """CREATE TABLE IF NOT EXISTS qec_search_checkpoints (
                    campaign_id TEXT PRIMARY KEY,
                    session_id TEXT NOT NULL DEFAULT '',
                    version INTEGER NOT NULL DEFAULT 1,
                    generation INTEGER NOT NULL DEFAULT 0,
                    state_json TEXT NOT NULL,
                    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
                )"""
            )
            now = datetime.now(timezone.utc).isoformat()
            raw = json.dumps(state, sort_keys=True)
            if expected_version == 0:
                conn.execute(
                    "INSERT INTO qec_search_checkpoints (campaign_id, session_id, version, generation, state_json, updated_at) VALUES (?, ?, 1, ?, ?, ?)",
                    (campaign_id, session_id, int(generation), raw, now),
                )
                conn.commit()
                return 1
            nxt = int(expected_version) + 1
            cur = conn.execute(
                "UPDATE qec_search_checkpoints SET session_id = ?, version = ?, generation = ?, state_json = ?, updated_at = ? WHERE campaign_id = ? AND version = ?",
                (session_id, nxt, int(generation), raw, now, campaign_id, int(expected_version)),
            )
            conn.commit()
            if cur.rowcount == 0:
                raise RuntimeError(f"CAS conflict for campaign {campaign_id!r} (expected version {expected_version})")
            return nxt
        finally:
            conn.close()

    @classmethod
    def load_checkpoint(cls, db_path: str | Path, campaign_id: str, *, seed: int = 7) -> tuple["OpenEvolveQecSearch", int, int]:
        import sqlite3

        conn = sqlite3.connect(str(db_path))
        try:
            row = conn.execute(
                "SELECT version, generation, state_json FROM qec_search_checkpoints WHERE campaign_id = ?",
                (campaign_id,),
            ).fetchone()
            if row is None:
                raise FileNotFoundError(f"no OpenEvolve checkpoint for {campaign_id!r}")
            version, generation, state_json = int(row[0]), int(row[1]), str(row[2])
            data = json.loads(state_json)
            eng = cls(
                ell=int(data["ell"]),
                m=int(data["m"]),
                num_islands=int(data.get("num_islands", 4)),
                weight_a=int(data.get("weight_a", 3)),
                weight_b=int(data.get("weight_b", 2)),
                seed=seed,
            )
            eng.evaluations = int(data.get("evaluations", 0))
            eng.recent_failures = list(data.get("recent_failures", []))
            for k_str, v_dict in (data.get("archive") or {}).items():
                niche = tuple(int(x) for x in k_str.split(":"))
                v_dict["a_terms"] = tuple((int(a), int(b)) for a, b in v_dict.get("a_terms", []))
                v_dict["b_terms"] = tuple((int(a), int(b)) for a, b in v_dict.get("b_terms", []))
                eng.archive[niche] = EvolvedQecProgram(**v_dict)  # type: ignore[arg-type]
            return eng, version, generation
        finally:
            conn.close()


# ---------------------------------------------------------------------------
# Phase Q3: Three Required Ablation Baselines
# ---------------------------------------------------------------------------

def enumerate_bb_space(
    ell: int,
    m: int,
    *,
    weight_a: int = 3,
    weight_b: int = 2,
    max_evals: int = 30,
    bposd_trials: int = 8,
) -> dict[str, Any]:
    """Ablation baseline 1: systematic canonical enumeration of BB polynomials."""
    coords = [(i, j) for i in range(ell) for j in range(m)]
    a_combos = itertools.combinations(coords, weight_a)
    b_combos = list(itertools.islice(itertools.combinations(coords, weight_b), 8))
    best: QecCandidate | None = None
    evals = 0
    valid_count = 0
    for a_t in a_combos:
        for b_t in b_combos:
            if evals >= max_evals:
                break
            c = evaluate_bb_candidate_fast(ell, m, a_t, b_t, bposd_trials=bposd_trials, seed=7 + evals)
            evals += 1
            if c.valid:
                valid_count += 1
                if best is None or c.fom > best.fom:
                    best = c
        if evals >= max_evals:
            break
    return {"method": "enumerate_bb_space", "evaluations": evals, "valid": valid_count, "best": best}


def random_bb_search(
    ell: int,
    m: int,
    *,
    weight_a: int = 3,
    weight_b: int = 2,
    max_evals: int = 30,
    seed: int = 7,
    bposd_trials: int = 8,
) -> dict[str, Any]:
    """Ablation baseline 2: uniform random sampling over BB polynomial pairs."""
    rng = random.Random(seed)
    coords = [(i, j) for i in range(ell) for j in range(m)]
    best: QecCandidate | None = None
    valid_count = 0
    for i in range(max_evals):
        a_t = tuple(sorted(rng.sample(coords, weight_a)))
        b_t = tuple(sorted(rng.sample(coords, weight_b)))
        c = evaluate_bb_candidate_fast(ell, m, a_t, b_t, bposd_trials=bposd_trials, seed=seed + i)
        if c.valid:
            valid_count += 1
            if best is None or c.fom > best.fom:
                best = c
    return {"method": "random_bb_search", "evaluations": max_evals, "valid": valid_count, "best": best}


def oneshot_proposer_baseline(
    proposer_fn: Callable[[int], tuple[tuple[tuple[int, int], ...], tuple[tuple[int, int], ...]]],
    ell: int,
    m: int,
    *,
    max_evals: int = 10,
    seed: int = 7,
    bposd_trials: int = 8,
) -> dict[str, Any]:
    """Ablation baseline 3: one-shot proposals without evolutionary archive or refinement."""
    best: QecCandidate | None = None
    valid_count = 0
    for i in range(max_evals):
        a_t, b_t = proposer_fn(i)
        c = evaluate_bb_candidate_fast(ell, m, a_t, b_t, bposd_trials=bposd_trials, seed=seed + i)
        if c.valid:
            valid_count += 1
            if best is None or c.fom > best.fom:
                best = c
    return {"method": "oneshot_proposer_baseline", "evaluations": max_evals, "valid": valid_count, "best": best}
