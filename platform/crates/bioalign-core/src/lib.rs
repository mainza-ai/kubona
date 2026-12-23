//! Kubona BioAlign Rust Core Library.

#![allow(
    clippy::too_many_arguments,
    clippy::needless_range_loop,
    clippy::type_complexity,
    clippy::manual_range_contains
)]

pub mod dp;
pub mod json;
pub mod linalg;
pub mod metrics;

#[cfg(test)]
mod tests {
    use super::dp::{align_circular_permutation, align_flexible, align_local_motif, align_rigid};
    use super::linalg::{Vec3, apply_rt, det3, kabsch};
    use super::metrics::{analyze_chain_diagnostics, compute_lddt_ca, tokenize_3di_style};

    fn make_helix(n: usize, offset: Vec3, handedness: f64) -> Vec<Vec3> {
        let mut out = Vec::with_capacity(n);
        for i in 0..n {
            let ang = (i as f64) * 100.0_f64.to_radians() * handedness;
            out.push([
                offset[0] + 2.3 * ang.cos(),
                offset[1] + 2.3 * ang.sin(),
                offset[2] + 1.5 * (i as f64),
            ]);
        }
        out
    }

    #[test]
    fn test_kabsch_exact_proper_rotation() {
        let q = make_helix(24, [0.0, 0.0, 0.0], 1.0);
        // Apply known 90-deg Z rotation + translation
        let r_true = [[0.0, -1.0, 0.0], [1.0, 0.0, 0.0], [0.0, 0.0, 1.0]];
        let t_true = [5.0, -3.0, 2.0];
        let t: Vec<Vec3> = q.iter().map(|&p| apply_rt(p, &r_true, t_true)).collect();
        let (r, tv, rmsd) = kabsch(&q, &t);
        assert!((det3(&r) - 1.0).abs() < 1e-6, "det(R) must be +1, got {}", det3(&r));
        assert!(rmsd < 1e-6, "expected ~0 rmsd, got {rmsd}");
        let back = apply_rt(t[0], &r, tv);
        assert!((back[0] - q[0][0]).abs() < 1e-5);
    }

    #[test]
    fn test_chirality_detects_mirror_d_helix() {
        let l_helix = make_helix(30, [0.0, 0.0, 0.0], 1.0);
        let d_helix: Vec<Vec3> = l_helix.iter().map(|&p| [-p[0], p[1], p[2]]).collect();
        let diag_l = analyze_chain_diagnostics(&l_helix);
        let diag_d = analyze_chain_diagnostics(&d_helix);
        assert_eq!(diag_l.chirality_status, "l_protein_normal");
        assert_eq!(diag_d.chirality_status, "d_mirror_suspected");
        assert!(diag_d.chirality_warning.is_some());
    }

    #[test]
    fn test_circular_permutation_recovers_full_fold() {
        // Two-domain fold with distinct geometry
        let mut q = make_helix(40, [0.0, 0.0, 0.0], 1.0);
        let mut leg2 = make_helix(40, [14.0, 5.0, 0.0], 1.0);
        for p in &mut leg2 {
            let tmp = p[0];
            p[0] = p[2] + 10.0;
            p[2] = tmp;
        }
        q.extend(leg2);
        let mut cp = q[40..].to_vec();
        cp.extend_from_slice(&q[..40]);

        let rigid = align_rigid(&q, &cp, 12, 10, -0.4, 4, None, None);
        let cyclic = align_circular_permutation(&q, &cp, 16, 12, -0.4);
        assert!(rigid.tm_score_query < 0.65, "rigid should miss half: {}", rigid.tm_score_query);
        assert!(cyclic.tm_score_query > 0.95, "cyclic should recover full fold: {}", cyclic.tm_score_query);
        assert_eq!(cyclic.alignment_mode_used, "circular_permutation");
        assert!(cyclic.permutation_cut_point.is_some());
    }

    #[test]
    fn test_flexible_hinge_recovers_two_domains() {
        // Build two 35-aa helices connected by a hinge rotated 90 deg in target
        let dom1 = make_helix(35, [0.0, 0.0, 0.0], 1.0);
        let dom2_q: Vec<Vec3> = make_helix(35, [0.0, 0.0, 55.0], 1.0);
        let mut q = dom1.clone();
        q.extend(dom2_q.clone());

        // Rotate domain 2 by 90 degrees around Y at hinge z=55
        let dom2_t: Vec<Vec3> = dom2_q
            .iter()
            .map(|&p| [p[2] - 55.0 + 15.0, p[1], -(p[0]) + 55.0])
            .collect();
        let mut t = dom1;
        t.extend(dom2_t);

        let flex = align_flexible(&q, &t, 12, 10, -0.4, 3);
        assert_eq!(flex.alignment_mode_used, "flexible");
        assert!(flex.domains.len() >= 2, "expected >=2 domains, got {}", flex.domains.len());
        assert!(!flex.hinges.is_empty());
        assert!(flex.tm_score_query > 0.85, "expected high flexible TM, got {}", flex.tm_score_query);
    }

    #[test]
    fn test_local_motif_recovers_ser_his_asp_triad() {
        // Place identical Ser-His-Asp triad geometry inside two unrelated scaffolds
        let mut q = make_helix(20, [0.0, 0.0, 0.0], 1.0);
        let mut q_seq = vec!['A'; 20];
        q[3] = [0.0, 0.0, 0.0];
        q_seq[3] = 'D';
        q[8] = [5.2, 0.0, 0.0];
        q_seq[8] = 'H';
        q[15] = [2.6, 5.4, 1.1];
        q_seq[15] = 'S';

        let mut t = make_helix(20, [40.0, -20.0, 10.0], 1.0);
        let mut t_seq = vec!['G'; 20];
        // Reverse order along sequence and translate!
        t[14] = [10.0, 10.0, 10.0];
        t_seq[14] = 'D';
        t[5] = [15.2, 10.0, 10.0];
        t_seq[5] = 'H';
        t[2] = [12.6, 15.4, 11.1];
        t_seq[2] = 'S';

        let m = align_local_motif(&q, &q_seq, &t, &t_seq, 1.2).expect("must find triad");
        assert!(m.motif_rmsd < 0.2, "triad rmsd too high: {}", m.motif_rmsd);
        assert!(m.core_triad_pairs.contains(&(3, 14)));
        assert!(m.core_triad_pairs.contains(&(8, 5)));
        assert!(m.core_triad_pairs.contains(&(15, 2)));
    }

    #[test]
    fn test_lddt_and_3di_tokens() {
        let q = make_helix(25, [0.0, 0.0, 0.0], 1.0);
        let pairs: Vec<(usize, usize)> = (0..25).map(|i| (i, i)).collect();
        let lddt = compute_lddt_ca(&q, &q, &pairs);
        assert!((lddt - 1.0).abs() < 1e-9);
        let tok = tokenize_3di_style(&q);
        assert_eq!(tok.len(), 25);
    }
}
