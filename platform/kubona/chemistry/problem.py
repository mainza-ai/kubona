"""Canonical chemistry problem contract v1.

``ChemistryProblem`` is the bounded, canonical input/evidence description for
molecular chemistry jobs. Legacy experiment fields are normalized into this
shape; provenance hashes are computed over deterministic JSON so two runs with
the same problem (and environment) share a stable identity.
"""

from __future__ import annotations

import json
import math
import platform
import re
from typing import Any

from kubona.crypto import hash_sha256_hex

from .constants import (
    BASIS_ALLOWLIST_V1,
    CHEMISTRY_ERROR_CODES,
    MAX_ATOM_STRING_CHARS,
    MAX_SMILES_CHARS,
    MAX_XYZ_CHARS,
    R_MAX_ANGSTROM_V1,
    R_MIN_ANGSTROM_V1,
)

PROBLEM_SCHEMA_VERSION = "kubona.chemistry.problem/v1"
PROVENANCE_SCHEMA_VERSION = "kubona.chemistry.provenance/v1"

SUPPORTED_DRIVERS = frozenset({
    "rhf", "rohf", "uhf", "dft", "mp2", "ccsd", "ccsd(t)", "casci", "casscf",
    "fci", "vqe", "sqd", "qpe", "qse",
})

_FORMULA_RE = re.compile(r"^[A-Za-z0-9_+\-().]{1,64}$")


class ProblemValidationError(ValueError):
    """Structured fail-closed chemistry validation refusal."""

    def __init__(self, code: str, message: str, *, field: str | None = None):
        if code not in CHEMISTRY_ERROR_CODES:
            raise ValueError(f"unknown chemistry error code {code!r}")
        self.code = code
        self.field = field
        self.message = message
        super().__init__(f"{code}: {message}")


def _finite(value: Any, field: str) -> float:
    if isinstance(value, bool):
        raise ProblemValidationError("invalid_problem", f"{field} must be a finite number", field=field)
    try:
        out = float(value)
    except (TypeError, ValueError) as exc:
        raise ProblemValidationError("invalid_problem", f"{field} must be a finite number", field=field) from exc
    if not math.isfinite(out):
        raise ProblemValidationError("invalid_problem", f"{field} must be finite", field=field)
    return out


def _int_in_range(value: Any, field: str, lo: int, hi: int) -> int:
    if isinstance(value, bool):
        raise ProblemValidationError("invalid_problem", f"{field} must be an integer in [{lo},{hi}]", field=field)
    try:
        num = int(value)
    except (TypeError, ValueError) as exc:
        raise ProblemValidationError("invalid_problem", f"{field} must be an integer in [{lo},{hi}]", field=field) from exc
    if isinstance(value, float) and (not math.isfinite(value) or value != num):
        raise ProblemValidationError("invalid_problem", f"{field} must be an integer in [{lo},{hi}]", field=field)
    if num < lo or num > hi:
        raise ProblemValidationError("invalid_problem", f"{field} must be an integer in [{lo},{hi}]", field=field)
    return num


def _normalize_geometry(system: dict[str, Any]) -> dict[str, Any]:
    raw_geom = system.get("geometry")
    if isinstance(raw_geom, dict):
        fmt = str(raw_geom.get("format") or "").strip().lower()
        data = raw_geom.get("data")
        out = dict(raw_geom)
    else:
        fmt = ""
        data = None
        out = {}
    # Legacy/caller-friendly forms: atom / smiles / xyz top-level fields.
    if not fmt:
        present = [k for k in ("atom", "smiles", "xyz") if system.get(k)]
        if len(present) == 1:
            fmt = present[0]
            data = system.get(fmt)
        elif len(present) > 1:
            raise ProblemValidationError(
                "invalid_problem", "supply exactly one geometry input (atom, smiles, or xyz)", field="system.geometry"
            )
    if not fmt and system.get("formula") and system.get("bond_distance_angstrom") is not None:
        fmt = "named"
        data = str(system["formula"])
        out["bond_distance_angstrom"] = system.get("bond_distance_angstrom")
    if fmt not in ("atom", "smiles", "xyz", "named"):
        raise ProblemValidationError(
            "unsupported_input",
            "system.geometry.format must be atom|smiles|xyz|named"
            + (" (cell supplied)" if system.get("periodic") else ""),
            field="system.geometry.format",
        )
    if not isinstance(data, str) or not data.strip():
        raise ProblemValidationError("invalid_problem", "geometry data must be a non-empty string", field="system.geometry.data")
    data = data.strip()
    limits = {"atom": MAX_ATOM_STRING_CHARS, "smiles": MAX_SMILES_CHARS, "xyz": MAX_XYZ_CHARS, "named": 64}
    if len(data) > limits[fmt]:
        raise ProblemValidationError("invalid_problem", f"geometry data exceeds {limits[fmt]} chars for format {fmt}", field="system.geometry.data")
    if fmt == "named" and not _FORMULA_RE.match(data):
        raise ProblemValidationError("invalid_problem", "named formula contains unsupported characters", field="system.geometry.data")
    if fmt == "atom" and ";" not in data:
        raise ProblemValidationError(
            "invalid_problem", "atom geometry must be 'Sym x y z; Sym x y z; ...'", field="system.geometry.data"
        )
    if fmt == "named" and "bond_distance_angstrom" in out:
        bd = _finite(out["bond_distance_angstrom"], "geometry.bond_distance_angstrom")
        if not (R_MIN_ANGSTROM_V1 <= bd <= R_MAX_ANGSTROM_V1):
            raise ProblemValidationError("invalid_problem", "bond_distance_angstrom outside window", field="system.geometry.bond_distance_angstrom")
        out["bond_distance_angstrom"] = bd
    out["format"] = fmt
    out["data"] = data
    out.setdefault("units", "angstrom")
    if str(out.get("units", "angstrom")).strip().lower() not in ("angstrom", "a", "bohr"):
        raise ProblemValidationError("invalid_problem", "geometry.units must be angstrom or bohr", field="system.geometry.units")
    return out


def _normalize_system(system: dict[str, Any]) -> dict[str, Any]:
    if not isinstance(system, dict):
        raise ProblemValidationError("invalid_problem", "problem.system must be an object", field="system")
    out: dict[str, Any] = {
        "formula": str(system.get("formula") or system.get("molecule") or "").strip() or None,
    }
    charge = system.get("charge", 0)
    spin = system.get("spin", 0)
    out["charge"] = _int_in_range(charge, "system.charge", -10, 10)
    out["spin"] = _int_in_range(spin, "system.spin", 0, 20)
    out["geometry"] = _normalize_geometry(system)
    periodic = system.get("periodic")
    if periodic is not None:
        if not isinstance(periodic, dict):
            raise ProblemValidationError("invalid_problem", "system.periodic must be an object or null", field="system.periodic")
        cell = periodic.get("cell")
        if cell is not None:
            if not isinstance(cell, list) or len(cell) != 3 or any(not isinstance(row, list) or len(row) != 3 for row in cell):
                raise ProblemValidationError("invalid_problem", "system.periodic.cell must be a 3x3 matrix", field="system.periodic.cell")
            out["periodic"] = {
                "cell": [[_finite(v, "system.periodic.cell") for v in row] for row in cell],
                "pbc": [bool(x) for x in (periodic.get("pbc") or [True, True, True])][:3],
                "kpoints": periodic.get("kpoints"),
            }
        else:
            out["periodic"] = dict(periodic)
    return out


def _normalize_active_space(raw: Any) -> dict[str, Any] | None:
    if raw is None:
        return None
    if not isinstance(raw, dict):
        raise ProblemValidationError("invalid_problem", "method.active_space must be an object", field="method.active_space")
    ncas = _int_in_range(raw.get("ncas"), "method.active_space.ncas", 1, 1000)
    nelecas = _int_in_range(raw.get("nelecas"), "method.active_space.nelecas", 1, 2 * ncas)
    out = dict(raw)
    out["ncas"] = ncas
    out["nelecas"] = nelecas
    out.setdefault("selection_method", "manual")
    out.setdefault("orbitals", "canonical")
    if "rationale" in out and out["rationale"] is not None:
        out["rationale"] = str(out["rationale"])[:1000]
    out.pop("policy_hash", None)
    return out


def _normalize_method(method: dict[str, Any]) -> dict[str, Any]:
    if not isinstance(method, dict):
        raise ProblemValidationError("invalid_problem", "problem.method must be an object", field="method")
    driver = str(method.get("driver") or method.get("method") or "rhf").strip().lower()
    if driver not in SUPPORTED_DRIVERS:
        raise ProblemValidationError("unsupported_method", f"unknown method driver {driver!r}; known: {sorted(SUPPORTED_DRIVERS)}", field="method.driver")
    basis = str(method.get("basis") or "sto-3g").strip().lower().replace(" ", "")
    out: dict[str, Any] = {"driver": driver, "basis": basis}
    if basis not in BASIS_ALLOWLIST_V1:
        raise ProblemValidationError("unsupported_basis", f"basis {basis!r} not in allowlist {sorted(BASIS_ALLOWLIST_V1)}", field="method.basis")
    active = _normalize_active_space(method.get("active_space") if "active_space" in method else method.get("active"))
    if active is not None:
        out["active_space"] = active
    for key in ("functional", "solvent", "relativity", "convergence", "max_iterations"):
        if method.get(key) is not None:
            out[key] = method[key]
    return out


def normalize_problem(raw: Any) -> dict[str, Any]:
    """Normalize a canonical or legacy chemistry request into v1 shape."""
    if not isinstance(raw, dict):
        raise ProblemValidationError("invalid_problem", "chemistry problem must be a JSON object")
    if raw.get("schema") in (None, PROBLEM_SCHEMA_VERSION) and isinstance(raw.get("system"), dict):
        system_in = raw["system"]
        method_in = raw.get("method") if isinstance(raw.get("method"), dict) else {}
        meta = raw.get("metadata") if isinstance(raw.get("metadata"), dict) else {}
        artifacts = raw.get("artifacts") if isinstance(raw.get("artifacts"), list) else []
    else:
        # Legacy spec normalization: vqe/pes/etc. request fields.
        geom: dict[str, Any] = {}
        for key in ("atom", "smiles", "xyz"):
            if raw.get(key):
                geom[key] = raw[key]
        if not geom and raw.get("molecule"):
            geom["formula"] = str(raw["molecule"])
            if raw.get("bond_distance_angstrom") is not None:
                geom["bond_distance_angstrom"] = raw["bond_distance_angstrom"]
            elif raw.get("bond_distance") is not None:
                geom["bond_distance_angstrom"] = raw["bond_distance"]
            if not (raw.get("atom") or raw.get("smiles") or raw.get("xyz")):
                # For named legacy molecules, geometry is a named formula +
                # optional bond distance; validators/solvers resolve it.
                m = str(raw["molecule"]).strip()
                geom = {"geometry": {"format": "named", "data": m, "bond_distance_angstrom": geom.get("bond_distance_angstrom")}}
        system_in = {
            "formula": raw.get("molecule") or raw.get("molecule_label") or raw.get("formula"),
            "charge": raw.get("charge", 0),
            "spin": raw.get("spin", 0),
            **geom,
        }
        if raw.get("cell") or raw.get("periodic"):
            system_in["periodic"] = raw.get("periodic") or {"cell": raw.get("cell")}
        method_in = {
            "driver": raw.get("method") or raw.get("driver") or "vqe",
            "basis": raw.get("basis") or "sto-3g",
        }
        if raw.get("ncas") is not None or raw.get("nelecas") is not None:
            method_in["active_space"] = {
                "ncas": raw.get("ncas"),
                "nelecas": raw.get("nelecas"),
                "selection_method": raw.get("active_space_selection") or "manual",
                "orbitals": raw.get("orbital_source") or "canonical",
                "rationale": raw.get("active_space_rationale"),
                "candidates": raw.get("active_space_candidates"),
            }
        meta = {"label": raw.get("label") or raw.get("molecule_label") or raw.get("molecule")}
        artifacts = raw.get("artifacts") if isinstance(raw.get("artifacts"), list) else []
    out = {
        "schema": PROBLEM_SCHEMA_VERSION,
        "system": _normalize_system(system_in),
        "method": _normalize_method(method_in),
        "metadata": {k: v for k, v in meta.items() if v is not None},
        "artifacts": artifacts if isinstance(artifacts, list) else [],
    }
    if out["system"].get("formula") is None:
        # derive a stable label from geometry format, never absent
        geom = out["system"]["geometry"]
        out["system"]["formula"] = geom["data"][:64] if geom["format"] == "named" else f"{geom['format']}:custom"
    return out


def require_supported_problem(problem: dict[str, Any]) -> dict[str, Any]:
    """Fail closed when a structurally valid problem needs an unsupported solver."""
    normalized = normalize_problem(problem)
    sys_part = normalized["system"]
    method = normalized["method"]
    if method["basis"] == "plane-wave":
        raise ProblemValidationError(
            "unsupported_basis",
            "plane-wave basis is only supported by the plane-wave DFT lane",
            field="method.basis",
        )
    if sys_part.get("periodic") and any((sys_part["periodic"].get("pbc") or [True, True, True])):
        raise ProblemValidationError(
            "unsupported_periodic",
            "periodic/crystal chemistry is not implemented in this phase (cell/PBC input refused)",
            field="system.periodic",
        )
    active = method.get("active_space")
    if active is not None:
        if active["ncas"] > 100:
            raise ProblemValidationError("unsupported_active_space", "active space ncas exceeds local cap 100", field="method.active_space.ncas")
    return normalized


def require_supported_periodic_problem(problem: dict[str, Any]) -> dict[str, Any]:
    """Validate a canonical periodic problem for the bounded k-point PBC lane.

    ``require_supported_problem`` remains fail-closed for molecular solvers
    (periodic/cell input is refused there); this entry point explicitly admits
    closed-shell PBC DFT/HF problems carrying ``system.periodic.cell``.
    """
    normalized = normalize_problem(problem)
    periodic = normalized["system"].get("periodic")
    if not isinstance(periodic, dict) or periodic.get("cell") is None:
        raise ProblemValidationError(
            "invalid_problem",
            "periodic lane requires system.periodic with a 3x3 cell",
            field="system.periodic",
        )
    if normalized["method"]["basis"] == "plane-wave":
        raise ProblemValidationError(
            "unsupported_basis",
            "periodic Gaussian-basis lane does not accept plane-wave basis; use /api/chemistry/plane-wave-dft",
            field="method.basis",
        )
    if normalized["method"]["driver"] not in ("dft", "rhf"):
        raise ProblemValidationError(
            "unsupported_method",
            f"periodic lane supports driver 'dft' or 'rhf' only, got {normalized['method']['driver']!r}",
            field="method.driver",
        )
    return normalized


def canonical_json_bytes(obj: Any) -> bytes:
    """Deterministic JSON encoding used for content identity/hashes."""
    return json.dumps(obj, sort_keys=True, separators=(",", ":"), ensure_ascii=True, allow_nan=False).encode("utf-8")


def sha256_hex(data: bytes) -> str:
    return hash_sha256_hex(data)


def problem_hash(problem: Any) -> str:
    normalized = normalize_problem(problem)
    return sha256_hex(canonical_json_bytes(normalized))


def active_space_policy(active_space: Any) -> dict[str, Any] | None:
    if active_space is None:
        return None
    normalized = _normalize_active_space(active_space)
    if normalized is None:
        return None
    # The policy identity covers the model choice, not prose rationale or
    # candidate lists; those stay in the problem/evidence record.
    fields = ("ncas", "nelecas", "selection_method", "orbitals", "orbital_source", "candidate_id")
    return {k: normalized.get(k) for k in fields if normalized.get(k) is not None}


def active_space_policy_hash(active_space: Any) -> str | None:
    policy = active_space_policy(active_space)
    if policy is None:
        return None
    return sha256_hex(canonical_json_bytes(policy))


def build_environment_manifest(packages: tuple[str, ...] | None = None) -> dict[str, Any]:
    """Explicit runtime/library versions for reproducibility provenance."""
    from importlib import metadata

    pkgs = packages or (
        "qiskit", "qiskit-aer", "qiskit-nature", "qiskit-nature-pyscf",
        "pyscf", "numpy", "scipy", "rdkit", "quimb",
    )
    versions: dict[str, str] = {}
    for name in pkgs:
        try:
            versions[name] = metadata.version(name)
        except Exception:  # noqa: BLE001 — absent optional package is recorded, not fabricated
            versions[name] = "absent"
    return {
        "python": platform.python_version(),
        "platform": platform.system(),
        "machine": platform.machine(),
        "packages": versions,
    }


def environment_hash(manifest: dict[str, Any] | None = None) -> tuple[str, dict[str, Any]]:
    env = manifest if manifest is not None else build_environment_manifest()
    return sha256_hex(canonical_json_bytes(env)), env
