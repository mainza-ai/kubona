"""Bivariate Bicycle (BB) and CSS quantum LDPC code constructors.

Implements exact cyclic-shift matrix algebra over F2[x, y] / (x^l - 1, y^m - 1)
matching Bravyi et al. (Nature 2024) and qiskit-community/qcode-discovery
(Apache-2.0), plus direct-sum and qubit-relabeling helpers for red-team gates.
"""

from __future__ import annotations
from kubona.crypto import hash_sha256_hex


from dataclasses import dataclass
from typing import Any, Sequence, Tuple

import numpy as np

from kubona.qec.gf2 import css_validate


def _shift_matrix(size: int, power: int) -> np.ndarray:
    """Cyclic permutation matrix S^power of shape (size, size) over GF(2)."""
    p = power % size
    mat = np.zeros((size, size), dtype=np.uint8)
    for i in range(size):
        mat[i, (i + p) % size] = 1
    return mat


def _poly_matrix(ell: int, m: int, terms: Sequence[Tuple[int, int]]) -> np.ndarray:
    """Evaluate sum_{(a, b)} (S_ell^a kron S_m^b) mod 2."""
    n_half = ell * m
    acc = np.zeros((n_half, n_half), dtype=np.uint8)
    for a, b in terms:
        sa = _shift_matrix(ell, int(a))
        sb = _shift_matrix(m, int(b))
        acc ^= np.kron(sa, sb).astype(np.uint8)
    return acc


def build_bb_code(
    ell: int,
    m: int,
    a_terms: Sequence[Tuple[int, int]],
    b_terms: Sequence[Tuple[int, int]],
) -> Tuple[np.ndarray, np.ndarray]:
    """Construct CSS check matrices (Hx, Hz) for a Bivariate Bicycle code.

    Hx = [A | B], Hz = [B^T | A^T], with n = 2 * ell * m physical qubits.
    """
    if ell < 1 or m < 1:
        raise ValueError(f"ell and m must be positive integers, got ({ell}, {m})")
    if not a_terms or not b_terms:
        raise ValueError("a_terms and b_terms must be non-empty")
    A = _poly_matrix(ell, m, a_terms)
    B = _poly_matrix(ell, m, b_terms)
    Hx = np.hstack([A, B]).astype(np.uint8)
    Hz = np.hstack([B.T, A.T]).astype(np.uint8)
    return css_validate(Hx, Hz)


def build_weight5_bb_code(
    ell: int,
    m: int,
    a_terms: Sequence[Tuple[int, int]],
    b_terms: Sequence[Tuple[int, int]],
) -> Tuple[np.ndarray, np.ndarray]:
    """Construct a weight-5 CSS Bivariate Bicycle code (arXiv:2610.06623).

    Enforces ``len(unique(a_terms)) + len(unique(b_terms)) == 5`` (typically 3+2 or 2+3).
    """
    a_u = sorted({(int(a) % ell, int(b) % m) for a, b in a_terms})
    b_u = sorted({(int(a) % ell, int(b) % m) for a, b in b_terms})
    if len(a_u) + len(b_u) != 5:
        raise ValueError(f"weight-5 BB code requires |A|+|B|==5 distinct terms, got {len(a_u)}+{len(b_u)}")
    return build_bb_code(ell, m, a_u, b_u)


def build_pbb_code(
    ell: int,
    m: int,
    a_terms: Sequence[Tuple[int, int]],
    b_terms: Sequence[Tuple[int, int]],
    c_terms: Sequence[Tuple[int, int]] | None = None,
) -> dict[str, Any]:
    """Construct a (potentially non-CSS) Perturbed Bivariate Bicycle (PBB) stabilizer code.

    Standard CSS BB has X-block ``[A | B]`` and Z-block ``[B^T | A^T]``.
    A symplectic perturbation ``C`` (a symmetric bivariate polynomial ``C == C^T``
    or paired block ``[A, B | C, 0]`` with ``A C^T + C A^T = 0 mod 2``) produces a
    genuine non-CSS stabilizer matrix ``H = [Hx_full | Hz_full]`` satisfying the
    symplectic inner-product condition ``Hx_full @ Hz_full.T + Hz_full @ Hx_full.T == 0 mod 2``.

    Returns dict with ``Hx_full``, ``Hz_full``, ``n``, ``k``, ``is_css``, ``symplectic_valid``.
    """
    from kubona.qec.gf2 import gf2_rank

    A = _poly_matrix(ell, m, a_terms)
    B = _poly_matrix(ell, m, b_terms)
    n_half = ell * m
    n = 2 * n_half
    Z0 = np.zeros((n_half, n_half), dtype=np.uint8)

    if not c_terms:
        Hx_css, Hz_css = build_bb_code(ell, m, a_terms, b_terms)
        Hx_full = np.vstack([Hx_css, np.zeros_like(Hz_css)]).astype(np.uint8)
        Hz_full = np.vstack([np.zeros_like(Hx_css), Hz_css]).astype(np.uint8)
        is_css = True
        local_s_equivalent = False
    else:
        # Attempt genuine non-local symmetric perturbation first (Row 1: X=[A|B],
        # Z=[C|0]; Row 2: X=[0|0], Z=[B^T|A^T]) when A C^T + C A^T = 0 mod 2 and
        # C != 0. Fall back to local phase-gate S conjugation on support of
        # c_terms (flagging local_s_equivalent=True honestly so callers never
        # mistake a local Clifford image for a non-local non-CSS code).
        C = _poly_matrix(ell, m, c_terms)
        Hx_css = np.hstack([A, B]).astype(np.uint8)
        Hz_css = np.hstack([B.T, A.T]).astype(np.uint8)
        Hx_full = np.vstack([Hx_css, np.zeros_like(Hz_css)]).astype(np.uint8)
        Hz_full = np.vstack([np.zeros_like(Hx_css), Hz_css]).astype(np.uint8)
        # Check whether C is symmetric (C == C^T) and commutes with A on block 0:
        if np.any(C) and np.all(((A @ C.T + C @ A.T) % 2) == 0):
            Hz_full[:n_half, :n_half] = C.astype(np.uint8)
            local_s_equivalent = False
        else:
            s_mask = np.zeros(n, dtype=np.uint8)
            for a, b in c_terms:
                idx = (int(a) % ell) * m + (int(b) % m)
                s_mask[idx] = 1
            Hz_from_x = (Hx_css * s_mask[np.newaxis, :]).astype(np.uint8)
            Hz_full[:n_half, :] = Hz_from_x
            local_s_equivalent = bool(np.any(Hz_from_x))
        is_css = not bool(np.any(Hx_full & Hz_full))

    symp = ((Hx_full.astype(np.int32) @ Hz_full.T.astype(np.int32)) + (Hz_full.astype(np.int32) @ Hx_full.T.astype(np.int32))) % 2
    if np.any(symp):
        raise ValueError("PBB stabilizer matrix violates symplectic commutation")
    H_symp = np.hstack([Hx_full, Hz_full]).astype(np.uint8)
    k = int(n - gf2_rank(H_symp))
    symp_hash = hash_sha256_hex(
        np.ascontiguousarray(H_symp, dtype=np.uint8).tobytes()
        + f"|n={n}|k={k}|css={int(is_css)}".encode("utf-8")
    )
    return {
        "Hx_full": Hx_full,
        "Hz_full": Hz_full,
        "n": n,
        "k": k,
        "is_css": is_css,
        "local_s_equivalent": local_s_equivalent,
        "symplectic_valid": True,
        "symplectic_fingerprint": symp_hash,
        "max_weight": int(np.max(np.sum((Hx_full | Hz_full), axis=1))),
    }


def build_hgp_code(h1: np.ndarray, h2: np.ndarray | None = None) -> Tuple[np.ndarray, np.ndarray]:
    """Construct a Tillich-Zemor Hypergraph Product (HGP) CSS code from classical parity matrices.

    Given H1 (r1 x n1) and H2 (r2 x n2) over GF(2):
      Hx = [H1 kron I_n2 | I_r1 kron H2^T]
      Hz = [I_n1 kron H2 | H1^T kron I_r2]
      n  = n1*n2 + r1*r2
    """
    H1 = (np.asarray(h1, dtype=np.uint8) % 2)
    H2 = H1.copy() if h2 is None else (np.asarray(h2, dtype=np.uint8) % 2)
    if H1.ndim != 2 or H2.ndim != 2:
        raise ValueError("H1 and H2 must be 2D binary matrices")
    r1, n1 = H1.shape
    r2, n2 = H2.shape
    I_n1 = np.eye(n1, dtype=np.uint8)
    I_n2 = np.eye(n2, dtype=np.uint8)
    I_r1 = np.eye(r1, dtype=np.uint8)
    I_r2 = np.eye(r2, dtype=np.uint8)

    Hx = np.hstack([np.kron(H1, I_n2), np.kron(I_r1, H2.T)]).astype(np.uint8)
    Hz = np.hstack([np.kron(I_n1, H2), np.kron(H1.T, I_r2)]).astype(np.uint8)
    return css_validate(Hx, Hz)


def _lift_protograph(lift_size: int, base: Sequence[Sequence[Sequence[int] | int | None]]) -> np.ndarray:
    """Lift a protograph matrix over F2[C_L] into a binary matrix over GF(2)."""
    if lift_size < 1:
        raise ValueError(f"lift_size must be >= 1, got {lift_size}")
    rows = len(base)
    cols = len(base[0]) if rows > 0 else 0
    out = np.zeros((rows * lift_size, cols * lift_size), dtype=np.uint8)
    for i in range(rows):
        for j in range(cols):
            cell = base[i][j]
            if cell is None:
                continue
            exps = [int(cell)] if isinstance(cell, int) else [int(e) for e in cell]
            blk = np.zeros((lift_size, lift_size), dtype=np.uint8)
            for e in exps:
                blk ^= _shift_matrix(lift_size, e)
            out[i * lift_size : (i + 1) * lift_size, j * lift_size : (j + 1) * lift_size] = blk
    return out


def build_lifted_product_code(
    lift_size: int,
    base_a: Sequence[Sequence[Sequence[int] | int | None]],
    base_b: Sequence[Sequence[Sequence[int] | int | None]] | None = None,
) -> Tuple[np.ndarray, np.ndarray]:
    """Construct a Quasi-Cyclic Lifted Product (Panteleev-Kalachev) CSS code over F2[C_L].

    For commuting group-algebra protographs A (ra x na) and B (rb x nb) over F2[C_L]:
      Hx = [A kron_L I_nb | I_ra kron_L B^T]
      Hz = [I_na kron_L B | A^T kron_L I_rb]
    where ``kron_L`` multiplies circulant blocks in F2[C_L] (abbreviated via cyclic shifts).
    """
    A_proto = [list(row) for row in base_a]
    B_proto = A_proto if base_b is None else [list(row) for row in base_b]
    ra, na = len(A_proto), len(A_proto[0])
    rb, nb = len(B_proto), len(B_proto[0])

    def _cell_mat(cell: Sequence[int] | int | None, transpose: bool = False) -> np.ndarray:
        blk = np.zeros((lift_size, lift_size), dtype=np.uint8)
        if cell is None:
            return blk
        exps = [int(cell)] if isinstance(cell, int) else [int(e) for e in cell]
        for e in exps:
            blk ^= _shift_matrix(lift_size, -e if transpose else e)
        return blk

    n_left = na * nb * lift_size
    n_right = ra * rb * lift_size
    n_total = n_left + n_right

    Hx = np.zeros((ra * nb * lift_size, n_total), dtype=np.uint8)
    for ia in range(ra):
        for jb in range(nb):
            row0 = (ia * nb + jb) * lift_size
            for ja in range(na):
                col0 = (ja * nb + jb) * lift_size
                Hx[row0 : row0 + lift_size, col0 : col0 + lift_size] ^= _cell_mat(A_proto[ia][ja])
            for ib in range(rb):
                col0 = n_left + (ia * rb + ib) * lift_size
                Hx[row0 : row0 + lift_size, col0 : col0 + lift_size] ^= _cell_mat(B_proto[ib][jb], transpose=True)

    Hz = np.zeros((na * rb * lift_size, n_total), dtype=np.uint8)
    for ja in range(na):
        for ib in range(rb):
            row0 = (ja * rb + ib) * lift_size
            for jb in range(nb):
                col0 = (ja * nb + jb) * lift_size
                Hz[row0 : row0 + lift_size, col0 : col0 + lift_size] ^= _cell_mat(B_proto[ib][jb])
            for ia in range(ra):
                col0 = n_left + (ia * rb + ib) * lift_size
                Hz[row0 : row0 + lift_size, col0 : col0 + lift_size] ^= _cell_mat(A_proto[ia][ja], transpose=True)

    return css_validate(Hx, Hz)


def build_rotated_surface_code(distance: int) -> Tuple[np.ndarray, np.ndarray]:
    """Construct exact parity-check matrices (Hx, Hz) for the [[d^2, 1, d]] rotated surface code."""
    d = int(distance)
    if d < 3 or d % 2 == 0:
        raise ValueError(f"rotated surface code distance must be odd >= 3, got {d}")
    n = d * d

    def q(r: int, c: int) -> int:
        return r * d + c

    x_rows: list[np.ndarray] = []
    z_rows: list[np.ndarray] = []

    # Interior weight-4 plaquettes: checkerboard parity (r + c) % 2
    for r in range(d - 1):
        for c in range(d - 1):
            row = np.zeros(n, dtype=np.uint8)
            for rr, cc in ((r, c), (r, c + 1), (r + 1, c), (r + 1, c + 1)):
                row[q(rr, cc)] = 1
            if (r + c) % 2 == 0:
                x_rows.append(row)
            else:
                z_rows.append(row)

    # Top and bottom boundary weight-2 X-checks
    for c in range(0, d - 1, 2):
        row_top = np.zeros(n, dtype=np.uint8)
        row_top[q(0, c + 1)] = 1
        row_top[q(0, c + 2) if c + 2 < d else q(0, c)] = 1
        if c + 2 < d:
            x_rows.append(row_top)
        row_bot = np.zeros(n, dtype=np.uint8)
        row_bot[q(d - 1, c)] = 1
        row_bot[q(d - 1, c + 1)] = 1
        x_rows.append(row_bot)

    # Left and right boundary weight-2 Z-checks
    for r in range(0, d - 1, 2):
        row_left = np.zeros(n, dtype=np.uint8)
        row_left[q(r, 0)] = 1
        row_left[q(r + 1, 0)] = 1
        z_rows.append(row_left)
        if r + 2 < d:
            row_right = np.zeros(n, dtype=np.uint8)
            row_right[q(r + 1, d - 1)] = 1
            row_right[q(r + 2, d - 1)] = 1
            z_rows.append(row_right)

    Hx = np.vstack(x_rows).astype(np.uint8)
    Hz = np.vstack(z_rows).astype(np.uint8)
    return css_validate(Hx, Hz)


def build_color_code_666(distance: int = 3) -> Tuple[np.ndarray, np.ndarray]:
    """Construct self-dual triangular 6.6.6 color code parity matrices for any odd distance >= 3."""
    d = int(distance)
    if d < 3 or d % 2 == 0:
        raise ValueError(f"color code distance must be an odd integer >= 3, got {d}")
    if d == 3:
        H = np.array(
            [
                [1, 0, 1, 0, 1, 0, 1],
                [0, 1, 1, 0, 0, 1, 1],
                [0, 0, 0, 1, 1, 1, 1],
            ],
            dtype=np.uint8,
        )
        return css_validate(H, H)
    import stim

    circ = stim.Circuit.generated("color_code:memory_xyz", distance=d, rounds=2).flattened()
    cx_map: dict[int, set[int]] = {}
    for inst in circ:
        if inst.name == "CX":
            ts = [t.value for t in inst.targets_copy()]
            for ctrl, tgt in zip(ts[0::2], ts[1::2]):
                cx_map.setdefault(tgt, set()).add(ctrl)
        elif inst.name in ("M", "MR", "MX", "MY", "MZ") and cx_map:
            break
    ancs = sorted(cx_map.keys())
    data_qs = sorted({q for s in cx_map.values() for q in s})
    qidx = {q: i for i, q in enumerate(data_qs)}
    H = np.zeros((len(ancs), len(data_qs)), dtype=np.uint8)
    for r, a in enumerate(ancs):
        for q in cx_map[a]:
            H[r, qidx[q]] = 1
    return css_validate(H, H)


def direct_sum_css(
    hx1: np.ndarray,
    hz1: np.ndarray,
    hx2: np.ndarray,
    hz2: np.ndarray,
) -> Tuple[np.ndarray, np.ndarray]:
    """Construct the block-diagonal direct sum of two CSS codes."""
    Hx1, Hz1 = css_validate(hx1, hz1)
    Hx2, Hz2 = css_validate(hx2, hz2)
    rx1, n1 = Hx1.shape
    rx2, n2 = Hx2.shape
    rz1, _ = Hz1.shape
    rz2, _ = Hz2.shape
    Hx = np.zeros((rx1 + rx2, n1 + n2), dtype=np.uint8)
    Hx[:rx1, :n1] = Hx1
    Hx[rx1:, n1:] = Hx2
    Hz = np.zeros((rz1 + rz2, n1 + n2), dtype=np.uint8)
    Hz[:rz1, :n1] = Hz1
    Hz[rz1:, n1:] = Hz2
    return css_validate(Hx, Hz)


def relabel_qubits_css(
    hx: np.ndarray,
    hz: np.ndarray,
    perm: Sequence[int],
) -> Tuple[np.ndarray, np.ndarray]:
    """Return a qubit-relabelled copy of (Hx, Hz)."""
    Hx, Hz = css_validate(hx, hz)
    p = list(perm)
    if len(p) != Hx.shape[1] or sorted(p) != list(range(Hx.shape[1])):
        raise ValueError("perm must be a permutation of range(n)")
    return Hx[:, p].copy(), Hz[:, p].copy()


@dataclass(frozen=True)
class BBCodeSpec:
    name: str
    ell: int
    m: int
    a_terms: Tuple[Tuple[int, int], ...]
    b_terms: Tuple[Tuple[int, int], ...]
    n: int
    k: int
    d: int
    source: str


# Published Bravyi et al. (Nature 2024) Bivariate Bicycle table fixtures.
KNOWN_BB_SPECS: Tuple[BBCodeSpec, ...] = (
    BBCodeSpec(
        name="bravyi2024_bb_72_12_6",
        ell=6,
        m=6,
        a_terms=((3, 0), (0, 1), (0, 2)),
        b_terms=((0, 3), (1, 0), (2, 0)),
        n=72,
        k=12,
        d=6,
        source="Bravyi et al., Nature 627 (2024)",
    ),
    BBCodeSpec(
        name="bravyi2024_bb_90_8_10",
        ell=15,
        m=3,
        a_terms=((9, 0), (0, 1), (0, 2)),
        b_terms=((0, 0), (2, 0), (7, 0)),
        n=90,
        k=8,
        d=10,
        source="Bravyi et al., Nature 627 (2024)",
    ),
    BBCodeSpec(
        name="bravyi2024_bb_108_8_10",
        ell=9,
        m=6,
        a_terms=((3, 0), (0, 1), (0, 2)),
        b_terms=((0, 3), (1, 0), (2, 0)),
        n=108,
        k=8,
        d=10,
        source="Bravyi et al., Nature 627 (2024)",
    ),
    BBCodeSpec(
        name="bravyi2024_gross_144_12_12",
        ell=12,
        m=6,
        a_terms=((3, 0), (0, 1), (0, 2)),
        b_terms=((0, 3), (1, 0), (2, 0)),
        n=144,
        k=12,
        d=12,
        source="Bravyi et al., Nature 627 (2024)",
    ),
    BBCodeSpec(
        name="bravyi2024_bb_288_12_18",
        ell=12,
        m=12,
        a_terms=((3, 0), (0, 2), (0, 7)),
        b_terms=((0, 3), (1, 0), (2, 0)),
        n=288,
        k=12,
        d=18,
        source="Bravyi et al., Nature 627 (2024)",
    ),
)
