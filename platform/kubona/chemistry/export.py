"""Standard chemistry exports: FCIDUMP (round-trip validated) and QCSchema projection.

These exports are real serializations of real geometries/integrals, not mock
payloads. TREXIO is not bundled in the pinned bridge environment; when absent
the exporter refuses rather than emitting a mislabeled file.
"""

from __future__ import annotations

import json
import math
import tempfile
from pathlib import Path
from typing import Any

from .geometry import atom_from_geometry
from .problem import ProblemValidationError, normalize_problem
from .units import ANGSTROM_TO_BOHR, BOHR_TO_ANGSTROM


def _atom_from_geometry(geometry: dict[str, Any]) -> str:
    return atom_from_geometry(geometry)


def build_pyscf_mf(problem: Any, *, basis: str | None = None, charge: int | None = None, spin: int | None = None):
    from pyscf import gto, scf

    norm = normalize_problem(problem)
    system = norm["system"]
    method = norm["method"]
    atom = _atom_from_geometry(system["geometry"])
    b = basis or method["basis"]
    q = system["charge"] if charge is None else int(charge)
    s = system["spin"] if spin is None else int(spin)
    mol = gto.M(atom=atom, basis=b, charge=q, spin=s, verbose=0)
    mf = scf.RHF(mol) if mol.spin == 0 else scf.ROHF(mol)
    mf.run()
    if not mf.converged:
        raise RuntimeError("SCF did not converge while preparing export")
    return mf


def export_fcidump(problem: Any, out_path: str | Path | None = None) -> dict[str, Any]:
    """Write real FCIDUMP integrals and return content + parsed validation."""
    from pyscf.tools import fcidump

    mf = build_pyscf_mf(problem)
    cleanup = None
    if out_path is None:
        tmp = tempfile.NamedTemporaryFile(prefix="kubona_", suffix=".FCIDUMP", delete=False)
        tmp.close()
        path = Path(tmp.name)
        cleanup = path
    else:
        path = Path(out_path)
        path.parent.mkdir(parents=True, exist_ok=True)
    try:
        fcidump.from_scf(mf, str(path))
        raw = path.read_text(encoding="utf-8")
        parsed = fcidump.read(str(path))
        return {
            "format": "fcidump",
            "format_version": "pyscf_fcidump_v1",
            "content": raw,
            "size_bytes": len(raw.encode("utf-8")),
            "parsed": {
                "norb": int(parsed["NORB"]),
                "nelec": int(parsed["NELEC"]),
                "ms2": int(parsed["MS2"]),
                "ecore": float(parsed["ECORE"]),
                "h1_shape": list(parsed["H1"].shape),
                "h2_shape": list(parsed["H2"].shape),
                "scf_energy_hartree": float(mf.e_tot),
            },
            "method": {"driver": "rhf" if mf.mol.spin == 0 else "rohf", "basis": mf.mol.basis},
        }
    finally:
        if cleanup is not None:
            try:
                cleanup.unlink()
            except OSError:
                pass


def validate_fcidump_roundtrip(problem: Any) -> dict[str, Any]:
    """Parse exported FCIDUMP and validate integral dimensions/energies against PySCF."""
    from pyscf import ao2mo, fci
    from pyscf.tools import fcidump

    mf = build_pyscf_mf(problem)
    fd, path_s = tempfile.mkstemp(prefix="kubona_", suffix=".FCIDUMP")
    import os
    os.close(fd)
    path = Path(path_s)
    try:
        fcidump.from_scf(mf, str(path))
        parsed = fcidump.read(str(path), verbose=False)
        norb = int(parsed["NORB"])
        nelec = int(parsed["NELEC"])
        h1 = parsed["H1"]
        h2_packed = parsed["H2"]
        if norb <= 0 or h1.shape != (norb, norb):
            raise RuntimeError(f"FCIDUMP H1 shape {h1.shape} incompatible with NORB={norb}")
        # fcidump.read returns the 8-fold/compact pair-of-pairs packed vector;
        # ao2mo.restore(1, ...) expands it back to chemist (norb,norb,norb,norb).
        h2_4 = ao2mo.restore(1, h2_packed, norb)
        if h2_4.shape != (norb, norb, norb, norb):
            raise RuntimeError(f"FCIDUMP H2 restore shape {h2_4.shape} incompatible with NORB={norb}")
        e_fci, _ = fci.direct_spin1.kernel(h1, h2_4, norb, nelec, ecore=float(parsed["ECORE"]))
        energy_fcidump = float(e_fci)
        # Independent reference: run PySCF FCI on the same molecule.
        e_ref, _ = fci.FCI(mf).kernel()
        e_ref = float(e_ref)
        return {
            "norb": norb,
            "nelec": nelec,
            "ecore": float(parsed["ECORE"]),
            "scf_energy_hartree": float(mf.e_tot),
            "fci_energy_hartree": energy_fcidump,
            "reference_fci_energy_hartree": e_ref,
            "fci_energy_delta_hartree": abs(energy_fcidump - e_ref),
            "h1_shape": list(h1.shape),
            "h2_shape": list(h2_packed.shape),
            "roundtrip_ok": math.isfinite(energy_fcidump) and abs(energy_fcidump - e_ref) <= 1e-8,
        }
    finally:
        try:
            path.unlink()
        except OSError:
            pass


def export_qcschema_projection(
    problem: Any,
    *,
    energy_hartree: float | None = None,
    name: str | None = None,
) -> dict[str, Any]:
    """QCSchema-convention JSON projection (Bohr geometry, symbols, charge/spin).

    This is explicitly a bounded projection using QCSchema v2 conventions,
    not a claim of validation by the optional qcelemental package.
    """
    norm = normalize_problem(problem)
    system = norm["system"]
    geom = system["geometry"]
    atom = _atom_from_geometry(geom)
    symbols: list[str] = []
    coords_bohr: list[float] = []
    for part in atom.split(";"):
        toks = part.strip().split()
        if len(toks) < 4:
            continue
        symbols.append(toks[0])
        x, y, z = (float(toks[1]), float(toks[2]), float(toks[3]))
        if not all(math.isfinite(v) for v in (x, y, z)):
            raise ProblemValidationError("invalid_problem", "non-finite coordinate in geometry")
        coords_bohr.extend([x * ANGSTROM_TO_BOHR, y * ANGSTROM_TO_BOHR, z * ANGSTROM_TO_BOHR])
    if not symbols:
        raise ProblemValidationError("invalid_problem", "geometry produced no atoms for QCSchema export")
    out: dict[str, Any] = {
        "schema_name": "qcschema_projection_v1",
        "molecule": {
            "symbols": symbols,
            "geometry": coords_bohr,
            "units": "bohr",
            "molecular_charge": float(system["charge"]),
            "molecular_multiplicity": int(system["spin"]) + 1,
            "name": name or system.get("formula") or "kubona-molecule",
        },
        "model": {
            "method": norm["method"]["driver"],
            "basis": norm["method"]["basis"],
        },
        "provenance": {
            "source": "kubona.chemistry.export",
            "geometry_units_in": geom.get("units", "angstrom"),
            "bohr_to_angstrom": BOHR_TO_ANGSTROM,
        },
    }
    if norm["method"].get("active_space"):
        out["active_space"] = norm["method"]["active_space"]
    if energy_hartree is not None:
        if not math.isfinite(float(energy_hartree)):
            raise ProblemValidationError("invalid_problem", "energy_hartree must be finite")
        out["return_result"] = float(energy_hartree)
        out["properties"] = {"return_energy": float(energy_hartree)}
    return out


def dump_json_export(export: dict[str, Any]) -> str:
    return json.dumps(export, sort_keys=True, indent=2, allow_nan=False)



def import_fcidump_content(content: str, *, validate_fci: bool = False) -> dict[str, Any]:
    """Parse FCIDUMP text back into integral metadata and optional FCI energy.

    Refuses empty/malformed content and returns a canonical mask/summary; when
    ``validate_fci`` is true and the orbital space is <= 8, runs an independent
    spin-1 FCI diagonalization from the parsed integrals and returns its energy.
    """
    if not isinstance(content, str) or not content.strip():
        raise ProblemValidationError("invalid_problem", "FCIDUMP content must be non-empty text")
    if len(content.encode("utf-8")) > 4 * 1024 * 1024:
        raise ProblemValidationError("invalid_problem", "FCIDUMP content exceeds 4 MiB cap")
    import os
    from pyscf import ao2mo, fci
    from pyscf.tools import fcidump as pyscf_fcidump

    fd, path_s = tempfile.mkstemp(prefix="kubona_import_", suffix=".FCIDUMP")
    os.close(fd)
    path = Path(path_s)
    try:
        path.write_text(content, encoding="utf-8")
        parsed = pyscf_fcidump.read(str(path), verbose=False)
        norb = int(parsed["NORB"])
        nelec = int(parsed["NELEC"])
        ms2 = int(parsed["MS2"])
        ecore = float(parsed["ECORE"])
        if norb < 1 or norb > 1000 or nelec < 0 or nelec > 2 * norb:
            raise ProblemValidationError("invalid_problem", f"FCIDUMP NORB/NELEC invalid: {norb}/{nelec}")
        out: dict[str, Any] = {
            "format": "fcidump",
            "norb": norb,
            "nelec": nelec,
            "ms2": ms2,
            "ecore": ecore,
            "h1_shape": list(parsed["H1"].shape),
            "h2_shape": list(parsed["H2"].shape),
        }
        if validate_fci:
            if norb > 8:
                raise ProblemValidationError("unsupported_input", f"FCIDUMP FCI validation capped at 8 orbitals, got {norb}")
            h2_4 = ao2mo.restore(1, parsed["H2"], norb)
            e_fci, _ = fci.direct_spin1.kernel(parsed["H1"], h2_4, norb, nelec, ecore=ecore)
            out["fci_energy_hartree"] = float(e_fci)
        return out
    except ProblemValidationError:
        raise
    except Exception as exc:  # noqa: BLE001
        raise ProblemValidationError("invalid_problem", f"FCIDUMP parse failed: {type(exc).__name__}: {exc}") from exc
    finally:
        try:
            path.unlink()
        except OSError:
            pass


def import_qcschema_projection(data: dict[str, Any]) -> dict[str, Any]:
    """Convert a Kubona QCSchema projection back to a canonical ChemistryProblem.

    Accepts only the documented projection schema and Bohr coordinates; returns
    the normalized problem (with explicit atom geometry in Angstrom).
    """
    if not isinstance(data, dict) or data.get("schema_name") != "qcschema_projection_v1":
        raise ProblemValidationError("unsupported_input", "QCSchema import accepts only schema_name=qcschema_projection_v1")
    mol = data.get("molecule")
    if not isinstance(mol, dict):
        raise ProblemValidationError("invalid_problem", "QCSchema molecule object required")
    symbols = mol.get("symbols")
    geom = mol.get("geometry")
    if not isinstance(symbols, list) or not symbols or not isinstance(geom, list) or len(geom) != 3 * len(symbols):
        raise ProblemValidationError("invalid_problem", "QCSchema symbols/geometry length mismatch")
    if str(mol.get("units") or "").lower() != "bohr":
        raise ProblemValidationError("invalid_problem", "QCSchema projection geometry must be in bohr")
    parts = []
    for i, sym in enumerate(symbols):
        x, y, z = (float(geom[3 * i]), float(geom[3 * i + 1]), float(geom[3 * i + 2]))
        if not all(math.isfinite(v) for v in (x, y, z)):
            raise ProblemValidationError("invalid_problem", "QCSchema geometry contains non-finite coordinate")
        parts.append(
            f"{str(sym)} {x * BOHR_TO_ANGSTROM:.10f} {y * BOHR_TO_ANGSTROM:.10f} {z * BOHR_TO_ANGSTROM:.10f}"
        )
    charge = int(round(float(mol.get("molecular_charge", 0.0))))
    mult = int(round(float(mol.get("molecular_multiplicity", 1.0))))
    if mult < 1:
        raise ProblemValidationError("invalid_problem", "QCSchema multiplicity must be >= 1")
    spin = mult - 1
    model = data.get("model") if isinstance(data.get("model"), dict) else {}
    problem = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {
            "formula": str(mol.get("name") or "imported"),
            "charge": charge,
            "spin": spin,
            "geometry": {"format": "atom", "data": "; ".join(parts), "units": "angstrom"},
        },
        "method": {
            "driver": str(model.get("method") or "rhf"),
            "basis": str(model.get("basis") or "sto-3g"),
        },
    }
    if isinstance(data.get("active_space"), dict):
        problem["method"]["active_space"] = data["active_space"]
    return normalize_problem(problem)

__all__ = [
    "build_pyscf_mf",
    "dump_json_export",
    "export_fcidump",
    "export_qcschema_projection",
    "import_fcidump_content",
    "import_qcschema_projection",
    "validate_fcidump_roundtrip",
]
