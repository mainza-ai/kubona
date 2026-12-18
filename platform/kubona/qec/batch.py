"""Phase Q2/6 multi-worker sinter batch driver with native qLDPC BP-OSD/BP-LSD
plugins, pluggable BatchExecutor interface, and checkpointed CSV resume.
"""

from __future__ import annotations

import os
from pathlib import Path
from typing import Any, Protocol, Sequence

import numpy as np
import sinter

from kubona.qec.circuits import (
    CircuitNoiseModel,
    build_css_memory_circuit,
    build_surface_code_memory_circuit,
    si1000_noise,
)
from kubona.qec.decoders import default_custom_sinter_decoders
from kubona.qec.sim import wilson_ci, wilson_ci_95


def build_surface_sinter_tasks(
    distances: Sequence[int],
    physical_error_rates: Sequence[float],
    *,
    rounds: int | None = None,
) -> list[sinter.Task]:
    """Build sinter.Task objects for rotated surface-code threshold sweeps."""
    tasks: list[sinter.Task] = []
    for d in distances:
        for p in physical_error_rates:
            nm = si1000_noise(float(p))
            r = rounds if rounds is not None else int(d)
            circ, _ = build_surface_code_memory_circuit(int(d), rounds=r, noise=nm)
            tasks.append(
                sinter.Task(
                    circuit=circ,
                    json_metadata={
                        "code_name": f"surface_d{d}",
                        "distance": int(d),
                        "rounds": r,
                        "p": float(p),
                        "noise": nm.name,
                        "total_qubits": int(circ.num_qubits),
                    },
                )
            )
    return tasks


def build_css_sinter_tasks(
    codes: Sequence[tuple[str, np.ndarray, np.ndarray]],
    physical_error_rates: Sequence[float],
    *,
    rounds: int = 3,
    noise_factory: Any = si1000_noise,
    basis: str = "z",
) -> list[sinter.Task]:
    """Build sinter.Task objects for arbitrary CSS / BB / weight-5 PBB / HGP qLDPC codes."""
    tasks: list[sinter.Task] = []
    for name, hx, hz in codes:
        for p in physical_error_rates:
            nm: CircuitNoiseModel = noise_factory(float(p))
            circ, meta = build_css_memory_circuit(hx, hz, rounds=rounds, noise=nm, basis=basis)
            tasks.append(
                sinter.Task(
                    circuit=circ,
                    json_metadata={
                        "code_name": name,
                        "k": int(meta["k"]),
                        "total_qubits": int(meta["total_qubits"]),
                        "rounds": int(rounds),
                        "basis": basis,
                        "p": float(p),
                        "noise": nm.name,
                    },
                )
            )
    return tasks


class BatchExecutor(Protocol):
    """Pluggable batch compute backend (LocalSinterBackend now; Slurm/Ray/Cloud in Q5)."""

    def run(
        self,
        tasks: Sequence[sinter.Task],
        *,
        decoders: Sequence[str],
        max_shots: int,
        max_errors: int,
        save_resume_filepath: str | Path | None = None,
    ) -> list[dict[str, Any]]: ...


class LocalSinterBackend:
    """Multi-core local sinter execution supporting PyMatching, BP-OSD, and BP-LSD."""

    def __init__(
        self,
        *,
        num_workers: int | None = None,
        max_iter: int = 32,
        osd_order: int = 4,
        lsd_order: int = 4,
    ):
        env_workers = os.environ.get("KUBONA_QEC_WORKERS", "").strip()
        if num_workers is not None:
            self.num_workers = max(1, int(num_workers))
        elif env_workers.isdigit() and int(env_workers) > 0:
            self.num_workers = int(env_workers)
        else:
            self.num_workers = max(1, min(12, os.cpu_count() or 1))
        self.max_iter = int(max_iter)
        self.osd_order = int(osd_order)
        self.lsd_order = int(lsd_order)

    def run(
        self,
        tasks: Sequence[sinter.Task],
        *,
        decoders: Sequence[str] = ("pymatching",),
        max_shots: int = 2000,
        max_errors: int = 50,
        save_resume_filepath: str | Path | None = None,
    ) -> list[dict[str, Any]]:
        resume_path = str(save_resume_filepath) if save_resume_filepath is not None else None
        custom = default_custom_sinter_decoders(
            max_iter=self.max_iter, osd_order=self.osd_order, lsd_order=self.lsd_order
        )
        stats = sinter.collect(
            num_workers=self.num_workers,
            tasks=list(tasks),
            decoders=list(decoders),
            custom_decoders=custom,
            max_shots=int(max_shots),
            max_errors=int(max_errors),
            save_resume_filepath=resume_path,
        )
        out: list[dict[str, Any]] = []
        for st in stats:
            shots = int(st.shots)
            errs = int(st.errors)
            ler = errs / shots if shots > 0 else 0.0
            ci_lo, ci_hi = wilson_ci_95(errs, shots)
            ci99_lo, ci99_hi = wilson_ci(errs, shots, confidence=0.99)
            out.append({
                "decoder": st.decoder,
                "metadata": dict(st.json_metadata) if isinstance(st.json_metadata, dict) else {},
                "shots": shots,
                "errors": errs,
                "discards": int(st.discards),
                "seconds": round(float(st.seconds), 4),
                "ler": round(ler, 6),
                "ci_low": round(ci_lo, 6),
                "ci_high": round(ci_hi, 6),
                "ci_level": 0.95,
                "ci99_low": round(ci99_lo, 6),
                "ci99_high": round(ci99_hi, 6),
            })
        return out


def run_sinter_batch(
    tasks: Sequence[sinter.Task],
    *,
    num_workers: int | None = None,
    max_shots: int = 2000,
    max_errors: int = 50,
    decoders: Sequence[str] = ("pymatching",),
    save_resume_filepath: str | Path | None = None,
) -> list[dict[str, Any]]:
    """Run parallel sinter collection with early stopping, qLDPC custom decoders, and CSV resume."""
    backend = LocalSinterBackend(num_workers=num_workers)
    return backend.run(
        tasks,
        decoders=decoders,
        max_shots=max_shots,
        max_errors=max_errors,
        save_resume_filepath=save_resume_filepath,
    )
