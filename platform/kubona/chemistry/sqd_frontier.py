"""TrimSQD / ExtSQD bounded subspace extensions on top of S-CORE.

Algorithms (clean-room, deterministic):
  * ``base``: diagonalize the recovered determinant subspace directly (same
    physics as S-CORE's per-batch diagonalization, single batch for a clear
    comparison).
  * ``ext`` (ExtSQD): diagonalize the current subspace, compute the first-order
    coupling of every connected external determinant to the ground CI vector
    (``score = |sum_i c_i H_{D,i}|``), add the largest-coupling external
    determinants up to the subspace cap, and repeat.
  * ``trim`` (TrimSQD): start from the full recovered pool (bounded), diagonalize,
    keep the determinants with the largest CI weights ``|c_i|^2`` (plus
    variational re-diagonalization) up to the subspace cap, and repeat.

All methods build the exact Slater-Condon Hamiltonian in the fixed
``(n_alpha, n_beta)`` sector using the shared ``kubona.mitigation.sqd``
integrals. Energies are variational upper bounds within the sampled/recovered
subspace and the active-space model, never hardware claims.
"""

from __future__ import annotations

import itertools
import math
from typing import Any

import numpy as np


def _det_sign_single(mask: int, i: int, j: int) -> float:
    lo, hi = (i, j) if i < j else (j, i)
    between = mask & (((1 << hi) - 1) ^ ((1 << (lo + 1)) - 1))
    return -1.0 if (between.bit_count() & 1) else 1.0


def _connected_determinants(det: tuple[int, int], n_spatial: int, n_alpha: int, n_beta: int) -> list[tuple[int, int]]:
    """Generate all same-spin single/double excitation determinants (nonzero H candidates)."""
    a, b = det
    out: set[tuple[int, int]] = set()

    def excitations(mask: int, n_e: int, n_orb: int) -> list[int]:
        occ = [p for p in range(n_orb) if (mask >> p) & 1]
        virt = [p for p in range(n_orb) if not ((mask >> p) & 1)]
        variants = [mask]
        for o in occ:
            for v in virt:
                variants.append((mask ^ (1 << o)) | (1 << v))
        for o1, o2 in itertools.combinations(occ, 2):
            for v1, v2 in itertools.combinations(virt, 2):
                m = mask
                for o in (o1, o2):
                    m &= ~(1 << o)
                for v in (v1, v2):
                    m |= 1 << v
                variants.append(m)
        return variants

    for na in excitations(a, n_alpha, n_spatial):
        for nb in excitations(b, n_beta, n_spatial):
            if (na, nb) != det:
                out.add((na, nb))
    return sorted(out)


def _recover_pool(
    counts: dict[str, int],
    n_spatial: int,
    n_alpha: int,
    n_beta: int,
    *,
    seed: int = 7,
    max_invalid_draws: int = 16,
) -> tuple[list[tuple[tuple[int, int], float]], int]:
    """Expand raw counts into valid target-sector determinants with S-CORE recovery."""
    from kubona.mitigation.sqd import parse_jw_bitstring, recover_spin_sector

    if not isinstance(counts, dict) or not counts:
        raise ValueError("SQD frontier requires non-empty counts")
    if n_alpha < 0 or n_beta < 0 or n_alpha > n_spatial or n_beta > n_spatial:
        raise ValueError("target spin counts incompatible with n_spatial")
    rng = np.random.default_rng(int(seed))
    total = 0
    valid_weight: dict[tuple[int, int], float] = {}
    occ_a = np.zeros(n_spatial, dtype=float)
    occ_b = np.zeros(n_spatial, dtype=float)
    raw: list[tuple[int, int, int]] = []
    valid_shots = 0
    for bs, c in counts.items():
        cnt = int(c)
        if cnt <= 0:
            continue
        a, b = parse_jw_bitstring(str(bs), n_spatial)
        raw.append((a, b, cnt))
        total += cnt
        if a.bit_count() == n_alpha and b.bit_count() == n_beta:
            valid_shots += cnt
    if total <= 0:
        raise ValueError("counts must contain positive shot counts")
    if valid_shots:
        for a, b, cnt in raw:
            if a.bit_count() == n_alpha and b.bit_count() == n_beta:
                valid_weight[(a, b)] = valid_weight.get((a, b), 0.0) + cnt
                for p in range(n_spatial):
                    if (a >> p) & 1:
                        occ_a[p] += cnt
                    if (b >> p) & 1:
                        occ_b[p] += cnt
        occ_a /= valid_shots
        occ_b /= valid_shots
    else:
        for p in range(min(n_alpha, n_spatial)):
            occ_a[p] = 0.9
        for p in range(min(n_beta, n_spatial)):
            occ_b[p] = 0.9
    for a, b, cnt in raw:
        if a.bit_count() == n_alpha and b.bit_count() == n_beta:
            continue
        draws = min(max(1, int(max_invalid_draws)), cnt)
        each = cnt / float(draws)
        for _ in range(draws):
            ra = recover_spin_sector(a, n_alpha, n_spatial, occ_a, rng)
            rb = recover_spin_sector(b, n_beta, n_spatial, occ_b, rng)
            valid_weight[(ra, rb)] = valid_weight.get((ra, rb), 0.0) + each
    # Hartree-Fock reference fallback if recovery produced nothing.
    hf = ((1 << n_alpha) - 1, (1 << n_beta) - 1)
    if not valid_weight:
        valid_weight[hf] = float(total)
    ordered = sorted(valid_weight.items(), key=lambda kv: (-kv[1], kv[0]))
    return ordered, int(total)


def _diagonalize(dets: list[tuple[int, int]], h1e: np.ndarray, eri: np.ndarray, e_core: float,
                 n_spatial: int) -> tuple[float, np.ndarray]:
    from kubona.mitigation.sqd import slater_condon_matrix

    mat = slater_condon_matrix(list(dets), h1e, eri, float(e_core), n_spatial)
    vals, vecs = np.linalg.eigh(mat)
    return float(vals[0]), np.asarray(vecs[:, 0], dtype=float)


def run_sqd_frontier(
    counts: dict[str, int],
    h1e: np.ndarray,
    eri: np.ndarray,
    e_core: float,
    n_alpha: int,
    n_beta: int,
    *,
    method: str = "ext",
    max_subspace_dim: int = 64,
    iterations: int = 2,
    seed: int = 7,
) -> dict[str, Any]:
    """Run bounded TrimSQD/ExtSQD subspace selection on recovered determinant pool."""
    n_spatial = int(h1e.shape[0])
    if h1e.shape != (n_spatial, n_spatial) or eri.shape != (n_spatial, n_spatial, n_spatial, n_spatial):
        raise ValueError("h1e / eri shapes incompatible with n_spatial")
    meth = str(method or "ext").strip().lower()
    if meth not in ("base", "ext", "trim"):
        raise ValueError("method must be base, ext, or trim")
    max_dim = int(max_subspace_dim)
    if max_dim < 1 or max_dim > 512:
        raise ValueError("max_subspace_dim must be in [1,512]")
    n_iter = int(iterations)
    if n_iter < 0 or n_iter > 8:
        raise ValueError("iterations must be in [0,8]")
    pool_items, total_shots = _recover_pool(counts, n_spatial, int(n_alpha), int(n_beta),
                                            seed=int(seed))
    # Base subspace: top-total-weight determinants by recovered counts.
    base_dets = [d for d, _ in pool_items[:max_dim]]
    base_energy, base_c = _diagonalize(base_dets, h1e, eri, e_core, n_spatial)
    history: list[dict[str, Any]] = []

    if meth == "base":
        return {
            "ok": True, "method": "SQD-base", "energy": float(base_energy),
            "base_energy": float(base_energy), "subspace_dim": len(base_dets),
            "pool_size": len(pool_items), "total_shots": total_shots,
            "variational_upper_bound": True, "history": history,
            "determinants": [{"alpha": int(a), "beta": int(b)} for a, b in base_dets],
        }

    current_dets = list(base_dets)
    current_energy = float(base_energy)
    current_c = list(base_c)
    for it in range(max(1, n_iter)):
        if meth == "ext":
            # First-order coupling score of connected external determinants to current CI vector.
            existing = set(current_dets)
            scores: dict[tuple[int, int], float] = {}
            from kubona.mitigation.sqd import slater_condon_matrix
            # Precompute H among existing once.
            h_cur = slater_condon_matrix(current_dets, h1e, eri, float(e_core), n_spatial)
            for det_i, coeff in zip(current_dets, current_c):
                if abs(float(coeff)) < 1e-12:
                    continue
                for ext in _connected_determinants(det_i, n_spatial, int(n_alpha), int(n_beta)):
                    if ext in existing:
                        continue
                    pair = slater_condon_matrix([det_i, ext], h1e, eri, float(e_core), n_spatial)
                    h_ie = abs(float(pair[0, 1]))
                    if h_ie <= 1e-12:
                        continue
                    scores[ext] = scores.get(ext, 0.0) + abs(float(coeff)) * h_ie
            # Fill remaining slots by highest weight from pool not already present.
            room = max(0, max_dim - len(current_dets))
            ranked_ext = sorted(scores.items(), key=lambda kv: (-kv[1], kv[0]))[:room]
            added = [d for d, _ in ranked_ext]
            if not added:
                # Try base pool fill for deterministic completion.
                for d, _ in pool_items:
                    if d not in existing and room > 0:
                        added.append(d); existing.add(d); room -= 1
                        if room == 0:
                            break
            if not added:
                break
            current_dets = current_dets + added
            cur_h = slater_condon_matrix(current_dets, h1e, eri, float(e_core), n_spatial)
            vals, vecs = np.linalg.eigh(cur_h)
            current_energy = float(vals[0])
            current_c = list(np.asarray(vecs[:, 0], dtype=float))
            history.append({
                "iteration": it + 1, "method": "ext", "added": len(added),
                "subspace_dim": len(current_dets), "energy": current_energy,
                "max_added_coupling": float(ranked_ext[0][1]) if ranked_ext else 0.0,
            })
            if len(current_dets) >= max_dim:
                break
        else:  # trim
            from kubona.mitigation.sqd import slater_condon_matrix
            # Candidate pool is bounded to max_dim * 2 (or full pool), with existing determinants first.
            pool_order = list(current_dets)
            seen = set(pool_order)
            for d, _ in pool_items:
                if d not in seen:
                    pool_order.append(d); seen.add(d)
                if len(pool_order) >= max_dim * 2:
                    break
            pool_h = slater_condon_matrix(pool_order, h1e, eri, float(e_core), n_spatial)
            vals, vecs = np.linalg.eigh(pool_h)
            c_full = np.asarray(vecs[:, 0], dtype=float)
            weights = sorted(((float(c_full[i] ** 2), i) for i in range(len(pool_order))),
                             key=lambda x: (-x[0], x[1]))
            keep_idx = sorted(idx for _, idx in weights[:max_dim])
            keep_dets = [pool_order[i] for i in keep_idx]
            keep_h = slater_condon_matrix(keep_dets, h1e, eri, float(e_core), n_spatial)
            vals2, vecs2 = np.linalg.eigh(keep_h)
            new_energy = float(vals2[0])
            history.append({
                "iteration": it + 1, "method": "trim", "pool_dim": len(pool_order),
                "kept": len(keep_dets), "energy": new_energy,
                "ground_weight_kept": float(sum(w for w, _ in weights[:max_dim])),
            })
            current_dets = keep_dets
            current_energy = new_energy
            current_c = list(np.asarray(vecs2[:, 0], dtype=float))
            if len(current_dets) <= max_dim:
                break
    return {
        "ok": True,
        "method": f"SQD-{'ExtSQD' if meth == 'ext' else 'TrimSQD'}",
        "energy": float(current_energy),
        "base_energy": float(base_energy),
        "improvement_over_base_hartree": float(base_energy - current_energy),
        "subspace_dim": len(current_dets),
        "pool_size": len(pool_items),
        "total_shots": total_shots,
        "variational_upper_bound": True,
        "history": history,
        "determinants": [{"alpha": int(a), "beta": int(b)} for a, b in current_dets],
    }


__all__ = ["run_sqd_frontier"]
