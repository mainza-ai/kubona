"""Bounded k-point periodic electronic-structure lane (Gaussian-basis PBC DFT/HF).

This is a real periodic k-point Hartree-Fock / Kohn-Sham calculation on a
canonical chemistry problem carrying ``system.periodic.cell`` (3x3 lattice
vectors in Angstrom), ``system.geometry`` (atoms in the cell) and an explicit
k-point mesh. PySCF's PBC Gaussian-basis engine is used; this is **not**
plane-wave DFT, and the output labels the basis kind and periodic limitations
explicitly. No material/pseudopotential database or live hardware spend is
involved.

Caps: closed-shell (spin=0), charge in [-2,2], atom count <= 6, basis in the
shared allowlist, k-point mesh product <= 16, driver ``dft`` (functional
allowlist) or ``rhf``.
"""

from __future__ import annotations

import math
from typing import Any

from .constants import MOLECULAR_BASIS_ALLOWLIST_V1
from .geometry import atom_from_problem
from .problem import ProblemValidationError, normalize_problem, require_supported_periodic_problem
from .provenance import attach_provenance

PBC_DFT_SCHEMA = "kubona.chemistry.pbc_dft/v1"
PBC_FUNCTIONALS = frozenset({"lda,vwn", "pbe", "b3lyp"})
MAX_PBC_ATOMS = 6
MAX_PBC_KPOINT_PRODUCT = 16
MAX_PBC_MESH_AXIS = 6


def _validate_mesh(raw: Any) -> tuple[list[int], int]:
    if raw is None:
        return [1, 1, 1], 1
    mesh_raw = raw.get("mesh") if isinstance(raw, dict) else raw
    if not isinstance(mesh_raw, list) or len(mesh_raw) != 3:
        raise ProblemValidationError("invalid_problem", "periodic.kpoints must be a 3-integer mesh or {mesh:[nx,ny,nz]}")
    mesh: list[int] = []
    for value in mesh_raw:
        if isinstance(value, bool) or not isinstance(value, int) or value < 1 or value > MAX_PBC_MESH_AXIS:
            raise ProblemValidationError(
                "invalid_problem",
                f"periodic k-point mesh entries must be integers in [1,{MAX_PBC_MESH_AXIS}]",
            )
        mesh.append(int(value))
    product = mesh[0] * mesh[1] * mesh[2]
    if product > MAX_PBC_KPOINT_PRODUCT:
        raise ProblemValidationError(
            "invalid_problem",
            f"periodic k-point mesh product {product} exceeds cap {MAX_PBC_KPOINT_PRODUCT}",
        )
    return mesh, product


def _validate_cell(raw: Any) -> list[list[float]]:
    if not isinstance(raw, list) or len(raw) != 3 or any(not isinstance(row, list) or len(row) != 3 for row in raw):
        raise ProblemValidationError("invalid_problem", "periodic.cell must be a 3x3 lattice-vector matrix in Angstrom")
    cell: list[list[float]] = []
    for row in raw:
        out_row: list[float] = []
        for value in row:
            if isinstance(value, bool):
                raise ProblemValidationError("invalid_problem", "periodic.cell entries must be finite numbers")
            try:
                f = float(value)
            except (TypeError, ValueError) as exc:
                raise ProblemValidationError("invalid_problem", "periodic.cell entries must be finite numbers") from exc
            if not math.isfinite(f):
                raise ProblemValidationError("invalid_problem", "periodic.cell entries must be finite")
            out_row.append(f)
        cell.append(out_row)
    import numpy as np
    if abs(float(np.linalg.det(np.asarray(cell, dtype=float)))) < 1e-6:
        raise ProblemValidationError("invalid_problem", "periodic.cell lattice vectors are singular")
    return cell


def run_pbc_dft(spec: dict[str, Any], *, store: Any | None = None) -> dict[str, Any]:
    """Run bounded k-point periodic Gaussian-basis DFT/HF and report the band gap."""
    if not isinstance(spec, dict):
        return {"success": False, "kind": "periodic_pbc_dft",
                "error": "PBC DFT spec must be a JSON object", "error_code": "invalid_problem"}
    try:
        norm = require_supported_periodic_problem(spec)
        basis = str(norm["method"]["basis"])
        if basis not in MOLECULAR_BASIS_ALLOWLIST_V1:
            raise ProblemValidationError("unsupported_basis", f"basis {basis!r} not allowlisted")
        driver = str(norm["method"].get("driver") or "").strip().lower()
        if driver not in ("dft", "rhf"):
            raise ProblemValidationError(
                "unsupported_method",
                f"periodic lane supports driver 'dft' or 'rhf' only, got {driver!r}",
            )
        functional = str(norm["method"].get("functional") or "lda,vwn").strip().lower()
        if driver == "dft" and functional not in PBC_FUNCTIONALS:
            raise ProblemValidationError(
                "unsupported_input",
                f"periodic DFT functional {functional!r} not in allowlist {sorted(PBC_FUNCTIONALS)}",
            )
        spin = int(norm["system"]["spin"])
        charge = int(norm["system"]["charge"])
        if spin != 0:
            raise ProblemValidationError("unsupported_input", "periodic lane currently supports closed-shell spin=0 only")
        if not (-2 <= charge <= 2):
            raise ProblemValidationError("unsupported_input", "periodic lane supports charge in [-2,2]")
        if norm["method"].get("solvent") is not None:
            raise ProblemValidationError("unsupported_input", "periodic lane supports gas-phase periodic cells only")
        periodic = norm["system"].get("periodic")
        if not isinstance(periodic, dict):
            raise ProblemValidationError("invalid_problem", "periodic lane requires system.periodic with a 3x3 cell")
        cell_a = _validate_cell(periodic.get("cell"))
        mesh, kpoint_count = _validate_mesh(periodic.get("kpoints"))
        _, atom = atom_from_problem(norm)
    except ProblemValidationError as exc:
        return {"success": False, "kind": "periodic_pbc_dft", "error": str(exc), "error_code": exc.code}

    try:
        import numpy as np
        from pyscf.pbc import dft as pbc_dft, gto as pbc_gto, scf as pbc_scf
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "periodic_pbc_dft",
                "error": f"PySCF PBC dependencies unavailable: {type(exc).__name__}: {exc}",
                "error_code": "unsupported_method"}

    try:
        cell = pbc_gto.Cell()
        cell.atom = atom
        cell.basis = basis
        cell.a = np.asarray(cell_a, dtype=float)
        cell.unit = "Angstrom"
        cell.charge = int(charge)
        cell.spin = 0
        cell.verbose = 0
        cell.build()
        n_atoms = int(cell.natm)
        if n_atoms < 1 or n_atoms > MAX_PBC_ATOMS:
            return {"success": False, "kind": "periodic_pbc_dft",
                    "error": f"periodic lane supports 1..{MAX_PBC_ATOMS} atoms per cell, got {n_atoms}",
                    "error_code": "unsupported_input"}
        if cell.nelectron <= 0 or cell.nelectron % 2 != 0:
            return {"success": False, "kind": "periodic_pbc_dft",
                    "error": f"closed-shell periodic cell requires positive even electron count, got {cell.nelectron}",
                    "error_code": "unsupported_active_space"}
        nao = int(cell.nao_nr())
        nocc = int(cell.nelectron) // 2
        if nocc < 1 or nocc >= nao:
            return {"success": False, "kind": "periodic_pbc_dft",
                    "error": f"periodic cell has nocc={nocc} and nao={nao}; need both occupied and virtual bands",
                    "error_code": "unsupported_active_space"}
        kpts = cell.make_kpts(mesh)
        if len(kpts) != int(kpoint_count):
            raise RuntimeError(f"k-point mesh produced {len(kpts)} points, expected {kpoint_count}")
    except ProblemValidationError as exc:
        return {"success": False, "kind": "periodic_pbc_dft", "error": str(exc), "error_code": exc.code}
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "periodic_pbc_dft",
                "error": f"periodic cell construction failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}

    try:
        if driver == "dft":
            mf = pbc_dft.KRKS(cell, kpts)
            mf.xc = functional
            method_label = f"k-point periodic Gaussian-basis Kohn-Sham DFT ({functional}, {basis})"
            evidence_class = "periodic_kpoint_dft"
        else:
            mf = pbc_scf.KRHF(cell, kpts)
            method_label = f"k-point periodic Gaussian-basis Hartree-Fock ({basis})"
            evidence_class = "periodic_kpoint_hf"
        mf.conv_tol = 1e-8
        mf.max_cycle = 100
        mf.verbose = 0
        mf.kernel()
        if not mf.converged:
            return {"success": False, "kind": "periodic_pbc_dft",
                    "error": "periodic SCF did not converge", "error_code": "numerical_error"}
        mo_energy = np.asarray(mf.mo_energy, dtype=float)
        if mo_energy.ndim != 2 or mo_energy.shape[0] != int(kpoint_count) or mo_energy.shape[1] < nocc + 1:
            raise ValueError(f"unexpected mo_energy shape {mo_energy.shape}")
        homo_k = np.max(mo_energy[:, :nocc], axis=1)
        lumo_k = np.min(mo_energy[:, nocc:], axis=1)
        homo = float(np.max(homo_k))
        lumo = float(np.min(lumo_k))
        gap = lumo - homo
        direct_gaps = lumo_k - homo_k
        direct_gap = float(np.min(direct_gaps))
        total_energy = float(mf.e_tot)
        scaled_kpts = np.asarray(cell.get_scaled_kpts(kpts), dtype=float)
        if not (math.isfinite(total_energy) and math.isfinite(gap) and math.isfinite(direct_gap)):
            raise ValueError("non-finite periodic energy or gap")
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "periodic_pbc_dft",
                "error": f"periodic SCF/band analysis failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}

    kpoint_rows = []
    for idx in range(int(kpoint_count)):
        kpoint_rows.append({
            "index": int(idx),
            "scaled_kpoint": [round(float(x), 8) for x in scaled_kpts[idx]],
            "homo_hartree": float(homo_k[idx]),
            "lumo_hartree": float(lumo_k[idx]),
            "direct_gap_hartree": float(direct_gaps[idx]),
            "direct_gap_ev": float(direct_gaps[idx] * 27.211386245988),
        })
    out: dict[str, Any] = {
        "success": True,
        "kind": "periodic_pbc_dft",
        "result_version": "experiment-result-v1",
        "schema_version": PBC_DFT_SCHEMA,
        "molecule": norm["system"].get("formula") or "periodic_cell",
        "atom": atom,
        "basis": basis,
        "driver": driver,
        "functional": functional if driver == "dft" else None,
        "charge": int(charge),
        "spin": 0,
        "n_atoms": n_atoms,
        "n_electrons": int(cell.nelectron),
        "n_occupied_spatial": nocc,
        "n_orbitals": nao,
        "cell_vectors_angstrom": [[round(float(x), 10) for x in row] for row in cell_a],
        "kpoints_mesh": [int(x) for x in mesh],
        "n_kpoints": int(kpoint_count),
        "basis_kind": "atom_centered_gaussian",
        "plane_wave": False,
        "converged": True,
        "total_energy_hartree": total_energy,
        "band_gap_hartree": float(gap),
        "band_gap_ev": float(gap * 27.211386245988),
        "direct_band_gap_hartree": float(direct_gap),
        "direct_band_gap_ev": float(direct_gap * 27.211386245988),
        "gap_type": "indirect" if gap - direct_gap > 1e-6 else "direct",
        "homo_hartree": homo,
        "lumo_hartree": lumo,
        "kpoint_bands": kpoint_rows,
        "method": method_label,
        "measured": False,
        "simulated": False,
        "hardware": False,
        "claimable": False,
        "evidence_class": evidence_class,
        "limitations": (
            "Bounded k-point periodic Gaussian-basis DFT/HF on one cell (<=6 atoms, <=16 k-points, "
            "closed-shell, shared basis allowlist). This is NOT plane-wave DFT and uses no "
            "pseudopotential/material database; finite k-mesh band gaps are model values without "
            "k-point convergence extrapolation. No hardware/QPU claim."
        ),
        "error_message": "",
    }
    try:
        normalized = normalize_problem(spec)
        return attach_provenance(
            out, normalized, store=store,
            payloads={"pbc_summary": {
                "driver": driver, "functional": out["functional"],
                "cell_vectors_angstrom": out["cell_vectors_angstrom"],
                "kpoints_mesh": out["kpoints_mesh"],
                "basis_kind": out["basis_kind"], "plane_wave": False,
                "band_gap_hartree": out["band_gap_hartree"],
                "direct_band_gap_hartree": out["direct_band_gap_hartree"],
                "total_energy_hartree": total_energy,
            }},
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "periodic_pbc_dft",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal")}


__all__ = [
    "PBC_DFT_SCHEMA", "PBC_FUNCTIONALS", "MAX_PBC_ATOMS",
    "MAX_PBC_MESH_AXIS", "MAX_PBC_KPOINT_PRODUCT", "run_pbc_dft",
]
