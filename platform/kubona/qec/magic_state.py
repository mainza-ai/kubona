"""Phase 6 Magic-State Factory binary-matrix verifier (S5: arXiv:2610.06535).

Implements the exact syndrome criterion from Jain, Wills & Singh (2026):
  distance >= 3  <=>  all columns of the parity-check matrix H are nonzero
                      and pairwise distinct over GF(2),
together with the distillation yield exponent gamma = log(n / k) / log(d)
and published S5 reference targets (gamma = 1.589 / 1.057 / 0.998).
"""

from __future__ import annotations

import math
from typing import Any

import numpy as np


# Published S5 (arXiv:2610.06535) pure-T magic-state factory reference targets.
S5_MAGIC_STATE_TARGETS: dict[str, dict[str, Any]] = {
    "jain2026_63_11_3": {"n": 63, "k": 11, "d": 3, "gamma": 1.589},
    "jain2026_850_128_6": {"n": 850, "k": 128, "d": 6, "gamma": 1.057},
    "jain2026_1715_287_6": {"n": 1715, "k": 287, "d": 6, "gamma": 0.998},
}


def compute_gamma(n: int, k: int, d: int) -> float:
    """Distillation overhead exponent gamma = log(n / k) / log(d)."""
    if n <= 0 or k <= 0 or d <= 1:
        raise ValueError(f"require n > 0, k > 0, d > 1; got ({n}, {k}, {d})")
    return round(math.log(n / k) / math.log(d), 6)


def verify_magic_state_syndromes(h_mat: np.ndarray) -> dict[str, Any]:
    """Verify distance >= 3 via the exact S5 distinct-nonzero-syndrome criterion."""
    H = np.asarray(h_mat, dtype=np.uint8) & 1
    if H.ndim != 2 or H.shape[1] == 0:
        raise ValueError("H must be a non-empty 2D binary matrix")
    m, n = H.shape
    seen: dict[bytes, int] = {}
    zero_cols: list[int] = []
    duplicate_pairs: list[tuple[int, int]] = []
    for col in range(n):
        vec = H[:, col]
        if not np.any(vec):
            zero_cols.append(col)
            continue
        key = vec.tobytes()
        if key in seen:
            duplicate_pairs.append((seen[key], col))
        else:
            seen[key] = col
    d_ge_3 = (len(zero_cols) == 0) and (len(duplicate_pairs) == 0)
    return {
        "n": int(n),
        "r": int(m),
        "distance_ge_3": d_ge_3,
        "zero_syndrome_cols": zero_cols,
        "duplicate_syndrome_pairs": duplicate_pairs[:16],
        "method": "exact_distinct_nonzero_syndromes",
    }


def hamming_15_1_3_parity_matrix() -> np.ndarray:
    """Canonical 4x15 binary parity-check matrix for the 15-to-1 ([[15,1,3]]) factory."""
    cols = [[(i >> b) & 1 for b in range(4)] for i in range(1, 16)]
    return np.array(cols, dtype=np.uint8).T


def verify_triorthogonal(
    g0: np.ndarray,
    g1: np.ndarray | None = None,
) -> dict[str, Any]:
    """Verify exact Bravyi-Haah (2012) triorthogonality conditions over GF(2).

    Given X-stabilizer generator rows G_0 and X-logical generator rows G_1
    (forming G = [G_0; G_1]):
      1. Every row of G_0 has even Hamming weight; every row of G_1 has odd weight.
      2. Every distinct pair of rows (i < j) in G has even overlap |r_i & r_j| = 0 mod 2.
      3. Every distinct triple of rows (i < j < k) in G has even triple overlap
         |r_i & r_j & r_k| = 0 mod 2.
    """
    G0 = np.atleast_2d(np.asarray(g0, dtype=np.uint8) & 1)
    if G0.shape[1] == 0:
        raise ValueError("G0 must be non-empty")
    even_g0 = all(int(np.sum(row)) % 2 == 0 for row in G0)
    if g1 is not None and np.asarray(g1).size > 0:
        G1 = np.atleast_2d(np.asarray(g1, dtype=np.uint8) & 1)
        if G1.shape[1] != G0.shape[1]:
            raise ValueError("G0 and G1 must have equal column count")
        odd_g1 = all(int(np.sum(row)) % 2 == 1 for row in G1)
        G = np.vstack([G0, G1])
        k_logical = int(G1.shape[0])
    else:
        odd_g1 = True
        G = G0
        k_logical = 0

    m = G.shape[0]
    pair_violations = 0
    triple_violations = 0
    for i in range(m):
        ri = G[i]
        for j in range(i + 1, m):
            rij = ri & G[j]
            if int(np.sum(rij)) % 2 != 0:
                pair_violations += 1
            for k in range(j + 1, m):
                if int(np.sum(rij & G[k])) % 2 != 0:
                    triple_violations += 1

    ok = bool(even_g0 and odd_g1 and pair_violations == 0 and triple_violations == 0)
    return {
        "triorthogonal": ok,
        "even_g0_weights": even_g0,
        "odd_g1_weights": odd_g1,
        "pair_overlap_violations": pair_violations,
        "triple_overlap_violations": triple_violations,
        "k_logical": k_logical,
    }


def _exact_coset_min_weight(stabilizers: np.ndarray, logical: np.ndarray) -> int:
    """Exact minimum Hamming weight of logical ^ span(stabilizers) for small rank."""
    S = np.atleast_2d(np.asarray(stabilizers, dtype=np.uint8) & 1)
    L = (np.asarray(logical, dtype=np.uint8) & 1).ravel()
    r = S.shape[0]
    best = int(np.sum(L))
    for mask in range(1, 1 << r):
        vec = L.copy()
        for b in range(r):
            if (mask >> b) & 1:
                vec ^= S[b]
        w = int(np.sum(vec))
        if w < best:
            best = w
    return best


def reed_muller_15_1_3_factory() -> dict[str, Any]:
    """Construct and verify the canonical punctured Reed-Muller [[15,1,3]]
    15-to-1 triorthogonal CSS magic-state distillation code (Bravyi & Kitaev 2005).

    Punctured RM(1, 4)* has:
      - H_X (4 x 15): simplex/Hamming checks of weight 8 (rank 4)
      - H_Z (10 x 15): degree-2 RM(2, 4)* checks orthogonal to H_X (rank 10)
      - G_1 (1 x 15): all-ones logical X of weight 15
      - k = 15 - 4 - 10 = 1 logical qubit, exact d_Z = 3, exact d_X = 7,
        verified Bravyi-Haah triorthogonality, transversal T gate.
    """
    H_X = hamming_15_1_3_parity_matrix()  # 4 x 15, rank 4
    # Basis of RM(2,4)*: 4 linear rows (H_X) + 6 pairwise quadratic products (i < j) -> 10 rows.
    quad_rows = [
        (H_X[i] & H_X[j]).astype(np.uint8)
        for i in range(4)
        for j in range(i + 1, 4)
    ]
    H_Z = np.vstack([H_X, np.array(quad_rows, dtype=np.uint8)])  # 10 x 15, rank 10
    G_1 = np.ones((1, 15), dtype=np.uint8)
    css_ortho = int(np.count_nonzero((H_X @ H_Z.T) % 2)) == 0
    ver = verify_magic_state_syndromes(H_X)
    tri = verify_triorthogonal(H_X, G_1)

    def _gf2_rank(mat: np.ndarray) -> int:
        M = (mat.copy() & 1).astype(np.uint8)
        rows, cols = M.shape
        r = 0
        for c in range(cols):
            piv = None
            for i in range(r, rows):
                if M[i, c]:
                    piv = i
                    break
            if piv is None:
                continue
            M[[r, piv]] = M[[piv, r]]
            for i in range(rows):
                if i != r and M[i, c]:
                    M[i] ^= M[r]
            r += 1
        return r

    rx, rz = _gf2_rank(H_X), _gf2_rank(H_Z)
    k = 15 - rx - rz
    # Compute exact d_X and d_Z from cosets of the all-ones logical (never hardcoded).
    d_x = _exact_coset_min_weight(H_X, G_1[0])
    d_z = _exact_coset_min_weight(H_Z, G_1[0])
    d_eff = min(d_x, d_z)
    verified = bool(css_ortho and ver["distance_ge_3"] and tri["triorthogonal"] and k == 1 and d_z >= 3)
    return {
        "code_name": "Reed-Muller [[15,1,3]] (15-to-1 T)",
        "n": 15,
        "k": int(k),
        "r": int(rx),
        "rx": int(rx),
        "rz": int(rz),
        "d_lower_bound": int(d_eff),
        "d_x": int(d_x),
        "d_z": int(d_z),
        "css_orthogonal": css_ortho,
        "triorthogonal": tri["triorthogonal"],
        "triorthogonality": tri,
        "gamma": compute_gamma(15, max(1, int(k)), max(2, int(d_z))),
        "verified": verified,
        "H": H_X,
    }


def search_magic_state_parity_matrix(
    n: int,
    r: int,
    *,
    seed: int = 7,
) -> dict[str, Any]:
    """Construct a full-rank r x n binary parity-check matrix with distinct
    nonzero columns (classical d >= 3) AND test exact Bravyi-Haah
    triorthogonality before claiming ``verified=True`` for a quantum T-factory.
    """
    n_int, r_int = int(n), int(r)
    if r_int < 2 or n_int <= r_int or n_int > (1 << r_int) - 1:
        raise ValueError(f"require r >= 2 and r < n <= 2^r - 1; got n={n_int}, r={r_int}")
    # Special canonical case: (n=15, r=4) returns the verified punctured RM(1,4)* factory!
    if n_int == 15 and r_int == 4:
        rm = reed_muller_15_1_3_factory()
        return {
            "n": 15,
            "k": rm["k"],
            "r": 4,
            "d_lower_bound": rm["d_z"],
            "d_x": rm["d_x"],
            "d_z": rm["d_z"],
            "gamma": rm["gamma"],
            "classical_distance_ge_3": True,
            "triorthogonal": rm["triorthogonal"],
            "triorthogonality": rm["triorthogonality"],
            "verified": rm["verified"],
            "H": rm["H"],
        }
    rng = np.random.default_rng(seed)
    id_cols = [1 << b for b in range(r_int)]
    pool = [v for v in range(1, 1 << r_int) if v not in id_cols]
    rng.shuffle(pool)
    chosen = id_cols + pool[: n_int - r_int]
    H = np.array([[(val >> b) & 1 for val in chosen] for b in range(r_int)], dtype=np.uint8)
    ver = verify_magic_state_syndromes(H)
    tri = verify_triorthogonal(H)
    k = n_int - r_int
    # A random parity matrix is only a verified magic-state T-factory if it
    # satisfies BOTH distinct-nonzero syndromes AND exact triorthogonality.
    verified_factory = bool(ver["distance_ge_3"] and tri["triorthogonal"])
    return {
        "n": n_int,
        "k": k,
        "r": r_int,
        "d_lower_bound": 3 if ver["distance_ge_3"] else 1,
        "gamma": compute_gamma(n_int, k, 3),
        "classical_distance_ge_3": ver["distance_ge_3"],
        "triorthogonal": tri["triorthogonal"],
        "triorthogonality": tri,
        "verified": verified_factory,
        "note": "" if verified_factory else "classical d>=3 parity matrix only; fails Bravyi-Haah triorthogonality for transversal T",
        "H": H,
    }
