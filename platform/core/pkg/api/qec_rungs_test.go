package api

// A-06: the rung 0-3 verdict is computed from server evidence, never a client
// boolean.

import "testing"

// Steane [[7,1,3]] CSS code: Hx = Hz = the [7,4] Hamming parity matrix.
var steaneH = [][]int{
	{1, 1, 1, 1, 0, 0, 0},
	{1, 1, 0, 0, 1, 1, 0},
	{1, 0, 1, 0, 1, 0, 1},
}

func TestQecRungsValidCodeWithSettledRun(t *testing.T) {
	v := evaluateQecRungs(7, 1, 3, steaneH, steaneH, 7, 1, 3, true)
	if !v.Passed {
		t.Fatalf("valid Steane code with a settled run must pass: %v", v.Rungs)
	}
	if v.Source != "matrices+settled_run" {
		t.Fatalf("source = %q", v.Source)
	}
}

func TestQecRungsRejectsNonOrthogonalMatrices(t *testing.T) {
	hx := [][]int{{1, 0, 0, 0, 0, 0, 0}}
	hz := [][]int{{1, 0, 0, 0, 0, 0, 0}}
	v := evaluateQecRungs(7, 1, 3, hx, hz, 7, 1, 3, true)
	if v.Passed {
		t.Fatal("Hx·Hzᵀ ≠ 0 must fail rung 1")
	}
	if got, _ := v.Rungs["rung1_css_orthogonal"].(string); got == "" || got[:7] != "failed:" {
		t.Fatalf("rung1 = %v", v.Rungs["rung1_css_orthogonal"])
	}
}

func TestQecRungsRejectsRankMismatch(t *testing.T) {
	hx := [][]int{{1, 0, 0, 0, 0, 0, 0}}
	v := evaluateQecRungs(7, 1, 3, hx, nil, 7, 1, 3, true)
	if v.Passed {
		t.Fatal("rank(Hx)+rank(Hz) ≠ n-k must fail rung 2")
	}
}

func TestQecRungsRejectsSingletonViolation(t *testing.T) {
	v := evaluateQecRungs(5, 3, 4, nil, nil, 5, 3, 4, true)
	if v.Passed {
		t.Fatal("k > n-d+1 must fail the Singleton check")
	}
}

func TestQecRungsRejectsNoEvidence(t *testing.T) {
	v := evaluateQecRungs(7, 1, 3, nil, nil, 0, 0, 0, false)
	if v.Passed {
		t.Fatal("no matrices and no settled run must fail")
	}
	if v.Source != "none" {
		t.Fatalf("source = %q", v.Source)
	}
}

func TestQecRungsRejectsDistanceClaimBeyondRun(t *testing.T) {
	v := evaluateQecRungs(7, 1, 5, nil, nil, 7, 1, 3, true)
	if v.Passed {
		t.Fatal("a run that proved d=3 cannot back a d=5 claim")
	}
}
