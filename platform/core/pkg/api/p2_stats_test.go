package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func TestP2StatsPreregAlphaWealthProtocolDiffAndConfirmatoryGate(t *testing.T) {
	srv, sid, cleanup := newP0TrustServer(t)
	defer cleanup()

	// 1. Commit a preregistration.
	w := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/preregistrations", "op-token", map[string]any{
		"id":               "prereg_api_1",
		"primary_endpoint": "logical_error_rate",
		"null_hypothesis":  "LER_cand >= LER_surface",
		"alpha_budget":     0.05,
		"sample_size_rule": "shots >= 2000",
		"stop_rule":        "e_value >= 20",
		"protocol_spec":    map[string]any{"noise_model": "si1000", "decoder": "bplsd", "shots": 2000},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("commit prereg: %d %s", w.Code, w.Body.String())
	}

	// 2. Seed a server_measured baseline run.
	_, err := srv.ledger.RecordQecRun(ledger.QecRunRecord{
		RunID: "base_p2_1", SessionID: sid, CodeCanonicalHash: "surf_d3",
		CodeFamily: "rotated_surface", N: 17, K: 1, DProved: 3,
		NoiseModel: "si1000", Decoder: "bplsd", Seeds: []int{7},
		Shots: 2000, Errors: 30, LogicalErrorRate: 0.015, CILow: 0.010, CIHigh: 0.020,
		ExecutionStatus: "completed", MeasurementStatus: "valid", ProvenanceTier: "server_measured", JobID: "job_b1",
	})
	if err != nil {
		t.Fatalf("seed baseline: %v", err)
	}

	// 3. Test e-GAI alpha-wealth spend.
	w = p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/stats/alpha-wealth", "op-token", map[string]any{
		"test_id": "test_1", "e_value": 55.0, "alpha_spend": 0.02,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("alpha-wealth step: %d %s", w.Code, w.Body.String())
	}

	// 4. Confirmatory check passes when all 5 gates hold.
	execAt := time.Now().UTC().Add(time.Minute).Format(time.RFC3339)
	w = p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/stats/confirmatory-check", "op-token", map[string]any{
		"preregistration_id": "prereg_api_1",
		"executed_at":        execAt,
		"executed_spec":      map[string]any{"noise_model": "si1000", "decoder": "bplsd", "shots": 2000},
		"e_value":            55.0,
		"alpha_spend":        0.02,
		"baseline_run_id":    "base_p2_1",
		"novelty": map[string]any{
			"method": "tanner_canonical_hash", "subject_hash": "h123",
			"nearest_distance": 1.0, "min_threshold": 0.5, "novel": true, "catalog_size": 20,
		},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("confirmatory check: %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Verdict struct {
			Confirmatory bool   `json:"confirmatory"`
			ClaimClass   string `json:"claim_class"`
		} `json:"verdict"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if !out.Verdict.Confirmatory || out.Verdict.ClaimClass != "confirmatory" {
		t.Fatalf("expected confirmatory verdict, got %s", w.Body.String())
	}

	// 5. Stopped & Closed e-BH endpoint.
	w = p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/stats/ebh", "op-token", map[string]any{
		"e_values": []float64{65.0, 2.0, 0.5}, "alpha": 0.05,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("ebh: %d %s", w.Code, w.Body.String())
	}
}
