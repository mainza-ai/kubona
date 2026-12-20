"""Bounded offline SQD workflow (C2.1 first pass, clean-room S-CORE path).

Runs a deterministic UCCSD state preparation on the Qiskit Aer simulator,
samples computational-basis bitstrings, then diagonalizes the recovered
determinant subspace with Kubona's S-CORE implementation
(``kubona.mitigation.sqd.run_sqd_from_counts``) using PySCF active-space
integrals from the same CASCI orbital space as the reference anchor.

Optional upstream packages (``qiskit-addon-sqd``/``ffsim``/Qiskit Fermions)
are NOT required and are reported as absent; the clean-room path makes no
network calls and spends no QPU credits.
"""

from __future__ import annotations

import importlib.util
import math
import time
from typing import Any

from .constants import ACTIVE_SPACE_QUBIT_CAP
from .geometry import atom_from_problem
from .problem import ProblemValidationError, require_supported_problem
from .provenance import attach_provenance


def _optional_available(module_name: str) -> bool:
    try:
        return importlib.util.find_spec(module_name) is not None
    except Exception:  # noqa: BLE001
        return False


def _maybe_sqd_ai_recovery(
    counts: dict[str, int], h1: Any, eri: Any, e_core: float,
    n_alpha: int, n_beta: int, ncas: int, timeout_s: float = 30.0,
) -> tuple[dict[str, int] | None, dict[str, Any]]:
    """Optional pinned SQD AI recovery worker; absent -> documented S-CORE fallback."""
    import json
    import os
    import shlex
    import subprocess

    cmd_raw = os.getenv("KUBONA_CHEMISTRY_SQD_AI_WORKER_CMD", "").strip()
    if not cmd_raw:
        return None, {"available": False, "used": False, "fallback": "S-CORE",
                      "reason": "optional SQD AI recovery worker not configured"}
    request = {
        "schema": "kubona.chemistry.sqd_ai_worker/v1",
        "counts": {str(k): int(v) for k, v in counts.items()},
        "h1e": [[float(x) for x in row] for row in h1],
        "eri": [[[[float(x) for x in d] for d in c] for c in b] for b in eri],
        "e_core": float(e_core), "ncas": int(ncas),
        "n_alpha": int(n_alpha), "n_beta": int(n_beta),
    }
    try:
        raw = json.dumps(request, sort_keys=True, allow_nan=False).encode("utf-8")
        if len(raw) > 2 * 1024 * 1024:
            return None, {"available": True, "used": False, "fallback": "S-CORE",
                          "error": "SQD AI worker request exceeds 2 MiB cap"}
        cmd = shlex.split(cmd_raw)
        if not cmd:
            return None, {"available": True, "used": False, "fallback": "S-CORE", "error": "empty worker command"}
        proc = subprocess.run(cmd, input=raw, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                              timeout=float(timeout_s), check=False)
    except subprocess.TimeoutExpired:
        return None, {"available": True, "used": False, "fallback": "S-CORE", "error": "SQD AI worker timeout"}
    except Exception as exc:  # noqa: BLE001
        return None, {"available": True, "used": False, "fallback": "S-CORE", "error": f"{type(exc).__name__}: {exc}"}
    if proc.returncode != 0:
        return None, {"available": True, "used": False, "fallback": "S-CORE",
                      "error": f"worker exited {proc.returncode}: {proc.stderr.decode('utf-8', 'replace')[:200]}"}
    try:
        out = json.loads(proc.stdout.decode("utf-8"))
    except Exception as exc:  # noqa: BLE001
        return None, {"available": True, "used": False, "fallback": "S-CORE", "error": f"invalid worker JSON: {exc}"}
    if not isinstance(out, dict) or out.get("ok") is not True:
        return None, {"available": True, "used": False, "fallback": "S-CORE", "error": "worker reported failure"}
    if out.get("network_used") is True:
        return None, {"available": True, "used": False, "fallback": "S-CORE",
                      "error": "worker reported network_used=true; refused (no default network policy)"}
    rec = out.get("recovered_counts")
    if not isinstance(rec, dict) or not rec:
        return None, {"available": True, "used": False, "fallback": "S-CORE",
                      "error": "worker returned no recovered_counts"}
    clean: dict[str, int] = {}
    for k, v in rec.items():
        try:
            c = int(v)
        except (TypeError, ValueError):
            return None, {"available": True, "used": False, "fallback": "S-CORE",
                          "error": "worker returned non-integer counts"}
        if c > 0:
            clean[str(k)] = c
    if not clean:
        return None, {"available": True, "used": False, "fallback": "S-CORE",
                      "error": "worker returned no positive counts"}
    meta = {
        "available": True, "used": True, "fallback": None,
        "method": str(out.get("method") or "external_sqd_ai_recovery")[:128],
        "model_hash": str(out.get("model_hash") or "")[:128],
        "model_version": str(out.get("model_version") or "")[:64],
        "license": str(out.get("license") or "unspecified")[:128],
        "network_used": False,
    }
    return clean, meta


def run_offline_sqd(
    spec: dict[str, Any],
    *,
    shots: int = 2048,
    max_iterations: int = 40,
    sqd_iterations: int = 5,
    n_batches: int = 4,
    max_subspace_dim: int = 256,
    seed: int = 7,
    store: Any | None = None,
    subspace_method: str = "score",
    state_prep: str = "uccsd",
    lucj_reps: int = 1,
) -> dict[str, Any]:
    """Run bounded SQD on an active-space chemistry problem (simulator only).

    ``subspace_method`` is ``score`` (S-CORE multi-batch diagonalization) or
    one of the bounded TrimSQD/ExtSQD frontier subspace selectors (``base``,
    ``ext``, ``trim``) from ``kubona.chemistry.sqd_frontier``.
    """
    t0 = time.perf_counter()
    if not isinstance(spec, dict):
        return {"success": False, "kind": "sqd_offline", "error": "SQD spec must be a JSON object", "error_code": "invalid_problem"}
    try:
        norm = require_supported_problem(spec)
        active = norm["method"].get("active_space") or {}
        ncas = active.get("ncas") if active.get("ncas") is not None else spec.get("ncas")
        nelecas = active.get("nelecas") if active.get("nelecas") is not None else spec.get("nelecas")
        if ncas is None or nelecas is None:
            raise ProblemValidationError("unsupported_active_space", "offline SQD requires explicit ncas and nelecas")
        ncas, nelecas = int(ncas), int(nelecas)
        basis = norm["method"]["basis"]
        charge = int(norm["system"]["charge"])
        spin = int(norm["system"]["spin"])
        _, atom = atom_from_problem(norm)
    except ProblemValidationError as exc:
        return {"success": False, "kind": "sqd_offline", "error": str(exc), "error_code": exc.code}
    if abs(charge) > 2:
        return {"success": False, "kind": "sqd_offline", "error": "offline SQD supports charge in [-2, 2]", "error_code": "unsupported_input"}
    if spin < 0 or spin > 4:
        return {"success": False, "kind": "sqd_offline", "error": "offline SQD supports spin in [0, 4]", "error_code": "unsupported_input"}
    if ncas < 1 or nelecas < 1 or nelecas >= 2 * ncas:
        return {"success": False, "kind": "sqd_offline",
                "error": "offline SQD requires 1<=ncas and 1<=nelecas<2*ncas (at least one virtual orbital)",
                "error_code": "unsupported_active_space"}
    if (nelecas - spin) % 2 != 0 or nelecas < spin:
        return {"success": False, "kind": "sqd_offline",
                "error": f"parity_error: nelecas={nelecas} incompatible with spin={spin}",
                "error_code": "unsupported_active_space"}
    if 2 * ncas > min(ACTIVE_SPACE_QUBIT_CAP, 8):
        return {"success": False, "kind": "sqd_offline",
                "error": f"offline SQD simulator cap is 8 qubits (2*ncas <= 8); got {2 * ncas}",
                "error_code": "unsupported_active_space"}
    if int(shots) < 128 or int(shots) > 100_000:
        return {"success": False, "kind": "sqd_offline", "error": "shots must be in [128,100000]", "error_code": "invalid_problem"}
    if int(max_iterations) < 1 or int(max_iterations) > 500:
        return {"success": False, "kind": "sqd_offline", "error": "max_iterations must be in [1,500]", "error_code": "invalid_problem"}
    if int(sqd_iterations) < 1 or int(sqd_iterations) > 20:
        return {"success": False, "kind": "sqd_offline", "error": "sqd_iterations must be in [1,20]", "error_code": "invalid_problem"}
    if int(n_batches) < 1 or int(n_batches) > 16:
        return {"success": False, "kind": "sqd_offline", "error": "n_batches must be in [1,16]", "error_code": "invalid_problem"}
    if int(max_subspace_dim) < 2 or int(max_subspace_dim) > 4096:
        return {"success": False, "kind": "sqd_offline", "error": "max_subspace_dim must be in [2,4096]", "error_code": "invalid_problem"}
    sub_method = str(subspace_method or "score").strip().lower()
    if sub_method not in ("score", "base", "ext", "trim"):
        return {"success": False, "kind": "sqd_offline",
                "error": "subspace_method must be score|base|ext|trim", "error_code": "invalid_problem"}
    prep_method = str(state_prep or "uccsd").strip().lower()
    if prep_method not in ("uccsd", "lucj"):
        return {"success": False, "kind": "sqd_offline",
                "error": "state_prep must be uccsd or lucj", "error_code": "invalid_problem"}
    if isinstance(lucj_reps, bool) or not isinstance(lucj_reps, int) or lucj_reps < 1 or lucj_reps > 3:
        return {"success": False, "kind": "sqd_offline",
                "error": "lucj_reps must be an integer in [1,3]", "error_code": "invalid_problem"}
    try:
        import numpy as np
        from pyscf import ao2mo, gto, mcscf, scf
        from qiskit import transpile
        from qiskit.quantum_info import Statevector
        from qiskit_aer import AerSimulator
        from qiskit_nature.second_q.circuit.library import HartreeFock, UCCSD
        from qiskit_nature.second_q.drivers import PySCFDriver
        from qiskit_nature.second_q.transformers import ActiveSpaceTransformer
        from kubona.mitigation.ansatz import taper_fermionic_hamiltonian
        from kubona.mitigation.sqd import run_sqd_from_counts
        from scipy.optimize import minimize
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "sqd_offline",
                "error": f"offline SQD dependencies unavailable: {exc}", "error_code": "unsupported_method"}
    try:
        mol = gto.M(atom=atom, basis=basis, charge=charge, spin=spin, verbose=0)
        norb = int(mol.nao_nr())
        if ncas > norb:
            return {"success": False, "kind": "sqd_offline",
                    "error": f"ncas {ncas} exceeds the molecule's {norb} spatial orbitals",
                    "error_code": "unsupported_active_space"}
        mf = scf.RHF(mol) if spin == 0 else scf.ROHF(mol)
        mf.conv_tol = 1e-10
        mf.max_cycle = 200
        mf.kernel()
        if not mf.converged:
            return {"success": False, "kind": "sqd_offline", "error": "reference SCF did not converge", "error_code": "numerical_error"}
        nelecas_spec: Any = nelecas
        if spin != 0:
            na, nb = (nelecas + spin) // 2, (nelecas - spin) // 2
            nelecas_spec = (na, nb)
        cas = mcscf.CASCI(mf, ncas, nelecas_spec)
        e_ref = float(cas.kernel()[0])
        h1, e_core = cas.get_h1eff()
        h2_packed = cas.get_h2eff()
        eri = ao2mo.restore(1, h2_packed, ncas)
        h1 = np.asarray(h1, dtype=float)
        eri = np.asarray(eri, dtype=float)
        e_core = float(e_core)
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "sqd_offline",
                "error": f"active-space integral preparation failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}
    as_nelec = ((nelecas + spin) // 2, (nelecas - spin) // 2) if spin != 0 else nelecas
    try:
        qproblem = PySCFDriver(atom=atom, basis=basis, charge=charge, spin=spin).run()
        reduced = ActiveSpaceTransformer(num_electrons=as_nelec, num_spatial_orbitals=ncas).transform(qproblem)
        mapped = taper_fermionic_hamiltonian(reduced, mode="jordan_wigner")
        mapper = mapped["mapper"]
        qop = mapped["qubit_op"]
        constants = float(mapped["constants"])
        if prep_method == "lucj":
            from kubona.mitigation.ansatz import build_lucj_ansatz
            n_alpha_p, n_beta_p = (nelecas + spin) // 2, (nelecas - spin) // 2
            ansatz = None
            hf_state = None
            lucj_parameter_count = int((7 * int(reduced.num_spatial_orbitals) - 6) * int(lucj_reps))
        else:
            hf_state = HartreeFock(reduced.num_spatial_orbitals, reduced.num_particles, mapper)
            ansatz = UCCSD(reduced.num_spatial_orbitals, reduced.num_particles, mapper,
                           reps=1, initial_state=hf_state)
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "sqd_offline",
                "error": f"state-preparation construction refused: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}
    if int(qop.num_qubits) != 2 * ncas:
        return {"success": False, "kind": "sqd_offline",
                "error": f"state-preparation circuit has {qop.num_qubits} qubits but active space expects {2 * ncas}",
                "error_code": "numerical_error"}

    if prep_method == "uccsd":
        def objective(x: Any) -> float:
            sv = Statevector.from_instruction(ansatz.assign_parameters(x))
            return float(np.real(sv.expectation_value(qop)) + constants)
        opt = minimize(
            objective, np.zeros(int(ansatz.num_parameters), dtype=float),
            method="COBYLA",
            options={"maxiter": int(max_iterations), "rhobeg": 0.3, "tol": 1e-8},
        )
        theta = np.asarray(opt.x if opt.x is not None else np.zeros(int(ansatz.num_parameters)), dtype=float)
        bound_ansatz = ansatz.assign_parameters(theta)
        opt_evals = int(opt.nfev)
        opt_success = bool(opt.success)
        num_params = int(ansatz.num_parameters)
        ansatz_label = "UCCSD reps=1 (Jordan-Wigner)"
        optimizer_label = "COBYLA"
        theta_list = [float(v) for v in theta]
        n_lucj = None
    else:
        # Multi-start deterministic BFGS over the spin-conserving LUCJ circuit
        # (orbital Givens rotations + local diagonal Jastrow). A few starts
        # avoid the HF stationary point (Brillouin) while remaining bounded.
        def _lucj_obj(x: Any) -> float:
            from kubona.mitigation.ansatz import build_lucj_ansatz
            sv = Statevector.from_instruction(build_lucj_ansatz(
                int(reduced.num_spatial_orbitals), n_alpha_p, n_beta_p, x, reps=int(lucj_reps),
            ))
            return float(np.real(sv.expectation_value(qop)) + constants)
        best_x = np.zeros(lucj_parameter_count, dtype=float)
        best_e = float("inf")
        total_nfev = 0
        for trial in range(3):
            rng = np.random.default_rng(int(seed) + trial)
            x0 = rng.normal(0.0, 0.15, size=lucj_parameter_count)
            opt_t = minimize(
                _lucj_obj, x0, method="BFGS",
                options={"maxiter": max(10, min(60, int(max_iterations)))},
            )
            total_nfev += int(opt_t.nfev)
            if opt_t.fun < best_e:
                best_e = float(opt_t.fun)
                best_x = np.asarray(opt_t.x, dtype=float)
        theta = np.asarray(best_x, dtype=float)
        from kubona.mitigation.ansatz import build_lucj_ansatz
        bound_ansatz = build_lucj_ansatz(
            int(reduced.num_spatial_orbitals), n_alpha_p, n_beta_p, theta, reps=int(lucj_reps),
        )
        opt_evals = total_nfev
        opt_success = bool(math.isfinite(best_e))
        num_params = int(lucj_parameter_count)
        ansatz_label = f"LUCJ reps={int(lucj_reps)} (Jordan-Wigner; Givens + Jastrow)"
        optimizer_label = "BFGS (3 deterministic starts)"
        theta_list = [float(v) for v in theta]
        n_lucj = int(lucj_reps)
    state_prep_energy = float(np.real(
        Statevector.from_instruction(bound_ansatz).expectation_value(qop) + constants
    ))
    try:
        bound = transpile(
            bound_ansatz,
            basis_gates=["u1", "u2", "u3", "cx"],
            optimization_level=0,
            seed_transpiler=int(seed),
        )
        measured = bound.copy()
        measured.measure_all()
        sim = AerSimulator()
        raw_counts = sim.run(measured, shots=int(shots), seed_simulator=int(seed)).result().get_counts()
        counts = {str(k).replace(" ", ""): int(v) for k, v in raw_counts.items() if int(v) > 0}
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "sqd_offline",
                "error": f"state-preparation sampling failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}
    n_alpha, n_beta = ((nelecas + spin) // 2, (nelecas - spin) // 2)
    ai_recovery_meta: dict[str, Any] = {"available": False, "used": False, "fallback": "S-CORE"}
    try:
        if sub_method == "score":
            sqd_res = run_sqd_from_counts(
                counts, h1, eri, e_core, n_alpha=n_alpha, n_beta=n_beta,
                n_iterations=int(sqd_iterations), n_batches=int(n_batches),
                max_subspace_dim=int(max_subspace_dim), seed=int(seed),
            )
            sqd_res["subspace_method"] = "score"
            recovered_counts, ai_meta = _maybe_sqd_ai_recovery(
                counts, h1, eri, e_core, n_alpha, n_beta, ncas,
            )
            ai_recovery_meta = ai_meta
            if recovered_counts is not None:
                try:
                    ai_res = run_sqd_from_counts(
                        recovered_counts, h1, eri, e_core, n_alpha=n_alpha, n_beta=n_beta,
                        n_iterations=int(sqd_iterations), n_batches=int(n_batches),
                        max_subspace_dim=int(max_subspace_dim), seed=int(seed),
                    )
                    base_energy = float(sqd_res["energy"])
                    ai_energy = float(ai_res["energy"])
                    ai_recovery_meta["base_sc_core_energy_hartree"] = base_energy
                    ai_recovery_meta["worker_energy_hartree"] = ai_energy
                    ai_recovery_meta["energy_difference_hartree"] = ai_energy - base_energy
                    if ai_energy <= base_energy + 1e-10:
                        sqd_res = ai_res
                        sqd_res["subspace_method"] = "score"
                        ai_recovery_meta["used"] = True
                        ai_recovery_meta["preserved_or_improved"] = True
                    else:
                        ai_recovery_meta["used"] = False
                        ai_recovery_meta["preserved_or_improved"] = False
                        ai_recovery_meta["fallback"] = "S-CORE"
                        ai_recovery_meta["rejected_reason"] = "worker energy did not preserve or improve S-CORE variational energy"
                except Exception as exc:  # noqa: BLE001
                    ai_recovery_meta["used"] = False
                    ai_recovery_meta["fallback"] = "S-CORE"
                    ai_recovery_meta["error"] = f"worker S-CORE diagonalization failed: {type(exc).__name__}: {exc}"
        else:
            from .sqd_frontier import run_sqd_frontier
            fr = run_sqd_frontier(
                counts, h1, eri, float(e_core), n_alpha=n_alpha, n_beta=n_beta,
                method=sub_method, max_subspace_dim=min(int(max_subspace_dim), 512),
                iterations=max(1, min(3, int(sqd_iterations))), seed=int(seed),
            )
            if not fr.get("ok"):
                raise RuntimeError(str(fr.get("error") or "SQD frontier failed"))
            sqd_res = {
                "ok": True,
                "method": fr["method"],
                "energy": float(fr["energy"]),
                "uncertainty": 0.0,  # deterministic single recovered subspace
                "batch_energies": [float(fr["energy"])],
                "subspace_dim": int(fr["subspace_dim"]),
                "total_shots": int(fr["total_shots"]),
                "raw_valid_fraction": 0.0,
                "iterations": fr.get("history", []),
                "variational_upper_bound": True,
                "subspace_method": sub_method,
                "frontier": {
                    "base_energy": fr.get("base_energy"),
                    "improvement_over_base_hartree": fr.get("improvement_over_base_hartree"),
                    "pool_size": fr.get("pool_size"),
                    "determinants": fr.get("determinants"),
                },
            }
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "sqd_offline",
                "error": f"SQD diagonalization failed: {type(exc).__name__}: {exc}",
                "error_code": "numerical_error"}
    energy = float(sqd_res["energy"])
    uncertainty = float(sqd_res.get("uncertainty") or 0.0)
    delta = abs(energy - e_ref)
    chemical_accuracy = bool(math.isfinite(energy) and delta <= 1.6e-3)
    # Offline simulator result: chemical_accuracy reports the numerical gap to
    # the active-space CASCI anchor, but it is never a claimable quantum or
    # hardware claim. Claimability requires an approved claim gate outside
    # this offline rail (shared contract chemistry-claim-policy-v1.json).
    claimable = False
    out: dict[str, Any] = {
        "success": True,
        "kind": "sqd_offline",
        "result_version": "experiment-result-v1",
        "molecule": norm["system"].get("formula") or "custom",
        "atom": atom,
        "basis": basis,
        "charge": charge,
        "spin": spin,
        "method": (f"Offline SQD ({'LUCJ' if prep_method == 'lucj' else 'UCCSD'} state prep + {'S-CORE' if sub_method == 'score' else sub_method.upper()} subspace recovery)"),
        "active_space": {"ncas": ncas, "nelecas": nelecas, "full_space": False},
        "state_prep_method": prep_method,
        "lucj_reps": n_lucj,
        "state_prep": {
            "ansatz": ansatz_label,
            "optimizer": optimizer_label,
            "max_iterations": int(max_iterations),
            "evaluations": int(opt_evals),
            "success": bool(opt_success),
            "num_parameters": int(num_params),
            "energy_statevector": state_prep_energy,
            "theta": theta_list,
        },
        "shots": int(shots),
        "seed": int(seed),
        "unique_sampled_bitstrings": len(counts),
        "counts": counts,
        "subspace_method": sub_method,
        "ai_recovery": ai_recovery_meta,
        "sqd": {
            "method": sqd_res.get("method"),
            "subspace_method": sqd_res.get("subspace_method", sub_method),
            "energy": energy,
            "uncertainty": uncertainty,
            "batch_energies": sqd_res.get("batch_energies"),
            "subspace_dim": sqd_res.get("subspace_dim"),
            "total_shots": sqd_res.get("total_shots"),
            "raw_valid_fraction": sqd_res.get("raw_valid_fraction"),
            "iterations": sqd_res.get("iterations"),
            "variational_upper_bound": sqd_res.get("variational_upper_bound", True),
            **({"frontier": sqd_res["frontier"]} if "frontier" in sqd_res else {}),
        },
        "energy": energy,
        "energy_exact": e_ref,
        "fci_exact_energy": None,
        "active_space_fci_energy": e_ref,
        "anchor_mode": "casci_active_space",
        "delta_mha": delta * 1000.0,
        "chemical_accuracy": chemical_accuracy,
        "chemical_accuracy_limit_mha": 1.6,
        "claimable": claimable,
        "measured": True,
        "hardware": False,
        "simulated_optimizer": True,
        "backend": "qiskit-aer-simulator",
        "provider": "qiskit-aer-simulator",
        "optional_backends": {
            "qiskit_addon_sqd": _optional_available("qiskit_addon_sqd"),
            "ffsim": _optional_available("ffsim"),
            "qiskit_fermions": _optional_available("qiskit_fermions"),
            "selected": "clean_room_s_core",
            "note": "Clean-room S-CORE pipeline; optional upstream packages absent or deliberately not required.",
        },
        "limitations": (
            "Bounded offline simulator SQD with "
            + ("opt-in LUCJ (Givens + local Jastrow) state preparation" if prep_method == "lucj"
               else "UCCSD state preparation")
            + " and clean-room S-CORE/frontier subspace recovery; active-space CASCI is the "
            "reference (not full-molecule FCI). Simulator only: no hardware execution, no "
            "quantum-advantage claim, and no claim of optimized LUCJ hardware/frontier advantage."
        ),
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
        "error_message": "",
    }
    try:
        return attach_provenance(
            out, norm, store=store,
            payloads={
                "sqd_summary": {
                    "active_space": {"ncas": ncas, "nelecas": nelecas},
                    "energy": energy, "energy_exact": e_ref,
                    "shots": int(shots), "counts": counts,
                },
                "active_space_integrals_summary": {
                    "h1_shape": list(h1.shape), "eri_shape": list(eri.shape),
                    "e_core": e_core,
                },
                "ai_recovery": ai_recovery_meta,
            },
        )
    except Exception as exc:  # noqa: BLE001
        return {"success": False, "kind": "sqd_offline",
                "error": f"provenance/artifact store failed: {exc}",
                "error_code": getattr(exc, "code", "internal")}


__all__ = ["run_offline_sqd"]
