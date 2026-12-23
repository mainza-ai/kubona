package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/evals"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/llm"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/supervisor"
	"github.com/mainza-ai/kubona/core/pkg/watchdog"
)

func TestEvalBootstrapRequiresOperatorConfirmAndProducesPinnedReport(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "test-token")
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "1")
	t.Setenv("KUBONA_ENV", "test")
	var calls atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl-evalboot", "model": "stub-model",
			"choices": []any{map[string]any{
				"index": 0, "finish_reason": "stop",
				"message": map[string]any{"role": "assistant", "content": `{"supported":0.8,"refuted":0.1,"unverified":0.1}`},
			}},
			"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
		})
	}))
	t.Cleanup(upstream.Close)

	dbPath := t.TempDir() + "/evalboot.db"
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	sm := session.NewManager(l)
	jr := jobs.NewRunner(l, nil, 1)
	sup := supervisor.NewSupervisor(l)
	wd := watchdog.NewTaskWatchdog(l, sup)
	srv := NewServer(l, sm, jr, sup, wd)
	evalDir := t.TempDir()
	srv.evalStore = evals.Store{Dir: evalDir}
	// One start admitted per token, no refill during this test: pins the
	// configured eval-bootstrap limiter on sequential restart loops.
	srv.evalBootstrapLimiter = newRateLimiter(0.00001, 1)

	snap := srv.llmSettings.GetSnapshot()
	snap.AirGapped = false
	pc := snap.Providers[llm.ProviderLMStudio]
	pc.Enabled = true
	pc.IsLocal = true
	pc.BaseURL = upstream.URL + "/v1"
	pc.DefaultModel = "stub-model"
	pc.Wire = llm.WireChatCompletions
	snap.Providers[llm.ProviderLMStudio] = pc
	if err := srv.llmSettings.Update(&snap, l.DB()); err != nil {
		t.Fatal(err)
	}

	post := func(body map[string]any, token string) *httptest.ResponseRecorder {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/evals/llm/bootstrap", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}
	base := map[string]any{
		"role": "copilot", "provider": "lmstudio", "model": "stub-model",
		"max_tokens": 64, "timeout_s": 10, "budget_usd": 0, "confirm": true,
	}
	// Auth and explicit confirmation are mandatory.
	baseNoConfirm := map[string]any{
		"role": "copilot", "provider": "lmstudio", "model": "stub-model", "confirm": false,
	}
	if rec := post(baseNoConfirm, "test-token"); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing confirm status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := post(base, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := post(base, "kbt_lab_not_operator"); rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Fatalf("non-operator bearer status=%d body=%s", rec.Code, rec.Body.String())
	}
	invalid := []struct {
		name string
		body map[string]any
	}{
		{"max tokens high", map[string]any{"provider": "lmstudio", "model": "stub-model", "confirm": true, "max_tokens": 32769}},
		{"max tokens low", map[string]any{"provider": "lmstudio", "model": "stub-model", "confirm": true, "max_tokens": -1}},
		{"timeout high", map[string]any{"provider": "lmstudio", "model": "stub-model", "confirm": true, "timeout_s": 901}},
		{"budget high", map[string]any{"provider": "lmstudio", "model": "stub-model", "confirm": true, "budget_usd": 1001}},
		{"budget negative", map[string]any{"provider": "lmstudio", "model": "stub-model", "confirm": true, "budget_usd": -0.01}},
		{"missing provider/model", map[string]any{"confirm": true}},
		{"unknown provider", map[string]any{"provider": "not-a-provider", "model": "x", "confirm": true}},
		{"bogus effort", map[string]any{"provider": "lmstudio", "model": "stub-model", "confirm": true, "reasoning_effort": "extreme"}},
		{"unknown role", map[string]any{"role": "no-such-role", "provider": "lmstudio", "model": "stub-model", "confirm": true}},
	}
	for _, tc := range invalid {
		if rec := post(tc.body, "test-token"); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status=%d body=%s", tc.name, rec.Code, rec.Body.String())
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("refused starts must not call the provider, got %d calls", calls.Load())
	}
	rec := post(base, "test-token")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start status=%d body=%s", rec.Code, rec.Body.String())
	}
	var started struct {
		OK  bool           `json:"ok"`
		Run map[string]any `json:"run"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	runID, _ := started.Run["run_id"].(string)
	if !started.OK || runID == "" {
		t.Fatalf("start response=%s", rec.Body.String())
	}

	var snapRun map[string]any
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		getReq := httptest.NewRequest(http.MethodGet, "/api/evals/llm/bootstrap?run_id="+runID, nil)
		getReq.Header.Set("Authorization", "Bearer test-token")
		getRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(getRec, getReq)
		if getRec.Code != http.StatusOK {
			t.Fatalf("get status=%d body=%s", getRec.Code, getRec.Body.String())
		}
		var out struct {
			OK  bool           `json:"ok"`
			Run map[string]any `json:"run"`
		}
		if err := json.Unmarshal(getRec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		snapRun = out.Run
		status, _ := snapRun["status"].(string)
		if status == "completed" {
			break
		}
		if status == "failed" || status == "cancelled" {
			t.Fatalf("eval run failed/cancelled: %s", getRec.Body.String())
		}
		time.Sleep(25 * time.Millisecond)
	}
	if snapRun == nil || snapRun["status"] != "completed" {
		t.Fatalf("eval run did not complete: %+v", snapRun)
	}
	if got := calls.Load(); got != 10 {
		t.Fatalf("upstream calls=%d want 10 scored fixtures", got)
	}
	if completed, _ := snapRun["completed"].(float64); completed != 10 {
		t.Fatalf("completed=%v", snapRun["completed"])
	}
	reportAny, ok := snapRun["report"].(map[string]any)
	if !ok || reportAny["role"] != "copilot" || reportAny["provider"] != "lmstudio" || reportAny["model"] != "stub-model" {
		t.Fatalf("report=%v", snapRun["report"])
	}
	// Report is persisted under the eval store for /api/evals/llm and
	// /api/llm/route to read; the transient checkpoint is removed.
	stored, err := srv.evalStore.Read("copilot", "lmstudio", "stub-model")
	if err != nil || stored == nil || stored.Total != 10 {
		t.Fatalf("stored report=%+v err=%v", stored, err)
	}
	if _, err := os.Stat(evals.LiveCheckpointPath(evalDir, "copilot", "lmstudio", "stub-model")); err == nil {
		t.Fatal("completed run left checkpoint behind")
	}
	if !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("unexpected start body=%s", rec.Body.String())
	}
	// A sequential restart loop is rate limited without calling the provider.
	before := calls.Load()
	limited := post(base, "test-token")
	if limited.Code != http.StatusTooManyRequests || !strings.Contains(limited.Body.String(), "rate_limited") {
		t.Fatalf("rate-limited restart status=%d body=%s", limited.Code, limited.Body.String())
	}
	if calls.Load() != before {
		t.Fatalf("rate-limited restart called provider: %d -> %d", before, calls.Load())
	}
}

func newEvalBootstrapTestEnv(t *testing.T) (*Server, *ledger.Ledger, string) {
	t.Helper()
	t.Setenv("KUBONA_API_TOKEN", "test-token")
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "1")
	t.Setenv("KUBONA_ENV", "test")
	t.Setenv("KUBONA_LLM_BUDGET_USD", "")
	dbPath := filepath.Join(t.TempDir(), "evalboot.db")
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	sm := session.NewManager(l)
	jr := jobs.NewRunner(l, nil, 1)
	sup := supervisor.NewSupervisor(l)
	wd := watchdog.NewTaskWatchdog(l, sup)
	srv := NewServer(l, sm, jr, sup, wd)
	srv.evalStore = evals.Store{Dir: t.TempDir()}
	return srv, l, srv.evalStore.Dir
}

func postEvalBootstrap(t *testing.T, srv *Server, body map[string]any, token string) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/evals/llm/bootstrap", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func evalBootstrapRunSnapshot(t *testing.T, srv *Server, runID, token string) map[string]any {
	t.Helper()
	getReq := httptest.NewRequest(http.MethodGet, "/api/evals/llm/bootstrap?run_id="+runID, nil)
	getReq.Header.Set("Authorization", "Bearer "+token)
	getRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("get eval run status=%d body=%s", getRec.Code, getRec.Body.String())
	}
	var out struct {
		OK  bool           `json:"ok"`
		Run map[string]any `json:"run"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &out); err != nil || !out.OK || out.Run == nil {
		t.Fatalf("get eval run body=%s err=%v", getRec.Body.String(), err)
	}
	return out.Run
}

func waitEvalBootstrapStatus(t *testing.T, srv *Server, runID, token string, wantStatuses ...string) map[string]any {
	t.Helper()
	want := map[string]bool{}
	for _, s := range wantStatuses {
		want[s] = true
	}
	deadline := time.Now().Add(10 * time.Second)
	var last map[string]any
	for time.Now().Before(deadline) {
		last = evalBootstrapRunSnapshot(t, srv, runID, token)
		if status, _ := last["status"].(string); want[status] {
			return last
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("eval run did not reach %v; last=%+v", wantStatuses, last)
	return nil
}

func TestEvalBootstrapCloudSpendLedgerAndBudgetRefusal(t *testing.T) {
	var calls atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl-cloud", "model": "deepseek-v4.1-flash",
			"choices": []any{map[string]any{
				"index": 0, "finish_reason": "stop",
				"message": map[string]any{"role": "assistant", "content": `{"supported":0.8,"refuted":0.1,"unverified":0.1}`},
			}},
			"usage": map[string]any{"prompt_tokens": 1000, "completion_tokens": 500, "total_tokens": 1500},
		})
	}))
	t.Cleanup(upstream.Close)

	srv, l, _ := newEvalBootstrapTestEnv(t)
	snap := srv.llmSettings.GetSnapshot()
	snap.AirGapped = false
	pc := snap.Providers[llm.ProviderOpenCode]
	pc.Enabled = true
	pc.IsLocal = false
	pc.BaseURL = upstream.URL + "/v1"
	pc.DefaultModel = "deepseek-v4.1-flash"
	pc.APIKey = "test-key"
	pc.Wire = llm.WireChatCompletions
	snap.Providers[llm.ProviderOpenCode] = pc
	snap.ActiveProvider = llm.ProviderOpenCode
	snap.ActiveModel = "deepseek-v4.1-flash"
	if err := srv.llmSettings.Update(&snap, l.DB()); err != nil {
		t.Fatalf("configure cloud provider: %v", err)
	}
	// Keep the live NewServer client so the real OnSpend hook and budget guard
	// are exercised against the ledger.
	body := map[string]any{
		"role": "copilot", "provider": "opencode", "model": "deepseek-v4.1-flash",
		"max_tokens": 64, "timeout_s": 10, "budget_usd": 1.0, "confirm": true,
	}
	if _, _, err := srv.llmSettings.SetAirGapped(true, l.DB()); err != nil {
		t.Fatalf("set air gap: %v", err)
	}
	if rec := postEvalBootstrap(t, srv, body, "test-token"); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "Air-Gap") {
		t.Fatalf("air-gapped cloud bootstrap status=%d body=%s", rec.Code, rec.Body.String())
	}
	if calls.Load() != 0 {
		t.Fatalf("air-gapped cloud bootstrap called provider %d times", calls.Load())
	}
	if _, _, err := srv.llmSettings.SetAirGapped(false, l.DB()); err != nil {
		t.Fatalf("clear air gap: %v", err)
	}
	if rec := postEvalBootstrap(t, srv, map[string]any{
		"role": "copilot", "provider": "opencode", "model": "deepseek-v4.1-flash",
		"max_tokens": 64, "timeout_s": 10, "budget_usd": 0, "confirm": true,
	}, "test-token"); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "positive per-run budget_usd") {
		t.Fatalf("cloud zero-budget status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec := postEvalBootstrap(t, srv, body, "test-token")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("cloud start status=%d body=%s", rec.Code, rec.Body.String())
	}
	var started struct {
		Run map[string]any `json:"run"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	runID, _ := started.Run["run_id"].(string)
	done := waitEvalBootstrapStatus(t, srv, runID, "test-token", "completed", "failed", "cancelled")
	if done["status"] != "completed" {
		t.Fatalf("cloud eval failed: %+v", done)
	}
	if calls.Load() != 10 {
		t.Fatalf("cloud provider calls=%d want 10", calls.Load())
	}
	rows, err := l.DB().Query(`SELECT payload FROM ledger_events WHERE event_type = 'llm_spend_estimated'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	eventCount := 0
	totalEstimated := 0.0
	for rows.Next() {
		var payloadStr string
		if err := rows.Scan(&payloadStr); err != nil {
			t.Fatal(err)
		}
		var payload struct {
			Provider     string   `json:"provider"`
			EstimatedUSD *float64 `json:"estimated_usd"`
			Unmetered    *bool    `json:"unmetered"`
		}
		if err := json.Unmarshal([]byte(payloadStr), &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Provider != "opencode" || payload.EstimatedUSD == nil || *payload.EstimatedUSD <= 0 || (payload.Unmetered != nil && *payload.Unmetered) {
			t.Fatalf("unexpected spend event payload: %s", payloadStr)
		}
		eventCount++
		totalEstimated += *payload.EstimatedUSD
	}
	if eventCount != 10 || totalEstimated <= 0 {
		t.Fatalf("spend ledger events=%d estimated=%.9f", eventCount, totalEstimated)
	}
	if spent, _ := done["spent_usd"].(float64); spent <= 0 || spent < totalEstimated*0.99 {
		t.Fatalf("run spent_usd=%v does not reflect ledger events %.9f", done["spent_usd"], totalEstimated)
	}
	report, ok := done["report"].(map[string]any)
	if !ok || report["role"] != "copilot" || report["provider"] != "opencode" {
		t.Fatalf("cloud eval report missing: %+v", done["report"])
	}
	// A global cap below the recorded spend refuses the next bootstrap before
	// any provider call is made.
	t.Setenv("KUBONA_LLM_BUDGET_USD", "0.00000001")
	beforeCalls := calls.Load()
	refused := postEvalBootstrap(t, srv, body, "test-token")
	if refused.Code == http.StatusAccepted || !strings.Contains(refused.Body.String(), "budget") {
		t.Fatalf("capped cloud bootstrap status=%d body=%s", refused.Code, refused.Body.String())
	}
	if calls.Load() != beforeCalls {
		t.Fatalf("budget-refused bootstrap called provider: %d -> %d", beforeCalls, calls.Load())
	}
}

func TestEvalBootstrapCheckpointResumeValidatesIdentityAndSkipsCompleted(t *testing.T) {
	var calls atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl-resume", "model": "stub-model",
			"choices": []any{map[string]any{
				"index": 0, "finish_reason": "stop",
				"message": map[string]any{"role": "assistant", "content": `{"supported":0.7,"refuted":0.2,"unverified":0.1}`},
			}},
			"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
		})
	}))
	t.Cleanup(upstream.Close)

	srv, _, evalDir := newEvalBootstrapTestEnv(t)
	snap := srv.llmSettings.GetSnapshot()
	snap.AirGapped = false
	pc := snap.Providers[llm.ProviderLMStudio]
	pc.Enabled = true
	pc.IsLocal = true
	pc.BaseURL = upstream.URL + "/v1"
	pc.DefaultModel = "stub-model"
	pc.Wire = llm.WireChatCompletions
	snap.Providers[llm.ProviderLMStudio] = pc
	if err := srv.llmSettings.Update(&snap, srv.Ledger().DB()); err != nil {
		t.Fatalf("configure local provider: %v", err)
	}
	set, err := evals.Load("copilot")
	if err != nil {
		t.Fatal(err)
	}
	checkpoint := evals.LiveCheckpointPath(evalDir, "copilot", "lmstudio", "stub-model")
	body := map[string]any{
		"role": "copilot", "provider": "lmstudio", "model": "stub-model",
		"max_tokens": 64, "timeout_s": 10, "budget_usd": 0, "confirm": true,
	}
	// Identity mismatch on an existing checkpoint refuses before provider use.
	if err := evals.WriteLiveCheckpoint(checkpoint, evals.PredictionFile{
		Role: "copilot", Provider: "lmstudio", Model: "other-model", FixturesSHA256: set.SHA256,
	}); err != nil {
		t.Fatal(err)
	}
	rec := postEvalBootstrap(t, srv, body, "test-token")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "identity does not match") {
		t.Fatalf("mismatched checkpoint status=%d body=%s", rec.Code, rec.Body.String())
	}
	if calls.Load() != 0 {
		t.Fatalf("mismatched checkpoint called provider %d times", calls.Load())
	}
	// Seed a valid partial checkpoint with the first two scored fixtures.
	scored := make([]evals.Fixture, 0, set.ScoredCount())
	for _, f := range set.Fixtures {
		if f.Trust != evals.TrustUnscored {
			scored = append(scored, f)
		}
	}
	if len(scored) < 3 {
		t.Fatalf("expected at least 3 scored fixtures, got %d", len(scored))
	}
	partial := evals.PredictionFile{
		Role: "copilot", Provider: "lmstudio", Model: "stub-model", FixturesSHA256: set.SHA256,
		Predictions: []evals.Prediction{
			{ID: scored[0].ID, Probabilities: map[string]float64{"supported": 0.6, "refuted": 0.2, "unverified": 0.2}},
			{ID: scored[1].ID, Probabilities: map[string]float64{"supported": 0.5, "refuted": 0.3, "unverified": 0.2}},
		},
	}
	if err := evals.WriteLiveCheckpoint(checkpoint, partial); err != nil {
		t.Fatal(err)
	}
	rec = postEvalBootstrap(t, srv, body, "test-token")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("resume start status=%d body=%s", rec.Code, rec.Body.String())
	}
	var started struct {
		Run map[string]any `json:"run"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	runID, _ := started.Run["run_id"].(string)
	done := waitEvalBootstrapStatus(t, srv, runID, "test-token", "completed", "failed", "cancelled")
	if done["status"] != "completed" {
		t.Fatalf("resume eval failed: %+v", done)
	}
	if calls.Load() != int64(set.ScoredCount()-2) {
		t.Fatalf("resume called provider %d times, want %d", calls.Load(), set.ScoredCount()-2)
	}
	if completed, _ := done["completed"].(float64); int(completed) != set.ScoredCount() {
		t.Fatalf("resume completed=%v want %d", done["completed"], set.ScoredCount())
	}
	if fixtures, _ := done["completed_fixtures"].([]any); len(fixtures) != set.ScoredCount() {
		t.Fatalf("completed_fixtures=%v", done["completed_fixtures"])
	}
	reportAny, ok := done["report"].(map[string]any)
	if !ok || int(reportAny["total"].(float64)) != set.ScoredCount() {
		t.Fatalf("resume report=%v", done["report"])
	}
	if _, err := os.Stat(checkpoint); !os.IsNotExist(err) {
		t.Fatalf("completed resume left checkpoint behind: %v", err)
	}
}

func TestEvalBootstrapSingleActiveRunAndCancel(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	closeRelease := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(closeRelease)
	var calls atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
			return
		case <-release:
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl-block", "model": "stub-model",
			"choices": []any{map[string]any{
				"index": 0, "finish_reason": "stop",
				"message": map[string]any{"role": "assistant", "content": `{"supported":0.7,"refuted":0.2,"unverified":0.1}`},
			}},
			"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
		})
	}))
	t.Cleanup(upstream.Close)

	srv, _, evalDir := newEvalBootstrapTestEnv(t)
	snap := srv.llmSettings.GetSnapshot()
	snap.AirGapped = false
	pc := snap.Providers[llm.ProviderLMStudio]
	pc.Enabled = true
	pc.IsLocal = true
	pc.BaseURL = upstream.URL + "/v1"
	pc.DefaultModel = "stub-model"
	pc.Wire = llm.WireChatCompletions
	snap.Providers[llm.ProviderLMStudio] = pc
	if err := srv.llmSettings.Update(&snap, srv.Ledger().DB()); err != nil {
		t.Fatalf("configure local provider: %v", err)
	}
	body := map[string]any{
		"role": "copilot", "provider": "lmstudio", "model": "stub-model",
		"max_tokens": 64, "timeout_s": 30, "budget_usd": 0, "confirm": true,
	}
	rec := postEvalBootstrap(t, srv, body, "test-token")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start status=%d body=%s", rec.Code, rec.Body.String())
	}
	var startedRun struct {
		Run map[string]any `json:"run"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &startedRun); err != nil {
		t.Fatal(err)
	}
	runID, _ := startedRun.Run["run_id"].(string)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("eval provider call did not start")
	}
	// A second simultaneous start must be refused with 409 and never reach
	// the provider.
	second := postEvalBootstrap(t, srv, body, "test-token")
	if second.Code != http.StatusConflict || !strings.Contains(second.Body.String(), "request_in_progress") {
		t.Fatalf("second active start status=%d body=%s", second.Code, second.Body.String())
	}
	if calls.Load() != 1 {
		t.Fatalf("simultaneous start reached provider: calls=%d", calls.Load())
	}
	getReq := httptest.NewRequest(http.MethodGet, "/api/evals/llm/bootstrap", nil)
	getReq.Header.Set("Authorization", "Bearer test-token")
	getRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK || !strings.Contains(getRec.Body.String(), `"active":true`) || !strings.Contains(getRec.Body.String(), runID) {
		t.Fatalf("active status query=%d body=%s", getRec.Code, getRec.Body.String())
	}
	// Cancel the active run; the request context stops the provider call and
	// the checkpoint is retained for resume, status becomes cancelled.
	delReq := httptest.NewRequest(http.MethodDelete, "/api/evals/llm/bootstrap?run_id="+runID, nil)
	delReq.Header.Set("Authorization", "Bearer test-token")
	delRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusAccepted || !strings.Contains(delRec.Body.String(), `"cancelled":true`) {
		t.Fatalf("cancel status=%d body=%s", delRec.Code, delRec.Body.String())
	}
	closeRelease()
	done := waitEvalBootstrapStatus(t, srv, runID, "test-token", "cancelled", "failed", "completed")
	if done["status"] != "cancelled" || done["resumable"] != true {
		t.Fatalf("cancelled run wrong: %+v", done)
	}
	checkpoint := evals.LiveCheckpointPath(evalDir, "copilot", "lmstudio", "stub-model")
	if _, exists, err := evals.ReadLiveCheckpoint(checkpoint); err != nil || !exists {
		t.Fatalf("cancelled run checkpoint exists=%v err=%v", exists, err)
	}
}

func TestEvalBootstrapIsolatesPerRunSpendAndPersistsAcrossRestart(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "test-token")
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "1")
	t.Setenv("KUBONA_ENV", "test")
	var calls atomic.Int64
	dbPath := t.TempDir() + "/evalboot-iso.db"
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		// Inject unrelated concurrent daemon spend (including an unmetered event)
		// while the eval run is in progress: per-run spend attribution must NOT
		// count unrelated chat/tribunal ledger rows against this eval run.
		if n == 2 {
			_ = l.AppendEvent("global", "llm_spend_estimated", map[string]any{
				"provider": "openai", "model": "unrelated-chat", "estimated_usd": 50.0,
			})
			_ = l.AppendEvent("global", "llm_spend_estimated", map[string]any{
				"provider": "openai", "model": "unrelated-unmetered", "unmetered": true,
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl-iso", "model": "stub-model",
			"choices": []any{map[string]any{
				"index": 0, "finish_reason": "stop",
				"message": map[string]any{"role": "assistant", "content": `{"supported":0.8,"refuted":0.1,"unverified":0.1}`},
			}},
			"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
		})
	}))
	t.Cleanup(upstream.Close)

	sm := session.NewManager(l)
	jr := jobs.NewRunner(l, nil, 1)
	sup := supervisor.NewSupervisor(l)
	wd := watchdog.NewTaskWatchdog(l, sup)
	srv := NewServer(l, sm, jr, sup, wd)
	evalDir := t.TempDir()
	srv.evalStore = evals.Store{Dir: evalDir}

	snap := srv.llmSettings.GetSnapshot()
	snap.AirGapped = false
	pc := snap.Providers[llm.ProviderLMStudio]
	pc.Enabled = true
	pc.IsLocal = true
	pc.BaseURL = upstream.URL + "/v1"
	pc.DefaultModel = "stub-model"
	pc.Wire = llm.WireChatCompletions
	snap.Providers[llm.ProviderLMStudio] = pc
	if err := srv.llmSettings.Update(&snap, l.DB()); err != nil {
		t.Fatal(err)
	}

	rec := postEvalBootstrap(t, srv, map[string]any{
		"role": "copilot", "provider": "lmstudio", "model": "stub-model",
		"max_tokens": 64, "timeout_s": 10, "budget_usd": 0.05, "confirm": true,
	}, "test-token")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start status=%d body=%s", rec.Code, rec.Body.String())
	}
	var started struct {
		Run map[string]any `json:"run"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	runID, _ := started.Run["run_id"].(string)
	done := waitEvalBootstrapStatus(t, srv, runID, "test-token", "completed", "failed", "cancelled")
	if done["status"] != "completed" {
		t.Fatalf("unrelated ledger spend falsely aborted eval run: %+v", done)
	}
	if spent, _ := done["spent_usd"].(float64); spent != 0 {
		t.Fatalf("local eval run spent_usd=%v want 0 (unrelated spend leaked)", spent)
	}

	// Simulate daemon restart: a fresh Server pointing at the same evalStore.Dir
	// must still serve the persisted run summary on GET /api/evals/llm/bootstrap.
	srv2 := NewServer(l, sm, jr, sup, wd)
	srv2.evalStore = evals.Store{Dir: evalDir}
	getReq := httptest.NewRequest(http.MethodGet, "/api/evals/llm/bootstrap?run_id="+runID, nil)
	getReq.Header.Set("Authorization", "Bearer test-token")
	getRec := httptest.NewRecorder()
	srv2.Handler().ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK || !strings.Contains(getRec.Body.String(), runID) || !strings.Contains(getRec.Body.String(), `"status":"completed"`) {
		t.Fatalf("persisted eval run missing after restart: %d %s", getRec.Code, getRec.Body.String())
	}

	// Verify interrupted-status recovery when an in-progress snapshot survives crash.
	stalePath := filepath.Join(evalDir, "bootstrap-latest.json")
	staleRaw, _ := json.Marshal(map[string]any{
		"run_id": "evalboot_crashed", "role": "copilot", "provider": "lmstudio", "model": "stub-model",
		"status": "running", "current_fixture": "f1",
	})
	if err := os.WriteFile(stalePath, staleRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	cpPath := evals.LiveCheckpointPath(evalDir, "copilot", "lmstudio", "stub-model")
	if err := os.WriteFile(cpPath, []byte(`{"role":"copilot","provider":"lmstudio","model":"stub-model"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	getCrash := httptest.NewRequest(http.MethodGet, "/api/evals/llm/bootstrap", nil)
	getCrash.Header.Set("Authorization", "Bearer test-token")
	crashRec := httptest.NewRecorder()
	srv2.Handler().ServeHTTP(crashRec, getCrash)
	if crashRec.Code != http.StatusOK || !strings.Contains(crashRec.Body.String(), `"status":"interrupted"`) || !strings.Contains(crashRec.Body.String(), `"resumable":true`) {
		t.Fatalf("crashed run must surface interrupted+resumable after restart: %d %s", crashRec.Code, crashRec.Body.String())
	}
}
