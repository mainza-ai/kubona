package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/api"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/supervisor"
	"github.com/mainza-ai/kubona/core/pkg/watchdog"
	pb "github.com/mainza-ai/kubona/core/proto"
	"google.golang.org/grpc"
)

type slowMissionBridge struct {
	pb.QuantumBridgeServiceClient
	delay    time.Duration
	started  chan struct{}
	release  chan struct{}
	onceSend sync.Once
}

func (b *slowMissionBridge) ComputeClassicalAnchor(context.Context, *pb.ClassicalAnchorRequest, ...grpc.CallOption) (*pb.ClassicalAnchorResponse, error) {
	return &pb.ClassicalAnchorResponse{}, nil
}

func (b *slowMissionBridge) RunExperiment(ctx context.Context, in *pb.ExperimentRequest, opts ...grpc.CallOption) (*pb.ExperimentResponse, error) {
	if b.started != nil {
		b.onceSend.Do(func() { close(b.started) })
	}
	if b.release != nil {
		select {
		case <-b.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	} else if b.delay > 0 {
		time.Sleep(b.delay)
	}
	res, _ := json.Marshal(map[string]any{
		"success": true,
		"status":  "completed",
		"summary": "Measured QEC surface d=3 simulation",
		"job_id":  "qec_measured_001",
		"evidence": map[string]any{
			"measured": true,
			"ler":      0.012,
		},
		"folded_card": map[string]any{"folded": true, "measured": true},
	})
	return &pb.ExperimentResponse{Ok: true, ResultJson: string(res)}, nil
}

func TestWave3MissionStateMachineAndEmptyReportHonesty(t *testing.T) {
	t.Setenv("KUBONA_SINGLE_LAB", "0")
	t.Setenv("KUBONA_STATE_DIR", t.TempDir())
	t.Setenv("KUBONA_MISSION_DIR", t.TempDir())
	srv, cleanup := setupTenantDrill(t)
	defer cleanup()

	drillTenant(t, srv, "lab-w3")
	cookie := drillLogin(t, srv, "lab-w3")
	sess := drillSession(t, srv, "wave3-state", "lab-w3", "test-token")

	// 1. Cannot create mission directly in running status.
	res := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions", cookie, "", map[string]any{
		"mission": map[string]any{
			"mission_id": "mis_w3_badstatus",
			"session_id": sess,
			"objective":  "Measure H2 ground state",
			"domain":     "experiment",
			"status":     "running",
		},
	})
	if res.Code != http.StatusBadRequest {
		t.Fatalf("create running mission expected 400, got %d (%s)", res.Code, res.Body.String())
	}

	// 2. Create draft mission.
	res = drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions", cookie, "", map[string]any{
		"mission": map[string]any{
			"mission_id": "mis_w3_sm",
			"session_id": sess,
			"objective":  "Benchmark Steane code distance",
			"domain":     "qec",
		},
	})
	if res.Code != http.StatusOK {
		t.Fatalf("create draft expected 200, got %d (%s)", res.Code, res.Body.String())
	}

	// 3. Cannot step or pause or resume a draft mission (409).
	for _, action := range []string{"step", "pause", "resume", "approve"} {
		r := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions/mis_w3_sm/"+action, cookie, "", map[string]any{})
		if r.Code != http.StatusConflict {
			t.Fatalf("draft -> %s expected 409, got %d (%s)", action, r.Code, r.Body.String())
		}
	}

	// 4. Start -> step with no bridge must fail closed as blocked (never completed).
	if r := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions/mis_w3_sm/start", cookie, "", map[string]any{}); r.Code != http.StatusOK {
		t.Fatalf("start expected 200, got %d (%s)", r.Code, r.Body.String())
	}
	if r := drillDo(t, srv, http.MethodPut, "/api/sessions/"+sess+"/autonomy", "", "test-token", map[string]any{
		"stages": map[string]any{"execute": "act"},
	}); r.Code != http.StatusOK {
		t.Fatalf("autonomy expected 200, got %d (%s)", r.Code, r.Body.String())
	}
	stepRes := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions/mis_w3_sm/step", cookie, "", map[string]any{"action": "qec"})
	if stepRes.Code != http.StatusOK {
		t.Fatalf("step expected 200, got %d (%s)", stepRes.Code, stepRes.Body.String())
	}
	var stepPayload map[string]any
	_ = json.Unmarshal(stepRes.Body.Bytes(), &stepPayload)
	stepObj := stepPayload["step"].(map[string]any)
	if stepObj["status"] != "blocked" {
		t.Fatalf("step without bridge must fail closed as blocked, got %v (%s)", stepObj["status"], stepRes.Body.String())
	}

	// 5. Stop with 0 measured steps must NOT emit signed=true; must mark unverified_empty.
	stopRes := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions/mis_w3_sm/stop", cookie, "", map[string]any{})
	if stopRes.Code != http.StatusOK {
		t.Fatalf("stop expected 200, got %d (%s)", stopRes.Code, stopRes.Body.String())
	}
	var stopPayload map[string]any
	_ = json.Unmarshal(stopRes.Body.Bytes(), &stopPayload)
	rep := stopPayload["report"].(map[string]any)
	if rep["signed"] == true || rep["verification_status"] != "unverified_empty" {
		t.Fatalf("empty stop report must be unsigned/unverified_empty, got %+v", rep)
	}

	// 6. Terminal aborted mission refuses all mutating transitions with 409.
	for _, action := range []string{"start", "step", "pause", "resume", "approve", "checkpoint", "stop"} {
		r := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions/mis_w3_sm/"+action, cookie, "", map[string]any{})
		if r.Code != http.StatusConflict {
			t.Fatalf("aborted -> %s expected 409, got %d (%s)", action, r.Code, r.Body.String())
		}
	}
}

func TestWave3ConcurrentStepReturns409AndPreservesRows(t *testing.T) {
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "1")
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	t.Setenv("KUBONA_STATE_DIR", t.TempDir())
	t.Setenv("KUBONA_MISSION_DIR", t.TempDir())
	l, err := ledger.OpenLedger(t.TempDir() + "/conc.db")
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	defer l.Close()
	br := &slowMissionBridge{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	sm := session.NewManager(l)
	sup := supervisor.NewSupervisor(l)
	srv := api.NewServer(l, sm, jobs.NewRunner(l, br, 1), sup, watchdog.NewTaskWatchdog(l, sup))

	sess := memoryTestSession(t, srv, "wave3-conc", "")

	if r := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions", "op-token", map[string]any{
		"mission": map[string]any{
			"mission_id": "mis_w3_conc",
			"session_id": sess,
			"objective":  "Concurrent step exclusion test",
			"domain":     "math",
		},
	}); r.Code != http.StatusOK {
		t.Fatalf("create = %d %s", r.Code, r.Body.String())
	}
	if r := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions/mis_w3_conc/start", "op-token", map[string]any{}); r.Code != http.StatusOK {
		t.Fatalf("start = %d %s", r.Code, r.Body.String())
	}
	if r := doJSON(t, srv, http.MethodPut, "/api/sessions/"+sess+"/autonomy", "op-token", map[string]any{
		"stages": map[string]any{"execute": "act"},
	}); r.Code != http.StatusOK {
		t.Fatalf("autonomy = %d %s", r.Code, r.Body.String())
	}

	var firstCode int
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		r := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions/mis_w3_conc/step", "op-token", map[string]any{"action": "math"})
		firstCode = r.Code
	}()

	// Wait until the first /step is actively executing inside the bridge.
	<-br.started
	second := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions/mis_w3_conc/step", "op-token", map[string]any{"action": "math"})
	close(br.release)
	wg.Wait()

	if firstCode != http.StatusOK {
		t.Fatalf("first /step expected 200, got %d", firstCode)
	}
	if second.Code != http.StatusConflict {
		t.Fatalf("concurrent second /step expected 409, got %d (%s)", second.Code, second.Body.String())
	}

	// Stopping after a real measured step MUST sign the report and record measured_steps=1.
	stopRes := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sess+"/missions/mis_w3_conc/stop", "op-token", map[string]any{})
	if stopRes.Code != http.StatusOK {
		t.Fatalf("stop = %d %s", stopRes.Code, stopRes.Body.String())
	}
	var stopPayload map[string]any
	_ = json.Unmarshal(stopRes.Body.Bytes(), &stopPayload)
	rep := stopPayload["report"].(map[string]any)
	if rep["verification_status"] != "measured" || rep["measured_steps"].(float64) != 1 || rep["signed"] != true {
		t.Fatalf("expected signed measured report with measured_steps=1, got %+v", rep)
	}
	summary, ok := rep["summary"].(map[string]any)
	if !ok {
		t.Fatalf("report.summary missing: %+v", rep)
	}
	perStep, _ := summary["per_step"].([]any)
	if len(perStep) == 0 {
		t.Fatalf("summary.per_step empty: %+v", summary)
	}
	verification, _ := summary["verification"].(map[string]any)
	if verification["measured_steps"].(float64) != 1 {
		t.Fatalf("summary verification disagrees: %+v", summary)
	}
}

func TestWave3HTTPMethodGuardsAndLeaseSameOwnerRejection(t *testing.T) {
	t.Setenv("KUBONA_SINGLE_LAB", "0")
	t.Setenv("KUBONA_STATE_DIR", t.TempDir())
	t.Setenv("KUBONA_MISSION_DIR", t.TempDir())
	srv, cleanup := setupTenantDrill(t)
	defer cleanup()

	drillTenant(t, srv, "lab-w3-http")
	cookie := drillLogin(t, srv, "lab-w3-http")
	sess := drillSession(t, srv, "wave3-http", "lab-w3-http", "test-token")

	if r := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/messages", cookie, "", map[string]any{"content": "nope"}); r.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /messages expected 405, got %d (%s)", r.Code, r.Body.String())
	}
	if r := drillDo(t, srv, http.MethodGet, "/api/sessions/"+sess+"/campaign/synthesize", cookie, "", nil); r.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /campaign/synthesize expected 405, got %d (%s)", r.Code, r.Body.String())
	}
	if r := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/workflows", cookie, "", map[string]any{}); r.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /workflows expected 405, got %d (%s)", r.Code, r.Body.String())
	}
	if r := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sess+"/campaign/versions", cookie, "", map[string]any{}); r.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /campaign/versions expected 405, got %d (%s)", r.Code, r.Body.String())
	}

	// Verify SQLite AcquireMissionLease rejects same-owner re-entry (RT-07).
	ldg, err := ledger.OpenLedger(t.TempDir() + "/lease.db")
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	defer ldg.Close()
	if err := ldg.UpsertMission(ledger.MissionRow{
		MissionID: "mis_lease_1", SessionID: "s1", Objective: "test", Domain: "qec", Status: "draft", DocJSON: "{}",
	}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	ok1, err := ldg.AcquireMissionLease("s1", "mis_lease_1", "owner-a", 5*time.Minute)
	if err != nil || !ok1 {
		t.Fatalf("first acquire failed: ok=%v err=%v", ok1, err)
	}
	ok2, err := ldg.AcquireMissionLease("s1", "mis_lease_1", "owner-a", 5*time.Minute)
	if err != nil || ok2 {
		t.Fatalf("same-owner re-acquire must be refused, got ok=%v err=%v", ok2, err)
	}
	okRenew, err := ldg.RenewMissionLease("s1", "mis_lease_1", "owner-a", 5*time.Minute)
	if err != nil || !okRenew {
		t.Fatalf("explicit renew must succeed, got ok=%v err=%v", okRenew, err)
	}
}
