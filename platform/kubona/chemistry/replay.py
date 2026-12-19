"""Deterministic replay checks for chemistry results and artifacts."""

from __future__ import annotations

import math
from typing import Any, Callable

from .artifacts import ArtifactError, ArtifactStore
from .constants import CHEMISTRY_ERROR_CODES
from .problem import ProblemValidationError, normalize_problem, require_supported_problem


class ReplayError(RuntimeError):
    def __init__(self, code: str, message: str):
        if code not in CHEMISTRY_ERROR_CODES:
            raise ValueError(f"unknown replay error code {code!r}")
        self.code = code
        self.message = message
        super().__init__(f"{code}: {message}")


def load_problem_from_manifest(store: ArtifactStore, manifest: list[dict[str, Any]]) -> dict[str, Any]:
    """Verify all manifest artifacts and load the canonical problem artifact."""
    try:
        store.verify_manifest(manifest)
    except ArtifactError as exc:
        raise ReplayError(exc.code, exc.message) from exc
    for entry in manifest:
        if isinstance(entry, dict) and entry.get("kind") == "problem":
            sha = entry.get("sha256")
            try:
                data = store.get_json(str(sha))
            except ArtifactError as exc:
                raise ReplayError(exc.code, exc.message) from exc
            try:
                norm = normalize_problem(data)
                require_supported_problem(norm)
            except ProblemValidationError as exc:
                raise ReplayError(exc.code, exc.message) from exc
            return norm
    raise ReplayError("artifact_missing", "artifact manifest contains no 'problem' artifact")


def _close(a: Any, b: Any, tol: float) -> bool:
    if a is None and b is None:
        return True
    if isinstance(a, bool) or isinstance(b, bool):
        return a is b or a == b
    if isinstance(a, (int, float)) and isinstance(b, (int, float)):
        return math.isfinite(float(a)) and math.isfinite(float(b)) and abs(float(a) - float(b)) <= tol
    if isinstance(a, list) and isinstance(b, list):
        return len(a) == len(b) and all(_close(x, y, tol) for x, y in zip(a, b))
    return a == b


_CORE_FIELDS = (
    "kind", "energy", "energy_exact", "energy_measured", "uncertainty",
    "fci_exact_energy", "active_space_fci_energy", "delta_mha", "theta",
    "ground_energy", "excited_energy", "gap", "reaction_energy",
    "reaction_energy_exact", "primary_energy_hartree", "counts",
    "recommended", "chemical_accuracy", "claimable", "measured",
)


def assert_replay_matches(
    recorded: dict[str, Any],
    replayed: dict[str, Any],
    *,
    tolerance: float = 1e-9,
) -> dict[str, Any]:
    """Compare a replay against the recorded result.

    Exact deterministic hash match is reported when available; otherwise the
    scientific core fields must match within tolerance and provenance problem/
    active-space identities must be identical.
    """
    if not isinstance(recorded, dict) or not isinstance(replayed, dict):
        raise ReplayError("replay_mismatch", "recorded and replayed results must be objects")
    for key in ("problem_hash", "active_space_policy_hash"):
        if recorded.get(key) != replayed.get(key):
            raise ReplayError("replay_mismatch", f"provenance {key} changed: {recorded.get(key)!r} != {replayed.get(key)!r}")
    if recorded.get("kind") != replayed.get("kind"):
        raise ReplayError("replay_mismatch", f"result kind changed: {recorded.get('kind')!r} != {replayed.get('kind')!r}")
    exact = bool(recorded.get("deterministic_result_sha256")) and (
        recorded.get("deterministic_result_sha256") == replayed.get("deterministic_result_sha256")
    )
    mismatches: list[str] = []
    for field in _CORE_FIELDS:
        if field in recorded or field in replayed:
            if not _close(recorded.get(field), replayed.get(field), tolerance):
                mismatches.append(field)
    if mismatches:
        raise ReplayError("replay_mismatch", f"scientific core fields differ: {', '.join(mismatches)}")
    return {
        "ok": True,
        "exact_deterministic_hash_match": exact,
        "numeric_core_match": True,
        "tolerance": float(tolerance),
        "problem_hash": recorded.get("problem_hash"),
        "recorded_environment_hash": recorded.get("environment_hash"),
        "replayed_environment_hash": replayed.get("environment_hash"),
    }


def replay_from_manifest(
    result: dict[str, Any],
    runner: Callable[[dict[str, Any]], dict[str, Any]],
    *,
    store: ArtifactStore | None = None,
    tolerance: float = 1e-9,
) -> dict[str, Any]:
    """Load the stored problem, run the supplied runner, and verify replay."""
    manifest = result.get("artifact_manifest")
    if not isinstance(manifest, list) or not manifest:
        raise ReplayError("artifact_missing", "result has no artifact_manifest")
    st = store or ArtifactStore()
    problem = load_problem_from_manifest(st, manifest)
    replayed = runner(problem)
    return assert_replay_matches(result, replayed, tolerance=tolerance)


__all__ = [
    "ReplayError",
    "assert_replay_matches",
    "load_problem_from_manifest",
    "replay_from_manifest",
]


def _dispatch_replay_runner(recorded: dict[str, Any], problem: dict[str, Any], store: ArtifactStore) -> dict[str, Any]:
    """Select the deterministic chemistry runner for a recorded result kind.

    Only bounded offline runners whose full input is captured in the canonical
    problem artifact (plus explicit recorded run parameters) are replayable;
    anything else refuses with ``unsupported_method`` rather than guessing.
    """
    kind = str(recorded.get("kind") or "").strip()
    if kind == "chemistry_active_space":
        from .active_space import run_active_space_selection
        return run_active_space_selection(problem, store=store)
    if kind == "classical_challenger":
        from .challenger import run_classical_challenger
        spec = dict(problem)
        methods = []
        for entry in recorded.get("methods") or []:
            if isinstance(entry, dict) and isinstance(entry.get("method"), str):
                methods.append(entry["method"])
        if methods:
            spec["methods"] = methods
        for key in ("dft_functional", "dft_xc", "method_name"):
            if recorded.get(key) is not None:
                spec[key] = recorded[key]
        if isinstance(recorded.get("solvent"), str) and recorded.get("solvent"):
            spec["solvent"] = recorded["solvent"]
        return run_classical_challenger(spec, store=store)
    if kind == "sqd_offline":
        from .sqd_pipeline import run_offline_sqd
        return run_offline_sqd(
            problem,
            shots=int(recorded.get("shots") or 2048),
            max_iterations=int((recorded.get("state_prep") or {}).get("max_iterations") or 40),
            sqd_iterations=int(recorded.get("sqd_iterations") or 5),
            n_batches=int(recorded.get("n_batches") or 4),
            max_subspace_dim=int(recorded.get("max_subspace_dim") or 256),
            seed=int(recorded.get("seed") or 7),
            subspace_method=str(recorded.get("subspace_method") or "score"),
            state_prep=str(recorded.get("state_prep_method") or "uccsd"),
            lucj_reps=int(recorded.get("lucj_reps") or 1),
            store=store,
        )
    if kind == "chemistry_skqd":
        from .skqd import run_skqd
        return run_skqd(
            problem,
            shots=int(recorded.get("shots_per_time") or 512),
            seed=int(recorded.get("seed") or 7),
            time_values=list(recorded.get("time_values") or [0.35, 0.75, 1.25]),
            trotter_reps=int(recorded.get("trotter_reps") or 1),
            max_subspace_dim=int(recorded.get("max_subspace_dim") or 256),
            store=store,
        )
    raise ReplayError(
        "unsupported_method",
        f"result kind {kind!r} has no deterministic manifest replay runner; refusing",
    )


def replay_result_from_manifest(
    recorded: dict[str, Any],
    *,
    store: ArtifactStore | None = None,
    tolerance: float = 1e-9,
) -> dict[str, Any]:
    """Replay a recorded chemistry result via its stored problem artifact and verify it."""
    if not isinstance(recorded, dict):
        raise ReplayError("invalid_problem", "recorded_result must be an object")
    manifest = recorded.get("artifact_manifest")
    if not isinstance(manifest, list) or not manifest:
        raise ReplayError("artifact_missing", "recorded result has no artifact_manifest")
    st = store or ArtifactStore()
    problem = load_problem_from_manifest(st, manifest)
    replayed = _dispatch_replay_runner(recorded, problem, st)
    if not isinstance(replayed, dict) or replayed.get("success") is not True:
        raise ReplayError(
            "replay_mismatch",
            f"replay runner failed: {replayed.get('error') if isinstance(replayed, dict) else replayed!r}",
        )
    summary = assert_replay_matches(recorded, replayed, tolerance=tolerance)
    return {
        **summary,
        "kind": str(recorded.get("kind") or ""),
        "replayed_energy": replayed.get("energy", replayed.get("primary_energy_hartree")),
        "replayed_deterministic_result_sha256": replayed.get("deterministic_result_sha256"),
    }


__all__ += ["replay_result_from_manifest"]
