"""Track B Phase Q1 acceptance tests:
- Code families: weight-5 BB, non-CSS PBB, HGP, quasi-cyclic lifted product,
  rotated surface d=3/5/7, and triangular 6.6.6 color codes
- Exact BB torus-automorphism canonical polynomial form + non-CSS symplectic WL-2
- qcode-discovery JSON catalog ingestion (both string polynomials & tuple specs)
  + codetables.de bounds + frontier query
"""

from __future__ import annotations

import json

import numpy as np
import pytest

from kubona.qec.canon import bb_canonical_polynomials, symplectic_canonical_fingerprint
from kubona.qec.catalog import (
    build_builtin_catalog,
    check_codetables_bound,
    ingest_qcode_discovery_catalog,
    lookup_catalog,
    query_catalog_frontier,
)
from kubona.qec.codes import (
    build_bb_code,
    build_color_code_666,
    build_hgp_code,
    build_lifted_product_code,
    build_pbb_code,
    build_rotated_surface_code,
    build_weight5_bb_code,
)
from kubona.qec.distance import prove_distance_milp
from kubona.qec.gf2 import css_parameters


def test_q1_rotated_surface_and_color_codes_exact_parameters():
    for d in (3, 5, 7):
        hx, hz = build_rotated_surface_code(d)
        params = css_parameters(hx, hz)
        assert params["n"] == d * d and params["k"] == 1
        if d <= 5:
            exact = prove_distance_milp(hx, hz, time_limit_s=10.0)
            assert exact["kind"] == "proved" and exact["value"] == d

    hx3, hz3 = build_color_code_666(3)
    assert css_parameters(hx3, hz3) == {"n": 7, "k": 1, "rank_x": 3, "rank_z": 3}
    hx5, hz5 = build_color_code_666(5)
    p5 = css_parameters(hx5, hz5)
    assert p5["n"] == 19 and p5["k"] == 1


def test_q1_hgp_lifted_product_weight5_bb_and_non_css_pbb():
    # Classical [7,4,3] Hamming parity-check matrix -> HGP [[58, 16, 3]]
    H_ham = np.array(
        [[1, 0, 1, 0, 1, 0, 1], [0, 1, 1, 0, 0, 1, 1], [0, 0, 0, 1, 1, 1, 1]],
        dtype=np.uint8,
    )
    hx_hgp, hz_hgp = build_hgp_code(H_ham, H_ham)
    p_hgp = css_parameters(hx_hgp, hz_hgp)
    assert p_hgp["n"] == 7 * 7 + 3 * 3  # 58
    assert p_hgp["k"] == 16  # 4^2 + 0^2

    # Quasi-cyclic lifted product over C_5
    base_a = [[0, 1, 2], [1, 3, 0]]
    hx_lp, hz_lp = build_lifted_product_code(5, base_a, base_a)
    p_lp = css_parameters(hx_lp, hz_lp)
    assert p_lp["n"] == (3 * 3 + 2 * 2) * 5 and p_lp["k"] > 0

    # Weight-5 CSS BB code (arXiv:2610.06623 style: |A|+|B|==5)
    hx_w5, hz_w5 = build_weight5_bb_code(6, 6, ((0, 0), (1, 0), (0, 2)), ((0, 0), (0, 1)))
    p_w5 = css_parameters(hx_w5, hz_w5)
    assert p_w5["n"] == 72 and p_w5["k"] >= 0
    with pytest.raises(ValueError, match="weight-5"):
        build_weight5_bb_code(6, 6, ((3, 0), (0, 1), (0, 2)), ((0, 3), (1, 0), (2, 0)))

    # Non-CSS PBB code with phase-conjugated Y checks
    pbb = build_pbb_code(6, 6, ((3, 0), (0, 1), (0, 2)), ((0, 3), (1, 0), (2, 0)), c_terms=((0, 0), (1, 1)))
    assert pbb["symplectic_valid"] is True
    assert pbb["is_css"] is False
    assert pbb["n"] == 72 and pbb["k"] == 12
    fp1 = symplectic_canonical_fingerprint(pbb["Hx_full"], pbb["Hz_full"])
    perm = np.random.default_rng(7).permutation(pbb["n"])
    fp2 = symplectic_canonical_fingerprint(pbb["Hx_full"][:, perm], pbb["Hz_full"][:, perm])
    assert fp1 == fp2


def test_q1_bb_torus_automorphism_canonical_form_and_catalog_ingestion(tmp_path):
    # Gross code: ell=12, m=6, A = x^3 + y + y^2, B = y^3 + x + x^2
    c_orig = bb_canonical_polynomials(12, 6, ((3, 0), (0, 1), (0, 2)), ((0, 3), (1, 0), (2, 0)))
    # Shifted + inverted + swapped (A <-> B) + axis-swapped (ell <-> m)
    c_sym = bb_canonical_polynomials(
        6, 12,
        ((3 + 2, 0 + 5), (0 + 2, 1 + 5), (0 + 2, 2 + 5)),
        ((0 + 1, 3 + 4), (1 + 1, 0 + 4), (2 + 1, 0 + 4)),
    )
    assert c_orig["bb_canon_hash"] == c_sym["bb_canon_hash"]

    # Ingest synthetic qcode-discovery JSON combining string polynomials & tuple pairs
    cat_file = tmp_path / "qcode_discovery_2610.json"
    cat_file.write_text(json.dumps({
        "codes": [
            {"name": "qd_bb_72", "l": 6, "m": 6, "A": "x^3 + y + y^2", "B": "y^3 + x + x^2", "d": 6, "exact": True},
            {"name": "qd_w5_72", "ell": 6, "m": 6, "a_terms": [[0, 0], [2, 0], [0, 2]], "b_terms": [[0, 0], [1, 1]], "d": 4},
        ]
    }), encoding="utf-8")
    ingested = ingest_qcode_discovery_catalog(cat_file, source_label="arXiv:2610.06623")
    assert len(ingested) == 2
    assert ingested[0].n == 72 and ingested[0].k == 12 and ingested[0].d == 6

    # Built-in catalog recognizes surface d=5 as known (never novel)
    hx5, hz5 = build_rotated_surface_code(5)
    hit = lookup_catalog(hx5, hz5, catalog=build_builtin_catalog())
    assert hit["known"] is True and hit["matched_name"] == "rotated_surface_d5_25_1_5"

    # codetables.de bound check & frontier query
    assert check_codetables_bound(144, 12, 12)["status"] == "matches_known_lower_bound"
    frontier = query_catalog_frontier(build_builtin_catalog(), max_n=150)
    assert any(e.name == "bravyi2024_gross_144_12_12" for e in frontier)
