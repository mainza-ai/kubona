package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func bioAlignTestPDB(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteString(fmt.Sprintf(
			"ATOM  %5d  CA  ALA A%4d    %8.3f%8.3f%8.3f  1.00%6.2f           C\n",
			i+1, i+1, float64(i)*1.5, 2.3, 0.0, 20.0+float64(i),
		))
	}
	b.WriteString("END\n")
	return b.String()
}

func TestBioAlignExperimentKindMapping(t *testing.T) {
	jobType, ok := experimentJobType("bio_align")
	if !ok || jobType != "bio_align" {
		t.Fatalf("experimentJobType(bio_align) = %q ok=%v", jobType, ok)
	}
}

func TestValidateBioAlignSpecFailClosed(t *testing.T) {
	pdb := bioAlignTestPDB(12)
	valid := map[string]any{
		"kind": "bio_align", "mode": "align", "budget_usd": 1.0,
		"query":  map[string]any{"id": "q", "data": pdb, "format": "pdb"},
		"target": map[string]any{"id": "t", "data": pdb, "format": "pdb"},
	}
	if _, err := validateExperimentRequest(valid, "bio_align", 1.0); err != nil {
		t.Fatalf("valid bio_align spec refused: %v", err)
	}
	search := map[string]any{
		"kind": "bio_align", "mode": "search", "top_k": float64(3),
		"query": map[string]any{"id": "q", "data": pdb, "format": "pdb"},
		"targets": []any{
			map[string]any{"id": "t1", "data": pdb, "format": "pdb"},
			map[string]any{"id": "t2", "data": pdb, "format": "pdb"},
		},
	}
	if _, err := validateExperimentRequest(search, "bio_align", 1.0); err != nil {
		t.Fatalf("valid bio_align search spec refused: %v", err)
	}
	oversized := strings.Repeat("x", maxBioAlignStructureBytes+1)
	tooMany := make([]any, 0, maxBioAlignTargets+1)
	for i := 0; i < maxBioAlignTargets+1; i++ {
		tooMany = append(tooMany, map[string]any{"id": fmt.Sprintf("t%d", i), "data": pdb, "format": "pdb"})
	}
	cases := []struct {
		name string
		spec map[string]any
		want string
	}{
		{"missing query", map[string]any{"kind": "bio_align", "target": map[string]any{"data": pdb}}, "query must be an object"},
		{"missing target", map[string]any{"kind": "bio_align", "query": map[string]any{"data": pdb}}, "requires target"},
		{"bad mode", map[string]any{"kind": "bio_align", "mode": "bogus", "query": map[string]any{"data": pdb}, "target": map[string]any{"data": pdb}}, "mode must be"},
		{"bad alignment_mode", map[string]any{"kind": "bio_align", "alignment_mode": "warp", "query": map[string]any{"data": pdb}, "target": map[string]any{"data": pdb}}, "alignment_mode must be"},
		{"bad engine", map[string]any{"kind": "bio_align", "engine": "magic", "query": map[string]any{"data": pdb}, "target": map[string]any{"data": pdb}}, "engine must be"},
		{"empty data", map[string]any{"kind": "bio_align", "query": map[string]any{"data": " "}, "target": map[string]any{"data": pdb}}, "query.data must be non-empty"},
		{"oversized structure", map[string]any{"kind": "bio_align", "query": map[string]any{"data": oversized}, "target": map[string]any{"data": pdb}}, "per-structure limit"},
		{"bad format", map[string]any{"kind": "bio_align", "query": map[string]any{"data": pdb, "format": "xyz"}, "target": map[string]any{"data": pdb}}, "format must be one of"},
		{"non-string chain", map[string]any{"kind": "bio_align", "query": map[string]any{"data": pdb, "chain": 4}, "target": map[string]any{"data": pdb}}, "chain must be a string"},
		{"bad structure_ref", map[string]any{"kind": "bio_align", "query": map[string]any{"structure_ref": "not-a-sha"}, "target": map[string]any{"data": pdb}}, "64-character lowercase hex"},
		{"align multiple targets", map[string]any{"kind": "bio_align", "mode": "align", "query": map[string]any{"data": pdb}, "targets": []any{map[string]any{"data": pdb}, map[string]any{"data": pdb}}}, "exactly one target"},
		{"msta too few targets", map[string]any{"kind": "bio_align", "mode": "msta", "query": map[string]any{"data": pdb}, "targets": []any{map[string]any{"data": pdb}}}, "at least 2 targets"},
		{"too many targets", map[string]any{"kind": "bio_align", "mode": "search", "query": map[string]any{"data": pdb}, "targets": tooMany}, "at most 64 targets"},
		{"duplicate ids", map[string]any{"kind": "bio_align", "mode": "search", "query": map[string]any{"id": "q", "data": pdb}, "targets": []any{map[string]any{"id": "q", "data": pdb}}}, "unique"},
		{"bad top_k", map[string]any{"kind": "bio_align", "mode": "search", "top_k": float64(0), "query": map[string]any{"data": pdb}, "target": map[string]any{"data": pdb}}, "top_k must be an integer"},
		{"bad mask bool", map[string]any{"kind": "bio_align", "mask_low_confidence": "true", "query": map[string]any{"data": pdb}, "target": map[string]any{"data": pdb}}, "mask_low_confidence must be a boolean"},
	}
	for _, tc := range cases {
		tc.spec["budget_usd"] = 1.0
		if _, err := validateExperimentRequest(tc.spec, "bio_align", 1.0); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: got %v, want %q", tc.name, err, tc.want)
		}
	}
	// New v2 modes (flexible, circular_permutation, multimer, local_motif, msta, structure_ref) must pass validation.
	for _, validV2 := range []map[string]any{
		{
			"kind": "bio_align", "mode": "align", "alignment_mode": "flexible", "budget_usd": 1.0,
			"include_superposed_pdb": true, "include_sequence_alignment": true,
			"query":  map[string]any{"id": "q", "data": pdb, "chains": []any{"A", "B"}, "domain_index": float64(1)},
			"target": map[string]any{"id": "t", "structure_ref": strings.Repeat("a", 64)},
		},
		{
			"kind": "bio_align", "mode": "multimer", "budget_usd": 1.0,
			"query":  map[string]any{"id": "q", "data": pdb},
			"target": map[string]any{"id": "t", "data": pdb},
		},
		{
			"kind": "bio_align", "mode": "local_motif", "budget_usd": 1.0,
			"query":  map[string]any{"id": "q", "data": pdb},
			"target": map[string]any{"id": "t", "data": pdb},
		},
		{
			"kind": "bio_align", "mode": "msta", "budget_usd": 1.0,
			"query": map[string]any{"id": "q", "data": pdb},
			"targets": []any{
				map[string]any{"id": "t1", "data": pdb},
				map[string]any{"id": "t2", "data": pdb},
			},
		},
	} {
		if _, err := validateExperimentRequest(validV2, "bio_align", 1.0); err != nil {
			t.Fatalf("valid bio_align v2 spec refused: %v", err)
		}
	}
}

func TestExperimentRouteRejectsMalformedBioAlignBeforeQueue(t *testing.T) {
	srv, _, cleanup := replanHookTestServer(t, "test_bioalign_route.db")
	defer cleanup()
	sess, err := srv.sessionMgr.CreateSession("bio-align refusal", 50, "")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{
		"session_id": sess.ID, "kind": "bio_align", "budget_usd": 1,
		"spec": map[string]any{"kind": "bio_align", "query": map[string]any{"data": ""}, "target": map[string]any{"data": "ATOM"}},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/experiments", bytes.NewReader(body))
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "query.data") {
		t.Fatalf("malformed bio_align must fail before queue: %d %s", w.Code, w.Body.String())
	}
}
