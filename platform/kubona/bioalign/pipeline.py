"""Governed bio-align experiment pipeline (v2).

Bridge-side implementation behind the ``bio_align`` experiment kind. Supports:
  - ``align``: pairwise alignment with ``rigid``, ``flexible``, ``circular_permutation``, or ``auto`` mode
  - ``search``: ranked search across 1..64 structures (with 3Di-style geometric k-mer prefilter for >16 targets)
  - ``multimer``: quaternary protein-complex alignment (``mmTM-score`` + per-subunit shift)
  - ``local_motif``: order-independent 3D active-site / catalytic-triad geometric triplet matching
  - ``msta``: progressive Multiple Structure Alignment across 3..16 structures

Also supports multi-chain subunit merging (``chains: ["A","B","C"]``), AlphaFold/Boltz
PAE JSON domain segmentation (``pae_json`` + ``domain_index``), all-atom superposed
PDB export (``include_superposed_pdb``), orthogonal Needleman-Wunsch sequence
alignment (``include_sequence_alignment``), and fail-closed external engine routing
(``via-align`` / ``foldseek`` only when explicitly provisioned inside a hardened sandbox).

Every returned envelope enforces ``claimable=false``, ``measured=false``,
``hardware=false``, ``discovery_claim=false``, and
``experimental_validation="not_assessed"``.
"""

from __future__ import annotations

import base64
import gzip
import math
import os
from typing import Any

from kubona.crypto import hash_sha256_hex

from .align import (
    AlignmentResult,
    align_chains,
    align_local_motif_chains,
    align_msta_chains,
    align_multimer_structures,
    align_sequences_nw,
    prefilter_targets_3di,
    tokenize_3di_style,
)
from .pae import parse_pae_json, segment_domains_from_pae
from .rust_bridge import find_bioalign_rust_binary
from .structure import (
    BioAlignError,
    Chain,
    MAX_STRUCTURE_BYTES,
    Structure,
    apply_confidence_mask,
    export_superposed_pdb,
    parse_structure,
)

ALGORITHM_NAME = "kubona-bioalign-tmalign-style"
ALGORITHM_VERSION = "2.0.0"
RESULT_VERSION = "experiment-result-v1"
MAX_TARGETS = 64
MAX_TOTAL_STRUCTURE_BYTES = 32 * 1024 * 1024
MAX_TOP_K = 64
VALID_MODES = {"align", "search", "multimer", "local_motif", "msta"}
VALID_ALIGNMENT_MODES = {"rigid", "flexible", "circular_permutation", "auto"}
VALID_ENGINES = {"native", "via-align", "foldseek"}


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
    gzip_b64 = raw.get("gzip_b64")
    if (not isinstance(data, str) or not data.strip()) and isinstance(gzip_b64, str) and gzip_b64.strip():
        try:
            compressed = base64.b64decode(gzip_b64, validate=True)
            if len(compressed) > MAX_STRUCTURE_BYTES:
                raise BioAlignError(f"{name}.gzip_b64 exceeds {MAX_STRUCTURE_BYTES} bytes")
            decompressed = gzip.decompress(compressed)
            if len(decompressed) > MAX_STRUCTURE_BYTES:
                raise BioAlignError(
                    f"{name} decompressed size is {len(decompressed)} bytes; limit is {MAX_STRUCTURE_BYTES} bytes"
                )
            data = decompressed.decode("utf-8", errors="replace")
        except BioAlignError:
            raise
        except Exception as exc:
            raise BioAlignError(f"{name}.gzip_b64 invalid gzip/base64 payload: {exc}") from exc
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
    chains_raw = raw.get("chains")
    chains: list[str] | None = None
    if chains_raw is not None:
        if not isinstance(chains_raw, list) or not all(isinstance(c, str) and c.strip() for c in chains_raw):
            raise BioAlignError(f"{name}.chains must be a list of non-empty chain ID strings")
        chains = [c.strip() for c in chains_raw]
    predicted = raw.get("predicted")
    if predicted is not None and not isinstance(predicted, bool):
        raise BioAlignError(f"{name}.predicted must be a boolean when provided")
    ident = raw.get("id", default_id)
    if not isinstance(ident, str) or not ident.strip():
        raise BioAlignError(f"{name}.id must be a non-empty string")
    ident = ident.strip()
    if len(ident) > 128:
        raise BioAlignError(f"{name}.id must be at most 128 characters")
    domain_index = raw.get("domain_index")
    if domain_index is not None:
        domain_index = _require_positive_int(domain_index, f"{name}.domain_index", lo=1, hi=32)
    return {
        "id": ident,
        "data": data,
        "format": fmt_norm,
        "chain": chain.strip() if isinstance(chain, str) and chain.strip() else None,
        "chains": chains,
        "predicted": predicted,
        "pae_json": raw.get("pae_json"),
        "domain_index": domain_index,
    }


def _resolve_chain(struct: Structure, entry: dict[str, Any], label: str) -> Chain:
    try:
        return struct.select_chains(entry.get("chains"), entry.get("chain"))
    except BioAlignError as exc:
        raise BioAlignError(f"{label}: {exc}") from exc


def _apply_pae_domain(chain: Chain, entry: dict[str, Any]) -> tuple[Chain, dict[str, Any] | None]:
    raw_pae = entry.get("pae_json")
    if raw_pae is None:
        return chain, None
    pae_mat = parse_pae_json(raw_pae, expected_length=len(chain.residues))
    seg = segment_domains_from_pae(pae_mat, chain.plddts())
    dom_idx = entry.get("domain_index")
    selected_dom: dict[str, Any] | None = None
    if dom_idx is not None and seg["domains"]:
        matches = [d for d in seg["domains"] if d["domain_id"] == dom_idx]
        if not matches:
            raise BioAlignError(
                f"{entry['id']}: requested PAE domain_index={dom_idx} not found (available: 1..{len(seg['domains'])})"
            )
        selected_dom = matches[0]
        indices = selected_dom["residue_indices"]
        kept = [chain.residues[i] for i in indices]
        chain = Chain(
            chain_id=f"{chain.chain_id}[D{dom_idx}]",
            residues=kept,
            predicted=chain.predicted,
            source_format=chain.source_format,
        )
    # Strip full residue_indices arrays from serialized output to keep payload lean
    seg_out = {
        "length": seg["length"],
        "pae_cutoff_angstrom": seg["pae_cutoff_angstrom"],
        "plddt_cutoff": seg["plddt_cutoff"],
        "domain_count": seg["domain_count"],
        "selected_domain_id": dom_idx if selected_dom else None,
        "domains": [
            {
                "domain_id": d["domain_id"],
                "start_index": d["start_index"],
                "end_index": d["end_index"],
                "length": d["length"],
                "mean_intra_pae": d["mean_intra_pae"],
                "mean_plddt": d["mean_plddt"],
            }
            for d in seg["domains"]
        ],
        "inter_domain_pae": seg["inter_domain_pae"],
        "heatmap_grid_size": seg["heatmap_grid_size"],
        "heatmap": seg["heatmap"],
    }
    return chain, seg_out


def _structure_meta(
    entry: dict[str, Any],
    struct: Structure,
    chain: Chain,
    mask_info: dict[str, Any],
    pae_info: dict[str, Any] | None = None,
) -> dict[str, Any]:
    out = {
        "id": entry["id"],
        "format": struct.fmt,
        "chain": chain.chain_id,
        "available_chains": sorted(struct.chains.keys()),
        "residues_total": len(chain.residues) + int(mask_info.get("removed_residues", 0)),
        "residues_considered": len(chain.residues),
        "predicted_model": bool(chain.predicted),
        "confidence_mask": mask_info,
        "source_sha256": struct.source_sha256,
        "warnings": list(struct.warnings),
    }
    if pae_info is not None:
        out["pae_analysis"] = pae_info
    return out


def _adjust_work_budget(n: int, m: int, max_seeds: int, max_iterations: int) -> tuple[int, int]:
    """Bound DP work deterministically; Rust core supports much larger budgets cleanly."""
    product = max(1, n * m)
    budget = 64_000_000 if find_bioalign_rust_binary() else 3_200_000
    seeds = max(4, min(int(max_seeds), max(4, budget // max(1, product * max_iterations))))
    iterations = max(4, min(int(max_iterations), max(4, budget // max(1, product * seeds))))
    return seeds, iterations


def _align_pair(
    query_entry: dict[str, Any],
    target_entry: dict[str, Any],
    query_chain: Chain,
    target_chain: Chain,
    *,
    query_mask: dict[str, Any],
    target_mask: dict[str, Any],
    include_pairs: bool,
    alignment_mode: str,
    include_sequence_alignment: bool,
    include_superposed_pdb: bool,
) -> tuple[dict[str, Any], AlignmentResult]:
    n, m = len(query_chain.residues), len(target_chain.residues)
    seeds, iterations = _adjust_work_budget(n, m, max_seeds=16, max_iterations=12)
    result = align_chains(
        query_chain,
        target_chain,
        max_seeds=seeds,
        max_iterations=iterations,
        alignment_mode=alignment_mode,
    )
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
    if include_sequence_alignment:
        payload["orthogonal_sequence_alignment"] = align_sequences_nw(query_chain.sequence, target_chain.sequence)
    if include_superposed_pdb:
        chain_filter = set(target_entry["chains"]) if target_entry.get("chains") else (
            {target_entry["chain"]} if target_entry.get("chain") else None
        )
        sup_pdb = export_superposed_pdb(
            target_entry["data"],
            target_entry["format"],
            result.rotation,
            result.translation,
            chain_filter=chain_filter,
            title=f"KUBONA BIOALIGN SUPERPOSED {target_entry['id']} ONTO {query_entry['id']}",
        )
        payload["superposed_pdb"] = sup_pdb
        payload["superposed_pdb_sha256"] = hash_sha256_hex(sup_pdb.encode("utf-8"))
    return payload, result


def _check_external_engine(engine: str) -> None:
    if engine == "native":
        return
    if engine == "via-align":
        bin_path = os.environ.get("KUBONA_BIOALIGN_VIA_ALIGN_BIN", "").strip()
        if not bin_path or not os.path.isfile(bin_path):
            raise BioAlignError(
                "external engine 'via-align' is disabled/not provisioned on this host. "
                "Provision pinned anthropics/via-align + mkdssp inside the hardened gVisor sandbox "
                "and configure KUBONA_BIOALIGN_VIA_ALIGN_BIN, or use engine='native'."
            )
        raise BioAlignError(
            "external engine 'via-align' requires sandboxed container dispatch; direct bridge host execution is refused."
        )
    if engine == "foldseek":
        bin_path = os.environ.get("KUBONA_BIOALIGN_FOLDSEEK_BIN", "").strip()
        if not bin_path or not os.path.isfile(bin_path):
            raise BioAlignError(
                "external engine 'foldseek' (GPL-3.0) is disabled/not provisioned on this host. "
                "Provision the isolated Foldseek sandbox container and configure KUBONA_BIOALIGN_FOLDSEEK_BIN, "
                "or use engine='native'."
            )
        raise BioAlignError(
            "external engine 'foldseek' requires isolated container dispatch (GPL-3.0 boundary); direct bridge host execution is refused."
        )


def run_bio_align(spec: dict[str, Any]) -> dict[str, Any]:
    """Execute the governed ``bio_align`` experiment kind."""
    if not isinstance(spec, dict):
        raise BioAlignError("bio_align spec must be a JSON object")
    mode = str(spec.get("mode") or "align").strip().lower()
    if mode not in VALID_MODES:
        raise BioAlignError(f"bio_align mode must be one of {sorted(VALID_MODES)}")
    alignment_mode = str(spec.get("alignment_mode") or "rigid").strip().lower()
    if alignment_mode not in VALID_ALIGNMENT_MODES:
        raise BioAlignError(f"bio_align alignment_mode must be one of {sorted(VALID_ALIGNMENT_MODES)}")
    engine_req = str(spec.get("engine") or "native").strip().lower()
    if engine_req not in VALID_ENGINES:
        raise BioAlignError(f"bio_align engine must be one of {sorted(VALID_ENGINES)}")
    _check_external_engine(engine_req)

    for bool_field, default in (
        ("mask_low_confidence", True),
        ("include_pairs", False),
        ("include_sequence_alignment", False),
        ("include_superposed_pdb", False),
        ("use_3di_prefilter", True),
    ):
        val = spec.get(bool_field, default)
        if not isinstance(val, bool):
            raise BioAlignError(f"{bool_field} must be a boolean")
    mask_enabled = bool(spec.get("mask_low_confidence", True))
    include_pairs = bool(spec.get("include_pairs", False))
    include_seq_aln = bool(spec.get("include_sequence_alignment", False))
    include_sup_pdb = bool(spec.get("include_superposed_pdb", False))
    use_prefilter = bool(spec.get("use_3di_prefilter", True))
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
    if mode in {"align", "multimer", "local_motif"} and len(raw_targets) != 1:
        raise BioAlignError(f"bio_align mode '{mode}' requires exactly one target; use mode 'search' or 'msta' for multiple")
    if mode == "msta" and len(raw_targets) < 2:
        raise BioAlignError("bio_align mode 'msta' requires query plus at least 2 targets (>= 3 structures total)")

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

    digest_parts = [query_entry["data"].encode("utf-8")]
    for entry in target_entries:
        digest_parts.append(b"\0")
        digest_parts.append(entry["data"].encode("utf-8"))
    input_sha256 = hash_sha256_hex(b"".join(digest_parts))

    query_struct = parse_structure(
        query_entry["data"], query_entry["format"], predicted=query_entry["predicted"]
    )
    active_engine = "kubona-bioalign-rust-v2" if find_bioalign_rust_binary() else "kubona-bioalign-python-v2"

    # --- Mode: multimer (quaternary multi-chain complex alignment) ---
    if mode == "multimer":
        target_entry = target_entries[0]
        target_struct = parse_structure(
            target_entry["data"], target_entry["format"], predicted=target_entry["predicted"]
        )
        q_masked: dict[str, Chain] = {}
        for cid, ch in query_struct.chains.items():
            mc, _ = apply_confidence_mask(ch, enabled=mask_enabled)
            q_masked[cid] = mc
        t_masked: dict[str, Chain] = {}
        for cid, ch in target_struct.chains.items():
            mc, _ = apply_confidence_mask(ch, enabled=mask_enabled)
            t_masked[cid] = mc
        mm = align_multimer_structures(q_masked, t_masked)
        lead_hit = {
            "rank": 1,
            "query_id": query_entry["id"],
            "target_id": target_entry["id"],
            "query_chain": "+".join(sorted(q_masked.keys())),
            "target_chain": "+".join(sorted(t_masked.keys())),
            "tm_score": mm["mm_tm_score_query"],
            "tm_score_query": mm["mm_tm_score_query"],
            "tm_score_target": mm["mm_tm_score_target"],
            "rmsd": mm["complex_rmsd"],
            "aligned_residues": sum(int(cp["aligned_residues"]) for cp in mm["chain_pairs"]),
            "sequence_identity": round(
                sum(float(cp["sequence_identity"]) * int(cp["aligned_residues"]) for cp in mm["chain_pairs"])
                / max(1, sum(int(cp["aligned_residues"]) for cp in mm["chain_pairs"])),
                6,
            ),
            "coverage": round(
                sum(int(cp["aligned_residues"]) for cp in mm["chain_pairs"])
                / max(1, max(mm["total_query_residues"], mm["total_target_residues"])),
                6,
            ),
            "query_coverage": round(
                sum(int(cp["aligned_residues"]) for cp in mm["chain_pairs"]) / max(1, mm["total_query_residues"]),
                6,
            ),
            "target_coverage": round(
                sum(int(cp["aligned_residues"]) for cp in mm["chain_pairs"]) / max(1, mm["total_target_residues"]),
                6,
            ),
            "query_length": mm["total_query_residues"],
            "target_length": mm["total_target_residues"],
            "query_range": {"start": None, "end": None},
            "target_range": {"start": None, "end": None},
            "blocks": [],
            "blocks_total": 0,
            "blocks_truncated": False,
            "rotation": mm["rotation"],
            "translation": mm["translation"],
            "alignment_mode_used": "multimer",
            "multimer": mm,
        }
        return _wrap_envelope(
            mode=mode,
            alignment_mode="multimer",
            active_engine=active_engine,
            query_meta={
                "id": query_entry["id"], "format": query_struct.fmt,
                "chain": "+".join(sorted(q_masked.keys())),
                "available_chains": sorted(query_struct.chains.keys()),
                "residues_total": mm["total_query_residues"],
                "residues_considered": mm["total_query_residues"],
                "predicted_model": bool(query_struct.is_predicted),
                "confidence_mask": {"applied": False, "masked": 0},
                "source_sha256": query_struct.source_sha256,
                "warnings": list(query_struct.warnings),
            },
            target_metas=[{
                "id": target_entry["id"], "format": target_struct.fmt,
                "chain": "+".join(sorted(t_masked.keys())),
                "available_chains": sorted(target_struct.chains.keys()),
                "residues_total": mm["total_target_residues"],
                "residues_considered": mm["total_target_residues"],
                "predicted_model": bool(target_struct.is_predicted),
                "confidence_mask": {"applied": False, "masked": 0},
                "source_sha256": target_struct.source_sha256,
                "warnings": list(target_struct.warnings),
            }],
            hits=[lead_hit],
            hit_count_total=1,
            top_k=1,
            input_sha256=input_sha256,
            extra={"multimer": mm},
        )

    # Single-chain / merged-subunit path (align, search, local_motif, msta)
    query_chain_full = _resolve_chain(query_struct, query_entry, "query")
    query_chain_dom, query_pae_info = _apply_pae_domain(query_chain_full, query_entry)
    query_chain, query_mask = apply_confidence_mask(query_chain_dom, enabled=mask_enabled)

    target_structs: list[tuple[dict[str, Any], Structure, Chain, dict[str, Any], dict[str, Any] | None]] = []
    for entry in target_entries:
        struct = parse_structure(entry["data"], entry["format"], predicted=entry["predicted"])
        full_chain = _resolve_chain(struct, entry, f"target {entry['id']!r}")
        dom_chain, pae_info = _apply_pae_domain(full_chain, entry)
        chain, mask_info = apply_confidence_mask(dom_chain, enabled=mask_enabled)
        target_structs.append((entry, struct, chain, mask_info, pae_info))

    query_meta = _structure_meta(query_entry, query_struct, query_chain, query_mask, query_pae_info)
    target_metas = [
        _structure_meta(entry, struct, chain, mask_info, pae_info)
        for entry, struct, chain, mask_info, pae_info in target_structs
    ]

    # --- Mode: local_motif (3D order-independent catalytic/active-site motif) ---
    if mode == "local_motif":
        t_entry, _ts, t_chain, t_mask, _tp = target_structs[0]
        motif = align_local_motif_chains(query_chain, t_chain, dist_tol=float(spec.get("motif_dist_tol", 1.6)))
        global_hit, _ = _align_pair(
            query_entry, t_entry, query_chain, t_chain,
            query_mask=query_mask, target_mask=t_mask,
            include_pairs=include_pairs, alignment_mode=alignment_mode,
            include_sequence_alignment=include_seq_aln, include_superposed_pdb=include_sup_pdb,
        )
        global_hit["rank"] = 1
        global_hit["local_motif"] = motif
        if motif.get("found"):
            global_hit["alignment_mode_used"] = "local_motif"
        return _wrap_envelope(
            mode=mode,
            alignment_mode="local_motif",
            active_engine=active_engine,
            query_meta=query_meta,
            target_metas=target_metas,
            hits=[global_hit],
            hit_count_total=1,
            top_k=1,
            input_sha256=input_sha256,
            extra={"local_motif": motif},
        )

    # --- Mode: msta (Multiple Structure Alignment over 3..16 structures) ---
    if mode == "msta":
        named = [(query_entry["id"], query_chain)] + [
            (entry["id"], chain) for entry, _s, chain, _m, _p in target_structs[:15]
        ]
        msta = align_msta_chains(named)
        # Also include pairwise hits against query for UI consistency
        hits: list[dict[str, Any]] = []
        for entry, _s, t_chain, t_mask, _p in target_structs:
            hit, _ = _align_pair(
                query_entry, entry, query_chain, t_chain,
                query_mask=query_mask, target_mask=t_mask,
                include_pairs=include_pairs, alignment_mode=alignment_mode,
                include_sequence_alignment=include_seq_aln, include_superposed_pdb=False,
            )
            hits.append(hit)
        hits.sort(key=lambda h: (-float(h["tm_score"]), float(h["rmsd"]), str(h["target_id"])))
        for rank, h in enumerate(hits, start=1):
            h["rank"] = rank
        return _wrap_envelope(
            mode=mode,
            alignment_mode=alignment_mode,
            active_engine=active_engine,
            query_meta=query_meta,
            target_metas=target_metas,
            hits=hits[:top_k],
            hit_count_total=len(hits),
            top_k=top_k,
            input_sha256=input_sha256,
            extra={"msta": msta},
        )

    # --- Mode: align or search (with optional 3Di-style prefilter when targets > 16) ---
    eval_indices = list(range(len(target_structs)))
    prefilter_info: dict[str, Any] | None = None
    if mode == "search" and use_prefilter and len(target_structs) > 16:
        q_tok = tokenize_3di_style(query_chain.coordinates)
        t_toks = [(i, tokenize_3di_style(target_structs[i][2].coordinates)) for i in range(len(target_structs))]
        keep_n = max(top_k * 2, 16)
        eval_indices = prefilter_targets_3di(q_tok, t_toks, kmer=3, keep_top=keep_n)
        prefilter_info = {
            "applied": True,
            "method": "3di_style_3mer_jaccard_v1",
            "total_targets": len(target_structs),
            "candidates_refined": len(eval_indices),
        }

    hits = []
    for idx in eval_indices:
        entry, _struct, target_chain, target_mask, _pae = target_structs[idx]
        hit, _res = _align_pair(
            query_entry, entry, query_chain, target_chain,
            query_mask=query_mask, target_mask=target_mask,
            include_pairs=include_pairs,
            alignment_mode=alignment_mode,
            include_sequence_alignment=include_seq_aln,
            include_superposed_pdb=include_sup_pdb and (mode == "align" or len(eval_indices) == 1),
        )
        hits.append(hit)
    hits.sort(key=lambda h: (-float(h["tm_score"]), float(h["rmsd"]), str(h["target_id"])))
    chosen = hits[:1] if mode == "align" else hits[:top_k]
    for rank, hit in enumerate(chosen, start=1):
        hit["rank"] = rank

    extra: dict[str, Any] = {}
    if prefilter_info is not None:
        extra["prefilter"] = prefilter_info
    return _wrap_envelope(
        mode=mode,
        alignment_mode=alignment_mode,
        active_engine=active_engine,
        query_meta=query_meta,
        target_metas=target_metas,
        hits=chosen,
        hit_count_total=len(hits),
        top_k=top_k if mode == "search" else 1,
        input_sha256=input_sha256,
        extra=extra,
    )


def _wrap_envelope(
    *,
    mode: str,
    alignment_mode: str,
    active_engine: str,
    query_meta: dict[str, Any],
    target_metas: list[dict[str, Any]],
    hits: list[dict[str, Any]],
    hit_count_total: int,
    top_k: int,
    input_sha256: str,
    extra: dict[str, Any],
) -> dict[str, Any]:
    limitations = [
        "Computational structural similarity only; experimental validation is not assessed and no discovery is claimed.",
        f"Deterministic structural alignment engine ({active_engine}, mode={mode}/{alignment_mode}); not a byte-for-byte implementation of via-align.",
        "No via-align neural Z-score or E-value: empirical_z/empirical_percentile are length-binned random-fold references, never homology probabilities.",
        "Low-confidence pLDDT masking uses a documented Viterbi heuristic; optional PAE domain segmentation isolates rigid folded domains.",
        "Bounds: up to 64 targets, 2,500 residues/chain, and 10 MiB/structure per governed run.",
    ]
    out: dict[str, Any] = {
        "result_version": RESULT_VERSION,
        "success": True,
        "kind": "bio_align",
        "mode": mode,
        "alignment_mode": alignment_mode,
        "algorithm": {
            "name": ALGORITHM_NAME,
            "version": ALGORITHM_VERSION,
            "engine": active_engine,
            "deterministic": True,
            "z_score": None,
            "z_score_note": "via-align's fitted log-odds/Z-score engine is not reproduced; empirical_z is reported separately as a length-binned random-fold reference.",
            "calibration_basis": "empirical_nonredundant_pdb_v1",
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
        "hits": hits,
        "best": hits[0],
        "hit_count_total": hit_count_total,
        "top_k": top_k,
        "input_sha256": input_sha256,
        "limitations": limitations,
    }
    if isinstance(query_meta.get("pae_analysis"), dict) and "pae_analysis" not in extra:
        out["pae_analysis"] = query_meta["pae_analysis"]
    out.update(extra)
    return out
