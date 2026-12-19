"""Versioned chemistry worker interface + bounded local subprocess implementation (C2.11).

The interface defines a small JSON job protocol for offloading determinant
diagonalization/chemistry compute to a worker process/container without making
the core bridge depend on one:

  request  {"schema":"kubona.chemistry.worker/v1","operation":"diagonalize_active_space",
            "h1e":[[...]], "eri":[[[[...]]]], "e_core":float,
            "ncas":int,"n_elec":int,"spin":int,"job_id":"..."}
  response {"ok":bool,"schema":"...","energy_hartree":float,"dim":int,
            "wall_seconds":float,"error_code":str,"error":str}

`LocalChemistryWorker` executes the same protocol in a subprocess with wall
timeout, input byte cap, and dimension caps; timeouts/oversize/worker failure
fail closed with stable error codes. A remote worker adapter is intentionally
absent in C2; callers that need one must implement this interface behind the
same fail-closed contract. Core chemistry paths never import this module
unless a caller opts into worker offload.
"""

from __future__ import annotations

import json
import math
import os
import shlex
import subprocess
import sys
import time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from typing import Any
from typing import Protocol

WORKER_SCHEMA = "kubona.chemistry.worker/v1"
MAX_WORKER_REQUEST_BYTES = 2 * 1024 * 1024
MAX_WORKER_NCAS = 4
MAX_WORKER_DIM = 64
MAX_WORKER_BATCH_REQUESTS = 16
MAX_WORKER_BATCH_BYTES = 8 * 1024 * 1024
MAX_PARALLEL_WORKERS = 8
WORKER_ERROR_CODES = frozenset({"invalid_request", "resource_constraint", "timeout", "worker_unavailable", "worker_failed"})


class ChemistryWorkerInterface(Protocol):
    def submit_diagonalization(self, request: dict[str, Any], *, timeout_s: float = 30.0) -> dict[str, Any]: ...


def _validate_request(req: Any) -> dict[str, Any]:
    if not isinstance(req, dict):
        raise ValueError("worker request must be a JSON object")
    if req.get("schema") != WORKER_SCHEMA:
        raise ValueError(f"worker schema must be {WORKER_SCHEMA}")
    if req.get("operation") != "diagonalize_active_space":
        raise ValueError("worker operation must be diagonalize_active_space")
    ncas = req.get("ncas")
    n_elec = req.get("n_elec")
    spin = req.get("spin", 0)
    if isinstance(ncas, bool) or not isinstance(ncas, int) or ncas < 1 or ncas > MAX_WORKER_NCAS:
        raise ValueError(f"worker ncas must be an integer in [1,{MAX_WORKER_NCAS}]")
    if isinstance(n_elec, bool) or not isinstance(n_elec, int) or n_elec < 1 or n_elec > 2 * ncas:
        raise ValueError("worker n_elec out of range")
    if isinstance(spin, bool) or not isinstance(spin, int) or spin < 0 or spin > n_elec or (n_elec - spin) % 2 != 0:
        raise ValueError("worker spin incompatible with n_elec")
    e_core = float(req.get("e_core", 0.0))
    if not math.isfinite(e_core):
        raise ValueError("worker e_core must be finite")
    h1e = req.get("h1e")
    eri = req.get("eri")
    if not isinstance(h1e, list) or len(h1e) != ncas or any(not isinstance(r, list) or len(r) != ncas for r in h1e):
        raise ValueError("worker h1e must be ncas x ncas")
    if (not isinstance(eri, list) or len(eri) != ncas
            or any(not isinstance(a, list) or len(a) != ncas for a in eri)
            or any(not isinstance(b, list) or len(b) != ncas for a in eri for b in a)
            or any(not isinstance(c, list) or len(c) != ncas for a in eri for b in a for c in b)):
        raise ValueError("worker eri must be ncas^4 tensor")

    def _all_finite(obj: Any) -> bool:
        if isinstance(obj, list):
            return all(_all_finite(v) for v in obj)
        if isinstance(obj, bool):
            return False
        try:
            return math.isfinite(float(obj))
        except (TypeError, ValueError):
            return False

    if not _all_finite(h1e) or not _all_finite(eri):
        raise ValueError("worker integrals must contain only finite numbers")
    return {"schema": WORKER_SCHEMA, "operation": "diagonalize_active_space",
            "job_id": str(req.get("job_id") or "")[:128], "ncas": ncas,
            "n_elec": n_elec, "spin": spin, "e_core": e_core, "h1e": h1e, "eri": eri}


def _solve_request(req: dict[str, Any]) -> dict[str, Any]:
    """Worker-side computation (also imported into the subprocess entrypoint)."""
    import itertools
    import numpy as np
    from kubona.mitigation.sqd import slater_condon_matrix

    t0 = time.perf_counter()
    ncas = int(req["ncas"])
    n_elec = int(req["n_elec"])
    spin = int(req["spin"])
    n_alpha = (n_elec + spin) // 2
    n_beta = (n_elec - spin) // 2
    dim = math.comb(ncas, n_alpha) * math.comb(ncas, n_beta)
    if dim < 1 or dim > MAX_WORKER_DIM:
        return {"ok": False, "schema": WORKER_SCHEMA, "error_code": "resource_constraint",
                "error": f"active determinant dimension {dim} exceeds worker cap {MAX_WORKER_DIM}",
                "energy_hartree": None, "dim": dim}
    h1e = np.asarray(req["h1e"], dtype=float)
    eri = np.asarray(req["eri"], dtype=float)
    if h1e.shape != (ncas, ncas) or eri.shape != (ncas, ncas, ncas, ncas):
        return {"ok": False, "schema": WORKER_SCHEMA, "error_code": "invalid_request",
                "error": "integral shapes do not match ncas", "energy_hartree": None, "dim": dim}
    if not (np.all(np.isfinite(h1e)) and np.all(np.isfinite(eri))):
        return {"ok": False, "schema": WORKER_SCHEMA, "error_code": "invalid_request",
                "error": "integrals contain non-finite values", "energy_hartree": None, "dim": dim}
    dets: list[tuple[int, int]] = []
    alpha_masks = []
    for comb in itertools.combinations(range(ncas), n_alpha):
        mask = 0
        for i in comb:
            mask |= 1 << i
        alpha_masks.append(mask)
    beta_masks = []
    for comb in itertools.combinations(range(ncas), n_beta):
        mask = 0
        for j in comb:
            mask |= 1 << (ncas + j)
        beta_masks.append(mask)
    for a in alpha_masks:
        for b in beta_masks:
            # slater_condon_matrix expects (alpha_mask, beta_mask) with beta in low bit positions.
            dets.append((a, b >> ncas))
    hmat = slater_condon_matrix(dets, h1e, eri, float(req["e_core"]), ncas)
    evals = np.linalg.eigvalsh(hmat)
    energy = float(evals[0])
    return {
        "ok": True, "schema": WORKER_SCHEMA, "job_id": req.get("job_id", ""),
        "energy_hartree": energy, "dim": int(dim), "eigenvalues_lowest": [float(x) for x in evals[:min(4, len(evals))]],
        "wall_seconds": float(time.perf_counter() - t0),
    }


class LocalChemistryWorker:
    """Bounded subprocess chemistry worker implementing the versioned protocol."""

    def __init__(self, *, python_executable: str | None = None, platform_root: str | Path | None = None):
        self.python_executable = python_executable or sys.executable
        self.platform_root = Path(platform_root) if platform_root else Path(__file__).resolve().parents[2]

    def submit_diagonalization(self, request: dict[str, Any], *, timeout_s: float = 30.0) -> dict[str, Any]:
        try:
            req = _validate_request(request)
        except Exception as exc:  # noqa: BLE001
            return {"ok": False, "schema": WORKER_SCHEMA, "error_code": "invalid_request",
                    "error": f"{type(exc).__name__}: {exc}", "energy_hartree": None, "dim": 0}
        if not (isinstance(timeout_s, (int, float)) and math.isfinite(float(timeout_s)) and 0.001 <= float(timeout_s) <= 600):
            return {"ok": False, "schema": WORKER_SCHEMA, "error_code": "invalid_request",
                    "error": "timeout_s must be finite in [0.001,600]", "energy_hartree": None, "dim": 0}
        try:
            raw = json.dumps(req, allow_nan=False).encode("utf-8")
        except Exception as exc:  # noqa: BLE001
            return {"ok": False, "schema": WORKER_SCHEMA, "error_code": "invalid_request",
                    "error": f"worker request is not canonical JSON: {exc}", "energy_hartree": None, "dim": 0}
        if len(raw) > MAX_WORKER_REQUEST_BYTES:
            return {"ok": False, "schema": WORKER_SCHEMA, "error_code": "resource_constraint",
                    "error": f"worker request is {len(raw)} bytes; cap is {MAX_WORKER_REQUEST_BYTES}",
                    "energy_hartree": None, "dim": 0}
        env = dict(os.environ)
        env["PYTHONPATH"] = str(self.platform_root) + (os.pathsep + env["PYTHONPATH"] if env.get("PYTHONPATH") else "")
        t0 = time.perf_counter()
        try:
            proc = subprocess.run(
                [self.python_executable, "-m", "kubona.chemistry.worker"],
                input=raw, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                timeout=float(timeout_s), env=env, cwd=str(self.platform_root), check=False,
            )
        except subprocess.TimeoutExpired:
            return {"ok": False, "schema": WORKER_SCHEMA, "error_code": "timeout",
                    "error": f"worker exceeded timeout {timeout_s}s and was killed",
                    "energy_hartree": None, "dim": 0}
        except Exception as exc:  # noqa: BLE001
            return {"ok": False, "schema": WORKER_SCHEMA, "error_code": "worker_unavailable",
                    "error": f"{type(exc).__name__}: {exc}", "energy_hartree": None, "dim": 0}
        if proc.returncode != 0:
            return {"ok": False, "schema": WORKER_SCHEMA, "error_code": "worker_failed",
                    "error": f"worker exited {proc.returncode}: {proc.stderr.decode('utf-8', 'replace')[:500]}",
                    "energy_hartree": None, "dim": 0}
        try:
            out = json.loads(proc.stdout.decode("utf-8"))
        except Exception as exc:  # noqa: BLE001
            return {"ok": False, "schema": WORKER_SCHEMA, "error_code": "worker_failed",
                    "error": f"worker output was not valid JSON: {exc}", "energy_hartree": None, "dim": 0}
        if isinstance(out, dict):
            out["roundtrip_wall_seconds"] = float(time.perf_counter() - t0)
        return out




def _worker_error(code: str, message: str, *, dim: int = 0) -> dict[str, Any]:
    if code not in WORKER_ERROR_CODES:
        code = "worker_failed"
    return {
        "ok": False, "schema": WORKER_SCHEMA, "error_code": code,
        "error": str(message), "energy_hartree": None, "dim": int(dim),
    }


def _invoke_external_command(
    cmd: list[str],
    req: dict[str, Any],
    *,
    timeout_s: float,
    env: dict[str, str] | None = None,
    cwd: str | None = None,
) -> dict[str, Any]:
    """Run one validated worker request through an arbitrary command adapter."""
    try:
        raw = json.dumps(req, allow_nan=False).encode("utf-8")
    except Exception as exc:  # noqa: BLE001
        return _worker_error("invalid_request", f"worker request is not canonical JSON: {exc}")
    if len(raw) > MAX_WORKER_REQUEST_BYTES:
        return _worker_error("resource_constraint",
                             f"worker request is {len(raw)} bytes; cap is {MAX_WORKER_REQUEST_BYTES}")
    try:
        proc = subprocess.run(
            cmd, input=raw, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
            timeout=float(timeout_s), env=env, cwd=cwd, check=False,
        )
    except subprocess.TimeoutExpired:
        return _worker_error("timeout", f"worker exceeded timeout {timeout_s}s and was killed")
    except Exception as exc:  # noqa: BLE001
        return _worker_error("worker_unavailable", f"{type(exc).__name__}: {exc}")
    if proc.returncode != 0:
        return _worker_error(
            "worker_failed",
            f"worker exited {proc.returncode}: {proc.stderr.decode('utf-8', 'replace')[:500]}",
        )
    if len(proc.stdout) > MAX_WORKER_REQUEST_BYTES:
        return _worker_error("resource_constraint",
                             f"worker response is {len(proc.stdout)} bytes; cap is {MAX_WORKER_REQUEST_BYTES}")
    try:
        out = json.loads(proc.stdout.decode("utf-8"))
    except Exception as exc:  # noqa: BLE001
        return _worker_error("worker_failed", f"worker output was not valid JSON: {exc}")
    if not isinstance(out, dict) or out.get("schema") != WORKER_SCHEMA:
        return _worker_error("worker_failed", "worker output has wrong/absent schema")
    if not isinstance(out.get("ok"), bool):
        return _worker_error("worker_failed", "worker output missing boolean ok")
    if out.get("ok") is True:
        try:
            energy = float(out.get("energy_hartree"))
            dim = int(out.get("dim"))
        except (TypeError, ValueError):
            return _worker_error("worker_failed", "worker success response has non-numeric energy/dim")
        if not math.isfinite(energy) or dim < 1 or dim > MAX_WORKER_DIM:
            return _worker_error("worker_failed", "worker success response has out-of-range energy/dim")
        out["energy_hartree"] = energy
        out["dim"] = dim
        return out
    code = str(out.get("error_code") or "worker_failed")
    if code not in WORKER_ERROR_CODES:
        code = "worker_failed"
    return _worker_error(code, str(out.get("error") or "worker reported failure"))


class HpcCommandWorker:
    """Optional command/transport adapter for HPC/Slurm/SSH worker execution.

    ``command`` (or ``KUBONA_CHEMISTRY_HPC_WORKER_CMD``) is an arbitrary
    executable + argv that receives the versioned worker JSON on stdin and
    returns the versioned worker JSON on stdout. Absent configuration fails
    closed; timeouts, byte caps and malformed responses are refused with the
    same typed error vocabulary as the local subprocess worker.
    """

    def __init__(self, command: str | list[str] | None = None):
        self.command = command

    def _resolved_command(self) -> list[str] | None:
        raw = self.command
        if raw is None:
            raw = os.getenv("KUBONA_CHEMISTRY_HPC_WORKER_CMD", "").strip()
        if isinstance(raw, (list, tuple)):
            cmd = [str(x) for x in raw if str(x)]
        elif isinstance(raw, str) and raw.strip():
            try:
                cmd = shlex.split(raw)
            except ValueError:
                return None
        else:
            return None
        return cmd or None

    def submit_diagonalization(self, request: dict[str, Any], *, timeout_s: float = 30.0) -> dict[str, Any]:
        cmd = self._resolved_command()
        if not cmd:
            return _worker_error(
                "worker_unavailable",
                "HPC worker command not configured (set KUBONA_CHEMISTRY_HPC_WORKER_CMD or pass command)",
            )
        if not (isinstance(timeout_s, (int, float)) and math.isfinite(float(timeout_s))
                and 0.001 <= float(timeout_s) <= 600):
            return _worker_error("invalid_request", "timeout_s must be finite in [0.001,600]")
        try:
            req = _validate_request(request)
        except Exception as exc:  # noqa: BLE001
            return _worker_error("invalid_request", f"{type(exc).__name__}: {exc}")
        return _invoke_external_command(cmd, req, timeout_s=float(timeout_s))


class ParallelChemistryWorker:
    """Bounded local multi-process worker pool for independent diagonalizations.

    Each request runs in its own worker subprocess (or command adapter), up to
    ``max_workers`` concurrently. Input checks (count, total byte cap, worker
    concurrency, timeout) fail closed before dispatch; results preserve request
    order and per-request failures are isolated and typed.
    """

    def __init__(self, *, max_workers: int = 2, worker_factory: Any | None = None):
        if isinstance(max_workers, bool) or not isinstance(max_workers, int) \
                or max_workers < 1 or max_workers > MAX_PARALLEL_WORKERS:
            raise ValueError(f"max_workers must be an integer in [1,{MAX_PARALLEL_WORKERS}]")
        self.max_workers = int(max_workers)
        self.worker_factory = worker_factory or (lambda: LocalChemistryWorker())

    def submit_diagonalization(self, request: dict[str, Any], *, timeout_s: float = 30.0) -> dict[str, Any]:
        return self.worker_factory().submit_diagonalization(request, timeout_s=timeout_s)

    def submit_batch(
        self,
        requests: list[dict[str, Any]],
        *,
        timeout_s: float = 30.0,
        max_workers: int | None = None,
    ) -> dict[str, Any]:
        if not isinstance(requests, list) or not requests:
            return {"ok": False, "schema": WORKER_SCHEMA, "error_code": "invalid_request",
                    "error": "requests must be a non-empty list", "results": []}
        if len(requests) > MAX_WORKER_BATCH_REQUESTS:
            return {"ok": False, "schema": WORKER_SCHEMA, "error_code": "resource_constraint",
                    "error": f"batch has {len(requests)} requests; cap is {MAX_WORKER_BATCH_REQUESTS}", "results": []}
        if not (isinstance(timeout_s, (int, float)) and math.isfinite(float(timeout_s))
                and 0.001 <= float(timeout_s) <= 600):
            return {"ok": False, "schema": WORKER_SCHEMA, "error_code": "invalid_request",
                    "error": "timeout_s must be finite in [0.001,600]", "results": []}
        conc = self.max_workers if max_workers is None else max_workers
        if isinstance(conc, bool) or not isinstance(conc, int) or conc < 1 or conc > MAX_PARALLEL_WORKERS:
            return {"ok": False, "schema": WORKER_SCHEMA, "error_code": "invalid_request",
                    "error": f"max_workers must be an integer in [1,{MAX_PARALLEL_WORKERS}]", "results": []}
        conc = min(int(conc), len(requests))
        total_bytes = 0
        validated: list[dict[str, Any] | None] = []
        results: list[dict[str, Any] | None] = [None] * len(requests)
        for idx, request in enumerate(requests):
            if not isinstance(request, dict):
                results[idx] = _worker_error("invalid_request", "request must be a JSON object")
                validated.append(None)
                continue
            try:
                raw = json.dumps(request, allow_nan=False).encode("utf-8")
            except Exception as exc:  # noqa: BLE001
                results[idx] = _worker_error("invalid_request", f"request is not canonical JSON: {exc}")
                validated.append(None)
                continue
            total_bytes += len(raw)
            if total_bytes > MAX_WORKER_BATCH_BYTES:
                return {"ok": False, "schema": WORKER_SCHEMA, "error_code": "resource_constraint",
                        "error": f"batch request bytes exceed cap {MAX_WORKER_BATCH_BYTES}", "results": []}
            try:
                validated.append(_validate_request(request))
            except Exception as exc:  # noqa: BLE001
                results[idx] = _worker_error("invalid_request", f"{type(exc).__name__}: {exc}")
                validated.append(None)

        todo = [(idx, req) for idx, req in enumerate(validated) if req is not None]

        def _run(item: tuple[int, dict[str, Any]]) -> tuple[int, dict[str, Any]]:
            idx, req = item
            try:
                out = self.worker_factory().submit_diagonalization(req, timeout_s=float(timeout_s))
            except Exception as exc:  # noqa: BLE001
                out = _worker_error("worker_unavailable", f"{type(exc).__name__}: {exc}")
            if not isinstance(out, dict) or "ok" not in out:
                out = _worker_error("worker_failed", "worker returned a malformed response")
            return idx, out

        if todo:
            with ThreadPoolExecutor(max_workers=conc, thread_name_prefix="kubona-chem-worker") as pool:
                for idx, out in pool.map(_run, todo):
                    results[idx] = out
        final_results: list[dict[str, Any]] = []
        for idx, out in enumerate(results):
            rec = dict(out) if isinstance(out, dict) else _worker_error("worker_failed", "worker result missing")
            rec["batch_index"] = int(idx)
            final_results.append(rec)
        ok_count = sum(1 for r in final_results if r.get("ok") is True)
        return {
            "ok": True,
            "schema": WORKER_SCHEMA,
            "worker_mode": "parallel_local_or_adapter",
            "requested_workers": int(conc),
            "count": len(final_results),
            "ok_count": int(ok_count),
            "failed_count": len(final_results) - int(ok_count),
            "results": final_results,
        }


def _main() -> int:
    try:
        req = json.loads(sys.stdin.read())
        req = _validate_request(req)
    except Exception as exc:  # noqa: BLE001
        print(json.dumps({"ok": False, "schema": WORKER_SCHEMA, "error_code": "invalid_request",
                          "error": f"{type(exc).__name__}: {exc}", "energy_hartree": None, "dim": 0}))
        return 0
    result = _solve_request(req)
    print(json.dumps(result))
    return 0 if result.get("ok") else 1


if __name__ == "__main__":
    raise SystemExit(_main())


__all__ = [
    "ChemistryWorkerInterface",
    "HpcCommandWorker",
    "LocalChemistryWorker",
    "MAX_PARALLEL_WORKERS",
    "MAX_WORKER_BATCH_BYTES",
    "MAX_WORKER_BATCH_REQUESTS",
    "MAX_WORKER_DIM",
    "MAX_WORKER_NCAS",
    "MAX_WORKER_REQUEST_BYTES",
    "ParallelChemistryWorker",
    "WORKER_ERROR_CODES",
    "WORKER_SCHEMA",
]
