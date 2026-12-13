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
	retract := p0Do(t, srv, http.MethodPost, "/api/qec/claims/"+body.Result.Claim.ClaimID+"/status", "op-token", map[string]any{
		"status": "retracted", "reason": "superseded by a corrected run", "actor": "reviewer",
	})
	if retract.Code != http.StatusOK || !jsonContains(retract.Body.String(), `"status":"retracted"`) {
		t.Fatalf("retract = %d %s", retract.Code, retract.Body.String())
	}
}
