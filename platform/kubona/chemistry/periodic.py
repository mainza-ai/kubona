"""Periodic/toy-model band-gap lane (C2.7, bounded exact diagonalization).

This is NOT plane-wave DFT or a materials-production workflow. It provides an
extended Hubbard / tight-binding model on a finite 1D chain (site cap 6) with
exact diagonalization in fixed particle-number sectors and reports the
interacting charge gap alongside the non-interacting tight-binding anchor.
"""

from __future__ import annotations

import itertools
import math
from typing import Any

from .provenance import attach_provenance


class PeriodicModelError(ValueError):
    def __init__(self, code: str, message: str):
        self.code = code
        super().__init__(f"{code}: {message}")


def _validate_spec(spec: Any) -> dict[str, Any]:
    if not isinstance(spec, dict):
        raise PeriodicModelError("invalid_problem", "periodic model spec must be a JSON object")
    model = str(spec.get("model") or "hubbard_1d").strip().lower()
    if model not in ("hubbard_1d", "tight_binding_1d"):
        raise PeriodicModelError("unsupported_method", f"periodic model {model!r}; supported: hubbard_1d, tight_binding_1d")
    sites = spec.get("sites")
    if isinstance(sites, bool) or not isinstance(sites, int) or sites < 2 or sites > 6:
        raise PeriodicModelError("unsupported_input", "sites must be an integer in [2,6] for local exact diagonalization")
    boundary = str(spec.get("boundary") or "open").strip().lower()
    if boundary not in ("open", "periodic"):
        raise PeriodicModelError("unsupported_input", "boundary must be open or periodic")
    def finite_pos(name: str, default: float) -> float:
        raw = spec.get(name, default)
        try:
            val = float(raw)
        except (TypeError, ValueError) as exc:
            raise PeriodicModelError("invalid_problem", f"{name} must be numeric") from exc
        if not math.isfinite(val):
            raise PeriodicModelError("invalid_problem", f"{name} must be finite")
        return val
    hopping = finite_pos("hopping", 1.0)
    if abs(hopping) <= 0:
        raise PeriodicModelError("invalid_problem", "hopping must be non-zero")
    intercell = finite_pos("intercell_hopping", hopping)
    onsite = finite_pos("onsite", 0.0)
    if onsite < 0:
        raise PeriodicModelError("invalid_problem", "onsite U must be >= 0")
    electrons = spec.get("electrons")
    if electrons is None:
        electrons = sites  # half filling: N sites, N electrons
    if isinstance(electrons, bool) or not isinstance(electrons, int) or electrons < 0 or electrons > 2 * sites:
        raise PeriodicModelError("invalid_problem", f"electrons must be an integer in [0,{2 * sites}]")
    return {
        "model": model, "sites": sites, "boundary": boundary,
        "hopping": hopping, "intercell_hopping": intercell, "onsite": onsite,
        "electrons": electrons,
    }


def _tight_binding_levels(sites: int, boundary: str, t: float) -> list[float]:
    if boundary == "open":
        return sorted(-2.0 * t * math.cos(math.pi * (k + 1) / (sites + 1)) for k in range(sites))
    if sites % 2 == 0:
        return sorted(-2.0 * t * math.cos(2.0 * math.pi * k / sites) for k in range(sites))
    # Periodic odd ring with antiperiodic boundary gives real symmetric levels.
    return sorted(-2.0 * t * math.cos(2.0 * math.pi * (k + 0.5) / sites) for k in range(sites))


def _tight_binding_energy(levels: list[float], electrons: int) -> float:
    # Spin-degenerate spatial levels: each spatial orbital holds up to 2 electrons.
    full = electrons // 2
    rem = electrons % 2
    e = 2.0 * sum(levels[:full])
    if rem:
        e += levels[full]
    return float(e)


def _build_hubbard_basis(sites: int, n_alpha: int, n_beta: int) -> list[int]:
    # Occupations encoded as bitmasks: low `sites` bits alpha, high `sites` bits beta.
    alpha_states = []
    for comb in itertools.combinations(range(sites), n_alpha):
        miss = 0
        for i in comb:
            miss |= 1 << i
        alpha_states.append(miss)
    beta_states = []
    for comb in itertools.combinations(range(sites), n_beta):
        miss = 0
        for j in comb:
            miss |= 1 << (sites + j)
        beta_states.append(miss)
    return [a | b for a in alpha_states for b in beta_states]


def _apply_hubbard(basis: list[int], idx: dict[int, int], sites: int, n_alpha: int, n_beta: int,
                   *, t: float, intercell: float, u: float, boundary: str):
    """Build dense Hamiltonian for the given fixed (N_alpha, N_beta) sector."""
    import numpy as np

    dim = len(basis)
    h = np.zeros((dim, dim), dtype=float)
    edges: list[tuple[int, int, float]] = []
    for i in range(sites - 1):
        amp = intercell if (i % 2 == 1) else t
        edges.append((i, i + 1, amp))
    if boundary == "periodic" and sites > 2:
        # Close ring; use intercell pattern consistent with dimerized chain.
        amp = intercell if ((sites - 1) % 2 == 1) else t
        edges.append((sites - 1, 0, amp))
    for col, state in enumerate(basis):
        # Diagonal: Hubbard U on doubly occupied sites.
        double = 0
        for i in range(sites):
            a = (state >> i) & 1
            b = (state >> (sites + i)) & 1
            if a and b:
                double += 1
        h[col, col] += u * double
        # Hopping for alpha and beta spin channels with open-chain fermion sign.
        for spin in range(2):
            offset = spin * sites
            for i, j, amp in edges:
                bi = (state >> (offset + i)) & 1
                bj = (state >> (offset + j)) & 1
                if bi != bj:
                    new_state = state
                    if bi:
                        new_state &= ~(1 << (offset + i))
                        new_state |= 1 << (offset + j)
                        # sign: number of occupied orbitals between i and j in this spin sector
                        lo, hi = (i, j)
                        mask_bits = [k for k in range(lo + 1, hi) if (state >> (offset + k)) & 1]
                        sign = -1.0 if len(mask_bits) % 2 else 1.0
                    else:
                        new_state &= ~(1 << (offset + j))
                        new_state |= 1 << (offset + i)
                        lo, hi = (j, i)
                        mask_bits = [k for k in range(lo + 1, hi) if (state >> (offset + k)) & 1]
                        sign = -1.0 if len(mask_bits) % 2 else 1.0
                    row = idx.get(new_state)
                    if row is not None:
                        h[row, col] += -amp * sign
    return h


def _sector_ground_energy(cfg: dict[str, Any], n_alpha: int, n_beta: int) -> float:
    import numpy as np

    sites = int(cfg["sites"])
    if n_alpha < 0 or n_beta < 0 or n_alpha > sites or n_beta > sites:
        raise PeriodicModelError("invalid_problem", "invalid spin sector")
    basis = _build_hubbard_basis(sites, n_alpha, n_beta)
    if not basis:
        raise PeriodicModelError("invalid_problem", "empty spin sector")
    idx = {state: i for i, state in enumerate(basis)}
    h = _apply_hubbard(
        basis, idx, sites, n_alpha, n_beta,
        t=float(cfg["hopping"]), intercell=float(cfg["intercell_hopping"]),
        u=float(cfg["onsite"]), boundary=str(cfg["boundary"]),
    )
    vals = np.linalg.eigvalsh(h)
    return float(vals[0])


def _sector_for_electrons(electrons: int, sites: int) -> tuple[int, int]:
    # Choose the lowest-spin compatible sector.
    n_alpha = (electrons + 1) // 2
    n_beta = electrons - n_alpha
    if n_alpha > sites or n_beta > sites:
        raise PeriodicModelError("invalid_problem", "electron count incompatible with site count")
    return n_alpha, n_beta


def _sector_energy_with_spin_choices(cfg: dict[str, Any], electrons: int) -> tuple[float, int, int]:
    """Ground energy over all compatible (N_alpha,N_beta) Sz sectors."""
    sites = int(cfg["sites"])
    best: tuple[float, int, int] | None = None
    for n_alpha in range(max(0, electrons - sites), min(sites, electrons) + 1):
        n_beta = electrons - n_alpha
        if n_beta < 0 or n_beta > sites:
            continue
        e = _sector_ground_energy(cfg, n_alpha, n_beta)
        if best is None or e < best[0] - 1e-10:
            best = (e, n_alpha, n_beta)
    if best is None:
        raise PeriodicModelError("invalid_problem", "no spin sector for electron count")
    return best


def run_periodic_band_gap(spec: dict[str, Any], *, store: Any | None = None) -> dict[str, Any]:
    """Run exact-diagonalization Hubbard/tight-binding band gap on a 1D chain."""
    try:
        cfg = _validate_spec(spec)
    except PeriodicModelError as exc:
        return {"success": False, "kind": "periodic_band_gap", "error": str(exc), "error_code": exc.code}
    sites = int(cfg["sites"])
    electrons = int(cfg["electrons"])
    if electrons < 1 or electrons > 2 * sites - 1:
        return {"success": False, "kind": "periodic_band_gap",
                "error": "band gap requires at least one electron and one hole (1 <= electrons <= 2*sites-1)",
                "error_code": "invalid_problem"}
    try:
        e_n, na_n, nb_n = _sector_energy_with_spin_choices(cfg, electrons)
        e_minus, na_m, nb_m = _sector_energy_with_spin_choices(cfg, electrons - 1)
        e_plus, na_p, nb_p = _sector_energy_with_spin_choices(cfg, electrons + 1)
    except PeriodicModelError as exc:
        return {"success": False, "kind": "periodic_band_gap", "error": str(exc), "error_code": exc.code}
    interacting_gap = float(e_plus + e_minus - 2.0 * e_n)
    # Non-interacting tight-binding anchor: for U=0 this equals the finite-chain
    # HOMO-LUMO addition gap. For U>0 it is the non-interacting reference gap.
    nonint_e_n = _tight_binding_energy(_tight_binding_levels(sites, str(cfg["boundary"]), float(cfg["hopping"])), electrons)
    # Dimerized SSH-like infinite-chain analytic optical gap is 2*|t1 - t2| when
    # t1/t2 alternate; for uniform t1==t2 the gap is zero.
    ssh_gap = 2.0 * abs(float(cfg["hopping"]) - float(cfg["intercell_hopping"])) if str(cfg["boundary"]) == "periodic" else None
    if abs(float(cfg["hopping"]) - float(cfg["intercell_hopping"])) < 1e-12:
        ssh_gap = 0.0 if str(cfg["boundary"]) == "periodic" else None
    levels = _tight_binding_levels(sites, str(cfg["boundary"]), float(cfg["hopping"]))
    full = electrons // 2
    if electrons % 2 == 0 and 0 < full < sites:
        tb_homo_lumo = float(levels[full] - levels[full - 1])
    else:
        tb_homo_lumo = None
    out: dict[str, Any] = {
        "success": True,
        "kind": "periodic_band_gap",
        "result_version": "experiment-result-v1",
        "model": cfg["model"],
        "sites": sites,
        "boundary": cfg["boundary"],
        "electrons": electrons,
        "half_filling": bool(electrons == sites),
        "hopping": float(cfg["hopping"]),
        "intercell_hopping": float(cfg["intercell_hopping"]),
        "onsite": float(cfg["onsite"]),
        "ground_energy_hartree": float(e_n),
        "electron_removal_energy_hartree": float(e_minus),
        "electron_addition_energy_hartree": float(e_plus),
        "interacting_charge_gap_hartree": interacting_gap,
        "interacting_charge_gap_ev": interacting_gap * 27.211386245988,
        "noninteracting_ground_energy_hartree": float(nonint_e_n),
        "tight_binding_homo_lumo_gap_hartree": tb_homo_lumo,
        "ssh_infinite_chain_gap_hartree": ssh_gap,
        "sectors": {
            "N": [na_n, nb_n], "N-1": [na_m, nb_m], "N+1": [na_p, nb_p],
        },
        "method": "Exact diagonalization of 1D extended Hubbard model (fixed particle sectors)",
        "measured": False,
        "hardware": False,
        "claimable": False,
        "evidence_class": "periodic_model_exact_diagonalization",
        "limitations": (
            "Toy 1D finite-chain Hubbard/tight-binding exact diagonalization (sites<=6). "
            "Not plane-wave DFT, not a crystal material calculation, and the noninteracting "
            "tight-binding anchor is a finite-model reference, not a DFT band structure."
        ),
        "error_message": "",
    }
    problem_for_prov = {
        "schema": "kubona.chemistry.problem/v1",
        "system": {
            "formula": "periodic_model_1d",
            "charge": 0, "spin": 0,
            "geometry": {"format": "atom", "data": "H 0 0 0; H 0 0 1.0", "units": "angstrom"},
        },
        "method": {"driver": "fci", "basis": "sto-3g"},
        "metadata": {"periodic_model": cfg},
    }
    try:
        return attach_provenance(
            out, problem_for_prov, store=store,
            payloads={"periodic_model": cfg, "gap": {
                "interacting_charge_gap_hartree": interacting_gap,
                "noninteracting_reference_hartree": tb_homo_lumo,
            }},
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "periodic_band_gap",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal")}


__all__ = ["PeriodicModelError", "run_periodic_band_gap"]
