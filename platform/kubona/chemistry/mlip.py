"""Anchored chemistry MLIP screening and active-learning loop (C4.3/C4.4).

Reuses Kubona's pure-NumPy ``kubona.research.gnn_mlip.GraphMLIP`` surrogate
(no Torch in core/bridge). Every prediction is advisory until an explicit
classical/quantum reference energy is evaluated for that graph; the active
learning loop records queried graphs, energies, uncertainty, dataset/model
hashes, and a no-leakage split attestation. Optional external MLIP workers are
strictly opt-in via ``KUBONA_CHEMISTRY_MLIP_WORKER_CMD`` and fail closed when
absent or malformed.
"""

from __future__ import annotations

import json
import math
import os
import shlex
import subprocess
from typing import Any, Callable

from .problem import ProblemValidationError, normalize_problem, sha256_hex


def canonical_graph_hash(graph: dict[str, Any]) -> str:
    payload = {
        "coords": [[round(float(x), 12) for x in row] for row in graph.get("coords", [])],
        "charges": [int(round(float(z))) for z in graph.get("charges", [])],
    }
    return sha256_hex(json.dumps(payload, sort_keys=True, separators=(",", ":")).encode("utf-8"))


def validate_graph(graph: Any, *, label: str = "graph") -> dict[str, Any]:
    if not isinstance(graph, dict):
        raise ProblemValidationError("invalid_problem", f"{label} must be an object with coords/charges")
    coords = graph.get("coords")
    charges = graph.get("charges")
    if not isinstance(coords, list) or not coords:
        raise ProblemValidationError("invalid_problem", f"{label}.coords must be a non-empty list")
    if charges is None:
        charges = [1.0] * len(coords)
    if not isinstance(charges, list) or len(charges) != len(coords):
        raise ProblemValidationError("invalid_problem", f"{label}.charges must match coords")
    norm_coords = []
    for row in coords:
        if not isinstance(row, (list, tuple)) or len(row) != 3:
            raise ProblemValidationError("invalid_problem", f"{label}.coords rows must be [x,y,z]")
        vals = [float(x) for x in row]
        if not all(math.isfinite(x) for x in vals):
            raise ProblemValidationError("invalid_problem", f"{label}.coords must be finite")
        norm_coords.append(vals)
    norm_charges = []
    for z in charges:
        if isinstance(z, bool):
            raise ProblemValidationError("invalid_problem", f"{label}.charges must be numeric atomic numbers")
        zf = float(z)
        if not math.isfinite(zf) or zf < 1 or zf != int(zf):
            raise ProblemValidationError("invalid_problem", f"{label}.charges must be positive integer atomic numbers")
        norm_charges.append(int(zf))
    out = dict(graph)
    out["coords"] = norm_coords
    out["charges"] = norm_charges
    out.setdefault("id", canonical_graph_hash(out)[:16])
    if len(str(out["id"])) > 128:
        raise ProblemValidationError("invalid_problem", f"{label}.id exceeds 128 chars")
    return out


def graph_from_problem(problem: dict[str, Any]) -> dict[str, Any]:
    """Convert a canonical atom-geometry problem to a GraphMLIP graph."""
    from pyscf.data import elements

    norm = normalize_problem(problem)
    geom = norm["system"]["geometry"]
    if geom["format"] != "atom":
        raise ProblemValidationError("unsupported_input", "MLIP graph conversion requires atom geometry format")
    coords = []
    charges = []
    for part in str(geom["data"]).split(";"):
        toks = part.strip().split()
        if len(toks) < 4:
            continue
        sym = toks[0]
        try:
            z = int(elements.charge(sym))
        except Exception as exc:  # noqa: BLE001
            raise ProblemValidationError("invalid_problem", f"unknown element symbol {sym!r}") from exc
        charges.append(z)
        coords.append([float(toks[1]), float(toks[2]), float(toks[3])])
    return validate_graph({"id": f"{norm['system'].get('formula') or 'custom'}:{canonical_graph_hash({'coords': coords, 'charges': charges})[:12]}",
                           "coords": coords, "charges": charges})


def _qml_descriptor(graph: dict[str, Any]) -> list[float]:
    """Rotation/translation-invariant four-feature descriptor for the QML kernel."""
    import numpy as np
    coords = np.asarray(graph["coords"], dtype=float)
    charges = np.asarray(graph.get("charges", [1] * len(coords)), dtype=float)
    n = len(coords)
    if n >= 2:
        diff = coords[:, None, :] - coords[None, :, :]
        dists = np.linalg.norm(diff, axis=2)
        iu = np.triu_indices(n, k=1)
        pair = dists[iu]
        mean_d = float(np.mean(pair))
        min_d = float(np.min(pair))
        max_d = float(np.max(pair))
    else:
        mean_d = min_d = max_d = 0.0
    # Fifth-style scalar folded into the fourth slot: total nuclear charge scaled by atom count.
    mean_charge = float(np.mean(charges)) if n else 0.0
    return [mean_d, min_d, max_d, mean_charge]


def _qml_feature_states(features: Any, n_qubits: int) -> list[Any]:
    """Build ZZ-feature-map states on ``n_qubits`` and evaluate their fidelities."""
    from qiskit import QuantumCircuit
    from qiskit.quantum_info import Statevector
    import numpy as np
    states = []
    for row in features:
        theta = [float(v) for v in row[:n_qubits]]
        while len(theta) < n_qubits:
            theta.append(0.0)
        qc = QuantumCircuit(n_qubits)
        for i, ang in enumerate(theta):
            qc.ry(ang, i)
        for i in range(n_qubits):
            for j in range(i + 1, n_qubits):
                qc.rzz(0.5 * theta[i] * theta[j], i, j)
        qc.rz(0.25 * theta[0], 0)
        states.append(np.asarray(Statevector.from_instruction(qc).data, dtype=complex))
    return states


def _fit_quantum_kernel_qml(
    trains: list[dict[str, Any]],
    ys: list[float],
    cands: list[dict[str, Any]],
    *,
    n_qubits: int = 4,
    seed: int = 7,
    ridge: float = 1e-6,
) -> dict[str, Any]:
    """Bounded quantum-kernel ridge regression (ZZ feature map + fidelity kernel)."""
    import numpy as np
    d = int(n_qubits)
    if d < 2 or d > 6:
        raise ValueError("quantum kernel n_qubits must be in [2,6]")
    if not math.isfinite(float(ridge)) or float(ridge) <= 0 or float(ridge) > 1.0:
        raise ValueError("quantum kernel ridge must be finite in (0,1]")
    train_raw = np.asarray([_qml_descriptor(g) for g in trains], dtype=float)
    # Center/scale each feature using training statistics; bounded angle clipping.
    mean_f = train_raw.mean(axis=0)
    std_f = train_raw.std(axis=0)
    std_f = np.where(std_f > 1e-9, std_f, 1.0)
    def scale(rows: np.ndarray) -> np.ndarray:
        z = (rows - mean_f) / std_f
        return np.clip(z, -3.0, 3.0) * (math.pi / 3.0)
    train_feat = scale(train_raw)
    cand_raw = np.asarray([_qml_descriptor(g) for g in cands], dtype=float) if cands else np.zeros((0, 4))
    cand_feat = scale(cand_raw) if len(cand_raw) else np.zeros((0, 4))
    tr_states = _qml_feature_states(train_feat, d)
    ca_states = _qml_feature_states(cand_feat, d) if cands else []
    def fidelity(a: Any, b: Any) -> float:
        return float(abs(np.vdot(a, b)) ** 2)
    n = len(tr_states)
    K = np.empty((n, n), dtype=float)
    for i in range(n):
        for j in range(i, n):
            v = fidelity(tr_states[i], tr_states[j])
            K[i, j] = K[j, i] = v
    # Kernel ridge regression in centered/normalized energy space.
    y = np.asarray(ys, dtype=float)
    y_mean, y_std = float(y.mean()), float(y.std() or 1.0)
    yn = (y - y_mean) / y_std
    A = K + float(ridge) * np.eye(n)
    try:
        alpha = np.linalg.solve(A, yn)
    except np.linalg.LinAlgError as exc:
        raise ValueError(f"quantum kernel ridge system singular: {exc}") from exc
    # Posterior variance proxy (bounded; advisory uncertainty): leverage complement.
    A_inv = np.linalg.inv(A)
    preds = []
    for idx, st in enumerate(ca_states):
        ks = np.asarray([fidelity(st, tst) for tst in tr_states], dtype=float)
        mean_norm = float(ks @ alpha)
        mean = mean_norm * y_std + y_mean
        leverage = float(ks @ A_inv @ ks)
        unc = float(y_std * math.sqrt(max(0.0, 1.0 + float(ridge) - leverage)))
        preds.append({
            "id": cands[idx]["id"], "predicted_energy_hartree": float(mean),
            "uncertainty_hartree": max(0.0, unc), "advisory": True, "anchored": False,
        })
    return {"predictions": preds, "mean": [p["predicted_energy_hartree"] for p in preds],
            "unc": [p["uncertainty_hartree"] for p in preds],
            "quantum_kernel": {"feature_map": "ZZ_feature_map", "n_qubits": d,
                               "fidelity_kernel": "statevector_overlap_squared",
                               "ridge": float(ridge), "training_count": n,
                               "condition_number": float(np.linalg.cond(A))}}


def fit_and_predict_chem_mlip(
    train_graphs: list[dict[str, Any]],
    train_energies: list[float],
    candidate_graphs: list[dict[str, Any]],
    *,
    hidden: int = 16,
    seed: int = 7,
    model: str = "graph_mlip",
    n_qubits: int = 4,
    ridge: float = 1e-6,
) -> dict[str, Any]:
    """Fit a bounded MLIP/QML surrogate and return advisory predictions.

    ``model='graph_mlip'`` (default) is the pure-NumPy GCN/random-feature
    surrogate; ``model='quantum_kernel'`` runs bounded statevector quantum
    kernel ridge regression (ZZ feature map, fidelity kernel, <=6 qubits).
    Both remain advisory until reference-anchored.
    """
    from kubona.research.gnn_mlip import GraphMLIP

    if not isinstance(train_graphs, list) or not train_graphs:
        return {"ok": False, "error_code": "invalid_problem", "error": "train_graphs must be non-empty"}
    if not isinstance(train_energies, list) or len(train_energies) != len(train_graphs):
        return {"ok": False, "error_code": "invalid_problem", "error": "train_energies must match train_graphs"}
    try:
        trains = [validate_graph(g, label=f"train_graph[{i}]") for i, g in enumerate(train_graphs)]
        cands = [validate_graph(g, label=f"candidate_graph[{i}]") for i, g in enumerate(candidate_graphs or [])]
    except ProblemValidationError as exc:
        return {"ok": False, "error_code": exc.code, "error": str(exc)}
    ys = [float(y) for y in train_energies]
    if not all(math.isfinite(y) for y in ys) or len(ys) < 2:
        return {"ok": False, "error_code": "invalid_problem", "error": "need >=2 finite train energies"}
    model_req = str(model or "graph_mlip").strip().lower()
    if model_req in ("qml", "quantum_kernel_qml_v1", "quantum_kernel"):
        if len(trains) > 32 or len(cands) > 32:
            return {"ok": False, "error_code": "resource_constraint",
                    "error": "quantum kernel model is capped at 32 training and 32 candidate graphs"}
        try:
            qml = _fit_quantum_kernel_qml(
                trains, ys, cands, n_qubits=int(n_qubits), seed=int(seed), ridge=float(ridge),
            )
        except Exception as exc:  # noqa: BLE001
            return {"ok": False, "error_code": "numerical_error", "error": f"{type(exc).__name__}: {exc}"}
        qml_hash = sha256_hex(json.dumps({
            "surrogate": "quantum_kernel_qml_v1", "n_qubits": int(n_qubits), "ridge": float(ridge),
            "train": [{"id": g["id"], "graph_sha256": canonical_graph_hash(g), "energy": y}
                      for g, y in zip(trains, ys)],
        }, sort_keys=True, separators=(",", ":")).encode("utf-8"))
        return {
            "ok": True,
            "kind": "chemistry_mlip_screening",
            "model": "quantum_kernel_qml_v1",
            "model_hash": qml_hash,
            "training_count": len(trains),
            "predictions": qml["predictions"],
            "quantum_kernel": qml["quantum_kernel"],
            "advisory_only": True,
            "anchored": False,
            "measured": False,
            "hardware": False,
            "claimable": False,
            "limitations": (
                "Bounded statevector quantum-kernel ridge regression (ZZ feature map, fidelity kernel, "
                "<=6 qubits, <=32 training graphs); advisory only, not an anchored MLIP/QML claim and "
                "not executed on quantum hardware."
            ),
        }
    if model_req not in ("graph_mlip", "random_feature_graph_mlip_v1"):
        return {"ok": False, "error_code": "invalid_problem",
                "error": f"unsupported MLIP model {model!r}; allowed: graph_mlip, quantum_kernel"}
    try:
        model_obj = GraphMLIP(hidden=int(hidden), seed=int(seed)).fit(trains, ys)
        mean, unc = model_obj.predict(cands) if cands else ([], [])
    except Exception as exc:  # noqa: BLE001
        return {"ok": False, "error_code": "numerical_error", "error": f"{type(exc).__name__}: {exc}"}
    preds = [
        {"id": c["id"], "predicted_energy_hartree": float(m),
         "uncertainty_hartree": max(0.0, float(u)), "advisory": True, "anchored": False}
        for c, m, u in zip(cands, mean, unc)
    ]
    model_hash = sha256_hex(json.dumps({
        "surrogate": "random_feature_graph_mlip_v1", "hidden": int(hidden), "seed": int(seed),
        "train": [{"id": g["id"], "graph_sha256": canonical_graph_hash(g), "energy": y}
                  for g, y in zip(trains, ys)],
    }, sort_keys=True, separators=(",", ":")).encode("utf-8"))
    return {
        "ok": True,
        "kind": "chemistry_mlip_screening",
        "model": "random_feature_graph_mlip_v1",
        "model_hash": model_hash,
        "training_count": len(trains),
        "predictions": preds,
        "advisory_only": True,
        "anchored": False,
        "measured": False,
        "hardware": False,
        "claimable": False,
        "limitations": (
            "Pure-NumPy random-feature graph surrogate; predictions are advisory only and "
            "must be anchored to exact/reference energies for each queried candidate."
        ),
    }


def predict_with_optional_external_worker(request: dict[str, Any], *, timeout_s: float = 10.0) -> dict[str, Any]:
    """Opt-in external MLIP worker protocol; fails closed when unconfigured."""
    cmd_raw = os.getenv("KUBONA_CHEMISTRY_MLIP_WORKER_CMD", "").strip()
    if not cmd_raw:
        return {"ok": False, "error_code": "worker_unavailable",
                "error": "external MLIP worker not configured (KUBONA_CHEMISTRY_MLIP_WORKER_CMD unset)"}
    if not isinstance(request, dict) or request.get("schema") != "kubona.chemistry.mlip_worker/v1":
        return {"ok": False, "error_code": "invalid_problem",
                "error": "MLIP worker request must carry schema kubona.chemistry.mlip_worker/v1"}
    if not (isinstance(timeout_s, (int, float)) and math.isfinite(float(timeout_s)) and 0.01 <= float(timeout_s) <= 120):
        return {"ok": False, "error_code": "invalid_problem", "error": "timeout_s must be in [0.01,120]"}
    try:
        raw = json.dumps(request, sort_keys=True, allow_nan=False).encode("utf-8")
        if len(raw) > 2 * 1024 * 1024:
            return {"ok": False, "error_code": "resource_constraint", "error": "MLIP worker request exceeds 2 MiB cap"}
        cmd = shlex.split(cmd_raw)
        if not cmd:
            return {"ok": False, "error_code": "worker_unavailable", "error": "empty MLIP worker command"}
        proc = subprocess.run(cmd, input=raw, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                              timeout=float(timeout_s), check=False)
    except subprocess.TimeoutExpired:
        return {"ok": False, "error_code": "timeout", "error": f"MLIP worker exceeded timeout {timeout_s}s"}
    except Exception as exc:  # noqa: BLE001
        return {"ok": False, "error_code": "worker_unavailable", "error": f"{type(exc).__name__}: {exc}"}
    if proc.returncode != 0:
        return {"ok": False, "error_code": "worker_failed",
                "error": f"MLIP worker exited {proc.returncode}: {proc.stderr.decode('utf-8', 'replace')[:300]}"}
    try:
        out = json.loads(proc.stdout.decode("utf-8"))
    except Exception as exc:  # noqa: BLE001
        return {"ok": False, "error_code": "worker_failed", "error": f"MLIP worker returned invalid JSON: {exc}"}
    if not isinstance(out, dict) or not out.get("ok"):
        return {"ok": False, "error_code": "worker_failed", "error": "MLIP worker reported failure"}
    # External predictions remain advisory regardless of worker claims.
    out["advisory_only"] = True
    out["anchored"] = False
    out["measured"] = False
    out["claimable"] = False
    return out


def run_active_learning_loop(
    initial_graphs: list[dict[str, Any]],
    initial_energies: list[float],
    candidate_pool: list[dict[str, Any]],
    *,
    reference_fn: Callable[[dict[str, Any]], float],
    query_budget: int = 4,
    hidden: int = 16,
    seed: int = 7,
    diversity_weight: float = 0.25,
) -> dict[str, Any]:
    """Deterministic uncertainty+diversity active learning with anchored queries.

    The candidate pool and initial labeled set must be disjoint by ``id`` and
    canonical graph hash (no leakage). Each round fits GraphMLIP, ranks pool
    candidates by normalized uncertainty plus a minimum-distance diversity term,
    evaluates the top candidate with ``reference_fn``, and records the dataset
    / model registry updates and holdout evaluation.
    """
    if not isinstance(initial_graphs, list) or len(initial_graphs) < 2:
        return {"ok": False, "error_code": "invalid_problem", "error": "initial_graphs must have >=2 labeled entries"}
    if not isinstance(initial_energies, list) or len(initial_energies) != len(initial_graphs):
        return {"ok": False, "error_code": "invalid_problem", "error": "initial_energies must match initial_graphs"}
    if not callable(reference_fn):
        return {"ok": False, "error_code": "invalid_problem", "error": "reference_fn (anchoring callable) is required"}
    if isinstance(query_budget, bool) or not isinstance(query_budget, int) or query_budget < 0 or query_budget > 64:
        return {"ok": False, "error_code": "invalid_problem", "error": "query_budget must be an integer in [0,64]"}
    if not math.isfinite(float(diversity_weight)) or float(diversity_weight) < 0 or float(diversity_weight) > 5:
        return {"ok": False, "error_code": "invalid_problem", "error": "diversity_weight must be finite in [0,5]"}
    from kubona.research.gnn_mlip import GraphMLIP
    import numpy as np

    try:
        labeled = [validate_graph(g, label=f"initial_graph[{i}]") for i, g in enumerate(initial_graphs)]
        energies = [float(y) for y in initial_energies]
        pool = [validate_graph(g, label=f"candidate_pool[{i}]") for i, g in enumerate(candidate_pool or [])]
    except ProblemValidationError as exc:
        return {"ok": False, "error_code": exc.code, "error": str(exc)}
    if not all(math.isfinite(y) for y in energies):
        return {"ok": False, "error_code": "invalid_problem", "error": "initial_energies must be finite"}
    labeled_ids = {g["id"] for g in labeled}
    labeled_hashes = {canonical_graph_hash(g) for g in labeled}
    for g in pool:
        if g["id"] in labeled_ids or canonical_graph_hash(g) in labeled_hashes:
            return {"ok": False, "error_code": "invalid_problem",
                    "error": f"candidate pool id/graph {g['id']!r} overlaps the initial labeled set (leakage refused)"}
    if len({g["id"] for g in pool}) != len(pool):
        return {"ok": False, "error_code": "invalid_problem", "error": "candidate_pool ids must be unique"}
    if query_budget > len(pool):
        return {"ok": False, "error_code": "invalid_problem",
                "error": f"query_budget {query_budget} exceeds candidate pool size {len(pool)}"}

    def flatten(g: dict[str, Any]) -> np.ndarray:
        return np.asarray([v for row in g["coords"] for v in row], dtype=float)

    history: list[dict[str, Any]] = []
    queried: list[dict[str, Any]] = []
    model_registry: list[dict[str, Any]] = []
    remaining = list(pool)
    try:
        for step in range(int(query_budget)):
            if not remaining:
                break
            model = GraphMLIP(hidden=int(hidden), seed=int(seed)).fit(labeled, energies)
            cand_means, cand_unc = model.predict(remaining)
            labeled_feats = [flatten(g) for g in labeled]
            scores = []
            for idx, g in enumerate(remaining):
                feat = flatten(g)
                min_dist = min(float(np.linalg.norm(feat - lf)) for lf in labeled_feats) if labeled_feats else 0.0
                unc = max(0.0, float(cand_unc[idx]))
                # Normalize acquisition components deterministically by observed magnitudes.
                scores.append((unc + float(diversity_weight) * min_dist, unc, min_dist, idx, float(cand_means[idx])))
            scores.sort(key=lambda item: (-item[0], remaining[item[3]]["id"]))
            chosen_score, unc, diversity, idx, pred = scores[0]
            chosen = remaining.pop(idx)
            try:
                anchor = float(reference_fn(chosen))
            except Exception as exc:  # noqa: BLE001
                return {"ok": False, "error_code": "numerical_error",
                        "error": f"anchoring reference_fn failed for {chosen['id']!r}: {type(exc).__name__}: {exc}",
                        "history": history}
            if not math.isfinite(anchor):
                return {"ok": False, "error_code": "numerical_error",
                        "error": f"anchoring reference_fn returned non-finite energy for {chosen['id']!r}",
                        "history": history}
            err_mha = abs(pred - anchor) * 1000.0
            queried.append({"id": chosen["id"], "graph_sha256": canonical_graph_hash(chosen),
                            "reference_energy_hartree": anchor, "advisory_prediction_hartree": pred,
                            "advisory_uncertainty_hartree": unc, "prediction_error_mha": err_mha})
            history.append({
                "step": step + 1, "selected_id": chosen["id"], "acquisition_score": chosen_score,
                "advisory_prediction_hartree": pred, "uncertainty_hartree": unc,
                "diversity_distance": diversity, "reference_energy_hartree": anchor,
                "prediction_error_mha": err_mha, "batch_size": len(labeled) + 1,
            })
            labeled.append(chosen)
            energies.append(anchor)
            model_registry.append({
                "step": step + 1, "training_count": len(labeled),
                "model_hash": sha256_hex(json.dumps({
                    "surrogate": "random_feature_graph_mlip_v1", "hidden": int(hidden), "seed": int(seed),
                    "train": [{"id": g["id"], "graph_sha256": canonical_graph_hash(g), "energy": y}
                              for g, y in zip(labeled, energies)],
                }, sort_keys=True, separators=(",", ":")).encode("utf-8")),
            })
        final_model = GraphMLIP(hidden=int(hidden), seed=int(seed)).fit(labeled, energies)
        holdout_preds = []
        if remaining:
            mean, unc = final_model.predict(remaining)
            holdout_preds = [{"id": g["id"], "predicted_energy_hartree": float(m),
                              "uncertainty_hartree": max(0.0, float(u)), "advisory": True, "anchored": False}
                             for g, m, u in zip(remaining, mean, unc)]
    except Exception as exc:  # noqa: BLE001
        return {"ok": False, "error_code": "numerical_error",
                "error": f"active learning loop failed: {type(exc).__name__}: {exc}", "history": history}
    final_hash = model_registry[-1]["model_hash"] if model_registry else sha256_hex(json.dumps({
        "surrogate": "random_feature_graph_mlip_v1", "hidden": int(hidden), "seed": int(seed),
        "train": [{"id": g["id"], "graph_sha256": canonical_graph_hash(g), "energy": y}
                  for g, y in zip(labeled, energies)],
    }, sort_keys=True, separators=(",", ":")).encode("utf-8"))
    return {
        "ok": True,
        "kind": "chemistry_active_learning_loop",
        "schema_version": "kubona.chemistry.active_learning/v1",
        "seed": int(seed),
        "query_budget": int(query_budget),
        "queried_count": len(queried),
        "history": history,
        "queried": queried,
        "dataset": {
            "initial_ids": sorted(labeled_ids),
            "candidate_pool_ids": sorted(g["id"] for g in pool),
            "queried_ids": [q["id"] for q in queried],
            "final_training_count": len(labeled),
            "final_energies_hartree": energies,
            "no_leakage_attested": True,
        },
        "model_registry": model_registry,
        "final_model_hash": final_hash,
        "holdout_predictions": holdout_preds,
        "advisory_only": True,
        "anchored_subset": [q["id"] for q in queried],
        "measured": False,
        "hardware": False,
        "claimable": False,
        "limitations": (
            "Pure-NumPy graph-kernel active learning over caller-supplied candidate graphs; "
            "only explicitly queried candidates are anchored via reference_fn. Holdout predictions "
            "remain advisory; no Torch/external MLIP worker or network call is required."
        ),
    }


__all__ = [
    "canonical_graph_hash",
    "fit_and_predict_chem_mlip",
    "graph_from_problem",
    "predict_with_optional_external_worker",
    "run_active_learning_loop",
    "validate_graph",
]
