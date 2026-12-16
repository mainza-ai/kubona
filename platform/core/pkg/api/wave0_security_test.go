package api_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func drillDo(t *testing.T, srv interface{ Handler() http.Handler }, method, path, cookie, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "kubona_session", Value: cookie})
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	return w
}

// TestWave0MultiLabAuthMatrix pins P0-01 across M1-M4 lab endpoints in
// multi-lab mode (KUBONA_SINGLE_LAB=0): anonymous probes 401, Lab B cookies
// 403/400 against Lab A rows, and ID-addressed routes authorize row owners.
func TestWave0MultiLabAuthMatrix(t *testing.T) {
	t.Setenv("KUBONA_SINGLE_LAB", "0")
	stateDir := t.TempDir()
	t.Setenv("KUBONA_STATE_DIR", stateDir)
	srv, cleanup := setupTenantDrill(t)
	defer cleanup()

	drillTenant(t, srv, "lab-a")
	drillTenant(t, srv, "lab-b")
	cookieA := drillLogin(t, srv, "lab-a")
	cookieB := drillLogin(t, srv, "lab-b")
	sessA := drillSession(t, srv, "A session", "lab-a", "test-token")
	sessB := drillSession(t, srv, "B session", "lab-b", "test-token")

	// Seed Lab A server-measured runs in ledger (M-P0-1 blocks direct client POST /api/qec/runs by default).
	for _, rrec := range []ledger.QecRunRecord{
		{
			RunID: "run_a_1", SessionID: sessA, CampaignID: "camp_a",
			CodeCanonicalHash: "hash_a", CodeFamily: "bb", ScheduleID: "s1",
			NoiseModel: "si1000", Decoder: "bplsd", PPhysical: 0.003,
			Rounds: 4, Seeds: []int{7}, Shots: 1000, Errors: 5, LogicalErrorRate: 0.005,
			CILow: 0.004, CIHigh: 0.006, ExecutionStatus: "completed", MeasurementStatus: "valid",
			ProvenanceTier: "server_measured", JobID: "job_a_1",
		},
		{
			RunID: "run_a_2", SessionID: sessA, CampaignID: "camp_a",
			CodeCanonicalHash: "hash_a", CodeFamily: "bb", ScheduleID: "s1",
			NoiseModel: "si1000", Decoder: "bplsd", PPhysical: 0.003,
			Rounds: 4, Seeds: []int{11}, Shots: 1000, Errors: 50, LogicalErrorRate: 0.050,
			CILow: 0.045, CIHigh: 0.055, ExecutionStatus: "completed", MeasurementStatus: "valid",
			ProvenanceTier: "server_measured", JobID: "job_a_2",
		},
	} {
		if _, err := srv.Ledger().RecordQecRun(rrec); err != nil {
			t.Fatalf("seed qec run %s: %v", rrec.RunID, err)
		}
	}

	// M-P0-2: client attempting to self-certify status="accepted" is rejected with 403.
	if badW := drillDo(t, srv, http.MethodPost, "/api/qec/claims", cookieA, "", map[string]any{
		"session_id": sessA, "campaign_id": "camp_a", "subject": "code_a", "predicate": "ler",
		"value": 0.005, "ci_low": 0.004, "ci_high": 0.006, "status": "accepted", "evidence_run_ids": []string{"run_a_1"},
	}); badW.Code != http.StatusForbidden {
		t.Fatalf("client accepted claim expected 403, got %d %s", badW.Code, badW.Body.String())
	}

	// Seed two contradicting proposed claims in Lab A backed by real server_measured runs to produce a dispute.
	w := drillDo(t, srv, http.MethodPost, "/api/qec/claims", cookieA, "", map[string]any{
		"session_id": sessA, "campaign_id": "camp_a", "subject": "code_a", "predicate": "ler",
		"value": 0.005, "ci_low": 0.004, "ci_high": 0.006, "status": "proposed", "evidence_run_ids": []string{"run_a_1"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("seed claim 1: %d %s", w.Code, w.Body.String())
	}
	w = drillDo(t, srv, http.MethodPost, "/api/qec/claims", cookieA, "", map[string]any{
		"session_id": sessA, "campaign_id": "camp_a", "subject": "code_a", "predicate": "ler",
		"value": 0.050, "ci_low": 0.045, "ci_high": 0.055, "status": "proposed", "evidence_run_ids": []string{"run_a_2"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("seed claim 2: %d %s", w.Code, w.Body.String())
	}
	var claimRes struct {
		Result struct {
			Dispute struct {
				DisputeID string `json:"dispute_id"`
			} `json:"dispute"`
		} `json:"result"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &claimRes)
	disputeID := claimRes.Result.Dispute.DisputeID
	if disputeID == "" {
		t.Fatalf("expected dispute from disjoint CIs, got: %s", w.Body.String())
	}

	// Seed a Lab A notebook entry and task.
	w = drillDo(t, srv, http.MethodPost, "/api/qec/notebook", cookieA, "", map[string]any{
		"session_id": sessA, "campaign_id": "camp_a", "entry_type": "observation", "author": "alice", "body": "secret note",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("seed notebook: %d %s", w.Code, w.Body.String())
	}
	w = drillDo(t, srv, http.MethodPost, "/api/lab/tasks", cookieA, "", map[string]any{
		"session_id": sessA, "campaign_id": "camp_a", "task_type": "simulate",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("seed task: %d %s", w.Code, w.Body.String())
	}
	var taskRes struct {
		Task struct {
			TaskID string `json:"task_id"`
		} `json:"task"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &taskRes)
	taskID := taskRes.Task.TaskID

	// 1. Anonymous probes MUST 401 across all M1-M4 routes (including omitted session_id).
	anonCases := []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/qec/runs", nil},
		{http.MethodGet, "/api/qec/runs/run_a_1", nil},
		{http.MethodPost, "/api/qec/runs", map[string]any{"session_id": sessA, "code_canonical_hash": "x"}},
		{http.MethodPost, "/api/qec/have-we-tried", map[string]any{"code_canonical_hash": "hash_a"}},
		{http.MethodGet, "/api/qec/notebook?campaign_id=camp_a", nil},
		{http.MethodPost, "/api/qec/notebook", map[string]any{"session_id": sessA, "campaign_id": "camp_a", "body": "x"}},
		{http.MethodPost, "/api/qec/spool/ingest", map[string]any{"session_id": sessA, "spool_path": "/etc/passwd"}},
		{http.MethodPost, "/api/qec/report-lint", map[string]any{"report_markdown": "ler=0.005 run_id=run_a_1"}},
		{http.MethodGet, "/api/qec/claims", nil},
		{http.MethodPost, "/api/qec/claims", map[string]any{"session_id": sessA, "subject": "x", "predicate": "y"}},
		{http.MethodGet, "/api/qec/disputes", nil},
		{http.MethodPost, "/api/qec/disputes/" + disputeID, map[string]any{"resolution": "hijack"}},
		{http.MethodGet, "/api/lab/board", nil},
		{http.MethodPost, "/api/lab/board", map[string]any{"session_id": sessA, "type": "proposal", "author": "anon"}},
		{http.MethodGet, "/api/lab/tasks", nil},
		{http.MethodPost, "/api/lab/tasks", map[string]any{"session_id": sessA, "task_type": "simulate"}},
		{http.MethodPost, "/api/lab/tasks/lease", map[string]any{"action": "lease", "owner": "anon"}},
		{http.MethodPost, "/api/lab/cycle", map[string]any{"session_id": sessA}},
		{http.MethodPost, "/api/sessions/context/restart-drill", map[string]any{"session_id": sessA}},
		{http.MethodPost, "/api/memory/lessons/reconcile", map[string]any{}},
	}
	for _, tc := range anonCases {
		res := drillDo(t, srv, tc.method, tc.path, "", "", tc.body)
		if res.Code != http.StatusUnauthorized {
			t.Errorf("anon %s %s expected 401, got %d (%s)", tc.method, tc.path, res.Code, res.Body.String())
		}
	}

	// 2. Lab B cookie MUST NOT read, mutate, resolve, lease, or lint Lab A resources.
	if res := drillDo(t, srv, http.MethodGet, "/api/qec/runs/run_a_1", cookieB, "", nil); res.Code != http.StatusForbidden {
		t.Errorf("Lab B GET /api/qec/runs/run_a_1 expected 403, got %d (%s)", res.Code, res.Body.String())
	}
	if res := drillDo(t, srv, http.MethodGet, "/api/qec/runs", cookieB, "", nil); res.Code != http.StatusBadRequest {
		t.Errorf("Lab B unscoped GET /api/qec/runs expected 400, got %d (%s)", res.Code, res.Body.String())
	}
	if res := drillDo(t, srv, http.MethodPost, "/api/qec/disputes/"+disputeID, cookieB, "", map[string]any{
		"session_id": sessB, "resolution": "Lab B hijack",
	}); res.Code != http.StatusForbidden {
		t.Errorf("Lab B dispute resolve expected 403, got %d (%s)", res.Code, res.Body.String())
	}
	if res := drillDo(t, srv, http.MethodPost, "/api/lab/tasks/lease", cookieB, "", map[string]any{
		"action": "lease", "session_id": sessB, "owner": "worker-b",
	}); res.Code != http.StatusOK || strings.Contains(res.Body.String(), taskID) {
		t.Errorf("Lab B lease must not receive Lab A task: %d %s", res.Code, res.Body.String())
	}
	if res := drillDo(t, srv, http.MethodPost, "/api/lab/tasks/lease", cookieB, "", map[string]any{
		"action": "complete", "task_id": taskID, "owner": "worker-b", "status": "completed",
	}); res.Code != http.StatusForbidden {
		t.Errorf("Lab B complete Lab A task expected 403, got %d (%s)", res.Code, res.Body.String())
	}
	if res := drillDo(t, srv, http.MethodPost, "/api/qec/report-lint", cookieB, "", map[string]any{
		"session_id": sessB, "report_markdown": "ler=0.005 run_id=run_a_1",
	}); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "unknown_run_id:run_a_1") {
		t.Errorf("Lab B report-lint must not probe Lab A run_id: %d %s", res.Code, res.Body.String())
	}
	// Lab B cannot call operator-only spool ingest.
	if res := drillDo(t, srv, http.MethodPost, "/api/qec/spool/ingest", cookieB, "", map[string]any{
		"session_id": sessB, "spool_path": "evil.jsonl",
	}); res.Code != http.StatusForbidden {
		t.Errorf("Lab B spool ingest expected 403, got %d (%s)", res.Code, res.Body.String())
	}
}

// TestWave0PathConfinementAndTenantResearchStores pins P0-02 and P1-02.
func TestWave0PathConfinementAndTenantResearchStores(t *testing.T) {
	t.Setenv("KUBONA_SINGLE_LAB", "0")
	stateDir := t.TempDir()
	t.Setenv("KUBONA_STATE_DIR", stateDir)
	srv, cleanup := setupTenantDrill(t)
	defer cleanup()

	drillTenant(t, srv, "lab-a")
	drillTenant(t, srv, "lab-b")
	cookieA := drillLogin(t, srv, "lab-a")
	cookieB := drillLogin(t, srv, "lab-b")
	sessA := drillSession(t, srv, "spool A", "lab-a", "test-token")

	// Spool outside $KUBONA_STATE_DIR/spools must be refused even for operator bearer.
	outside := filepath.Join(t.TempDir(), "secret.jsonl")
	_ = os.WriteFile(outside, []byte("{}\n"), 0o600)
	if res := drillDo(t, srv, http.MethodPost, "/api/qec/spool/ingest", "", "test-token", map[string]any{
		"session_id": sessA, "run_id": "r1", "spool_path": outside,
	}); res.Code != http.StatusBadRequest {
		t.Fatalf("outside spool_path expected 400, got %d (%s)", res.Code, res.Body.String())
	}
	// Symlink inside spools/ pointing outside must also be refused.
	spoolsDir := filepath.Join(stateDir, "spools")
	_ = os.MkdirAll(spoolsDir, 0o755)
	_ = os.Symlink(outside, filepath.Join(spoolsDir, "escape.jsonl"))
	if res := drillDo(t, srv, http.MethodPost, "/api/qec/spool/ingest", "", "test-token", map[string]any{
		"session_id": sessA, "run_id": "r1", "spool_path": "escape.jsonl",
	}); res.Code != http.StatusBadRequest {
		t.Fatalf("symlink escape spool_path expected 400, got %d (%s)", res.Code, res.Body.String())
	}

	// Reproduce root outside $KUBONA_STATE_DIR/artifacts must be refused.
	if res := drillDo(t, srv, http.MethodPost, "/api/research/run", "", "test-token", map[string]any{
		"kind": "reproduce",
		"payload": map[string]any{
			"root": "/etc", "manifest": map[string]any{"files": map[string]string{"passwd": "abc"}},
		},
	}); res.Code != http.StatusBadRequest {
		t.Fatalf("reproduce /etc expected 400, got %d (%s)", res.Code, res.Body.String())
	}
	// Lab cookie cannot invoke reproduce_run or federated_grant.
	if res := drillDo(t, srv, http.MethodPost, "/api/research/run", cookieA, "", map[string]any{
		"kind": "reproduce_run", "payload": map[string]any{"root": "sub"},
	}); res.Code != http.StatusForbidden {
		t.Fatalf("lab cookie reproduce_run expected 403, got %d (%s)", res.Code, res.Body.String())
	}
	if res := drillDo(t, srv, http.MethodPost, "/api/research/run", cookieA, "", map[string]any{
		"kind": "federated_grant", "payload": map[string]any{"owner": "lab-b", "grantee": "lab-a", "scope": "*"},
	}); res.Code != http.StatusForbidden {
		t.Fatalf("lab cookie federated_grant expected 403, got %d (%s)", res.Code, res.Body.String())
	}

	// Tenant-partitioned negative-result stores: Lab A writes do not leak into Lab B.
	if res := drillDo(t, srv, http.MethodPost, "/api/research/run", cookieA, "", map[string]any{
		"kind": "negatives_add", "payload": map[string]any{"item": map[string]any{"cause": "other", "summary": "lab-a-only-secret"}},
	}); res.Code != http.StatusOK {
		t.Fatalf("lab-a negatives_add failed: %d %s", res.Code, res.Body.String())
	}
	resB := drillDo(t, srv, http.MethodPost, "/api/research/run", cookieB, "", map[string]any{
		"kind": "negatives_list", "payload": map[string]any{},
	})
	if resB.Code != http.StatusOK || strings.Contains(resB.Body.String(), "lab-a-only-secret") {
		t.Fatalf("lab-b must not see lab-a negative results: %d %s", resB.Code, resB.Body.String())
	}
}

// TestWave0MissionIsolationAndSignatureVerification pins P0-04.
func TestWave0MissionIsolationAndSignatureVerification(t *testing.T) {
	t.Setenv("KUBONA_SINGLE_LAB", "0")
	t.Setenv("KUBONA_MISSION_DIR", t.TempDir())
	srv, cleanup := setupTenantDrill(t)
	defer cleanup()

	drillTenant(t, srv, "lab-a")
	drillTenant(t, srv, "lab-b")
	cookieA := drillLogin(t, srv, "lab-a")
	cookieB := drillLogin(t, srv, "lab-b")
	sessA := drillSession(t, srv, "mission A", "lab-a", "test-token")
	sessB := drillSession(t, srv, "mission B", "lab-b", "test-token")

	// Lab A stores mis_shared in draft status (P0.1: clients may create only draft).
	if res := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sessA+"/missions", cookieA, "", map[string]any{
		"mission": map[string]any{
			"mission_id": "mis_shared", "session_id": sessA, "objective": "Lab A objective",
			"domain": "experiment", "status": "draft",
		},
	}); res.Code != http.StatusOK {
		t.Fatalf("Lab A mission POST: %d %s", res.Code, res.Body.String())
	}
	// Lab B attempts to reuse Lab A's globally-unique mission_id — refused with 409 (Wave 1 P1.4) and must NOT clobber Lab A's record.
	if res := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sessB+"/missions", cookieB, "", map[string]any{
		"mission": map[string]any{
			"mission_id": "mis_shared", "session_id": sessB, "objective": "Lab B objective",
			"domain": "experiment", "status": "draft",
		},
	}); res.Code != http.StatusConflict {
		t.Fatalf("Lab B cross-session duplicate mission_id expected 409, got %d %s", res.Code, res.Body.String())
	}
	resA := drillDo(t, srv, http.MethodGet, "/api/sessions/"+sessA+"/missions/mis_shared", cookieA, "", nil)
	if resA.Code != http.StatusOK || !strings.Contains(resA.Body.String(), "Lab A objective") {
		t.Fatalf("Lab A mission clobbered by Lab B: %d %s", resA.Code, resA.Body.String())
	}

	// P0.1: client POST with status=completed must be rejected (400).
	if res := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sessA+"/missions", cookieA, "", map[string]any{
		"mission": map[string]any{
			"mission_id": "mis_client_completed", "session_id": sessA, "objective": "spoofed completion",
			"domain": "experiment", "status": "completed",
		},
	}); res.Code != http.StatusBadRequest {
		t.Fatalf("client completed mission expected 400, got %d (%s)", res.Code, res.Body.String())
	}

	// P0.1: client POST with measured_spend_usd must be rejected (400).
	if res := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sessA+"/missions", cookieA, "", map[string]any{
		"mission": map[string]any{
			"mission_id": "mis_client_spend", "session_id": sessA, "objective": "spoofed spend",
			"domain": "experiment", "status": "draft", "measured_spend_usd": 42.5,
		},
	}); res.Code != http.StatusBadRequest {
		t.Fatalf("client spend injection expected 400, got %d (%s)", res.Code, res.Body.String())
	}

	// P0.1/P0.2: client-injected report (even forged signed=true or valid Ed25519) must be rejected with 400.
	if res := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sessA+"/missions", cookieA, "", map[string]any{
		"mission": map[string]any{
			"mission_id": "mis_forged", "session_id": sessA, "objective": "forged",
			"domain": "experiment", "status": "draft",
			"report": map[string]any{"signed": true, "summary": "fake"},
		},
	}); res.Code != http.StatusBadRequest {
		t.Fatalf("forged signed report expected 400, got %d (%s)", res.Code, res.Body.String())
	}

	// Client-supplied report (even with a valid Ed25519 signature) must be rejected with 400 (P0.1/P0.2).
	pub, priv, _ := kcrypto.GenerateEd25519Key()
	t.Setenv("KUBONA_REVIEWER_PUBKEY_HEX", hex.EncodeToString(pub))
	bodyMap := map[string]any{"summary": "verified run", "steps_completed": 2}
	material, _ := json.Marshal(bodyMap)
	sum := kcrypto.HashSHA256(material)
	sig := kcrypto.Ed25519Sign(priv, material)
	bodyMap["report_sha256"] = hex.EncodeToString(sum[:])
	bodyMap["signed"] = true
	bodyMap["signature_hex"] = hex.EncodeToString(sig)
	bodyMap["signer_pubkey_hex"] = hex.EncodeToString(pub)
	if res := drillDo(t, srv, http.MethodPost, "/api/sessions/"+sessA+"/missions", cookieA, "", map[string]any{
		"mission": map[string]any{
			"mission_id": "mis_client_report", "session_id": sessA, "objective": "client report",
			"domain": "experiment", "status": "draft", "report": bodyMap,
		},
	}); res.Code != http.StatusBadRequest {
		t.Fatalf("client-supplied report expected 400, got %d (%s)", res.Code, res.Body.String())
	}
}

// TestWave0NoRawHTTPErrorInAuditedHandlers enforces a full-directory ratchet
// across pkg/api/*.go (AUD-08): audited and newly added files must have 0 raw
// http.Error() calls (using WriteAPIError), and legacy files may never increase
// above their pinned ceiling.
func TestWave0NoRawHTTPErrorInAuditedHandlers(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	dir := filepath.Dir(thisFile)
	// Legacy ceilings only — zero-tolerance everywhere else (including all new files).
	legacyMax := map[string]int{
		"server.go":           189,
		"skills_http.go":      16,
		"provenance.go":       14,
		"loop_settle.go":      8,
		"codesign_eval.go":    5,
		"auth_session.go":     5,
		"codesign.go":         4,
		"idempotency.go":      3,
		"typerrors.go":        2,
		"quantum_settings.go": 2,
		"notifications.go":    2,
		"flight_recorder.go":  2,
		"ledger_verify.go":    1,
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir %s: %v", dir, err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		count := strings.Count(string(src), "http.Error(")
		limit := legacyMax[name]
		if count > limit {
			t.Errorf("%s calls raw http.Error() %d times (ratchet ceiling %d); use WriteAPIError()", name, count, limit)
		}
	}
}
