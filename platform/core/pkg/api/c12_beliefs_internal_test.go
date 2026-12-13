package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func TestBeliefStatePersistsUpdatesOnSettledRunAndEnqueuesReviewTasks(t *testing.T) {
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	srv, sid, cleanup := newP0TrustServer(t)
	defer cleanup()

	eig := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/discovery-loop/eig", "op-token", map[string]any{
		"hypotheses": []map[string]any{
			{"hypothesis_id": "h_a", "statement": "surface code wins", "prior_prob": 0.5},
			{"hypothesis_id": "h_b", "statement": "repetition code wins", "prior_prob": 0.5},
		},
		"candidates": []map[string]any{{
			"experiment_id": "e1", "description": "decode both", "spec": map[string]any{},
			"estimated_usd": 0.0,
			"likelihoods":   map[string]any{"h_a": []float64{0.9, 0.1}, "h_b": []float64{0.1, 0.9}},
		}},
		"sim_calibration_residual": 0.01, "sim_calibration_tolerance": 0.05,
	})
	if eig.Code != http.StatusOK {
		t.Fatalf("eig = %d %s", eig.Code, eig.Body.String())
	}
	before := p0Do(t, srv, http.MethodGet, "/api/sessions/"+sid+"/discovery-loop/beliefs", "op-token", nil)
	if before.Code != http.StatusOK || !jsonContains(before.Body.String(), "h_a") {
		t.Fatalf("beliefs before = %d %s", before.Code, before.Body.String())
	}

	if _, err := srv.ledger.RecordQecRun(ledger.QecRunRecord{
		RunID: "run_support", SessionID: sid, HypothesisID: "h_a", CodeFamily: "surface",
		N: 9, K: 1, DProved: 3, Seeds: []int{7}, ProvenanceTier: "server_measured",
		ScientificOutcome: "supports", Shots: 100, Errors: 1, LogicalErrorRate: 0.01,
	}); err != nil {
		t.Fatalf("record run: %v", err)
	}
	after := p0Do(t, srv, http.MethodGet, "/api/sessions/"+sid+"/discovery-loop/beliefs", "op-token", nil)
	if after.Code != http.StatusOK {
		t.Fatalf("beliefs after = %d %s", after.Code, after.Body.String())
	}
	var payload struct {
		State struct {
			Hypotheses []struct {
				HypothesisID string   `json:"hypothesis_id"`
				Posterior    float64  `json:"posterior_prob"`
				EvidenceRuns []string `json:"evidence_runs"`
			} `json:"hypotheses"`
		} `json:"belief_state"`
	}
	if err := json.Unmarshal(after.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode beliefs: %v", err)
	}
	var ha *struct {
		HypothesisID string   `json:"hypothesis_id"`
		Posterior    float64  `json:"posterior_prob"`
		EvidenceRuns []string `json:"evidence_runs"`
	}
	for i := range payload.State.Hypotheses {
		if payload.State.Hypotheses[i].HypothesisID == "h_a" {
			ha = &payload.State.Hypotheses[i]
		}
	}
	if ha == nil || ha.Posterior <= 0.5 || !containsString(ha.EvidenceRuns, "run_support") {
		t.Fatalf("belief did not update from the settled run: %+v", payload.State.Hypotheses)
	}

	review := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/discovery-loop/review-tasks", "op-token", map[string]any{
		"enqueue": true,
		"critiques": []map[string]any{{
			"critique_id": "c1", "section": "results", "severity": "major",
			"text": "LER claim conflicts with the ledger", "cited_metric": "ler",
			"reviewer_asserted": "0.1", "actual_ledger_val": "0.01",
		}},
	})
	if review.Code != http.StatusOK || !jsonContains(review.Body.String(), `"enqueued":`) {
		t.Fatalf("review-tasks = %d %s", review.Code, review.Body.String())
	}
	if !strings.Contains(review.Body.String(), `"enqueued":1`) {
		t.Fatalf("review task not enqueued: %s", review.Body.String())
	}
}

func containsString(items []string, want string) bool {
	for _, v := range items {
		if v == want {
			return true
		}
	}
	return false
}
