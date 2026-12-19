"""Bounded non-relativistic GIAO-RHF nuclear magnetic shielding (NMR) lane.

Computes the nuclear magnetic shielding tensor for every atom of a small
closed-shell gas-phase molecule at the specified basis using gauge-including
atomic orbitals (GIAO) and coupled-perturbed Hartree-Fock (CPHF). Shielding is
reported in ppm (parts per million, sigma = (d^2 E)/(dB d mu_N)); the raw
antisymmetric tensor, isotropic mean, and symmetric-part principal values are
all reported without converting to chemical shifts against a reference.

The formulation follows the standard PySCF properties GIAO-RHF shielding
algorithm (PySCF Developers, Apache-2.0; Olsen et al., Theor. Chem. Acc. 90,
421 (1995)). Bounds: closed-shell (spin=0), <=4 atoms, <=20 AOs, gas phase
only (PCM-NMR and relativistic DHF are not implemented), allowlisted molecular
basis, charge in [-2,2]. This is a finite-basis classical property prediction,
not an experimental spectrum or hardware result.
"""

from __future__ import annotations

import math
from typing import Any

from .challenger import resolve_solvent
from .constants import MOLECULAR_BASIS_ALLOWLIST_V1
from .geometry import atom_from_problem
from .problem import ProblemValidationError, require_supported_problem
from .provenance import attach_provenance

NMR_SCHEMA = "kubona.chemistry.nmr_shielding/v1"
MAX_NMR_ATOMS = 4
MAX_NMR_AO = 20


def _dia(mol: Any, mf: Any, dm0: Any, shielding_nuc: list[int]) -> Any:
    import numpy as np

    msc_dia = []
    for atm_id in shielding_nuc:
        with mol.with_rinv_origin(mol.atom_coord(atm_id)):
            h11 = mol.intor("int1e_giao_a11part", comp=9)
            e11 = np.einsum("xij,ij->x", h11, dm0).reshape(3, 3)
            e11 = e11 - np.eye(3) * e11.trace()
            h11 = mol.intor("int1e_a01gp", comp=9)
            e11 += np.einsum("xij,ij->x", h11, dm0).reshape(3, 3)
        msc_dia.append(e11)
    return np.asarray(msc_dia, dtype=float).reshape(-1, 3, 3)


def _get_jk(mol: Any, dm0: Any) -> tuple[Any, Any]:
    import numpy as np
    from pyscf.scf import _vhf

    intor = mol._add_suffix("int2e_ig1")
    vj, vk = _vhf.direct_mapdm(
        intor, "a4ij", ("lk->s1ij", "jk->s1il"), dm0, 3,
        mol._atm, mol._bas, mol._env,
    )
    if vk is not None:
        vk = vk - np.swapaxes(vk, -1, -2)
    return -vj, -vk


def _make_h10giao(mol: Any, dm0: Any) -> Any:
    vj, vk = _get_jk(mol, dm0)
    h1 = vj - 0.5 * vk
    # Im[<g mu|H|g nu>] = -i * (gnuc + gkin); anti-symmetric nuclear term.
    h1 = h1 - mol.intor_asymmetric("int1e_ignuc", 3)
    if mol.has_ecp():
        h1 = h1 - mol.intor_asymmetric("ECPscalar_ignuc", 3)
    h1 = h1 - mol.intor("int1e_igkin", 3)
    return h1


def _make_h10(mol: Any, dm0: Any) -> Any:
    return -0.5 * mol.intor("int1e_giao_irjxp", 3) + _make_h10giao(mol, dm0)


def _make_s10(mol: Any) -> Any:
    return -mol.intor_asymmetric("int1e_igovlp", 3)


def _solve_mo1(mf: Any, mol: Any, h1_ao: Any, s1_ao: Any) -> tuple[Any, float]:
    import numpy as np
    from pyscf.scf import cphf

    mo_coeff = np.asarray(mf.mo_coeff, dtype=complex)
    mo_energy = np.asarray(mf.mo_energy, dtype=float)
    mo_occ = np.asarray(mf.mo_occ, dtype=float)
    occidx = mo_occ > 0.0
    orbo = mo_coeff[:, occidx]
    nocc = int(orbo.shape[1])
    nao, nmo = mo_coeff.shape
    h1 = np.einsum("xpq,pi,qj->xij", h1_ao, mo_coeff.conj(), orbo)
    s1 = np.einsum("xpq,pi,qj->xij", s1_ao, mo_coeff.conj(), orbo)

    vresp = mf.gen_response(singlet=True, hermi=2)

    def vind(x: Any) -> Any:
        x = np.asarray(x).reshape(-1, nmo, nocc)
        dms = []
        for xi in x:
            d1 = mo_coeff @ (xi * 2.0) @ orbo.T.conj()
            dms.append(d1 - d1.T.conj())
        v1 = np.asarray(vresp(np.asarray(dms)), dtype=complex)
        v1mo = np.einsum("xpq,pi,qj->xij", v1, mo_coeff.conj(), orbo)
        return v1mo.ravel()

    mo10, _mo_e10 = cphf.solve(
        vind, mo_energy, mo_occ, h1, s1, max_cycle=50, tol=1e-9, verbose=0,
    )
    mo10 = np.asarray(mo10, dtype=complex).reshape(3, nmo, nocc)
    viridx = ~occidx
    e_i = mo_energy[occidx]
    e_a = mo_energy[viridx]
    v1 = vind(mo10.ravel()).reshape(3, nmo, nocc)
    hs = h1 - s1 * e_i[None, None, :] + v1
    res_vir = hs[:, viridx, :] + mo10[:, viridx, :] * (e_a[:, None] - e_i)[None, :, :]
    res_occ = mo10[:, occidx, :] + 0.5 * s1[:, occidx, :]
    residual = float(max(np.max(np.abs(res_vir)), np.max(np.abs(res_occ))))
    return mo10, residual


def _para(mol: Any, mf: Any, mo10: Any, shielding_nuc: list[int]) -> Any:
    import numpy as np
    from functools import reduce

    mo_coeff = np.asarray(mf.mo_coeff, dtype=complex)
    mo_occ = np.asarray(mf.mo_occ, dtype=float)
    occidx = mo_occ > 0.0
    viridx = mo_occ == 0.0
    orbo = mo_coeff[:, occidx]
    orbv = mo_coeff[:, viridx]
    nao = mo_coeff.shape[0]
    mo10 = np.asarray(mo10, dtype=complex).reshape(3, nao, int(orbo.shape[1]))
    dm10_oo = np.asarray([reduce(np.dot, (orbo, x[occidx] * 2.0, orbo.T.conj())) for x in mo10])
    dm10_vo = np.asarray([reduce(np.dot, (orbv, x[viridx] * 2.0, orbo.T.conj())) for x in mo10])
    para = np.empty((len(shielding_nuc), 3, 3), dtype=float)
    for n, atm_id in enumerate(shielding_nuc):
        with mol.with_rinv_origin(mol.atom_coord(atm_id)):
            h01i = np.asarray(mol.intor_asymmetric("int1e_prinvxp", 3), dtype=float)
        occ_part = np.einsum("xji,yij->xy", dm10_oo, h01i) * 2.0
        vir_part = np.einsum("xji,yij->xy", dm10_vo, h01i) * 2.0
        para[n] = np.real(occ_part + vir_part)
    return para


def run_nmr_shielding(spec: dict[str, Any], *, store: Any | None = None) -> dict[str, Any]:
    """Run bounded GIAO-RHF nuclear magnetic shielding for a small molecule."""
    if not isinstance(spec, dict):
        return {"success": False, "kind": "chemistry_nmr",
                "error": "NMR spec must be a JSON object", "error_code": "invalid_problem"}
    try:
        norm = require_supported_problem(spec)
        basis = norm["method"]["basis"]
        if basis not in MOLECULAR_BASIS_ALLOWLIST_V1:
            raise ProblemValidationError("unsupported_basis", f"basis {basis!r} not allowlisted")
        charge = int(norm["system"]["charge"])
        spin = int(norm["system"]["spin"])
        if not (-2 <= charge <= 2):
            raise ProblemValidationError("unsupported_input", "NMR shielding supports charge in [-2,2]")
        if spin != 0:
            raise ProblemValidationError("unsupported_input", "NMR shielding currently supports closed-shell spin=0 RHF only")
        raw_solvent = spec.get("solvent") if spec.get("solvent") is not None else norm["method"].get("solvent")
        solvent = resolve_solvent(raw_solvent)
        if solvent is not None:
            raise ProblemValidationError("unsupported_input", "PCM-NMR shielding is not implemented; gas-phase only")
        _, atom = atom_from_problem(norm)
    except ProblemValidationError as exc:
        return {"success": False, "kind": "chemistry_nmr", "error": str(exc), "error_code": exc.code}

    try:
        import numpy as np
        from pyscf import gto, scf
        from pyscf.data import nist
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_nmr",
                "error": f"NMR dependencies unavailable: {type(exc).__name__}: {exc}",
                "error_code": "unsupported_method"}

    try:
        mol = gto.M(atom=atom, basis=basis, charge=charge, spin=0, verbose=0)
        natm = int(mol.natm)
        if not (1 <= natm <= MAX_NMR_ATOMS):
            raise ProblemValidationError("unsupported_input", f"NMR shielding supports 1..{MAX_NMR_ATOMS} atoms, got {natm}")
        nao = int(mol.nao_nr())
        if nao > MAX_NMR_AO:
            raise ProblemValidationError("unsupported_input", f"NMR shielding caps AO basis at {MAX_NMR_AO} (got {nao})")
        mf = scf.RHF(mol)
        mf.conv_tol = 1e-10
        mf.max_cycle = 200
        mf.kernel()
        if not mf.converged:
            raise RuntimeError("reference RHF did not converge")
        dm0 = np.asarray(mf.make_rdm1(), dtype=float)
        shielding_nuc = list(range(natm))
        dia = _dia(mol, mf, dm0, shielding_nuc)
        h10 = _make_h10(mol, dm0)
        s10 = _make_s10(mol)
        mo10, cphf_residual = _solve_mo1(mf, mol, h10, s10)
        if not math.isfinite(cphf_residual) or cphf_residual > 1e-5:
            raise RuntimeError(f"CPHF response residual {cphf_residual:.3e} exceeds 1e-5")
        para = _para(mol, mf, mo10, shielding_nuc)
    except ProblemValidationError as exc:
        return {"success": False, "kind": "chemistry_nmr", "error": str(exc), "error_code": exc.code}
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_nmr",
                "error": f"NMR shielding failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}

    unit_ppm = float(nist.ALPHA ** 2 * 1e6)
    dia_ppm = dia * unit_ppm
    para_ppm = para * unit_ppm
    total_ppm = dia_ppm + para_ppm
    atoms_out: list[dict[str, Any]] = []
    for idx in range(natm):
        tensor = np.asarray(total_ppm[idx], dtype=float)
        sym = 0.5 * (tensor + tensor.T)
        principal = np.linalg.eigvalsh(sym)
        iso = float(np.trace(tensor) / 3.0)
        dia_iso = float(np.trace(dia_ppm[idx]) / 3.0)
        para_iso = float(np.trace(para_ppm[idx]) / 3.0)
        atoms_out.append({
            "atom_index": idx,
            "symbol": str(mol.atom_symbol(idx)),
            "coord_bohr": [float(x) for x in mol.atom_coord(idx)],
            "shielding_tensor_ppm": [[float(v) for v in row] for row in tensor],
            "isotropic_shielding_ppm": iso,
            "diamagnetic_isotropic_ppm": dia_iso,
            "paramagnetic_isotropic_ppm": para_iso,
            "principal_values_ppm": [float(x) for x in principal],
            "span_ppm": float(principal[-1] - principal[0]),
            "anisotropy_ppm": float(principal[-1] - 0.5 * (principal[-2] + principal[0])),
        })
    out: dict[str, Any] = {
        "success": True,
        "kind": "chemistry_nmr",
        "result_version": "experiment-result-v1",
        "schema_version": NMR_SCHEMA,
        "molecule": norm["system"].get("formula") or "custom",
        "atom": atom,
        "basis": basis,
        "charge": charge,
        "spin": 0,
        "n_atoms": natm,
        "n_ao": nao,
        "environment_model": "gas_phase",
        "cphf_converged": True,
        "cphf_residual": float(cphf_residual),
        "cphf_max_cycle": 50,
        "cphf_tolerance": 1e-9,
        "shielding_unit": "ppm",
        "gauge": "GIAO",
        "method": f"GIAO-RHF nuclear magnetic shielding (non-relativistic, gas phase, {basis})",
        "atoms": atoms_out,
        "shielding_isotropic_ppm": [a["isotropic_shielding_ppm"] for a in atoms_out],
        "shielding_tensors_ppm": [a["shielding_tensor_ppm"] for a in atoms_out],
        "measured": False,
        "simulated": False,
        "hardware": False,
        "claimable": False,
        "evidence_class": "nmr_shielding_giao_rhf",
        "limitations": (
            "Bounded non-relativistic gas-phase GIAO-RHF nuclear magnetic shielding for closed-shell "
            "molecules (<=4 atoms, <=20 AOs) in the stated basis with CPHF response. No vibrational, "
            "temperature, relativistic, electron-correlation, explicit-solvent or PCM contributions; "
            "absolute shielding is not converted to a chemical shift and is not an experimental spectrum "
            "or hardware result."
        ),
        "execution_time_ms": 0.0,
        "error_message": "",
    }
    try:
        return attach_provenance(
            out, norm, store=store,
            payloads={"nmr_summary": {
                "basis": basis, "gauge": "GIAO", "cphf_converged": True,
                "cphf_residual": float(cphf_residual),
                "isotropic_shielding_ppm": out["shielding_isotropic_ppm"],
                "shielding_tensors_ppm": out["shielding_tensors_ppm"],
            }},
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "chemistry_nmr",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal")}


__all__ = ["NMR_SCHEMA", "MAX_NMR_ATOMS", "MAX_NMR_AO", "run_nmr_shielding"]
