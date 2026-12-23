//! Deterministic 3D linear algebra: 3x3 symmetric Jacobi eigendecomposition & proper Kabsch (det=+1).

pub type Vec3 = [f64; 3];
pub type Mat3 = [[f64; 3]; 3];

pub const EYE3: Mat3 = [[1.0, 0.0, 0.0], [0.0, 1.0, 0.0], [0.0, 0.0, 1.0]];

#[inline]
pub fn sub(a: Vec3, b: Vec3) -> Vec3 {
    [a[0] - b[0], a[1] - b[1], a[2] - b[2]]
}

#[inline]
pub fn add(a: Vec3, b: Vec3) -> Vec3 {
    [a[0] + b[0], a[1] + b[1], a[2] + b[2]]
}

#[inline]
pub fn dot(a: Vec3, b: Vec3) -> f64 {
    a[0] * b[0] + a[1] * b[1] + a[2] * b[2]
}

#[inline]
pub fn cross(a: Vec3, b: Vec3) -> Vec3 {
    [
        a[1] * b[2] - a[2] * b[1],
        a[2] * b[0] - a[0] * b[2],
        a[0] * b[1] - a[1] * b[0],
    ]
}

#[inline]
pub fn norm_sq(a: Vec3) -> f64 {
    dot(a, a)
}

#[inline]
pub fn norm(a: Vec3) -> f64 {
    norm_sq(a).sqrt()
}

#[inline]
pub fn dist_sq(a: Vec3, b: Vec3) -> f64 {
    norm_sq(sub(a, b))
}

#[inline]
pub fn dist(a: Vec3, b: Vec3) -> f64 {
    dist_sq(a, b).sqrt()
}

#[inline]
pub fn apply_rt(p: Vec3, r: &Mat3, t: Vec3) -> Vec3 {
    [
        r[0][0] * p[0] + r[0][1] * p[1] + r[0][2] * p[2] + t[0],
        r[1][0] * p[0] + r[1][1] * p[1] + r[1][2] * p[2] + t[1],
        r[2][0] * p[0] + r[2][1] * p[1] + r[2][2] * p[2] + t[2],
    ]
}

pub fn mat_mul(a: &Mat3, b: &Mat3) -> Mat3 {
    let mut out = [[0.0; 3]; 3];
    for i in 0..3 {
        for j in 0..3 {
            out[i][j] = a[i][0] * b[0][j] + a[i][1] * b[1][j] + a[i][2] * b[2][j];
        }
    }
    out
}

pub fn mat_t(a: &Mat3) -> Mat3 {
    [
        [a[0][0], a[1][0], a[2][0]],
        [a[0][1], a[1][1], a[2][1]],
        [a[0][2], a[1][2], a[2][2]],
    ]
}

pub fn det3(m: &Mat3) -> f64 {
    m[0][0] * (m[1][1] * m[2][2] - m[1][2] * m[2][1])
        - m[0][1] * (m[1][0] * m[2][2] - m[1][2] * m[2][0])
        + m[0][2] * (m[1][0] * m[2][1] - m[1][1] * m[2][0])
}

/// Rotation angle in degrees from a proper rotation matrix R.
pub fn rotation_angle_deg(r: &Mat3) -> f64 {
    let tr = r[0][0] + r[1][1] + r[2][2];
    let cos_theta = ((tr - 1.0) * 0.5).clamp(-1.0, 1.0);
    cos_theta.acos().to_degrees()
}

/// Deterministic symmetric 4x4 Jacobi eigendecomposition (for Horn quaternion Kabsch).
/// Guarantees proper right-handed rotation (det(R) = +1.0) without SVD sign ambiguity.
fn jacobi_eigen_4x4(mut a: [[f64; 4]; 4]) -> ([f64; 4], [[f64; 4]; 4]) {
    let mut v = [[0.0; 4]; 4];
    for i in 0..4 {
        v[i][i] = 1.0;
    }
    for _ in 0..64 {
        let mut p = 0;
        let mut q = 1;
        let mut max_off = a[0][1].abs();
        for i in 0..4 {
            for j in (i + 1)..4 {
                let val = a[i][j].abs();
                if val > max_off {
                    max_off = val;
                    p = i;
                    q = j;
                }
            }
        }
        if max_off < 1e-15 {
            break;
        }
        let app = a[p][p];
        let aqq = a[q][q];
        let apq = a[p][q];
        let tau = (aqq - app) / (2.0 * apq);
        let t = if tau >= 0.0 {
            1.0 / (tau + (1.0 + tau * tau).sqrt())
        } else {
            -1.0 / (-tau + (1.0 + tau * tau).sqrt())
        };
        let c = 1.0 / (1.0 + t * t).sqrt();
        let s = t * c;

        a[p][p] = app - t * apq;
        a[q][q] = aqq + t * apq;
        a[p][q] = 0.0;
        a[q][p] = 0.0;
        for r in 0..4 {
            if r != p && r != q {
                let arp = a[r][p];
                let arq = a[r][q];
                a[r][p] = c * arp - s * arq;
                a[p][r] = a[r][p];
                a[r][q] = s * arp + c * arq;
                a[q][r] = a[r][q];
            }
        }
        for r in 0..4 {
            let vrp = v[r][p];
            let vrq = v[r][q];
            v[r][p] = c * vrp - s * vrq;
            v[r][q] = s * vrp + c * vrq;
        }
    }
    ([a[0][0], a[1][1], a[2][2], a[3][3]], v)
}

/// Proper Kabsch (Horn 1987 quaternion formulation) returning (R, t, rmsd)
/// such that R * target + t ≈ query with det(R) = +1.0 strictly.
pub fn kabsch(query: &[Vec3], target: &[Vec3]) -> (Mat3, Vec3, f64) {
    let n = query.len().min(target.len());
    if n == 0 {
        return (EYE3, [0.0; 3], 0.0);
    }
    let inv_n = 1.0 / (n as f64);
    let mut q_mean = [0.0; 3];
    let mut t_mean = [0.0; 3];
    for i in 0..n {
        for k in 0..3 {
            q_mean[k] += query[i][k];
            t_mean[k] += target[i][k];
        }
    }
    for k in 0..3 {
        q_mean[k] *= inv_n;
        t_mean[k] *= inv_n;
    }

    // Cross-covariance S = sum (target_i - t_mean) (query_i - q_mean)^T
    let mut s = [[0.0; 3]; 3];
    for i in 0..n {
        let tc = sub(target[i], t_mean);
        let qc = sub(query[i], q_mean);
        for r in 0..3 {
            for c in 0..3 {
                s[r][c] += tc[r] * qc[c];
            }
        }
    }

    let (sxx, sxy, sxz) = (s[0][0], s[0][1], s[0][2]);
    let (syx, syy, syz) = (s[1][0], s[1][1], s[1][2]);
    let (szx, szy, szz) = (s[2][0], s[2][1], s[2][2]);

    // Horn's symmetric 4x4 matrix N; largest eigenvector gives optimal proper unit quaternion.
    let n_mat = [
        [sxx + syy + szz, syz - szy, szx - sxz, sxy - syx],
        [syz - szy, sxx - syy - szz, sxy + syx, szx + sxz],
        [szx - sxz, sxy + syx, -sxx + syy - szz, syz + szy],
        [sxy - syx, szx + sxz, syz + szy, -sxx - syy + szz],
    ];
    let (evals, evecs) = jacobi_eigen_4x4(n_mat);
    let mut best_col = 0;
    let mut best_val = evals[0];
    for col in 1..4 {
        if evals[col] > best_val {
            best_val = evals[col];
            best_col = col;
        }
    }
    let mut w = evecs[0][best_col];
    let mut x = evecs[1][best_col];
    let mut y = evecs[2][best_col];
    let mut z = evecs[3][best_col];
    let qn = (w * w + x * x + y * y + z * z).sqrt();
    let r = if qn < 1e-12 {
        EYE3
    } else {
        w /= qn;
        x /= qn;
        y /= qn;
        z /= qn;
        [
            [
                1.0 - 2.0 * (y * y + z * z),
                2.0 * (x * y - w * z),
                2.0 * (x * z + w * y),
            ],
            [
                2.0 * (x * y + w * z),
                1.0 - 2.0 * (x * x + z * z),
                2.0 * (y * z - w * x),
            ],
            [
                2.0 * (x * z - w * y),
                2.0 * (y * z + w * x),
                1.0 - 2.0 * (x * x + y * y),
            ],
        ]
    };

    let rt_mean = apply_rt(t_mean, &r, [0.0; 3]);
    let t = sub(q_mean, rt_mean);
    let mut sum_sq = 0.0;
    for i in 0..n {
        let fitted = apply_rt(target[i], &r, t);
        sum_sq += dist_sq(fitted, query[i]);
    }
    let rmsd = (sum_sq * inv_n).sqrt();
    (r, t, rmsd)
}

/// Dihedral angle in radians for four 3D points (p0, p1, p2, p3).
pub fn dihedral_rad(p0: Vec3, p1: Vec3, p2: Vec3, p3: Vec3) -> f64 {
    let b0 = sub(p0, p1);
    let b1 = sub(p2, p1);
    let b2 = sub(p3, p2);
    let b1_len = norm(b1);
    if b1_len < 1e-9 {
        return 0.0;
    }
    let b1_u = [b1[0] / b1_len, b1[1] / b1_len, b1[2] / b1_len];
    let v = sub(b0, [b1_u[0] * dot(b0, b1_u), b1_u[1] * dot(b0, b1_u), b1_u[2] * dot(b0, b1_u)]);
    let w = sub(b2, [b1_u[0] * dot(b2, b1_u), b1_u[1] * dot(b2, b1_u), b1_u[2] * dot(b2, b1_u)]);
    let x = dot(v, w);
    let y = dot(cross(b1_u, v), w);
    y.atan2(x)
}
