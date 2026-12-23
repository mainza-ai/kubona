//! Core protein structural alignment engines:
//! - Rigid TM-align-style iterative Kabsch + free-end Needleman-Wunsch DP
//! - Circular permutation (2M doubled-target cyclic DP + non-overlapping window extraction)
//! - Flexible multi-domain hinge-peeling alignment (FATCAT-style)
//! - Local 3D active-site / catalytic-motif geometric triplet hashing

use std::collections::HashMap;

use crate::linalg::{EYE3, Mat3, Vec3, apply_rt, dist, dist_sq, kabsch, rotation_angle_deg};
use crate::metrics::{compute_dali_contact_score, compute_lddt_ca, empirical_tm_calibration, tm_d0};

#[derive(Debug, Clone)]
pub struct PairAlignment {
    pub tm_score_query: f64,
    pub tm_score_target: f64,
    pub rmsd: f64,
    pub lddt_ca: f64,
    pub dali_contact_score: f64,
    pub empirical_z: f64,
    pub empirical_percentile: f64,
    pub aligned: usize,
    pub rotation: Mat3,
    pub translation: Vec3,
    pub pairs: Vec<(usize, usize)>,
    pub iterations: usize,
    pub alignment_mode_used: String,
    pub permutation_cut_point: Option<usize>,
    pub domains: Vec<FlexibleDomain>,
    pub hinges: Vec<HingePoint>,
}

#[derive(Debug, Clone)]
pub struct FlexibleDomain {
    pub domain_index: usize,
    pub pairs: Vec<(usize, usize)>,
    pub tm_score_query_contribution: f64,
    pub local_tm_score: f64,
    pub rmsd: f64,
    pub rotation: Mat3,
    pub translation: Vec3,
    pub query_start: usize,
    pub query_end: usize,
    pub target_start: usize,
    pub target_end: usize,
}

#[derive(Debug, Clone)]
pub struct HingePoint {
    pub between_domains: (usize, usize),
    pub query_residue_index: usize,
    pub target_residue_index: usize,
    pub rotation_angle_deg: f64,
}

/// Free-end-gap Needleman-Wunsch on a flat row-major (n x m) similarity matrix.
fn dp_align(sim: &[f64], n: usize, m: usize, gap_penalty: f64) -> Vec<(usize, usize)> {
    if n == 0 || m == 0 {
        return Vec::new();
    }
    let cols = m + 1;
    let mut dp = vec![0.0_f64; (n + 1) * cols];
    let mut trace = vec![0_u8; (n + 1) * cols]; // 0=match, 1=up, 2=left

    for i in 1..=n {
        let row_off = i * cols;
        let prev_off = (i - 1) * cols;
        let sim_off = (i - 1) * m;
        for j in 1..=m {
            let m_score = dp[prev_off + j - 1] + sim[sim_off + j - 1];
            let up_score = dp[prev_off + j] + gap_penalty;
            let left_score = dp[row_off + j - 1] + gap_penalty;
            if m_score >= up_score && m_score >= left_score {
                dp[row_off + j] = m_score;
                trace[row_off + j] = 0;
            } else if up_score >= left_score {
                dp[row_off + j] = up_score;
                trace[row_off + j] = 1;
            } else {
                dp[row_off + j] = left_score;
                trace[row_off + j] = 2;
            }
        }
    }

    let mut best_i = 0_usize;
    let mut best_j = 0_usize;
    let mut best_score = 0.0_f64;
    for i in 1..=n {
        let val = dp[i * cols + m];
        if val > best_score {
            best_score = val;
            best_i = i;
            best_j = m;
        }
    }
    for j in 1..=m {
        let val = dp[n * cols + j];
        if val > best_score {
            best_score = val;
            best_i = n;
            best_j = j;
        }
    }
    if best_score <= 0.0 {
        return Vec::new();
    }
    let mut pairs = Vec::with_capacity(n.min(m));
    let mut i = best_i;
    let mut j = best_j;
    while i > 0 && j > 0 {
        match trace[i * cols + j] {
            0 => {
                pairs.push((i - 1, j - 1));
                i -= 1;
                j -= 1;
            }
            1 => i -= 1,
            _ => j -= 1,
        }
    }
    pairs.reverse();
    pairs
}

fn descriptor_seeds(q: &[Vec3], t: &[Vec3], max_seeds: usize, window: usize) -> Vec<(usize, usize)> {
    let n = q.len();
    let m = t.len();
    let w = window.clamp(2, 5);
    if n < w + 1 || m < w + 1 {
        return vec![(0, 0)];
    }
    let nq = n - w;
    let nt = m - w;
    let mut q_sig = Vec::with_capacity(nq);
    for i in 0..nq {
        let mut s = [0.0_f64; 4];
        for k in 2..=w {
            s[k - 2] = dist(q[i + k], q[i]);
        }
        q_sig.push(s);
    }
    let mut t_sig = Vec::with_capacity(nt);
    for j in 0..nt {
        let mut s = [0.0_f64; 4];
        for k in 2..=w {
            s[k - 2] = dist(t[j + k], t[j]);
        }
        t_sig.push(s);
    }
    let dim = (w - 1) as f64;
    // Sample stride for very large chains (>600) so seed ranking stays O(100K) instead of O(6M)
    let q_step = (nq / 250).max(1);
    let t_step = (nt / 250).max(1);
    let mut cands: Vec<(f64, usize, usize)> = Vec::new();
    let mut qi = 0;
    while qi < nq {
        let mut ti = 0;
        while ti < nt {
            let mut sum = 0.0;
            for k in 0..(w - 1) {
                sum += (q_sig[qi][k] - t_sig[ti][k]).abs();
            }
            cands.push((sum / dim, qi, ti));
            ti += t_step;
        }
        qi += q_step;
    }
    cands.sort_by(|a, b| a.0.total_cmp(&b.0).then(a.1.cmp(&b.1)).then(a.2.cmp(&b.2)));

    let mut seeds = Vec::with_capacity(max_seeds);
    for &(_d, a, b) in &cands {
        if seeds.iter().any(|&(sa, sb): &(usize, usize)| sa.abs_diff(a) <= 2 && sb.abs_diff(b) <= 2) {
            continue;
        }
        seeds.push((a, b));
        if seeds.len() >= max_seeds {
            break;
        }
    }
    if seeds.is_empty() {
        seeds.push((0, 0));
    }
    seeds
}

fn score_pairs(q: &[Vec3], t: &[Vec3], pairs: &[(usize, usize)], r: &Mat3, tv: Vec3, n_norm: usize, m_norm: usize) -> (f64, f64, f64) {
    if pairs.is_empty() {
        return (0.0, 0.0, 0.0);
    }
    let d0_q_sq = tm_d0(n_norm).powi(2);
    let d0_t_sq = tm_d0(m_norm).powi(2);
    let mut sum_q = 0.0;
    let mut sum_t = 0.0;
    let mut sum_d2 = 0.0;
    for &(qi, ti) in pairs {
        let fitted = apply_rt(t[ti], r, tv);
        let d2 = dist_sq(fitted, q[qi]);
        sum_q += 1.0 / (1.0 + d2 / d0_q_sq);
        sum_t += 1.0 / (1.0 + d2 / d0_t_sq);
        sum_d2 += d2;
    }
    (
        sum_q / (n_norm.max(1) as f64),
        sum_t / (m_norm.max(1) as f64),
        (sum_d2 / (pairs.len() as f64)).sqrt(),
    )
}

/// Core rigid-body alignment (exact parity with Kubona's TM-align-style heuristic, in Rust).
pub fn align_rigid(
    q: &[Vec3],
    t: &[Vec3],
    max_seeds: usize,
    max_iterations: usize,
    gap_penalty: f64,
    seed_window: usize,
    n_norm_override: Option<usize>,
    m_norm_override: Option<usize>,
) -> PairAlignment {
    let n = q.len();
    let m = t.len();
    let n_norm = n_norm_override.unwrap_or(n);
    let m_norm = m_norm_override.unwrap_or(m);
    if n < 3 || m < 3 {
        return PairAlignment {
            tm_score_query: 0.0,
            tm_score_target: 0.0,
            rmsd: 0.0,
            lddt_ca: 0.0,
            dali_contact_score: 0.0,
            empirical_z: 0.0,
            empirical_percentile: 0.0,
            aligned: 0,
            rotation: EYE3,
            translation: [0.0; 3],
            pairs: Vec::new(),
            iterations: 0,
            alignment_mode_used: "rigid".into(),
            permutation_cut_point: None,
            domains: Vec::new(),
            hinges: Vec::new(),
        };
    }

    let d0_opt_sq = tm_d0(n.min(m)).powi(2);
    let mut seeds = descriptor_seeds(q, t, max_seeds.max(1), seed_window);
    // Add evenly spaced diagonal/offset anchors so large proteins never miss global shift
    let anchor_n = n / 4;
    let anchor_m = m / 4;
    for &(ai, aj) in &[(0, 0), (anchor_n, anchor_m), (n / 2, m / 2), (anchor_n, m / 2), (n / 2, anchor_m)] {
        if ai + 3 < n && aj + 3 < m && !seeds.contains(&(ai, aj)) {
            seeds.push((ai, aj));
        }
    }

    let mut sim = vec![0.0_f64; n * m];
    let mut trans = vec![[0.0_f64; 3]; m];
    let mut q_buf = Vec::with_capacity(n.min(m));
    let mut t_buf = Vec::with_capacity(n.min(m));

    let mut best_tm_q = -1.0_f64;
    let mut best_rmsd = f64::INFINITY;
    let mut best_tm_t = 0.0_f64;
    let mut best_r = EYE3;
    let mut best_t = [0.0; 3];
    let mut best_pairs: Vec<(usize, usize)> = Vec::new();
    let mut best_iters = 0_usize;

    let max_it = max_iterations.clamp(1, 25);
    for &(qi_seed, ti_seed) in &seeds {
        let slen = seed_window.min(n - qi_seed).min(m - ti_seed).max(3);
        let qs = qi_seed.min(n - slen);
        let ts = ti_seed.min(m - slen);
        let (mut r, mut tv, _) = kabsch(&q[qs..qs + slen], &t[ts..ts + slen]);
        let mut prev_pairs: Vec<(usize, usize)> = Vec::new();
        let mut iters = 0;

        for it in 1..=max_it {
            iters = it;
            for j in 0..m {
                trans[j] = apply_rt(t[j], &r, tv);
            }
            for i in 0..n {
                let qi = q[i];
                let row = i * m;
                for j in 0..m {
                    let d2 = dist_sq(qi, trans[j]);
                    sim[row + j] = 1.0 / (1.0 + d2 / d0_opt_sq);
                }
            }
            let pairs = dp_align(&sim, n, m, gap_penalty);
            if pairs.len() < 3 {
                break;
            }
            if pairs == prev_pairs {
                break;
            }
            prev_pairs = pairs;
            q_buf.clear();
            t_buf.clear();
            for &(a, b) in &prev_pairs {
                q_buf.push(q[a]);
                t_buf.push(t[b]);
            }
            let (nr, ntv, _) = kabsch(&q_buf, &t_buf);
            r = nr;
            tv = ntv;
        }
        if prev_pairs.is_empty() {
            continue;
        }
        let (tm_q, tm_t, rmsd) = score_pairs(q, t, &prev_pairs, &r, tv, n_norm, m_norm);
        if tm_q > best_tm_q + 1e-12 || ((tm_q - best_tm_q).abs() <= 1e-12 && rmsd < best_rmsd - 1e-12) {
            best_tm_q = tm_q;
            best_tm_t = tm_t;
            best_rmsd = rmsd;
            best_r = r;
            best_t = tv;
            best_pairs = prev_pairs;
            best_iters = iters;
        }
    }

    if best_pairs.is_empty() {
        let (qs, ts) = seeds[0];
        let slen = 3.min(n - qs).min(m - ts);
        let (r, tv, _) = kabsch(&q[qs..qs + slen], &t[ts..ts + slen]);
        best_pairs = (0..slen).map(|k| (qs + k, ts + k)).collect();
        let (tm_q, tm_t, rmsd) = score_pairs(q, t, &best_pairs, &r, tv, n_norm, m_norm);
        best_tm_q = tm_q;
        best_tm_t = tm_t;
        best_rmsd = rmsd;
        best_r = r;
        best_t = tv;
    }

    let lddt_ca = compute_lddt_ca(q, t, &best_pairs);
    let dali_s = compute_dali_contact_score(q, t, &best_pairs);
    let (emp_z, emp_pct) = empirical_tm_calibration(best_tm_q, n_norm);
    PairAlignment {
        tm_score_query: best_tm_q,
        tm_score_target: best_tm_t,
        rmsd: best_rmsd,
        lddt_ca,
        dali_contact_score: dali_s,
        empirical_z: emp_z,
        empirical_percentile: emp_pct,
        aligned: best_pairs.len(),
        rotation: best_r,
        translation: best_t,
        pairs: best_pairs,
        iterations: best_iters,
        alignment_mode_used: "rigid".into(),
        permutation_cut_point: None,
        domains: Vec::new(),
        hinges: Vec::new(),
    }
}

/// Circular-permutation alignment (US-align -cp / CE-CP style):
/// Duplicates target coordinates to length 2*M, aligns query against doubled target,
/// extracts the non-overlapping window covering at most M unique target residues,
/// refines with Kabsch, and reports the detected cyclic permutation cut point.
pub fn align_circular_permutation(
    q: &[Vec3],
    t: &[Vec3],
    max_seeds: usize,
    max_iterations: usize,
    gap_penalty: f64,
) -> PairAlignment {
    let n = q.len();
    let m = t.len();
    if n < 3 || m < 3 {
        return align_rigid(q, t, max_seeds, max_iterations, gap_penalty, 4, None, None);
    }
    let mut t_doubled = Vec::with_capacity(2 * m);
    t_doubled.extend_from_slice(t);
    t_doubled.extend_from_slice(t);

    let doubled_res = align_rigid(
        q,
        &t_doubled,
        max_seeds.max(20),
        max_iterations,
        gap_penalty,
        4,
        Some(n),
        Some(m),
    );

    // Deduplicate target residues modulo m (keeping the closest pair when a target residue wraps twice)
    let mut by_target: HashMap<usize, (usize, f64)> = HashMap::new();
    for &(qi, ti2) in &doubled_res.pairs {
        let ti = ti2 % m;
        let fitted = apply_rt(t[ti], &doubled_res.rotation, doubled_res.translation);
        let d2 = dist_sq(fitted, q[qi]);
        match by_target.get(&ti) {
            Some(&(_, prev_d2)) if prev_d2 <= d2 => {}
            _ => {
                by_target.insert(ti, (qi, d2));
            }
        }
    }
    let mut pairs: Vec<(usize, usize)> = by_target.into_iter().map(|(ti, (qi, _))| (qi, ti)).collect();
    pairs.sort_by_key(|&(qi, _)| qi);

    // Refit Kabsch on deduplicated cyclic pairs
    let (r, tv, _) = if pairs.len() >= 3 {
        let qb: Vec<Vec3> = pairs.iter().map(|&(a, _)| q[a]).collect();
        let tb: Vec<Vec3> = pairs.iter().map(|&(_, b)| t[b]).collect();
        kabsch(&qb, &tb)
    } else {
        (doubled_res.rotation, doubled_res.translation, doubled_res.rmsd)
    };
    let (tm_q, tm_t, rmsd) = score_pairs(q, t, &pairs, &r, tv, n, m);

    // Detect if a cyclic wrap actually occurred (non-monotonic target index jump)
    let mut cut_point: Option<usize> = None;
    for w in pairs.windows(2) {
        if w[1].1 < w[0].1 {
            cut_point = Some(w[1].0);
            break;
        }
    }

    // Compare against plain rigid alignment; never regress below rigid score
    let rigid = align_rigid(q, t, max_seeds, max_iterations, gap_penalty, 4, None, None);
    if rigid.tm_score_query >= tm_q - 1e-6 {
        return rigid;
    }

    let lddt_ca = compute_lddt_ca(q, t, &pairs);
    let dali_s = compute_dali_contact_score(q, t, &pairs);
    let (emp_z, emp_pct) = empirical_tm_calibration(tm_q, n);
    PairAlignment {
        tm_score_query: tm_q,
        tm_score_target: tm_t,
        rmsd,
        lddt_ca,
        dali_contact_score: dali_s,
        empirical_z: emp_z,
        empirical_percentile: emp_pct,
        aligned: pairs.len(),
        rotation: r,
        translation: tv,
        pairs,
        iterations: doubled_res.iterations,
        alignment_mode_used: "circular_permutation".into(),
        permutation_cut_point: cut_point,
        domains: Vec::new(),
        hinges: Vec::new(),
    }
}

/// Flexible multi-domain hinge-peeling alignment (FATCAT-inspired):
/// 1) Runs rigid alignment to find the dominant rigid domain core (pairs within 5.0 Å after fit).
/// 2) Masks matched query/target residues and iteratively aligns remaining contiguous segments
///    of length >= 25 aa; accepts a secondary rigid domain if its local TM-score >= 0.45 and
///    at least 20 residues align within 5.0 Å.
/// 3) Reports each rigid domain's transform (R_k, t_k), hinge boundaries & inter-domain rotation angle,
///    and composite flexible TM-score across all rigid domains.
pub fn align_flexible(
    q: &[Vec3],
    t: &[Vec3],
    max_seeds: usize,
    max_iterations: usize,
    gap_penalty: f64,
    max_domains: usize,
) -> PairAlignment {
    let n = q.len();
    let m = t.len();
    let base = align_rigid(q, t, max_seeds, max_iterations, gap_penalty, 4, None, None);
    if n < 50 || m < 50 {
        return base;
    }

    let mut used_q = vec![false; n];
    let mut used_t = vec![false; m];
    let mut domains: Vec<FlexibleDomain> = Vec::new();
    let d0_q_sq = tm_d0(n).powi(2);
    let d0_t_sq = tm_d0(m).powi(2);

    // Helper: extract tight core pairs (distance <= 5.0 Å) from a rigid fit
    let extract_tight = |pairs: &[(usize, usize)], r: &Mat3, tv: Vec3| -> Vec<(usize, usize)> {
        let mut tight: Vec<(usize, usize)> = pairs
            .iter()
            .copied()
            .filter(|&(qi, ti)| dist(apply_rt(t[ti], r, tv), q[qi]) <= 5.0)
            .collect();
        if tight.len() < 15 {
            tight = pairs.to_vec();
        }
        tight
    };

    // Domain 0: split into candidate segments on the dominant rigid core
    let mut first_tight = extract_tight(&base.pairs, &base.rotation, base.translation);
    if first_tight.len() >= 15 {
        let qb: Vec<Vec3> = first_tight.iter().map(|&(a, _)| q[a]).collect();
        let tb: Vec<Vec3> = first_tight.iter().map(|&(_, b)| t[b]).collect();
        let (r0, t0, rmsd0) = kabsch(&qb, &tb);
        first_tight = extract_tight(&first_tight, &r0, t0);
        let (tm_contrib, _, _) = score_pairs(q, t, &first_tight, &r0, t0, n, m);
        let (local_tm, _, local_rmsd) = score_pairs(q, t, &first_tight, &r0, t0, first_tight.len(), first_tight.len());
        for &(qi, ti) in &first_tight {
            used_q[qi] = true;
            used_t[ti] = true;
        }
        domains.push(FlexibleDomain {
            domain_index: 0,
            query_start: first_tight.first().map(|p| p.0).unwrap_or(0),
            query_end: first_tight.last().map(|p| p.0).unwrap_or(0),
            target_start: first_tight.first().map(|p| p.1).unwrap_or(0),
            target_end: first_tight.last().map(|p| p.1).unwrap_or(0),
            pairs: first_tight,
            tm_score_query_contribution: tm_contrib,
            local_tm_score: local_tm,
            rmsd: if local_rmsd.is_finite() { local_rmsd } else { rmsd0 },
            rotation: r0,
            translation: t0,
        });
    }

    // Peel up to (max_domains - 1) additional rigid domains from unaligned residues
    let limit_doms = max_domains.clamp(1, 5);
    while domains.len() < limit_doms {
        let q_rem: Vec<usize> = (0..n).filter(|&i| !used_q[i]).collect();
        let t_rem: Vec<usize> = (0..m).filter(|&j| !used_t[j]).collect();
        if q_rem.len() < 25 || t_rem.len() < 25 {
            break;
        }
        let q_sub: Vec<Vec3> = q_rem.iter().map(|&i| q[i]).collect();
        let t_sub: Vec<Vec3> = t_rem.iter().map(|&j| t[j]).collect();
        let sub_aln = align_rigid(&q_sub, &t_sub, max_seeds.min(12), max_iterations.min(10), gap_penalty, 4, None, None);
        let mapped: Vec<(usize, usize)> = sub_aln
            .pairs
            .iter()
            .map(|&(a, b)| (q_rem[a], t_rem[b]))
            .filter(|&(qi, ti)| dist(apply_rt(t[ti], &sub_aln.rotation, sub_aln.translation), q[qi]) <= 5.0)
            .collect();
        if mapped.len() < 20 {
            break;
        }
        let qb: Vec<Vec3> = mapped.iter().map(|&(a, _)| q[a]).collect();
        let tb: Vec<Vec3> = mapped.iter().map(|&(_, b)| t[b]).collect();
        let (rk, tk, _) = kabsch(&qb, &tb);
        let (local_tm, _, rmsd_k) = score_pairs(q, t, &mapped, &rk, tk, mapped.len(), mapped.len());
        if local_tm < 0.45 || rmsd_k > 4.5 {
            break;
        }
        let (tm_contrib, _, _) = score_pairs(q, t, &mapped, &rk, tk, n, m);
        for &(qi, ti) in &mapped {
            used_q[qi] = true;
            used_t[ti] = true;
        }
        domains.push(FlexibleDomain {
            domain_index: domains.len(),
            query_start: mapped.first().map(|p| p.0).unwrap_or(0),
            query_end: mapped.last().map(|p| p.0).unwrap_or(0),
            target_start: mapped.first().map(|p| p.1).unwrap_or(0),
            target_end: mapped.last().map(|p| p.1).unwrap_or(0),
            pairs: mapped,
            tm_score_query_contribution: tm_contrib,
            local_tm_score: local_tm,
            rmsd: rmsd_k,
            rotation: rk,
            translation: tk,
        });
    }

    if domains.len() <= 1 {
        // Fallback: order-preserving 2-domain hinge search (handles symmetric two-lobe
        // hinge proteins like Calmodulin 1CLL vs 1CFD where global rigid alignment swaps
        // N-lobe onto C-lobe). Evaluates candidate hinge cuts along Q and T in N->C order.
        let mut best_two: Option<(f64, Vec<FlexibleDomain>)> = None;
        let fracs = [0.35_f64, 0.50, 0.65];
        for &fq in &fracs {
            let hq = ((n as f64) * fq).round() as usize;
            if hq < 25 || n - hq < 25 {
                continue;
            }
            for &ft in &fracs {
                let ht = ((m as f64) * ft).round() as usize;
                if ht < 25 || m - ht < 25 {
                    continue;
                }
                let a1 = align_rigid(&q[..hq], &t[..ht], 8, 8, gap_penalty, 4, None, None);
                let a2 = align_rigid(&q[hq..], &t[ht..], 8, 8, gap_penalty, 4, None, None);
                if a1.tm_score_query < 0.38 || a2.tm_score_query < 0.38 {
                    continue;
                }
                let p1 = a1.pairs;
                let p2: Vec<(usize, usize)> = a2.pairs.iter().map(|&(a, b)| (a + hq, b + ht)).collect();
                if p1.len() < 20 || p2.len() < 20 {
                    continue;
                }
                let (c1, _, rmsd1) = score_pairs(q, t, &p1, &a1.rotation, a1.translation, n, m);
                let (c2, _, rmsd2) = score_pairs(q, t, &p2, &a2.rotation, a2.translation, n, m);
                let total_tm = c1 + c2;
                if total_tm > base.tm_score_query + 0.08
                    && best_two.as_ref().map(|b| total_tm > b.0).unwrap_or(true)
                {
                    let d0 = FlexibleDomain {
                        domain_index: 0,
                        query_start: p1.first().map(|p| p.0).unwrap_or(0),
                        query_end: p1.last().map(|p| p.0).unwrap_or(0),
                        target_start: p1.first().map(|p| p.1).unwrap_or(0),
                        target_end: p1.last().map(|p| p.1).unwrap_or(0),
                        pairs: p1,
                        tm_score_query_contribution: c1,
                        local_tm_score: a1.tm_score_query,
                        rmsd: rmsd1,
                        rotation: a1.rotation,
                        translation: a1.translation,
                    };
                    let d1 = FlexibleDomain {
                        domain_index: 1,
                        query_start: p2.first().map(|p| p.0).unwrap_or(hq),
                        query_end: p2.last().map(|p| p.0).unwrap_or(hq),
                        target_start: p2.first().map(|p| p.1).unwrap_or(ht),
                        target_end: p2.last().map(|p| p.1).unwrap_or(ht),
                        pairs: p2,
                        tm_score_query_contribution: c2,
                        local_tm_score: a2.tm_score_query,
                        rmsd: rmsd2,
                        rotation: a2.rotation,
                        translation: a2.translation,
                    };
                    best_two = Some((total_tm, vec![d0, d1]));
                }
            }
        }
        if let Some((_, two_doms)) = best_two {
            domains = two_doms;
        } else {
            return base;
        }
    }

    // Sort domains in N->C query order and compute inter-domain hinge rotation angles
    domains.sort_by_key(|d| d.query_start);
    for (idx, d) in domains.iter_mut().enumerate() {
        d.domain_index = idx;
    }

    let mut hinges = Vec::new();
    for w in domains.windows(2) {
        let r_rel = crate::linalg::mat_mul(&w[1].rotation, &crate::linalg::mat_t(&w[0].rotation));
        let angle = rotation_angle_deg(&r_rel);
        hinges.push(HingePoint {
            between_domains: (w[0].domain_index, w[1].domain_index),
            query_residue_index: (w[0].query_end + w[1].query_start) / 2,
            target_residue_index: (w[0].target_end + w[1].target_start) / 2,
            rotation_angle_deg: angle,
        });
    }

    // Composite flexible TM-score & weighted RMSD (each pair evaluated under its own domain transform)
    let mut all_pairs: Vec<(usize, usize)> = Vec::new();
    let mut sum_tm_q = 0.0;
    let mut sum_tm_t = 0.0;
    let mut sum_d2 = 0.0;
    for d in &domains {
        for &(qi, ti) in &d.pairs {
            let fitted = apply_rt(t[ti], &d.rotation, d.translation);
            let d2 = dist_sq(fitted, q[qi]);
            sum_tm_q += 1.0 / (1.0 + d2 / d0_q_sq);
            sum_tm_t += 1.0 / (1.0 + d2 / d0_t_sq);
            sum_d2 += d2;
            all_pairs.push((qi, ti));
        }
    }
    all_pairs.sort_by_key(|&(qi, _)| qi);
    let flex_tm_q = sum_tm_q / (n as f64);
    let flex_tm_t = sum_tm_t / (m as f64);
    let flex_rmsd = (sum_d2 / (all_pairs.len().max(1) as f64)).sqrt();

    if flex_tm_q <= base.tm_score_query + 0.03 {
        return base;
    }

    // Superposition-free lDDT and Dali contact score computed over all combined pairs
    let lddt_ca = compute_lddt_ca(q, t, &all_pairs);
    let dali_s = compute_dali_contact_score(q, t, &all_pairs);
    let (emp_z, emp_pct) = empirical_tm_calibration(flex_tm_q, n);
    let lead_dom = &domains[0];
    PairAlignment {
        tm_score_query: flex_tm_q,
        tm_score_target: flex_tm_t,
        rmsd: flex_rmsd,
        lddt_ca,
        dali_contact_score: dali_s,
        empirical_z: emp_z,
        empirical_percentile: emp_pct,
        aligned: all_pairs.len(),
        rotation: lead_dom.rotation,
        translation: lead_dom.translation,
        pairs: all_pairs,
        iterations: base.iterations,
        alignment_mode_used: "flexible".into(),
        permutation_cut_point: None,
        domains,
        hinges,
    }
}

/// Local 3D active-site / catalytic-motif geometric triplet matching (order-independent!).
/// Matches 3D residue triplets with identical amino-acid types (or physicochemical equivalence)
/// and pairwise Cα/functional-atom distances within `dist_tol` Å, then expands to nearby
/// local pocket residues within 10 Å and refines with proper Kabsch.
#[derive(Debug, Clone)]
pub struct LocalMotifMatch {
    pub pairs: Vec<(usize, usize)>,
    pub motif_rmsd: f64,
    pub rotation: Mat3,
    pub translation: Vec3,
    pub matched_residue_types: Vec<char>,
    pub core_triad_pairs: Vec<(usize, usize)>,
}

fn is_catalytic_candidate(aa: char) -> bool {
    matches!(aa, 'S' | 'H' | 'D' | 'E' | 'C' | 'K' | 'R' | 'Y' | 'T' | 'N' | 'Q' | 'W')
}

pub fn align_local_motif(
    q_ca: &[Vec3],
    q_seq: &[char],
    t_ca: &[Vec3],
    t_seq: &[char],
    dist_tol: f64,
) -> Option<LocalMotifMatch> {
    let n = q_ca.len().min(q_seq.len());
    let m = t_ca.len().min(t_seq.len());
    if n < 3 || m < 3 {
        return None;
    }

    // Collect catalytic/polar functional residues (capped for O(1) bounded work)
    let q_idx: Vec<usize> = (0..n).filter(|&i| is_catalytic_candidate(q_seq[i])).take(140).collect();
    let t_idx: Vec<usize> = (0..m).filter(|&j| is_catalytic_candidate(t_seq[j])).take(140).collect();

    // Build geometric hash of compact target triplets (max edge <= 11.5 Å, min edge >= 3.2 Å)
    // Key: sorted amino acid triplet + quantized edge lengths (0.75 Å bins)
    let bin = |d: f64| -> i32 { (d / 0.75).round() as i32 };
    let mut t_table: HashMap<(char, char, char, i32, i32, i32), Vec<[usize; 3]>> = HashMap::new();
    for a in 0..t_idx.len() {
        let ia = t_idx[a];
        for b in (a + 1)..t_idx.len() {
            let ib = t_idx[b];
            let dab = dist(t_ca[ia], t_ca[ib]);
            if !(3.2..=11.5).contains(&dab) {
                continue;
            }
            for c in (b + 1)..t_idx.len() {
                let ic = t_idx[c];
                let dac = dist(t_ca[ia], t_ca[ic]);
                let dbc = dist(t_ca[ib], t_ca[ic]);
                if !(3.2..=11.5).contains(&dac) || !(3.2..=11.5).contains(&dbc) {
                    continue;
                }
                // Canonical ordering by (aa, idx)
                let mut tri = [(t_seq[ia], ia), (t_seq[ib], ib), (t_seq[ic], ic)];
                tri.sort_by_key(|&(aa, _)| aa);
                // Prefer heterogenous catalytic motifs (at least 2 distinct residue types)
                if tri[0].0 == tri[1].0 && tri[1].0 == tri[2].0 {
                    continue;
                }
                let d01 = dist(t_ca[tri[0].1], t_ca[tri[1].1]);
                let d02 = dist(t_ca[tri[0].1], t_ca[tri[2].1]);
                let d12 = dist(t_ca[tri[1].1], t_ca[tri[2].1]);
                let key = (tri[0].0, tri[1].0, tri[2].0, bin(d01), bin(d02), bin(d12));
                let bucket = t_table.entry(key).or_default();
                if bucket.len() < 8 {
                    bucket.push([tri[0].1, tri[1].1, tri[2].1]);
                }
            }
        }
    }

    let mut best: Option<(f64, LocalMotifMatch)> = None; // score = matched_count * 10 - rmsd
    for a in 0..q_idx.len() {
        let ia = q_idx[a];
        for b in (a + 1)..q_idx.len() {
            let ib = q_idx[b];
            let dab = dist(q_ca[ia], q_ca[ib]);
            if !(3.2..=11.5).contains(&dab) {
                continue;
            }
            for c in (b + 1)..q_idx.len() {
                let ic = q_idx[c];
                let dac = dist(q_ca[ia], q_ca[ic]);
                let dbc = dist(q_ca[ib], q_ca[ic]);
                if !(3.2..=11.5).contains(&dac) || !(3.2..=11.5).contains(&dbc) {
                    continue;
                }
                let mut qtri = [(q_seq[ia], ia), (q_seq[ib], ib), (q_seq[ic], ic)];
                qtri.sort_by_key(|&(aa, _)| aa);
                if qtri[0].0 == qtri[1].0 && qtri[1].0 == qtri[2].0 {
                    continue;
                }
                // Bonus for canonical catalytic triad combinations (D/E + H + S/C)
                let has_dh = (qtri[0].0 == 'D' || qtri[0].0 == 'E') && qtri[1].0 == 'H';
                let is_triad = has_dh && (qtri[2].0 == 'S' || qtri[2].0 == 'C');

                let d01 = dist(q_ca[qtri[0].1], q_ca[qtri[1].1]);
                let d02 = dist(q_ca[qtri[0].1], q_ca[qtri[2].1]);
                let d12 = dist(q_ca[qtri[1].1], q_ca[qtri[2].1]);
                let b01 = bin(d01);
                let b02 = bin(d02);
                let b12 = bin(d12);
                // Probe exact + ±1 neighbor bin for d01/d02/d12 (bounded)
                for o0 in -1..=1 {
                    for o1 in -1..=1 {
                        for o2 in -1..=1 {
                            let key = (qtri[0].0, qtri[1].0, qtri[2].0, b01 + o0, b02 + o1, b12 + o2);
                            let Some(cands) = t_table.get(&key) else { continue };
                            for &ttri in cands {
                                // Check edge tolerances before Kabsch
                                if (dist(t_ca[ttri[0]], t_ca[ttri[1]]) - d01).abs() > dist_tol
                                    || (dist(t_ca[ttri[0]], t_ca[ttri[2]]) - d02).abs() > dist_tol
                                    || (dist(t_ca[ttri[1]], t_ca[ttri[2]]) - d12).abs() > dist_tol
                                {
                                    continue;
                                }
                                let qp = [q_ca[qtri[0].1], q_ca[qtri[1].1], q_ca[qtri[2].1]];
                                let tp = [t_ca[ttri[0]], t_ca[ttri[1]], t_ca[ttri[2]]];
                                let (r, tv, tri_rmsd) = kabsch(&qp, &tp);
                                if tri_rmsd > dist_tol {
                                    continue;
                                }
                                // Expand to local pocket neighborhood within 2.5 Å after Kabsch
                                let mut pairs = vec![
                                    (qtri[0].1, ttri[0]),
                                    (qtri[1].1, ttri[1]),
                                    (qtri[2].1, ttri[2]),
                                ];
                                let center = [
                                    (qp[0][0] + qp[1][0] + qp[2][0]) / 3.0,
                                    (qp[0][1] + qp[1][1] + qp[2][1]) / 3.0,
                                    (qp[0][2] + qp[1][2] + qp[2][2]) / 3.0,
                                ];
                                for qi in 0..n {
                                    if pairs.iter().any(|&(a, _)| a == qi) {
                                        continue;
                                    }
                                    if dist(q_ca[qi], center) > 10.0 {
                                        continue;
                                    }
                                    let mut best_j = None;
                                    let mut best_d = 2.2_f64;
                                    for tj in 0..m {
                                        if pairs.iter().any(|&(_, b)| b == tj) {
                                            continue;
                                        }
                                        let d = dist(q_ca[qi], apply_rt(t_ca[tj], &r, tv));
                                        if d < best_d {
                                            best_d = d;
                                            best_j = Some(tj);
                                        }
                                    }
                                    if let Some(tj) = best_j {
                                        pairs.push((qi, tj));
                                    }
                                }
                                let qb: Vec<Vec3> = pairs.iter().map(|&(qi, _)| q_ca[qi]).collect();
                                let tb: Vec<Vec3> = pairs.iter().map(|&(_, tj)| t_ca[tj]).collect();
                                let (r_fin, t_fin, rmsd_fin) = kabsch(&qb, &tb);
                                let triad_bonus = if is_triad { 8.0 } else { 0.0 };
                                let identical_bonus = pairs.iter().filter(|&&(qi, tj)| q_seq[qi] == t_seq[tj]).count() as f64 * 2.5;
                                let score = (pairs.len() as f64) * 3.0 + identical_bonus + triad_bonus - rmsd_fin * 4.0;
                                if best.as_ref().map(|b| score > b.0).unwrap_or(true) {
                                    let matched_types = pairs.iter().map(|&(qi, _)| q_seq[qi]).collect();
                                    best = Some((
                                        score,
                                        LocalMotifMatch {
                                            core_triad_pairs: vec![
                                                (qtri[0].1, ttri[0]),
                                                (qtri[1].1, ttri[1]),
                                                (qtri[2].1, ttri[2]),
                                            ],
                                            pairs,
                                            motif_rmsd: rmsd_fin,
                                            rotation: r_fin,
                                            translation: t_fin,
                                            matched_residue_types: matched_types,
                                        },
                                    ));
                                }
                            }
                        }
                    }
                }
            }
        }
    }
    best.map(|(_, m)| m)
}
