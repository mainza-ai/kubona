package api_test

import (
	"net/http"
	"testing"
)

func TestMissionRouteStoresServerOwnedState(t *testing.T) {
	t.Setenv("KUBONA_MISSION_DIR", t.TempDir())
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	sid := memoryTestSession(t, srv, "mission api", "")
	mission := map[string]any{
		"mission_id": "mis_api123", "session_id": sid, "objective": "measure H2",
		"domain": "experiment", "status": "completed", "steps": []any{},
	}
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions", "op-token", map[string]any{"mission": mission})
	if w.Code != http.StatusOK {
		t.Fatalf("post = %d %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/missions", "", nil)
	if w.Code != http.StatusOK || !contains(w.Body.String(), "mis_api123") {
		t.Fatalf("list = %d %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/missions/mis_api123", "", nil)
	if w.Code != http.StatusOK || !contains(w.Body.String(), "measure H2") {
		t.Fatalf("get = %d %s", w.Code, w.Body.String())
	}
}

func TestMissionRouteRejectsWrongSessionAndInvalidID(t *testing.T) {
	t.Setenv("KUBONA_MISSION_DIR", t.TempDir())
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	sid := memoryTestSession(t, srv, "mission api bad", "")
	bad := map[string]any{"mission_id": "mis_bad", "session_id": "other", "objective": "x", "status": "draft"}
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions", "op-token", map[string]any{"mission": bad}); w.Code != http.StatusBadRequest {
		t.Fatalf("wrong session = %d %s", w.Code, w.Body.String())
	}
	bad["session_id"] = sid
	bad["mission_id"] = "mis_../evil"
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions", "op-token", map[string]any{"mission": bad}); w.Code != http.StatusBadRequest {
		t.Fatalf("bad id = %d %s", w.Code, w.Body.String())
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
