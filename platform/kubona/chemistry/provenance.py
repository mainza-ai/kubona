"""Chemistry provenance helpers: problem/policy/environment/artifact hashes."""

from __future__ import annotations

from typing import Any

from .artifacts import ArtifactStore, normalize_manifest
from .problem import (
    PROVENANCE_SCHEMA_VERSION,
    PROBLEM_SCHEMA_VERSION,
    active_space_policy,
    active_space_policy_hash,
    build_environment_manifest,
    canonical_json_bytes,
    environment_hash,
    normalize_problem,
    problem_hash,
    sha256_hex,
)
from .units import canonical_units

# Volatile/derived fields excluded from deterministic replay comparison.
_VOLATILE_KEYS = frozenset({
    "execution_time_ms", "result_receipt", "created_at", "updated_at",
    "calibration_checked_at", "deterministic_result_sha256",
})


def build_provenance(
    problem: Any,
    *,
    active_space: Any | None = None,
    artifact_manifest: list[dict[str, Any]] | None = None,
    environment: dict[str, Any] | None = None,
    extra: dict[str, Any] | None = None,
) -> dict[str, Any]:
    """Build the canonical provenance block for a chemistry result."""
    normalized = normalize_problem(problem)
    if active_space is not None:
        normalized["method"]["active_space"] = active_space
        normalized = normalize_problem(normalized)
    policy_hash = active_space_policy_hash(normalized["method"].get("active_space"))
    env_h, env_manifest = environment_hash(environment)
    entries, manifest_hash = normalize_manifest(artifact_manifest)
    out: dict[str, Any] = {
        "provenance_schema": PROVENANCE_SCHEMA_VERSION,
        "problem_schema": PROBLEM_SCHEMA_VERSION,
        "problem_hash": problem_hash(normalized),
        "active_space_policy_hash": policy_hash,
        "environment_hash": env_h,
        "environment": env_manifest,
        "artifact_manifest_hash": manifest_hash,
        "artifact_manifest": entries,
        "units": canonical_units(),
        "active_space_policy": active_space_policy(normalized["method"].get("active_space")),
        "normalized_method": {
            "driver": normalized["method"]["driver"],
            "basis": normalized["method"]["basis"],
        },
        "normalized_system": {
            "formula": normalized["system"].get("formula"),
            "charge": normalized["system"]["charge"],
            "spin": normalized["system"]["spin"],
            "geometry_format": normalized["system"]["geometry"]["format"],
        },
    }
    if extra:
        out["extra"] = extra
    return out


def attach_provenance(
    result: dict[str, Any],
    problem: Any,
    *,
    store: ArtifactStore | None = None,
    active_space: Any | None = None,
    payloads: dict[str, Any] | None = None,
    environment: dict[str, Any] | None = None,
) -> dict[str, Any]:
    """Store bounded problem/payload artifacts and attach provenance to result.

    Returns the mutated result dict. Artifact storage failures propagate
    (callers should fail closed or surface the structured error); nothing is
    fabricated when storage is unavailable.
    """
    st = store or ArtifactStore()
    normalized = normalize_problem(problem)
    if active_space is not None:
        normalized["method"]["active_space"] = active_space
        normalized = normalize_problem(normalized)
    entries: list[dict[str, Any]] = []
    entries.append(st.put_json(normalized, kind="problem"))
    for name, value in (payloads or {}).items():
        if value is None:
            continue
        kind = f"payload_{name}"
        if not isinstance(kind, str) or len(kind) > 64:
            raise ValueError(f"payload name {name!r} produces invalid artifact kind")
        if isinstance(value, (bytes, bytearray)):
            entries.append(st.put_bytes(bytes(value), kind=kind))
        else:
            try:
                entries.append(st.put_json(value, kind=kind))
            except Exception:
                entries.append(st.put_json({"repr": str(value)[:20000]}, kind=kind))
    prov = build_provenance(
        normalized,
        artifact_manifest=entries,
        environment=environment,
    )
    result["provenance_schema"] = PROVENANCE_SCHEMA_VERSION
    result["problem_schema"] = PROBLEM_SCHEMA_VERSION
    result["problem_hash"] = prov["problem_hash"]
    if prov["active_space_policy_hash"] is not None:
        result["active_space_policy_hash"] = prov["active_space_policy_hash"]
    result["environment_hash"] = prov["environment_hash"]
    result["artifact_manifest_hash"] = prov["artifact_manifest_hash"]
    result["artifact_manifest"] = prov["artifact_manifest"]
    result["environment"] = prov["environment"]
    result["units"] = prov["units"]
    result["provenance"] = prov
    result["deterministic_result_sha256"] = deterministic_result_sha256(result)
    return result


def deterministic_result_sha256(result: dict[str, Any]) -> str:
    """Hash of the scientific content, excluding volatile timing/receipt fields."""
    def clean(obj: Any) -> Any:
        if isinstance(obj, dict):
            return {k: clean(v) for k, v in sorted(obj.items()) if k not in _VOLATILE_KEYS}
        if isinstance(obj, list):
            return [clean(v) for v in obj]
        return obj
    try:
        raw = canonical_json_bytes(clean(result))
    except (TypeError, ValueError):
        raw = canonical_json_bytes({"repr": str(result)[:20000]})
    return sha256_hex(raw)


__all__ = [
    "attach_provenance",
    "build_provenance",
    "deterministic_result_sha256",
]
