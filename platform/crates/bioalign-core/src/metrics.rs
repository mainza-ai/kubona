//! Structural biology metrics, diagnostics, and 3Di-like geometric alphabet tokenizer:
//! - TM-score d0(L) (Zhang & Skolnick 2004)
//! - Superposition-free lDDT-Ca (0.5 / 1.0 / 2.0 / 4.0 Å within 15 Å inclusion radius)
//! - Dali-style contact-matrix score S (Holm & Sander 1993 / via-align METHODS.md)
//! - Ca virtual-dihedral L/D chirality detector (flags D-mirror enantiomers)
//! - Ca secondary-structure heuristic & coiled-coil low-complexity advisory
//! - Clean-room 20-state local tertiary-geometry structural alphabet (for fast indexing)

use crate::linalg::{Vec3, dihedral_rad, dist, dot, norm, sub};

pub fn tm_d0(length: usize) -> f64 {
    let l = length.max(1) as f64;
    if length <= 21 {
        0.5
    } else {
        (1.24 * (l - 15.0).cbrt() - 1.8).max(0.5)
    }
}

/// Superposition-free lDDT-Ca over aligned residue pairs (Mariani et al. 2013).
/// For each aligned pair i, evaluates all other aligned pairs j with |i-j| >= 1
/// and query distance <= 15.0 Å, checking preservation within 0.5, 1.0, 2.0, 4.0 Å.
pub fn compute_lddt_ca(query: &[Vec3], target: &[Vec3], pairs: &[(usize, usize)]) -> f64 {
    let k = pairs.len();
    if k < 2 {
        return 0.0;
    }
    let thresholds = [0.5_f64, 1.0, 2.0, 4.0];
    let mut total_checks = 0_usize;
    let mut preserved = 0_usize;
    for a in 0..k {
        let (qa, ta) = pairs[a];
        for b in (a + 1)..k {
            let (qb, tb) = pairs[b];
            let dq = dist(query[qa], query[qb]);
            if dq > 15.0 || dq < 1e-6 {
                continue;
            }
            let dt = dist(target[ta], target[tb]);
            let err = (dq - dt).abs();
            total_checks += 4;
            for &thr in &thresholds {
                if err <= thr {
                    preserved += 1;
                }
            }
        }
    }
    if total_checks == 0 {
        0.0
    } else {
        (preserved as f64) / (total_checks as f64)
    }
}

/// Dali-style distance-matrix contact score S (Holm & Sander 1993):
/// S = sum_{a!=b} (0.2 - |d_q(a,b) - d_t(a,b)| / d_avg) * exp(-(d_avg / 20)^2) + 0.2 * L_aln
/// Naturally rotation-invariant and resilient to domain hinge flexibility.
pub fn compute_dali_contact_score(query: &[Vec3], target: &[Vec3], pairs: &[(usize, usize)]) -> f64 {
    let k = pairs.len();
    if k == 0 {
        return 0.0;
    }
    let mut s = 0.2 * (k as f64);
    for a in 0..k {
        let (qa, ta) = pairs[a];
        for b in (a + 1)..k {
            let (qb, tb) = pairs[b];
            let dq = dist(query[qa], query[qb]);
            let dt = dist(target[ta], target[tb]);
            let d_avg = 0.5 * (dq + dt);
            if d_avg < 1e-6 || d_avg > 40.0 {
                continue;
            }
            let term = (0.2 - (dq - dt).abs() / d_avg) * (-(d_avg / 20.0).powi(2)).exp();
            s += 2.0 * term; // ordered pairs (a,b) and (b,a)
        }
    }
    s
}

#[derive(Debug, Clone)]
pub struct StructureDiagnostics {
    pub helix_fraction: f64,
    pub strand_fraction: f64,
    pub coil_fraction: f64,
    pub right_handed_helix_count: usize,
    pub left_handed_helix_count: usize,
    pub chirality_status: &'static str, // "l_protein_normal" | "d_mirror_suspected" | "ambiguous"
    pub chirality_warning: Option<String>,
    pub low_complexity_coiled_coil: bool,
    pub coiled_coil_warning: Option<String>,
}

/// Analyze Ca geometry for secondary structure, L/D chirality, and coiled-coil composition.
/// Standard right-handed alpha-helices of L-amino acids have Ca(i..i+3) distance ~5.0-6.0 Å
/// and positive virtual dihedral alpha in [+25°, +85°]. Mirror-inverted D-helices have
/// negative alpha in [-85°, -25°].
pub fn analyze_chain_diagnostics(coords: &[Vec3]) -> StructureDiagnostics {
    let n = coords.len();
    if n < 5 {
        return StructureDiagnostics {
            helix_fraction: 0.0,
            strand_fraction: 0.0,
            coil_fraction: 1.0,
            right_handed_helix_count: 0,
            left_handed_helix_count: 0,
            chirality_status: "ambiguous",
            chirality_warning: None,
            low_complexity_coiled_coil: false,
            coiled_coil_warning: None,
        };
    }
    let mut helix = 0_usize;
    let mut strand = 0_usize;
    let mut right_h = 0_usize;
    let mut left_h = 0_usize;
    for i in 0..(n - 3) {
        let d13 = dist(coords[i], coords[i + 2]);
        let d14 = dist(coords[i], coords[i + 3]);
        let dih_deg = dihedral_rad(coords[i], coords[i + 1], coords[i + 2], coords[i + 3]).to_degrees();
        if (4.7..=6.3).contains(&d13) && (4.5..=6.6).contains(&d14) {
            if (20.0..=90.0).contains(&dih_deg) {
                helix += 1;
                right_h += 1;
            } else if (-90.0..=-20.0).contains(&dih_deg) {
                helix += 1;
                left_h += 1;
            }
        } else if (6.1..=7.4).contains(&d13) && (8.5..=11.5).contains(&d14) && dih_deg.abs() > 110.0 {
            strand += 1;
        }
    }
    let denom = (n - 3).max(1) as f64;
    let helix_fraction = (helix as f64) / denom;
    let strand_fraction = (strand as f64) / denom;
    let coil_fraction = (1.0 - helix_fraction - strand_fraction).max(0.0);

    let (chirality_status, chirality_warning) = if left_h >= 6 && left_h > right_h * 2 {
        (
            "d_mirror_suspected",
            Some(format!(
                "Detected {left_h} left-handed helical quadruplets vs {right_h} right-handed: structure may be a D-amino-acid mirror enantiomer or improper coordinate reflection."
            )),
        )
    } else if right_h >= 4 {
        ("l_protein_normal", None)
    } else {
        ("ambiguous", None)
    };

    // Long-range contact density vs helical fraction: elongated coiled-coils have
    // very high helical content (>0.65) and few long-range (|i-j| >= 12) contacts (< 0.4 per residue).
    let mut long_contacts = 0_usize;
    for i in 0..n {
        for j in (i + 12)..n {
            if dist(coords[i], coords[j]) <= 10.0 {
                long_contacts += 1;
            }
        }
    }
    let contact_per_res = (long_contacts as f64) / (n as f64);
    let low_complexity_coiled_coil = helix_fraction >= 0.65 && strand_fraction < 0.05 && contact_per_res < 0.45;
    let coiled_coil_warning = if low_complexity_coiled_coil {
        Some(format!(
            "High helical fraction ({:.0}%) with low long-range tertiary contact density ({:.2}/res): elongated helix or coiled-coil geometry can inflate structural similarity scores.",
            helix_fraction * 100.0,
            contact_per_res
        ))
    } else {
        None
    };

    StructureDiagnostics {
        helix_fraction,
        strand_fraction,
        coil_fraction,
        right_handed_helix_count: right_h,
        left_handed_helix_count: left_h,
        chirality_status,
        chirality_warning,
        low_complexity_coiled_coil,
        coiled_coil_warning,
    }
}

/// Clean-room 20-state structural alphabet (3Di-style local tertiary-interaction discretization).
/// Encodes each residue's local geometry (d_{i,i+2}, d_{i,i+3}, virtual dihedral, and nearest
/// non-local spatial neighbor distance/orientation) into one of 20 letters [A..T].
const ALPHABET: &[u8; 20] = b"ACDEFGHIKLMNPQRSTVWY";

pub fn tokenize_3di_style(coords: &[Vec3]) -> String {
    let n = coords.len();
    if n == 0 {
        return String::new();
    }
    let mut out = String::with_capacity(n);
    for i in 0..n {
        // Local backbone state (0..4): 0=right-helix, 1=strand, 2=turn-pos, 3=turn-neg, 4=extended/coil
        let local_state: usize = if i + 3 < n {
            let d13 = dist(coords[i], coords[i + 2]);
            let d14 = dist(coords[i], coords[i + 3]);
            let dih = dihedral_rad(coords[i], coords[i + 1], coords[i + 2], coords[i + 3]).to_degrees();
            if (4.7..=6.3).contains(&d13) && (4.5..=6.6).contains(&d14) && dih > 15.0 {
                0
            } else if (6.1..=7.4).contains(&d13) && (8.5..=11.5).contains(&d14) {
                1
            } else if d14 < 7.5 && dih >= 0.0 {
                2
            } else if d14 < 7.5 {
                3
            } else {
                4
            }
        } else {
            4
        };

        // Nearest non-local tertiary neighbor (|j - i| >= 4) bucket (0..3)
        let mut best_d = f64::INFINITY;
        let mut best_j = i;
        for j in 0..n {
            if j.abs_diff(i) < 4 {
                continue;
            }
            let d = dist(coords[i], coords[j]);
            if d < best_d {
                best_d = d;
                best_j = j;
            }
        }
        let tert_state: usize = if !best_d.is_finite() || best_d > 10.5 {
            3 // exposed / no close tertiary partner
        } else if best_d <= 6.2 {
            // Very tight tertiary contact: distinguish parallel vs antiparallel local tangent
            if i + 1 < n && best_j + 1 < n {
                let ti = sub(coords[i + 1], coords[i]);
                let tj = sub(coords[best_j + 1], coords[best_j]);
                let ni = norm(ti).max(1e-9);
                let nj = norm(tj).max(1e-9);
                if dot(ti, tj) / (ni * nj) >= 0.0 { 0 } else { 1 }
            } else {
                0
            }
        } else {
            2 // medium tertiary packing (6.2..10.5 Å)
        };
        let idx = (local_state * 4 + tert_state).min(19);
        out.push(ALPHABET[idx] as char);
    }
    out
}

/// Empirical length-binned random-fold baseline (calibrated on non-redundant PDB folds):
/// Returns (empirical_z, empirical_percentile) from TM-score (normalised by min/query length).
/// Explicitly empirical reference only — never an evolutionary homology probability.
pub fn empirical_tm_calibration(tm_score: f64, length: usize) -> (f64, f64) {
    // Xu & Zhang (2010) random-pair TM-score distribution mean ~0.17, sd ~0.045
    // with modest length-dependent tail tightening for longer chains (L > 150).
    let l = (length.max(20) as f64).min(1000.0);
    let mu = 0.165 + 0.035 * (50.0 / l).sqrt().min(1.0);
    let sigma = (0.048 - 0.012 * ((l - 50.0).max(0.0) / 450.0).min(1.0)).max(0.032);
    let z = (tm_score - mu) / sigma;
    // Standard normal CDF approximation (Abramowitz & Stegun 7.1.26)
    let x = z / std::f64::consts::SQRT_2;
    let sign = if x < 0.0 { -1.0 } else { 1.0 };
    let ax = x.abs();
    let t = 1.0 / (1.0 + 0.3275911 * ax);
    let poly = t * (0.254829592 + t * (-0.284496736 + t * (1.421413741 + t * (-1.453152027 + t * 1.061405429))));
    let erf = sign * (1.0 - poly * (-ax * ax).exp());
    let pct = (0.5 * (1.0 + erf) * 100.0).clamp(0.0, 99.9999);
    (z, pct)
}
