"""Kubona BioAlign — deterministic protein structure alignment, PAE domain
segmentation, multimer/motif/MSTA analysis, and 3Di-style prefiltering.
"""

from .align import (
    AlignmentResult,
    align_chains,
    align_local_motif_chains,
    align_msta_chains,
    align_multimer_structures,
    align_sequences_nw,
    kabsch,
    prefilter_targets_3di,
    tm_d0,
    tokenize_3di_style,
)
from .pae import parse_pae_json, segment_domains_from_pae
from .pipeline import (
    ALGORITHM_NAME,
    ALGORITHM_VERSION,
    MAX_TARGETS,
    MAX_TOP_K,
    MAX_TOTAL_STRUCTURE_BYTES,
    RESULT_VERSION,
    run_bio_align,
)
from .rust_bridge import find_bioalign_rust_binary
from .structure import (
    BioAlignError,
    Chain,
    MAX_CHAIN_RESIDUES,
    MAX_STRUCTURE_BYTES,
    MIN_CHAIN_RESIDUES,
    Residue,
    Structure,
    apply_confidence_mask,
    export_superposed_pdb,
    parse_structure,
    viterbi_confidence_mask,
)

__all__ = [
    "ALGORITHM_NAME",
    "ALGORITHM_VERSION",
    "AlignmentResult",
    "BioAlignError",
    "Chain",
    "MAX_CHAIN_RESIDUES",
    "MAX_STRUCTURE_BYTES",
    "MAX_TARGETS",
    "MAX_TOP_K",
    "MAX_TOTAL_STRUCTURE_BYTES",
    "MIN_CHAIN_RESIDUES",
    "RESULT_VERSION",
    "Residue",
    "Structure",
    "align_chains",
    "align_local_motif_chains",
    "align_msta_chains",
    "align_multimer_structures",
    "align_sequences_nw",
    "apply_confidence_mask",
    "export_superposed_pdb",
    "find_bioalign_rust_binary",
    "kabsch",
    "parse_pae_json",
    "parse_structure",
    "prefilter_targets_3di",
    "run_bio_align",
    "segment_domains_from_pae",
    "tm_d0",
    "tokenize_3di_style",
    "viterbi_confidence_mask",
]
