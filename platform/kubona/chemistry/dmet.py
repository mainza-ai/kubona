"""Single-fragment DMET embedding with FCI/CCSD impurity solvers (C2.6).

Implements bounded density-matrix embedding theory for closed-shell molecules:

  * Löwdin orthonormal orbital basis; fragment AOs define the fragment
    subspace; the environment block of the spin 1-RDM yields fractional bath
    orbitals (0 < lambda < 1) and frozen core modes (lambda ~ 1, included via
    their Hartree-Fock potential and energy constant).
  * Impurity Hamiltonian for fragment + bath is solved by exact FCI
    (``impurity_solver="fci"``, default) or a real restricted CCSD calculation
    (``impurity_solver="ccsd"``).
  * ``dmet_mode="one_shot"`` (default) uses the RHF bath directly;
    ``dmet_mode="self_consistent"`` solves for a fragment-block correlation
    potential ``u`` so the global mean-field fragment spin 1-RDM matches the
    correlated impurity fragment 1-RDM (bounded least-squares self-consistency,
    fail-closed when it does not converge).

Bounded gas-phase closed-shell single-fragment lane (<=12 AOs, <=10 impurity
orbitals; self-consistency capped at <=4 fragment AOs). No open-shell/PCM/
periodic cells and no hardware/QPU claim.
"""

from __future__ import annotations

import math
import sys
import types
from typing import Any

from .challenger import resolve_solvent
from .constants import MOLECULAR_BASIS_ALLOWLIST_V1
from .geometry import atom_from_problem
from .problem import ProblemValidationError, require_supported_problem
from .provenance import attach_provenance

DMET_SCHEMA = "kubona.chemistry.dmet/v1"
MAX_DMET_AO = 12
MAX_DMET_IMPURITY_ORBITALS = 10
MAX_DMET_SC_FRAGMENT_ORBITALS = 4
MAX_DMET_FRAGMENTS = 4
MAX_DMET_MULTI_SC_PARAMS = 24
DMET_SC_TOL = 1e-5


class _ImpurityMF:
    """Minimal RHF-compatible mean-field object for PySCF CCSD on an impurity."""

    def __init__(
        self,
        *,
        h1: Any,
        eri: Any,
        e_const: float,
        mo_coeff: Any,
        mo_energy: Any,
        mo_occ: Any,
        e_tot: float,
        nimp: int,
        nocc: int,
    ) -> None:
        self._h1 = h1
        self._eri = eri
        self._e_const = float(e_const)
        self.mo_coeff = mo_coeff
        self.mo_energy = mo_energy
        self.mo_occ = mo_occ
        self.e_tot = float(e_tot)
        self.converged = True
        self.max_memory = 4000
        self.chkfile = ""
        self.mol = types.SimpleNamespace(
            nelectron=2 * int(nocc), verbose=0, stdout=sys.stdout,
            incore_anyway=False, nao_nr=lambda: int(nimp), charge=0, spin=0,
        )

    def istype(self, name: str) -> bool:
        return name == "RHF"

    def remove_soscf(self) -> "_ImpurityMF":
        return self

    def energy_nuc(self) -> float:
        return self._e_const

    def get_hcore(self) -> Any:
        return self._h1

    def make_rdm1(self, mo_coeff: Any = None, mo_occ: Any = None) -> Any:
        import numpy as np
        c = self.mo_coeff if mo_coeff is None else mo_coeff
        occ = self.mo_occ if mo_occ is None else mo_occ
        return np.asarray(c * occ, dtype=float) @ np.asarray(c, dtype=float).T

    def get_veff(self, mol: Any, dm: Any) -> Any:
        import numpy as np
        dm_arr = np.asarray(dm, dtype=float)
        vj = np.einsum("pqrs,rs->pq", self._eri, dm_arr)
        vk = np.einsum("prsq,rs->pq", self._eri, dm_arr)
        return vj - 0.5 * vk

    def get_fock(self, vhf: Any = None, dm: Any = None) -> Any:
        import numpy as np
        if vhf is None:
            vhf = self.get_veff(None, dm)
        return np.asarray(self._h1, dtype=float) + np.asarray(vhf, dtype=float)

    def energy_tot(self, dm: Any = None, vhf: Any = None) -> float:
        import numpy as np
        if dm is None:
            dm = self.make_rdm1()
        dm_arr = np.asarray(dm, dtype=float)
        if vhf is None:
            vhf = self.get_veff(None, dm_arr)
        return float(
            self._e_const
            + 0.5 * np.einsum("ij,ji->", dm_arr, self.get_hcore() + np.asarray(vhf, dtype=float))
        )


def _build_impurity(
    *,
    dm_total: Any,
    F: list[int],
    E: list[int],
    nao: int,
    invsh: Any,
    sh: Any,
    hcore: Any,
    eri_ao: Any,
    enuc: float,
    scf_hf: Any,
    mol: Any,
) -> dict[str, Any]:
    """Construct the impurity Hamiltonian/bath from a global density matrix."""
    import numpy as np

    gamma_spin = sh @ (np.asarray(dm_total, dtype=float) / 2.0) @ sh
    env_eigs = np.zeros(0, dtype=float)
    bath_vecs: list[Any] = []
    core_vecs: list[Any] = []
    if E:
        g_ee = gamma_spin[np.ix_(E, E)]
        env_eigs, env_vecs = np.linalg.eigh(g_ee)
        tol = 1e-6
        for ev, vec in zip(env_eigs, env_vecs.T):
            full = np.zeros(nao, dtype=float)
            full[E] = vec
            if ev > tol and ev < 1.0 - tol:
                bath_vecs.append(full)
            elif ev >= 1.0 - tol:
                core_vecs.append(full)
            elif ev < -tol:
                raise RuntimeError(f"negative environment 1-RDM eigenvalue {ev:.3e}")
    nfrag = len(F)
    nbath = len(bath_vecs)
    nimp = nfrag + nbath
    if nimp < 1 or nimp > MAX_DMET_IMPURITY_ORBITALS:
        raise ProblemValidationError(
            "unsupported_active_space",
            f"DMET impurity has {nimp} orbitals (cap {MAX_DMET_IMPURITY_ORBITALS})",
        )
    B = np.zeros((nao, nimp), dtype=float)
    for j, idx in enumerate(F):
        B[idx, j] = 1.0
    for j, vec in enumerate(bath_vecs):
        B[:, nfrag + j] = vec
    C_imp = invsh @ B
    h_imp = C_imp.T @ hcore @ C_imp
    eri_imp = np.einsum(
        "pqrs,pi,qj,rk,sl->ijkl", eri_ao, C_imp, C_imp, C_imp, C_imp, optimize=True,
    )
    e_const = float(enuc)
    veff_core_energy = 0.0
    if core_vecs:
        C_core = invsh @ np.column_stack(core_vecs)
        D_core = 2.0 * (C_core @ C_core.T)
        veff_core = np.asarray(scf_hf.get_veff(mol, D_core), dtype=float)
        h_imp = h_imp + (C_imp.T @ veff_core @ C_imp)
        veff_core_energy = float(0.5 * np.einsum("ij,ji->", D_core, veff_core))
        e_const += float(np.einsum("ij,ji->", D_core, hcore)) + veff_core_energy
    frac_evals = [float(ev) for ev in env_eigs if 1e-6 < ev < 1.0 - 1e-6]
    trace_frag_spin = float(np.trace(gamma_spin[np.ix_(F, F)]))
    impurity_elec_raw = 2.0 * trace_frag_spin + 2.0 * float(sum(frac_evals))
    n_imp_elec = int(round(impurity_elec_raw))
    if abs(impurity_elec_raw - n_imp_elec) > 0.05:
        raise RuntimeError(
            f"non-integer impurity electron count {impurity_elec_raw:.6f} (DMET bath inconsistent)"
        )
    if n_imp_elec <= 0 or n_imp_elec > 2 * nimp or n_imp_elec % 2 != 0:
        raise ProblemValidationError(
            "unsupported_active_space",
            f"DMET impurity electron count {n_imp_elec} incompatible with {nimp} orbitals "
            "(closed-shell requires even in (0,2*nimp))",
        )
    nocc_imp = n_imp_elec // 2
    imp_dim = math.comb(nimp, nocc_imp) ** 2
    if imp_dim > 8192:
        raise ProblemValidationError(
            "unsupported_active_space",
            f"DMET impurity determinant dimension {imp_dim} exceeds cap 8192",
        )
    return {
        "gamma_spin": gamma_spin,
        "env_eigs": env_eigs,
        "bath_vecs": bath_vecs,
        "core_vecs": core_vecs,
        "nfrag": nfrag,
        "nbath": nbath,
        "nimp": nimp,
        "C_imp": C_imp,
        "h_imp": h_imp,
        "eri_imp": eri_imp,
        "e_const": float(e_const),
        "veff_core_energy": float(veff_core_energy),
        "frac_evals": frac_evals,
        "trace_frag_spin": trace_frag_spin,
        "impurity_elec_raw": float(impurity_elec_raw),
        "n_imp_elec": int(n_imp_elec),
        "nocc_imp": int(nocc_imp),
        "imp_dim": int(imp_dim),
    }


def _solve_impurity(imp: dict[str, Any], solver: str) -> dict[str, Any]:
    """Solve the impurity Hamiltonian with exact FCI or restricted CCSD."""
    import numpy as np

    h_imp = imp["h_imp"]
    eri_imp = imp["eri_imp"]
    nimp = int(imp["nimp"])
    nocc = int(imp["nocc_imp"])
    e_const = float(imp["e_const"])
    if solver == "fci":
        from pyscf import fci

        e_imp, ci = fci.direct_spin1.kernel(
            h_imp, eri_imp, nimp, (nocc, nocc), ecore=e_const,
        )
        dm1_total, dm2_total = fci.direct_spin1.make_rdm12(ci, nimp, (nocc, nocc))
        dm1_total = np.asarray(dm1_total, dtype=float)
        dm2_total = np.asarray(dm2_total, dtype=float)
        return {
            "energy": float(e_imp),
            "dm1_spin": dm1_total / 2.0,
            "dm1_total": dm1_total,
            "rdm2_total": dm2_total,
            "extra": {
                "impurity_hf_energy_hartree": None,
                "impurity_correlation_energy_hartree": None,
                "impurity_ccsd_converged": None,
            },
        }
    if solver != "ccsd":
        raise ValueError(f"unsupported DMET impurity solver {solver!r}")

    from pyscf import cc

    emo, cmo = np.linalg.eigh(h_imp)
    dm = 2.0 * (cmo[:, :nocc] @ cmo[:, :nocc].T)
    e_hf = float(e_const)
    converged = False
    for _ in range(200):
        vj = np.einsum("pqrs,rs->pq", eri_imp, dm)
        vk = np.einsum("prsq,rs->pq", eri_imp, dm)
        fock = h_imp + vj - 0.5 * vk
        emo, cmo = np.linalg.eigh(fock)
        dm_new = 2.0 * (cmo[:, :nocc] @ cmo[:, :nocc].T)
        e_hf = float(e_const + 0.5 * np.einsum("ij,ji->", dm_new, h_imp + fock))
        if float(np.max(np.abs(dm_new - dm))) < 1e-10:
            dm = dm_new
            converged = True
            break
        dm = dm_new
    if not converged:
        raise RuntimeError("impurity RHF reference did not converge for CCSD")
    occ = np.asarray([2.0] * nocc + [0.0] * (nimp - nocc), dtype=float)
    mf = _ImpurityMF(
        h1=h_imp, eri=eri_imp, e_const=e_const, mo_coeff=cmo,
        mo_energy=emo, mo_occ=occ, e_tot=e_hf, nimp=nimp, nocc=nocc,
    )
    mycc = cc.CCSD(mf)
    mycc.conv_tol = 1e-8
    mycc.max_cycle = 100
    mycc.kernel()
    if not bool(getattr(mycc, "converged", False)):
        raise RuntimeError("impurity CCSD did not converge")
    dm1_total = np.asarray(mycc.make_rdm1(ao_repr=True), dtype=float)
    dm2_total = np.asarray(mycc.make_rdm2(ao_repr=True), dtype=float)
    return {
        "energy": float(mycc.e_tot),
        "dm1_spin": dm1_total / 2.0,
        "dm1_total": dm1_total,
        "rdm2_total": dm2_total,
        "extra": {
            "impurity_hf_energy_hartree": float(e_hf),
            "impurity_correlation_energy_hartree": float(mycc.e_corr),
            "impurity_ccsd_converged": True,
        },
    }


def _reconstruct_symmetric(vector: Any, nfrag: int) -> Any:
    import numpy as np
    u = np.zeros((nfrag, nfrag), dtype=float)
    k = 0
    for i in range(nfrag):
        for j in range(i, nfrag):
            u[i, j] = u[j, i] = float(vector[k])
            k += 1
    return u


def _pack_symmetric(matrix: Any, nfrag: int) -> Any:
    import numpy as np
    vals = [float(matrix[i, j]) for i in range(nfrag) for j in range(i, nfrag)]
    return np.asarray(vals, dtype=float)


def _fragment_democratic_energy(*, hcore: Any, imp: dict[str, Any], solved: dict[str, Any], nfrag: int) -> float:
    """Democratic fragment energy Eq. (28) of Wouters et al., JCTC 2016."""
    import numpy as np

    c_imp = imp["C_imp"]
    t_imp = c_imp.T @ hcore @ c_imp
    h_imp = imp["h_imp"]
    eri_imp = imp["eri_imp"]
    r1 = solved["dm1_total"]
    r2 = solved["rdm2_total"]
    energy = 0.0
    for p in range(int(nfrag)):
        energy += 0.5 * float(np.dot(t_imp[p] + h_imp[p], r1[:, p]))
        energy += 0.5 * float(np.einsum("qrs,qrs->", eri_imp[p], r2[p]))
    return float(energy)


def _run_multifragment_dmet(
    *,
    norm: dict[str, Any],
    mol: Any,
    mf: Any,
    atom: str,
    nao: int,
    sh: Any,
    invsh: Any,
    hcore: Any,
    eri_ao: Any,
    enuc: float,
    basis: str,
    charge: int,
    fragment_groups: list[list[int]],
    dmet_mode: str,
    impurity_solver: str,
    store: Any | None,
) -> dict[str, Any]:
    """Bounded multi-fragment closed-shell DMET with democratic total energy."""
    import numpy as np
    from pyscf import fci, mcscf
    from pyscf.scf import hf as scf_hf

    ao_atoms = [int(lab.split()[0]) for lab in mol.ao_labels()]
    fragments: list[dict[str, Any]] = []
    try:
        for grp in fragment_groups:
            atoms = sorted(int(a) for a in grp)
            frag_aos = [i for i, a in enumerate(ao_atoms) if a in set(atoms)]
            env_aos = [i for i, a in enumerate(ao_atoms) if a not in set(atoms)]
            if not frag_aos:
                raise ProblemValidationError("invalid_problem", f"fragment atoms {atoms} have no basis functions")
            nfrag_i = len(frag_aos)
            if dmet_mode == "self_consistent" and nfrag_i > MAX_DMET_SC_FRAGMENT_ORBITALS:
                raise ProblemValidationError(
                    "unsupported_active_space",
                    f"self-consistent DMET caps each fragment at {MAX_DMET_SC_FRAGMENT_ORBITALS} AOs (fragment {atoms} has {nfrag_i})",
                )
            fragments.append({"atoms": atoms, "F": frag_aos, "E": env_aos, "nfrag": nfrag_i})
    except ProblemValidationError as exc:
        return {"success": False, "kind": "embedding_offline", "error": str(exc), "error_code": exc.code}
    n_sc_params = sum(f["nfrag"] * (f["nfrag"] + 1) // 2 for f in fragments)
    if dmet_mode == "self_consistent" and n_sc_params > MAX_DMET_MULTI_SC_PARAMS:
        return {"success": False, "kind": "embedding_offline",
                "error": f"multi-fragment self-consistent DMET parameter count {n_sc_params} exceeds cap {MAX_DMET_MULTI_SC_PARAMS}",
                "error_code": "resource_constraint"}

    def solve_fragments(dm_global: Any) -> list[dict[str, Any]]:
        solved_list: list[dict[str, Any]] = []
        for fr in fragments:
            imp = _build_impurity(
                dm_total=dm_global, F=fr["F"], E=fr["E"], nao=nao, invsh=invsh, sh=sh,
                hcore=hcore, eri_ao=eri_ao, enuc=enuc, scf_hf=scf_hf, mol=mol,
            )
            solved = _solve_impurity(imp, impurity_solver)
            e_frag = _fragment_democratic_energy(
                hcore=hcore, imp=imp, solved=solved, nfrag=fr["nfrag"],
            )
            solved_list.append({"imp": imp, "solved": solved, "fragment_energy": e_frag})
        return solved_list

    try:
        sc_meta: dict[str, Any] = {}
        u_fragments = [np.zeros((fr["nfrag"], fr["nfrag"]), dtype=float) for fr in fragments]
        if dmet_mode == "one_shot":
            dm_global = np.asarray(mf.make_rdm1(), dtype=float)
            solved_results = solve_fragments(dm_global)
            sc_residual = 0.0
            sc_evals = 1
        else:
            from scipy.optimize import least_squares

            class _DMETMultiRHF(scf_hf.RHF):
                def __init__(self, mol_in: Any, u_ao: Any):
                    super().__init__(mol_in)
                    self.u_ao = np.asarray(u_ao, dtype=float)

                def get_hcore(self, mol: Any = None) -> Any:
                    return scf_hf.get_hcore(mol if mol is not None else self.mol) + self.u_ao

            cache: dict[str, Any] = {"results": None, "u": None}

            def _split(vector: Any) -> list[Any]:
                out = []
                k = 0
                for fr in fragments:
                    npar = fr["nfrag"] * (fr["nfrag"] + 1) // 2
                    out.append(_reconstruct_symmetric(vector[k:k + npar], fr["nfrag"]))
                    k += npar
                return out

            def _to_ao(us: list[Any]) -> Any:
                u_total = np.zeros((nao, nao), dtype=float)
                for fr, u_frag in zip(fragments, us):
                    u_loc = np.zeros((nao, nao), dtype=float)
                    for a, i in enumerate(fr["F"]):
                        for b, j in enumerate(fr["F"]):
                            u_loc[i, j] = u_frag[a, b]
                    u_total += sh @ u_loc @ sh
                return u_total

            def evaluate(x: Any) -> Any:
                us = _split(x)
                mfu = _DMETMultiRHF(mol, _to_ao(us))
                mfu.conv_tol = 1e-10
                mfu.max_cycle = 200
                mfu.verbose = 0
                mfu.kernel()
                if not mfu.converged:
                    raise RuntimeError("global RHF with multi-fragment correlation potentials did not converge")
                dm = np.asarray(mfu.make_rdm1(), dtype=float)
                results_i = solve_fragments(dm)
                resids = []
                for fr, item in zip(fragments, results_i):
                    g_glob = item["imp"]["gamma_spin"][np.ix_(fr["F"], fr["F"])]
                    g_imp = item["solved"]["dm1_spin"][:fr["nfrag"], :fr["nfrag"]]
                    resids.append(_pack_symmetric(g_glob - g_imp, fr["nfrag"]))
                cache["results"] = results_i
                cache["u"] = us
                return np.concatenate(resids)

            try:
                result = least_squares(
                    evaluate, np.zeros(n_sc_params, dtype=float), method="lm",
                    xtol=1e-9, ftol=1e-9, gtol=1e-9, max_nfev=max(24, 8 * n_sc_params),
                )
            except Exception as exc:  # noqa: BLE001
                return {"success": False, "kind": "embedding_offline",
                        "error": f"multi-fragment self-consistent DMET evaluation failed: {type(exc).__name__}: {exc}",
                        "error_code": "numerical_error"}
            final_resid = np.asarray(result.fun, dtype=float)
            sc_residual = float(np.linalg.norm(final_resid))
            sc_evals = int(getattr(result, "nfev", 0))
            if not bool(getattr(result, "success", False)) or sc_residual > DMET_SC_TOL:
                return {"success": False, "kind": "embedding_offline",
                        "error": f"multi-fragment self-consistent DMET did not converge: residual {sc_residual:.3e} (tol {DMET_SC_TOL:.1e}, nfev {sc_evals})",
                        "error_code": "numerical_error"}
            if cache["results"] is None or cache["u"] is None:
                evaluate(result.x)
            solved_results = cache["results"]
            u_fragments = cache["u"]
            sc_meta = {
                "converged": True,
                "residual_frobenius": float(sc_residual),
                "tolerance": float(DMET_SC_TOL),
                "evaluations": int(sc_evals),
                "n_parameters": int(n_sc_params),
                "correlation_potentials_fragment_hartree": [
                    [[float(v) for v in row] for row in u] for u in u_fragments
                ],
            }
        total_energy = float(enuc + sum(item["fragment_energy"] for item in solved_results))
    except ProblemValidationError as exc:
        return {"success": False, "kind": "embedding_offline", "error": str(exc), "error_code": exc.code}
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "embedding_offline",
                "error": f"multi-fragment DMET impurity solve failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}

    full_fci: float | None = None
    canonical_casci: float | None = None
    active_out: dict[str, Any] | None = None
    try:
        if nao <= 8:
            full_fci = float(fci.FCI(mf).kernel()[0])
        active = norm["method"].get("active_space")
        if isinstance(active, dict):
            ncas = int(active.get("ncas"))
            nelecas = int(active.get("nelecas"))
            if 1 <= ncas <= 6 and 0 < nelecas <= 2 * ncas and nelecas % 2 == 0:
                canonical_casci = float(mcscf.CASCI(mf, ncas, nelecas).kernel()[0])
                active_out = {"ncas": ncas, "nelecas": nelecas, "full_space": False,
                              "selection_method": active.get("selection_method", "manual"),
                              "orbitals": active.get("orbitals", "canonical")}
    except Exception:  # noqa: BLE001
        pass

    delta_canon = abs(total_energy - canonical_casci) * 1000.0 if canonical_casci is not None else None
    delta_full = abs(total_energy - full_fci) * 1000.0 if full_fci is not None else None
    scheme_name = f"dmet_multifragment_{dmet_mode}_{impurity_solver}_v1"
    solver_label = "exact_fci_impurity" if impurity_solver == "fci" else "ccsd_impurity"
    fragments_out: list[dict[str, Any]] = []
    for fr, item, u_frag in zip(fragments, solved_results, u_fragments):
        imp = item["imp"]
        solved = item["solved"]
        row = {
            "atoms": fr["atoms"],
            "fragment_ao_indices": fr["F"],
            "environment_ao_indices": fr["E"],
            "n_fragment_orbitals": int(fr["nfrag"]),
            "n_bath_orbitals": int(imp["nbath"]),
            "n_core_orbitals": len(imp["core_vecs"]),
            "n_impurity_orbitals": int(imp["nimp"]),
            "impurity_electrons_raw": float(imp["impurity_elec_raw"]),
            "impurity_electrons": int(imp["n_imp_elec"]),
            "impurity_determinant_dim": int(imp["imp_dim"]),
            "core_constant_energy_hartree": float(imp["e_const"]),
            "core_effective_potential_energy_hartree": float(imp["veff_core_energy"]),
            "bath_occupations": [round(x, 10) for x in imp["frac_evals"]],
            "environment_1rdm_eigenvalues": [round(float(x), 10) for x in imp["env_eigs"]],
            "fragment_energy_hartree": float(item["fragment_energy"]),
            "impurity_energy_hartree": float(solved["energy"]),
        }
        if dmet_mode == "self_consistent":
            row["correlation_potential_fragment_hartree"] = [
                [float(v) for v in r] for r in u_frag
            ]
        fragments_out.append(row)
    first = fragments_out[0]
    first_imp = solved_results[0]["imp"]
    extra_solver = solved_results[0]["solved"]["extra"]
    rhf_energy = float(mf.e_tot)
    out: dict[str, Any] = {
        "success": True,
        "kind": "embedding_offline",
        "result_version": "experiment-result-v1",
        "schema_version": DMET_SCHEMA,
        "molecule": norm["system"].get("formula") or "custom",
        "atom": atom,
        "basis": basis,
        "charge": charge,
        "spin": 0,
        "fragment_atoms": sorted(a for grp in fragment_groups for a in grp),
        "fragment_groups": [sorted(int(a) for a in grp) for grp in fragment_groups],
        "n_fragments": len(fragments_out),
        "solvent": None,
        "environment_model": "gas_phase",
        "active_space": active_out or {"ncas": int(first_imp["nimp"]), "nelecas": int(first_imp["n_imp_elec"]), "full_space": False},
        "embedding_scheme": scheme_name,
        "solver": solver_label,
        "selected_orbitals": {
            "fragment_ao_indices": first["fragment_ao_indices"],
            "environment_ao_indices": first["environment_ao_indices"],
            "n_core_orbitals": first["n_core_orbitals"],
            "n_bath_orbitals": first["n_bath_orbitals"],
            "n_impurity_orbitals": first["n_impurity_orbitals"],
            "bath_occupations": first["bath_occupations"],
            "environment_1rdm_eigenvalues": first["environment_1rdm_eigenvalues"],
            "n_fragments": len(fragments_out),
        },
        "dmet": {
            "mode": dmet_mode,
            "impurity_solver": solver_label,
            "n_fragments": len(fragments_out),
            "energy_expression": "democratic_interacting_bath_eq28",
            "fragments": fragments_out,
            "n_fragment_orbitals": first["n_fragment_orbitals"],
            "n_bath_orbitals": first["n_bath_orbitals"],
            "n_core_orbitals": first["n_core_orbitals"],
            "n_impurity_orbitals": first["n_impurity_orbitals"],
            "impurity_electrons_raw": first["impurity_electrons_raw"],
            "impurity_electrons": first["impurity_electrons"],
            "impurity_determinant_dim": first["impurity_determinant_dim"],
            "core_constant_energy_hartree": first["core_constant_energy_hartree"],
            "core_effective_potential_energy_hartree": first["core_effective_potential_energy_hartree"],
            "impurity_energy_hartree": first["impurity_energy_hartree"],
            "rhf_energy_hartree": rhf_energy,
            **extra_solver,
            **({"self_consistency": sc_meta} if dmet_mode == "self_consistent" else {}),
        },
        "fragment_energy_hartree": float(total_energy),
        "total_energy_hartree": float(total_energy),
        "canonical_active_space_energy_hartree": canonical_casci,
        "full_system_fci_energy_hartree": full_fci,
        "delta_vs_canonical_mha": delta_canon,
        "delta_vs_full_fci_mha": delta_full,
        "energy": float(total_energy),
        "energy_exact": full_fci if full_fci is not None else (canonical_casci if canonical_casci is not None else rhf_energy),
        "active_space_fci_energy": canonical_casci,
        "fci_exact_energy": full_fci,
        "anchor_mode": "full_fci" if full_fci is not None else ("casci_active_space" if canonical_casci is not None else "rhf"),
        "method": (
            f"Multi-fragment ({len(fragments_out)}) DMET democratic embedding with "
            f"{'exact FCI' if impurity_solver == 'fci' else 'CCSD'} impurity solver"
        ),
        "measured": False,
        "hardware": False,
        "claimable": False,
        "evidence_class": f"dmet_multifragment_{dmet_mode}_{impurity_solver}",
        "limitations": (
            "Bounded gas-phase closed-shell multi-fragment DMET with a complete disjoint atom partition "
            "(<=4 fragments), Lowdin Schmidt bath/core construction per fragment, "
            f"{'exact FCI' if impurity_solver == 'fci' else 'restricted CCSD'} impurity solver, "
            "and democratic Eq. (28) total energy (non-variational; correlation potential acts on each "
            "fragment block). Self-consistency caps each fragment at <=4 AOs and <=24 total parameters. "
            "No open-shell/PCM/periodic cells or hardware/QPU claim; full-system FCI anchor only <=8 AOs."
        ),
        "execution_time_ms": 0.0,
        "error_message": "",
    }
    try:
        return attach_provenance(
            out, norm, store=store,
            payloads={"dmet_summary": {
                "fragment_groups": out["fragment_groups"],
                "fragments": out["dmet"]["fragments"],
                "dmet": {k: v for k, v in out["dmet"].items() if k != "fragments"},
                "total_energy_hartree": float(total_energy),
                "canonical_casci_hartree": canonical_casci,
                "full_fci_hartree": full_fci,
            }},
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "embedding_offline",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal")}


def run_dmet_embedding(spec: dict[str, Any], *, store: Any | None = None) -> dict[str, Any]:
    """Run bounded single-fragment DMET (one-shot or self-consistent) with FCI/CCSD impurity."""
    if not isinstance(spec, dict):
        return {"success": False, "kind": "embedding_offline",
                "error": "DMET spec must be a JSON object", "error_code": "invalid_problem"}
    try:
        norm = require_supported_problem(spec)
        basis = norm["method"]["basis"]
        if basis not in MOLECULAR_BASIS_ALLOWLIST_V1:
            raise ProblemValidationError("unsupported_basis", f"basis {basis!r} not allowlisted")
        charge = int(norm["system"]["charge"])
        spin = int(norm["system"]["spin"])
        if spin != 0:
            raise ProblemValidationError("unsupported_input", "DMET supports closed-shell spin=0 only")
        if not (-2 <= charge <= 2):
            raise ProblemValidationError("unsupported_input", "DMET supports charge in [-2,2]")
        raw_solvent = spec.get("solvent") if spec.get("solvent") is not None else norm["method"].get("solvent")
        if raw_solvent is not None:
            resolve_solvent(raw_solvent)
            raise ProblemValidationError("unsupported_input", "DMET currently supports gas-phase cells only; solvent/PCM is not implemented")
        raw_groups = spec.get("fragment_groups")
        if raw_groups is None and spec.get("fragments") is not None:
            raw_groups = spec.get("fragments")
        fragment_groups: list[list[int]] | None = None
        if raw_groups is not None:
            if not isinstance(raw_groups, list) or not raw_groups or len(raw_groups) > MAX_DMET_FRAGMENTS:
                raise ProblemValidationError("invalid_problem", f"fragment_groups must be a list of 1..{MAX_DMET_FRAGMENTS} atom-index lists")
            checked_groups: list[list[int]] = []
            for grp in raw_groups:
                if not isinstance(grp, list) or not grp or any(isinstance(x, bool) or not isinstance(x, int) for x in grp):
                    raise ProblemValidationError("invalid_problem", "each fragment_groups entry must be a non-empty list of integer atom indices")
                if len(set(grp)) != len(grp):
                    raise ProblemValidationError("invalid_problem", "each fragment_groups entry must not contain duplicates")
                checked_groups.append(list(grp))
            fragment_groups = checked_groups
            fragment_atoms = []
        else:
            fragment_atoms = spec.get("fragment_atoms")
            if not isinstance(fragment_atoms, list) or not fragment_atoms or any(
                isinstance(x, bool) or not isinstance(x, int) for x in fragment_atoms
            ):
                raise ProblemValidationError("invalid_problem", "fragment_atoms must be a non-empty list of integer atom indices")
            if len(set(fragment_atoms)) != len(fragment_atoms):
                raise ProblemValidationError("invalid_problem", "fragment_atoms must not contain duplicates")
        scheme_hint = str(spec.get("embedding_scheme") or spec.get("scheme") or "").strip().lower()
        mode_raw = spec.get("dmet_mode") or spec.get("mode")
        if mode_raw is None:
            mode_raw = "self_consistent" if ("self_consistent" in scheme_hint or scheme_hint.startswith("dmet_sc")) else "one_shot"
        dmet_mode = str(mode_raw).strip().lower()
        if dmet_mode in ("self", "self_consistent", "sc"):
            dmet_mode = "self_consistent"
        elif dmet_mode in ("one_shot", "oneshot"):
            dmet_mode = "one_shot"
        else:
            raise ProblemValidationError("invalid_problem", "dmet_mode must be one_shot or self_consistent")
        solver_raw = spec.get("impurity_solver") or spec.get("dmet_solver")
        if solver_raw is None:
            generic_solver = str(spec.get("solver") or "").strip().lower()
            if generic_solver in ("fci", "ccsd"):
                solver_raw = generic_solver
            elif scheme_hint.endswith("_ccsd"):
                solver_raw = "ccsd"
        impurity_solver = str(solver_raw or "fci").strip().lower()
        if impurity_solver not in ("fci", "ccsd"):
            raise ProblemValidationError("invalid_problem", "impurity_solver must be fci or ccsd")
        _, atom = atom_from_problem(norm)
    except ProblemValidationError as exc:
        return {"success": False, "kind": "embedding_offline", "error": str(exc), "error_code": exc.code}
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "embedding_offline",
                "error": f"DMET preparation failed: {type(exc).__name__}: {exc}",
                "error_code": "invalid_problem"}

    try:
        import numpy as np
        from pyscf import fci, gto, mcscf, scf
        from pyscf.scf import hf as scf_hf
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "embedding_offline",
                "error": f"DMET dependencies unavailable: {type(exc).__name__}: {exc}",
                "error_code": "unsupported_method"}

    try:
        mol = gto.M(atom=atom, basis=basis, charge=charge, spin=0, verbose=0)
        natm = int(mol.natm)
        if fragment_groups is not None:
            flat = [a for grp in fragment_groups for a in grp]
            if any(a < 0 or a >= natm for a in flat):
                raise ProblemValidationError("invalid_problem", f"fragment_groups indices must be in [0,{natm - 1}]")
            if len(set(flat)) != len(flat) or sorted(flat) != list(range(natm)):
                raise ProblemValidationError(
                    "invalid_problem",
                    f"fragment_groups must form a disjoint complete partition of atom indices 0..{natm - 1}",
                )
        elif any(x < 0 or x >= natm for x in fragment_atoms):
            raise ProblemValidationError("invalid_problem", f"fragment_atoms indices must be in [0,{natm - 1}]")
        norb_ao = int(mol.nao_nr())
        if norb_ao > MAX_DMET_AO:
            raise ProblemValidationError(
                "unsupported_active_space",
                f"DMET caps the AO basis at {MAX_DMET_AO} functions (got {norb_ao}); use a smaller molecule/basis",
            )
        mf = scf.RHF(mol)
        mf.conv_tol = 1e-10
        mf.max_cycle = 200
        mf.verbose = 0
        mf.kernel()
        if not mf.converged:
            raise RuntimeError("reference RHF did not converge")
        nao = int(mol.nao_nr())
        nocc_global = int(mol.nelectron) // 2
        if nocc_global < 1 or nocc_global >= nao:
            raise ProblemValidationError("unsupported_active_space", "DMET requires both occupied and virtual orbitals")
        if fragment_groups is not None:
            F: list[int] = []
            E: list[int] = []
        else:
            ao_atoms = [int(lab.split()[0]) for lab in mol.ao_labels()]
            F = [i for i, a in enumerate(ao_atoms) if a in set(fragment_atoms)]
            E = [i for i, a in enumerate(ao_atoms) if a not in set(fragment_atoms)]
            if not F:
                raise ProblemValidationError("invalid_problem", "fragment atoms have no basis functions in this molecule")
        S = np.asarray(mol.intor("int1e_ovlp"), dtype=float)
        evals_s, evecs_s = np.linalg.eigh(S)
        if float(np.min(evals_s)) <= 1e-10:
            raise RuntimeError("AO overlap matrix is not positive definite")
        sh = evecs_s @ np.diag(np.sqrt(evals_s)) @ evecs_s.T
        invsh = evecs_s @ np.diag(1.0 / np.sqrt(evals_s)) @ evecs_s.T
        hcore = np.asarray(mol.intor("int1e_kin"), dtype=float) + np.asarray(mol.intor("int1e_nuc"), dtype=float)
        eri_ao = np.asarray(mol.intor("int2e"), dtype=float)
        enuc = float(mol.energy_nuc())
    except ProblemValidationError as exc:
        return {"success": False, "kind": "embedding_offline", "error": str(exc), "error_code": exc.code}
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "embedding_offline",
                "error": f"DMET reference/integral preparation failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}

    if fragment_groups is not None:
        return _run_multifragment_dmet(
            norm=norm, mol=mol, mf=mf, atom=atom, nao=nao, sh=sh, invsh=invsh, hcore=hcore,
            eri_ao=eri_ao, enuc=enuc, basis=basis, charge=charge,
            fragment_groups=fragment_groups, dmet_mode=dmet_mode,
            impurity_solver=impurity_solver, store=store,
        )

    nfrag = len(F)
    if dmet_mode == "self_consistent" and nfrag > MAX_DMET_SC_FRAGMENT_ORBITALS:
        return {"success": False, "kind": "embedding_offline",
                "error": f"self-consistent DMET caps fragment AOs at {MAX_DMET_SC_FRAGMENT_ORBITALS} (got {nfrag})",
                "error_code": "unsupported_active_space"}

    # Self-consistent DMET uses a fragment-block correlation potential in the global
    # RHF Hamiltonian; one-shot uses the unmodified global RHF density.
    try:
        sc_meta: dict[str, Any] = {}
        if dmet_mode == "one_shot":
            dm_global = np.asarray(mf.make_rdm1(), dtype=float)
            imp = _build_impurity(
                dm_total=dm_global, F=F, E=E, nao=nao, invsh=invsh, sh=sh,
                hcore=hcore, eri_ao=eri_ao, enuc=enuc, scf_hf=scf_hf, mol=mol,
            )
            solved = _solve_impurity(imp, impurity_solver)
            e_dmet = float(solved["energy"])
            dm1_imp = solved["dm1_spin"]
            gamma_global = imp["gamma_spin"]
            sc_residual = 0.0
            sc_evals = 1
            u_frag = np.zeros((nfrag, nfrag), dtype=float)
        else:
            from scipy.optimize import least_squares

            npar = nfrag * (nfrag + 1) // 2

            class _DMETRHF(scf_hf.RHF):
                def __init__(self, mol_in: Any, u_ao: Any):
                    super().__init__(mol_in)
                    self.u_ao = np.asarray(u_ao, dtype=float)

                def get_hcore(self, mol: Any = None) -> Any:
                    return scf_hf.get_hcore(mol if mol is not None else self.mol) + self.u_ao

            cache: dict[str, Any] = {"imp": None, "solved": None, "u": None}

            def evaluate(x: Any) -> Any:
                u_candidate = _reconstruct_symmetric(x, nfrag)
                U = np.zeros((nao, nao), dtype=float)
                for a, i in enumerate(F):
                    for b, j in enumerate(F):
                        U[i, j] = u_candidate[a, b]
                u_ao = sh @ U @ sh
                mfu = _DMETRHF(mol, u_ao)
                mfu.conv_tol = 1e-10
                mfu.max_cycle = 200
                mfu.verbose = 0
                mfu.kernel()
                if not mfu.converged:
                    raise RuntimeError("global RHF with correlation potential did not converge")
                dm = np.asarray(mfu.make_rdm1(), dtype=float)
                imp_i = _build_impurity(
                    dm_total=dm, F=F, E=E, nao=nao, invsh=invsh, sh=sh,
                    hcore=hcore, eri_ao=eri_ao, enuc=enuc, scf_hf=scf_hf, mol=mol,
                )
                solved_i = _solve_impurity(imp_i, impurity_solver)
                g_glob = imp_i["gamma_spin"][np.ix_(F, F)]
                g_imp = solved_i["dm1_spin"][:nfrag, :nfrag]
                resid = _pack_symmetric(g_glob - g_imp, nfrag)
                cache["imp"] = imp_i
                cache["solved"] = solved_i
                cache["u"] = u_candidate
                return resid

            try:
                result = least_squares(
                    evaluate, np.zeros(npar, dtype=float), method="lm",
                    xtol=1e-9, ftol=1e-9, gtol=1e-9, max_nfev=max(24, 8 * npar),
                )
            except Exception as exc:  # noqa: BLE001
                return {"success": False, "kind": "embedding_offline",
                        "error": f"self-consistent DMET evaluation failed: {type(exc).__name__}: {exc}",
                        "error_code": "numerical_error"}
            final_resid = np.asarray(result.fun, dtype=float)
            sc_residual = float(np.linalg.norm(final_resid))
            sc_evals = int(getattr(result, "nfev", 0))
            if not bool(getattr(result, "success", False)) or sc_residual > DMET_SC_TOL:
                return {
                    "success": False, "kind": "embedding_offline",
                    "error": (
                        f"self-consistent DMET did not converge: residual {sc_residual:.3e} "
                        f"(tol {DMET_SC_TOL:.1e}, nfev {sc_evals})"
                    ),
                    "error_code": "numerical_error",
                }
            if cache["imp"] is None or cache["solved"] is None or cache["u"] is None:
                evaluate(result.x)
            imp = cache["imp"]
            solved = cache["solved"]
            u_frag = cache["u"]
            e_dmet = float(solved["energy"])
            dm1_imp = solved["dm1_spin"]
            gamma_global = imp["gamma_spin"]
            sc_meta = {
                "converged": True,
                "residual_frobenius": float(sc_residual),
                "tolerance": float(DMET_SC_TOL),
                "evaluations": int(sc_evals),
                "correlation_potential_fragment_hartree": [
                    [float(x) for x in row] for row in u_frag
                ],
                "fragment_global_spin_1rdm": [
                    [float(x) for x in row] for row in gamma_global[np.ix_(F, F)]
                ],
                "fragment_impurity_spin_1rdm": [
                    [float(x) for x in row] for row in dm1_imp[:nfrag, :nfrag]
                ],
            }
    except ProblemValidationError as exc:
        return {"success": False, "kind": "embedding_offline", "error": str(exc), "error_code": exc.code}
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "embedding_offline",
                "error": f"DMET impurity solve failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}

    # Anchors: full-system FCI when bounded (<=8 AOs); canonical CASCI if an
    # explicit active space is supplied.
    full_fci: float | None = None
    canonical_casci: float | None = None
    active_out: dict[str, Any] | None = None
    try:
        if nao <= 8:
            full_fci = float(fci.FCI(mf).kernel()[0])
        active = norm["method"].get("active_space")
        if isinstance(active, dict):
            ncas = int(active.get("ncas"))
            nelecas = int(active.get("nelecas"))
            if 1 <= ncas <= 6 and 0 < nelecas <= 2 * ncas and nelecas % 2 == 0:
                canonical_casci = float(mcscf.CASCI(mf, ncas, nelecas).kernel()[0])
                active_out = {"ncas": ncas, "nelecas": nelecas, "full_space": False,
                              "selection_method": active.get("selection_method", "manual"),
                              "orbitals": active.get("orbitals", "canonical")}
    except Exception:  # noqa: BLE001 — anchors are optional diagnostics
        pass

    delta_canon = abs(e_dmet - canonical_casci) * 1000.0 if canonical_casci is not None else None
    delta_full = abs(e_dmet - full_fci) * 1000.0 if full_fci is not None else None
    scheme_name = (
        "dmet_oneshot_fci_v1" if dmet_mode == "one_shot" and impurity_solver == "fci"
        else f"dmet_{dmet_mode}_{impurity_solver}_v1"
    )
    solver_label = "exact_fci_impurity" if impurity_solver == "fci" else "ccsd_impurity"
    rhf_energy = float(mf.e_tot)
    extra_solver = solved["extra"]
    out: dict[str, Any] = {
        "success": True,
        "kind": "embedding_offline",
        "result_version": "experiment-result-v1",
        "schema_version": DMET_SCHEMA,
        "molecule": norm["system"].get("formula") or "custom",
        "atom": atom,
        "basis": basis,
        "charge": charge,
        "spin": 0,
        "fragment_atoms": sorted(fragment_atoms),
        "solvent": None,
        "environment_model": "gas_phase",
        "active_space": active_out or {"ncas": int(imp["nimp"]), "nelecas": int(imp["n_imp_elec"]), "full_space": False},
        "embedding_scheme": scheme_name,
        "solver": solver_label,
        "selected_orbitals": {
            "fragment_ao_indices": F,
            "environment_ao_indices": E,
            "n_core_orbitals": len(imp["core_vecs"]),
            "n_bath_orbitals": int(imp["nbath"]),
            "n_impurity_orbitals": int(imp["nimp"]),
            "bath_occupations": [round(x, 10) for x in imp["frac_evals"]],
            "environment_1rdm_eigenvalues": [round(float(x), 10) for x in imp["env_eigs"]],
        },
        "dmet": {
            "mode": dmet_mode,
            "impurity_solver": solver_label,
            "n_fragment_orbitals": nfrag,
            "n_bath_orbitals": int(imp["nbath"]),
            "n_core_orbitals": len(imp["core_vecs"]),
            "n_impurity_orbitals": int(imp["nimp"]),
            "impurity_electrons_raw": float(imp["impurity_elec_raw"]),
            "impurity_electrons": int(imp["n_imp_elec"]),
            "impurity_determinant_dim": int(imp["imp_dim"]),
            "core_constant_energy_hartree": float(imp["e_const"]),
            "core_effective_potential_energy_hartree": float(imp["veff_core_energy"]),
            "impurity_energy_hartree": float(e_dmet),
            "rhf_energy_hartree": rhf_energy,
            **extra_solver,
            **({"self_consistency": sc_meta} if dmet_mode == "self_consistent" else {}),
        },
        "fragment_energy_hartree": float(e_dmet),
        "canonical_active_space_energy_hartree": canonical_casci,
        "full_system_fci_energy_hartree": full_fci,
        "delta_vs_canonical_mha": delta_canon,
        "delta_vs_full_fci_mha": delta_full,
        "energy": float(e_dmet),
        "energy_exact": full_fci if full_fci is not None else (canonical_casci if canonical_casci is not None else rhf_energy),
        "active_space_fci_energy": canonical_casci,
        "fci_exact_energy": full_fci,
        "anchor_mode": "full_fci" if full_fci is not None else ("casci_active_space" if canonical_casci is not None else "rhf"),
        "method": (
            f"{'Self-consistent' if dmet_mode == 'self_consistent' else 'One-shot'} DMET fragment embedding "
            f"with {'exact FCI' if impurity_solver == 'fci' else 'CCSD'} impurity solver"
        ),
        "measured": False,
        "hardware": False,
        "claimable": False,
        "evidence_class": (
            "dmet_oneshot_fci" if dmet_mode == "one_shot" and impurity_solver == "fci"
            else f"dmet_{dmet_mode}_{impurity_solver}"
        ),
        "limitations": (
            "Bounded gas-phase closed-shell single-fragment DMET: Löwdin bath/core partition from the "
            "1-RDM environment block, frozen environment core via Hartree-Fock potential, "
            f"{'exact FCI' if impurity_solver == 'fci' else 'restricted CCSD'} impurity solver, "
            f"{'fragment correlation-potential self-consistency' if dmet_mode == 'self_consistent' else 'one-shot bath'} "
            "(self-consistency capped at <=4 fragment AOs). No open-shell/PCM/periodic cells, "
            "no hardware/QPU claim; full-system FCI anchor only for <=8 AOs."
        ),
        "execution_time_ms": 0.0,
        "error_message": "",
    }
    try:
        return attach_provenance(
            out, norm, store=store,
            payloads={"dmet_summary": {
                "fragment_atoms": sorted(fragment_atoms),
                "selected_orbitals": out["selected_orbitals"],
                "dmet": out["dmet"],
                "fragment_energy_hartree": float(e_dmet),
                "canonical_casci_hartree": canonical_casci,
                "full_fci_hartree": full_fci,
            }},
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "embedding_offline",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal")}


__all__ = [
    "DMET_SCHEMA", "MAX_DMET_AO", "MAX_DMET_IMPURITY_ORBITALS",
    "MAX_DMET_SC_FRAGMENT_ORBITALS", "MAX_DMET_FRAGMENTS", "MAX_DMET_MULTI_SC_PARAMS",
    "DMET_SC_TOL", "run_dmet_embedding",
]
