package api_test

// C-13 at the HTTP edge: the schema endpoint serves all six domains and an
// invalid step payload is refused with a field error before dispatch.

import (
	"net/http"
	"strings"
	"testing"
)

func TestMissionSchemasEndpointAndPayloadRefusal(t *testing.T) {
	t.Setenv("KUBONA_MISSION_DIR", t.TempDir())
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	sid := memoryTestSession(t, srv, "mission schemas", "")

	w := doJSON(t, srv, http.MethodGet, "/api/missions/schemas", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("schemas = %d %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, d := range []string{"experiment", "qec", "math", "advantage", "ml", "paper"} {
		if !strings.Contains(body, `"`+d+`"`) {
			t.Fatalf("schema response missing domain %q: %s", d, body)
		}
	}

	mission := map[string]any{
		"mission_id": "mis_schema_01", "session_id": sid, "objective": "schema drill",
		"domain": "qec", "status": "draft", "steps": []any{},
	}
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions", "op-token", map[string]any{"mission": mission}); w.Code != http.StatusOK {
		t.Fatalf("create = %d %s", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_schema_01/start", "op-token", map[string]any{}); w.Code != http.StatusOK {
		t.Fatalf("start = %d %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_schema_01/step", "op-token", map[string]any{
		"action": "qec", "payload": map[string]any{"distance": "three"},
	})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "payload.distance") {
		t.Fatalf("invalid payload must 400 with a field error, got %d %s", w.Code, w.Body.String())
	}
}
