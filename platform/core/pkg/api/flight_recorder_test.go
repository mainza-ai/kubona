package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCampaignFlightRecorderEndpoint(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()

	// 1. Create a session
	sid := w2mkSession(t, h, "Flight Recorder Test Session")

	// 2. Mint a claim and append spend/halt events
	_, err := srv.Ledger().MintClaimRecord(sid, "disconfirmation", "Hypothesis H1 refuted by experiment", -1, -1, -1, "FALSIFIED", `{"refutation_delta": 0.42}`)
	if err != nil {
		t.Fatalf("MintClaimRecord: %v", err)
	}
	if err := srv.Ledger().AppendEvent(sid, "tool_loop_capped", map[string]any{
		"amount_usd": 150.0,
		"ceiling":    150.0,
	}); err != nil {
		t.Fatalf("AppendEvent: %v", err)
	}

	// 3. Query flight-recorder via /api/campaigns/{id}/flight-recorder
	start := time.Now()
	req := httptest.NewRequest(http.MethodGet, "/api/campaigns/"+sid+"/flight-recorder", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	elapsed := time.Since(start)

	if w.Code != http.StatusOK {
		t.Fatalf("flight recorder returned %d: %s", w.Code, w.Body.String())
	}
	if elapsed > 2*time.Second {
		t.Fatalf("flight recorder response took %v (audit gate requires <60s)", elapsed)
	}

	var resp struct {
		OK              bool    `json:"ok"`
		SessionID       string  `json:"session_id"`
		TerminalVerdict string  `json:"terminal_verdict"`
		StopReason      string  `json:"stop_reason"`
		SpentUSD        float64 `json:"spent_usd"`
		SpendLimitUSD   float64 `json:"spend_limit_usd"`
		LastClaims      []any   `json:"last_claims"`
		RecentEvents    []any   `json:"recent_events"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode flight recorder response: %v", err)
	}

	if !resp.OK || resp.SessionID != sid {
		t.Errorf("unexpected flight recorder payload: %+v", resp)
	}
	if resp.TerminalVerdict != "BUDGET_EXHAUSTED" {
		t.Errorf("want terminal verdict BUDGET_EXHAUSTED, got %q", resp.TerminalVerdict)
	}
	if len(resp.LastClaims) == 0 {
		t.Errorf("expected last claims in flight recorder payload")
	}

	// 4. Ghost session returns 404
	ghostReq := httptest.NewRequest(http.MethodGet, "/api/campaigns/sess-ghost/flight-recorder", nil)
	ghostW := httptest.NewRecorder()
	h.ServeHTTP(ghostW, ghostReq)
	if ghostW.Code != http.StatusNotFound {
		t.Errorf("ghost flight recorder must 404, got %d", ghostW.Code)
	}
}

func TestFlightRecorderSQLAggregatesAndFilters(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()
	sid := w2mkSession(t, h, "Flight Recorder Aggregates")

	for i := 0; i < 1000; i++ {
		if err := srv.Ledger().AppendEvent(sid, "job_settled", map[string]any{"n": i}); err != nil {
			t.Fatalf("seed event %d: %v", i, err)
		}
	}
	if err := srv.Ledger().AppendEvent(sid, "chat_message_appended", map[string]any{"text": "noise"}); err != nil {
		t.Fatalf("seed noise: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet,
		"/api/campaigns/"+sid+"/flight-recorder?event_type=job_settled&limit=10", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("filtered flight recorder = %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		StepCount   int   `json:"step_count"`
		TotalEvents int   `json:"total_events"`
		Limit       int   `json:"limit"`
		HasMore     bool  `json:"has_more"`
		Events      []any `json:"recent_events"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.StepCount != 1000 {
		t.Fatalf("step_count = %d, want 1000", resp.StepCount)
	}
	if resp.TotalEvents != 1000 {
		t.Fatalf("total_events = %d, want 1000 (filtered)", resp.TotalEvents)
	}
	if len(resp.Events) != 10 || resp.Limit != 10 || !resp.HasMore {
		t.Fatalf("page = len %d limit %d has_more %v", len(resp.Events), resp.Limit, resp.HasMore)
	}
}
