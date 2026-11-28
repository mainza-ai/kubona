"""Zero-GPL Tanner-graph canonicalization and LC-equivalence checks (Gate 3 / G1).

Uses Apache-2.0 ``rustworkx`` (Rust-backed VF2 isomorphism) + permutation-
invariant Weisfeiler-Lehman fingerprints — strictly avoiding GPL ``python-igraph``
and GPLv3 ``pynauty``.
"""

from __future__ import annotations

import hashlib
import json
import math
from typing import Any, Sequence, Tuple

import numpy as np
import rustworkx as rx

from kubona.qec.gf2 import css_parameters, css_validate


def tanner_graph_rx(hx: np.ndarray, hz: np.ndarray) -> rx.PyGraph:
    """Build a node-colored Tanner graph (0=data, 1=X-check, 2=Z-check)."""
    Hx, Hz = css_validate(hx, hz)
    rx_m, n = Hx.shape
    rz_m, _ = Hz.shape
    g = rx.PyGraph()
    data_nodes = g.add_nodes_from([0] * n)
    x_nodes = g.add_nodes_from([1] * rx_m)
    z_nodes = g.add_nodes_from([2] * rz_m)

    edges = []
    xs_r, xs_c = np.nonzero(Hx)
    for r, c in zip(xs_r.tolist(), xs_c.tolist()):
        edges.append((x_nodes[r], data_nodes[c], None))
    zs_r, zs_c = np.nonzero(Hz)
    for r, c in zip(zs_r.tolist(), zs_c.tolist()):
        edges.append((z_nodes[r], data_nodes[c], None))
    if edges:
        g.add_edges_from(edges)
    return g


def canonical_fingerprint(hx: np.ndarray, hz: np.ndarray) -> str:
    """Permutation-invariant SHA-256 structural fingerprint over (Hx, Hz).

    Combines exact (n, k), check weight multisets, data-qubit (deg_x, deg_z)
    multisets, and 2-round Weisfeiler-Lehman color refinement on the Tanner graph.
    """
    Hx, Hz = css_validate(hx, hz)
    params = css_parameters(Hx, Hz)
    g = tanner_graph_rx(Hx, Hz)

    # 2-round Weisfeiler-Lehman node color refinement (strictly permutation-invariant)
    colors = {idx: str(g[idx]) for idx in g.node_indices()}
    for _ in range(2):
        new_colors = {}
        for idx in g.node_indices():
            nbrs = sorted(colors[nb] for nb in g.neighbors(idx))
            sig = f"{colors[idx]}:{','.join(nbrs)}"
            new_colors[idx] = hashlib.sha256(sig.encode()).hexdigest()[:12]
        colors = new_colors

    wl_hist = sorted(colors.values())
    x_weights = sorted(int(w) for w in Hx.sum(axis=1))
    z_weights = sorted(int(w) for w in Hz.sum(axis=1))
    data_degs = sorted((int(dx), int(dz)) for dx, dz in zip(Hx.sum(axis=0), Hz.sum(axis=0)))

    payload = {
        "n": params["n"],
        "k": params["k"],
        "x_weights": x_weights,
        "z_weights": z_weights,
        "data_degs": data_degs,
        "wl2": wl_hist,
    }
    raw = json.dumps(payload, sort_keys=True, separators=(",", ":")).encode()
    return hashlib.sha256(raw).hexdigest()


def are_tanner_isomorphic(
    hx1: np.ndarray,
    hz1: np.ndarray,
    hx2: np.ndarray,
    hz2: np.ndarray,
) -> bool:
    """Exact Tanner-graph isomorphism check via Apache-2.0 rustworkx VF2."""
    if hx1.shape[1] != hx2.shape[1]:
        return False
    if canonical_fingerprint(hx1, hz1) != canonical_fingerprint(hx2, hz2):
        return False
    g1 = tanner_graph_rx(hx1, hz1)
    g2 = tanner_graph_rx(hx2, hz2)
    return bool(rx.is_isomorphic(g1, g2, node_matcher=lambda a, b: a == b))


def is_lc_equivalent_css(
    hx1: np.ndarray,
    hz1: np.ndarray,
    hx2: np.ndarray,
    hz2: np.ndarray,
) -> Tuple[bool, str]:
    """Check CSS local-Clifford equivalence (identity or global Hadamard swap X <-> Z)."""
    if are_tanner_isomorphic(hx1, hz1, hx2, hz2):
        return True, "tanner_isomorphic"
    if are_tanner_isomorphic(hz1, hx1, hx2, hz2):
        return True, "lc_hadamard_swap"
    return False, "distinct"


def bb_canonical_polynomials(
    ell: int,
    m: int,
    a_terms: Sequence[Tuple[int, int]],
    b_terms: Sequence[Tuple[int, int]],
) -> dict[str, Any]:
    """Exact BB torus-automorphism canonical polynomial form (Phase Q1).

    Searches all symmetries of Z_ell x Z_m:
      - unit scalings (u in Z_ell^*, v in Z_m^*)
      - translations shifting each monomial to (0, 0)
      - polynomial inversion/transpose (-a, -b)
      - axis swap (a, b) -> (b, a) when ell == m (or swapping (ell, m) into ell <= m)
      - swapping (A, B) <-> (B, A) and (A^T, B^T)
    Returns the lexicographically minimal canonical tuple and its SHA-256 hash.
    """
    a_base = sorted({(int(a) % ell, int(b) % m) for a, b in a_terms})
    b_base = sorted({(int(a) % ell, int(b) % m) for a, b in b_terms})

    def _units(mod: int) -> list[int]:
        return [u for u in range(1, mod) if math.gcd(u, mod) == 1]

    def _norm_shifts(terms: list[Tuple[int, int]], L: int, M: int) -> list[Tuple[Tuple[int, int], ...]]:
        # Anchor every possible term at (0, 0) to canonicalize translations
        cands = []
        for s0, s1 in terms:
            shifted = tuple(sorted(((a - s0) % L, (b - s1) % M) for a, b in terms))
            cands.append(shifted)
        return cands

    best: Tuple[int, int, Tuple[Tuple[int, int], ...], Tuple[Tuple[int, int], ...]] | None = None

    # Consider original orientation (ell, m) and axis-swapped orientation (m, ell)
    orientations = [
        (ell, m, a_base, b_base),
        (m, ell, [(b, a) for a, b in a_base], [(b, a) for a, b in b_base]),
    ]
    for L, M, A0, B0 in orientations:
        u_list = _units(L)
        v_list = _units(M)
        for u in u_list:
            for v in v_list:
                Au = [((u * a) % L, (v * b) % M) for a, b in A0]
                Bu = [((u * a) % L, (v * b) % M) for a, b in B0]
                At = [((-a) % L, (-b) % M) for a, b in Au]
                Bt = [((-a) % L, (-b) % M) for a, b in Bu]
                # All 4 valid BB dual/swap pairs: (A,B), (B,A), (A^T, B^T), (B^T, A^T)
                for p1, p2 in ((Au, Bu), (Bu, Au), (At, Bt), (Bt, At)):
                    c1 = min(_norm_shifts(p1, L, M))
                    c2 = min(_norm_shifts(p2, L, M))
                    cand = (L, M, c1, c2)
                    if best is None or cand < best:
                        best = cand

    assert best is not None
    payload = {
        "ell": best[0],
        "m": best[1],
        "a_terms": [list(t) for t in best[2]],
        "b_terms": [list(t) for t in best[3]],
    }
    raw = json.dumps(payload, sort_keys=True, separators=(",", ":")).encode("utf-8")
    return {
        "ell": best[0],
        "m": best[1],
        "a_terms": best[2],
        "b_terms": best[3],
        "bb_canon_hash": hashlib.sha256(raw).hexdigest(),
    }


def symplectic_canonical_fingerprint(hx_full: np.ndarray, hz_full: np.ndarray) -> str:
    """Permutation-invariant WL-2 structural fingerprint for general (including non-CSS) stabilizer codes."""
    from kubona.qec.gf2 import gf2_rank

    Hx = (np.asarray(hx_full, dtype=np.uint8) % 2)
    Hz = (np.asarray(hz_full, dtype=np.uint8) % 2)
    if Hx.shape != Hz.shape or Hx.ndim != 2:
        raise ValueError("Hx_full and Hz_full must be 2D matrices of identical shape")
    r, n = Hx.shape
    k = int(n - gf2_rank(np.hstack([Hx, Hz])))

    g = rx.PyGraph()
    data_nodes = g.add_nodes_from([0] * n)
    check_nodes = g.add_nodes_from([1] * r)
    edges = []
    for i in range(r):
        for j in range(n):
            code = int(Hx[i, j]) + 2 * int(Hz[i, j])  # 1=X, 2=Z, 3=Y
            if code:
                edges.append((check_nodes[i], data_nodes[j], code))
    if edges:
        g.add_edges_from(edges)

    colors = {idx: str(g[idx]) for idx in g.node_indices()}
    for _ in range(2):
        new_colors = {}
        for idx in g.node_indices():
            nbrs = sorted(f"{colors[nb]}:{g.get_edge_data(idx, nb)}" for nb in g.neighbors(idx))
            new_colors[idx] = hashlib.sha256(f"{colors[idx]}|{','.join(nbrs)}".encode()).hexdigest()[:12]
        colors = new_colors

    weights = sorted(int(w) for w in np.sum((Hx | Hz), axis=1))
    payload = {"n": n, "k": k, "weights": weights, "wl2": sorted(colors.values())}
    return hashlib.sha256(json.dumps(payload, sort_keys=True, separators=(",", ":")).encode()).hexdigest()
