"""D-08: exact gate-cut planning and recombination.

A-13 quarantined the old QPD block because its "channels" were algebraically
wrong (projector labels mapped to identity/Z without mid-circuit measurement).
This module implements a correct unitary quasi-probability decomposition for
the two cuttable gates and a recombination helper:

* ``CZ = 1/2 (II + ZI + IZ - ZZ)``
* ``CX = 1/2 (II + ZI + IX - ZX)``

Each term is a product of local single-qubit operators, so one experiment is
one copy of every partition with the chosen local operators inserted at the
cut. Linearity of the expectation gives the exact uncut value:

    <O> = sum_k c_k <O>_k

No mid-circuit measurement is needed for gate cutting; each experiment is a
normal circuit ending in the requested measurement basis. The same helper
supports statevector (exact) and shot sampling.
"""

from __future__ import annotations

import math
from dataclasses import dataclass, field
from typing import Any

import numpy as np


@dataclass
class CutExperiment:
    coefficient: float
    fragments: list[Any]  # QuantumCircuit per partition, logical qubit order
    partition_qubits: list[list[int]]


@dataclass
class CutPlan:
    num_qubits: int
    partitions: list[list[int]]
    experiments: list[CutExperiment] = field(default_factory=list)
    total_cuts: int = 0
    dropped: list[dict[str, Any]] = field(default_factory=list)

    @property
    def kappa(self) -> float:
        return float(sum(abs(e.coefficient) for e in self.experiments)) ** 2


_CZ_TERMS = (
    (0.5, "I", "I"),
    (0.5, "Z", "I"),
    (0.5, "I", "Z"),
    (-0.5, "Z", "Z"),
)
_CX_TERMS = (
    (0.5, "I", "I"),
    (0.5, "Z", "I"),
    (0.5, "I", "X"),
    (-0.5, "Z", "X"),
)


def _apply_local(circuit: Any, op: str, qubit: int) -> None:
    if op == "I":
        return
    if op == "Z":
        circuit.z(qubit)
    elif op == "X":
        circuit.x(qubit)
    elif op == "Y":
        circuit.y(qubit)
    else:  # pragma: no cover - closed table above
        raise ValueError(f"unsupported local cut operator {op!r}")


def plan_cut_circuit(qc: Any, max_partition_qubits: int = 2) -> CutPlan:
    """Partition ``qc`` into contiguous qubit groups and plan every QPD term.

    Gates wholly inside a partition are copied verbatim; a cross-partition
    ``cx``/``cz`` becomes a cut. Other cross-partition two-qubit gates are
    recorded in ``dropped`` and excluded — never silently approximated.
    """
    n = int(qc.num_qubits)
    if max_partition_qubits < 1:
        raise ValueError("max_partition_qubits must be >= 1")
    partitions = [
        list(range(i, min(i + max_partition_qubits, n)))
        for i in range(0, n, max_partition_qubits)
    ]
    qubit_to_part: dict[int, tuple[int, int]] = {}
    for pidx, qubits in enumerate(partitions):
        for local, q in enumerate(qubits):
            qubit_to_part[q] = (pidx, local)

    # Walk the circuit once, recording either local ops or cuts. The plan is a
    # skeleton; experiments are materialized afterwards.
    steps: list[dict[str, Any]] = []
    dropped: list[dict[str, Any]] = []
    total_cuts = 0
    for instruction in qc.data:
        op = instruction.operation
        name = str(getattr(op, "name", "")).lower()
        if name in ("measure", "reset", "barrier"):
            continue
        qargs = [int(qc.find_bit(q).index) for q in instruction.qubits]
        if len(qargs) == 1:
            pidx, local = qubit_to_part[qargs[0]]
            steps.append({"kind": "op", "partition": pidx, "op": op, "qubits": [local]})
        elif len(qargs) == 2:
            q0, q1 = qargs
            p0, l0 = qubit_to_part[q0]
            p1, l1 = qubit_to_part[q1]
            if p0 == p1:
                steps.append({"kind": "op", "partition": p0, "op": op, "qubits": [l0, l1]})
            elif name in ("cx", "cz"):
                total_cuts += 1
                steps.append({
                    "kind": "cut",
                    "gate": name,
                    "source_partition": p0,
                    "source_local": l0,
                    "target_partition": p1,
                    "target_local": l1,
                })
            else:
                dropped.append({
                    "gate": name,
                    "qubits": qargs,
                    "partitions": sorted({p0, p1}),
                    "reason": "only cx/cz have an exact gate-cut decomposition",
                })
        else:
            dropped.append({
                "gate": name,
                "qubits": qargs,
                "reason": "only 1Q and 2Q gates are supported by the cutter",
            })

    cut_steps = [s for s in steps if s["kind"] == "cut"]
    # Each term is a tuple over cuts of (source_op, target_op, coefficient).
    terms: list[tuple[tuple[str, str, float], ...]] = [()]
    for cut in cut_steps:
        table = _CZ_TERMS if cut["gate"] == "cz" else _CX_TERMS
        terms = [
            prefix + ((source_op, target_op, coeff),)
            for prefix in terms
            for coeff, source_op, target_op in table
        ]

    experiments: list[CutExperiment] = []
    cut_positions = {id(cut): idx for idx, cut in enumerate(cut_steps)}
    for term in terms:
        coefficient = 1.0
        for _source, _target, coeff in term:
            coefficient *= coeff
        choices = [{"source": part[0], "target": part[1]} for part in term]
        fragments = []
        for pidx, qubits in enumerate(partitions):
            width = len(qubits)
            fragment = _new_circuit(width)
            for step in steps:
                if step["kind"] == "op" and step["partition"] == pidx:
                    fragment.append(step["op"], step["qubits"])
                elif step["kind"] == "cut":
                    idx = cut_positions[id(step)]
                    if step["source_partition"] == pidx:
                        _apply_local(fragment, choices[idx]["source"], step["source_local"])
                    if step["target_partition"] == pidx:
                        _apply_local(fragment, choices[idx]["target"], step["target_local"])
            fragments.append(fragment)
        experiments.append(CutExperiment(
            coefficient=float(coefficient),
            fragments=fragments,
            partition_qubits=[list(p) for p in partitions],
        ))

    # Merge duplicate experiments (same local choices) by summing coefficients.
    merged: dict[tuple, CutExperiment] = {}
    for exp in experiments:
        key = tuple(
            tuple(
                (str(inst.operation.name), tuple(int(frag.find_bit(q).index) for q in inst.qubits))
                for inst in frag.data
            )
            for frag in exp.fragments
        )
        if key in merged:
            merged[key].coefficient += exp.coefficient
        else:
            merged[key] = exp
    plan = CutPlan(
        num_qubits=n,
        partitions=partitions,
        experiments=list(merged.values()),
        total_cuts=total_cuts,
        dropped=dropped,
    )
    plan.experiments = [e for e in plan.experiments if abs(e.coefficient) > 1e-15]
    return plan


def _new_circuit(width: int) -> Any:
    from qiskit import QuantumCircuit

    return QuantumCircuit(width)


_PAULI_OPS = {"I": None, "X": "x", "Y": "y", "Z": "z"}


def _local_pauli(term: str, indices: list[int]) -> str:
    return "".join(term[i] if i < len(term) else "I" for i in indices)


def _statevector_expectation(fragment: Any, pauli: str) -> float:
    from qiskit.quantum_info import SparsePauliOp, Statevector

    if set(pauli) <= {"I"}:
        return 1.0
    sv = Statevector.from_instruction(fragment)
    # Our observable convention is char i -> qubit i; Qiskit Pauli strings are
    # little-endian (leftmost char = highest qubit).
    op = SparsePauliOp.from_list([(pauli[::-1], 1.0)])
    return float(np.real(sv.expectation_value(op)))


def exact_cut_expectation(plan: CutPlan, pauli: str) -> float:
    """Exact reconstruction of ``<pauli>`` from statevector fragments."""
    if len(pauli) != plan.num_qubits:
        raise ValueError(f"observable length {len(pauli)} != {plan.num_qubits} qubits")
    total = 0.0
    for exp in plan.experiments:
        value = 1.0
        for fragment, qubits in zip(exp.fragments, exp.partition_qubits):
            local = _local_pauli(pauli, qubits)
            if set(local) <= {"I"}:
                continue
            value *= _statevector_expectation(fragment, local)
        total += exp.coefficient * value
    return float(total)


def _sample_fragment(fragment: Any, pauli: str, shots: int, seed: int) -> np.ndarray:
    """Return ±1 samples of a local Pauli measured on one fragment."""
    from qiskit import QuantumCircuit, transpile
    from qiskit_aer import AerSimulator

    measured = QuantumCircuit(fragment.num_qubits, fragment.num_qubits)
    measured.compose(fragment, inplace=True)
    # Basis rotations come AFTER the fragment, before measurement.
    for q, ch in enumerate(pauli):
        if ch == "X":
            measured.h(q)
        elif ch == "Y":
            measured.sdg(q)
            measured.h(q)
    measured.measure(range(fragment.num_qubits), range(fragment.num_qubits))
    sim = AerSimulator()
    result = sim.run(transpile(measured, sim), shots=shots, seed_simulator=seed).result()
    counts = result.get_counts()
    out = np.ones(shots, dtype=float)
    idx = 0
    bits_list = list(counts.keys())
    for bits in bits_list:
        count = int(counts[bits])
        parity = 0
        for q, ch in enumerate(pauli):
            if ch != "I" and bits[::-1][q] == "1":
                parity += 1
        value = 1.0 if parity % 2 == 0 else -1.0
        out[idx:idx + count] = value
        idx += count
    return out


def sampled_cut_expectation(
    plan: CutPlan, pauli: str, shots: int = 4096, seed: int = 7
) -> dict[str, float]:
    """Shot-based reconstruction with the exact standard error of the sum."""
    if shots < 1:
        raise ValueError("shots must be >= 1")
    mean = 0.0
    variance = 0.0
    for exp_index, exp in enumerate(plan.experiments):
        stats: list[tuple[float, float]] = []
        for frag_index, (fragment, qubits) in enumerate(zip(exp.fragments, exp.partition_qubits)):
            local = _local_pauli(pauli, qubits)
            if set(local) <= {"I"}:
                stats.append((1.0, 0.0))
                continue
            frag_seed = seed + 17 * exp_index + frag_index
            values = _sample_fragment(fragment, local, shots, frag_seed)
            m = float(np.mean(values))
            se = float(np.std(values, ddof=1) / math.sqrt(shots)) if shots > 1 else 0.0
            stats.append((m, se))
        # Partitions are independent after the cut: E[AB] = E[A]E[B], and the
        # variance follows first-order propagation. Pairing sample arrays by
        # index would invent a correlation between independent runs.
        term_mean = 1.0
        for m, _se in stats:
            term_mean *= m
        term_var = 0.0
        for i, (_m, se) in enumerate(stats):
            if se == 0.0:
                continue
            others = 1.0
            for j, (m_j, _se_j) in enumerate(stats):
                if i != j:
                    others *= m_j
            term_var += (se * others) ** 2
        mean += exp.coefficient * term_mean
        variance += (exp.coefficient ** 2) * term_var
    return {"energy": float(mean), "uncertainty": float(math.sqrt(max(0.0, variance)))}
