package api

// C-03 acceptance: math/ml/advantage mission steps go through
// jobRunner.SubmitJob as ledger jobs, return their honest worker status, and
// are dispatched by the same shared helper the HTTP /run worker and the
// copilot step_mission use.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	pb "github.com/mainza-ai/kubona/core/proto"
	"google.golang.org/grpc"
)

func newRunnerWithBridge(t *testing.T, l *ledger.Ledger, bridge pb.QuantumBridgeServiceClient) *jobs.Runner {
	t.Helper()
	jr := jobs.NewRunner(l, bridge, 1)
	jr.Start()
	return jr
}

type missionStepBridge struct {
	pb.QuantumBridgeServiceClient
	mu    sync.Mutex
	specs []map[string]any
}

func (b *missionStepBridge) RunExperiment(_ context.Context, in *pb.ExperimentRequest, _ ...grpc.CallOption) (*pb.ExperimentResponse, error) {
	var spec map[string]any
	_ = json.Unmarshal([]byte(in.SpecJson), &spec)
	b.mu.Lock()
	b.specs = append(b.specs, spec)
	b.mu.Unlock()
	domain, _ := spec["domain"].(string)
	result := map[string]any{
		"success": true,
		"status":  "completed",
		"summary": domain + " step completed with measured evidence",
		"evidence": map[string]any{
			"domain": domain, "evidence_mode": "in_process", "measured": true,
			"worker": "fake-bridge",
		},
	}
	if domain == "ml" {
		result = map[string]any{
			"success": true,
			"status":  "blocked",
			"reason":  "no ML training/eval adapter configured (>=4 labeled dataset records required)",
			"evidence": map[string]any{
				"domain": "ml", "measured": false, "record_count": 0,
			},
		}
	}
	raw, _ := json.Marshal(result)
	return &pb.ExperimentResponse{Ok: true, ResultJson: string(raw)}, nil
}

func TestMissionMathMLAdvantageStepsAreLedgerJobs(t *testing.T) {
	srv, sid, l, cleanup := newPaperStageServer(t)
	bridge := &missionStepBridge{}
	srv.jobRunner = newRunnerWithBridge(t, l, bridge)
	defer cleanup()
	defer srv.jobRunner.Stop()

	cases := []struct {
		domain string
		status string
	}{
		{"math", "completed"},
		{"advantage", "completed"},
		{"ml", "blocked"},
	}
	for i, tc := range cases {
		out, handled := srv.runMissionExperimentJob(
			context.Background(), sid, "mis_c03", "Prove or measure the objective", "default",
			tc.domain, i+1, map[string]any{"budget_usd": 0.5},
		)
		if !handled {
			t.Fatalf("%s: domain not handled by the shared step helper", tc.domain)
		}
		if out.JobID == "" {
			t.Fatalf("%s: no ledger job id (status=%s reason=%s)", tc.domain, out.Status, out.Reason)
		}
		if out.Status != tc.status {
			t.Fatalf("%s status = %q (%s), want %q", tc.domain, out.Status, out.Reason, tc.status)
		}
		if out.Evidence["evidence_mode"] != "ledger_job" {
			t.Fatalf("%s evidence_mode = %v, want ledger_job", tc.domain, out.Evidence["evidence_mode"])
		}
	}

	records, err := l.ListJobRecords(sid, 50)
	if err != nil {
		t.Fatalf("job records: %v", err)
	}
	if len(records) != 3 {
		t.Fatalf("jobs rows = %d, want 3", len(records))
	}
	for _, rec := range records {
		if rec.JobType != "mission_step" || !strings.Contains(strings.ToUpper(rec.Status), "COMPLETED") {
			t.Fatalf("job row = %+v, want a completed mission_step", rec)
		}
	}

	bridge.mu.Lock()
	defer bridge.mu.Unlock()
	if len(bridge.specs) != 3 {
		t.Fatalf("bridge calls = %d, want 3", len(bridge.specs))
	}
	for i, spec := range bridge.specs {
		if spec["kind"] != "mission_step" || spec["mission_id"] != "mis_c03" {
			t.Fatalf("spec %d = %+v, want mission_step bound to mis_c03", i, spec)
		}
		if spec["tenant_id"] != "default" {
			t.Fatalf("spec %d tenant = %v, want server-owned default", i, spec["tenant_id"])
		}
		if spec["objective"] != "Prove or measure the objective" {
			t.Fatalf("spec %d objective = %v", i, spec["objective"])
		}
		if _, ok := spec["kubona_job_id"]; !ok {
			t.Fatalf("spec %d did not carry the ledger job id", i)
		}
	}

	if _, handled := srv.runMissionExperimentJob(context.Background(), sid, "mis", "", "default", "paper", 1, nil); handled {
		t.Fatal("paper must stay on its stage rail, not the job helper")
	}
}

func TestMissionMathStepHTTPAnchorsLedgerJob(t *testing.T) {
	srv, sid, cleanup := newP0TrustServer(t)
	defer cleanup()
	bridge := &missionStepBridge{}
	srv.jobRunner = newRunnerWithBridge(t, srv.Ledger(), bridge)
	defer srv.jobRunner.Stop()

	if w := p0Do(t, srv, http.MethodPut, "/api/sessions/"+sid+"/autonomy", "op-token", map[string]any{
		"stages": map[string]any{"execute": "act"},
	}); w.Code != http.StatusOK {
		t.Fatalf("set autonomy: %d %s", w.Code, w.Body.String())
	}
	if w := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions", "op-token", map[string]any{
		"mission": map[string]any{
			"mission_id": "mis_c03_http", "session_id": sid,
			"objective": "Prove the three-state bound", "domain": "math",
		},
	}); w.Code != http.StatusOK {
		t.Fatalf("create mission: %d %s", w.Code, w.Body.String())
	}
	if w := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_c03_http/start", "op-token", map[string]any{}); w.Code != http.StatusOK {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	w := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/missions/mis_c03_http/step", "op-token", map[string]any{})
	if w.Code != http.StatusOK {
		t.Fatalf("step: %d %s", w.Code, w.Body.String())
	}
	var body struct {
		Step struct {
			Status string `json:"status"`
			JobID  string `json:"job_id"`
		} `json:"step"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode step: %v", err)
	}
	if body.Step.Status != "completed" || body.Step.JobID == "" {
		t.Fatalf("math step = %+v, want completed with a job id: %s", body.Step, w.Body.String())
	}
	got := p0Do(t, srv, http.MethodGet, "/api/sessions/"+sid+"/missions/mis_c03_http", "op-token", nil)
	if !strings.Contains(got.Body.String(), `"evidence_basis":"ledger_jobs"`) {
		t.Fatalf("mission evidence_basis not ledger_jobs: %s", got.Body.String())
	}
}
