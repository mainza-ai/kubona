"""BioAlign — structure-aware protein comparison for Kubona.

This package is a clean-room, numpy-only implementation of the structure
comparison primitives inspired by the Apache-2.0 via-align research artifact
(https://github.com/anthropics/via-align) and the structural-alignment
literature. It deliberately does NOT claim to reproduce via-align's fitted
log-odds/Z-score search engine; every result reports its own algorithm name,
evidence class (`computational_structure_alignment`), and the explicit limit
that computational similarity is not experimental discovery.
"""

from __future__ import annotations

from .pipeline import run_bio_align  # noqa: F401
from .structure import (  # noqa: F401
    BioAlignError,
    Chain,
    Residue,
    Structure,
    parse_structure,
)
from .align import AlignmentResult, align_chains  # noqa: F401

__all__ = [
    "AlignmentResult",
    "BioAlignError",
    "Chain",
    "Residue",
    "Structure",
    "align_chains",
    "parse_structure",
    "run_bio_align",
]
