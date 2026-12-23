"""AlphaFold DB / Boltz-2 / AF3 Predicted Aligned Error (PAE) parser and domain segmentation.

Clean-room deterministic parser supporting standard PAE JSON envelopes:
  - AlphaFold DB v4/v6 list form: ``[{"predicted_aligned_error": [[...]]}]``
  - Object form (Boltz-2 / AF3 / ColabFold): ``{"pae": [[...]]}`` or ``{"predicted_aligned_error": [[...]]}``
  - Sparse triple form (AFDB v2): ``[{"residue1": [...], "residue2": [...], "distance": [...]}]``

PAE block-diagonal domain segmentation separates rigid folded domains (low
intra-domain PAE, high pLDDT) from flexible linkers or floating domains whose
relative orientation is uncertain (e.g., TP53 DNA-binding domain vs C-terminal
tetramerization helix).
"""

from __future__ import annotations

import json
import math
from typing import Any

import numpy as np

from .structure import BioAlignError

MAX_PAE_BYTES = 16 * 1024 * 1024


def parse_pae_json(raw: str | dict[str, Any] | list[Any], expected_length: int | None = None) -> np.ndarray:
    """Parse a PAE JSON payload into a finite (N, N) float64 matrix (Å)."""
    if isinstance(raw, str):
        if len(raw.encode("utf-8")) > MAX_PAE_BYTES:
            raise BioAlignError(f"pae_json exceeds the {MAX_PAE_BYTES} byte limit")
        try:
            obj = json.loads(raw)
        except json.JSONDecodeError as exc:
            raise BioAlignError(f"invalid pae_json: {exc}") from exc
    else:
        obj = raw

    if isinstance(obj, list):
        if not obj:
            raise BioAlignError("pae_json list is empty")
        if isinstance(obj[0], dict):
            obj = obj[0]
        elif isinstance(obj[0], list):
            obj = {"pae": obj}
        else:
            raise BioAlignError("unsupported pae_json list format")

    if not isinstance(obj, dict):
        raise BioAlignError("pae_json must decode to an object or list of objects")

    matrix_raw = obj.get("predicted_aligned_error")
    if matrix_raw is None:
        matrix_raw = obj.get("pae")
    if matrix_raw is not None:
        try:
            mat = np.asarray(matrix_raw, dtype=np.float64)
        except (TypeError, ValueError) as exc:
            raise BioAlignError(f"pae_json matrix is not numeric: {exc}") from exc
        if mat.ndim != 2 or mat.shape[0] != mat.shape[1] or mat.shape[0] == 0:
            raise BioAlignError("pae_json matrix must be a non-empty square 2D array")
        if not np.all(np.isfinite(mat)):
            raise BioAlignError("pae_json contains non-finite values")
    elif all(k in obj for k in ("residue1", "residue2", "distance")):
        r1 = obj["residue1"]
        r2 = obj["residue2"]
        dist = obj["distance"]
        if not (isinstance(r1, list) and isinstance(r2, list) and isinstance(dist, list)):
            raise BioAlignError("sparse pae_json residue1/residue2/distance must be lists")
        if not (len(r1) == len(r2) == len(dist)) or not r1:
            raise BioAlignError("sparse pae_json arrays must be non-empty and equal length")
        n = int(max(max(r1), max(r2)))
        if n <= 0 or n > 4096:
            raise BioAlignError(f"sparse pae_json dimension {n} out of bounds")
        mat = np.full((n, n), 30.0, dtype=np.float64)
        for i, j, d in zip(r1, r2, dist):
            ii, jj = int(i) - 1, int(j) - 1
            if 0 <= ii < n and 0 <= jj < n and math.isfinite(float(d)):
                mat[ii, jj] = float(d)
    else:
        raise BioAlignError("pae_json must contain 'predicted_aligned_error', 'pae', or sparse residue1/residue2/distance")

    if expected_length is not None and mat.shape[0] != expected_length:
        raise BioAlignError(
            f"pae_json dimension ({mat.shape[0]}x{mat.shape[0]}) does not match chain length ({expected_length})"
        )
    return mat


def segment_domains_from_pae(
    pae: np.ndarray,
    plddts: list[float | None] | None = None,
    *,
    pae_cutoff: float = 5.0,
    plddt_cutoff: float = 65.0,
    min_domain_length: int = 25,
) -> dict[str, Any]:
    """Deterministically partition a predicted chain into rigid PAE domains.

    Uses symmetrized PAE ``0.5 * (PAE + PAE^T)`` and connected components of
    confident residues (``pLDDT >= plddt_cutoff`` when available) linked by
    ``sym_pae <= pae_cutoff`` with local smoothing across gaps up to 5 residues.
    Returns domain spans, summary statistics, and a downsampled heatmap grid
    (up to 32x32) for interactive browser display.
    """
    n = int(pae.shape[0])
    sym = 0.5 * (pae + pae.T)
    confident = [True] * n
    if plddts and len(plddts) == n:
        confident = [p is None or float(p) >= plddt_cutoff for p in plddts]

    # Build adjacency graph over confident residues with tight PAE coupling.
    # To prevent single spurious linker bridges from fusing independent domains,
    # require tight mutual PAE (<= pae_cutoff) between residues separated by >= 3.
    parent = list(range(n))

    def find(x: int) -> int:
        while parent[x] != x:
            parent[x] = parent[parent[x]]
            x = parent[x]
        return x

    def union(a: int, b: int) -> None:
        ra, rb = find(a), find(b)
        if ra != rb:
            if ra < rb:
                parent[rb] = ra
            else:
                parent[ra] = rb

    # Windowed block-diagonal check: two confident positions i < j belong to the
    # same rigid domain when the local 3-residue neighborhood mean PAE is <= pae_cutoff.
    for i in range(n):
        if not confident[i]:
            continue
        # Link immediate confident neighbors if PAE is tight
        for j in range(i + 1, n):
            if not confident[j]:
                continue
            if sym[i, j] <= pae_cutoff:
                # For non-adjacent residues (|j-i| > 4), verify neighborhood consistency
                if j - i <= 4:
                    union(i, j)
                else:
                    i0, i1 = max(0, i - 1), min(n, i + 2)
                    j0, j1 = max(0, j - 1), min(n, j + 2)
                    if float(np.mean(sym[i0:i1, j0:j1])) <= pae_cutoff:
                        union(i, j)

    comps: dict[int, list[int]] = {}
    for i in range(n):
        if confident[i]:
            comps.setdefault(find(i), []).append(i)

    domains: list[dict[str, Any]] = []
    for indices in comps.values():
        if len(indices) < min_domain_length:
            continue
        idx_arr = np.asarray(indices, dtype=np.int64)
        sub_pae = sym[np.ix_(idx_arr, idx_arr)]
        mean_pae = float(np.mean(sub_pae))
        mean_plddt = (
            float(np.mean([float(plddts[i]) for i in indices if plddts[i] is not None]))
            if plddts and any(plddts[i] is not None for i in indices)
            else None
        )
        # Keep only compact domains whose internal mean PAE is genuinely low
        if mean_pae > pae_cutoff * 2.2:
            continue
        domains.append({
            "start_index": int(indices[0]),
            "end_index": int(indices[-1]),
            "residue_indices": indices,
            "length": len(indices),
            "mean_intra_pae": round(mean_pae, 3),
            "mean_plddt": round(mean_plddt, 2) if mean_plddt is not None else None,
        })

    domains.sort(key=lambda d: (d["start_index"], -d["length"]))
    for k, dom in enumerate(domains, start=1):
        dom["domain_id"] = k

    # Compute inter-domain mean PAE matrix for transparency
    inter_domain_pae: list[dict[str, Any]] = []
    for a in range(len(domains)):
        for b in range(a + 1, len(domains)):
            ia = np.asarray(domains[a]["residue_indices"], dtype=np.int64)
            ib = np.asarray(domains[b]["residue_indices"], dtype=np.int64)
            val = float(np.mean(sym[np.ix_(ia, ib)]))
            inter_domain_pae.append({
                "domain_a": domains[a]["domain_id"],
                "domain_b": domains[b]["domain_id"],
                "mean_inter_pae": round(val, 3),
                "rigidly_coupled": val <= pae_cutoff * 1.6,
            })

    # Downsampled heatmap grid (<= 32x32) for lightweight browser UI rendering
    grid_size = min(n, 32)
    edges = np.linspace(0, n, grid_size + 1, dtype=np.int64)
    heatmap: list[list[float]] = []
    for r in range(grid_size):
        r0, r1 = int(edges[r]), max(int(edges[r]) + 1, int(edges[r + 1]))
        row_vals: list[float] = []
        for c in range(grid_size):
            c0, c1 = int(edges[c]), max(int(edges[c]) + 1, int(edges[c + 1]))
            row_vals.append(round(float(np.mean(sym[r0:r1, c0:c1])), 2))
        heatmap.append(row_vals)

    return {
        "length": n,
        "pae_cutoff_angstrom": pae_cutoff,
        "plddt_cutoff": plddt_cutoff,
        "domain_count": len(domains),
        "domains": domains,
        "inter_domain_pae": inter_domain_pae,
        "heatmap_grid_size": grid_size,
        "heatmap": heatmap,
    }
