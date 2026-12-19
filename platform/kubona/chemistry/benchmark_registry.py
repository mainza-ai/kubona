"""Chemistry benchmark registry v1 (C4.1): load, validate, run tier-0 cases."""

from __future__ import annotations

import json
import math
from pathlib import Path
from typing import Any

from .challenger import run_classical_challenger
from .consistency import check_active_space_consistency
from .problem import ProblemValidationError


class BenchmarkRegistryError(ValueError):
    pass


def _default_registry_path() -> Path:
    # platform/kubona/chemistry/benchmark_registry.py -> repo root/benchmarks/chemistry/registry.json
    repo_root = Path(__file__).resolve().parents[3]
    return repo_root / "benchmarks" / "chemistry" / "registry.json"


def load_registry(path: str | Path | None = None) -> dict[str, Any]:
    p = Path(path) if path is not None else _default_registry_path()
    if not p.exists():
        raise BenchmarkRegistryError(f"benchmark registry not found: {p}")
    try:
        data = json.loads(p.read_text(encoding="utf-8"))
    except Exception as exc:  # noqa: BLE001
        raise BenchmarkRegistryError(f"benchmark registry is not valid JSON: {exc}") from exc
    validate_registry(data)
    return data


def validate_registry(data: Any) -> dict[str, Any]:
    if not isinstance(data, dict):
        raise BenchmarkRegistryError("registry must be a JSON object")
    if data.get("schema") != "kubona.chemistry.benchmark-registry/v1":
        raise BenchmarkRegistryError("unsupported benchmark registry schema")
    entries = data.get("entries")
    if not isinstance(entries, list) or not entries:
        raise BenchmarkRegistryError("registry requires a non-empty entries list")
    seen: set[str] = set()
    for idx, entry in enumerate(entries):
        if not isinstance(entry, dict):
            raise BenchmarkRegistryError(f"entry {idx} must be an object")
        eid = str(entry.get("id") or "").strip()
        if not eid or eid in seen:
            raise BenchmarkRegistryError(f"entry {idx} has missing or duplicate id {eid!r}")
        seen.add(eid)
        kind = entry.get("kind")
        if kind not in ("classical_challenger", "negative_control"):
            raise BenchmarkRegistryError(f"entry {eid}: unsupported kind {kind!r}")
        if not isinstance(entry.get("problem"), dict):
            raise BenchmarkRegistryError(f"entry {eid}: problem object required")
        if kind == "classical_challenger":
            ref = entry.get("reference")
            if not isinstance(ref, dict) or not ref:
                raise BenchmarkRegistryError(f"entry {eid}: reference energies required")
            for method, want in ref.items():
                if not isinstance(want, dict) or not math.isfinite(float(want.get("energy_hartree", float("nan")))):
                    raise BenchmarkRegistryError(f"entry {eid}: invalid reference for {method}")
                tol = float(want.get("tolerance_hartree", 0.0) or 0.0)
                if not math.isfinite(tol) or tol <= 0:
                    raise BenchmarkRegistryError(f"entry {eid}: tolerance for {method} must be > 0")
        if kind == "negative_control":
            if entry.get("negative_control") is not True:
                raise BenchmarkRegistryError(f"entry {eid}: negative_control must be true")
            refusal = entry.get("expected_refusal")
            if not isinstance(refusal, dict) or not refusal.get("error_code"):
                raise BenchmarkRegistryError(f"entry {eid}: expected_refusal.error_code required")
    return data


def run_registry_entry(entry: dict[str, Any], *, store: Any | None = None) -> dict[str, Any]:
    """Run one registry entry; returns structured pass/fail with actuals."""
    eid = str(entry.get("id") or "")
    kind = entry.get("kind")
    problem = entry.get("problem")
    if kind == "classical_challenger":
        res = run_classical_challenger(problem, store=store)
        if not res.get("success"):
            return {"id": eid, "passed": False, "error": res.get("error"),
                    "error_code": res.get("error_code"), "actual": res}
        by_method = {m["method"]: m for m in res.get("methods", []) if m.get("success")}
        checks = []
        passed = True
        for method, want in entry["reference"].items():
            got = by_method.get(method)
            if got is None or got.get("energy_hartree") is None:
                checks.append({"method": method, "passed": False, "error": "method did not succeed"})
                passed = False
                continue
            energy = float(got["energy_hartree"])
            delta = abs(energy - float(want["energy_hartree"]))
            ok = delta <= float(want["tolerance_hartree"]) and got.get("energy_kind") == want["energy_kind"]
            checks.append({
                "method": method, "passed": ok, "energy_hartree": energy,
                "reference_hartree": float(want["energy_hartree"]),
                "delta_hartree": delta, "energy_kind": got.get("energy_kind"),
            })
            passed = passed and ok
        return {"id": eid, "passed": passed, "checks": checks, "provenance_schema": res.get("provenance_schema")}
    if kind == "negative_control":
        expected = entry["expected_refusal"]["error_code"]
        # Route by refusal shape.
        if "points" in problem:
            outcome = check_active_space_consistency(problem["points"])
            got_code = outcome.get("error_code")
            passed = outcome.get("ok") is False and got_code == expected
            return {"id": eid, "passed": passed, "expected_error_code": expected,
                    "actual_error_code": got_code, "protocol_diff": outcome.get("protocol_diff")}
        try:
            res = run_classical_challenger(problem, store=store)
        except ProblemValidationError as exc:
            return {"id": eid, "passed": exc.code == expected, "expected_error_code": expected,
                    "actual_error_code": exc.code}
        got_code = res.get("error_code") if isinstance(res, dict) else None
        passed = (not isinstance(res, dict) or res.get("success") is False) and got_code == expected
        return {"id": eid, "passed": passed, "expected_error_code": expected,
                "actual_error_code": got_code}
    raise BenchmarkRegistryError(f"unsupported benchmark entry kind {kind!r}")


def run_registry(path: str | Path | None = None, *, tier: int | None = None,
                 entry_ids: list[str] | None = None, store: Any | None = None) -> dict[str, Any]:
    data = load_registry(path)
    selected = []
    for entry in data["entries"]:
        if tier is not None and int(entry.get("tier", 0)) != int(tier):
            continue
        if entry_ids is not None and entry["id"] not in set(entry_ids):
            continue
        selected.append(entry)
    results = [run_registry_entry(e, store=store) for e in selected]
    return {
        "schema": data["schema"],
        "selected_count": len(results),
        "passed_count": sum(1 for r in results if r.get("passed")),
        "all_passed": bool(results) and all(r.get("passed") for r in results),
        "results": results,
    }


__all__ = [
    "BenchmarkRegistryError",
    "load_registry",
    "run_registry",
    "run_registry_entry",
    "validate_registry",
]
