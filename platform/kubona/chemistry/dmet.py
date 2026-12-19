"""DMET embedding with exact spin-orbital/closed-shell impurity solvers (C2.6).

Implements bounded density-matrix embedding theory:

  * Closed-shell spin=0: Löwdin orthonormal orbital basis; fragment AOs define
    the fragment subspace; the environment block of the spin 1-RDM yields
    fractional bath orbitals (0 < lambda < 1) and frozen core modes
    (lambda ~ 1, included via their Hartree-Fock potential and energy
    constant). Impurity Hamiltonian solved by exact spatial-orbital FCI or a
    real restricted CCSD calculation. ``dmet_mode="one_shot"`` uses the
    RHF/UHF-like bath directly; ``dmet_mode="self_consistent"`` solves for a
    fragment-block correlation potential ``u`` so the global fragment spin
    1-RDM matches the correlated impurity fragment 1-RDM.
  * Open-shell spin>0: spin-resolved (alpha/beta) Löwdin 1-RDM partition with
    spin-dependent fractional bath/core modes, frozen spin-dependent core
    Hartree-Fock potentials, and an exact spin-orbital FCI impurity solver
    (determinants with fixed N_alpha/N_beta; determinant dimension <=512).
    One-shot or self-consistent fragment-block correlation potentials for
    ROHF/UHF references are supported, including complete multi-fragment
    partitions with spin-resolved democratic Eq. (28) total energy; open-shell
    CCSD impurity is not implemented and fails closed.

Bounded gas-phase AO cap <=12, closed-shell impurity orbitals <=10, open-shell
spin-orbitals <=16 and determinant dimension <=512, self-consistency capped at
<=4 fragment AOs and <=24 total parameters. No PCM/periodic cells and no
hardware/QPU claim.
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
MAX_DMET_OPEN_SHELL_SPIN_ORBITALS = 16
MAX_DMET_OPEN_SHELL_DIM = 512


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


def _fermion_apply(mask: int, ops: list[tuple[str, int]]) -> tuple[int | None, float]:
    """Apply a right-to-left product of fermionic c/d operators to a bitmask."""
    m = int(mask)
    sign = 1.0
    for kind, orb in ops:
        bit = 1 << orb
        if kind == "c":
            if m & bit:
                return None, 0.0
            if (m & (bit - 1)).bit_count() & 1:
                sign = -sign
            m |= bit
        else:
            if not (m & bit):
                return None, 0.0
            if (m & (bit - 1)).bit_count() & 1:
                sign = -sign
            m &= ~bit
    return m, sign


def _solve_spin_orbital_fci(
    *,
    h_a: Any,
    h_b: Any,
    eri_aa: Any,
    eri_bb: Any,
    eri_ab: Any,
    na: int,
    nb: int,
    n_alpha: int,
    n_beta: int,
    e_core: float,
) -> dict[str, Any]:
    """Exact ground-state FCI in a spin-orbital basis with separate alpha/beta orbitals.

    Alpha spin-orbitals are indices 0..na-1 with one-body ``h_a`` and spatial
    integrals ``eri_aa``; beta spin-orbitals are na..na+nb-1 with ``h_b`` and
    ``eri_bb``; cross-spin integrals are ``eri_ab[i,j,k,l] = (i_a j_a | k_b l_b)``.
    Returns the exact FCI energy (including ``e_core``) and spin-separated
    1-RDMs ``dm1_alpha/dm1_beta`` in the corresponding impurity orbital bases.
    The determinant dimension is capped by ``MAX_DMET_OPEN_SHELL_DIM``.
    """
    import itertools
    import numpy as np

    na, nb = int(na), int(nb)
    n_alpha, n_beta = int(n_alpha), int(n_beta)
    nso = na + nb
    if nso < 1 or nso > MAX_DMET_OPEN_SHELL_SPIN_ORBITALS:
        raise ProblemValidationError(
            "unsupported_active_space",
            f"open-shell DMET impurity has {nso} spin orbitals (cap {MAX_DMET_OPEN_SHELL_SPIN_ORBITALS})",
        )
    if n_alpha < 0 or n_alpha > na or n_beta < 0 or n_beta > nb:
        raise ProblemValidationError(
            "unsupported_active_space",
            f"open-shell impurity electron counts (alpha={n_alpha}, beta={n_beta}) incompatible with "
            f"spatial orbital counts (alpha={na}, beta={nb})",
        )
    dim = math.comb(na, n_alpha) * math.comb(nb, n_beta)
    if dim < 1 or dim > MAX_DMET_OPEN_SHELL_DIM:
        raise ProblemValidationError(
            "unsupported_active_space",
            f"open-shell DMET impurity determinant dimension {dim} exceeds cap {MAX_DMET_OPEN_SHELL_DIM}",
        )
    h_a = np.asarray(h_a, dtype=float)
    h_b = np.asarray(h_b, dtype=float)
    eri_aa = np.asarray(eri_aa, dtype=float)
    eri_bb = np.asarray(eri_bb, dtype=float)
    eri_ab = np.asarray(eri_ab, dtype=float)
    if h_a.shape != (na, na) or h_b.shape != (nb, nb):
        raise RuntimeError("spin-orbital FCI one-electron shapes do not match impurity orbitals")
    if eri_aa.shape != (na, na, na, na) or eri_bb.shape != (nb, nb, nb, nb) or eri_ab.shape != (na, na, nb, nb):
        raise RuntimeError("spin-orbital FCI two-electron shapes do not match impurity orbitals")
    if not all(np.all(np.isfinite(x)) for x in (h_a, h_b, eri_aa, eri_bb, eri_ab)):
        raise RuntimeError("spin-orbital FCI integrals contain non-finite values")

    alpha_masks = []
    for comb in itertools.combinations(range(na), n_alpha):
        m = 0
        for i in comb:
            m |= 1 << i
        alpha_masks.append(m)
    beta_masks = []
    for comb in itertools.combinations(range(nb), n_beta):
        m = 0
        for j in comb:
            m |= 1 << (na + j)
        beta_masks.append(m)
    dets = [a | b for a in alpha_masks for b in beta_masks]
    idx = {mask: i for i, mask in enumerate(dets)}
    mdim = len(dets)
    occs = [[p for p in range(nso) if (mask >> p) & 1] for mask in dets]

    def h_so(p: int, q: int) -> float:
        if p < na:
            return float(h_a[p, q]) if q < na else 0.0
        return float(h_b[p - na, q - na]) if q >= na else 0.0

    def g_so(p: int, q: int, r: int, s: int) -> float:
        """Spin-orbital chemist integral (p q | r s); zero for spin-forbidden pairs."""
        if p < na:
            if q >= na:
                return 0.0
            if r < na:
                return float(eri_aa[p, q, r, s]) if s < na else 0.0
            return float(eri_ab[p, q, r - na, s - na]) if s >= na else 0.0
        if q < na:
            return 0.0
        if r < na:
            if s >= na:
                return 0.0
            return float(eri_ab[r, s, p - na, q - na])
        return float(eri_bb[p - na, q - na, r - na, s - na]) if s >= na else 0.0

    H = np.zeros((mdim, mdim), dtype=float)
    for i in range(mdim):
        oi = occs[i]
        e_diag = float(e_core)
        for p in oi:
            e_diag += h_so(p, p)
        for a in range(len(oi)):
            for b in range(a + 1, len(oi)):
                p, q = oi[a], oi[b]
                e_diag += g_so(p, p, q, q) - g_so(p, q, q, p)
        H[i, i] = e_diag
        mask_i = dets[i]
        for j in range(i + 1, mdim):
            mask_j = dets[j]
            rem = [p for p in oi if not ((mask_j >> p) & 1)]
            add = [q for q in occs[j] if not ((mask_i >> q) & 1)]
            if len(rem) == 1 and len(add) == 1:
                p, q = rem[0], add[0]
                m_after, sg = _fermion_apply(mask_j, [("d", q), ("c", p)])
                if m_after == mask_i:
                    elem = h_so(p, q)
                    for r in oi:
                        if r != p:
                            elem += g_so(p, q, r, r) - g_so(p, r, r, q)
                    H[i, j] = H[j, i] = sg * elem
            elif len(rem) == 2 and len(add) == 2:
                a, b = sorted(rem)
                c, d = sorted(add)
                val = 0.0
                for p, r in ((a, b), (b, a)):
                    for q, s in ((c, d), (d, c)):
                        m_after, sg = _fermion_apply(
                            mask_j, [("d", q), ("d", s), ("c", r), ("c", p)],
                        )
                        if m_after == mask_i:
                            val += 0.5 * g_so(p, q, r, s) * sg
                H[i, j] = H[j, i] = val
    evals, evecs = np.linalg.eigh(H)
    energy = float(evals[0])
    if not math.isfinite(energy):
        raise RuntimeError("spin-orbital FCI returned a non-finite energy")
    ci = np.asarray(evecs[:, 0], dtype=float)

    def spin_1rdm(block_start: int, block_size: int) -> Any:
        dm = np.zeros((block_size, block_size), dtype=float)
        for i, mask in enumerate(dets):
            w = float(ci[i] * ci[i])
            for p_local in range(block_size):
                p = block_start + p_local
                if (mask >> p) & 1:
                    dm[p_local, p_local] += w
        for p_local in range(block_size):
            p = block_start + p_local
            for q_local in range(block_size):
                if p_local == q_local:
                    continue
                q = block_start + q_local
                total = 0.0
                for j, mask in enumerate(dets):
                    if not ((mask >> q) & 1) or ((mask >> p) & 1):
                        continue
                    m_after, sg = _fermion_apply(mask, [("d", q), ("c", p)])
                    if m_after is None:
                        continue
                    i2 = idx.get(m_after)
                    if i2 is not None:
                        total += float(ci[i2] * ci[j]) * sg
                dm[p_local, q_local] = total
        return 0.5 * (dm + dm.T)

    dm_a = spin_1rdm(0, na)
    dm_b = spin_1rdm(na, nb)
    return {
        "energy": energy,
        "dm1_alpha": dm_a,
        "dm1_beta": dm_b,
        "dim": int(mdim),
        "n_spin_orbitals": int(nso),
        "lowest_eigenvalues": [float(x) for x in evals[:min(4, len(evals))]],
        "ci": ci,
        "determinants": dets,
        "determinant_index": idx,
    }


def _solve_open_shell_dmet_state(
    *,
    dm_alpha_global: Any,
    dm_beta_global: Any,
    F: list[int],
    E: list[int],
    nao: int,
    sh: Any,
    invsh: Any,
    hcore: Any,
    eri_ao: Any,
    enuc: float,
    nfrag: int,
) -> dict[str, Any]:
    """Construct the spin-resolved DMET impurity and solve it with exact spin-orbital FCI."""
    import numpy as np

    if nfrag < 1:
        raise ProblemValidationError("invalid_problem", "open-shell DMET fragment has no basis functions")
    channel_data: dict[str, dict[str, Any]] = {}
    tol_occ = 1e-6
    for label, dm_global in (("alpha", dm_alpha_global), ("beta", dm_beta_global)):
        dm_arr = np.asarray(dm_global, dtype=float)
        if dm_arr.shape != (nao, nao) or not np.all(np.isfinite(dm_arr)):
            raise RuntimeError(f"open-shell global {label} 1-RDM shape/values are invalid")
        gamma = sh @ dm_arr @ sh
        gamma = 0.5 * (gamma + gamma.T)
        if E:
            env_eigs, env_vecs = np.linalg.eigh(gamma[np.ix_(E, E)])
        else:
            env_eigs = np.zeros(0, dtype=float)
            env_vecs = np.zeros((0, 0), dtype=float)
        if np.any(env_eigs < -1e-5) or np.any(env_eigs > 1.0 + 1e-4):
            raise RuntimeError(
                f"open-shell {label} environment 1-RDM eigenvalues outside [0,1]: "
                f"min={float(np.min(env_eigs)) if len(env_eigs) else 0.0:.3e}, "
                f"max={float(np.max(env_eigs)) if len(env_eigs) else 0.0:.3e}"
            )
        bath_cols: list[Any] = []
        core_cols: list[Any] = []
        bath_occ: list[float] = []
        frac_sum = 0.0
        for lam_raw, vec in zip(env_eigs, env_vecs.T):
            lam = float(lam_raw)
            full = np.zeros(nao, dtype=float)
            full[E] = vec
            if tol_occ < lam < 1.0 - tol_occ:
                bath_cols.append(full)
                bath_occ.append(lam)
                frac_sum += lam
            elif lam >= 1.0 - tol_occ:
                core_cols.append(full)
        trace_frag = float(np.trace(gamma[np.ix_(F, F)]))
        raw = float(trace_frag + frac_sum)
        n_elec = int(round(raw))
        if abs(raw - n_elec) > 0.05:
            raise RuntimeError(
                f"non-integer open-shell {label} impurity electron count {raw:.6f} "
                "(spin-resolved DMET bath inconsistent)"
            )
        n_spatial = nfrag + len(bath_cols)
        if n_elec < 0 or n_elec > n_spatial:
            raise ProblemValidationError(
                "unsupported_active_space",
                f"open-shell {label} impurity electron count {n_elec} incompatible with {n_spatial} orbitals",
            )
        B = np.zeros((nao, n_spatial), dtype=float)
        for j, idx_ao in enumerate(F):
            B[idx_ao, j] = 1.0
        for j, vec in enumerate(bath_cols):
            B[:, nfrag + j] = vec
        C = invsh @ B
        C_core = invsh @ np.column_stack(core_cols) if core_cols else np.zeros((nao, 0), dtype=float)
        channel_data[label] = {
            "gamma": gamma,
            "env_eigs": [float(x) for x in env_eigs],
            "bath_occ": [float(x) for x in bath_occ],
            "trace_frag": trace_frag,
            "raw": raw,
            "n_elec": int(n_elec),
            "n_spatial": int(n_spatial),
            "n_bath": int(len(bath_cols)),
            "n_core": int(len(core_cols)),
            "C": C,
            "C_core": C_core,
        }

    C_a = channel_data["alpha"]["C"]
    C_b = channel_data["beta"]["C"]
    C_core_a = channel_data["alpha"]["C_core"]
    C_core_b = channel_data["beta"]["C_core"]
    D_core_a = C_core_a @ C_core_a.T
    D_core_b = C_core_b @ C_core_b.T
    D_core_tot = D_core_a + D_core_b
    v_j = np.einsum("pqrs,rs->pq", eri_ao, D_core_tot, optimize=True)
    v_k_a = np.einsum("prsq,rs->pq", eri_ao, D_core_a, optimize=True)
    v_k_b = np.einsum("prsq,rs->pq", eri_ao, D_core_b, optimize=True)
    v_core_a = v_j - v_k_a
    v_core_b = v_j - v_k_b
    core_hf_energy = 0.5 * (
        float(np.einsum("ij,ji->", D_core_a, v_core_a))
        + float(np.einsum("ij,ji->", D_core_b, v_core_b))
    )
    e_const = float(
        enuc
        + float(np.einsum("ij,ji->", D_core_tot, hcore))
        + core_hf_energy
    )
    h_eff_a = hcore + v_core_a
    h_eff_b = hcore + v_core_b
    h_imp_a = C_a.T @ h_eff_a @ C_a
    h_imp_b = C_b.T @ h_eff_b @ C_b
    eri_aa = np.einsum("pqrs,pi,qj,rk,sl->ijkl", eri_ao, C_a, C_a, C_a, C_a, optimize=True)
    eri_bb = np.einsum("pqrs,pi,qj,rk,sl->ijkl", eri_ao, C_b, C_b, C_b, C_b, optimize=True)
    eri_ab = np.einsum("pqrs,pi,qj,rk,sl->ijkl", eri_ao, C_a, C_a, C_b, C_b, optimize=True)
    solved = _solve_spin_orbital_fci(
        h_a=h_imp_a, h_b=h_imp_b,
        eri_aa=eri_aa, eri_bb=eri_bb, eri_ab=eri_ab,
        na=C_a.shape[1], nb=C_b.shape[1],
        n_alpha=int(channel_data["alpha"]["n_elec"]),
        n_beta=int(channel_data["beta"]["n_elec"]),
        e_core=e_const,
    )
    return {
        "energy": float(solved["energy"]),
        "dm1_alpha": solved["dm1_alpha"],
        "dm1_beta": solved["dm1_beta"],
        "dim": int(solved["dim"]),
        "channels": channel_data,
        "e_const": e_const,
        "core_hf_energy": core_hf_energy,
        "t_imp_a": C_a.T @ hcore @ C_a,
        "t_imp_b": C_b.T @ hcore @ C_b,
        "h_imp_a": h_imp_a,
        "h_imp_b": h_imp_b,
        "eri_aa": eri_aa,
        "eri_bb": eri_bb,
        "eri_ab": eri_ab,
        "ci": solved["ci"],
        "dets": solved["determinants"],
        "det_index": solved["determinant_index"],
        "na": int(C_a.shape[1]),
        "nb": int(C_b.shape[1]),
    }


def _dmet_open_shell_uhf_class() -> Any:
    """Return a UHF subclass that adds spin-dependent AO correlation potentials."""
    import numpy as np
    from pyscf.scf import uhf as scf_uhf

    class _DMETOpenShellUHF(scf_uhf.UHF):
        def __init__(self, mol_in: Any, u_a_ao: Any, u_b_ao: Any):
            super().__init__(mol_in)
            self.u_a_ao = np.asarray(u_a_ao, dtype=float)
            self.u_b_ao = np.asarray(u_b_ao, dtype=float)

        def get_fock(self, h1e=None, s1e=None, vhf=None, dm=None, cycle=-1,
                     diis=None, diis_start_cycle=None, level_shift_factor=None,
                     damp_factor=None, fock_last=None):
            if h1e is None:
                h1e = self.get_hcore()
            if vhf is None:
                vhf = self.get_veff(self.mol, dm)
            vhf_eff = np.asarray(vhf, dtype=float).copy()
            vhf_eff[0] += self.u_a_ao
            vhf_eff[1] += self.u_b_ao
            return super().get_fock(
                h1e, s1e, vhf_eff, dm, cycle, diis, diis_start_cycle,
                level_shift_factor, damp_factor, fock_last,
            )

    return _DMETOpenShellUHF


def _run_open_shell_single_dmet(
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
    spin: int,
    fragment_atoms: list[int],
    dmet_mode: str,
    reference_label: str,
    store: Any | None,
) -> dict[str, Any]:
    """Bounded gas-phase single-fragment open-shell DMET (one-shot or self-consistent)."""
    import numpy as np
    from pyscf import fci, mcscf, scf

    ao_atoms = [int(lab.split()[0]) for lab in mol.ao_labels()]
    F = [i for i, a in enumerate(ao_atoms) if a in set(fragment_atoms)]
    E = [i for i, a in enumerate(ao_atoms) if a not in set(fragment_atoms)]
    if not F:
        return {"success": False, "kind": "embedding_offline",
                "error": "fragment atoms have no basis functions in this molecule",
                "error_code": "invalid_problem"}
    nfrag = len(F)
    if dmet_mode == "self_consistent":
        if nfrag > MAX_DMET_SC_FRAGMENT_ORBITALS:
            return {"success": False, "kind": "embedding_offline",
                    "error": f"self-consistent open-shell DMET caps fragment AOs at {MAX_DMET_SC_FRAGMENT_ORBITALS} (got {nfrag})",
                    "error_code": "unsupported_active_space"}
        npar = nfrag * (nfrag + 1) // 2
        if 2 * npar > MAX_DMET_MULTI_SC_PARAMS:
            return {"success": False, "kind": "embedding_offline",
                    "error": f"open-shell self-consistent DMET needs {2 * npar} parameters (cap {MAX_DMET_MULTI_SC_PARAMS})",
                    "error_code": "resource_constraint"}

    def _extract_ref_dm(mf_obj: Any) -> tuple[Any, Any]:
        dm = mf_obj.make_rdm1()
        if isinstance(dm, (tuple, list)):
            return np.asarray(dm[0], dtype=float), np.asarray(dm[1], dtype=float)
        arr = np.asarray(dm, dtype=float)
        if arr.shape == (2, nao, nao):
            return np.asarray(arr[0], dtype=float), np.asarray(arr[1], dtype=float)
        if arr.shape == (nao, nao):
            return 0.5 * arr, 0.5 * arr
        raise RuntimeError(f"unexpected reference 1-RDM shape {arr.shape}")

    try:
        dm_a_ref, dm_b_ref = _extract_ref_dm(mf)
        ref_spin_diag: dict[str, Any] = {}
        try:
            s2 = mf.spin_square()
            s2_val = float(s2[0]) if isinstance(s2, (tuple, list)) else float(s2)
            expected = 0.25 * spin * (spin + 2)
            ref_spin_diag = {"spin_squared": s2_val, "expected_spin_squared": expected,
                             "spin_contamination": s2_val - expected}
        except Exception:  # noqa: BLE001
            ref_spin_diag = {}
        sc_meta: dict[str, Any] = {}
        if dmet_mode == "one_shot":
            state = _solve_open_shell_dmet_state(
                dm_alpha_global=dm_a_ref, dm_beta_global=dm_b_ref,
                F=F, E=E, nao=nao, sh=sh, invsh=invsh,
                hcore=hcore, eri_ao=eri_ao, enuc=enuc, nfrag=nfrag,
            )
            e_dmet = float(state["energy"])
            sc_residual = 0.0
            sc_evals = 1
            u_a = np.zeros((nfrag, nfrag), dtype=float)
            u_b = np.zeros((nfrag, nfrag), dtype=float)
        else:
            from scipy.optimize import least_squares

            npar = nfrag * (nfrag + 1) // 2
            _OpenShellUHF = _dmet_open_shell_uhf_class()

            cache: dict[str, Any] = {"state": None, "ua": None, "ub": None}

            def _to_ao(u_mat: Any) -> Any:
                full = np.zeros((nao, nao), dtype=float)
                for a, i in enumerate(F):
                    for b, j in enumerate(F):
                        full[i, j] = float(u_mat[a, b])
                return sh @ full @ sh

            def evaluate(x: Any) -> Any:
                u_a_c = _reconstruct_symmetric(x[:npar], nfrag)
                u_b_c = _reconstruct_symmetric(x[npar:], nfrag)
                mfu = _OpenShellUHF(mol, _to_ao(u_a_c), _to_ao(u_b_c))
                mfu.conv_tol = 1e-10
                mfu.max_cycle = 200
                mfu.verbose = 0
                mfu.kernel()
                if not mfu.converged:
                    raise RuntimeError("global UHF with open-shell correlation potentials did not converge")
                dm = mfu.make_rdm1()
                if isinstance(dm, (tuple, list)):
                    dma, dmb = np.asarray(dm[0], dtype=float), np.asarray(dm[1], dtype=float)
                else:
                    arr = np.asarray(dm, dtype=float)
                    dma, dmb = np.asarray(arr[0], dtype=float), np.asarray(arr[1], dtype=float)
                state_i = _solve_open_shell_dmet_state(
                    dm_alpha_global=dma, dm_beta_global=dmb,
                    F=F, E=E, nao=nao, sh=sh, invsh=invsh,
                    hcore=hcore, eri_ao=eri_ao, enuc=enuc, nfrag=nfrag,
                )
                gamma_glob_a = sh @ dma @ sh
                gamma_glob_b = sh @ dmb @ sh
                g_glob_a = gamma_glob_a[np.ix_(F, F)]
                g_glob_b = gamma_glob_b[np.ix_(F, F)]
                g_imp_a = state_i["dm1_alpha"][:nfrag, :nfrag]
                g_imp_b = state_i["dm1_beta"][:nfrag, :nfrag]
                resid = np.concatenate([
                    _pack_symmetric(g_glob_a - g_imp_a, nfrag),
                    _pack_symmetric(g_glob_b - g_imp_b, nfrag),
                ])
                cache["state"] = state_i
                cache["ua"] = u_a_c
                cache["ub"] = u_b_c
                cache["gamma_glob_a"] = g_glob_a
                cache["gamma_glob_b"] = g_glob_b
                return resid

            try:
                result = least_squares(
                    evaluate, np.zeros(2 * npar, dtype=float), method="lm",
                    xtol=1e-9, ftol=1e-9, gtol=1e-9, max_nfev=max(48, 16 * 2 * npar),
                )
            except Exception as exc:  # noqa: BLE001
                return {"success": False, "kind": "embedding_offline",
                        "error": f"open-shell self-consistent DMET evaluation failed: {type(exc).__name__}: {exc}",
                        "error_code": "numerical_error"}
            cache["state"] = None
            cache["ua"] = None
            cache["ub"] = None
            final_resid = np.asarray(evaluate(result.x), dtype=float)
            sc_residual = float(np.linalg.norm(final_resid))
            sc_evals = int(getattr(result, "nfev", 0))
            if not math.isfinite(sc_residual) or sc_residual > DMET_SC_TOL:
                return {
                    "success": False, "kind": "embedding_offline",
                    "error": (
                        f"open-shell self-consistent DMET did not converge: residual {sc_residual:.3e} "
                        f"(tol {DMET_SC_TOL:.1e}, nfev {sc_evals})"
                    ),
                    "error_code": "numerical_error",
                }
            if cache["state"] is None or cache["ua"] is None or cache["ub"] is None:
                return {"success": False, "kind": "embedding_offline",
                        "error": "open-shell self-consistent DMET final evaluation did not cache a state",
                        "error_code": "numerical_error"}
            state = cache["state"]
            u_a = cache["ua"]
            u_b = cache["ub"]
            e_dmet = float(state["energy"])
            sc_meta = {
                "converged": True,
                "residual_frobenius": float(sc_residual),
                "tolerance": float(DMET_SC_TOL),
                "evaluations": int(sc_evals),
                "optimizer_success": bool(getattr(result, "success", False)),
                "optimizer_status": int(getattr(result, "status", 0)),
                "n_parameters": int(2 * npar),
                "correlation_potential_fragment_hartree_alpha": [
                    [float(x) for x in row] for row in u_a
                ],
                "correlation_potential_fragment_hartree_beta": [
                    [float(x) for x in row] for row in u_b
                ],
                "fragment_global_spin_1rdm_alpha": [
                    [float(x) for x in row] for row in cache["gamma_glob_a"]
                ],
                "fragment_global_spin_1rdm_beta": [
                    [float(x) for x in row] for row in cache["gamma_glob_b"]
                ],
                "fragment_impurity_spin_1rdm_alpha": [
                    [float(x) for x in row] for row in state["dm1_alpha"][:nfrag, :nfrag]
                ],
                "fragment_impurity_spin_1rdm_beta": [
                    [float(x) for x in row] for row in state["dm1_beta"][:nfrag, :nfrag]
                ],
            }
    except ProblemValidationError as exc:
        return {"success": False, "kind": "embedding_offline", "error": str(exc), "error_code": exc.code}
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "embedding_offline",
                "error": f"open-shell DMET impurity solve failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}

    full_fci: float | None = None
    canonical_casci: float | None = None
    active_out: dict[str, Any] | None = None
    try:
        if nao <= 10:
            mf_anchor = scf.RHF(mol) if spin == 0 else scf.ROHF(mol)
            mf_anchor.conv_tol = 1e-10
            mf_anchor.max_cycle = 200
            mf_anchor.verbose = 0
            mf_anchor.kernel()
            if not mf_anchor.converged:
                raise RuntimeError("open-shell anchor ROHF did not converge")
            full_fci = float(fci.FCI(mf_anchor).kernel()[0])
        active = norm["method"].get("active_space")
        if isinstance(active, dict):
            ncas = int(active.get("ncas"))
            nelecas = int(active.get("nelecas"))
            if 1 <= ncas <= 6 and 0 < nelecas <= 2 * ncas and (nelecas - spin) % 2 == 0 and nelecas >= spin:
                na_cas = (nelecas + spin) // 2
                nb_cas = (nelecas - spin) // 2
                mf_cas = scf.ROHF(mol)
                mf_cas.conv_tol = 1e-10
                mf_cas.max_cycle = 200
                mf_cas.verbose = 0
                mf_cas.kernel()
                canonical_casci = float(mcscf.CASCI(mf_cas, ncas, (na_cas, nb_cas)).kernel()[0])
                active_out = {"ncas": ncas, "nelecas": nelecas, "full_space": False,
                              "selection_method": active.get("selection_method", "manual"),
                              "orbitals": active.get("orbitals", "canonical")}
    except Exception:  # noqa: BLE001 — anchors are optional diagnostics
        pass

    channels = state["channels"]
    ch_a, ch_b = channels["alpha"], channels["beta"]
    delta_canon = abs(e_dmet - canonical_casci) * 1000.0 if canonical_casci is not None else None
    delta_full = abs(e_dmet - full_fci) * 1000.0 if full_fci is not None else None
    scheme_name = (
        "dmet_oneshot_fci_open_shell_v1" if dmet_mode == "one_shot"
        else "dmet_self_consistent_fci_open_shell_v1"
    )
    reference_energy = float(mf.e_tot)
    selected_orbitals = {
        "fragment_ao_indices": F,
        "environment_ao_indices": E,
        "n_core_orbitals": int(ch_a["n_core"] + ch_b["n_core"]),
        "n_bath_orbitals": int(ch_a["n_bath"] + ch_b["n_bath"]),
        "n_impurity_orbitals": int(ch_a["n_spatial"] + ch_b["n_spatial"]),
        "bath_occupations": [round(x, 10) for x in ch_a["bath_occ"] + ch_b["bath_occ"]],
        "environment_1rdm_eigenvalues": [round(float(x), 10) for x in ch_a["env_eigs"] + ch_b["env_eigs"]],
        "spin_resolved": {
            "alpha": {
                "n_fragment_electrons_raw": float(ch_a["raw"]),
                "n_fragment_electrons": int(ch_a["n_elec"]),
                "n_bath_orbitals": int(ch_a["n_bath"]),
                "n_core_orbitals": int(ch_a["n_core"]),
                "n_spatial_orbitals": int(ch_a["n_spatial"]),
                "bath_occupations": [round(x, 10) for x in ch_a["bath_occ"]],
                "environment_1rdm_eigenvalues": [round(float(x), 10) for x in ch_a["env_eigs"]],
            },
            "beta": {
                "n_fragment_electrons_raw": float(ch_b["raw"]),
                "n_fragment_electrons": int(ch_b["n_elec"]),
                "n_bath_orbitals": int(ch_b["n_bath"]),
                "n_core_orbitals": int(ch_b["n_core"]),
                "n_spatial_orbitals": int(ch_b["n_spatial"]),
                "bath_occupations": [round(x, 10) for x in ch_b["bath_occ"]],
                "environment_1rdm_eigenvalues": [round(float(x), 10) for x in ch_b["env_eigs"]],
            },
        },
    }
    fallback_active = active_out or {
        "ncas": int(max(ch_a["n_spatial"], ch_b["n_spatial"])),
        "nelecas": int(ch_a["n_elec"] + ch_b["n_elec"]),
        "full_space": False,
        "spin_resolved": True,
    }
    out: dict[str, Any] = {
        "success": True,
        "kind": "embedding_offline",
        "result_version": "experiment-result-v1",
        "schema_version": DMET_SCHEMA,
        "molecule": norm["system"].get("formula") or "custom",
        "atom": atom,
        "basis": basis,
        "charge": charge,
        "spin": spin,
        "fragment_atoms": sorted(fragment_atoms),
        "solvent": None,
        "environment_model": "gas_phase",
        "active_space": fallback_active,
        "embedding_scheme": scheme_name,
        "solver": "exact_fci_impurity",
        "reference_method": reference_label,
        "selected_orbitals": selected_orbitals,
        "dmet": {
            "mode": dmet_mode,
            "impurity_solver": "exact_spin_orbital_fci_impurity",
            "reference_method": reference_label,
            "n_fragment_orbitals": nfrag,
            "n_fragment_spin_orbitals": int(2 * nfrag),
            "n_bath_orbitals": int(ch_a["n_bath"] + ch_b["n_bath"]),
            "n_core_orbitals": int(ch_a["n_core"] + ch_b["n_core"]),
            "n_impurity_orbitals": int(ch_a["n_spatial"] + ch_b["n_spatial"]),
            "n_spin_orbitals": int(ch_a["n_spatial"] + ch_b["n_spatial"]),
            "impurity_electrons_raw": float(ch_a["raw"] + ch_b["raw"]),
            "impurity_electrons": int(ch_a["n_elec"] + ch_b["n_elec"]),
            "impurity_determinant_dim": int(state["dim"]),
            "core_constant_energy_hartree": float(state["e_const"]),
            "core_effective_potential_energy_hartree": float(state["core_hf_energy"]),
            "impurity_energy_hartree": float(e_dmet),
            "rhf_energy_hartree": reference_energy,
            "reference_energy_hartree": reference_energy,
            "impurity_hf_energy_hartree": None,
            "impurity_correlation_energy_hartree": None,
            "impurity_ccsd_converged": None,
            "impurity_fci_converged": True,
            "spin_channels": {
                "alpha": {
                    "n_fragment_electrons_raw": float(ch_a["raw"]),
                    "n_fragment_electrons": int(ch_a["n_elec"]),
                    "n_bath_orbitals": int(ch_a["n_bath"]),
                    "n_core_orbitals": int(ch_a["n_core"]),
                    "n_spatial_orbitals": int(ch_a["n_spatial"]),
                    "bath_occupations": [round(x, 10) for x in ch_a["bath_occ"]],
                    "environment_1rdm_eigenvalues": [round(float(x), 10) for x in ch_a["env_eigs"]],
                },
                "beta": {
                    "n_fragment_electrons_raw": float(ch_b["raw"]),
                    "n_fragment_electrons": int(ch_b["n_elec"]),
                    "n_bath_orbitals": int(ch_b["n_bath"]),
                    "n_core_orbitals": int(ch_b["n_core"]),
                    "n_spatial_orbitals": int(ch_b["n_spatial"]),
                    "bath_occupations": [round(x, 10) for x in ch_b["bath_occ"]],
                    "environment_1rdm_eigenvalues": [round(float(x), 10) for x in ch_b["env_eigs"]],
                },
            },
            **ref_spin_diag,
            **({"self_consistency": sc_meta} if dmet_mode == "self_consistent" else {}),
        },
        "fragment_energy_hartree": float(e_dmet),
        "canonical_active_space_energy_hartree": canonical_casci,
        "full_system_fci_energy_hartree": full_fci,
        "delta_vs_canonical_mha": delta_canon,
        "delta_vs_full_fci_mha": delta_full,
        "energy": float(e_dmet),
        "energy_exact": full_fci if full_fci is not None else (canonical_casci if canonical_casci is not None else reference_energy),
        "active_space_fci_energy": canonical_casci,
        "fci_exact_energy": full_fci,
        "anchor_mode": "full_fci" if full_fci is not None else ("casci_active_space" if canonical_casci is not None else "reference_hf"),
        "method": (
            f"{'Self-consistent' if dmet_mode == 'self_consistent' else 'One-shot'} open-shell DMET fragment embedding "
            f"with exact spin-orbital FCI impurity ({reference_label.upper()} reference)"
        ),
        "measured": False,
        "hardware": False,
        "claimable": False,
        "evidence_class": (
            "dmet_oneshot_fci_open_shell" if dmet_mode == "one_shot"
            else "dmet_self_consistent_fci_open_shell"
        ),
        "limitations": (
            "Bounded gas-phase open-shell single-fragment DMET: spin-resolved alpha/beta Löwdin bath/core "
            "partition from the global spin 1-RDMs, frozen spin-dependent core Hartree-Fock potentials, "
            "and exact spin-orbital FCI impurity with fixed N_alpha/N_beta (determinant cap 512, spin "
            "orbitals cap 16). Open-shell CCSD impurity, multi-fragment open-shell partitions, PCM "
            "solvent/periodic cells and hardware/QPU claims are not implemented; full-system FCI anchor "
            "only for <=10 AOs. Self-consistency uses spin-dependent fragment correlation potentials "
            "capped at <=4 fragment AOs / <=24 parameters."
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


def _run_open_shell_multifragment_dmet(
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
    spin: int,
    fragment_groups: list[list[int]],
    dmet_mode: str,
    reference_label: str,
    store: Any | None,
) -> dict[str, Any]:
    """Bounded gas-phase multi-fragment open-shell DMET with democratic Eq. (28) energy."""
    import numpy as np
    from pyscf import fci, mcscf, scf

    ao_atoms = [int(lab.split()[0]) for lab in mol.ao_labels()]
    fragments: list[dict[str, Any]] = []
    try:
        for grp in fragment_groups:
            atoms = sorted(int(a) for a in grp)
            F = [i for i, a in enumerate(ao_atoms) if a in set(atoms)]
            E = [i for i, a in enumerate(ao_atoms) if a not in set(atoms)]
            if not F:
                raise ProblemValidationError("invalid_problem", f"fragment atoms {atoms} have no basis functions")
            nfrag = len(F)
            if dmet_mode == "self_consistent" and nfrag > MAX_DMET_SC_FRAGMENT_ORBITALS:
                raise ProblemValidationError(
                    "unsupported_active_space",
                    f"open-shell self-consistent DMET caps each fragment at {MAX_DMET_SC_FRAGMENT_ORBITALS} AOs "
                    f"(fragment {atoms} has {nfrag})",
                )
            fragments.append({"atoms": atoms, "F": F, "E": E, "nfrag": nfrag})
    except ProblemValidationError as exc:
        return {"success": False, "kind": "embedding_offline", "error": str(exc), "error_code": exc.code}
    npar_per_spin = sum(fr["nfrag"] * (fr["nfrag"] + 1) // 2 for fr in fragments)
    total_params = 2 * npar_per_spin
    if dmet_mode == "self_consistent" and total_params > MAX_DMET_MULTI_SC_PARAMS:
        return {"success": False, "kind": "embedding_offline",
                "error": f"open-shell multi-fragment self-consistent DMET parameter count {total_params} exceeds cap {MAX_DMET_MULTI_SC_PARAMS}",
                "error_code": "resource_constraint"}

    def _extract_dm(mf_obj: Any) -> tuple[Any, Any]:
        dm = mf_obj.make_rdm1()
        if isinstance(dm, (tuple, list)):
            return np.asarray(dm[0], dtype=float), np.asarray(dm[1], dtype=float)
        arr = np.asarray(dm, dtype=float)
        if arr.shape == (2, nao, nao):
            return np.asarray(arr[0], dtype=float), np.asarray(arr[1], dtype=float)
        raise RuntimeError(f"unexpected open-shell reference 1-RDM shape {arr.shape}")

    def _solve_all(dma: Any, dmb: Any) -> list[dict[str, Any]]:
        out_states: list[dict[str, Any]] = []
        for fr in fragments:
            st = _solve_open_shell_dmet_state(
                dm_alpha_global=dma, dm_beta_global=dmb,
                F=fr["F"], E=fr["E"], nao=nao, sh=sh, invsh=invsh,
                hcore=hcore, eri_ao=eri_ao, enuc=enuc, nfrag=fr["nfrag"],
            )
            e_frag = _open_shell_fragment_democratic_energy(state=st, nfrag=fr["nfrag"])
            out_states.append({"state": st, "fragment_energy": float(e_frag)})
        return out_states

    try:
        ref_spin_diag: dict[str, Any] = {}
        try:
            s2 = mf.spin_square()
            s2_val = float(s2[0]) if isinstance(s2, (tuple, list)) else float(s2)
            expected = 0.25 * spin * (spin + 2)
            ref_spin_diag = {"spin_squared": s2_val, "expected_spin_squared": expected,
                             "spin_contamination": s2_val - expected}
        except Exception:  # noqa: BLE001
            ref_spin_diag = {}
        sc_meta: dict[str, Any] = {}
        u_frag_a = [np.zeros((fr["nfrag"], fr["nfrag"]), dtype=float) for fr in fragments]
        u_frag_b = [np.zeros((fr["nfrag"], fr["nfrag"]), dtype=float) for fr in fragments]
        if dmet_mode == "one_shot":
            dma_ref, dmb_ref = _extract_dm(mf)
            states = _solve_all(dma_ref, dmb_ref)
            sc_residual = 0.0
            sc_evals = 1
        else:
            from scipy.optimize import least_squares

            _OpenShellUHF = _dmet_open_shell_uhf_class()
            cache: dict[str, Any] = {"states": None, "ua": None, "ub": None}

            def _split_us(x: Any) -> tuple[list[Any], list[Any]]:
                ua: list[Any] = []
                ub: list[Any] = []
                k = 0
                for fr in fragments:
                    npar = fr["nfrag"] * (fr["nfrag"] + 1) // 2
                    ua.append(_reconstruct_symmetric(x[k:k + npar], fr["nfrag"]))
                    k += npar
                for fr in fragments:
                    npar = fr["nfrag"] * (fr["nfrag"] + 1) // 2
                    ub.append(_reconstruct_symmetric(x[k:k + npar], fr["nfrag"]))
                    k += npar
                return ua, ub

            def _to_ao(us: list[Any]) -> Any:
                total = np.zeros((nao, nao), dtype=float)
                for fr, u_frag in zip(fragments, us):
                    for a, i in enumerate(fr["F"]):
                        for b, j in enumerate(fr["F"]):
                            total[i, j] = float(u_frag[a, b])
                return sh @ total @ sh

            def evaluate(x: Any) -> Any:
                ua_c, ub_c = _split_us(x)
                mfu = _OpenShellUHF(mol, _to_ao(ua_c), _to_ao(ub_c))
                mfu.conv_tol = 1e-10
                mfu.max_cycle = 200
                mfu.verbose = 0
                mfu.kernel()
                if not mfu.converged:
                    raise RuntimeError("global UHF with multi-fragment open-shell correlation potentials did not converge")
                dma, dmb = _extract_dm(mfu)
                states_i = _solve_all(dma, dmb)
                gamma_a_glob = sh @ dma @ sh
                gamma_b_glob = sh @ dmb @ sh
                res_a = []
                res_b = []
                g_glob_a_all = gamma_a_glob
                g_glob_b_all = gamma_b_glob
                for fr, item in zip(fragments, states_i):
                    st = item["state"]
                    g_glob_a = g_glob_a_all[np.ix_(fr["F"], fr["F"])]
                    g_glob_b = g_glob_b_all[np.ix_(fr["F"], fr["F"])]
                    g_imp_a = st["dm1_alpha"][:fr["nfrag"], :fr["nfrag"]]
                    g_imp_b = st["dm1_beta"][:fr["nfrag"], :fr["nfrag"]]
                    res_a.append(_pack_symmetric(g_glob_a - g_imp_a, fr["nfrag"]))
                    res_b.append(_pack_symmetric(g_glob_b - g_imp_b, fr["nfrag"]))
                cache["states"] = states_i
                cache["ua"] = ua_c
                cache["ub"] = ub_c
                cache["g_glob_a"] = [g_glob_a_all[np.ix_(fr["F"], fr["F"])] for fr in fragments]
                cache["g_glob_b"] = [g_glob_b_all[np.ix_(fr["F"], fr["F"])] for fr in fragments]
                return np.concatenate(res_a + res_b)

            try:
                result = least_squares(
                    evaluate, np.zeros(total_params, dtype=float), method="lm",
                    xtol=1e-9, ftol=1e-9, gtol=1e-9, max_nfev=max(48, 16 * total_params),
                )
            except Exception as exc:  # noqa: BLE001
                return {"success": False, "kind": "embedding_offline",
                        "error": f"open-shell multi-fragment self-consistent DMET evaluation failed: {type(exc).__name__}: {exc}",
                        "error_code": "numerical_error"}
            cache["states"] = None
            cache["ua"] = None
            cache["ub"] = None
            final_resid = np.asarray(evaluate(result.x), dtype=float)
            sc_residual = float(np.linalg.norm(final_resid))
            sc_evals = int(getattr(result, "nfev", 0))
            if not math.isfinite(sc_residual) or sc_residual > DMET_SC_TOL:
                return {"success": False, "kind": "embedding_offline",
                        "error": f"open-shell multi-fragment self-consistent DMET did not converge: residual {sc_residual:.3e} "
                                 f"(tol {DMET_SC_TOL:.1e}, nfev {sc_evals})",
                        "error_code": "numerical_error"}
            if cache["states"] is None or cache["ua"] is None or cache["ub"] is None:
                return {"success": False, "kind": "embedding_offline",
                        "error": "open-shell multi-fragment self-consistent DMET final evaluation cached no state",
                        "error_code": "numerical_error"}
            states = cache["states"]
            u_frag_a = cache["ua"]
            u_frag_b = cache["ub"]
            sc_meta = {
                "converged": True,
                "residual_frobenius": float(sc_residual),
                "tolerance": float(DMET_SC_TOL),
                "evaluations": int(sc_evals),
                "optimizer_success": bool(getattr(result, "success", False)),
                "optimizer_status": int(getattr(result, "status", 0)),
                "n_parameters": int(total_params),
                "correlation_potentials_fragment_hartree_alpha": [
                    [[float(v) for v in row] for row in u] for u in u_frag_a
                ],
                "correlation_potentials_fragment_hartree_beta": [
                    [[float(v) for v in row] for row in u] for u in u_frag_b
                ],
                "fragment_global_spin_1rdms_alpha": [
                    [[float(v) for v in row] for row in mat] for mat in cache["g_glob_a"]
                ],
                "fragment_global_spin_1rdms_beta": [
                    [[float(v) for v in row] for row in mat] for mat in cache["g_glob_b"]
                ],
                "fragment_impurity_spin_1rdms_alpha": [
                    [[float(v) for v in row] for row in item["state"]["dm1_alpha"][:fr["nfrag"], :fr["nfrag"]]]
                    for fr, item in zip(fragments, states)
                ],
                "fragment_impurity_spin_1rdms_beta": [
                    [[float(v) for v in row] for row in item["state"]["dm1_beta"][:fr["nfrag"], :fr["nfrag"]]]
                    for fr, item in zip(fragments, states)
                ],
            }
        total_energy = float(enuc + sum(item["fragment_energy"] for item in states))
    except ProblemValidationError as exc:
        return {"success": False, "kind": "embedding_offline", "error": str(exc), "error_code": exc.code}
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "embedding_offline",
                "error": f"open-shell multi-fragment DMET impurity solve failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}

    full_fci: float | None = None
    canonical_casci: float | None = None
    active_out: dict[str, Any] | None = None
    try:
        if nao <= 10:
            mf_anchor = scf.ROHF(mol)
            mf_anchor.conv_tol = 1e-10
            mf_anchor.max_cycle = 200
            mf_anchor.verbose = 0
            mf_anchor.kernel()
            if not mf_anchor.converged:
                raise RuntimeError("open-shell multi-fragment anchor ROHF did not converge")
            full_fci = float(fci.FCI(mf_anchor).kernel()[0])
        active = norm["method"].get("active_space")
        if isinstance(active, dict):
            ncas = int(active.get("ncas"))
            nelecas = int(active.get("nelecas"))
            if 1 <= ncas <= 6 and 0 < nelecas <= 2 * ncas and (nelecas - spin) % 2 == 0 and nelecas >= spin:
                na_cas = (nelecas + spin) // 2
                nb_cas = (nelecas - spin) // 2
                mf_cas = scf.ROHF(mol)
                mf_cas.conv_tol = 1e-10
                mf_cas.max_cycle = 200
                mf_cas.verbose = 0
                mf_cas.kernel()
                canonical_casci = float(mcscf.CASCI(mf_cas, ncas, (na_cas, nb_cas)).kernel()[0])
                active_out = {"ncas": ncas, "nelecas": nelecas, "full_space": False,
                              "selection_method": active.get("selection_method", "manual"),
                              "orbitals": active.get("orbitals", "canonical")}
    except Exception:  # noqa: BLE001 — anchors are optional diagnostics
        pass

    delta_canon = abs(total_energy - canonical_casci) * 1000.0 if canonical_casci is not None else None
    delta_full = abs(total_energy - full_fci) * 1000.0 if full_fci is not None else None
    scheme_name = (
        "dmet_multifragment_oneshot_fci_open_shell_v1" if dmet_mode == "one_shot"
        else "dmet_multifragment_self_consistent_fci_open_shell_v1"
    )
    reference_energy = float(mf.e_tot)
    fragments_out: list[dict[str, Any]] = []
    for fr, item, ua, ub in zip(fragments, states, u_frag_a, u_frag_b):
        st = item["state"]
        ch_a = st["channels"]["alpha"]
        ch_b = st["channels"]["beta"]
        row = {
            "atoms": fr["atoms"],
            "fragment_ao_indices": fr["F"],
            "environment_ao_indices": fr["E"],
            "n_fragment_orbitals": int(fr["nfrag"]),
            "n_fragment_spin_orbitals": int(2 * fr["nfrag"]),
            "n_bath_orbitals": int(ch_a["n_bath"] + ch_b["n_bath"]),
            "n_core_orbitals": int(ch_a["n_core"] + ch_b["n_core"]),
            "n_impurity_orbitals": int(ch_a["n_spatial"] + ch_b["n_spatial"]),
            "n_spin_orbitals": int(ch_a["n_spatial"] + ch_b["n_spatial"]),
            "impurity_electrons_raw": float(ch_a["raw"] + ch_b["raw"]),
            "impurity_electrons": int(ch_a["n_elec"] + ch_b["n_elec"]),
            "impurity_determinant_dim": int(st["dim"]),
            "core_constant_energy_hartree": float(st["e_const"]),
            "core_effective_potential_energy_hartree": float(st["core_hf_energy"]),
            "fragment_energy_hartree": float(item["fragment_energy"]),
            "impurity_energy_hartree": float(st["energy"]),
            "spin_channels": {
                "alpha": {
                    "n_fragment_electrons_raw": float(ch_a["raw"]),
                    "n_fragment_electrons": int(ch_a["n_elec"]),
                    "n_bath_orbitals": int(ch_a["n_bath"]),
                    "n_core_orbitals": int(ch_a["n_core"]),
                    "n_spatial_orbitals": int(ch_a["n_spatial"]),
                    "bath_occupations": [round(x, 10) for x in ch_a["bath_occ"]],
                    "environment_1rdm_eigenvalues": [round(float(x), 10) for x in ch_a["env_eigs"]],
                },
                "beta": {
                    "n_fragment_electrons_raw": float(ch_b["raw"]),
                    "n_fragment_electrons": int(ch_b["n_elec"]),
                    "n_bath_orbitals": int(ch_b["n_bath"]),
                    "n_core_orbitals": int(ch_b["n_core"]),
                    "n_spatial_orbitals": int(ch_b["n_spatial"]),
                    "bath_occupations": [round(x, 10) for x in ch_b["bath_occ"]],
                    "environment_1rdm_eigenvalues": [round(float(x), 10) for x in ch_b["env_eigs"]],
                },
            },
        }
        if dmet_mode == "self_consistent":
            row["correlation_potential_fragment_hartree_alpha"] = [
                [float(v) for v in r] for r in ua
            ]
            row["correlation_potential_fragment_hartree_beta"] = [
                [float(v) for v in r] for r in ub
            ]
        fragments_out.append(row)
    first = fragments_out[0]
    fallback_active = active_out or {
        "ncas": int(max(first["spin_channels"]["alpha"]["n_spatial_orbitals"],
                        first["spin_channels"]["beta"]["n_spatial_orbitals"])),
        "nelecas": int(first["impurity_electrons"]),
        "full_space": False,
        "spin_resolved": True,
    }
    out: dict[str, Any] = {
        "success": True,
        "kind": "embedding_offline",
        "result_version": "experiment-result-v1",
        "schema_version": DMET_SCHEMA,
        "molecule": norm["system"].get("formula") or "custom",
        "atom": atom,
        "basis": basis,
        "charge": charge,
        "spin": spin,
        "fragment_atoms": sorted(a for grp in fragment_groups for a in grp),
        "fragment_groups": [sorted(int(a) for a in grp) for grp in fragment_groups],
        "n_fragments": len(fragments_out),
        "solvent": None,
        "environment_model": "gas_phase",
        "active_space": fallback_active,
        "embedding_scheme": scheme_name,
        "solver": "exact_fci_impurity",
        "reference_method": reference_label,
        "selected_orbitals": {
            "fragment_ao_indices": first["fragment_ao_indices"],
            "environment_ao_indices": first["environment_ao_indices"],
            "n_core_orbitals": first["n_core_orbitals"],
            "n_bath_orbitals": first["n_bath_orbitals"],
            "n_impurity_orbitals": first["n_impurity_orbitals"],
            "bath_occupations": (
                first["spin_channels"]["alpha"]["bath_occupations"]
                + first["spin_channels"]["beta"]["bath_occupations"]
            ),
            "environment_1rdm_eigenvalues": (
                first["spin_channels"]["alpha"]["environment_1rdm_eigenvalues"]
                + first["spin_channels"]["beta"]["environment_1rdm_eigenvalues"]
            ),
            "n_fragments": len(fragments_out),
            "spin_resolved": first["spin_channels"],
        },
        "dmet": {
            "mode": dmet_mode,
            "impurity_solver": "exact_spin_orbital_fci_impurity",
            "reference_method": reference_label,
            "n_fragments": len(fragments_out),
            "energy_expression": "democratic_eq28_spin_resolved",
            "fragments": fragments_out,
            "n_fragment_orbitals": first["n_fragment_orbitals"],
            "n_fragment_spin_orbitals": first["n_fragment_spin_orbitals"],
            "n_bath_orbitals": first["n_bath_orbitals"],
            "n_core_orbitals": first["n_core_orbitals"],
            "n_impurity_orbitals": first["n_impurity_orbitals"],
            "n_spin_orbitals": first["n_spin_orbitals"],
            "impurity_electrons_raw": first["impurity_electrons_raw"],
            "impurity_electrons": first["impurity_electrons"],
            "impurity_determinant_dim": first["impurity_determinant_dim"],
            "core_constant_energy_hartree": first["core_constant_energy_hartree"],
            "core_effective_potential_energy_hartree": first["core_effective_potential_energy_hartree"],
            "impurity_energy_hartree": first["impurity_energy_hartree"],
            "rhf_energy_hartree": reference_energy,
            "reference_energy_hartree": reference_energy,
            "impurity_hf_energy_hartree": None,
            "impurity_correlation_energy_hartree": None,
            "impurity_ccsd_converged": None,
            "impurity_fci_converged": True,
            **ref_spin_diag,
            **({"self_consistency": sc_meta} if dmet_mode == "self_consistent" else {}),
        },
        "fragment_energy_hartree": float(total_energy),
        "total_energy_hartree": float(total_energy),
        "canonical_active_space_energy_hartree": canonical_casci,
        "full_system_fci_energy_hartree": full_fci,
        "delta_vs_canonical_mha": delta_canon,
        "delta_vs_full_fci_mha": delta_full,
        "energy": float(total_energy),
        "energy_exact": full_fci if full_fci is not None else (canonical_casci if canonical_casci is not None else reference_energy),
        "active_space_fci_energy": canonical_casci,
        "fci_exact_energy": full_fci,
        "anchor_mode": "full_fci" if full_fci is not None else ("casci_active_space" if canonical_casci is not None else "reference_hf"),
        "method": (
            f"Multi-fragment open-shell DMET ({len(fragments_out)} fragments) with exact spin-orbital "
            f"FCI impurity and democratic Eq. (28) energy ({reference_label.upper()} reference, {'self-consistent' if dmet_mode == 'self_consistent' else 'one-shot'})"
        ),
        "measured": False,
        "hardware": False,
        "claimable": False,
        "evidence_class": (
            "dmet_multifragment_oneshot_fci_open_shell" if dmet_mode == "one_shot"
            else "dmet_multifragment_self_consistent_fci_open_shell"
        ),
        "limitations": (
            "Bounded gas-phase multi-fragment open-shell DMET (<=4 fragments, disjoint complete atom partition) "
            "with spin-resolved Löwdin bath/core modes, spin-dependent core potentials, exact spin-orbital FCI "
            "impurity (<=512 determinants, <=16 spin orbitals) and spin-resolved democratic Eq. (28) total energy "
            "(non-variational; correlation potential acts on each fragment block). Open-shell CCSD impurity, PCM "
            "solvent/periodic cells and hardware/QPU claims are not implemented; self-consistency caps each "
            "fragment at <=4 AOs and <=24 total spin-dependent parameters; full-system FCI anchor only <=10 AOs."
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


def _open_shell_fragment_democratic_energy(
    *,
    state: dict[str, Any],
    nfrag: int,
) -> float:
    """Democratic Eq. (28) fragment energy for a spin-orbital impurity solution.

    Assigns each fragment spin-orbital (alpha and beta copies of the fragment
    AOs) half of its one-body contribution and half of its two-body operator
    contribution, using the spin-orbital 1-RDM and exact CI expectation of
    ``0.5 sum_{p in fragment} sum_{qrs} (pq|rs) a_p^dag a_r^dag a_s a_q``.
    """
    import numpy as np

    nfrag = int(nfrag)
    na = int(state["na"])
    nb = int(state["nb"])
    one_body_a = state["t_imp_a"] + state["h_imp_a"]
    one_body_b = state["t_imp_b"] + state["h_imp_b"]
    dm_a = state["dm1_alpha"]
    dm_b = state["dm1_beta"]
    energy = 0.0
    for p in range(nfrag):
        energy += 0.5 * float(np.dot(one_body_a[p, :], dm_a[:, p]))
        energy += 0.5 * float(np.dot(one_body_b[p, :], dm_b[:, p]))

    ci = state["ci"]
    dets = state["dets"]
    det_index = state["det_index"]
    eri_aa = state["eri_aa"]
    eri_bb = state["eri_bb"]
    eri_ab = state["eri_ab"]
    nso = na + nb

    def _g(p: int, q: int, r: int, s: int) -> float:
        if p < na:
            if q >= na:
                return 0.0
            if r < na:
                return float(eri_aa[p, q, r, s]) if s < na else 0.0
            return float(eri_ab[p, q, r - na, s - na]) if s >= na else 0.0
        if q < na:
            return 0.0
        if r < na:
            if s >= na:
                return 0.0
            return float(eri_ab[r, s, p - na, q - na])
        return float(eri_bb[p - na, q - na, r - na, s - na]) if s >= na else 0.0

    # Spin-orbitals belonging to the fragment: alpha 0..nfrag-1 and beta na..na+nfrag-1.
    fragment_spin_orbitals = list(range(nfrag)) + [na + j for j in range(nfrag)]
    for p in fragment_spin_orbitals:
        q_range = range(na) if p < na else range(na, nso)
        r_range = list(range(na)) + list(range(na, nso))
        for q in q_range:
            for r in r_range:
                if p < na:
                    s_range = range(na) if r < na else range(na, nso)
                else:
                    s_range = range(na) if r < na else range(na, nso)
                for s in s_range:
                    coeff = _g(p, q, r, s)
                    if abs(coeff) <= 1e-14:
                        continue
                    total = 0.0
                    for j, mask_j in enumerate(dets):
                        cj = float(ci[j])
                        if abs(cj) <= 1e-14:
                            continue
                        m_after, sg = _fermion_apply(mask_j, [("d", q), ("d", s), ("c", r), ("c", p)])
                        if m_after is None:
                            continue
                        i2 = det_index.get(m_after)
                        if i2 is not None:
                            total += float(ci[i2]) * cj * sg
                    energy += 0.5 * coeff * total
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
        if spin < 0 or spin > 4:
            raise ProblemValidationError("unsupported_input", "DMET supports spin (2S) in [0,4]")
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
        if spin != 0 and impurity_solver != "fci":
            raise ProblemValidationError(
                "unsupported_method",
                "open-shell DMET supports impurity_solver='fci' only; open-shell CCSD impurity is not implemented",
            )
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
        mol = gto.M(atom=atom, basis=basis, charge=charge, spin=spin, verbose=0)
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
        if spin == 0:
            mf = scf.RHF(mol)
            reference_label = "rhf"
        else:
            driver = str(norm["method"].get("driver") or "").strip().lower()
            if driver == "uhf":
                mf = scf.UHF(mol)
                reference_label = "uhf"
            else:
                mf = scf.ROHF(mol)
                reference_label = "rohf"
        mf.conv_tol = 1e-10
        mf.max_cycle = 200
        mf.verbose = 0
        mf.kernel()
        if not mf.converged:
            raise RuntimeError("reference HF did not converge")
        nao = int(mol.nao_nr())
        nocc_global = int(mol.nelectron) // 2
        if spin == 0 and (nocc_global < 1 or nocc_global >= nao):
            raise ProblemValidationError("unsupported_active_space", "DMET requires both occupied and virtual orbitals")
        if spin != 0 and (int(mol.nelectron) < 1 or int(mol.nelectron) >= 2 * nao):
            raise ProblemValidationError("unsupported_active_space", "open-shell DMET requires at least one electron and a virtual spin orbital")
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

    if spin != 0:
        if fragment_groups is not None:
            return _run_open_shell_multifragment_dmet(
                norm=norm, mol=mol, mf=mf, atom=atom, nao=nao, sh=sh, invsh=invsh, hcore=hcore,
                eri_ao=eri_ao, enuc=enuc, basis=basis, charge=charge, spin=spin,
                fragment_groups=fragment_groups, dmet_mode=dmet_mode,
                reference_label=reference_label, store=store,
            )
        return _run_open_shell_single_dmet(
            norm=norm, mol=mol, mf=mf, atom=atom, nao=nao, sh=sh, invsh=invsh, hcore=hcore,
            eri_ao=eri_ao, enuc=enuc, basis=basis, charge=charge, spin=spin,
            fragment_atoms=fragment_atoms, dmet_mode=dmet_mode,
            reference_label=reference_label, store=store,
        )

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
