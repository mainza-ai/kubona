package api

import (
	"net/http"
	"testing"
	"time"
)

func TestMissionRunLargeBudgetQueues202AndEmitsEvent(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	srv, sid, cleanup := newP0TrustServer(t)
	defer cleanup()

	if w := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions", "op-token", map[string]any{
		"mission": map[string]any{
			"mission_id": "mis_async", "session_id": sid,
			"objective": "Run an experiment", "domain": "experiment",
		},
	}); w.Code != http.StatusOK {
		t.Fatalf("create = %d %s", w.Code, w.Body.String())
	}
	if w := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_async/start", "op-token", map[string]any{}); w.Code != http.StatusOK {
		t.Fatalf("start = %d %s", w.Code, w.Body.String())
	}
	res := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_async/run", "op-token", map[string]any{
		"max_steps": 11, "action": "experiment", "payload": map[string]any{"molecule": "H2", "shots": 128},
	})
	if res.Code != http.StatusAccepted {
		t.Fatalf("run = %d %s", res.Code, res.Body.String())
	}
	if !jsonContains(res.Body.String(), `"status":"queued"`) || !jsonContains(res.Body.String(), `"max_steps":11`) {
		t.Fatalf("queued body = %s", res.Body.String())
	}
	// The queued event is synchronous with the enqueue, so it is observable now.
	ev := p0Do(t, srv, http.MethodGet, "/api/sessions/"+sid+"/missions/mis_async/events", "op-token", nil)
	if ev.Code != http.StatusOK || !jsonContains(ev.Body.String(), "mission_queued") {
		t.Fatalf("mission_queued event missing: %d %s", ev.Code, ev.Body.String())
	}
	// Let the worker finish (or fail closed on a missing bridge) before teardown.
	time.Sleep(300 * time.Millisecond)
}
