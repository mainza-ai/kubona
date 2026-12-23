//! CLI JSON IPC for Kubona's Rust bioalign-core engine.
//! Subcommands:
//!   bioalign-core health
//!   bioalign-core align     (reads JSON from stdin, writes JSON to stdout)
//!   bioalign-core motif     (local 3D active-site triplet matcher)
//!   bioalign-core tokenize  (3Di-style 20-state geometric structural alphabet + diagnostics)

use std::collections::BTreeMap;
use std::io::{self, Read};

use bioalign_core::dp::{
    PairAlignment, align_circular_permutation, align_flexible, align_local_motif, align_rigid,
};
use bioalign_core::json::{Json, parse_json};
use bioalign_core::linalg::Vec3;
use bioalign_core::metrics::{analyze_chain_diagnostics, tokenize_3di_style};

fn parse_coords(v: &Json) -> Result<Vec<Vec3>, String> {
    let arr = v.as_arr().ok_or("coords must be an array")?;
    let mut out = Vec::with_capacity(arr.len());
    for pt in arr {
        let p = pt.as_arr().ok_or("coord point must be [x,y,z]")?;
        if p.len() != 3 {
            return Err("coord point must have 3 elements".into());
        }
        out.push([
            p[0].as_f64().ok_or("coord x must be number")?,
            p[1].as_f64().ok_or("coord y must be number")?,
            p[2].as_f64().ok_or("coord z must be number")?,
        ]);
    }
    Ok(out)
}

fn mat3_json(m: &[[f64; 3]; 3]) -> Json {
    Json::Arr(
        m.iter()
            .map(|row| Json::Arr(row.iter().map(|&x| Json::Num(x)).collect()))
            .collect(),
    )
}

fn vec3_json(v: [f64; 3]) -> Json {
    Json::Arr(v.iter().map(|&x| Json::Num(x)).collect())
}

fn diag_json(coords: &[Vec3]) -> Json {
    let d = analyze_chain_diagnostics(coords);
    let mut m = BTreeMap::new();
    m.insert("helix_fraction".into(), Json::Num((d.helix_fraction * 1e4).round() / 1e4));
    m.insert("strand_fraction".into(), Json::Num((d.strand_fraction * 1e4).round() / 1e4));
    m.insert("coil_fraction".into(), Json::Num((d.coil_fraction * 1e4).round() / 1e4));
    m.insert("right_handed_helix_count".into(), Json::Num(d.right_handed_helix_count as f64));
    m.insert("left_handed_helix_count".into(), Json::Num(d.left_handed_helix_count as f64));
    m.insert("chirality_status".into(), Json::Str(d.chirality_status.into()));
    m.insert(
        "chirality_warning".into(),
        d.chirality_warning.map(Json::Str).unwrap_or(Json::Null),
    );
    m.insert("low_complexity_coiled_coil".into(), Json::Bool(d.low_complexity_coiled_coil));
    m.insert(
        "coiled_coil_warning".into(),
        d.coiled_coil_warning.map(Json::Str).unwrap_or(Json::Null),
    );
    Json::Obj(m)
}

fn aln_json(res: &PairAlignment) -> Json {
    let mut m = BTreeMap::new();
    m.insert("tm_score_query".into(), Json::Num(res.tm_score_query));
    m.insert("tm_score_target".into(), Json::Num(res.tm_score_target));
    m.insert("rmsd".into(), Json::Num(res.rmsd));
    m.insert("lddt_ca".into(), Json::Num(res.lddt_ca));
    m.insert("dali_contact_score".into(), Json::Num(res.dali_contact_score));
    m.insert("empirical_z".into(), Json::Num(res.empirical_z));
    m.insert("empirical_percentile".into(), Json::Num(res.empirical_percentile));
    m.insert("aligned".into(), Json::Num(res.aligned as f64));
    m.insert("iterations".into(), Json::Num(res.iterations as f64));
    m.insert("rotation".into(), mat3_json(&res.rotation));
    m.insert("translation".into(), vec3_json(res.translation));
    m.insert("alignment_mode_used".into(), Json::Str(res.alignment_mode_used.clone()));
    m.insert(
        "permutation_cut_point".into(),
        res.permutation_cut_point
            .map(|c| Json::Num(c as f64))
            .unwrap_or(Json::Null),
    );
    m.insert(
        "pairs".into(),
        Json::Arr(
            res.pairs
                .iter()
                .map(|&(a, b)| Json::Arr(vec![Json::Num(a as f64), Json::Num(b as f64)]))
                .collect(),
        ),
    );
    m.insert(
        "domains".into(),
        Json::Arr(
            res.domains
                .iter()
                .map(|d| {
                    let mut dm = BTreeMap::new();
                    dm.insert("domain_index".into(), Json::Num(d.domain_index as f64));
                    dm.insert("query_start".into(), Json::Num(d.query_start as f64));
                    dm.insert("query_end".into(), Json::Num(d.query_end as f64));
                    dm.insert("target_start".into(), Json::Num(d.target_start as f64));
                    dm.insert("target_end".into(), Json::Num(d.target_end as f64));
                    dm.insert("aligned".into(), Json::Num(d.pairs.len() as f64));
                    dm.insert("local_tm_score".into(), Json::Num(d.local_tm_score));
                    dm.insert("tm_score_query_contribution".into(), Json::Num(d.tm_score_query_contribution));
                    dm.insert("rmsd".into(), Json::Num(d.rmsd));
                    dm.insert("rotation".into(), mat3_json(&d.rotation));
                    dm.insert("translation".into(), vec3_json(d.translation));
                    Json::Obj(dm)
                })
                .collect(),
        ),
    );
    m.insert(
        "hinges".into(),
        Json::Arr(
            res.hinges
                .iter()
                .map(|h| {
                    let mut hm = BTreeMap::new();
                    hm.insert(
                        "between_domains".into(),
                        Json::Arr(vec![
                            Json::Num(h.between_domains.0 as f64),
                            Json::Num(h.between_domains.1 as f64),
                        ]),
                    );
                    hm.insert("query_residue_index".into(), Json::Num(h.query_residue_index as f64));
                    hm.insert("target_residue_index".into(), Json::Num(h.target_residue_index as f64));
                    hm.insert("rotation_angle_deg".into(), Json::Num(h.rotation_angle_deg));
                    Json::Obj(hm)
                })
                .collect(),
        ),
    );
    Json::Obj(m)
}

fn read_stdin() -> Result<String, String> {
    let mut s = String::new();
    io::stdin().read_to_string(&mut s).map_err(|e| e.to_string())?;
    Ok(s)
}

fn main() {
    let cmd = std::env::args().nth(1).unwrap_or_else(|| "health".into());
    if cmd == "health" {
        let mut m = BTreeMap::new();
        m.insert("ok".into(), Json::Bool(true));
        m.insert("engine".into(), Json::Str("kubona-bioalign-rust-v2".into()));
        m.insert("version".into(), Json::Str(env!("CARGO_PKG_VERSION").into()));
        println!("{}", Json::Obj(m).to_json_string());
        return;
    }

    let raw = match read_stdin() {
        Ok(s) => s,
        Err(e) => {
            eprintln!("stdin error: {e}");
            std::process::exit(2);
        }
    };
    let req = match parse_json(&raw) {
        Ok(j) => j,
        Err(e) => {
            eprintln!("invalid json: {e}");
            std::process::exit(2);
        }
    };

    match cmd.as_str() {
        "align" => {
            let q = parse_coords(req.get("query").unwrap_or(&Json::Null)).unwrap_or_else(|e| {
                eprintln!("{e}");
                std::process::exit(2);
            });
            let t = parse_coords(req.get("target").unwrap_or(&Json::Null)).unwrap_or_else(|e| {
                eprintln!("{e}");
                std::process::exit(2);
            });
            let mode = req
                .get("alignment_mode")
                .and_then(|v| v.as_str())
                .unwrap_or("rigid");
            let max_seeds = req.get("max_seeds").and_then(|v| v.as_usize()).unwrap_or(16);
            let max_iters = req.get("max_iterations").and_then(|v| v.as_usize()).unwrap_or(12);
            let gap = req.get("gap_penalty").and_then(|v| v.as_f64()).unwrap_or(-0.4);

            let res = match mode {
                "circular_permutation" => align_circular_permutation(&q, &t, max_seeds, max_iters, gap),
                "flexible" => align_flexible(&q, &t, max_seeds, max_iters, gap, 4),
                "auto" => {
                    let rigid = align_rigid(&q, &t, max_seeds, max_iters, gap, 4, None, None);
                    if rigid.tm_score_query >= 0.72 {
                        rigid
                    } else {
                        let cp = align_circular_permutation(&q, &t, max_seeds, max_iters, gap);
                        let flex = align_flexible(&q, &t, max_seeds, max_iters, gap, 4);
                        if cp.tm_score_query > rigid.tm_score_query + 0.08 && cp.tm_score_query >= flex.tm_score_query {
                            cp
                        } else if flex.tm_score_query > rigid.tm_score_query + 0.08 {
                            flex
                        } else {
                            rigid
                        }
                    }
                }
                _ => align_rigid(&q, &t, max_seeds, max_iters, gap, 4, None, None),
            };
            let mut out = match aln_json(&res) {
                Json::Obj(m) => m,
                _ => BTreeMap::new(),
            };
            out.insert("query_diagnostics".into(), diag_json(&q));
            out.insert("target_diagnostics".into(), diag_json(&t));
            println!("{}", Json::Obj(out).to_json_string());
        }
        "motif" => {
            let q = parse_coords(req.get("query").unwrap_or(&Json::Null)).unwrap_or_else(|e| {
                eprintln!("{e}");
                std::process::exit(2);
            });
            let t = parse_coords(req.get("target").unwrap_or(&Json::Null)).unwrap_or_else(|e| {
                eprintln!("{e}");
                std::process::exit(2);
            });
            let q_seq: Vec<char> = req
                .get("query_seq")
                .and_then(|v| v.as_str())
                .unwrap_or("")
                .chars()
                .collect();
            let t_seq: Vec<char> = req
                .get("target_seq")
                .and_then(|v| v.as_str())
                .unwrap_or("")
                .chars()
                .collect();
            let tol = req.get("dist_tol").and_then(|v| v.as_f64()).unwrap_or(1.5);
            let mut out = BTreeMap::new();
            if let Some(m) = align_local_motif(&q, &q_seq, &t, &t_seq, tol) {
                out.insert("found".into(), Json::Bool(true));
                out.insert("motif_rmsd".into(), Json::Num(m.motif_rmsd));
                out.insert("rotation".into(), mat3_json(&m.rotation));
                out.insert("translation".into(), vec3_json(m.translation));
                out.insert(
                    "pairs".into(),
                    Json::Arr(
                        m.pairs
                            .iter()
                            .map(|&(a, b)| Json::Arr(vec![Json::Num(a as f64), Json::Num(b as f64)]))
                            .collect(),
                    ),
                );
                out.insert(
                    "core_triad_pairs".into(),
                    Json::Arr(
                        m.core_triad_pairs
                            .iter()
                            .map(|&(a, b)| Json::Arr(vec![Json::Num(a as f64), Json::Num(b as f64)]))
                            .collect(),
                    ),
                );
                out.insert(
                    "matched_residue_types".into(),
                    Json::Str(m.matched_residue_types.into_iter().collect()),
                );
            } else {
                out.insert("found".into(), Json::Bool(false));
            }
            println!("{}", Json::Obj(out).to_json_string());
        }
        "tokenize" => {
            let coords = parse_coords(req.get("coords").unwrap_or(&Json::Null)).unwrap_or_else(|e| {
                eprintln!("{e}");
                std::process::exit(2);
            });
            let mut out = BTreeMap::new();
            out.insert("tokens_3di_style".into(), Json::Str(tokenize_3di_style(&coords)));
            out.insert("diagnostics".into(), diag_json(&coords));
            println!("{}", Json::Obj(out).to_json_string());
        }
        other => {
            eprintln!("unknown subcommand {other}");
            std::process::exit(2);
        }
    }
}
