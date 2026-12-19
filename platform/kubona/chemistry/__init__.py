"""Kubona chemistry contracts, units, provenance, artifact storage and exports."""

from .active_space import run_active_space_selection
from .adversarial import ADVERSARIAL_SCHEMA, audit_vqe_circuit_result
from .artifacts import ArtifactError, ArtifactStore, MAX_ARTIFACT_BYTES, normalize_manifest
from .benchmark_registry import BenchmarkRegistryError, load_registry, run_registry, run_registry_entry, validate_registry
from .challenger import CLASSICAL_METHODS, DFT_FUNCTIONALS, SOLVENT_ALLOWLIST, resolve_solvent, run_classical_challenger
from .chembio import run_chem_bio_lead
from .consistency import apply_active_space_policy, check_active_space_consistency, policy_from_problem
from .cost import break_even_gate_v2, compare_classical_to_qpu, estimate_classical_cost, estimate_qpu_cost
from .constants import *  # noqa: F401,F403
from .datasets import DatasetRegisterError, approved_entries, assert_local_dataset_allowed, load_register, validate_register
from .dynamics import run_aimd, run_vibrational_analysis
from .embedding import run_fragment_embedding
from .dmet import DMET_SCHEMA, run_dmet_embedding
from .export import (
    build_pyscf_mf,
    dump_json_export,
    export_fcidump,
    export_qcschema_projection,
    import_fcidump_content,
    import_qcschema_projection,
    validate_fcidump_roundtrip,
)
from .harness import (
    ALLOWED_ACTIONS, HarnessError, MAX_STAGES, MISSION_TEMPLATES, PLAN_SCHEMA,
    TEMPLATE_SCHEMA, execute_draft_plan, list_mission_templates, make_draft_plan,
    plan_canonical_json, plan_from_template, plan_hash, validate_draft_plan,
)
from .geometry import (
    NAMED_MOLECULES,
    atom_from_geometry,
    atom_from_problem,
    named_geometry_atom,
)
from .problem import (
    PROVENANCE_SCHEMA_VERSION,
    PROBLEM_SCHEMA_VERSION,
    SUPPORTED_DRIVERS,
    ProblemValidationError,
    active_space_policy,
    active_space_policy_hash,
    build_environment_manifest,
    canonical_json_bytes,
    environment_hash,
    normalize_problem,
    problem_hash,
    require_supported_problem,
    require_supported_periodic_problem,
    sha256_hex,
)
from .literature import build_chemistry_query, evaluate_chemistry_grounding, search_chemistry_grounding
from .mlip import canonical_graph_hash, fit_and_predict_chem_mlip, graph_from_problem, predict_with_optional_external_worker, run_active_learning_loop, validate_graph
from .optional_adapters import OPTIONAL_ADAPTERS, OptionalAdapterUnavailable, optional_adapter_status, require_optional_adapter
from .periodic import PeriodicModelError, run_periodic_band_gap
from .pbc import PBC_DFT_SCHEMA, run_pbc_dft
from .plane_wave import PLANE_WAVE_SCHEMA, PlaneWaveError, run_plane_wave_dft
from .qem_adaptive import evaluate_adaptive_qem_selector
from .qem_guards import calibrate_power_gate_from_matrix, pre_dispatch_qem_guard
from .nmr import NMR_SCHEMA, MAX_NMR_ATOMS, MAX_NMR_AO, run_nmr_shielding
from .qem_matrix import DEFAULT_MATRIX_CONFIG, record_qem_budget, run_qem_matrix
from .publication import (
    PublicationBundleError,
    SIGNED_PUBLICATION_SCHEMA,
    build_chemistry_publication_bundle,
    publication_signature_domain,
    publication_signature_payload,
    verify_chemistry_publication_bundle,
    verify_signed_chemistry_publication_bundle,
)
from .qec_chemistry import QEC_CHEMISTRY_SCHEMA, run_qec_chemistry
from .qse import run_active_space_qse
from .qpe import QPE_SCHEMA, run_qpe
from .provenance import attach_provenance, build_provenance, deterministic_result_sha256
from .resource_estimator import estimate_qpe_resources, estimate_sqd_resources, estimate_vqe_resources
from .skqd import SKQD_SCHEMA, SQDRIFT_SCHEMA, run_skqd, run_sqdrift
from .sqd_frontier import run_sqd_frontier
from .sqd_pipeline import run_offline_sqd
from .safety import (
    ALLOWED_AUTOMATION_MODES, SAFETY_POLICY_VERSION, ChemistrySafetyError,
    assert_automation_mode, require_chemistry_safety, screen_chemistry_request,
)
from .replay import (
    ReplayError,
    assert_replay_matches,
    load_problem_from_manifest,
    replay_from_manifest,
    replay_result_from_manifest,
)
from .worker import (
    ChemistryWorkerInterface, DistributedChemistryDiagonalizer, HpcCommandWorker,
    LocalChemistryWorker, MAX_LANCZOS_ITERATIONS, MAX_PARALLEL_WORKERS,
    MAX_WORKER_BATCH_BYTES, MAX_WORKER_BATCH_REQUESTS, MAX_WORKER_DIM, MAX_WORKER_NCAS,
    MAX_WORKER_REQUEST_BYTES, ParallelChemistryWorker, WORKER_ERROR_CODES, WORKER_OPERATIONS,
    WORKER_SCHEMA,
)
from .units import (
    ANGSTROM_TO_BOHR,
    BOHR_TO_ANGSTROM,
    CANONICAL_ENERGY_UNIT,
    CANONICAL_LENGTH_UNIT,
    HARTREE_TO_EV,
    HARTREE_TO_KCAL_PER_MOL,
    UnitError,
    canonical_units,
    convert_energy,
    convert_length,
    hartree_to_kcal,
    hartree_to_mha,
    mha_to_hartree,
)

__all__ = [
    "ArtifactError", "ArtifactStore", "MAX_ARTIFACT_BYTES", "normalize_manifest",
    "CLASSICAL_METHODS", "DFT_FUNCTIONALS", "SOLVENT_ALLOWLIST", "resolve_solvent", "run_classical_challenger",
    "BenchmarkRegistryError", "load_registry", "run_registry", "run_registry_entry", "validate_registry",
    "run_active_space_selection", "ADVERSARIAL_SCHEMA", "audit_vqe_circuit_result",
    "apply_active_space_policy", "check_active_space_consistency", "policy_from_problem",
    "break_even_gate_v2", "compare_classical_to_qpu", "estimate_classical_cost", "estimate_qpu_cost",
    "PROBLEM_SCHEMA_VERSION", "PROVENANCE_SCHEMA_VERSION", "SUPPORTED_DRIVERS",
    "ProblemValidationError", "active_space_policy", "active_space_policy_hash",
    "build_environment_manifest",
    "estimate_qpe_resources", "estimate_sqd_resources", "estimate_vqe_resources",
    "PeriodicModelError", "run_periodic_band_gap", "PBC_DFT_SCHEMA", "run_pbc_dft",
    "PLANE_WAVE_SCHEMA", "PlaneWaveError", "run_plane_wave_dft", "run_active_space_qse", "run_offline_sqd", "run_sqd_frontier",
    "QPE_SCHEMA", "run_qpe",
    "OPTIONAL_ADAPTERS", "OptionalAdapterUnavailable", "optional_adapter_status", "require_optional_adapter",
    "SQDRIFT_SCHEMA", "run_sqdrift", "SKQD_SCHEMA", "run_skqd",
    "DEFAULT_MATRIX_CONFIG", "record_qem_budget", "run_qem_matrix",
    "calibrate_power_gate_from_matrix", "pre_dispatch_qem_guard", "evaluate_adaptive_qem_selector",
    "QEC_CHEMISTRY_SCHEMA", "run_qec_chemistry",
    "PublicationBundleError", "SIGNED_PUBLICATION_SCHEMA", "build_chemistry_publication_bundle", "verify_chemistry_publication_bundle",
    "publication_signature_domain", "publication_signature_payload", "verify_signed_chemistry_publication_bundle",
    "DatasetRegisterError", "approved_entries", "assert_local_dataset_allowed",
    "load_register", "validate_register",
    "build_chemistry_query", "evaluate_chemistry_grounding", "search_chemistry_grounding",
    "canonical_graph_hash", "fit_and_predict_chem_mlip", "graph_from_problem",
    "ALLOWED_ACTIONS", "HarnessError", "MAX_STAGES", "MISSION_TEMPLATES", "PLAN_SCHEMA", "run_chem_bio_lead",
    "TEMPLATE_SCHEMA", "execute_draft_plan", "list_mission_templates", "make_draft_plan",
    "plan_canonical_json", "plan_from_template", "plan_hash", "validate_draft_plan",
    "predict_with_optional_external_worker", "run_active_learning_loop", "validate_graph",
    "ALLOWED_AUTOMATION_MODES", "SAFETY_POLICY_VERSION", "ChemistrySafetyError",
    "assert_automation_mode", "require_chemistry_safety", "screen_chemistry_request", "canonical_json_bytes", "environment_hash",
    "normalize_problem", "problem_hash", "require_supported_problem", "require_supported_periodic_problem", "sha256_hex",
    "attach_provenance", "build_provenance", "deterministic_result_sha256",
    "ReplayError", "assert_replay_matches", "load_problem_from_manifest", "replay_from_manifest", "replay_result_from_manifest",
    "UnitError", "convert_energy", "convert_length", "hartree_to_mha", "mha_to_hartree",
    "hartree_to_kcal", "canonical_units", "CANONICAL_ENERGY_UNIT", "CANONICAL_LENGTH_UNIT",
    "HARTREE_TO_KCAL_PER_MOL", "HARTREE_TO_EV", "BOHR_TO_ANGSTROM", "ANGSTROM_TO_BOHR",
    "build_pyscf_mf", "dump_json_export", "export_fcidump",
    "export_qcschema_projection", "validate_fcidump_roundtrip",
    "NAMED_MOLECULES", "atom_from_geometry", "atom_from_problem", "named_geometry_atom",
    "run_vibrational_analysis", "run_aimd", "run_fragment_embedding", "DMET_SCHEMA", "run_dmet_embedding",
    "import_fcidump_content", "import_qcschema_projection",
    "ChemistryWorkerInterface", "HpcCommandWorker", "LocalChemistryWorker",
    "MAX_PARALLEL_WORKERS", "MAX_WORKER_BATCH_BYTES", "MAX_WORKER_BATCH_REQUESTS",
    "MAX_WORKER_DIM", "MAX_WORKER_NCAS", "MAX_WORKER_REQUEST_BYTES",
    "DistributedChemistryDiagonalizer", "ParallelChemistryWorker", "WORKER_ERROR_CODES", "WORKER_SCHEMA",
    "NMR_SCHEMA", "MAX_NMR_ATOMS", "MAX_NMR_AO", "run_nmr_shielding",
]
