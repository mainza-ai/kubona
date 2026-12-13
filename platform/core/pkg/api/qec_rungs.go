package api

// A-06: the Blackboard rung 0-3 gate was a client boolean. The server now
// computes it from server-owned evidence and never echoes the caller's claim:
//
//	rung 0  parameters are well-formed (n>0, 0<k<n, 2<=d<=n)
//	rung 1  CSS orthogonality Hx·Hzᵀ = 0 over GF(2)   (parity matrices)
//	rung 2  rank(Hx)+rank(Hz) = n-k                   (parity matrices)
//	rung 3  the distance claim is backed by a settled server-measured QEC run
//	        on the same canonical hash, and Singleton + Hamming bounds hold.
//
// Parity matrices are optional. Without them rungs 1-2 cannot be checked, so
// a code can only pass when a settled run proves its parameters. The distance
// is never recomputed here: qec_distance is the rail that proves it.

import (
	"fmt"
	"math/big"
	"strings"
)

type qecRungVerdict struct {
	Passed bool           `json:"passed"`
	Source string         `json:"source"`
	Rungs  map[string]any `json:"rungs"`
}

// gf2Rank is the rank of a binary matrix over GF(2).
func gf2Rank(rows [][]int, n int) int {
	mat := make([][]int, 0, len(rows))
	for _, r := range rows {
		cp := make([]int, n)
		for i := 0; i < n && i < len(r); i++ {
			cp[i] = r[i] & 1
		}
		mat = append(mat, cp)
	}
	rank := 0
	for col := 0; col < n && rank < len(mat); col++ {
		pivot := -1
		for r := rank; r < len(mat); r++ {
			if mat[r][col] == 1 {
				pivot = r
				break
			}
		}
		if pivot < 0 {
			continue
		}
		mat[rank], mat[pivot] = mat[pivot], mat[rank]
		for r := 0; r < len(mat); r++ {
			if r != rank && mat[r][col] == 1 {
				for c := col; c < n; c++ {
					mat[r][c] ^= mat[rank][c]
				}
			}
		}
		rank++
	}
	return rank
}

// gf2Orthogonal reports whether every row of a is orthogonal to every row of b.
func gf2Orthogonal(a, b [][]int) bool {
	for _, ra := range a {
		for _, rb := range b {
			dot := 0
			for i := 0; i < len(ra) && i < len(rb); i++ {
				dot ^= (ra[i] & 1) & (rb[i] & 1)
			}
			if dot != 0 {
				return false
			}
		}
	}
	return true
}

// hammingBoundOK checks the quantum Hamming bound 2^k·Σ_{j≤t} C(n,j) ≤ 2^n
// with t = floor((d-1)/2). Exact big-integer arithmetic: no overflow cutoffs.
func hammingBoundOK(n, k, d int) bool {
	if n <= 0 || k <= 0 || d < 2 || k > n {
		return false
	}
	t := (d - 1) / 2
	v := big.NewInt(0)
	c := big.NewInt(1)
	for j := 0; j <= t; j++ {
		if j > 0 {
			c.Mul(c, big.NewInt(int64(n-j+1)))
			c.Div(c, big.NewInt(int64(j)))
		}
		v.Add(v, c)
	}
	lhs := new(big.Int).Lsh(v, uint(k))
	rhs := new(big.Int).Lsh(big.NewInt(1), uint(n))
	return lhs.Cmp(rhs) <= 0
}

// settledQecRunForCode returns the newest settled, server-measured run for a
// canonical code hash in this session.
func (s *Server) settledQecRunForCode(sessionID, hash string) (n, k, d int, ok bool) {
	hash = strings.TrimSpace(hash)
	if hash == "" || s.ledger == nil {
		return 0, 0, 0, false
	}
	err := s.ledger.DB().QueryRow(
		`SELECT n, k, d_proved FROM qec_runs
		 WHERE session_id = ? AND code_canonical_hash = ?
		   AND execution_status = 'completed' AND measurement_status = 'valid'
		   AND provenance_tier = 'server_measured'
		 ORDER BY created_at DESC LIMIT 1`, sessionID, hash).Scan(&n, &k, &d)
	if err != nil {
		return 0, 0, 0, false
	}
	return n, k, d, true
}

// evaluateQecRungs computes rung 0-3 from server evidence. runN/runK/runD are
// from a settled run (haveRun=false when none).
func evaluateQecRungs(n, k, d int, hx, hz [][]int, runN, runK, runD int, haveRun bool) qecRungVerdict {
	rungs := map[string]any{}
	passed := true
	ok := func(name, reason string) { rungs[name] = "passed: " + reason }
	fail := func(name, reason string) {
		rungs[name] = "failed: " + reason
		passed = false
	}

	if n > 0 && k > 0 && k < n && d >= 2 && d <= n {
		ok("rung0_parameters", fmt.Sprintf("[[%d,%d,%d]] is well-formed", n, k, d))
	} else {
		fail("rung0_parameters", fmt.Sprintf("invalid parameters [[%d,%d,%d]]", n, k, d))
	}

	haveMatrices := len(hx) > 0 || len(hz) > 0
	if haveMatrices {
		shapeOK := true
		for _, rows := range [][][]int{hx, hz} {
			for _, row := range rows {
				if len(row) != n {
					shapeOK = false
				}
			}
		}
		if !shapeOK {
			fail("rung1_css_orthogonal", "parity matrix row length must equal n")
			fail("rung2_rank_k", "parity matrix row length must equal n")
		} else {
			if gf2Orthogonal(hx, hz) {
				ok("rung1_css_orthogonal", "Hx·Hzᵀ = 0 over GF(2)")
			} else {
				fail("rung1_css_orthogonal", "Hx·Hzᵀ ≠ 0: not a CSS code")
			}
			rank := gf2Rank(hx, n) + gf2Rank(hz, n)
			if rank == n-k {
				ok("rung2_rank_k", fmt.Sprintf("rank(Hx)+rank(Hz)=%d=n-k", rank))
			} else {
				fail("rung2_rank_k", fmt.Sprintf("rank(Hx)+rank(Hz)=%d but n-k=%d", rank, n-k))
			}
		}
	}

	if haveRun {
		if runN == n && runK == k && runD >= d {
			ok("rung3_distance", fmt.Sprintf("settled run proved [[%d,%d,%d]]", runN, runK, runD))
		} else {
			fail("rung3_distance", fmt.Sprintf("settled run is [[%d,%d,%d]], claim is [[%d,%d,%d]]", runN, runK, runD, n, k, d))
		}
	} else if haveMatrices {
		fail("rung3_distance", "distance is not derived from parity matrices: a settled qec run or qec_distance job is required")
	} else {
		fail("rung3_distance", "no settled server-measured qec run for this code hash")
	}

	if k <= n-d+1 {
		ok("rung3_singleton", fmt.Sprintf("k=%d <= n-d+1=%d", k, n-d+1))
	} else {
		fail("rung3_singleton", fmt.Sprintf("k=%d > n-d+1=%d", k, n-d+1))
	}
	if hammingBoundOK(n, k, d) {
		ok("rung3_hamming", "quantum Hamming bound holds")
	} else {
		fail("rung3_hamming", "quantum Hamming bound violated")
	}

	source := "none"
	switch {
	case haveMatrices && haveRun:
		source = "matrices+settled_run"
	case haveMatrices:
		source = "matrices"
	case haveRun:
		source = "settled_run"
	}
	return qecRungVerdict{Passed: passed, Source: source, Rungs: rungs}
}
