package api_test

// E-05 acceptance: lens operations are indexed (owner lookup without an event
// scan) and a locally cached frame is served by operation id with traversal
// refusal. An absent frame is an honest 404.

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestObservatoryLensOperationIndexAndLocalFrame(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("KUBONA_STATE_DIR", stateDir)
	t.Setenv("KUBONA_ARTIFACTS_DIR", filepath.Join(stateDir, "artifacts"))
	srv, cleanup := setupManuscriptServer(t, nil)
	defer cleanup()
	sid := createSession(t, srv, "default")

	const opID = "op_lens_c11"
	if err := srv.Ledger().UpsertLensOperation(opID, sid, "lens", "resolved", []string{"https://storage.googleapis.com/a.png"}); err != nil {
		t.Fatalf("upsert lens: %v", err)
	}
	if owner, ok := srv.Ledger().FindSessionByLensOperationID(opID); !ok || owner != sid {
		t.Fatalf("indexed owner = %q,%v want %q", owner, ok, sid)
	}

	frameDir := filepath.Join(stateDir, "artifacts", opID)
	if err := os.MkdirAll(frameDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	png := []byte("\x89PNG\r\n\x1a\nframe")
	if err := os.WriteFile(filepath.Join(frameDir, "frame-0.png"), png, 0o600); err != nil {
		t.Fatalf("write frame: %v", err)
	}

	w := doJSON(t, srv, http.MethodGet, "/api/observatory/lens/local?operation_id="+opID+"&frame=0", "op-token", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("local frame = %d: %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Content-Type") != "image/png" || w.Body.Len() != len(png) {
		t.Fatalf("local frame body = %d bytes, ct=%q", w.Body.Len(), w.Header().Get("Content-Type"))
	}

	if w := doJSON(t, srv, http.MethodGet, "/api/observatory/lens/local?operation_id="+opID+"&frame=9", "op-token", nil); w.Code != http.StatusNotFound {
		t.Fatalf("missing frame = %d, want 404: %s", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, http.MethodGet, "/api/observatory/lens/local?operation_id=../etc&frame=0", "op-token", nil); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid operation = %d, want 400: %s", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, http.MethodGet, "/api/observatory/lens/local?operation_id=op_unknown&frame=0", "op-token", nil); w.Code != http.StatusNotFound {
		t.Fatalf("unknown operation = %d, want 404: %s", w.Code, w.Body.String())
	}
}
