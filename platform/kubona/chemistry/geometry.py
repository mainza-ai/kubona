"""Shared geometry builders/resolvers for chemistry modules (single source)."""

from __future__ import annotations

import math
from typing import Any

from .problem import ProblemValidationError, normalize_problem

NAMED_MOLECULES = frozenset({
    "H2", "LIH", "BEH2", "H2O", "N2", "CO", "HF", "CO2", "NH3", "CH4",
})


def named_geometry_atom(molecule: str, bond_distance: float) -> str:
    """Build the documented named-molecule template geometry.

    These templates intentionally keep angles/orientations fixed and vary only
    the stated bond length; callers requiring relaxed/general geometries must
    supply an explicit atom/XYZ geometry.
    """
    mol = str(molecule or "").strip().upper().replace("_", "")
    r = float(bond_distance)
    if not math.isfinite(r) or r <= 0:
        raise ProblemValidationError("invalid_problem", "bond_distance_angstrom must be finite and positive")
    if mol == "H2":
        return f"H 0 0 0; H 0 0 {r}"
    if mol == "LIH":
        return f"Li 0 0 0; H 0 0 {r}"
    if mol == "BEH2":
        return f"Be 0 0 0; H 0 0 -{r}; H 0 0 {r}"
    if mol == "H2O":
        theta = math.radians(104.5 / 2.0)
        x = r * math.sin(theta)
        y = r * math.cos(theta)
        return f"O 0 0 0; H {x} {y} 0; H -{x} {y} 0"
    if mol == "N2":
        return f"N 0 0 0; N 0 0 {r}"
    if mol == "CO":
        return f"C 0 0 0; O 0 0 {r}"
    if mol == "HF":
        return f"F 0 0 0; H 0 0 {r}"
    if mol == "CO2":
        return f"C 0 0 0; O 0 0 -{r}; O 0 0 {r}"
    if mol == "NH3":
        dirs = [
            (0.0, 0.94, 0.38),
            (0.81, -0.47, 0.38),
            (-0.81, -0.47, 0.38),
        ]
        pts = []
        for d in dirs:
            norm = math.sqrt(sum(v * v for v in d))
            pts.append(f"H {r * d[0] / norm} {r * d[1] / norm} {r * d[2] / norm}")
        return "N 0 0 0; " + "; ".join(pts)
    if mol == "CH4":
        s = r / math.sqrt(3.0)
        return (
            f"C 0 0 0; H {s} {s} {s}; H {s} {-s} {-s}; "
            f"H {-s} {s} {-s}; H {-s} {-s} {s}"
        )
    raise ProblemValidationError(
        "unsupported_input",
        f"named geometry {molecule!r} not supported; supply explicit atom, xyz, or smiles geometry",
        field="system.geometry",
    )


def _atom_from_xyz(data: str) -> str:
    lines = [ln.strip() for ln in str(data).splitlines() if ln.strip()]
    if len(lines) < 2:
        raise ProblemValidationError("invalid_problem", "xyz geometry needs count + comment + atoms")
    try:
        n = int(lines[0])
    except ValueError as exc:
        raise ProblemValidationError("invalid_problem", "xyz first line must be atom count") from exc
    body = lines[2:2 + n]
    if len(body) != n:
        raise ProblemValidationError("invalid_problem", f"xyz declares {n} atoms but has {len(body)}")
    parts = []
    for ln in body:
        toks = ln.split()
        if len(toks) < 4:
            raise ProblemValidationError("invalid_problem", f"xyz atom line malformed: {ln!r}")
        try:
            vals = [float(toks[1]), float(toks[2]), float(toks[3])]
        except ValueError as exc:
            raise ProblemValidationError("invalid_problem", f"xyz coordinates must be numeric: {ln!r}") from exc
        if not all(math.isfinite(v) for v in vals):
            raise ProblemValidationError("invalid_problem", "xyz coordinates must be finite")
        parts.append(f"{toks[0]} {vals[0]} {vals[1]} {vals[2]}")
    return "; ".join(parts)


def _atom_from_smiles(smiles: str) -> str:
    try:
        from rdkit import Chem
        from rdkit.Chem import AllChem
    except Exception as exc:  # noqa: BLE001
        raise ProblemValidationError("unsupported_input", "RDKit unavailable for SMILES geometry") from exc
    mol = Chem.MolFromSmiles(str(smiles).strip())
    if mol is None:
        raise ProblemValidationError("invalid_problem", f"invalid SMILES {smiles!r}")
    mol = Chem.AddHs(mol)
    if AllChem.EmbedMolecule(mol, randomSeed=0x5EED) != 0:
        raise ProblemValidationError("invalid_problem", "RDKit could not embed SMILES geometry")
    try:
        AllChem.MMFFOptimizeMolecule(mol, maxIters=200)
    except Exception:
        pass
    conf = mol.GetConformer()
    return "; ".join(
        f"{a.GetSymbol()} {conf.GetAtomPosition(i).x:.10f} {conf.GetAtomPosition(i).y:.10f} {conf.GetAtomPosition(i).z:.10f}"
        for i, a in enumerate(mol.GetAtoms())
    )


def atom_from_geometry(geometry: dict[str, Any]) -> str:
    """Resolve a normalized geometry object to a PySCF atom string."""
    fmt = str(geometry.get("format") or "").lower()
    data = str(geometry.get("data") or "")
    if fmt == "atom":
        return data
    if fmt == "xyz":
        return _atom_from_xyz(data)
    if fmt == "smiles":
        return _atom_from_smiles(data)
    if fmt == "named":
        bd = geometry.get("bond_distance_angstrom")
        if bd is None:
            raise ProblemValidationError(
                "invalid_problem",
                "named geometry requires bond_distance_angstrom; supply explicit atom/xyz for fixed geometry",
                field="system.geometry.bond_distance_angstrom",
            )
        return named_geometry_atom(data, float(bd))
    raise ProblemValidationError("unsupported_input", f"unsupported geometry format {fmt!r}")


def atom_from_problem(problem: Any) -> tuple[dict[str, Any], str]:
    """Return (normalized_problem, PySCF atom string)."""
    norm = normalize_problem(problem)
    atom = atom_from_geometry(norm["system"]["geometry"])
    return norm, atom


__all__ = [
    "NAMED_MOLECULES",
    "atom_from_geometry",
    "atom_from_problem",
    "named_geometry_atom",
]
