"""Classical challenger ladder (real PySCF methods, costs, convergence, provenance).

Every requested method runs independently and returns an honest result entry;
a failed or unsupported method is recorded with its error rather than replaced
by another method's number. Energies are in Hartree; wall/CPU seconds and local
USD estimate (always 0 for local compute) are recorded for cost gates.
"""

from __future__ import annotations

import math
import time
from typing import Any

from .constants import BASIS_ALLOWLIST_V1
from .geometry import atom_from_problem
from .problem import (
    ProblemValidationError,
    active_space_policy_hash,
    require_supported_problem,
)
from .provenance import attach_provenance
from .units import CANONICAL_ENERGY_UNIT

CLASSICAL_METHODS = ("rhf", "rohf", "uhf", "dft", "mp2", "ccsd", "ccsd(t)", "casci", "casscf", "fci")
DFT_FUNCTIONALS = frozenset({"b3lyp", "pbe", "pbe0", "hf", "lda", "blyp", "m06l"})
#: Minimal solvent allowlist with fixed static dielectric constants. PySCF's
#: PCM model is used as a single-point reaction-field correction; absent
#: solvent means gas phase. Unlisted solvents refuse instead of guessing eps.
SOLVENT_ALLOWLIST = {
    "water": 78.3553,
    "methanol": 32.613,
    "ethanol": 24.852,
    "acetonitrile": 35.688,
    "dmso": 46.826,
    "thf": 7.4257,
    "dichloromethane": 8.93,
    "dcm": 8.93,
    "chloroform": 4.7113,
    "toluene": 2.3741,
}
MAX_CORRELATED_ORBITALS = 30
MAX_FCI_ORBITALS = 8
MAX_CAS_ORBITALS = 12


def resolve_solvent(raw: Any) -> dict[str, Any] | None:
    """Resolve a solvent request to an explicit IEF-PCM dielectric model."""
    if raw is None:
        return None
    if isinstance(raw, str):
        name = raw.strip().lower()
    elif isinstance(raw, dict):
        name = str(raw.get("name") or raw.get("solvent") or "").strip().lower()
    else:
        raise ProblemValidationError("unsupported_input", "solvent must be a string or object with name")
    if not name:
        if isinstance(raw, dict) and raw.get("eps") is not None:
            try:
                eps = float(raw["eps"])
            except (TypeError, ValueError):
                eps = -1.0
            if not math.isfinite(eps) or eps <= 1.0:
                raise ProblemValidationError("unsupported_input", "explicit solvent eps must be finite and > 1")
            return {"name": "custom", "eps": eps, "pcm_method": "IEF-PCM"}
        return None
    if name not in SOLVENT_ALLOWLIST:
        raise ProblemValidationError(
            "unsupported_input",
            f"solvent {name!r} not in allowlist {sorted(SOLVENT_ALLOWLIST)}; supply explicit exact-compound eps to override",
        )
    return {"name": name, "eps": SOLVENT_ALLOWLIST[name], "pcm_method": "IEF-PCM"}


def _apply_pcm(mf: Any, solvent: dict[str, Any] | None) -> Any:
    if solvent is None:
        return mf
    pcm = mf.PCM()
    pcm.with_solvent.method = str(solvent.get("pcm_method") or "IEF-PCM")
    pcm.with_solvent.eps = float(solvent["eps"])
    return pcm


def _spin_diag(mf: Any, spin: int) -> dict[str, Any]:
    """<S^2> and contamination vs the exact S(S+1) for the requested spin."""
    expected = 0.25 * int(spin) * (int(spin) + 2)
    try:
        val = mf.spin_square()
        s2 = float(val[0]) if isinstance(val, (tuple, list)) else float(val)
        if math.isfinite(s2):
            return {
                "spin_squared": s2,
                "expected_spin_squared": expected,
                "spin_contamination": s2 - expected,
            }
    except Exception:  # noqa: BLE001 — diagnostic unavailable is simply omitted
        pass
    return {"expected_spin_squared": expected}


def _method_failure(method: str, error: str, **extra: Any) -> dict[str, Any]:
    return {
        "method": method,
        "success": False,
        "error": error,
        "energy_hartree": None,
        "energy_kind": None,
        "converged": False,
        **extra,
    }


def _run_single_method(
    method: str,
    atom: str,
    basis: str,
    charge: int,
    spin: int,
    *,
    functional: str | None = None,
    active_space: dict[str, Any] | None = None,
    solvent: dict[str, Any] | None = None,
) -> dict[str, Any]:
    from pyscf import gto, scf, mp, cc, mcscf, dft, fci

    t0 = time.perf_counter()
    cpu0 = time.process_time()
    base: dict[str, Any] = {"basis": basis}
    if solvent is not None:
        base["solvent"] = {
            "name": solvent["name"], "eps": solvent["eps"],
            "pcm_method": solvent.get("pcm_method", "IEF-PCM"),
        }
    try:
        mol = gto.M(atom=atom, basis=basis, charge=int(charge), spin=int(spin), verbose=0)
        norb = int(mol.nao_nr())
        nelec = int(mol.nelectron)
        base.update({"n_orbitals": norb, "n_electrons": nelec, "spin": int(spin), "charge": int(charge)})
        if norb <= 0 or nelec <= 0:
            return _method_failure(method, "PySCF built an empty molecule", **base)

        if method == "rhf" and spin != 0:
            return _method_failure(method, "rhf requires spin=0; use rohf or uhf", **base)
        if method in ("mp2", "ccsd", "ccsd(t)") and norb > MAX_CORRELATED_ORBITALS:
            return _method_failure(method, f"{method} capped at {MAX_CORRELATED_ORBITALS} orbitals, got {norb}", **base)
        if method == "fci" and norb > MAX_FCI_ORBITALS:
            return _method_failure(method, f"fci capped at {MAX_FCI_ORBITALS} orbitals, got {norb}", **base)
        if method in ("casci", "casscf"):
            if not isinstance(active_space, dict) or active_space.get("ncas") is None or active_space.get("nelecas") is None:
                return _method_failure(method, "active space requires ncas and nelecas", **base)
            ncas = int(active_space["ncas"])
            nelecas = int(active_space["nelecas"])
            if ncas < 1 or ncas > MAX_CAS_ORBITALS or ncas > norb:
                return _method_failure(method, f"active space ncas {ncas} outside [1,{min(MAX_CAS_ORBITALS, norb)}]", **base)
            if nelecas < 1 or nelecas > min(nelec, 2 * ncas):
                return _method_failure(method, f"active space nelecas {nelecas} incompatible with molecule/ncas", **base)
            if spin != 0 and (nelecas < spin or (nelecas - spin) % 2 != 0):
                return _method_failure(method, f"active space nelecas {nelecas} incompatible with spin {spin}", **base)

        if method in ("rhf", "rohf", "uhf", "mp2", "ccsd", "ccsd(t)"):
            if method == "rhf":
                mf = scf.RHF(mol)
            elif method == "rohf":
                mf = scf.ROHF(mol)
            elif method == "mp2":
                mf = scf.RHF(mol) if spin == 0 else scf.ROHF(mol)
            else:
                mf = scf.UHF(mol)
            mf.conv_tol = 1e-10
            mf.max_cycle = 200
            mf = _apply_pcm(mf, solvent)
            mf.kernel()
            if not mf.converged:
                return _method_failure(method, "SCF did not converge", **base)
            spin_diag = _spin_diag(mf, spin)
            if method in ("rhf", "rohf", "uhf"):
                energy = float(mf.e_tot)
                return {
                    "method": method, "success": True, "error": "",
                    "energy_hartree": energy, "energy_kind": "mean_field_variational",
                    "converged": True, "scf_energy_hartree": energy,
                    "wall_seconds": time.perf_counter() - t0,
                    "cpu_seconds": time.process_time() - cpu0,
                    "cost_usd_estimate": 0.0,
                    **spin_diag, **base,
                }
            if method == "mp2":
                mp2 = mp.MP2(mf)
                mp2.kernel()
                e_corr = float(mp2.e_corr)
                energy = float(mf.e_tot + e_corr)
                if not math.isfinite(energy):
                    return _method_failure(method, "MP2 returned a non-finite energy", **base)
                return {
                    "method": method, "success": True, "error": "",
                    "energy_hartree": energy, "energy_kind": "correlated_nonvariational",
                    "converged": True, "scf_energy_hartree": float(mf.e_tot),
                    "correlation_energy_hartree": e_corr,
                    "wall_seconds": time.perf_counter() - t0,
                    "cpu_seconds": time.process_time() - cpu0,
                    "cost_usd_estimate": 0.0,
                    **spin_diag, **base,
                }
            ccsd = cc.CCSD(mf)
            e_corr, _, _ = ccsd.kernel()
            energy = float(mf.e_tot + e_corr)
            out = {
                "method": method, "success": True, "error": "",
                "energy_hartree": energy, "energy_kind": "correlated_nonvariational",
                "converged": bool(getattr(ccsd, "converged", True)),
                "scf_energy_hartree": float(mf.e_tot),
                "correlation_energy_hartree": float(e_corr),
                "wall_seconds": time.perf_counter() - t0,
                "cpu_seconds": time.process_time() - cpu0,
                "cost_usd_estimate": 0.0,
                **spin_diag, **base,
            }
            if method == "ccsd(t)":
                et = float(ccsd.ccsd_t())
                if not math.isfinite(et):
                    return _method_failure(method, "CCSD(T) triples returned non-finite energy", **base)
                out["energy_hartree"] = float(energy + et)
                out["perturbative_triples_energy_hartree"] = et
            return out

        if method == "dft":
            fn = str(functional or "b3lyp").strip().lower()
            if fn not in DFT_FUNCTIONALS:
                return _method_failure(method, f"DFT functional {functional!r} not in allowlist {sorted(DFT_FUNCTIONALS)}", **base)
            mf = dft.RKS(mol) if spin == 0 else dft.UKS(mol)
            mf.xc = fn
            mf.conv_tol = 1e-10
            mf.max_cycle = 200
            mf = _apply_pcm(mf, solvent)
            mf.kernel()
            if not mf.converged:
                return _method_failure(method, "DFT SCF did not converge", **base)
            return {
                "method": method, "success": True, "error": "",
                "energy_hartree": float(mf.e_tot), "energy_kind": "ks_dft",
                "converged": True, "functional": fn,
                "wall_seconds": time.perf_counter() - t0,
                "cpu_seconds": time.process_time() - cpu0,
                "cost_usd_estimate": 0.0,
                **_spin_diag(mf, spin), **base,
            }

        if method == "fci":
            mf = scf.RHF(mol) if spin == 0 else scf.ROHF(mol)
            mf = _apply_pcm(mf, solvent)
            mf.kernel()
            e, _ = fci.FCI(mf).kernel()
            return {
                "method": method, "success": True, "error": "",
                "energy_hartree": float(e), "energy_kind": "exact_in_basis",
                "converged": True,
                "wall_seconds": time.perf_counter() - t0,
                "cpu_seconds": time.process_time() - cpu0,
                "cost_usd_estimate": 0.0,
                **_spin_diag(mf, spin), **base,
            }

        if method in ("casci", "casscf"):
            ncas = int(active_space["ncas"])  # type: ignore[index]
            nelecas = int(active_space["nelecas"])  # type: ignore[index]
            if spin != 0:
                na, nb = (nelecas + spin) // 2, (nelecas - spin) // 2
                nelecas_spec: Any = (na, nb)
            else:
                nelecas_spec = nelecas
            mf = scf.RHF(mol) if spin == 0 else scf.ROHF(mol)
            mf = _apply_pcm(mf, solvent)
            mf.kernel()
            if not mf.converged:
                return _method_failure(method, "reference SCF did not converge", **base)
            solver = mcscf.CASCI(mf, ncas, nelecas_spec) if method == "casci" else mcscf.CASSCF(mf, ncas, nelecas_spec)
            result = solver.kernel()
            e = result[0] if isinstance(result, tuple) else result
            return {
                "method": method, "success": True, "error": "",
                "energy_hartree": float(e), "energy_kind": "variational_upper_bound",
                "converged": bool(getattr(solver, "converged", True)),
                "ncas": ncas, "nelecas": nelecas,
                "wall_seconds": time.perf_counter() - t0,
                "cpu_seconds": time.process_time() - cpu0,
                "cost_usd_estimate": 0.0,
                **_spin_diag(mf, spin), **base,
            }
        return _method_failure(method, f"unsupported classical method {method!r}", **base)
    except Exception as exc:  # noqa: BLE001 — each method failure is recorded honestly
        return _method_failure(method, f"{type(exc).__name__}: {exc}", **base)


def run_classical_challenger(
    spec: dict[str, Any],
    *,
    store: Any | None = None,
) -> dict[str, Any]:
    """Run one or more real classical chemistry methods and return typed results."""
    if not isinstance(spec, dict):
        return {"success": False, "error": "classical_challenger spec must be a JSON object", "error_code": "invalid_problem"}
    try:
        raw = dict(spec)
        methods_raw = raw.get("methods")
        if methods_raw is None:
            drv = raw.get("driver")
            if drv is None and isinstance(raw.get("method"), str) and raw["method"].lower() not in ("vqe", "sqd", "qpe", "qse"):
                drv = raw["method"]
            methods = [str(drv or "rhf").strip().lower()]
        elif isinstance(methods_raw, list) and methods_raw and all(isinstance(m, str) for m in methods_raw):
            methods = [m.strip().lower() for m in methods_raw]
        else:
            return {"success": False, "error": "methods must be a non-empty array of method names", "error_code": "invalid_problem"}
        bad = [m for m in methods if m not in CLASSICAL_METHODS]
        if bad:
            return {"success": False, "error": f"unsupported classical method(s) {bad}; allowed {list(CLASSICAL_METHODS)}", "error_code": "unsupported_method"}
        probe = dict(raw)
        if isinstance(probe.get("method"), dict):
            probe["method"] = dict(probe["method"])
            if not probe["method"].get("active_space") and (raw.get("ncas") is not None or raw.get("nelecas") is not None):
                probe["method"]["active_space"] = {
                    "ncas": raw.get("ncas"), "nelecas": raw.get("nelecas"),
                    "selection_method": raw.get("active_space_selection") or "manual",
                    "orbitals": raw.get("orbital_source") or "canonical",
                    "rationale": raw.get("active_space_rationale"),
                }
        elif not isinstance(probe.get("method"), dict):
            probe["method"] = methods[0]
        norm = require_supported_problem(probe)
        active = norm["method"].get("active_space")
        functional = raw.get("functional") or norm["method"].get("functional")
        raw_solvent = raw.get("solvent") if raw.get("solvent") is not None else norm["method"].get("solvent")
        solvent = resolve_solvent(raw_solvent)
        _, atom = atom_from_problem(norm)
    except ProblemValidationError as exc:
        return {"success": False, "error": str(exc), "error_code": exc.code}

    entries = []
    max_cost_estimate = 0.0
    for method in methods:
        entry = _run_single_method(
            method, atom, norm["method"]["basis"], norm["system"]["charge"], norm["system"]["spin"],
            functional=functional, active_space=active, solvent=solvent,
        )
        entries.append(entry)
        max_cost_estimate = max(max_cost_estimate, float(entry.get("cost_usd_estimate", 0.0) or 0.0))
    succeeded = [e for e in entries if e.get("success")]
    primary = succeeded[-1] if succeeded else None
    if not succeeded:
        return {
            "success": False,
            "kind": "classical_challenger",
            "result_version": "experiment-result-v1",
            "error": "all requested classical methods failed: " + "; ".join(
                f"{e.get('method')}: {e.get('error')}" for e in entries
            ),
            "error_code": "numerical_error",
            "methods": entries,
        }
    problem_for_prov = norm
    out: dict[str, Any] = {
        "success": True,
        "kind": "classical_challenger",
        "result_version": "experiment-result-v1",
        "molecule": norm["system"].get("formula") or "custom",
        "basis": norm["method"]["basis"],
        "charge": norm["system"]["charge"],
        "spin": norm["system"]["spin"],
        "solvent": solvent["name"] if solvent else None,
        "environment_model": ("IEF-PCM" if solvent else "gas_phase"),
        "atom": atom,
        "methods": entries,
        "succeeded_methods": [e["method"] for e in succeeded],
        "primary_method": primary["method"],
        "primary_energy_hartree": primary["energy_hartree"],
        "primary_energy_kind": primary["energy_kind"],
        "energy_unit": CANONICAL_ENERGY_UNIT,
        "cost_usd_estimate": 0.0,
        "measured": False,
        "hardware": False,
        "claimable": False,
        "evidence_class": "classical_challenger",
        "limitations": (
            "Classical computed energies only; not an experimental measurement and not a quantum claim. "
            "Correlated methods (MP2/CCSD/CCSD(T)) are non-variational; CASCI/CASSCF/FCI are variational within the stated basis/active space. "
            + ("PCM is a single-point reaction-field model with the stated dielectric constant. " if solvent else "Gas-phase model. ")
            + "UHF/UKS spin_squared and spin_contamination are reported when PySCF provides them."
        ),
        "execution_time_ms": sum(float(e.get("wall_seconds", 0.0) or 0.0) for e in entries) * 1000.0,
    }
    payloads = {
        "challenger_summary": {
            "methods": [
                {k: v for k, v in e.items() if k in (
                    "method", "success", "energy_hartree", "energy_kind", "converged", "error",
                    "n_orbitals", "n_electrons", "ncas", "nelecas", "functional", "solvent",
                    "spin_squared", "expected_spin_squared", "spin_contamination",
                )}
                for e in entries
            ]
        }
    }
    try:
        return attach_provenance(
            out, problem_for_prov, store=store, active_space=active, payloads=payloads,
        )
    except Exception as exc:  # noqa: BLE001 — provenance/artifact failure must not be hidden
        return {
            "success": False,
            "kind": "classical_challenger",
            "result_version": "experiment-result-v1",
            "error": f"provenance/artifact store failed: {exc}",
            "error_code": getattr(exc, "code", "internal"),
        }


__all__ = [
    "CLASSICAL_METHODS",
    "DFT_FUNCTIONALS",
    "SOLVENT_ALLOWLIST",
    "resolve_solvent",
    "run_classical_challenger",
]
