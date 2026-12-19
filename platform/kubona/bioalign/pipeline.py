"""Governed bio-align experiment pipeline.

This module is the bridge-side implementation behind the ``bio_align``
experiment kind. It validates bounded inline PDB/mmCIF inputs, performs real
C-alpha structural alignment/search, and returns an ``experiment-result-v1``
envelope whose epistemic fields fail closed: a computational alignment is
never a claim of experimental validation or discovery.
"""

from __future__ import annotations

import math
from typing import Any

from kubona.crypto import hash_sha256_hex

from .align import AlignmentResult, align_chains
from .structure import (
    BioAlignError,
    Chain,
    MAX_STRUCTURE_BYTES,
    Structure,
    apply_confidence_mask,
    parse_structure,
)

ALGORITHM_NAME = "kubona-bioalign-tmalign-style"
ALGORITHM_VERSION = "1.0.0"
RESULT_VERSION = "experiment-result-v1"
MAX_TARGETS = 8
MAX_TOTAL_STRUCTURE_BYTES = 2 * 1024 * 1024
MAX_TOP_K = 50


def _require_positive_int(value: Any, name: str, *, lo: int, hi: int) -> int:
    if isinstance(value, bool) or not isinstance(value, (int, float)):
        raise BioAlignError(f"{name} must be an integer in [{lo}, {hi}]")
    if not math.isfinite(float(value)) or float(value) != int(value):
        raise BioAlignError(f"{name} must be an integer in [{lo}, {hi}]")
    out = int(value)
    if out < lo or out > hi:
        raise BioAlignError(f"{name} must be an integer in [{lo}, {hi}]")
    return out


def _normalize_structure_entry(raw: Any, name: str, default_id: str) -> dict[str, Any]:
    if not isinstance(raw, dict):
        raise BioAlignError(f"{name} must be an object with data, format, and optional chain")
    data = raw.get("data")
    if not isinstance(data, str) or not data.strip():
        raise BioAlignError(f"{name}.data must be non-empty PDB or mmCIF text")
    data_bytes = len(data.encode("utf-8"))
    if data_bytes > MAX_STRUCTURE_BYTES:
        raise BioAlignError(
            f"{name}.data is {data_bytes} bytes; per-structure limit is {MAX_STRUCTURE_BYTES} bytes"
        )
    fmt = raw.get("format", "auto")
    if not isinstance(fmt, str):
        raise BioAlignError(f"{name}.format must be a string")
    fmt_norm = fmt.strip().lower() or "auto"
    if fmt_norm not in {"auto", "pdb", "cif", "mmcif"}:
        raise BioAlignError(f"{name}.format must be one of auto, pdb, cif, mmcif")
    chain = raw.get("chain")
    if chain is not None and not isinstance(chain, str):
        raise BioAlignError(f"{name}.chain must be a string when provided")
    predicted = raw.get("predicted")
    if predicted is not None and not isinstance(predicted, bool):
        raise BioAlignError(f"{name}.predicted must be a boolean when provided")
    ident = raw.get("id", default_id)
    if not isinstance(ident, str) or not ident.strip():
        raise BioAlignError(f"{name}.id must be a non-empty string")
    ident = ident.strip()
    if len(ident) > 128:
        raise BioAlignError(f"{name}.id must be at most 128 characters")
    return {
        "id": ident,
        "data": data,
        "format": fmt_norm,
        "chain": chain.strip() if isinstance(chain, str) and chain.strip() else None,
        "predicted": predicted,
    }


def _resolve_chain(struct: Structure, chain_id: str | None, label: str) -> Chain:
    try:
        return struct.select_chain(chain_id)
    except BioAlignError as exc:
        raise BioAlignError(f"{label}: {exc}") from exc


def _structure_meta(entry: dict[str, Any], struct: Structure, chain: Chain,
                    mask_info: dict[str, Any]) -> dict[str, Any]:
    return {
        "id": entry["id"],
        "format": struct.fmt,
        "chain": chain.chain_id,
        "residues_total": len(chain.residues) + int(mask_info.get("removed_residues", 0)),
        "residues_considered": len(chain.residues),
        "predicted_model": bool(chain.predicted),
        "confidence_mask": mask_info,
        "source_sha256": struct.source_sha256,
        "warnings": list(struct.warnings),
    }


def _adjust_work_budget(n: int, m: int, max_seeds: int, max_iterations: int) -> tuple[int, int]:
    """Bound DP work deterministically so large inputs cannot hang the bridge.

    Work is approximately ``n*m*seeds*iterations``. We cap the product near
    3.2M cells; inputs above the residue limit are refused by the parser.
    The floor is 3 seeds x 3 iterations so a max-size chain pair still stays
    bounded in CPU time.
    """
    product = max(1, n * m)
    budget = 3_200_000
    seeds = max(3, min(int(max_seeds), max(3, budget // max(1, product * max_iterations))))
    iterations = max(3, min(int(max_iterations), max(3, budget // max(1, product * seeds))))
    return seeds, iterations


def _align_pair(query_entry: dict[str, Any], target_entry: dict[str, Any],
                query_chain: Chain, target_chain: Chain, *,
                query_mask: dict[str, Any], target_mask: dict[str, Any],
                include_pairs: bool) -> tuple[dict[str, Any], AlignmentResult]:
    n, m = len(query_chain.residues), len(target_chain.residues)
    seeds, iterations = _adjust_work_budget(n, m, max_seeds=16, max_iterations=12)
    result = align_chains(query_chain, target_chain, max_seeds=seeds, max_iterations=iterations)
    payload = result.as_dict(query_chain, target_chain)
    if not include_pairs:
        payload.pop("pairs", None)
        payload["pairs_available"] = True
    payload["query_id"] = query_entry["id"]
    payload["target_id"] = target_entry["id"]
    payload["query_chain"] = query_chain.chain_id
    payload["target_chain"] = target_chain.chain_id
    payload["query_predicted_model"] = bool(query_chain.predicted)
    payload["target_predicted_model"] = bool(target_chain.predicted)
    payload["query_confidence_masked"] = int(query_mask.get("masked", 0))
    payload["target_confidence_masked"] = int(target_mask.get("masked", 0))
    return payload, result


def run_bio_align(spec: dict[str, Any]) -> dict[str, Any]:
    """Execute the governed ``bio_align`` experiment kind.

    Supported modes:
      - ``align``: align one query chain against exactly one target chain.
      - ``search``: rank one query chain against 1..8 target structures by
        query-normalised TM-score.

    The function raises ``BioAlignError`` on any invalid or unsafe input; it
    never invents a result. The returned envelope always carries
    ``claimable=false`` and ``experimental_validation="not_assessed"``.
    """
    if not isinstance(spec, dict):
        raise BioAlignError("bio_align spec must be a JSON object")
    mode = str(spec.get("mode") or "align").strip().lower()
    if mode not in {"align", "search"}:
        raise BioAlignError("bio_align mode must be 'align' or 'search'")
    mask_enabled = spec.get("mask_low_confidence", True)
    if not isinstance(mask_enabled, bool):
        raise BioAlignError("mask_low_confidence must be a boolean")
    include_pairs = spec.get("include_pairs", False)
    if not isinstance(include_pairs, bool):
        raise BioAlignError("include_pairs must be a boolean")
    top_k = _require_positive_int(spec.get("top_k", 10), "top_k", lo=1, hi=MAX_TOP_K)

    query_entry = _normalize_structure_entry(spec.get("query"), "query", "query")
    raw_targets: list[Any]
    if "targets" in spec and spec.get("targets") is not None:
        if not isinstance(spec.get("targets"), list):
            raise BioAlignError("targets must be a list of structure objects")
        raw_targets = list(spec.get("targets"))  # type: ignore[arg-type]
    elif spec.get("target") is not None:
        raw_targets = [spec.get("target")]
    else:
        raw_targets = []
    if not raw_targets:
        raise BioAlignError("bio_align requires target (align) or non-empty targets (search)")
    if len(raw_targets) > MAX_TARGETS:
        raise BioAlignError(f"bio_align accepts at most {MAX_TARGETS} targets per run")
    if mode == "align" and len(raw_targets) != 1:
        raise BioAlignError("bio_align mode 'align' requires exactly one target; use mode 'search' for multiple")
    target_entries = [
        _normalize_structure_entry(raw, f"targets[{i}]", f"target-{i + 1}")
        for i, raw in enumerate(raw_targets)
    ]
    total_bytes = len(query_entry["data"].encode("utf-8")) + sum(
        len(t["data"].encode("utf-8")) for t in target_entries
    )
    if total_bytes > MAX_TOTAL_STRUCTURE_BYTES:
        raise BioAlignError(
            f"total structure payload is {total_bytes} bytes; limit is {MAX_TOTAL_STRUCTURE_BYTES} bytes"
        )
    ids = [query_entry["id"]] + [t["id"] for t in target_entries]
    if len(set(ids)) != len(ids):
        raise BioAlignError("structure ids must be unique across query and targets")

    query_struct = parse_structure(
        query_entry["data"], query_entry["format"], predicted=query_entry["predicted"]
    )
    query_chain_full = _resolve_chain(query_struct, query_entry["chain"], "query")
    query_chain, query_mask = apply_confidence_mask(query_chain_full, enabled=mask_enabled)

    target_structs: list[tuple[dict[str, Any], Structure, Chain, dict[str, Any]]] = []
    for entry in target_entries:
        struct = parse_structure(entry["data"], entry["format"], predicted=entry["predicted"])
        full_chain = _resolve_chain(struct, entry["chain"], f"target {entry['id']!r}")
        chain, mask_info = apply_confidence_mask(full_chain, enabled=mask_enabled)
        target_structs.append((entry, struct, chain, mask_info))

    hits: list[dict[str, Any]] = []
    for entry, _struct, target_chain, target_mask in target_structs:
        hit, _res = _align_pair(
            query_entry, entry, query_chain, target_chain,
            query_mask=query_mask, target_mask=target_mask,
            include_pairs=include_pairs,
        )
        hits.append(hit)
    hits.sort(key=lambda h: (-float(h["tm_score"]), float(h["rmsd"]), str(h["target_id"])))
    if mode == "align":
        chosen = hits[:1]
    else:
        chosen = hits[:top_k]
    for rank, hit in enumerate(chosen, start=1):
        hit["rank"] = rank

    digest_parts = [query_entry["data"].encode("utf-8")]
    for entry in target_entries:
        digest_parts.append(b"\0")
        digest_parts.append(entry["data"].encode("utf-8"))
    input_sha256 = hash_sha256_hex(b"".join(digest_parts))

    query_meta = _structure_meta(query_entry, query_struct, query_chain, query_mask)
    target_metas = [
        _structure_meta(entry, struct, chain, mask_info)
        for entry, struct, chain, mask_info in target_structs
    ]
    limitations = [
        "Computational structural similarity only; experimental validation is not assessed and no discovery is claimed.",
        "C-alpha structural alignment heuristic (TM-align-style) with deterministic output; not a byte-for-byte implementation of via-align.",
        "No calibrated Z-score or statistical significance; search ranks hits by TM-score without a homology cutoff.",
        "Low-confidence pLDDT masking for predicted models follows a documented Viterbi heuristic; inspect confidence metadata.",
        "Maximum 8 targets, 600 residues per chain, and 512 KiB per structure per governed run.",
    ]
    result = {
        "result_version": RESULT_VERSION,
        "success": True,
        "kind": "bio_align",
        "mode": mode,
        "algorithm": {
            "name": ALGORITHM_NAME,
            "version": ALGORITHM_VERSION,
            "deterministic": True,
            "z_score": None,
            "z_score_note": "via-align's fitted log-odds/Z-score engine is not reproduced; no Z-score is claimed.",
            "tm_d0_formula": "1.24 * cbrt(L-15) - 1.8 for L>21 else 0.5 (Zhang & Skolnick 2004)",
            "tm_score_normalization": "query",
        },
        "evidence_class": "computational_structure_alignment",
        "experimental_validation": "not_assessed",
        "claimable": False,
        "measured": False,
        "hardware": False,
        "discovery_claim": False,
        "epistemic_note": (
            "A structure-similarity hit is a computational lead, not an experimentally confirmed "
            "discovery. Kubona refuses to promote this result to a claimable experimental finding."
        ),
        "query": query_meta,
        "targets": target_metas,
        "hits": chosen,
        "best": chosen[0],
        "hit_count_total": len(hits),
        "top_k": top_k if mode == "search" else 1,
        "input_sha256": input_sha256,
        "limitations": limitations,
    }
    return result
