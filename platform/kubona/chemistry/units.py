"""Unit conversions and explicit unit labels for chemistry results.

Internal canonical units: Hartree for energy, Angstrom for length. Conversion
helpers refuse non-finite values and unknown units rather than silently
coercing them.
"""

from __future__ import annotations

import math
from typing import Any

HARTREE_TO_KCAL_PER_MOL = 627.5094740631
HARTREE_TO_EV = 27.211386245988
HARTREE_TO_KJ_PER_MOL = 2625.4996394799
HARTREE_TO_KELVIN = 315775.02480407
BOHR_TO_ANGSTROM = 0.529177210903
ANGSTROM_TO_BOHR = 1.0 / BOHR_TO_ANGSTROM
MHA_PER_HARTREE = 1000.0

ENERGY_UNITS: dict[str, float] = {
    "hartree": 1.0,
    "ha": 1.0,
    "mha": MHA_PER_HARTREE,
    "kcal/mol": HARTREE_TO_KCAL_PER_MOL,
    "kcal_mol": HARTREE_TO_KCAL_PER_MOL,
    "kj/mol": HARTREE_TO_KJ_PER_MOL,
    "ev": HARTREE_TO_EV,
    "kelvin": HARTREE_TO_KELVIN,
}

LENGTH_UNITS: dict[str, float] = {
    "angstrom": 1.0,
    "a": 1.0,
    "ang": 1.0,
    "bohr": ANGSTROM_TO_BOHR,
    "nm": 10.0,       # 1 nm = 10 Å
    "pm": 0.01,       # 1 pm = 0.01 Å
}

CANONICAL_ENERGY_UNIT = "hartree"
CANONICAL_LENGTH_UNIT = "angstrom"


class UnitError(ValueError):
    """Raised when a value or unit cannot be safely converted."""


def _norm_unit(unit: str) -> str:
    return str(unit or "").strip().lower().replace(" ", "")


def _finite(value: Any, name: str) -> float:
    if isinstance(value, bool):
        raise UnitError(f"{name} must be a finite number, got bool")
    try:
        out = float(value)
    except (TypeError, ValueError) as exc:
        raise UnitError(f"{name} must be a finite number: {exc}") from exc
    if not math.isfinite(out):
        raise UnitError(f"{name} must be finite, got {value!r}")
    return out


def convert_energy(value: Any, from_unit: str, to_unit: str) -> float:
    """Convert energy between supported units (Hartree as canonical)."""
    v = _finite(value, "energy")
    src = _norm_unit(from_unit)
    dst = _norm_unit(to_unit)
    if src not in ENERGY_UNITS:
        raise UnitError(f"unknown energy unit {from_unit!r}; known: {sorted(ENERGY_UNITS)}")
    if dst not in ENERGY_UNITS:
        raise UnitError(f"unknown energy unit {to_unit!r}; known: {sorted(ENERGY_UNITS)}")
    hartree = v / ENERGY_UNITS[src]
    return float(hartree * ENERGY_UNITS[dst])


def convert_length(value: Any, from_unit: str, to_unit: str) -> float:
    """Convert length between supported units (Angstrom as canonical)."""
    v = _finite(value, "length")
    src = _norm_unit(from_unit)
    dst = _norm_unit(to_unit)
    if src not in LENGTH_UNITS:
        raise UnitError(f"unknown length unit {from_unit!r}; known: {sorted(LENGTH_UNITS)}")
    if dst not in LENGTH_UNITS:
        raise UnitError(f"unknown length unit {to_unit!r}; known: {sorted(LENGTH_UNITS)}")
    angstrom = v / LENGTH_UNITS[src]
    return float(angstrom * LENGTH_UNITS[dst])


def hartree_to_mha(value: Any) -> float:
    return convert_energy(value, "hartree", "mha")


def mha_to_hartree(value: Any) -> float:
    return convert_energy(value, "mha", "hartree")


def hartree_to_kcal(value: Any) -> float:
    return convert_energy(value, "hartree", "kcal/mol")


def canonical_units() -> dict[str, str]:
    return {"energy": CANONICAL_ENERGY_UNIT, "length": CANONICAL_LENGTH_UNIT}
