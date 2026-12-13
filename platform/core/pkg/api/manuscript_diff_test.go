package api

import (
	"strings"
	"testing"
)

func TestComputeUnifiedDiffEmitsHunksPastTheOldCap(t *testing.T) {
	base := make([]string, 500)
	cur := make([]string, 500)
	for i := range base {
		base[i] = "line " + itoa(i+1)
		cur[i] = base[i]
	}
	cur[449] = "line 450 CHANGED"
	diff := computeUnifiedDiff(strings.Join(base, "\n"), strings.Join(cur, "\n"), 200)
	if diff == "" {
		t.Fatal("expected a diff")
	}
	if !strings.Contains(diff, "@@ -447,") {
		t.Fatalf("missing hunk header around line 447:\n%s", diff)
	}
	if !strings.Contains(diff, "-line 450") || !strings.Contains(diff, "+line 450 CHANGED") {
		t.Fatalf("hunk does not carry the change:\n%s", diff)
	}
	// Three lines of context on each side.
	if !strings.Contains(diff, " line 447") || !strings.Contains(diff, " line 453") {
		t.Fatalf("context lines missing:\n%s", diff)
	}
}

func TestComputeUnifiedDiffGroupsDistantChangesSeparately(t *testing.T) {
	base := make([]string, 60)
	cur := make([]string, 60)
	for i := range base {
		base[i] = "row " + itoa(i+1)
		cur[i] = base[i]
	}
	cur[4] = "row 5 edited"
	cur[54] = "row 55 edited"
	diff := computeUnifiedDiff(strings.Join(base, "\n"), strings.Join(cur, "\n"), 200)
	if strings.Count(diff, "@@ -") != 2 {
		t.Fatalf("expected two hunks, got:\n%s", diff)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}
