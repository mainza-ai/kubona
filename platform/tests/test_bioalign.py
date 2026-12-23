"""Unit tests for the governed bio-align capability (clean-room structure alignment)."""

from __future__ import annotations

import hashlib
import math
from pathlib import Path

import numpy as np
import pytest

from kubona.bioalign import BioAlignError, align_chains, parse_structure, run_bio_align
from kubona.bioalign.structure import apply_confidence_mask, viterbi_confidence_mask

AA3 = ["ALA", "GLY", "SER", "LEU", "VAL", "GLU", "LYS", "PHE"]


def _helix_coords(n: int, *, offset=(0.0, 0.0, 0.0)) -> np.ndarray:
    """A compact 3D helix-like C-alpha trace with ~3.8-4.2 Å sequential spacing."""
    pts = []
    for i in range(n):
        angle = i * math.radians(100.0)
        pts.append((
            2.3 * math.cos(angle) + offset[0],
            2.3 * math.sin(angle) + offset[1],
            1.5 * i + offset[2],
        ))
    return np.asarray(pts, dtype=float)


def _pdb_row(serial: int, name: str, chain: str, resseq: int, xyz, *,
             record: str = "ATOM", alt: str = " ", resname: str = "ALA",
             bfactor: float = 20.0, icode: str = " ") -> str:
    x, y, z = xyz
    return (
        f"{record:<6}{serial:5d} {name:<4}{alt}{resname:>3} {chain}{resseq:4d}{icode}"
        f"   {x:8.3f}{y:8.3f}{z:8.3f}{1.0:6.2f}{bfactor:6.2f}          {name[0]:>2}"
    )


def make_pdb(coords, *, chain: str = "A", prefix: str = "", between: bool = False,
             bfactors=None, resnames=None) -> str:
    lines = []
    if prefix:
        lines.append(prefix.rstrip("\n"))
    if between:
        lines.append("MODEL        1")
    for i, xyz in enumerate(coords):
        rn = (resnames[i] if resnames else AA3[i % len(AA3)])
        b = bfactors[i] if bfactors else 20.0 + i
        lines.append(_pdb_row(i + 1, "CA", chain, i + 1, xyz, resname=rn, bfactor=b))
    if between:
        lines.append("ENDMDL")
        lines.append("MODEL        2")
        for i, xyz in enumerate(coords):
            lines.append(_pdb_row(1000 + i, "CA", chain, i + 1, xyz, resname="GLY", bfactor=99))
        lines.append("ENDMDL")
    lines.append("END")
    return "\n".join(lines) + "\n"


def make_cif(coords, *, chain: str = "A", predicted: bool = False,
             bfactors=None, extra_header: str = "") -> str:
    lines = ["data_test"]
    if extra_header:
        lines.append(extra_header)
    if predicted:
        lines.append("_entry.id AF-TEST-F1")
    lines.extend([
        "#",
        "loop_",
        "_atom_site.group_PDB",
        "_atom_site.id",
        "_atom_site.type_symbol",
        "_atom_site.label_atom_id",
        "_atom_site.label_alt_id",
        "_atom_site.label_comp_id",
        "_atom_site.label_asym_id",
        "_atom_site.label_entity_id",
        "_atom_site.label_seq_id",
        "_atom_site.pdbx_PDB_ins_code",
        "_atom_site.Cartn_x",
        "_atom_site.Cartn_y",
        "_atom_site.Cartn_z",
        "_atom_site.occupancy",
        "_atom_site.B_iso_or_equiv",
        "_atom_site.auth_seq_id",
        "_atom_site.auth_comp_id",
        "_atom_site.auth_asym_id",
        "_atom_site.auth_atom_id",
        "_atom_site.pdbx_PDB_model_num",
    ])
    for i, xyz in enumerate(coords):
        rn = AA3[i % len(AA3)]
        b = bfactors[i] if bfactors else (85.0 if predicted else 25.0)
        x, y, z = xyz
        lines.append(
            f"ATOM {i + 1} C CA . {rn} {chain} 1 {i + 1} ? "
            f"{x:.3f} {y:.3f} {z:.3f} 1.00 {b:.2f} {i + 1} {rn} {chain} CA 1"
        )
    lines.append("#")
    return "\n".join(lines) + "\n"


def test_parse_pdb_first_model_altloc_and_chain_selection():
    coords = _helix_coords(12)
    lines = [make_pdb(coords, chain="A", between=True).strip()]
    # Insert two altlocs for residue 1 CA in chain A: B appears first, A preferred.
    alt_b = _pdb_row(500, "CA", "A", 1, (99.0, 99.0, 99.0), alt="B", resname="ALA")
    alt_a = _pdb_row(501, "CA", "A", 1, coords[0], alt="A", resname="ALA")
    lines.insert(1, alt_b)
    lines.insert(2, alt_a)
    # Water/nonstandard residues must be ignored.
    lines.append(_pdb_row(600, "CA", "A", 40, (1.0, 2.0, 3.0), resname="HOH", record="HETATM"))
    pdb = "\n".join(lines) + "\n"
    st = parse_structure(pdb, "pdb")
    assert st.fmt == "pdb" and not st.is_predicted
    assert list(st.chains) == ["A"]
    chain = st.chains["A"]
    assert len(chain.residues) == 12  # first model only, altloc B + model 2 excluded
    assert chain.residues[0].ca == pytest.approx(coords[0], abs=1e-3)
    assert chain.residues[0].name == "ALA"

    # Multiple chains require explicit selection; unknown chain refuses.
    longer = _helix_coords(22)
    pdb_multi = make_pdb(longer[:11], chain="A") + make_pdb(longer[11:], chain="B").replace("END\n", "")
    st2 = parse_structure(pdb_multi, "pdb")
    assert sorted(st2.chains) == ["A", "B"]
    with pytest.raises(BioAlignError, match="multiple protein chains"):
        st2.select_chain(None)
    assert len(st2.select_chain("B").residues) == 11
    with pytest.raises(BioAlignError, match="not found"):
        st2.select_chain("Z")


def test_parse_cif_predicted_and_viterbi_confidence_mask():
    n = 80
    coords = _helix_coords(n)
    bfactors = [90.0] * n
    for i in range(25, 55):
        bfactors[i] = 25.0
    cif = make_cif(coords, predicted=True, bfactors=bfactors)
    st = parse_structure(cif, "cif")
    assert st.is_predicted and st.chains["A"].predicted
    chain = st.chains["A"]
    assert len(chain.residues) == n
    assert chain.residues[0].confidence == 90.0
    masked_chain, info = apply_confidence_mask(chain, enabled=True)
    assert info["applied"] and info["masked"] > 0
    assert len(masked_chain.residues) < n
    # A high-confidence chain with all pLDDT 90 must keep every residue.
    high = parse_structure(make_cif(coords, predicted=True, bfactors=[90.0] * n), "cif")
    high_masked, high_info = apply_confidence_mask(high.chains["A"], enabled=True)
    assert high_info["masked"] == 0 and len(high_masked.residues) == n
    # Short chains are never cut.
    short = make_cif(_helix_coords(30), predicted=True, bfactors=[20.0] * 30)
    short_chain = parse_structure(short, "cif").chains["A"]
    short_masked, short_info = apply_confidence_mask(short_chain, enabled=True)
    assert short_info["masked"] == 0 and len(short_masked.residues) == 30
    # Disabled mask keeps all residues.
    off, off_info = apply_confidence_mask(chain, enabled=False)
    assert off_info["masked"] == 0 and len(off.residues) == n
    # Mask only expands/changes through the documented policy for predicted models.
    mask, info2 = viterbi_confidence_mask(bfactors)
    assert info2["applied"] and sum(mask) >= info2["target_kept"] or info2.get("fallback_kept_all")


def _rotation(axis, angle):
    axis = np.asarray(axis, dtype=float)
    axis = axis / np.linalg.norm(axis)
    x, y, z = axis
    c, s = math.cos(angle), math.sin(angle)
    return np.array([
        [c + x * x * (1 - c), x * y * (1 - c) - z * s, x * z * (1 - c) + y * s],
        [y * x * (1 - c) + z * s, c + y * y * (1 - c), y * z * (1 - c) - x * s],
        [z * x * (1 - c) - y * s, z * y * (1 - c) + x * s, c + z * z * (1 - c)],
    ])


def test_align_identical_rotated_and_partial():
    n = 28
    coords = _helix_coords(n)
    pdb = make_pdb(coords)
    q = parse_structure(pdb, "pdb").chains["A"]
    r = align_chains(q, q)
    assert r.tm_score == pytest.approx(1.0, abs=1e-6)
    assert r.rmsd < 1e-6
    assert r.aligned == n and r.identity == 1.0

    rot = _rotation((0.3, -0.7, 0.5), 1.23)
    moved = coords @ rot.T + np.array([12.0, -4.0, 7.5])
    t_chain = parse_structure(make_pdb(moved), "pdb").chains["A"]
    rr = align_chains(q, t_chain)
    assert rr.tm_score > 0.999
    assert rr.rmsd < 1e-3
    assert rr.aligned == n

    # Truncated target: all 18 target residues should align; target-normalised TM near 1.
    sub = moved[5:23]
    t_sub = parse_structure(make_pdb(sub), "pdb").chains["A"]
    rs = align_chains(q, t_sub)
    assert rs.aligned >= 16
    assert rs.tm_score_target > 0.9
    assert rs.query_coverage >= 0.5
    assert rs.target_coverage == pytest.approx(1.0, abs=0.2)


def test_align_distinguishes_unrelated_and_handles_mutations():
    rng = np.random.default_rng(7)
    coords = _helix_coords(22)
    # A random-walk chain with sequential spacing in a very different geometry.
    noise = rng.normal(0, 5.0, size=(22, 3))
    noise[0] = 0.0
    for i in range(1, 22):
        v = noise[i] - noise[i - 1]
        norm = np.linalg.norm(v)
        v = v / norm * 3.8 if norm > 1e-6 else np.array([3.8, 0, 0])
        noise[i] = noise[i - 1] + v
    q = parse_structure(make_pdb(coords), "pdb").chains["A"]
    t = parse_structure(make_pdb(noise), "pdb").chains["A"]
    unrelated = align_chains(q, t)
    related = align_chains(q, q)
    assert unrelated.tm_score < related.tm_score
    assert unrelated.rmsd > related.rmsd


def test_pipeline_search_ranks_related_first_and_enforces_evidence_gate():
    coords = _helix_coords(22)
    rot = _rotation((1.0, 0.2, -0.4), 0.8)
    related = coords @ rot.T + np.array([3.0, 2.0, -1.0])
    unrelated = _helix_coords(22, offset=(0.0, 0.0, 4.0))[::-1].copy()
    unrelated[:, 0] += np.linspace(0, 12, 22)
    q_cif = make_cif(coords)
    related_cif = make_cif(related)
    unrelated_cif = make_cif(unrelated)
    res = run_bio_align({
        "kind": "bio_align",
        "mode": "search",
        "query": {"id": "query", "data": q_cif, "format": "cif"},
        "targets": [
            {"id": "far", "data": unrelated_cif, "format": "cif"},
            {"id": "near", "data": related_cif, "format": "cif"},
        ],
        "top_k": 2,
    })
    assert res["result_version"] == "experiment-result-v1"
    assert res["kind"] == "bio_align" and res["mode"] == "search"
    assert res["success"] is True
    assert res["claimable"] is False and res["measured"] is False and res["hardware"] is False
    assert res["evidence_class"] == "computational_structure_alignment"
    assert res["experimental_validation"] == "not_assessed"
    assert res["discovery_claim"] is False
    assert "not" in res["epistemic_note"].lower()
    assert res["algorithm"]["z_score"] is None
    assert res["algorithm"]["deterministic"] is True
    assert res["best"]["target_id"] == "near"
    assert [h["rank"] for h in res["hits"]] == [1, 2]
    assert res["hits"][0]["tm_score"] >= res["hits"][1]["tm_score"]
    assert res["hit_count_total"] == 2
    assert res["hits"][0]["target_id"] == "near"
    assert "pairs" not in res["hits"][0]  # default compact output
    assert res["hits"][0]["pairs_available"] is True
    assert res["query"]["residues_total"] == 22 and res["query"]["residues_considered"] == 22
    assert len(res["input_sha256"]) == 64

    pair = run_bio_align({
        "kind": "bio_align", "mode": "align", "include_pairs": True,
        "query": {"id": "q", "data": q_cif, "format": "cif"},
        "target": {"id": "t", "data": related_cif, "format": "cif"},
    })
    assert len(pair["hits"]) == 1 and pair["best"]["target_id"] == "t"
    assert len(pair["hits"][0]["pairs"]) == pair["hits"][0]["aligned_residues"]
    assert pair["hit_count_total"] == 1


def test_pipeline_multi_structure_fixture_benchmark_is_deterministic():
    """Eight-target mixed PDB/mmCIF fixture benchmark: ranking, bounds, gate."""
    coords = _helix_coords(24)
    rot = _rotation((0.4, -1.1, 0.7), 0.62)
    near = coords @ rot.T + np.array([1.5, -2.0, 0.5])
    medium = coords.copy()
    medium[:, 0] += np.linspace(0, 4.0, 24)
    far = _helix_coords(24, offset=(0.0, 0.0, 6.0))[::-1].copy()
    far[:, 0] += np.linspace(0, 18.0, 24)
    targets = [
        {"id": "t-near-cif", "format": "cif", "data": make_cif(near)},
        {"id": "t-medium-pdb", "format": "pdb", "data": make_pdb(medium)},
        {"id": "t-far-cif", "format": "cif", "data": make_cif(far)},
        {"id": "t-near-pdb", "format": "pdb", "data": make_pdb(near, chain="B")},
        {"id": "t-medium-cif", "format": "cif", "data": make_cif(medium)},
        {"id": "t-far-pdb", "format": "pdb", "data": make_pdb(far)},
        {"id": "t-shifted-cif", "format": "cif", "data": make_cif(_helix_coords(24, offset=(2.0, 0.0, 0.0)))},
        {"id": "t-reversed-pdb", "format": "pdb", "data": make_pdb(coords[::-1])},
    ]
    spec = {
        "kind": "bio_align", "mode": "search", "top_k": 8,
        "query": {"id": "query", "format": "cif", "data": make_cif(coords)},
        "targets": targets,
    }
    res = run_bio_align(spec)
    assert res["success"] is True and res["mode"] == "search"
    assert res["claimable"] is False and res["hardware"] is False and res["measured"] is False
    assert res["experimental_validation"] == "not_assessed"
    assert res["algorithm"]["z_score"] is None
    assert len(res["hits"]) == 8 and res["hit_count_total"] == 8
    assert [h["rank"] for h in res["hits"]] == list(range(1, 9))
    scores = [h["tm_score"] for h in res["hits"]]
    assert scores == sorted(scores, reverse=True)
    assert res["hits"][0]["target_id"] in {"t-shifted-cif", "t-near-cif", "t-near-pdb"}
    assert res["hits"][0]["tm_score"] > 0.7
    assert res["best"]["target_id"] == res["hits"][0]["target_id"]
    # Deterministic on identical fixture input.
    res_again = run_bio_align(spec)
    assert res_again["hits"] == res["hits"]
    assert res_again["best"] == res["best"]


def test_pipeline_masks_predicted_confidence_in_result():
    n = 80
    coords = _helix_coords(n)
    bfactors = [90.0] * n
    for i in range(25, 55):
        bfactors[i] = 25.0
    q_cif = make_cif(coords, predicted=True, bfactors=bfactors)
    ref_cif = make_cif(coords)
    res = run_bio_align({
        "kind": "bio_align", "mode": "align",
        "query": {"id": "pred", "data": q_cif, "format": "cif"},
        "target": {"id": "exp", "data": ref_cif, "format": "cif"},
        "mask_low_confidence": True,
    })
    meta = res["query"]
    assert meta["predicted_model"] is True
    assert meta["residues_total"] == n
    assert meta["residues_considered"] < n
    assert meta["confidence_mask"]["applied"] is True
    assert meta["confidence_mask"]["masked"] > 0
    assert meta["confidence_mask"]["masked_residue_count"] == meta["confidence_mask"]["masked"]
    assert len(meta["confidence_mask"]["masked_residue_labels"]) == min(64, meta["confidence_mask"]["masked"])
    assert all(isinstance(label, str) and label for label in meta["confidence_mask"]["masked_residue_labels"])
    assert len(meta["confidence_mask"]["masked_residue_indices"]) == len(meta["confidence_mask"]["masked_residue_labels"])
    assert res["hits"][0]["query_confidence_masked"] > 0
    disabled = run_bio_align({
        "kind": "bio_align", "mode": "align",
        "query": {"id": "pred", "data": q_cif, "format": "cif"},
        "target": {"id": "exp", "data": ref_cif, "format": "cif"},
        "mask_low_confidence": False,
    })
    assert disabled["query"]["residues_considered"] == n
    assert disabled["query"]["confidence_mask"]["masked"] == 0


@pytest.mark.parametrize("spec, match", [
    ({}, "query"),
    ({"query": {"data": make_pdb(_helix_coords(12))}}, "target"),
    ({"mode": "bogus", "query": {"data": make_pdb(_helix_coords(12))}, "target": {"data": make_pdb(_helix_coords(12))}}, "mode"),
    ({"query": {"data": ""}, "target": {"data": make_pdb(_helix_coords(12))}}, "query.data"),
    ({"query": {"data": make_pdb(_helix_coords(12)), "format": "xyz"}, "target": {"data": make_pdb(_helix_coords(12))}}, "format"),
    ({"query": {"data": make_pdb(_helix_coords(12))}, "targets": [{"id": "a", "data": make_pdb(_helix_coords(12))}, {"id": "b", "data": make_pdb(_helix_coords(12))}]}, "exactly one target"),
    ({"mode": "search", "query": {"id": "q", "data": make_pdb(_helix_coords(12))}, "targets": [{"id": "q", "data": make_pdb(_helix_coords(12))}]}, "unique"),
    ({"query": {"data": make_pdb(_helix_coords(5))}, "target": {"data": make_pdb(_helix_coords(12))}}, "no usable protein chain"),
    ({"query": {"data": "not a structure"}, "target": {"data": make_pdb(_helix_coords(12))}}, "detect structure format"),
    ({"query": {"data": make_pdb(_helix_coords(12)), "format": "pdb"}, "target": {"data": make_cif(_helix_coords(12)), "format": "pdb"}}, "format 'pdb'"),
    ({"query": {"data": make_pdb(_helix_coords(12))}, "target": {"data": make_pdb(_helix_coords(12))}, "top_k": 0}, "top_k"),
    ({"query": {"data": make_pdb(_helix_coords(12))}, "target": {"data": make_pdb(_helix_coords(12))}, "mask_low_confidence": "yes"}, "mask_low_confidence"),
    ({"mode": "search", "query": {"id": "q", "data": make_pdb(_helix_coords(12))}, "targets": [{"id": f"t{i}", "data": make_pdb(_helix_coords(12))} for i in range(65)]}, "at most 64"),
])
def test_pipeline_validation_fail_closed(spec, match):
    spec = dict(spec)
    spec.setdefault("kind", "bio_align")
    with pytest.raises(BioAlignError, match=match):
        run_bio_align(spec)


def test_parse_rejects_oversize_malformed_and_non_protein():
    from kubona.bioalign import MAX_STRUCTURE_BYTES
    with pytest.raises(BioAlignError, match="empty"):
        parse_structure("   ")
    huge = "TITLE " + ("x" * (MAX_STRUCTURE_BYTES + 10))
    with pytest.raises(BioAlignError, match="limit"):
        parse_structure(huge, "pdb")
    with pytest.raises(BioAlignError, match="no usable"):
        parse_structure("HEADER    NOT A PROTEIN\nEND\n", "pdb")
    with pytest.raises(BioAlignError, match="no _atom_site"):
        parse_structure("data_x\n_entry.id X\n", "cif")


def test_alignment_blocks_are_bounded_for_result_payload_cap():
    from kubona.bioalign.align import AlignmentResult

    n = 130
    q = parse_structure(make_pdb(_helix_coords(n)), "pdb").chains["A"]
    t = parse_structure(make_pdb(_helix_coords(n)), "pdb").chains["A"]
    blocks = [{"query_start": str(i), "query_end": str(i), "target_start": str(i),
               "target_end": str(i), "length": 1} for i in range(n)]
    pairs = [(i, i) for i in range(n)]
    result = AlignmentResult(0.5, 0.5, 0.5, 1.0, n, 1.0, 1.0,
                             [[1, 0, 0], [0, 1, 0], [0, 0, 1]], [0.0, 0.0, 0.0],
                             pairs, blocks, n, n)
    payload = result.as_dict(q, t)
    assert len(payload["blocks"]) == 64
    assert payload["blocks_total"] == n and payload["blocks_truncated"] is True
    assert len(payload["pairs"]) == n


def test_cif_parser_quotes_multiline_and_altloc_preference():
    coords = _helix_coords(12)
    cif = make_cif(coords)
    # Add a quoted title with spaces and a semicolon text field before the loop.
    cif = cif.replace(
        "data_test\n",
        "data_test\n_struct.title 'A quoted protein title'\n_struct_keywords\n;\nmultiline text\nwith lines\n;\n",
        1,
    )
    st = parse_structure(cif, "cif")
    assert len(st.chains["A"].residues) == 12
    # First-example format autodetect works for both formats.
    assert parse_structure(make_pdb(coords), "auto").fmt == "pdb"
    assert parse_structure(cif, "auto").fmt == "cif"

def test_via_align_cc0_fixture_benchmark_1mbo_1ash():
    """WP-07: real CC0 worked-example pair (1MBO chain A vs 1ASH chain A)."""
    fixtures = Path(__file__).resolve().parent / "fixtures" / "bioalign"
    q_path = fixtures / "1mbo.cif"
    t_path = fixtures / "1ash.cif"
    q_bytes = q_path.read_bytes()
    t_bytes = t_path.read_bytes()
    assert hashlib.sha256(q_bytes).hexdigest() == "74e4c55124cda768796f3f448a442365c2a111ddfa90dd052b3516b30898d496"
    assert hashlib.sha256(t_bytes).hexdigest() == "cf4370653c997832eb0aab7365511d7d0f113de1b9f6b7f32698a58a0a74b6d6"
    spec = {
        "kind": "bio_align",
        "mode": "align",
        "mask_low_confidence": True,
        "include_pairs": False,
        "query": {"id": "1mbo", "format": "cif", "chain": "A", "data": q_bytes.decode("utf-8")},
        "target": {"id": "1ash", "format": "cif", "chain": "A", "data": t_bytes.decode("utf-8")},
    }
    res = run_bio_align(spec)
    assert res["result_version"] == "experiment-result-v1"
    assert res["success"] is True and res["kind"] == "bio_align" and res["mode"] == "align"
    assert res["claimable"] is False and res["measured"] is False and res["hardware"] is False
    assert res["discovery_claim"] is False and res["experimental_validation"] == "not_assessed"
    assert res["algorithm"]["deterministic"] is True and res["algorithm"]["z_score"] is None
    hit = res["hits"][0]
    assert res["query"]["residues_total"] == 153 and res["targets"][0]["residues_total"] == 147
    assert res["query"]["source_sha256"] == hashlib.sha256(q_bytes).hexdigest()
    assert res["targets"][0]["source_sha256"] == hashlib.sha256(t_bytes).hexdigest()
    assert hit["aligned_residues"] == 139
    assert hit["tm_score"] == pytest.approx(0.79012, abs=2e-4)
    assert hit["tm_score_target"] == pytest.approx(0.818441, abs=5e-4)
    assert hit["rmsd"] == pytest.approx(1.97964, abs=5e-3)
    assert hit["sequence_identity"] == pytest.approx(0.151079, abs=2e-4)
    assert hit["query_coverage"] == pytest.approx(0.908497, abs=2e-4)
    assert hit["target_coverage"] == pytest.approx(0.945578, abs=2e-4)
    assert res["best"]["target_id"] == "1ash"
    again = run_bio_align(spec)
    assert again["hits"] == res["hits"]
    # v2 metrics & calibration fields
    assert hit["lddt_ca"] > 0.70
    assert hit["dali_contact_score"] > 500.0
    assert hit["empirical_z"] > 8.0
    assert hit["calibration_basis"] == "empirical_nonredundant_pdb_v1"
    assert hit["query_diagnostics"]["chirality_status"] == "l_protein_normal"


def test_bioalign_v2_circular_perm_flexible_pae_multimer_motif_msta_and_exports():
    """Wave B/C coverage: cyclic DP, flexible hinge, PAE segmentation, multimer,
    local motif, MSTA, superposed PDB export, NW sequence alignment, chirality, and 3Di."""
    import numpy as np
    from kubona.bioalign import parse_pae_json, segment_domains_from_pae, tokenize_3di_style

    # 1. Circular permutation recovery on a 2-segment asymmetric fold
    # Proper rotation (det = +1) for seg2 so both segments stay right-handed L-helices
    seg1 = _helix_coords(30)
    seg2 = _helix_coords(30)
    seg2 = np.column_stack([-seg2[:, 2] + 15.0, seg2[:, 1] + 8.0, seg2[:, 0]])
    q_coords = np.vstack([seg1, seg2])
    cp_coords = np.vstack([seg2, seg1])
    res_cp = run_bio_align({
        "mode": "align",
        "alignment_mode": "circular_permutation",
        "query": {"id": "fold", "data": make_pdb(q_coords), "format": "pdb"},
        "target": {"id": "fold_cp", "data": make_pdb(cp_coords), "format": "pdb"},
        "include_superposed_pdb": True,
        "include_sequence_alignment": True,
    })
    assert res_cp["best"]["tm_score"] > 0.95
    assert res_cp["best"]["alignment_mode_used"] == "circular_permutation"
    assert res_cp["best"]["permutation_cut_point"] is not None
    assert "REMARK   1 KUBONA BIOALIGN SUPERPOSED" in res_cp["best"]["superposed_pdb"]
    assert res_cp["best"]["orthogonal_sequence_alignment"]["method"] == "needleman_wunsch_orthogonal_v1"

    # 2. PAE block-diagonal domain segmentation (2 rigid 30-aa domains separated by high PAE)
    n_pae = 70
    pae_mat = np.full((n_pae, n_pae), 26.0)
    pae_mat[0:30, 0:30] = 2.5
    pae_mat[40:70, 40:70] = 2.8
    plddts = [92.0] * 30 + [40.0] * 10 + [90.0] * 30
    parsed = parse_pae_json({"predicted_aligned_error": pae_mat.tolist()}, expected_length=n_pae)
    seg = segment_domains_from_pae(parsed, plddts)
    assert seg["domain_count"] == 2
    assert seg["domains"][0]["length"] == 30
    assert seg["domains"][1]["length"] == 30
    assert seg["inter_domain_pae"][0]["rigidly_coupled"] is False

    # 3. Mirror chirality detection (D-enantiomer)
    d_coords = q_coords.copy()
    d_coords[:, 0] = -d_coords[:, 0]
    res_mir = run_bio_align({
        "mode": "align",
        "query": {"id": "l_prot", "data": make_pdb(q_coords), "format": "pdb"},
        "target": {"id": "d_prot", "data": make_pdb(d_coords), "format": "pdb"},
    })
    assert res_mir["best"]["target_diagnostics"]["chirality_status"] == "d_mirror_suspected"
    assert res_mir["best"]["target_diagnostics"]["chirality_warning"] is not None

    # 4. Multimer alignment (2-chain complex)
    two_chain_pdb = make_pdb(seg1, chain="A").replace("END\n", "") + make_pdb(seg2, chain="B")
    res_mm = run_bio_align({
        "mode": "multimer",
        "query": {"id": "c1", "data": two_chain_pdb, "format": "pdb"},
        "target": {"id": "c2", "data": two_chain_pdb, "format": "pdb"},
    })
    assert res_mm["multimer"]["matched_chain_count"] == 2
    assert res_mm["multimer"]["mm_tm_score_query"] >= 0.99

    # 5. MSTA across 3 structures
    res_msta = run_bio_align({
        "mode": "msta",
        "query": {"id": "s1", "data": make_pdb(seg1), "format": "pdb"},
        "targets": [
            {"id": "s2", "data": make_pdb(seg1), "format": "pdb"},
            {"id": "s3", "data": make_pdb(seg1 + 5.0), "format": "pdb"},
        ],
    })
    assert res_msta["msta"]["structure_count"] == 3
    assert ">s1" in res_msta["msta"]["aligned_fasta"]

    # 6. 3Di-style geometric alphabet tokenization
    tok = tokenize_3di_style(q_coords)
    assert len(tok) == len(q_coords)

    # 7. External sandboxed engines fail closed by default
    with pytest.raises(BioAlignError, match="via-align"):
        run_bio_align({
            "mode": "align",
            "engine": "via-align",
            "query": {"id": "q", "data": make_pdb(seg1), "format": "pdb"},
            "target": {"id": "t", "data": make_pdb(seg1), "format": "pdb"},
        })
    with pytest.raises(BioAlignError, match="foldseek"):
        run_bio_align({
            "mode": "align",
            "engine": "foldseek",
            "query": {"id": "q", "data": make_pdb(seg1), "format": "pdb"},
            "target": {"id": "t", "data": make_pdb(seg1), "format": "pdb"},
        })
