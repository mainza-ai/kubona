package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestLabClaimStatusPromoteAndRetract(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	srv, sid, cleanup := newP0TrustServer(t)
	defer cleanup()

	created := p0Do(t, srv, http.MethodPost, "/api/qec/claims", "op-token", map[string]any{
		"session_id": sid, "subject": "surface_d3", "predicate": "ler",
		"polarity": "positive", "status": "proposed", "conditions": map[string]any{},
		"value": 0.025, "has_value": true, "ci_low": 0.01, "ci_high": 0.05, "has_ci": true,
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create claim = %d %s", created.Code, created.Body.String())
	}
	var body struct {
		Result struct {
			Claim struct {
				ClaimID string `json:"claim_id"`
				Status  string `json:"status"`
			} `json:"claim"`
		} `json:"result"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &body); err != nil || body.Result.Claim.ClaimID == "" {
		t.Fatalf("create payload: %s", created.Body.String())
	}
	promote := p0Do(t, srv, http.MethodPost, "/api/qec/claims/"+body.Result.Claim.ClaimID+"/status", "op-token", map[string]any{
		"status": "accepted", "reason": "reviewed against ledger evidence", "actor": "reviewer",
	})
	if promote.Code != http.StatusOK || !jsonContains(promote.Body.String(), `"status":"accepted"`) {
		t.Fatalf("promote = %d %s", promote.Code, promote.Body.String())
	}
	var promoted struct {
		Claim struct {
			ValidFrom string `json:"valid_from"`
			ValidTo   string `json:"valid_to"`
		} `json:"claim"`
	}
	if err := json.Unmarshal(promote.Body.Bytes(), &promoted); err != nil {
		t.Fatalf("decode promoted claim: %v", err)
	}
	if promoted.Claim.ValidFrom == "" || promoted.Claim.ValidTo != "" {
		t.Fatalf("promoted accepted claim must have open bitemporal validity (valid_from!=empty, valid_to==empty), got valid_from=%q valid_to=%q", promoted.Claim.ValidFrom, promoted.Claim.ValidTo)
	}
	active := p0Do(t, srv, http.MethodGet, "/api/qec/claims?session_id="+sid, "op-token", nil)
	if active.Code != http.StatusOK || !jsonContains(active.Body.String(), body.Result.Claim.ClaimID) {
		t.Fatalf("promoted claim missing from active claims list: %d %s", active.Code, active.Body.String())
	}
	contradict := p0Do(t, srv, http.MethodPost, "/api/qec/claims", "op-token", map[string]any{
		"session_id": sid, "subject": "surface_d3", "predicate": "ler",
		"polarity": "positive", "status": "proposed", "conditions": map[string]any{},
		"value": 0.25, "has_value": true, "ci_low": 0.20, "ci_high": 0.30, "has_ci": true,
	})
	if contradict.Code != http.StatusCreated || !jsonContains(contradict.Body.String(), `"relation":"contradicts"`) {
		t.Fatalf("contradicting claim against accepted claim must classify as contradicts: %d %s", contradict.Code, contradict.Body.String())
	}
	retract := p0Do(t, srv, http.MethodPost, "/api/qec/claims/"+body.Result.Claim.ClaimID+"/status", "op-token", map[string]any{
		"status": "retracted", "reason": "superseded by a corrected run", "actor": "reviewer",
	})
	if retract.Code != http.StatusOK || !jsonContains(retract.Body.String(), `"status":"retracted"`) {
		t.Fatalf("retract = %d %s", retract.Code, retract.Body.String())
	}
	var retracted struct {
		Claim struct {
			ValidTo string `json:"valid_to"`
		} `json:"claim"`
	}
	if err := json.Unmarshal(retract.Body.Bytes(), &retracted); err != nil || retracted.Claim.ValidTo == "" {
		t.Fatalf("retracted claim must close valid_to: %s", retract.Body.String())
	}
}
