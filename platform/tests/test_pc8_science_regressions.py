"""Regression tests for Wave PC-8 science engine upgrades:
- Venue-specific LaTeX templates in ScientificManuscript.compile_latex
- Exact within-QWC covariance standard error in bridge.adapt._measure_state
- Multi-term Pauli Hamiltonian QWC grouping and mitigation in bridge.mitigation
"""

from __future__ import annotations

import math
import shutil
import subprocess
import sys
from pathlib import Path

import numpy as np
import pytest
from qiskit.quantum_info import SparsePauliOp

BRIDGE_DIR = Path(__file__).resolve().parents[1] / "bridge"
if str(BRIDGE_DIR) not in sys.path:
    sys.path.insert(0, str(BRIDGE_DIR))

from kubona.science.manuscript import ManuscriptSection, ScientificManuscript  # noqa: E402


@pytest.mark.parametrize(
    ("venue", "expected_paper", "expected_hex"),
    [
        ("revtex4-2", "letterpaper", "1D3557"),
        ("nature", "a4paper", "8B1E3F"),
        ("ieee", "letterpaper", "004B87"),
        ("quantum", "a4paper", "522B5B"),
        ("article", "letterpaper", "14213D"),
    ],
)
def test_manuscript_venue_templates_compile_distinct_profiles(
    venue: str, expected_paper: str, expected_hex: str
) -> None:
    class_name = {"revtex4-2": "revtex4-2", "ieee": "IEEEtran", "quantum": "quantumarticle"}.get(venue)
    if class_name:
        if shutil.which("kpsewhich") is None:
            pytest.skip("kpsewhich unavailable: cannot prove the venue class is installed")
        found = subprocess.run(["kpsewhich", f"{class_name}.cls"], capture_output=True, text=True, timeout=20)
        if not found.stdout.strip():
            pytest.skip(f"{class_name}.cls is not installed in this TeX distribution")
    ms = ScientificManuscript(
        manuscript_id=f"ms-{venue}",
        title="Venue Template Regression",
        authors=["A. Researcher"],
        abstract="Verifying venue-specific LaTeX preamble profiles.",
        sections=[
            ManuscriptSection(
                slug="intro",
                title="Introduction",
                latex_content="Deterministic venue profile test.",
            )
        ],
        venue_template=venue,
    )
    tex = ms.compile_latex()
    assert f"% Venue template profile: {venue}" in tex
    assert expected_paper in tex
    assert expected_hex in tex


def test_adapt_measure_state_captures_exact_within_qwc_covariance() -> None:
    import adapt

    # Bell state (|00> + |11>) / sqrt(2): Z0 and Z1 are perfectly correlated
    # on every shot, so (Z0 - Z1) is identically 0 on every shot => SE == 0.
    bell = np.array([1.0, 0.0, 0.0, 1.0], dtype=complex) / math.sqrt(2.0)
    ham = SparsePauliOp.from_list([("ZI", 1.0), ("IZ", -1.0)])
    energy, se, terms = adapt._measure_state(bell, ham, constant=0.0, shots=2048, seed=17)
    assert abs(energy) < 1e-12
    assert se == 0.0
    assert set(terms.keys()) == {"ZI", "IZ"}


def test_mitigation_qwc_grouping_and_multiterm_pauli_zne() -> None:
    import mitigation

    paulis = mitigation._validate_pauli_coefficients({"ZZ": 0.5, "IZ": -0.25, "XX": 0.3}, 2)
    groups = mitigation._group_qwc_paulis(paulis, 2)
    assert len(groups) == 2

    qasm = (
        'OPENQASM 2.0;\ninclude "qelib1.inc";\n'
        "qreg q[2];\ncreg c[2];\n"
        "h q[0];\ncx q[0],q[1];\nmeasure q -> c;\n"
    )
    res = mitigation.mitigate_circuit(
        qasm,
        method="ZNE",
        shots=512,
        seed=7,
        pauli_coefficients={"ZZ": 1.0, "XX": 1.0},
    )
    assert res["success"] is True
    assert res["observable"] == "pauli_hamiltonian"
    val = float(res["mitigated_value"])
    assert math.isfinite(val)
    assert val > 1.0
