package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLedgerVerifyReturnsMerkleProofs(t *testing.T) {
	srv, l, cleanup := setupIdemServer(t)
	defer cleanup()
	h := srv.Handler()
	sid := idemSession(t, h, "merkle-proof")
	var eventID int64
	if err := l.DB().QueryRow(`SELECT MIN(id) FROM ledger_events WHERE session_id = ?`, sid).Scan(&eventID); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet,
		fmt.Sprintf("/api/ledger/verify?session_id=%s&inclusion_event_id=%d&consistency_old_size=1", sid, eventID), nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("verify failed: %d %s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["ok"] != true {
		t.Fatalf("expected ok=true, got %v", out)
	}
	if _, ok := out["inclusion_proof"]; !ok {
		t.Fatalf("expected inclusion proof in response: %v", out)
	}
	if _, ok := out["consistency_proof"]; !ok {
		t.Fatalf("expected consistency proof in response: %v", out)
	}
	// Bad proof query values are rejected as bad_request, not silently ignored.
	req = httptest.NewRequest(http.MethodGet, "/api/ledger/verify?inclusion_event_id=0", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-positive inclusion_event_id, got %d", w.Code)
	}
}
