package api_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestMissionRouteStoresServerOwnedState(t *testing.T) {
	t.Setenv("KUBONA_MISSION_DIR", t.TempDir())
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	sid := memoryTestSession(t, srv, "mission api", "")
	mission := map[string]any{
		"mission_id": "mis_api123", "session_id": sid, "objective": "measure H2",
		"domain": "experiment", "status": "draft", "steps": []any{},
	}
	// P0.1: client attempting to create a mission as "completed" is rejected.
	badCompleted := map[string]any{
		"mission_id": "mis_api_forged", "session_id": sid, "objective": "measure H2",
		"domain": "experiment", "status": "completed", "steps": []any{},
	}
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions", "op-token", map[string]any{"mission": badCompleted}); w.Code != http.StatusBadRequest {
		t.Fatalf("forged completed create = %d %s, want 400", w.Code, w.Body.String())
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

func TestMissionClonePreservesSourceAndResetsHistory(t *testing.T) {
	t.Setenv("KUBONA_MISSION_DIR", t.TempDir())
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	sid := memoryTestSession(t, srv, "mission clone", "")
	mission := map[string]any{
		"mission_id": "mis_clone_src", "session_id": sid, "objective": "retry H2 accuracy",
		"domain": "experiment", "status": "draft", "novelty_class": "reproduction", "steps": []any{},
		"constraints": map[string]any{"budget_usd": 2.0},
	}
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions", "op-token", map[string]any{"mission": mission}); w.Code != http.StatusOK {
		t.Fatalf("create = %d %s", w.Code, w.Body.String())
	}
	// Terminal state first: stop is allowed from draft.
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_clone_src/stop", "op-token", map[string]any{}); w.Code != http.StatusOK {
		t.Fatalf("stop = %d %s", w.Code, w.Body.String())
	}
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_clone_src/clone", "op-token", map[string]any{"mission_id": "mis_clone_dst"})
	if w.Code != http.StatusOK || !contains(w.Body.String(), "mis_clone_dst") {
		t.Fatalf("clone = %d %s", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/missions/mis_clone_dst", "", nil); w.Code != http.StatusOK {
		t.Fatalf("get clone = %d %s", w.Code, w.Body.String())
	} else if body := w.Body.String(); !contains(body, `"status":"draft"`) || !contains(body, `"cloned_from":"mis_clone_src"`) {
		t.Fatalf("clone doc = %s", body)
	}
	// Source remains terminal and immutable.
	if w := doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/missions/mis_clone_src", "", nil); !contains(w.Body.String(), `"status":"aborted"`) {
		t.Fatalf("source mutated: %s", w.Body.String())
	}
	// Reusing the clone id is a conflict, not a silent overwrite.
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_clone_src/clone", "op-token", map[string]any{"mission_id": "mis_clone_dst"}); w.Code != http.StatusConflict {
		t.Fatalf("duplicate clone = %d %s", w.Code, w.Body.String())
	}
	// A checkpoint that does not belong to the source is refused.
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_clone_src/clone", "op-token", map[string]any{"mission_id": "mis_clone_cp", "from_checkpoint": "cp_missing"}); w.Code != http.StatusNotFound {
		t.Fatalf("unknown checkpoint = %d %s", w.Code, w.Body.String())
	}
}

func TestMissionExperimentStepUsesJobRailAndReportsInputError(t *testing.T) {
	t.Setenv("KUBONA_MISSION_DIR", t.TempDir())
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	sid := memoryTestSession(t, srv, "mission anchored step", "")
	mission := map[string]any{
		"mission_id": "mis_anchor_01", "session_id": sid, "objective": "measure H2",
		"domain": "experiment", "status": "draft", "steps": []any{},
	}
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions", "op-token", map[string]any{"mission": mission}); w.Code != http.StatusOK {
		t.Fatalf("create = %d %s", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_anchor_01/start", "op-token", map[string]any{}); w.Code != http.StatusOK {
		t.Fatalf("start = %d %s", w.Code, w.Body.String())
	}
	// P0.4: mission step honors session execute autonomy; enable execute=act for this drill.
	if w := doJSON(t, srv, http.MethodPut, "/api/sessions/"+sid+"/autonomy", "op-token", map[string]any{
		"stages": map[string]any{"execute": "act"},
	}); w.Code != http.StatusOK {
		t.Fatalf("set autonomy = %d %s", w.Code, w.Body.String())
	}
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_anchor_01/step", "op-token", map[string]any{
		"action": "experiment", "payload": map[string]any{"shots": 8},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("step = %d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !contains(body, `"status":"failed"`) || !contains(body, "input_error") || !contains(body, "shots") {
		t.Fatalf("anchored input failure not reported honestly: %s", body)
	}
}

func TestMissionObjectiveLengthIsBounded(t *testing.T) {
	t.Setenv("KUBONA_MISSION_DIR", t.TempDir())
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	sid := memoryTestSession(t, srv, "mission objective cap", "")
	long := strings.Repeat("x", 501)
	w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions", "op-token", map[string]any{
		"mission": map[string]any{
			"mission_id": "mis_long_obj", "session_id": sid, "objective": long, "domain": "experiment",
		},
	})
	if w.Code != http.StatusBadRequest || !contains(w.Body.String(), "too long") {
		t.Fatalf("long objective = %d %s", w.Code, w.Body.String())
	}
}
