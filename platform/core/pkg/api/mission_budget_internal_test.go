package api

import (
	"net/http"
	"testing"
)

func TestMissionBudgetCommitsHydratesAndRefusesOverBudgetStep(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	srv, sid, cleanup := newP0TrustServer(t)
	defer cleanup()

	created := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions", "op-token", map[string]any{
		"mission": map[string]any{
			"mission_id": "mis_budget", "session_id": sid,
			"objective": "Budget-bounded run", "domain": "experiment",
			"budget_committed_usd": 1.0,
		},
	})
	if created.Code != http.StatusOK {
		t.Fatalf("create = %d %s", created.Code, created.Body.String())
	}
	got := p0Do(t, srv, http.MethodGet, "/api/sessions/"+sid+"/missions/mis_budget", "op-token", nil)
	if got.Code != http.StatusOK || !jsonContains(got.Body.String(), `"budget_committed_usd":1`) {
		t.Fatalf("budget not hydrated: %d %s", got.Code, got.Body.String())
	}
	p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_budget/start", "op-token", map[string]any{})
	over := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_budget/step", "op-token", map[string]any{
		"action": "experiment", "payload": map[string]any{"molecule": "H2", "budget_usd": 2.0},
	})
	if over.Code != http.StatusForbidden || !jsonContains(over.Body.String(), "ceiling_exceeded") {
		t.Fatalf("over-budget step = %d %s", over.Code, over.Body.String())
	}
}
