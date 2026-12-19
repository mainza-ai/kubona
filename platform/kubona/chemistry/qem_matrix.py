"""Offline no-spend QEM matrix runner + evidence archive (C3.1/C3.9).

Executes real, reproducible noisy simulations on bounded circuits for
``NONE`` (raw) and ``ZNE`` via ``kubona.mitigation.run_zne`` using the
trace-preserving density-matrix depolarizing backend, and real readout-bitflip
``M3`` calibration/mitigation via Qiskit Aer + ``readout_m3``. For the wider
method matrix (CDR/VNCDR/VD/EV/PEA/PEC/QSE/SQD) it records pre-dispatch
``assess_statistical_power`` estimates explicitly labeled ``estimate_only``
and marked not-executed in this offline slice; no synthetic measurements are
manufactured. Every run (including failures/negative results) can be archived
content-addressed with seed/device/units/cost/claim verdict in the artifact
store and a local budget/spend register.
"""

from __future__ import annotations

import json
import math
import os
import time
from pathlib import Path
from typing import Any

from .artifacts import ArtifactStore
from .problem import canonical_json_bytes, sha256_hex


DEFAULT_MATRIX_CONFIG = Path(__file__).resolve().parents[3] / "benchmarks" / "qem" / "matrix_v1.json"


def _load_config(config: dict[str, Any] | None = None, path: str | Path | None = None) -> dict[str, Any]:
    if config is None:
        p = Path(path) if path is not None else DEFAULT_MATRIX_CONFIG
        if not p.exists():
            raise ValueError(f"QEM matrix config not found: {p}")
        try:
            config = json.loads(p.read_text(encoding="utf-8"))
        except Exception as exc:  # noqa: BLE001
            raise ValueError(f"QEM matrix config invalid JSON: {exc}") from exc
    if not isinstance(config, dict) or config.get("schema") != "kubona.chemistry.qem_matrix_config/v1":
        raise ValueError("QEM matrix config schema must be kubona.chemistry.qem_matrix_config/v1")
    circuits = config.get("circuits")
    if not isinstance(circuits, list) or not circuits:
        raise ValueError("QEM matrix requires non-empty circuits")
    noise_rates = config.get("noise_rates")
    if not isinstance(noise_rates, list) or not noise_rates:
        raise ValueError("QEM matrix requires non-empty noise_rates")
    for n in noise_rates:
        if not isinstance(n, (int, float)) or not math.isfinite(float(n)) or float(n) < 0 or float(n) > 1:
            raise ValueError(f"QEM noise_rate {n!r} must be in [0,1]")
    shots = config.get("shots")
    if isinstance(shots, bool) or not isinstance(shots, int) or shots < 128 or shots > 1_000_000:
        raise ValueError("QEM matrix shots must be an integer in [128,1000000]")
    return config


def _parse_circuit(qasm: str) -> Any:
    from kubona.circuits import parse_qasm2

    return parse_qasm2(str(qasm))


def _run_m3_readout(
    qasm: str, *, observable: str, qubit: int, true_value: float,
    noise_rate: float, shots: int, seed: int,
) -> dict[str, Any]:
    """Execute real symmetric readout-bitflip simulation + M3 mitigation."""
    from qiskit import qasm2
    from qiskit_aer import AerSimulator
    from qiskit_aer.noise import NoiseModel, ReadoutError
    from .artifacts import ArtifactError
    from kubona.mitigation.readout_m3 import (
        build_m3_cal_circuits, calibrate_m3, mitigate_counts_m3,
    )
    if observable != "z":
        raise ValueError(f"M3 matrix helper supports observable 'z' only, got {observable!r}")
    if "include" not in qasm.lower():
        head, _, tail = qasm.partition("\n")
        if head.strip().startswith("OPENQASM"):
            qasm = head + '\ninclude "qelib1.inc";' + tail
    qc = qasm2.loads(qasm)
    n_qubits = int(qc.num_qubits)
    if n_qubits < 1 or n_qubits > 8:
        raise ValueError(f"M3 matrix supports 1..8 qubits, got {n_qubits}")
    if qubit < 0 or qubit >= n_qubits:
        raise ValueError(f"qubit {qubit} outside circuit width {n_qubits}")
    if not (0.0 <= float(noise_rate) < 0.35):
        raise ValueError("M3 readout bit-flip probability must be in [0, 0.35)")
    p_err = float(noise_rate)
    noisemodel = NoiseModel()
    noisemodel.add_all_qubit_readout_error(ReadoutError([[1.0 - p_err, p_err], [p_err, 1.0 - p_err]]))
    sim = AerSimulator(noise_model=noisemodel, seed_simulator=int(seed))
    raw_obj = sim.run(qc, shots=int(shots), seed_simulator=int(seed)).result().get_counts()
    raw_counts = {str(k).replace(" ", ""): int(v) for k, v in raw_obj.items() if int(v) > 0}
    cal_pairs: list[tuple[str, dict[str, int]]] = []
    for idx, (label, cal_qc) in enumerate(build_m3_cal_circuits(n_qubits, mode="balanced")):
        cal_raw = sim.run(cal_qc, shots=int(shots), seed_simulator=int(seed) + 17 + idx).result().get_counts()
        cal_pairs.append((label, {str(k).replace(" ", ""): int(v) for k, v in cal_raw.items() if int(v) > 0}))
    m3_cal = calibrate_m3(cal_pairs, n_qubits)
    if not m3_cal.get("ok"):
        raise ValueError(f"M3 calibration refused: {m3_cal.get('error')}")
    mitigated = mitigate_counts_m3(raw_counts, m3_cal, project_to_simplex=False)
    bitstrings = [str(x) for x in mitigated["bitstrings"]]
    probs_raw = [float(x) for x in mitigated["p_raw"]]
    probs_mit = [float(x) for x in mitigated["p_mitigated"]]
    # Qiskit prints c[n-1]..c[0] left-to-right; qubit q is bit index -(q+1).
    pos = -(int(qubit) + 1)
    def z_sign(bs: str) -> float:
        padded = bs.zfill(n_qubits)
        return 1.0 if padded[pos] == "0" else -1.0
    diag = [z_sign(bs) for bs in bitstrings]
    raw_value = float(sum(v * w for v, w in zip(diag, probs_raw)))
    mit_value = float(sum(v * w for v, w in zip(diag, probs_mit)))
    return {
        "raw_value": raw_value,
        "mitigated_value": mit_value,
        "mitigated_abs_error": abs(mit_value - true_value),
        "raw_abs_error": abs(raw_value - true_value),
        "calibration": {
            "method": "M3 balanced readout calibration",
            "n_qubits": n_qubits,
            "shots_per_state": int(shots),
            "readout_error_rate": p_err,
            "fidelities": m3_cal.get("fidelities"),
        },
        "mitigation_ok": True,
    }


def run_qem_matrix(
    *,
    config: dict[str, Any] | None = None,
    config_path: str | Path | None = None,
    seed_override: int | None = None,
    shots_override: int | None = None,
    store: ArtifactStore | None = None,
    archive: bool = True,
) -> dict[str, Any]:
    """Run the fixed offline QEM matrix and optionally archive the report."""
    from kubona.mitigation.power_gate import assess_statistical_power
    from kubona.mitigation.zne import run_zne

    t0 = time.perf_counter()
    cfg = _load_config(config, config_path)
    shots = int(shots_override if shots_override is not None else cfg.get("shots", 4096))
    if shots < 128 or shots > 1_000_000:
        raise ValueError("shots_override must be in [128,1000000]")
    scales = tuple(int(s) for s in cfg.get("scales", [1, 3, 5]))
    seeds = [int(s) for s in cfg.get("seeds", [7])]
    if seed_override is not None:
        seeds = [int(seed_override)]
    executed_methods = [str(m).upper() for m in cfg.get("executed_methods", ["NONE", "ZNE", "M3"])]
    estimated_methods = [str(m).upper() for m in cfg.get("estimated_methods", [])]
    runs: list[dict[str, Any]] = []
    failure_modes: list[dict[str, Any]] = []

    for circuit_cfg in cfg["circuits"]:
        cid = str(circuit_cfg.get("id") or "")
        qasm = str(circuit_cfg.get("qasm") or "")
        true_value = float(circuit_cfg.get("true_value"))
        qubit = int(circuit_cfg.get("qubit", 0))
        if not cid or not qasm:
            raise ValueError("each QEM circuit requires id and qasm")
        try:
            circuit = _parse_circuit(qasm)
            n_qubits = int(circuit.num_qubits)
        except Exception as exc:  # noqa: BLE001
            failure_modes.append({"circuit": cid, "stage": "parse", "error": f"{type(exc).__name__}: {exc}"})
            continue
        for noise_rate in [float(n) for n in cfg["noise_rates"]]:
            for seed in seeds:
                if "ZNE" in executed_methods or "NONE" in executed_methods:
                    try:
                        zne = run_zne(circuit, observable=str(circuit_cfg.get("observable") or "z"),
                                      qubit=qubit, shots=shots, noise_rate=noise_rate,
                                      scales=scales, seed=seed, extrapolator="richardson")
                        if "NONE" in executed_methods:
                            raw = float(zne.raw_value)
                            raw_err = abs(raw - true_value)
                            runs.append({
                                "circuit": cid, "regime": circuit_cfg.get("regime", ""),
                                "method": "NONE", "status": "executed_noisy_simulation",
                                "noise_rate": noise_rate, "seed": seed, "shots": shots,
                                "device": "noise-aware-density-matrix-simulator",
                                "true_value": true_value, "value": raw, "abs_error": raw_err,
                                "abs_error_mha": raw_err * 1000.0,
                                "units": "dimensionless_expectation",
                                "cost_usd": 0.0, "qpu_seconds": 0.0,
                                "claim_verdict": "not_claimable_offline_simulation",
                                "measured": False, "hardware": False,
                            })
                        if "ZNE" in executed_methods:
                            mit = float(zne.mitigated_value)
                            mit_err = abs(mit - true_value)
                            raw_err = abs(float(zne.raw_value) - true_value)
                            runs.append({
                                "circuit": cid, "regime": circuit_cfg.get("regime", ""),
                                "method": "ZNE", "status": "executed_noisy_simulation",
                                "noise_rate": noise_rate, "seed": seed, "shots": shots,
                                "device": "noise-aware-density-matrix-simulator",
                                "true_value": true_value, "value": mit, "abs_error": mit_err,
                                "abs_error_mha": mit_err * 1000.0,
                                "raw_value": float(zne.raw_value), "raw_abs_error": raw_err,
                                "interval_95": list(zne.interval_95),
                                "condition_number": float(zne.condition_number),
                                "extrapolator": zne.extrapolator, "clip": bool(zne.clip),
                                "units": "dimensionless_expectation",
                                "cost_usd": 0.0, "qpu_seconds": 0.0,
                                "claim_verdict": ("not_claimable_offline_simulation"
                                                  if not (mit_err < raw_err) else
                                                  "offline_simulation_improved_not_claimable"),
                                "measured": False, "hardware": False,
                            })
                    except Exception as exc:  # noqa: BLE001 — archive failure modes
                        failure_modes.append({
                            "circuit": cid, "method": "ZNE/NONE", "noise_rate": noise_rate,
                            "seed": seed, "error": f"{type(exc).__name__}: {exc}",
                        })
                if "M3" in executed_methods:
                    try:
                        m3 = _run_m3_readout(
                            qasm, observable=str(circuit_cfg.get("observable") or "z"),
                            qubit=qubit, true_value=true_value, noise_rate=noise_rate,
                            shots=shots, seed=seed,
                        )
                        runs.append({
                            "circuit": cid, "regime": circuit_cfg.get("regime", ""),
                            "method": "M3", "status": "executed_noisy_simulation",
                            "noise_rate": noise_rate, "seed": seed, "shots": shots,
                            "device": "aer-readout-bitflip-simulator",
                            "true_value": true_value, "value": m3["mitigated_value"],
                            "abs_error": m3["mitigated_abs_error"],
                            "abs_error_mha": m3["mitigated_abs_error"] * 1000.0,
                            "raw_value": m3["raw_value"],
                            "raw_abs_error": m3["raw_abs_error"],
                            "calibration": m3["calibration"],
                            "units": "dimensionless_expectation",
                            "cost_usd": 0.0, "qpu_seconds": 0.0,
                            "claim_verdict": ("not_claimable_offline_simulation"
                                              if not (m3["mitigated_abs_error"] < m3["raw_abs_error"]) else
                                              "offline_simulation_improved_not_claimable"),
                            "measured": False, "hardware": False,
                        })
                    except Exception as exc:  # noqa: BLE001
                        failure_modes.append({
                            "circuit": cid, "method": "M3", "noise_rate": noise_rate,
                            "seed": seed, "error": f"{type(exc).__name__}: {exc}",
                        })
                for method in estimated_methods:
                    try:
                        est = assess_statistical_power(
                            method=method, n_qubits=n_qubits, n_2q_gates=max(0, n_qubits - 1),
                            shots=shots, tolerance_mha=1.6, hamiltonian_l1_ha=1.0,
                        )
                        runs.append({
                            "circuit": cid, "regime": circuit_cfg.get("regime", ""),
                            "method": method, "status": "estimate_only_not_executed",
                            "estimate_only": True, "noise_rate": noise_rate,
                            "seed": seed, "shots": shots,
                            "device": "pre_dispatch_power_model",
                            "units": "millihartree_predicted",
                            "predicted_se_mha": est.get("predicted_se_mha"),
                            "predicted_bias_bound_mha": est.get("predicted_bias_bound_mha"),
                            "predicted_single_pass_prob": est.get("predicted_single_pass_prob"),
                            "predicted_consecutive_2x_pass_prob": est.get("predicted_consecutive_2x_pass_prob"),
                            "power_ok": est.get("power_ok"),
                            "estimated_qpu_seconds": est.get("estimated_qpu_seconds"),
                            "estimated_ru": est.get("estimated_ru"),
                            "estimated_total_shots": est.get("estimated_total_shots"),
                            "cost_usd": 0.0, "qpu_seconds": 0.0,
                            "claim_verdict": "estimate_only_not_claimable",
                            "measured": False, "hardware": False,
                            "failure_modes": ["offline_matrix_v1_does_not_execute_this_method"],
                        })
                    except Exception as exc:  # noqa: BLE001
                        failure_modes.append({
                            "circuit": cid, "method": method, "noise_rate": noise_rate,
                            "seed": seed, "error": f"{type(exc).__name__}: {exc}",
                        })
    # Aggregate per-method summary (mean executed error, counts, failures).
    summary: dict[str, dict[str, Any]] = {}
    for r in runs:
        m = r["method"]
        entry = summary.setdefault(m, {"count": 0, "executed_count": 0, "estimate_count": 0,
                                       "mean_abs_error": None, "claim_verdicts": {}})
        entry["count"] += 1
        if r["status"] == "executed_noisy_simulation":
            entry["executed_count"] += 1
            errs = [x["abs_error"] for x in runs if x["method"] == m and x["status"] == "executed_noisy_simulation"]
            entry["mean_abs_error"] = float(sum(errs) / len(errs))
        else:
            entry["estimate_count"] += 1
        v = r["claim_verdict"]
        entry["claim_verdicts"][v] = entry["claim_verdicts"].get(v, 0) + 1
    out: dict[str, Any] = {
        "success": True,
        "kind": "chemistry_qem_matrix",
        "matrix_schema": cfg.get("schema"),
        "matrix_hash": sha256_hex(canonical_json_bytes(cfg)),
        "executed_methods": executed_methods,
        "estimated_methods": estimated_methods,
        "shots": shots, "scales": list(scales), "seeds": seeds,
        "noise_rates": [float(n) for n in cfg["noise_rates"]],
        "run_count": len(runs),
        "failure_modes": failure_modes,
        "runs": runs,
        "summary": summary,
        "units": {"energy": "hartree", "error_reported": "millihartree for energy; dimensionless expectation converted by x1000 label as abs_error_mha",
                  "cost": "USD", "qpu_time": "seconds", "ru": "runtime_units_estimate"},
        "budget_spend": {"usd_spent": 0.0, "qpu_seconds_spent": 0.0, "note": "offline simulation only; no QPU/cloud spend"},
        "claim_verdict": "not_claimable_offline_benchmark",
        "measured": False, "hardware": False,
        "limitations": (
            "Offline no-spend matrix: NONE/ZNE are real noisy density-matrix simulations and M3 is a real "
            "Aer symmetric readout-bitflip simulation + calibration/mitigation on bounded single-qubit "
            "state-preparation circuits; wider methods are pre-dispatch estimates only and are labeled "
            "estimate_only_not_executed. No hardware/QPU result or chemical-accuracy claim."
        ),
        "execution_time_ms": (time.perf_counter() - t0) * 1000.0,
    }
    if archive:
        try:
            st = store or ArtifactStore()
            artifact = st.put_json(out, kind="qem_matrix_report")
            out["archive_artifact"] = artifact
            out["archive_sha256"] = artifact["sha256"]
        except Exception as exc:  # noqa: BLE001
            return {"success": False, "kind": "chemistry_qem_matrix",
                    "error": f"QEM archive failed: {type(exc).__name__}: {exc}",
                    "error_code": getattr(exc, "code", "artifact_error"),
                    "matrix": out}
    return out


def _budget_register_path() -> Path:
    env = os.environ.get("KUBONA_CHEMISTRY_QEM_BUDGET_FILE", "").strip()
    if env:
        return Path(env).expanduser()
    store = ArtifactStore()
    return store.root / "qem_budget_register.json"


def record_qem_budget(event: dict[str, Any]) -> dict[str, Any]:
    """Append one local budget/spend entry with validation and hash-chained register."""
    if not isinstance(event, dict):
        raise ValueError("QEM budget event must be a JSON object")
    try:
        amount = float(event.get("amount_usd", 0.0))
    except (TypeError, ValueError) as exc:
        raise ValueError("amount_usd must be numeric") from exc
    if not math.isfinite(amount) or amount < 0:
        raise ValueError("amount_usd must be finite and >= 0")
    kind = str(event.get("kind") or "").strip()
    if kind not in ("budget_requested", "spend_recorded", "refusal", "attempt_blocked"):
        raise ValueError("budget event kind must be budget_requested|spend_recorded|refusal|attempt_blocked")
    path = _budget_register_path()
    path.parent.mkdir(parents=True, exist_ok=True)
    entries: list[dict[str, Any]] = []
    if path.exists():
        try:
            raw = json.loads(path.read_text(encoding="utf-8"))
            entries = raw.get("entries", []) if isinstance(raw, dict) else []
        except Exception as exc:  # noqa: BLE001
            raise ValueError(f"existing QEM budget register is unreadable: {exc}") from exc
    prev_hash = entries[-1].get("entry_hash", "") if entries else ""
    payload = {
        "index": len(entries), "timestamp": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "kind": kind, "amount_usd": amount,
        "note": str(event.get("note") or "")[:500],
        "attempt_id": str(event.get("attempt_id") or "")[:128],
        "prev_hash": prev_hash,
    }
    entry_hash = sha256_hex(canonical_json_bytes(payload))
    entry = {**payload, "entry_hash": entry_hash}
    entries.append(entry)
    if len(entries) > 5000:
        raise ValueError("QEM budget register exceeds 5000 entries cap")
    doc = {"schema": "kubona.chemistry.qem_budget_register/v1",
           "entries": entries, "head_hash": entry_hash,
           "total_spend_recorded_usd": sum(e["amount_usd"] for e in entries if e["kind"] == "spend_recorded"),
           "note": "Local append-only budget/spend register; no QPU spend occurs in offline matrix runs."}
    tmp = path.with_name(path.name + f".tmp.{os.getpid()}")
    tmp.write_text(canonical_json_bytes(doc).decode("utf-8"), encoding="utf-8")
    os.replace(tmp, path)
    return {"ok": True, "entry": entry, "total_spend_recorded_usd": doc["total_spend_recorded_usd"],
            "entries_count": len(entries)}


__all__ = ["DEFAULT_MATRIX_CONFIG", "record_qem_budget", "run_qem_matrix"]
