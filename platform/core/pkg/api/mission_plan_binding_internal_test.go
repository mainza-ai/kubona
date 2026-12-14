package api

// A-15: the copilot step_mission tool shares the mission plan binding. It used
// to infer an approved plan from ApprovalsGranted and never consumed it.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/supervisor"
	"github.com/mainza-ai/kubona/core/pkg/tools"
	"github.com/mainza-ai/kubona/core/pkg/watchdog"
)

func TestCopilotStepMissionBindsPlan(t *testing.T) {
	t.Setenv("KUBONA_MISSION_DIR", t.TempDir())
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "1")
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	l, err := ledger.OpenLedger(t.TempDir() + "/copilot-plan.db")
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	defer l.Close()
	sm := session.NewManager(l)
	jr := jobs.NewRunner(l, nil, 1)
	sup := supervisor.NewSupervisor(l)
	wd := watchdog.NewTaskWatchdog(l, sup)
	srv := NewServer(l, sm, jr, sup, wd)
	h := srv.Handler()

	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
		req.Header.Set("Authorization", "Bearer op-token")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}

	w := do(http.MethodPost, "/api/sessions", `{"title":"copilot plan"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("session: %d %s", w.Code, w.Body.String())
	}
	var sess struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &sess)
	sid := sess.ID

	const mid = "mis_copilot_plan"
	if w := do(http.MethodPost, "/api/sessions/"+sid+"/missions",
		fmt.Sprintf(`{"mission":{"mission_id":%q,"session_id":%q,"objective":"bound copilot step","domain":"experiment","status":"draft","steps":[]}}`, mid, sid)); w.Code != http.StatusOK {
		t.Fatalf("mission: %d %s", w.Code, w.Body.String())
	}
	if w := do(http.MethodPost, "/api/sessions/"+sid+"/missions/"+mid+"/start", `{}`); w.Code != http.StatusOK {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}

	w = do(http.MethodPost, "/api/sessions/"+sid+"/plans",
		`{"statement":"vqe H2","method":"vqe","observable":"energy","acceptance_metric":"energy","stop_rule":"one run","spec":{"molecule":"H2"},"budget_usd":1}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("plan: %d %s", w.Code, w.Body.String())
	}
	var planOut struct {
		Plan struct {
			ID string `json:"id"`
		} `json:"plan"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &planOut)
	planID := planOut.Plan.ID
	if w := do(http.MethodPatch, "/api/sessions/"+sid+"/plans/"+planID, `{"status":"approved"}`); w.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", w.Code, w.Body.String())
	}

	stepArgs := func(payload string) string {
		return fmt.Sprintf(`{"session_id":%q,"mission_id":%q,"action":"vqe","plan_id":%q,"payload":%s}`, sid, mid, planID, payload)
	}
	dispatch := func(payload string) error {
		_, err := srv.toolRegistry.Dispatch(context.Background(), CopilotRole, tools.Call{
			ID: "call-1", Name: "step_mission", Arguments: stepArgs(payload),
		})
		return err
	}

	// Outside the approved spec: refused by the shared binding.
	if err := dispatch(`{"molecule":"LiH"}`); err == nil || !strings.Contains(err.Error(), "does not match approved plan") {
		t.Fatalf("copilot step outside plan = %v", err)
	}

	// Consume the plan through the HTTP rail, then the copilot path must
	// refuse the same plan (single use), not silently re-approve it.
	if w := do(http.MethodPost, "/api/sessions/"+sid+"/missions/"+mid+"/step",
		fmt.Sprintf(`{"action":"vqe","plan_id":%q,"payload":{"molecule":"H2"}}`, planID)); w.Code != http.StatusOK {
		t.Fatalf("http bound step: %d %s", w.Code, w.Body.String())
	}
	// A second running mission isolates the plan refusal from the first
	// mission's post-step status.
	const mid2 = "mis_copilot_plan_2"
	if w := do(http.MethodPost, "/api/sessions/"+sid+"/missions",
		fmt.Sprintf(`{"mission":{"mission_id":%q,"session_id":%q,"objective":"second bound step","domain":"experiment","status":"draft","steps":[]}}`, mid2, sid)); w.Code != http.StatusOK {
		t.Fatalf("mission 2: %d %s", w.Code, w.Body.String())
	}
	if w := do(http.MethodPost, "/api/sessions/"+sid+"/missions/"+mid2+"/start", `{}`); w.Code != http.StatusOK {
		t.Fatalf("start 2: %d %s", w.Code, w.Body.String())
	}
	_, err = srv.toolRegistry.Dispatch(context.Background(), CopilotRole, tools.Call{
		ID: "call-2", Name: "step_mission",
		Arguments: fmt.Sprintf(`{"session_id":%q,"mission_id":%q,"action":"vqe","plan_id":%q,"payload":{"molecule":"H2"}}`, sid, mid2, planID),
	})
	if err == nil || !strings.Contains(err.Error(), "cannot be executed") {
		t.Fatalf("copilot reuse of a consumed plan = %v", err)
	}
}
