package api_test

// A-09: a mission step must be bound to a named approved plan in approve
// mode. Before the fix the server inferred "approved" from
// ApprovalsGranted > 0 and never consumed the plan, so any approval unlocked
// any step and one plan authorized unlimited steps.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/api"
)

func planDo(t *testing.T, srv *api.Server, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer op-token")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	return w
}

func createApprovedPlan(t *testing.T, srv *api.Server, sid, method string, spec map[string]any) string {
	t.Helper()
	w := planDo(t, srv, http.MethodPost, "/api/sessions/"+sid+"/plans", map[string]any{
		"statement": method + " step", "method": method, "observable": "metric",
		"acceptance_metric": "metric", "stop_rule": "one run", "spec": spec, "budget_usd": 1,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("plan create = %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Plan struct {
			ID string `json:"id"`
		} `json:"plan"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Plan.ID == "" {
		t.Fatalf("plan decode: %v %s", err, w.Body.String())
	}
	if w := planDo(t, srv, http.MethodPatch, "/api/sessions/"+sid+"/plans/"+out.Plan.ID, map[string]any{"status": "approved"}); w.Code != http.StatusOK {
		t.Fatalf("plan approve = %d %s", w.Code, w.Body.String())
	}
	return out.Plan.ID
}

func TestMissionStepBoundToApprovedPlan(t *testing.T) {
	t.Setenv("KUBONA_MISSION_DIR", t.TempDir())
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	sid := memoryTestSession(t, srv, "mission plan binding", "")

	for _, mid := range []string{"mis_plan_1", "mis_plan_2"} {
		mission := map[string]any{
			"mission_id": mid, "session_id": sid, "objective": "bound step",
			"domain": "experiment", "status": "draft", "steps": []any{},
		}
		if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions", "op-token", map[string]any{"mission": mission}); w.Code != http.StatusOK {
			t.Fatalf("create %s = %d %s", mid, w.Code, w.Body.String())
		}
		if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/"+mid+"/start", "op-token", map[string]any{}); w.Code != http.StatusOK {
			t.Fatalf("start %s = %d %s", mid, w.Code, w.Body.String())
		}
	}

	planID := createApprovedPlan(t, srv, sid, "vqe", map[string]any{"molecule": "H2"})

	// A step outside the approved spec is refused.
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_plan_1/step", "op-token", map[string]any{
		"action": "vqe", "plan_id": planID, "payload": map[string]any{"molecule": "LiH"},
	}); w.Code != http.StatusForbidden {
		t.Fatalf("step outside plan must 403, got %d %s", w.Code, w.Body.String())
	}

	// A matching step consumes the plan.
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_plan_1/step", "op-token", map[string]any{
		"action": "vqe", "plan_id": planID, "payload": map[string]any{"molecule": "H2"},
	}); w.Code != http.StatusOK {
		t.Fatalf("matching step = %d %s", w.Code, w.Body.String())
	}

	// The same plan cannot authorize a second step (another mission, still
	// running, so the refusal is the consumed plan and not a mission state).
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_plan_2/step", "op-token", map[string]any{
		"action": "vqe", "plan_id": planID, "payload": map[string]any{"molecule": "H2"},
	}); w.Code != http.StatusConflict {
		t.Fatalf("reused plan must 409, got %d %s", w.Code, w.Body.String())
	}
}
