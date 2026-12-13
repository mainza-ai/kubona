package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestMissionObjectiveKeepsRawValueWithParenthesisWarning(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	srv, sid, cleanup := newP0TrustServer(t)
	defer cleanup()

	created := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions", "op-token", map[string]any{
		"mission": map[string]any{
			"mission_id": "mis_c18",
			"session_id": sid,
			"objective":  "Verify H2 chemical accuracy (I4| \u2264 1.6 mHa",
			"domain":     "experiment",
		},
	})
	if created.Code != http.StatusOK {
		t.Fatalf("create = %d %s", created.Code, created.Body.String())
	}
	if !strings.Contains(created.Body.String(), "unbalanced parentheses") {
		t.Fatalf("create must return a warning: %s", created.Body.String())
	}
	got := p0Do(t, srv, http.MethodGet, "/api/sessions/"+sid+"/missions/mis_c18", "op-token", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("get = %d %s", got.Code, got.Body.String())
	}
	body := got.Body.String()
	if !strings.Contains(body, "Verify H2 chemical accuracy (I4|") {
		t.Fatalf("raw objective must be preserved: %s", body)
	}
	if !strings.Contains(body, "objective_warning") || !strings.Contains(body, "unbalanced parentheses") {
		t.Fatalf("warning must persist on the mission: %s", body)
	}
}
