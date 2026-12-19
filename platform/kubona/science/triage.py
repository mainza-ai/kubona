"""ADVISORY heuristic quantum-classical triage (v1; not proof, cost, or dispatch).

This module is a coarse ADVISORY helper inspired by openai/math Family 278
(Kohn-Sham representability failure) and Family 275 (continuum Coulomb
complexity). It is NOT a mathematical proof, NOT a cost/resource estimate, and
NOT wired into any dispatch or budget gate. In particular:

- HOMO-LUMO gap / radical-index thresholds are heuristic v1 rules and can be
  wrong for multireference systems.
- ``requires_qpu`` is a heuristic hint only; actual quantum-vs-classical
  decisions must use the classical challenger ladder and resource/cost gates.
- No credits or QMA-hardness certification is emitted here.

Use ``kubona.chemistry.challenger`` / resource estimation for actual planning.
"""

from __future__ import annotations
from kubona.crypto import hash_sha256_hex


from dataclasses import dataclass
from enum import Enum
from typing import Any, Dict, List


class TriageTarget(str, Enum):
    CLASSICAL_DFT_HPC = "CLASSICAL_DFT_HPC"
    CLASSICAL_DMRG_TENSOR = "CLASSICAL_DMRG_TENSOR"
    FEDERATED_QUANTUM_QPU = "FEDERATED_QUANTUM_QPU"




@dataclass(frozen=True)
class MolecularSystem:
    molecule_id: str
    formula: str
    num_electrons: int
    nuclear_charges: List[int]
    is_multi_reference: bool
    coulomb_continuum: bool
    estimated_active_space_orbitals: int
    homo_lumo_gap: float = 0.15  # Hartree (Rule 1: Delta E_HOMO-LUMO >= 0.1 Ha is single-ref)
    radical_index: float = 0.01  # Diradical / polyradical character (< 0.05 is single-ref)


class QuantumTriageEngine:
    """ADVISORY heuristic triage v1; never a formal proof, cost, or dispatch gate."""

    MODEL_ID = "triage_heuristic_v1_advisory"

    @staticmethod
    def triage(system: MolecularSystem) -> Dict[str, Any]:
        """Return a heuristic routing hint, clearly labelled advisory-only."""
        # Heuristic Rule 1 vs multi-reference check (not a theorem).
        is_multi_ref = (
            system.is_multi_reference
            or (system.homo_lumo_gap < 0.1)
            or (system.radical_index >= 0.05)
        )

        common_adv = {
            "advisory_only": True,
            "dispatch_authorized": False,
            "model": QuantumTriageEngine.MODEL_ID,
            "evidence_class": "heuristic_advisor_v1",
            "disclaimer": (
                "Heuristic advisor only; not a proof, not a resource/cost estimate, "
                "and not used for dispatch. Use the classical challenger ladder and "
                "resource/cost gate before choosing a method."
            ),
        }

        if is_multi_ref and system.coulomb_continuum:
            if system.estimated_active_space_orbitals > 50:
                target = TriageTarget.FEDERATED_QUANTUM_QPU.value
                algo = "Quantum_Subspace_Diagonalization_candidate"
                family_id = 278
                res = {
                    "target": target,
                    "justification": (
                        "Heuristic hint: large estimated active space "
                        f"({system.estimated_active_space_orbitals} orbitals > 50); "
                        "consider subsystem/embedding methods and classical challengers first."
                    ),
                    "family_id": family_id,
                    "algorithm_recommendation": algo,
                    "requires_qpu": True,
                    "heuristic_classification": "large_multireference_active_space_hint",
                }
            else:
                target = TriageTarget.CLASSICAL_DMRG_TENSOR.value
                algo = "Classical_Tensor_Network_candidate"
                family_id = 265
                res = {
                    "target": target,
                    "justification": (
                        "Heuristic hint: multireference signal with estimated active space "
                        f"({system.estimated_active_space_orbitals} orbitals <= 50); "
                        "test classical tensor-network/selected-CI challengers."
                    ),
                    "family_id": family_id,
                    "algorithm_recommendation": algo,
                    "requires_qpu": False,
                    "heuristic_classification": "moderate_multireference_hint",
                }
        else:
            target = TriageTarget.CLASSICAL_DFT_HPC.value
            algo = "PySCF_DFT_candidate"
            family_id = 265
            res = {
                "target": target,
                "justification": (
                    "Heuristic hint: no multireference trigger from declared flags/gap/radical "
                    "index; test a classical mean-field/challenger calculation first."
                ),
                "family_id": family_id,
                "algorithm_recommendation": algo,
                "requires_qpu": False,
                "heuristic_classification": "single_reference_hint",
            }

        # Deterministic advisory digest (not a proof or spend receipt).
        receipt_raw = f"{system.molecule_id}:{target}:{family_id}:{algo}"
        res.update(common_adv)
        res["receipt_hash"] = hash_sha256_hex(receipt_raw.encode("utf-8"))
        return res

