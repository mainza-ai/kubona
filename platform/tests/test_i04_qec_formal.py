"""I-04: DRAT runs only when the solver exists; GF(2) Lean proof is real."""

from __future__ import annotations

import sys
from pathlib import Path

import numpy as np

ROOT = Path(__file__).resolve().parents[1]
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))

from kubona.qec.formal import export_gf2_orthogonality_lean, run_distance_certificate  # noqa: E402


def test_solver_absence_fails_closed():
    out = run_distance_certificate({"dimacs_cnf": "p cnf 1 1\n1 0\n"})
    assert out["ok"] is False
    assert out["status"] in {"solver_unavailable", "solver_refused", "proof_rejected"}


def test_gf2_orthogonality_lean_is_a_kernel_computation():
    hx = np.array([[1, 1, 0], [0, 1, 1]], dtype=np.int64)
    hz = np.array([[1, 1, 1]], dtype=np.int64)
    out = export_gf2_orthogonality_lean(hx, hz, claim_id="c1")
    src = out["lean_source"]
    assert "theorem hx_hz_orthogonal" in src
    assert "native_decide" in src
    assert "dotMod2" in src
    assert "[[1, 1, 0], [0, 1, 1]]" in src
    assert len(out["lean_sha256"]) == 64
