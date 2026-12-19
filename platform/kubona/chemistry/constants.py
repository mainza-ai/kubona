"""Shared chemistry constants (single source of truth across bridge/Kubona).

Keep literals here when more than one module depends on them so allowlists and
bounds cannot drift apart.
"""

from __future__ import annotations

#: Bond-distance sweep window (Angstrom). Outside this, minimal-basis RHF is
#: unphysical (compressed-core / dissociated-limit artifacts) — refuse.
R_MIN_ANGSTROM_V1 = 0.3
R_MAX_ANGSTROM_V1 = 5.0

#: Plane-wave basis sentinel used by the periodic plane-wave lane/provenance.
PLANE_WAVE_BASIS = "plane-wave"

#: Molecular basis sets the atom-centered chemistry lanes run. Anything else
#: refuses rather than letting PySCF fail obscurely or silently degrading.
MOLECULAR_BASIS_ALLOWLIST_V1 = frozenset({
    "sto-3g", "3-21g", "6-31g", "6-31g*", "6-31+g*", "cc-pvdz", "cc-pvtz",
    "def2-svp",
})

#: Canonical-problem basis vocabulary (molecular bases + the plane-wave
#: sentinel accepted only by the plane-wave lane and its provenance).
BASIS_ALLOWLIST_V1 = MOLECULAR_BASIS_ALLOWLIST_V1 | frozenset({PLANE_WAVE_BASIS})

#: Generic active-space / local resource caps (v1).
ACTIVE_SPACE_QUBIT_CAP = 12
GENERIC_SPATIAL_ORBITAL_CAP = 14
FULL_FCI_ORBITAL_CAP = 8
UCCSD_REPS_MIN = 1
UCCSD_REPS_MAX = 8
GENERIC_CHARGE_MIN = -2
GENERIC_CHARGE_MAX = 2
GENERIC_SPIN_MIN = 0
GENERIC_SPIN_MAX = 4
MAX_ATOM_STRING_CHARS = 2000
MAX_SMILES_CHARS = 512
MAX_XYZ_CHARS = 20000

#: Refusal/error codes for chemistry inputs (stable contract; keep documented
#: in docs/quantum-chemistry-program.md and error catalog when surfaced).
CHEMISTRY_ERROR_CODES = {
    "unsupported_input": "Input geometry/molecule format or bounds are unsupported.",
    "invalid_problem": "Chemistry problem failed schema/validation.",
    "unsupported_method": "Requested chemistry/quantum method is not implemented for this rail.",
    "unsupported_basis": "Basis set is not in the v1 allowlist.",
    "unsupported_periodic": "Periodic/cell chemistry is not implemented in this phase.",
    "unsupported_active_space": "Active-space selection is missing or out of bounds.",
    "missing_anchor": "A required classical anchor was not supplied or computed.",
    "artifact_corrupt": "Stored chemistry artifact failed integrity verification.",
    "artifact_missing": "Referenced chemistry artifact is absent.",
    "replay_mismatch": "Replayed chemistry result did not match the recorded reference.",
    "numerical_error": "Solver returned non-finite or non-converged output.",
    "safety_blocked": "Request matched a high-risk chemistry safety policy and is refused.",
    "safety_escalation_required": "Request requires human safety escalation before any execution or plan expansion.",
}
