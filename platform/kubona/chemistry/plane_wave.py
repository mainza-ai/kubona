"""Bounded plane-wave Kohn-Sham DFT solver with periodic Ewald total energy.

Real plane-wave basis Kohn-Sham solver in atomic units on a caller-supplied
periodic cell, with:

  * arbitrary 3x3 lattice vectors (Angstrom input) and fractional atomic
    positions (atoms capped at 4, cells capped at 8192 FFT points),
  * Monkhorst-Pack-centered k-point mesh (product <= 8),
  * local pseudopotentials: Ashcroft empty-core Coulomb (charge Z and core
    radius r_c in Bohr) or short-range Gaussian wells (depth in Hartree, width
    sigma in Bohr); no external pseudopotential database is bundled,
  * optional caller-supplied nonlocal Gaussian Kleinman-Bylander-type
    separable projectors `sum_I D_p sum_m |beta_{plm}(r-R_I)><beta_{plm}(r-R_I)|`
    for angular momentum l=0..3 (normalized real solid harmonics s/p/d/f;
    `nonlocal_pseudopotential` with explicit coefficient, width and
    `angular_momentum`; <=16 atomic projectors; l>=4 and built-in elemental
    databases not supported),
  * Hartree potential on a periodic FFT grid and LDA exchange-correlation
    (Slater exchange + Perdew-Zunger correlation),
  * self-consistent field iteration with linear density mixing, fixed integer
    occupations or optional Fermi-Dirac smearing (closed-shell or collinear
    spin-polarized LSDA), and indirect/direct band-gap reporting at each
    k-point (metallic gaps reported as null under fractional occupations),
  * for neutral cells (``n_electrons == sum(atom charges)``) the total energy
    functional is evaluated from kinetic, Hartree, XC, local external and
    periodic Ewald ion-ion terms, with Mermin free energy
    ``F = E - k_B T S`` under Fermi-Dirac smearing.

Non-neutral cells keep total/free energy explicitly ``None`` with a
``total_energy_refusal`` reason instead of inventing an ambiguous jellium
background convention. Higher-angular-momentum (l>=4) projectors, a curated
elemental pseudopotential database and plane-wave cutoff extrapolation are not
implemented; no hardware/QPU claim is made.
"""

from __future__ import annotations

import math
from typing import Any

from .units import ANGSTROM_TO_BOHR
from .provenance import attach_provenance

PLANE_WAVE_SCHEMA = "kubona.chemistry.plane_wave_dft/v1"
MAX_PW_ATOMS = 4
MAX_PW_KPOINTS = 8
MAX_PW_PLANE_WAVES = 192
MAX_PW_FFT_GRID = 8192
MAX_PW_ECUT = 40.0
MAX_PW_CHARGE = 4
MAX_PW_SMEARING_HARTREE = 1.0
PW_HARTREE_TO_EV = 27.211386245988
_BOHR_PER_ANGSTROM = ANGSTROM_TO_BOHR


class PlaneWaveError(ValueError):
    def __init__(self, code: str, message: str):
        self.code = code
        super().__init__(f"{code}: {message}")

MAX_NONLOCAL_ANGULAR_MOMENTUM = 3

# Real solid-harmonic polynomial bases in monomial form (exponents (ix,iy,iz)
# -> coefficient), one complete orthonormal set per l after Gaussian
# normalization.  These are the standard cubic harmonics; tests verify
# orthonormality under the isotropic Gaussian inner product.
_NONLOCAL_HARMONICS: dict[int, list[tuple[str, dict[tuple[int, int, int], float]]]] = {
    0: [("s", {(0, 0, 0): 1.0})],
    1: [
        ("px", {(1, 0, 0): 1.0}),
        ("py", {(0, 1, 0): 1.0}),
        ("pz", {(0, 0, 1): 1.0}),
    ],
    2: [
        ("dxy", {(1, 1, 0): 1.0}),
        ("dyz", {(0, 1, 1): 1.0}),
        ("dxz", {(1, 0, 1): 1.0}),
        ("dx2-y2", {(2, 0, 0): 1.0, (0, 2, 0): -1.0}),
        ("d3z2-r2", {(0, 0, 2): 2.0, (2, 0, 0): -1.0, (0, 2, 0): -1.0}),
    ],
    3: [
        ("fx3", {(3, 0, 0): 2.0, (1, 2, 0): -3.0, (1, 0, 2): -3.0}),
        ("fy3", {(0, 3, 0): 2.0, (2, 1, 0): -3.0, (0, 1, 2): -3.0}),
        ("fz3", {(0, 0, 3): 2.0, (2, 0, 1): -3.0, (0, 2, 1): -3.0}),
        ("fxyz", {(1, 1, 1): 1.0}),
        ("fx(y2-z2)", {(1, 2, 0): 1.0, (1, 0, 2): -1.0}),
        ("fy(z2-x2)", {(0, 1, 2): 1.0, (2, 1, 0): -1.0}),
        ("fz(x2-y2)", {(2, 0, 1): 1.0, (0, 2, 1): -1.0}),
    ],
}


def _gaussian_moment_integral(exponents: tuple[int, int, int], sigma: float) -> float:
    """Exact product Gaussian moment integral over R^3 for exp(-r^2/sigma^2)."""
    value = 1.0
    for n in exponents:
        if n % 2 != 0:
            return 0.0
        value *= float(sigma) ** (n + 1) * math.gamma((n + 1) / 2.0)
    return value


def _normalized_solid_harmonic(
    angular_momentum: int,
    harmonic_index: int,
    sigma: float,
) -> tuple[str, list[tuple[tuple[int, int, int], float]]]:
    """Return name and normalized monomial coefficients for one real harmonic."""
    components = _NONLOCAL_HARMONICS[int(angular_momentum)]
    name, poly = components[int(harmonic_index)]
    norm2 = 0.0
    items = list(poly.items())
    for e1, c1 in items:
        for e2, c2 in items:
            combined = (e1[0] + e2[0], e1[1] + e2[1], e1[2] + e2[2])
            norm2 += float(c1) * float(c2) * _gaussian_moment_integral(combined, sigma)
    if not math.isfinite(norm2) or norm2 <= 0.0:
        raise PlaneWaveError("numerical_error", "nonlocal solid-harmonic normalization is invalid")
    scale = 1.0 / math.sqrt(norm2)
    return name, [(e, float(c) * scale) for e, c in items]


def _finite(value: Any, name: str) -> float:
    if isinstance(value, bool):
        raise PlaneWaveError("invalid_problem", f"{name} must be numeric")
    try:
        f = float(value)
    except (TypeError, ValueError) as exc:
        raise PlaneWaveError("invalid_problem", f"{name} must be numeric") from exc
    if not math.isfinite(f):
        raise PlaneWaveError("invalid_problem", f"{name} must be finite")
    return f


def _parse_spec(spec: dict[str, Any]) -> dict[str, Any]:
    import numpy as np

    if not isinstance(spec, dict):
        raise PlaneWaveError("invalid_problem", "plane-wave spec must be a JSON object")
    raw_cell = spec.get("cell_angstrom", spec.get("cell"))
    if not isinstance(raw_cell, list) or len(raw_cell) != 3 or any(
        not isinstance(row, list) or len(row) != 3 for row in raw_cell
    ):
        raise PlaneWaveError("invalid_problem", "cell_angstrom must be a 3x3 matrix in Angstrom")
    cell_ang = np.asarray(
        [[_finite(v, "cell_angstrom") for v in row] for row in raw_cell], dtype=float,
    )
    det = float(np.linalg.det(cell_ang))
    if abs(det) <= 1e-8:
        raise PlaneWaveError("invalid_problem", "cell_angstrom lattice vectors are singular")
    cell_bohr = cell_ang * _BOHR_PER_ANGSTROM
    volume = abs(float(np.linalg.det(cell_bohr)))
    if volume <= 1e-8:
        raise PlaneWaveError("invalid_problem", "cell volume is non-positive")
    raw_atoms = spec.get("atoms")
    if not isinstance(raw_atoms, list) or not raw_atoms or len(raw_atoms) > MAX_PW_ATOMS:
        raise PlaneWaveError("invalid_problem", f"atoms must be a list of 1..{MAX_PW_ATOMS} objects")
    atoms = []
    for idx, item in enumerate(raw_atoms):
        if not isinstance(item, dict):
            raise PlaneWaveError("invalid_problem", f"atoms[{idx}] must be an object")
        raw_charge = item.get("charge")
        if isinstance(raw_charge, bool) or not isinstance(raw_charge, int) \
                or raw_charge < 1 or raw_charge > MAX_PW_CHARGE:
            raise PlaneWaveError("invalid_problem", f"atoms[{idx}].charge must be an integer in [1,{MAX_PW_CHARGE}]")
        frac = item.get("fractional")
        if not isinstance(frac, list) or len(frac) != 3:
            raise PlaneWaveError("invalid_problem", f"atoms[{idx}].fractional must be a 3-vector")
        frac_v = [_finite(v, f"atoms[{idx}].fractional") for v in frac]
        rc_raw = item.get("core_radius_bohr")
        rc = _finite(rc_raw, f"atoms[{idx}].core_radius_bohr") if rc_raw is not None else None
        if rc is not None and not (0.0 <= rc <= 8.0):
            raise PlaneWaveError("invalid_problem", f"atoms[{idx}].core_radius_bohr must be in [0,8]")
        atoms.append({
            "charge": int(raw_charge),
            "fractional": frac_v,
            "symbol": str(item.get("symbol") or f"Z{raw_charge}"),
            "core_radius_bohr": rc,
            "cartesian_bohr": (np.asarray(frac_v, dtype=float) @ cell_bohr).tolist(),
        })
    mesh_raw = spec.get("kpoints_mesh", [1, 1, 1])
    if not isinstance(mesh_raw, list) or len(mesh_raw) != 3 or any(
        isinstance(x, bool) or not isinstance(x, int) or x < 1 or x > 4 for x in mesh_raw
    ):
        raise PlaneWaveError("invalid_problem", "kpoints_mesh must be three integers in [1,4]")
    nk = int(mesh_raw[0]) * int(mesh_raw[1]) * int(mesh_raw[2])
    if nk > MAX_PW_KPOINTS:
        raise PlaneWaveError("resource_constraint", f"k-point mesh product {nk} exceeds cap {MAX_PW_KPOINTS}")
    cutoff = _finite(spec.get("cutoff_hartree"), "cutoff_hartree")
    if not (0.5 <= cutoff <= MAX_PW_ECUT):
        raise PlaneWaveError("invalid_problem", f"cutoff_hartree must be in [0.5,{MAX_PW_ECUT}]")
    pp_raw = spec.get("pseudopotential") or {"model": "empty_core"}
    if not isinstance(pp_raw, dict):
        raise PlaneWaveError("invalid_problem", "pseudopotential must be an object")
    model = str(pp_raw.get("model") or "empty_core").strip().lower()
    if model in ("emptycore",):
        model = "empty_core"
    if model not in ("empty_core", "gaussian"):
        raise PlaneWaveError("invalid_problem", "pseudopotential.model must be empty_core or gaussian")
    pp: dict[str, Any] = {"model": model}
    if model == "empty_core":
        default_rc = pp_raw.get("core_radius_bohr_default")
        default_rc_f = _finite(default_rc, "pseudopotential.core_radius_bohr_default") if default_rc is not None else 1.0
        if not (0.0 <= default_rc_f <= 8.0):
            raise PlaneWaveError("invalid_problem", "core_radius_bohr_default must be in [0,8]")
        pp["core_radius_bohr_default"] = default_rc_f
        for idx, a in enumerate(atoms):
            if a["core_radius_bohr"] is None:
                a["core_radius_bohr"] = default_rc_f
    else:
        depth = _finite(pp_raw.get("depth_hartree", 1.0), "pseudopotential.depth_hartree")
        sigma = _finite(pp_raw.get("sigma_bohr", 0.8), "pseudopotential.sigma_bohr")
        if not (0.0 < depth <= 50.0):
            raise PlaneWaveError("invalid_problem", "pseudopotential.depth_hartree must be in (0,50]")
        if not (0.05 <= sigma <= 5.0):
            raise PlaneWaveError("invalid_problem", "pseudopotential.sigma_bohr must be in [0.05,5]")
        pp["depth_hartree"] = depth
        pp["sigma_bohr"] = sigma
    raw_nl = spec.get("nonlocal_pseudopotential")
    nl_projectors: list[dict[str, Any]] = []
    nl_spec: dict[str, Any] | None = None
    if raw_nl is not None:
        if not isinstance(raw_nl, dict):
            raise PlaneWaveError("invalid_problem", "nonlocal_pseudopotential must be an object")
        unknown_nl = sorted(set(raw_nl) - {"projectors", "atom_indices"})
        if unknown_nl:
            raise PlaneWaveError("invalid_problem", f"nonlocal_pseudopotential has unknown keys {unknown_nl}")
        raw_proj = raw_nl.get("projectors")
        if not isinstance(raw_proj, list) or not raw_proj or len(raw_proj) > 4:
            raise PlaneWaveError("invalid_problem", "nonlocal_pseudopotential.projectors must be a list of 1..4 objects")
        parsed_proj: list[dict[str, Any]] = []
        for idx, item in enumerate(raw_proj):
            if not isinstance(item, dict):
                raise PlaneWaveError("invalid_problem", f"nonlocal_pseudopotential.projectors[{idx}] must be an object")
            unknown_p = sorted(set(item) - {"coefficient_hartree", "width_bohr", "angular_momentum"})
            if unknown_p:
                raise PlaneWaveError("invalid_problem", f"nonlocal_pseudopotential.projectors[{idx}] has unknown keys {unknown_p}")
            coeff = _finite(item.get("coefficient_hartree"), f"nonlocal_pseudopotential.projectors[{idx}].coefficient_hartree")
            if not (-50.0 <= coeff <= 50.0):
                raise PlaneWaveError("invalid_problem", "nonlocal projector coefficient must be in [-50,50] Hartree")
            width = _finite(item.get("width_bohr", 0.8), f"nonlocal_pseudopotential.projectors[{idx}].width_bohr")
            if not (0.1 <= width <= 5.0):
                raise PlaneWaveError("invalid_problem", "nonlocal projector width_bohr must be in [0.1,5]")
            raw_l = item.get("angular_momentum", 0)
            if isinstance(raw_l, bool) or not isinstance(raw_l, int):
                raise PlaneWaveError("invalid_problem", "nonlocal projector angular_momentum must be an integer in [0,3]")
            if raw_l < 0:
                raise PlaneWaveError("invalid_problem", "nonlocal projector angular_momentum must be in [0,3]")
            if raw_l > MAX_NONLOCAL_ANGULAR_MOMENTUM:
                raise PlaneWaveError(
                    "unsupported_method",
                    f"nonlocal projector angular_momentum={raw_l} is not implemented (supported l=0..{MAX_NONLOCAL_ANGULAR_MOMENTUM})",
                )
            parsed_proj.append({
                "coefficient_hartree": float(coeff),
                "width_bohr": float(width),
                "angular_momentum": int(raw_l),
            })
        raw_atom_indices = raw_nl.get("atom_indices")
        if raw_atom_indices is None:
            atom_indices = list(range(len(atoms)))
        else:
            if (not isinstance(raw_atom_indices, list) or not raw_atom_indices
                    or any(isinstance(x, bool) or not isinstance(x, int) or x < 0 or x >= len(atoms)
                           for x in raw_atom_indices)
                    or len(set(raw_atom_indices)) != len(raw_atom_indices)):
                raise PlaneWaveError("invalid_problem", "nonlocal_pseudopotential.atom_indices must be unique valid atom indices")
            atom_indices = [int(x) for x in raw_atom_indices]
        component_count = sum(len(_NONLOCAL_HARMONICS[p["angular_momentum"]]) for p in parsed_proj)
        if len(atom_indices) * component_count > 16:
            raise PlaneWaveError("resource_constraint", "nonlocal pseudopotential exceeds 16 atomic projectors")
        for ai in atom_indices:
            for proj in parsed_proj:
                l_val = int(proj["angular_momentum"])
                for harmonic_index, (harmonic_name, _poly) in enumerate(_NONLOCAL_HARMONICS[l_val]):
                    nl_projectors.append({
                        "atom_index": int(ai),
                        "coefficient_hartree": float(proj["coefficient_hartree"]),
                        "width_bohr": float(proj["width_bohr"]),
                        "angular_momentum": l_val,
                        "harmonic_index": int(harmonic_index),
                        "harmonic": harmonic_name,
                    })
        all_s_wave = all(int(p["angular_momentum"]) == 0 for p in parsed_proj)
        nl_spec = {
            "projectors": parsed_proj,
            "atom_indices": atom_indices,
            "form": ("normalized_s_wave_gaussian_separable" if all_s_wave
                     else "normalized_solid_harmonic_gaussian_separable"),
            "angular_momenta": sorted({int(p["angular_momentum"]) for p in parsed_proj}),
            "total_projectors": len(nl_projectors),
            "components": nl_projectors,
        }
    raw_ne = spec.get("n_electrons")
    if raw_ne is None:
        if model == "gaussian":
            raise PlaneWaveError("invalid_problem", "gaussian pseudopotential requires explicit n_electrons")
        raw_ne = sum(int(a["charge"]) for a in atoms)
    if isinstance(raw_ne, bool) or not isinstance(raw_ne, int) or raw_ne < 1 or raw_ne > 2 * MAX_PW_PLANE_WAVES:
        raise PlaneWaveError("invalid_problem", "n_electrons must be a positive integer")
    raw_spin = spec.get("spin", 0)
    if isinstance(raw_spin, bool) or not isinstance(raw_spin, int) or raw_spin < 0 or raw_spin > 4:
        raise PlaneWaveError("invalid_problem", "spin (2S) must be an integer in [0,4]")
    if raw_spin > raw_ne or (raw_ne - raw_spin) % 2 != 0:
        raise PlaneWaveError("unsupported_input",
                             "n_electrons and spin must satisfy 2S <= N and matching parity")
    n_alpha = (int(raw_ne) + int(raw_spin)) // 2
    n_beta = (int(raw_ne) - int(raw_spin)) // 2
    max_iter = spec.get("max_iterations", 40)
    if isinstance(max_iter, bool) or not isinstance(max_iter, int) or not (2 <= max_iter <= 80):
        raise PlaneWaveError("invalid_problem", "max_iterations must be an integer in [2,80]")
    mixing = _finite(spec.get("mixing", 0.35), "mixing")
    if not (0.05 <= mixing <= 0.9):
        raise PlaneWaveError("invalid_problem", "mixing must be in [0.05,0.9]")
    tol = _finite(spec.get("tolerance", 1e-5), "tolerance")
    if not (1e-10 <= tol <= 1e-3):
        raise PlaneWaveError("invalid_problem", "tolerance must be in [1e-10,1e-3]")
    smearing = spec.get("smearing_hartree", 0.0)
    if smearing is None:
        smearing = 0.0
    if isinstance(smearing, bool):
        raise PlaneWaveError("invalid_problem", "smearing_hartree must be numeric")
    smearing_f = _finite(smearing, "smearing_hartree")
    if not (0.0 <= smearing_f <= MAX_PW_SMEARING_HARTREE):
        raise PlaneWaveError("invalid_problem",
                             f"smearing_hartree must be in [0,{MAX_PW_SMEARING_HARTREE}]")
    return {
        "cell_angstrom": cell_ang.tolist(),
        "cell_bohr": cell_bohr,
        "volume_bohr3": volume,
        "atoms": atoms,
        "kpoints_mesh": [int(x) for x in mesh_raw],
        "cutoff_hartree": cutoff,
        "pseudopotential": pp,
        "n_electrons": int(raw_ne),
        "spin": int(raw_spin),
        "n_alpha": int(n_alpha),
        "n_beta": int(n_beta),
        "max_iterations": int(max_iter),
        "mixing": mixing,
        "tolerance": tol,
        "smearing_hartree": float(smearing_f),
        "nonlocal_projectors": nl_projectors,
        "nonlocal_spec": nl_spec,
    }


def _centered_kmesh(mesh: list[int]) -> list[list[float]]:
    axes = []
    for n in mesh:
        axes.append([(i - (n - 1) / 2.0) / float(n) for i in range(n)])
    out = []
    for k0 in axes[0]:
        for k1 in axes[1]:
            for k2 in axes[2]:
                out.append([float(k0), float(k1), float(k2)])
    return out


def _pseudo_form_factor(pp: dict[str, Any], atom: dict[str, Any], qnorm: float) -> float:
    if pp["model"] == "empty_core":
        z = float(atom["charge"])
        rc = float(atom["core_radius_bohr"])
        if qnorm <= 1e-12:
            # G=0 of the short-range core correction: 4*pi*Z*(1-cos(q r_c))/q^2 -> 2*pi*Z*r_c^2.
            # The Coulomb -4*pi*Z/q^2 tail is handled by the periodic Ewald convention (G=0 omitted).
            return float(2.0 * math.pi * z * rc * rc)
        return float(-4.0 * math.pi * z * math.cos(qnorm * rc) / (qnorm * qnorm))
    depth = float(pp["depth_hartree"])
    sigma = float(pp["sigma_bohr"])
    import numpy as np
    return float(-depth * (2.0 * math.pi) ** 1.5 * sigma ** 3 * np.exp(-0.5 * sigma * sigma * qnorm * qnorm))


def _ewald_ion_energy(
    cell_bohr: Any,
    positions_bohr: Any,
    charges: Any,
    *,
    alpha: float | None = None,
) -> dict[str, Any]:
    """Periodic Ewald ion-ion energy (neutralizing background) for arbitrary cells.

    Uses alpha = 3 / V^(1/3) by default with real-space erfc(alpha r) and
    reciprocal exp(-G^2/(4 alpha^2)) sums truncated at 10^-15 / 10^-14 levels.
    The neutralizing uniform background of charge -sum(Z) gives the standard
    alpha-independent Ewald energy for point ions in a periodic cell.
    """
    import numpy as np
    from scipy.special import erfc

    A = np.asarray(cell_bohr, dtype=float)
    if A.shape != (3, 3) or not np.all(np.isfinite(A)):
        raise PlaneWaveError("invalid_problem", "Ewald cell must be a finite 3x3 matrix")
    volume = abs(float(np.linalg.det(A)))
    if volume <= 1e-12:
        raise PlaneWaveError("invalid_problem", "Ewald cell volume must be positive")
    invA = np.linalg.inv(A)
    raw_pos = np.asarray(positions_bohr, dtype=float)
    q = np.asarray(charges, dtype=float)
    if raw_pos.ndim != 2 or raw_pos.shape[1] != 3 or q.ndim != 1 or len(q) != raw_pos.shape[0] or len(q) == 0:
        raise PlaneWaveError("invalid_problem", "Ewald positions/charges shapes are invalid")
    if not (np.all(np.isfinite(raw_pos)) and np.all(np.isfinite(q))):
        raise PlaneWaveError("invalid_problem", "Ewald positions/charges must be finite")
    # Wrap positions into the primitive cell so image search ranges depend on the cell only.
    frac = raw_pos @ invA
    frac = frac - np.floor(frac)
    pos = frac @ A
    if alpha is None:
        alpha = 3.0 / (volume ** (1.0 / 3.0))
    alpha_f = float(alpha)
    if not math.isfinite(alpha_f) or alpha_f <= 0.0:
        raise PlaneWaveError("invalid_problem", "Ewald alpha must be positive and finite")
    B = 2.0 * math.pi * invA.T
    invB = np.linalg.inv(B)

    diffs = pos[:, None, :] - pos[None, :, :]
    dmax = float(np.max(np.sqrt(np.sum(diffs * diffs, axis=2))))
    rcut = 7.0 / alpha_f
    rmax = rcut + dmax
    gcut = 10.5 * alpha_f
    nmax_real = [int(math.ceil(rmax * float(np.linalg.norm(invA[:, i])))) + 1 for i in range(3)]
    nmax_recip = [int(math.ceil(gcut * float(np.linalg.norm(invB[:, i])))) + 1 for i in range(3)]
    if any(n > 48 for n in nmax_real + nmax_recip):
        raise PlaneWaveError("resource_constraint", f"Ewald image range too large for cell shape: {nmax_real}/{nmax_recip}")
    real_candidates = (2 * nmax_real[0] + 1) * (2 * nmax_real[1] + 1) * (2 * nmax_real[2] + 1)
    recip_candidates = (2 * nmax_recip[0] + 1) * (2 * nmax_recip[1] + 1) * (2 * nmax_recip[2] + 1)
    if real_candidates > 300_000 or recip_candidates > 300_000:
        raise PlaneWaveError("resource_constraint",
                             f"Ewald candidate images exceed cap: real={real_candidates}, reciprocal={recip_candidates}")

    def _lattice_grid(nmax: list[int]) -> Any:
        axes = [np.arange(-n, n + 1, dtype=float) for n in nmax]
        g0, g1, g2 = np.meshgrid(axes[0], axes[1], axes[2], indexing="ij")
        return np.stack([g0.reshape(-1), g1.reshape(-1), g2.reshape(-1)], axis=-1)

    R_all = _lattice_grid(nmax_real) @ A
    R2 = np.sum(R_all * R_all, axis=1)
    R_vecs = R_all[R2 <= rmax * rmax + 1e-12]
    if len(R_vecs) == 0:
        raise PlaneWaveError("numerical_error", "Ewald real-space lattice grid is empty")
    e_real = 0.0
    nat = len(q)
    for i in range(nat):
        for j in range(nat):
            disp = pos[i] - pos[j] + R_vecs
            dist = np.sqrt(np.sum(disp * disp, axis=1))
            keep = dist > 1e-10
            if np.any(keep):
                d = dist[keep]
                e_real += 0.5 * q[i] * q[j] * float(np.sum(erfc(alpha_f * d) / d))
    G_all = _lattice_grid(nmax_recip) @ B
    G2_all = np.sum(G_all * G_all, axis=1)
    keep_g = (G2_all > 1e-18) & (G2_all <= gcut * gcut)
    G_vecs = G_all[keep_g]
    G2 = G2_all[keep_g]
    if len(G_vecs) == 0:
        raise PlaneWaveError("numerical_error", "Ewald reciprocal grid is empty")
    phases = np.exp(1j * (G_vecs @ pos.T))
    structure = phases @ q
    e_recip = (2.0 * math.pi / volume) * float(
        np.sum(np.exp(-G2 / (4.0 * alpha_f * alpha_f)) / G2 * (np.abs(structure) ** 2))
    )
    e_self = -alpha_f / math.sqrt(math.pi) * float(np.sum(q * q))
    z_tot = float(np.sum(q))
    e_bg = -math.pi * z_tot * z_tot / (2.0 * alpha_f * alpha_f * volume)
    e_total = e_real + e_recip + e_self + e_bg
    if not all(math.isfinite(x) for x in (e_real, e_recip, e_self, e_bg, e_total)):
        raise PlaneWaveError("numerical_error", "Ewald ion-ion energy is not finite")
    return {
        "alpha_bohr_inv": alpha_f,
        "real_space_lattice_vectors": int(len(R_vecs)),
        "reciprocal_space_vectors": int(len(G_vecs)),
        "real_space_hartree": float(e_real),
        "reciprocal_space_hartree": float(e_recip),
        "self_energy_hartree": float(e_self),
        "background_energy_hartree": float(e_bg),
        "total_ion_charge": z_tot,
        "total_hartree": float(e_total),
    }


def _xc_potential(n_grid: Any) -> Any:
    """Slater exchange + Perdew-Zunger unpolarized LDA correlation potential (Hartree)."""
    import numpy as np
    n = np.maximum(np.asarray(n_grid, dtype=float), 0.0)
    v = np.zeros_like(n)
    mask = n > 1e-14
    if np.any(mask):
        nm = n[mask]
        vx = -(3.0 / np.pi) ** (1.0 / 3.0) * np.cbrt(nm)
        rs = np.cbrt(3.0 / (4.0 * np.pi * nm))
        lo = rs < 1.0
        vc = np.empty_like(rs)
        if np.any(lo):
            r = rs[lo]
            vc[lo] = -0.0583666667 + 0.0311 * np.log(r) - 0.0084 * r + 0.0013333333 * r * np.log(r)
        if np.any(~lo):
            r = rs[~lo]
            sq = np.sqrt(r)
            denom = 1.0 + 1.0529 * sq + 0.3334 * r
            eps_c = -0.1423 / denom
            vc[~lo] = eps_c * (1.0 + (7.0 / 6.0) * 1.0529 * sq + (4.0 / 3.0) * 0.3334 * r) / denom
        v[mask] = vx + vc
    return v


def _pz81_eps_and_deriv(rs: Any, *, polarized: bool) -> tuple[Any, Any]:
    """Perdew-Zunger 1981 correlation energy per particle and d eps/d rs (Hartree)."""
    import numpy as np

    rs = np.asarray(rs, dtype=float)
    eps = np.empty_like(rs)
    deps = np.empty_like(rs)
    lo = rs < 1.0
    if polarized:
        a, b, c, d, k, beta, gamma = 0.01555, -0.0269, 0.0007, -0.0048, 0.0843, 1.3981, 0.2611
    else:
        a, b, c, d, k, beta, gamma = 0.0311, -0.048, 0.002, -0.0116, 0.1423, 1.0529, 0.3334
    if np.any(lo):
        r = rs[lo]
        lr = np.log(r)
        eps[lo] = a * lr + b + c * r * lr + d * r
        deps[lo] = a / r + c * (lr + 1.0) + d
    if np.any(~lo):
        r = rs[~lo]
        sq = np.sqrt(r)
        denom = 1.0 + beta * sq + gamma * r
        eps[~lo] = -k / denom
        deps[~lo] = k * (beta / (2.0 * sq) + gamma) / (denom * denom)
    return eps, deps


def _lsda_xc_energy_density(n_up: Any, n_dn: Any) -> Any:
    """Spin-polarized LSDA exchange-correlation energy density (Hartree per volume)."""
    import numpy as np

    nu = np.maximum(np.asarray(n_up, dtype=float), 0.0)
    nd = np.maximum(np.asarray(n_dn, dtype=float), 0.0)
    n = nu + nd
    out = np.zeros_like(n)
    mask = n > 1e-14
    if np.any(mask):
        nm = n[mask]
        num = nu[mask]
        ndm = nd[mask]
        zeta = (num - ndm) / nm
        rs = np.cbrt(3.0 / (4.0 * np.pi * nm))
        ex = -0.75 * (6.0 / np.pi) ** (1.0 / 3.0) * (num ** (4.0 / 3.0) + ndm ** (4.0 / 3.0))
        eps_p, _ = _pz81_eps_and_deriv(rs, polarized=False)
        eps_f, _ = _pz81_eps_and_deriv(rs, polarized=True)
        f = ((1.0 + zeta) ** (4.0 / 3.0) + (1.0 - zeta) ** (4.0 / 3.0) - 2.0) / (2.0 ** (4.0 / 3.0) - 2.0)
        out[mask] = ex + nm * (eps_p + (eps_f - eps_p) * f)
    return out


def _lsda_potential(n_up: Any, n_dn: Any) -> tuple[Any, Any]:
    """Spin-polarized LSDA (Slater exchange + PZ81 correlation interpolation) potentials."""
    import numpy as np

    nu = np.maximum(np.asarray(n_up, dtype=float), 0.0)
    nd = np.maximum(np.asarray(n_dn, dtype=float), 0.0)
    n = nu + nd
    vu = np.zeros_like(n)
    vd = np.zeros_like(n)
    mask = n > 1e-14
    if np.any(mask):
        nm = n[mask]
        num = nu[mask]
        ndm = nd[mask]
        zeta = (num - ndm) / nm
        rs = np.cbrt(3.0 / (4.0 * np.pi * nm))
        eps_p, deps_p = _pz81_eps_and_deriv(rs, polarized=False)
        eps_f, deps_f = _pz81_eps_and_deriv(rs, polarized=True)
        v_p = eps_p - (rs / 3.0) * deps_p
        v_f = eps_f - (rs / 3.0) * deps_f
        f = ((1.0 + zeta) ** (4.0 / 3.0) + (1.0 - zeta) ** (4.0 / 3.0) - 2.0) / (2.0 ** (4.0 / 3.0) - 2.0)
        fp = (4.0 / 3.0) * ((1.0 + zeta) ** (1.0 / 3.0) - (1.0 - zeta) ** (1.0 / 3.0)) / (2.0 ** (4.0 / 3.0) - 2.0)
        vc_u = (1.0 - f) * v_p + f * v_f + (eps_f - eps_p) * fp * (1.0 - zeta)
        vc_d = (1.0 - f) * v_p + f * v_f - (eps_f - eps_p) * fp * (1.0 + zeta)
        vx_u = -(6.0 / np.pi) ** (1.0 / 3.0) * np.cbrt(num)
        vx_d = -(6.0 / np.pi) ** (1.0 / 3.0) * np.cbrt(ndm)
        vu[mask] = vx_u + vc_u
        vd[mask] = vx_d + vc_d
    return vu, vd


def _fermi_dirac_occupation(energies: Any, mu: float, kt: float) -> Any:
    import numpy as np

    x = np.clip((np.asarray(energies, dtype=float) - float(mu)) / max(float(kt), 1e-12), -60.0, 60.0)
    return 1.0 / (1.0 + np.exp(x))


def _solve_fermi_level(evals_by_k: list[Any], target: float, kt: float, *, weight: float) -> tuple[Any, list[Any], float]:
    """Solve Fermi-Dirac occupations for a spin channel with fixed channel electron count."""
    import numpy as np

    nk = len(evals_by_k)
    if target <= 0.0:
        occs = [np.zeros_like(np.asarray(ev, dtype=float)) for ev in evals_by_k]
        lo = float(min(np.min(ev) for ev in evals_by_k)) - 40.0 * kt
        return np.full(nk, lo, dtype=float), occs, 0.0
    lo = float(min(np.min(ev) for ev in evals_by_k)) - 50.0 * kt
    hi = float(max(np.max(ev) for ev in evals_by_k)) + 50.0 * kt

    def total_at(mu: float) -> float:
        return float(sum(np.sum(_fermi_dirac_occupation(ev, mu, kt)) for ev in evals_by_k) / float(nk))

    for _ in range(90):
        mid = 0.5 * (lo + hi)
        if total_at(mid) > float(target):
            hi = mid
        else:
            lo = mid
        if hi - lo <= 1e-12 * max(1.0, abs(mid) + kt):
            break
    mu = 0.5 * (lo + hi)
    occs = [_fermi_dirac_occupation(ev, mu, kt) for ev in evals_by_k]
    # Ensure the channel count matches target to bisection tolerance by a final shift.
    n_actual = float(sum(np.sum(o) for o in occs)) / float(nk)
    if abs(n_actual - float(target)) > 1e-8:
        # Fall back to stricter bisection bracket if tolerance stopped early.
        lo = float(min(np.min(ev) for ev in evals_by_k)) - 60.0 * kt
        hi = float(max(np.max(ev) for ev in evals_by_k)) + 60.0 * kt
        for _ in range(120):
            mid = 0.5 * (lo + hi)
            if total_at(mid) > float(target):
                hi = mid
            else:
                lo = mid
        mu = 0.5 * (lo + hi)
        occs = [_fermi_dirac_occupation(ev, mu, kt) for ev in evals_by_k]
    entropy = 0.0
    for occ in occs:
        m = (occ > 1e-14) & (occ < 1.0 - 1e-14)
        if np.any(m):
            f = occ[m]
            entropy += float(-np.sum(f * np.log(f) + (1.0 - f) * np.log(1.0 - f)))
    entropy *= float(weight) / float(nk)
    return np.full(nk, mu, dtype=float), occs, float(entropy)


def run_plane_wave_dft(spec: dict[str, Any], *, store: Any | None = None) -> dict[str, Any]:
    """Run a bounded plane-wave LDA Kohn-Sham band-structure calculation."""
    import numpy as np

    try:
        cfg = _parse_spec(spec)
    except PlaneWaveError as exc:
        return {"success": False, "kind": "plane_wave_dft", "error": str(exc), "error_code": exc.code}

    try:
        from .problem import normalize_problem
        cell_b = np.asarray(cfg["cell_bohr"], dtype=float)
        volume = float(cfg["volume_bohr3"])
        # Reciprocal rows b_i satisfy a_i . b_j = 2*pi delta_ij: B = 2*pi * inv(A).T.
        B = 2.0 * math.pi * np.linalg.inv(cell_b).T
        if abs(float(np.linalg.det(B)) * abs(volume) - (2.0 * math.pi) ** 3) > 1e-4:
            raise PlaneWaveError("numerical_error", "reciprocal lattice normalization check failed")
        Gmax = math.sqrt(2.0 * float(cfg["cutoff_hartree"]))
        a_lengths = np.linalg.norm(cell_b, axis=1)
        nmax = [int(math.ceil(Gmax * float(a_lengths[i]) / (2.0 * math.pi))) for i in range(3)]
        if any(n > 9 for n in nmax):
            raise PlaneWaveError("resource_constraint", f"plane-wave index range nmax={nmax} exceeds cap 9")
        grid_dims = [next_smooth(4 * n + 2) for n in nmax]
        Ng = (int(grid_dims[0]), int(grid_dims[1]), int(grid_dims[2]))
        if Ng[0] * Ng[1] * Ng[2] > MAX_PW_FFT_GRID:
            raise PlaneWaveError("resource_constraint", f"FFT grid {Ng} exceeds cap {MAX_PW_FFT_GRID}")
        kpts = _centered_kmesh(cfg["kpoints_mesh"])
        nk = len(kpts)

        # Generate all integer reciprocal vectors in the cutoff sphere.
        G_list = []
        for n0 in range(-nmax[0], nmax[0] + 1):
            for n1 in range(-nmax[1], nmax[1] + 1):
                for n2 in range(-nmax[2], nmax[2] + 1):
                    g = np.array([n0, n1, n2], dtype=int) @ B
                    if 0.5 * float(np.dot(g, g)) <= float(cfg["cutoff_hartree"]) + 1e-12:
                        G_list.append([n0, n1, n2])
        G_int = np.asarray(G_list, dtype=int)
        G_cart = G_int @ B
        if len(G_int) == 0:
            raise PlaneWaveError("unsupported_input", "cutoff_hartree produced no plane waves")
        # Per-k basis indices (into global G list) and kinetic energies.
        bases: list[list[int]] = []
        kin_by_k: list[Any] = []
        for kf in kpts:
            k_cart = np.asarray(kf, dtype=float) @ B
            kg = G_cart + k_cart[None, :]
            kin = 0.5 * np.sum(kg * kg, axis=1)
            mask = kin <= float(cfg["cutoff_hartree"]) + 1e-12
            idx = np.flatnonzero(mask).tolist()
            bases.append(idx)
            kin_by_k.append(kin)
        pw_counts = [len(b) for b in bases]
        if max(pw_counts) > MAX_PW_PLANE_WAVES:
            raise PlaneWaveError("resource_constraint",
                                 f"max plane-wave basis size {max(pw_counts)} exceeds cap {MAX_PW_PLANE_WAVES}")
        max_occ = max(int(cfg["n_alpha"]), int(cfg["n_beta"]))
        if min(pw_counts) <= max_occ:
            raise PlaneWaveError("unsupported_input",
                                 f"plane-wave basis too small for {max_occ} occupied bands (min size {min(pw_counts)}); raise cutoff_hartree")
        # Caller-supplied nonlocal s-wave separable Gaussian projectors:
        # beta_p(r-R_I) normalized as (2*pi*sigma^2)^(-3/4) exp(-|r-R_I|^2/(2 sigma^2)),
        # V_NL = sum_I,p D_p |beta><beta| in the plane-wave basis at each k.
        vnl_by_k: list[Any] = []
        if cfg["nonlocal_projectors"]:
            for ki, idx in enumerate(bases):
                idx_arr = np.asarray(idx, dtype=int)
                k_cart = np.asarray(kpts[ki], dtype=float) @ B
                q_vec = G_cart[idx_arr] + k_cart[None, :]
                q2 = np.sum(q_vec * q_vec, axis=1)
                vnl = np.zeros((len(idx), len(idx)), dtype=complex)
                for proj in cfg["nonlocal_projectors"]:
                    ai = int(proj["atom_index"])
                    coeff = float(proj["coefficient_hartree"])
                    if coeff == 0.0:
                        continue
                    sigma = float(proj["width_bohr"])
                    l_val = int(proj.get("angular_momentum", 0))
                    harmonic_index = int(proj.get("harmonic_index", 0))
                    tau = np.asarray(cfg["atoms"][ai]["cartesian_bohr"], dtype=float)
                    _hname, coeffs = _normalized_solid_harmonic(l_val, harmonic_index, sigma)
                    poly_q = np.zeros(len(q_vec), dtype=float)
                    for (ix, iy, iz), c in coeffs:
                        poly_q += c * (q_vec[:, 0] ** ix) * (q_vec[:, 1] ** iy) * (q_vec[:, 2] ** iz)
                    # FT of P_l(r) exp(-r^2/(2 sigma^2)) is
                    # (-i sigma^2)^l P_l(q) (2 pi sigma^2)^(3/2) exp(-sigma^2 q^2/2).
                    ft_const = (
                        (2.0 * math.pi * sigma * sigma) ** 1.5
                        * ((-1j * sigma * sigma) ** l_val)
                    )
                    ft_q = ft_const * poly_q * np.exp(-0.5 * sigma * sigma * q2)
                    ov = np.exp(1j * (q_vec @ tau)) * np.conj(ft_q) / math.sqrt(volume)
                    vnl += coeff * np.outer(np.conj(ov), ov)
                vnl = 0.5 * (vnl + vnl.conj().T)
                if not np.all(np.isfinite(vnl)):
                    raise PlaneWaveError("numerical_error", "nonlocal pseudopotential matrix is non-finite")
                vnl_by_k.append(vnl)
    except PlaneWaveError as exc:
        return {"success": False, "kind": "plane_wave_dft", "error": str(exc), "error_code": exc.code}
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "plane_wave_dft",
                "error": f"plane-wave setup failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}

    try:
        n1, n2, n3 = Ng
        Q0, Q1, Q2 = np.meshgrid(
            np.fft.fftfreq(n1) * n1, np.fft.fftfreq(n2) * n2, np.fft.fftfreq(n3) * n3,
            indexing="ij",
        )
        q_cart = (Q0[..., None] * B[0][None, None, None, :]
                  + Q1[..., None] * B[1][None, None, None, :]
                  + Q2[..., None] * B[2][None, None, None, :])
        qnorm2 = np.sum(q_cart * q_cart, axis=-1)
        qnorm = np.sqrt(qnorm2)
        # Local pseudopotential Fourier coefficients V_ps(q) (units Hartree).
        # For empty-core the Coulomb tail is handled through the Ewald G=0
        # convention; the short-range core part contributes a finite G=0 term.
        # Gaussian wells are short-range and contribute their full finite V(0).
        V_ps_q = np.zeros(Ng, dtype=complex)
        pp = cfg["pseudopotential"]
        for atom in cfg["atoms"]:
            tau = np.asarray(atom["cartesian_bohr"], dtype=float)
            for q_idx in np.ndindex(Ng):
                if q_idx == (0, 0, 0):
                    form0 = _pseudo_form_factor(pp, atom, 0.0)
                    if form0 != 0.0:
                        V_ps_q[0] += form0 / volume
                    continue
                qn = float(qnorm[q_idx])
                if qn <= 1e-12:
                    continue
                form = _pseudo_form_factor(pp, atom, qn)
                phase = np.exp(-1j * float(np.dot(q_cart[q_idx], tau)))
                V_ps_q[q_idx] += form * phase / volume
        # Grid coordinate fractions for wavefunction phase evaluation.
        s1 = np.arange(n1, dtype=float) / float(n1)
        s2 = np.arange(n2, dtype=float) / float(n2)
        s3 = np.arange(n3, dtype=float) / float(n3)
        S1, S2, S3 = np.meshgrid(s1, s2, s3, indexing="ij")
        Ngrid = int(n1 * n2 * n3)

        spin = int(cfg["spin"])
        n_alpha = int(cfg["n_alpha"])
        n_beta = int(cfg["n_beta"])
        if spin == 0:
            channels = [{"name": "paired", "n_occ": n_alpha, "weight": 2.0, "spin": 0}]
        else:
            channels = [
                {"name": "alpha", "n_occ": n_alpha, "weight": 1.0, "spin": 1},
                {"name": "beta", "n_occ": n_beta, "weight": 1.0, "spin": -1},
            ]

        def diagonalize(veff_list: list[Any]) -> tuple[list[list[Any]], list[list[Any]]]:
            evals_channels: list[list[Any]] = []
            evecs_channels: list[list[Any]] = []
            for ci, _ch in enumerate(channels):
                veff_q = veff_list[ci]
                evals_all: list[Any] = []
                evecs_all: list[Any] = []
                for ki, idx in enumerate(bases):
                    idx_arr = np.asarray(idx, dtype=int)
                    g_sub = G_int[idx_arr]
                    dq0 = g_sub[:, None, 0] - g_sub[None, :, 0]
                    dq1 = g_sub[:, None, 1] - g_sub[None, :, 1]
                    dq2 = g_sub[:, None, 2] - g_sub[None, :, 2]
                    vmat = veff_q[dq0 % n1, dq1 % n2, dq2 % n3]
                    k_cart = np.asarray(kpts[ki], dtype=float) @ B
                    kg = G_cart[idx_arr] + k_cart[None, :]
                    hmat = np.diag(0.5 * np.sum(kg * kg, axis=1)) + vmat
                    if vnl_by_k:
                        hmat = hmat + vnl_by_k[ki]
                    hmat = 0.5 * (hmat + hmat.conj().T)
                    evals, evecs = np.linalg.eigh(hmat)
                    evals_all.append(evals)
                    evecs_all.append(evecs)
                evals_channels.append(evals_all)
                evecs_channels.append(evecs_all)
            return evals_channels, evecs_channels

        smearing = float(cfg["smearing_hartree"])

        def occupations_from(evals_channels: list[list[Any]]) -> tuple[list[list[Any]], list[Any], float]:
            occ_channels: list[list[Any]] = []
            mu_channels: list[Any] = []
            entropy_total = 0.0
            for ci, ch in enumerate(channels):
                if smearing <= 0.0:
                    occ_channels.append([
                        np.ones(int(ch["n_occ"]), dtype=float) for _ in evals_channels[ci]
                    ])
                    mu_channels.append(np.full(nk, float("nan"), dtype=float))
                else:
                    target = float(ch["n_occ"])
                    mu_arr, occ_list, entropy = _solve_fermi_level(
                        evals_channels[ci], target, smearing, weight=float(ch["weight"]),
                    )
                    occ_channels.append(occ_list)
                    mu_channels.append(mu_arr)
                    entropy_total += entropy
            return occ_channels, mu_channels, float(entropy_total)

        def density_from(evecs_channels: list[list[Any]], occ_channels: list[list[Any]]) -> list[Any]:
            rho_list = [np.zeros(Ng, dtype=float) for _ in channels]
            for ci, ch in enumerate(channels):
                for ki, idx in enumerate(bases):
                    idx_arr = np.asarray(idx, dtype=int)
                    kf = np.asarray(kpts[ki], dtype=float)
                    phase = np.exp(2j * math.pi * (kf[0] * S1 + kf[1] * S2 + kf[2] * S3))
                    cgrid = np.zeros(Ng, dtype=complex)
                    occs = np.asarray(occ_channels[ci][ki], dtype=float)
                    for band in range(len(occs)):
                        occ = float(occs[band])
                        if occ <= 1e-14:
                            continue
                        cgrid.fill(0.0 + 0.0j)
                        coeffs = evecs_channels[ci][ki][:, band]
                        gsub = G_int[idx_arr]
                        cgrid[gsub[:, 0] % n1, gsub[:, 1] % n2, gsub[:, 2] % n3] = coeffs
                        psi = (np.fft.ifftn(cgrid) * Ngrid) * phase / math.sqrt(volume)
                        rho_list[ci] += (float(ch["weight"]) * occ / float(nk)) * (np.conj(psi) * psi).real
            return rho_list

        def hartree_xc_q(rho_list: list[Any]) -> tuple[Any, list[Any]]:
            rho_total = rho_list[0].copy()
            for r in rho_list[1:]:
                rho_total = rho_total + r
            nq = np.fft.fftn(rho_total) / float(Ngrid)  # Fourier series coefficients of n(r)
            vh_q = np.zeros(Ng, dtype=complex)
            nz = qnorm2 > 1e-18
            vh_q[nz] = 4.0 * math.pi * nq[nz] / qnorm2[nz]
            # q=0 Hartree is the neutralizing background convention -> zero.
            if spin == 0:
                vxc_list = [_xc_potential(rho_list[0])]
            else:
                v_up, v_dn = _lsda_potential(rho_list[0], rho_list[1])
                vxc_list = [v_up, v_dn]
            vxc_q = [np.fft.fftn(v) / float(Ngrid) for v in vxc_list]
            return vh_q, vxc_q

        veff_list = [V_ps_q.copy() for _ in channels]
        rho_in: list[Any] | None = None
        converged = False
        iterations = 0
        residual = float("inf")
        evals_channels: list[list[Any]] = []
        evecs_channels: list[list[Any]] = []
        for it in range(int(cfg["max_iterations"])):
            iterations = it + 1
            evals_channels, evecs_channels = diagonalize(veff_list)
            occ_channels, mu_channels, entropy_kb = occupations_from(evals_channels)
            rho_out_list = density_from(evecs_channels, occ_channels)
            rho_total_out = rho_out_list[0].copy()
            for r in rho_out_list[1:]:
                rho_total_out = rho_total_out + r
            total_rho = float(np.sum(rho_total_out) * volume / float(Ngrid))
            if not math.isfinite(total_rho) or abs(total_rho - float(cfg["n_electrons"])) > 0.05 * max(1.0, float(cfg["n_electrons"])):
                raise RuntimeError(f"electron density integral {total_rho:.6f} inconsistent with n_electrons={cfg['n_electrons']}")
            if rho_in is None:
                rho_mix_list = [r.copy() for r in rho_out_list]
            else:
                rho_mix_list = [
                    (1.0 - float(cfg["mixing"])) * rho_in[ci] + float(cfg["mixing"]) * rho_out_list[ci]
                    for ci in range(len(channels))
                ]
            vh_q, vxc_q_list = hartree_xc_q(rho_mix_list)
            veff_new_list = [V_ps_q + vh_q + vxc_q_list[ci] for ci in range(len(channels))]
            diff_sq = sum(float(np.sum(np.abs(veff_new_list[ci] - veff_list[ci]) ** 2)) for ci in range(len(channels)))
            ref_sq = sum(float(np.sum(np.abs(veff_new_list[ci]) ** 2)) for ci in range(len(channels)))
            residual = math.sqrt(diff_sq) / max(1.0, math.sqrt(ref_sq))
            veff_list = veff_new_list
            rho_in = rho_mix_list
            if residual <= float(cfg["tolerance"]):
                converged = True
                break
        if not converged:
            return {"success": False, "kind": "plane_wave_dft",
                    "error": f"plane-wave SCF did not converge: potential residual {residual:.3e} > {cfg['tolerance']:.1e}",
                    "error_code": "numerical_error"}
        # Final diagonalization with the converged potential.
        evals_channels, evecs_channels = diagonalize(veff_list)
        occ_channels, mu_channels, entropy_kb = occupations_from(evals_channels)

        # Total energy functional for neutral cells. Non-neutral cells keep
        # these fields null with an explicit refusal reason rather than
        # choosing an arbitrary charged-cell background convention.
        energy_terms: dict[str, float] | None = None
        ewald_info: dict[str, Any] | None = None
        total_energy: float | None = None
        free_energy: float | None = None
        energy_refusal: str | None = None
        n_ion_charge = sum(int(a["charge"]) for a in cfg["atoms"])
        if int(cfg["n_electrons"]) != n_ion_charge:
            energy_refusal = (
                f"total energy/Ewald requires a neutral cell (n_electrons={int(cfg['n_electrons'])} "
                f"!= sum atom charges={n_ion_charge}); band structure is still reported"
            )
        else:
            rho_final_list = density_from(evecs_channels, occ_channels)
            rho_total_final = rho_final_list[0].copy()
            for r in rho_final_list[1:]:
                rho_total_final = rho_total_final + r
            # Kinetic and nonlocal pseudopotential energy from final occupied orbitals.
            e_kin = 0.0
            e_nonlocal = 0.0
            for ci, ch in enumerate(channels):
                w = float(ch["weight"])
                for ki, idx in enumerate(bases):
                    idx_arr = np.asarray(idx, dtype=int)
                    k_cart = np.asarray(kpts[ki], dtype=float) @ B
                    kg = G_cart[idx_arr] + k_cart[None, :]
                    kin_g = 0.5 * np.sum(kg * kg, axis=1)
                    occs = np.asarray(occ_channels[ci][ki], dtype=float)
                    evecs_k = evecs_channels[ci][ki]
                    for band in range(len(occs)):
                        occ = float(occs[band])
                        if occ <= 1e-15:
                            continue
                        coeffs = evecs_k[:, band]
                        e_kin += w * occ * float(np.sum((np.abs(coeffs) ** 2) * kin_g)) / float(nk)
                        if vnl_by_k:
                            val_nl = float(np.real(np.vdot(coeffs, vnl_by_k[ki] @ coeffs)))
                            e_nonlocal += w * occ * val_nl / float(nk)
            nq_tot = np.fft.fftn(rho_total_final) / float(Ngrid)
            vh_q_energy = np.zeros(Ng, dtype=complex)
            nz_e = qnorm2 > 1e-18
            vh_q_energy[nz_e] = 4.0 * math.pi * nq_tot[nz_e] / qnorm2[nz_e]
            e_hartree = 0.5 * volume * float(np.real(np.sum(np.conj(nq_tot) * vh_q_energy)))
            e_external = volume * float(np.real(np.sum(np.conj(nq_tot) * V_ps_q)))
            if spin == 0:
                eps_xc = _lsda_xc_energy_density(rho_total_final * 0.5, rho_total_final * 0.5)
            else:
                eps_xc = _lsda_xc_energy_density(rho_final_list[0], rho_final_list[1])
            e_xc = float(np.sum(eps_xc)) * volume / float(Ngrid)
            ewald_info = _ewald_ion_energy(
                cell_b,
                [atom["cartesian_bohr"] for atom in cfg["atoms"]],
                [float(atom["charge"]) for atom in cfg["atoms"]],
            )
            e_ion_ion = float(ewald_info["total_hartree"])
            total_energy = float(e_kin + e_hartree + e_xc + e_external + e_ion_ion + e_nonlocal)
            if not all(math.isfinite(x) for x in (e_kin, e_hartree, e_xc, e_external, e_ion_ion, e_nonlocal, total_energy)):
                raise RuntimeError("plane-wave total energy functional returned a non-finite value")
            free_energy = (
                float(total_energy - float(cfg["smearing_hartree"]) * float(entropy_kb))
                if smearing > 0.0 else float(total_energy)
            )
            energy_terms = {
                "kinetic_hartree": float(e_kin),
                "hartree_hartree": float(e_hartree),
                "xc_hartree": float(e_xc),
                "local_external_hartree": float(e_external),
                "ion_ion_ewald_hartree": float(e_ion_ion),
                "nonlocal_hartree": float(e_nonlocal),
                "entropy_kb": float(entropy_kb),
                "smearing_kbt_hartree": float(smearing),
                "total_hartree": float(total_energy),
                "free_energy_hartree": float(free_energy),
            }
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "plane_wave_dft",
                "error": f"plane-wave SCF failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}

    kpoint_rows = []
    homo = -float("inf")
    lumo = float("inf")
    direct_gap = float("inf")
    occ_evals = []
    has_fractional = False
    occ_weighted_sum = 0.0
    occ_weight_total = 0.0
    if smearing <= 0.0:
        if int(cfg["spin"]) == 0:
            for ki, evals in enumerate(evals_channels[0]):
                ev = np.asarray(evals, dtype=float)
                n_occ = int(channels[0]["n_occ"])
                homo_k = float(ev[n_occ - 1])
                lumo_k = float(ev[n_occ]) if len(ev) > n_occ else float("inf")
                homo = max(homo, homo_k)
                lumo = min(lumo, lumo_k)
                direct_gap = min(direct_gap, lumo_k - homo_k)
                occ_evals.extend([float(x) for x in ev[:n_occ]])
                kpoint_rows.append({
                    "index": int(ki), "fractional_kpoint": [float(x) for x in kpts[ki]],
                    "n_plane_waves": int(len(ev)),
                    "homo_hartree": homo_k, "lumo_hartree": lumo_k,
                    "direct_gap_hartree": lumo_k - homo_k, "direct_gap_ev": (lumo_k - homo_k) * PW_HARTREE_TO_EV,
                    "eigenvalues_hartree": [float(x) for x in ev[:min(len(ev), max(n_occ + 2, 4))]],
                    "eigenvalues_ev": [float(x * PW_HARTREE_TO_EV) for x in ev[:min(len(ev), max(n_occ + 2, 4))]],
                })
        else:
            for ki in range(nk):
                row: dict[str, Any] = {
                    "index": int(ki), "fractional_kpoint": [float(x) for x in kpts[ki]],
                    "n_plane_waves": int(len(evals_channels[0][ki])), "spin_channels": [],
                }
                for ci, ch in enumerate(channels):
                    ev = np.asarray(evals_channels[ci][ki], dtype=float)
                    nocc = int(ch["n_occ"])
                    h_k = float(ev[nocc - 1]) if nocc > 0 else None
                    l_k = float(ev[nocc]) if len(ev) > nocc else None
                    if h_k is not None:
                        homo = max(homo, h_k)
                        occ_evals.extend([float(x) for x in ev[:nocc]])
                    if l_k is not None:
                        lumo = min(lumo, l_k)
                    if h_k is not None and l_k is not None:
                        direct_gap = min(direct_gap, l_k - h_k)
                    take = min(len(ev), max(nocc + 2, 4))
                    row["spin_channels"].append({
                        "channel": str(ch["name"]), "n_occupied_bands": int(nocc),
                        "homo_hartree": h_k, "lumo_hartree": l_k,
                        "direct_gap_hartree": (l_k - h_k) if (h_k is not None and l_k is not None) else None,
                        "eigenvalues_hartree": [float(x) for x in ev[:take]],
                        "eigenvalues_ev": [float(x * PW_HARTREE_TO_EV) for x in ev[:take]],
                    })
                kpoint_rows.append(row)
        gap = lumo - homo
        if not (math.isfinite(gap) and math.isfinite(direct_gap)):
            return {"success": False, "kind": "plane_wave_dft",
                    "error": "plane-wave band gap is non-finite (no conduction band at cutoff)", "error_code": "numerical_error"}
    else:
        # Fractional occupations: decide metal vs effectively integer occupations.
        for ci, ch in enumerate(channels):
            for ki in range(nk):
                occs = np.asarray(occ_channels[ci][ki], dtype=float)
                if np.any((occs > 1e-8) & (occs < 1.0 - 1e-8)):
                    has_fractional = True
        if int(cfg["spin"]) == 0:
            for ki, evals in enumerate(evals_channels[0]):
                ev = np.asarray(evals, dtype=float)
                occs = np.asarray(occ_channels[0][ki], dtype=float)
                occ_evals.extend([float(x) for x in ev])
                occ_weighted_sum += float(np.sum(occs * ev))
                occ_weight_total += float(np.sum(occs))
                n_occ = int(channels[0]["n_occ"])
                take = min(len(ev), max(n_occ + 2, 4))
                kpoint_rows.append({
                    "index": int(ki), "fractional_kpoint": [float(x) for x in kpts[ki]],
                    "n_plane_waves": int(len(ev)),
                    "fermi_level_hartree": float(mu_channels[0][ki]),
                    "homo_hartree": None, "lumo_hartree": None,
                    "direct_gap_hartree": None, "direct_gap_ev": None,
                    "occupations": [float(x) for x in occs[:take]],
                    "eigenvalues_hartree": [float(x) for x in ev[:take]],
                    "eigenvalues_ev": [float(x * PW_HARTREE_TO_EV) for x in ev[:take]],
                })
                if not has_fractional:
                    occ_idx = np.flatnonzero(occs > 0.5)
                    if len(occ_idx) > 0:
                        top = int(occ_idx[-1])
                        h_k = float(ev[top])
                        l_k = float(ev[top + 1]) if len(ev) > top + 1 else float("inf")
                        homo = max(homo, h_k)
                        lumo = min(lumo, l_k)
                        direct_gap = min(direct_gap, l_k - h_k)
        else:
            for ki in range(nk):
                row = {
                    "index": int(ki), "fractional_kpoint": [float(x) for x in kpts[ki]],
                    "n_plane_waves": int(len(evals_channels[0][ki])), "spin_channels": [],
                }
                for ci, ch in enumerate(channels):
                    ev = np.asarray(evals_channels[ci][ki], dtype=float)
                    occs = np.asarray(occ_channels[ci][ki], dtype=float)
                    occ_evals.extend([float(x) for x in ev])
                    occ_weighted_sum += float(np.sum(occs * ev))
                    occ_weight_total += float(np.sum(occs))
                    nocc = int(ch["n_occ"])
                    take = min(len(ev), max(nocc + 2, 4))
                    row["spin_channels"].append({
                        "channel": str(ch["name"]), "n_occupied_bands": int(nocc),
                        "fermi_level_hartree": float(mu_channels[ci][ki]),
                        "homo_hartree": None, "lumo_hartree": None,
                        "direct_gap_hartree": None,
                        "occupations": [float(x) for x in occs[:take]],
                        "eigenvalues_hartree": [float(x) for x in ev[:take]],
                        "eigenvalues_ev": [float(x * PW_HARTREE_TO_EV) for x in ev[:take]],
                    })
                    if not has_fractional:
                        occ_idx = np.flatnonzero(occs > 0.5)
                        if len(occ_idx) > 0:
                            top = int(occ_idx[-1])
                            h_k = float(ev[top])
                            l_k = float(ev[top + 1]) if len(ev) > top + 1 else float("inf")
                            homo = max(homo, h_k)
                            lumo = min(lumo, l_k)
                            direct_gap = min(direct_gap, l_k - h_k)
                kpoint_rows.append(row)
        if has_fractional:
            gap = None
            direct_gap = None
        else:
            gap = lumo - homo
            if not (math.isfinite(gap) and math.isfinite(direct_gap)):
                return {"success": False, "kind": "plane_wave_dft",
                        "error": "plane-wave band gap is non-finite (no conduction band at cutoff)",
                        "error_code": "numerical_error"}
    if smearing <= 0.0:
        occ_mean = float(sum(occ_evals) / max(1, len(occ_evals))) if occ_evals else 0.0
        occ_sum = float(sum(occ_evals) / float(nk))
    else:
        occ_mean = float(occ_weighted_sum / occ_weight_total) if occ_weight_total > 0 else 0.0
        occ_sum = float(occ_weighted_sum / float(nk))
    out: dict[str, Any] = {
        "success": True,
        "kind": "plane_wave_dft",
        "result_version": "experiment-result-v1",
        "schema_version": PLANE_WAVE_SCHEMA,
        "model": "plane_wave_kohn_sham_lda",
        "pseudopotential": dict(cfg["pseudopotential"]),
        "nonlocal_pseudopotential": cfg["nonlocal_spec"],
        "nonlocal_projector_count": int(len(cfg["nonlocal_projectors"])),
        "cell_angstrom": cfg["cell_angstrom"],
        "cell_bohr": [[float(x) for x in row] for row in cfg["cell_bohr"]],
        "volume_bohr3": float(volume),
        "atoms": [
            {"symbol": a["symbol"], "charge": a["charge"], "fractional": a["fractional"],
             "core_radius_bohr": a["core_radius_bohr"]}
            for a in cfg["atoms"]
        ],
        "n_electrons": int(cfg["n_electrons"]),
        "spin": int(cfg["spin"]),
        "n_alpha_electrons": int(cfg["n_alpha"]),
        "n_beta_electrons": int(cfg["n_beta"]),
        "magnetization_electrons": int(cfg["n_alpha"]) - int(cfg["n_beta"]),
        "n_occupied_bands": int(cfg["n_alpha"]),
        "n_occupied_bands_alpha": int(cfg["n_alpha"]),
        "n_occupied_bands_beta": int(cfg["n_beta"]),
        "cutoff_hartree": float(cfg["cutoff_hartree"]),
        "kpoints_mesh": cfg["kpoints_mesh"],
        "n_kpoints": int(nk),
        "fft_grid": list(Ng),
        "plane_wave_basis_min": int(min(pw_counts)),
        "plane_wave_basis_max": int(max(pw_counts)),
        "converged": True,
        "iterations": int(iterations),
        "potential_residual": float(residual),
        "tolerance": float(cfg["tolerance"]),
        "mixing": float(cfg["mixing"]),
        "smearing_hartree": float(smearing),
        "smearing_method": ("fermi_dirac" if smearing > 0.0 else "none"),
        "metallic": bool(smearing > 0.0 and has_fractional),
        "fermi_levels_hartree": {
            str(ch["name"]): float(mu_channels[ci][0])
            for ci, ch in enumerate(channels)
        } if smearing > 0.0 else {},
        "electronic_entropy_kb": float(entropy_kb),
        "free_energy_hartree": free_energy,
        "band_gap_hartree": (None if gap is None else float(gap)),
        "band_gap_ev": (None if gap is None else float(gap * PW_HARTREE_TO_EV)),
        "direct_band_gap_hartree": (None if direct_gap is None else float(direct_gap)),
        "direct_band_gap_ev": (None if direct_gap is None else float(direct_gap * PW_HARTREE_TO_EV)),
        "gap_type": (
            "smeared_metal" if gap is None else
            ("indirect" if gap - direct_gap > 1e-6 else
             ("spin_channel_minimum" if direct_gap - gap > 1e-6 else "direct"))
        ),
        "homo_hartree": (None if gap is None else float(homo)),
        "lumo_hartree": (None if gap is None else float(lumo)),
        "occupied_eigenvalue_mean_hartree": occ_mean,
        "occupied_eigenvalue_sum_hartree": occ_sum,
        "total_energy_hartree": total_energy,
        "total_energy_refusal": energy_refusal,
        "energy_terms_hartree": energy_terms,
        "ewald": ewald_info,
        "kpoint_bands": kpoint_rows,
        "xc_functional": ("LSDA Slater exchange + PZ81 correlation (spin-polarized)" if int(cfg["spin"]) != 0
                          else "LDA Slater exchange + PZ81 correlation (unpolarized)"),
        "method": (
            ("Plane-wave Kohn-Sham LSDA solver (collinear spin-polarized, local pseudopotential, periodic FFT)"
             if int(cfg["spin"]) != 0 else
             "Plane-wave Kohn-Sham LDA solver (local pseudopotential, periodic FFT)")
            + (" with Fermi-Dirac smearing" if smearing > 0.0 else "")
            + (
                (f" and {len(cfg['nonlocal_projectors'])} nonlocal s-wave projector(s)"
                 if all(int(p.get("angular_momentum", 0)) == 0 for p in cfg["nonlocal_projectors"])
                 else f" and {len(cfg['nonlocal_projectors'])} nonlocal solid-harmonic projector(s)")
                if cfg["nonlocal_projectors"] else ""
            )
            + (" and periodic Ewald total energy" if total_energy is not None else " (band structure; total energy refused for non-neutral cell)")
        ),
        "measured": False,
        "simulated": False,
        "hardware": False,
        "claimable": False,
        "evidence_class": "plane_wave_dft_band_structure",
        "limitations": (
            "Bounded plane-wave Kohn-Sham LDA/LSDA solver on <=4 atoms, <=8 k-points, "
            "<=192 plane waves per k, <=8192 FFT grid points; local empty-core or Gaussian "
            "pseudopotentials plus optional caller-supplied nonlocal separable Gaussian "
            "projectors for angular momentum l=0..3 (normalized real solid harmonics s/p/d/f; "
            "<=16 atomic projectors, coefficient in [-50,50] Ha, width in [0.1,5] bohr; "
            "l>=4 projectors and built-in elemental pseudopotential database not supported), "
            "optional collinear spin polarization (LSDA) and optional Fermi-Dirac smearing "
            "(fractional occupations; metallic gaps are null). For neutral cells "
            "(n_electrons == sum atom charges) the total energy sums kinetic, Hartree, "
            "Slater/PZ81 LDA/LSDA XC, local pseudopotential external, nonlocal projector expectation "
            "and periodic Ewald ion-ion terms; free energy is Mermin F=E-kBT*S under smearing. Non-neutral cells report "
            "total/free energy as null with total_energy_refusal. No cutoff extrapolation, "
            "materials-database or hardware/QPU claim; for spin-polarized systems "
            "gap_type=spin_channel_minimum marks a global HOMO/LUMO minimum between different "
            "spin channels while same-spin direct gaps are reported separately."
        ),
        "error_message": "",
    }
    try:
        cell_ang = np.asarray(cfg["cell_angstrom"], dtype=float)
        atom_rows = []
        for atom in cfg["atoms"]:
            cart_ang = np.asarray(atom["fractional"], dtype=float) @ cell_ang
            atom_rows.append(
                f"{atom['symbol']} {float(cart_ang[0]):.10f} {float(cart_ang[1]):.10f} {float(cart_ang[2]):.10f}"
            )
        formula = "".join(str(a["symbol"]) for a in cfg["atoms"])[:64] or "cell"
        problem_for_prov = {
            "schema": "kubona.chemistry.problem/v1",
            "system": {
                "formula": formula, "charge": 0, "spin": int(cfg["spin"]),
                "geometry": {"format": "atom", "data": "; ".join(atom_rows) + ";", "units": "angstrom"},
                "periodic": {
                    "cell": cfg["cell_angstrom"],
                    "pbc": [True, True, True],
                    "kpoints": {"mesh": cfg["kpoints_mesh"]},
                },
            },
            "method": {
                "driver": "dft", "basis": "plane-wave", "functional": "lda_slater_pz",
                "convergence": {
                    "cutoff_hartree": float(cfg["cutoff_hartree"]),
                    "tolerance": float(cfg["tolerance"]),
                    "max_iterations": int(cfg["max_iterations"]),
                },
            },
            "metadata": {"pseudopotential": dict(cfg["pseudopotential"]),
                         **({"nonlocal_pseudopotential": dict(cfg["nonlocal_spec"])} if cfg["nonlocal_spec"] else {})},
        }
        return attach_provenance(
            out, normalize_problem(problem_for_prov), store=store,
            payloads={"plane_wave_summary": {
                "cell_angstrom": out["cell_angstrom"], "atoms": out["atoms"],
                "pseudopotential": out["pseudopotential"], "cutoff_hartree": out["cutoff_hartree"],
                "kpoints_mesh": out["kpoints_mesh"], "fft_grid": out["fft_grid"],
                "band_gap_hartree": out["band_gap_hartree"],
                "direct_band_gap_hartree": out["direct_band_gap_hartree"],
                "potential_residual": out["potential_residual"],
                "iterations": out["iterations"],
                "spin": out["spin"], "n_alpha_electrons": out["n_alpha_electrons"],
                "n_beta_electrons": out["n_beta_electrons"],
                "smearing_hartree": out["smearing_hartree"], "metallic": out["metallic"],
                "total_energy_hartree": out["total_energy_hartree"],
                "free_energy_hartree": out["free_energy_hartree"],
                "total_energy_refusal": out["total_energy_refusal"],
                "energy_terms_hartree": out["energy_terms_hartree"],
                "ewald": out["ewald"],
                "nonlocal_pseudopotential": out["nonlocal_pseudopotential"],
                "nonlocal_projector_count": out["nonlocal_projector_count"],
            }},
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "plane_wave_dft",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal")}


def next_smooth(n: int) -> int:
    """Smallest 2^a*3^b*5^c >= n for efficient FFTs."""
    if n <= 1:
        return 1
    best = 1 << 30
    p2 = 1
    while p2 < best:
        p3 = p2
        while p3 < best:
            p5 = p3
            while p5 < best:
                if p5 >= n:
                    best = min(best, p5)
                    break
                p5 *= 5
            if p3 >= n:
                break
            p3 *= 3
        if p2 >= n:
            break
        p2 *= 2
    return int(best)


__all__ = [
    "PLANE_WAVE_SCHEMA", "PlaneWaveError", "MAX_PW_ATOMS", "MAX_PW_KPOINTS",
    "MAX_PW_PLANE_WAVES", "MAX_PW_FFT_GRID", "MAX_PW_ECUT", "run_plane_wave_dft",
]
