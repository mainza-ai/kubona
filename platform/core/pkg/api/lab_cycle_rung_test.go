package api_test

// A-06: POST /api/lab/cycle refuses a client-claimed rung0_to_3_passed when
// the server cannot verify it from a settled, server-measured QEC run.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func labCyclePost(t *testing.T, h http.Handler, sid string, proposal map[string]any) (int, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{
		"session_id": sid, "campaign_id": "camp-1", "proposals": []any{proposal},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/lab/cycle", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer op-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestLabCycleRefusesUnverifiableRungClaim(t *testing.T) {
	srv, l, cleanup := setupIdemServer(t)
	defer cleanup()
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	h := srv.Handler()
	sid := idemSession(t, h, "rung drill")

	// execute=act so the autonomy gate is not what refuses.
	raw, _ := json.Marshal(map[string]any{"stages": map[string]any{"execute": "act"}})
	req := httptest.NewRequest(http.MethodPut, "/api/sessions/"+sid+"/autonomy", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer op-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("autonomy: %d %s", w.Code, w.Body.String())
	}

	base := map[string]any{
		"proposal_id": "p-claim", "code_family": "steane", "schedule_id": "s1",
		"noise_model": "si1000", "decoder": "bplsd", "p_physical": 0.003,
		"rounds": 2, "basis": "z", "rung0_to_3_passed": true,
		"n": 7, "k": 1, "d_proved": 3,
	}
	// No settled run and no matrices: the claim cannot be verified.
	code, out := labCyclePost(t, h, sid, mergeMap(base, map[string]any{"code_canonical_hash": "hash-unknown"}))
	if code != http.StatusBadRequest {
		t.Fatalf("unverifiable rung claim must 400, got %d %v", code, out)
	}

	// A settled, server-measured run for the hash makes the claim verifiable.
	if _, err := l.DB().Exec(
		`INSERT INTO qec_runs (run_id, session_id, code_canonical_hash, n, k, d_proved, execution_status, measurement_status, provenance_tier)
		 VALUES (?, ?, ?, ?, ?, ?, 'completed', 'valid', 'server_measured')`,
		"run-rung-1", sid, "hash-real", 7, 1, 3); err != nil {
		t.Fatalf("seed qec run: %v", err)
	}
	code, out = labCyclePost(t, h, sid, mergeMap(base, map[string]any{"proposal_id": "p-real", "code_canonical_hash": "hash-real"}))
	if code == http.StatusBadRequest {
		t.Fatalf("verified rung claim must not 400, got %d %v", code, out)
	}
}

func mergeMap(a, b map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}
