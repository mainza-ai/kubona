package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func TestQecRunsNotebookClaimsAndReportLintHandlers(t *testing.T) {
	srv, cleanup := setupManuscriptServer(t, nil)
	defer cleanup()
	sid := createSession(t, srv, "default")

	run := map[string]any{
		"run_id":              "run-api-1",
		"session_id":          sid,
		"code_canonical_hash": "abc123",
		"code_family":         "weight5_bb",
		"n":                   72,
		"k":                   12,
		"d_proved":            6,
		"schedule_id":         "sched-1",
		"noise_model":         "si1000",
		"decoder":             "bplsd",
		"p_physical":          0.003,
		"rounds":              2,
		"basis":               "z",
		"seeds":               []int{7},
		"shots":               256,
		"errors":              5,
		"logical_error_rate":  0.0195,
		"ci_low":              0.01,
		"ci_high":             0.03,
		"execution_status":    "completed",
		"measurement_status":  "valid",
		"scientific_outcome":  "supports",
	}

	// M-P0-1: direct client POST /api/qec/runs is refused with 403 by default.
	w := doJSON(t, srv, http.MethodPost, "/api/qec/runs", "", run)
	if w.Code != http.StatusForbidden {
		t.Fatalf("direct client POST /api/qec/runs = %d, want 403: %s", w.Code, w.Body.String())
	}
	// Server-executed runs are persisted via Ledger.RecordQecRun with provenance_tier=server_measured.
	if _, err := srv.Ledger().RecordQecRun(ledger.QecRunRecord{
		RunID:             "run-api-1",
		SessionID:         sid,
		CodeCanonicalHash: "abc123",
		CodeFamily:        "weight5_bb",
		N:                 72,
		K:                 12,
		DProved:           6,
		ScheduleID:        "sched-1",
		NoiseModel:        "si1000",
		Decoder:           "bplsd",
		PPhysical:         0.003,
		Rounds:            2,
		Basis:             "z",
		Seeds:             []int{7},
		Shots:             256,
		Errors:            5,
		LogicalErrorRate:  0.0195,
		CILow:             0.01,
		CIHigh:            0.03,
		ExecutionStatus:   "completed",
		MeasurementStatus: "valid",
		ScientificOutcome: "not-assessed",
		ProvenanceTier:    "server_measured",
		JobID:             "job-api-1",
	}); err != nil {
		t.Fatalf("seed server_measured qec run: %v", err)
	}
	w = doJSON(t, srv, http.MethodGet, "/api/qec/runs?session_id="+sid, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list qec runs = %d: %s", w.Code, w.Body.String())
	}
	var listed struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil || listed.Count != 1 {
		t.Fatalf("list qec runs = %s (err %v)", w.Body.String(), err)
	}
	w = doJSON(t, srv, http.MethodGet, "/api/qec/runs/run-api-1", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get qec run = %d: %s", w.Code, w.Body.String())
	}

	w = doJSON(t, srv, http.MethodPost, "/api/qec/have-we-tried", "", map[string]any{
		"session_id":          sid,
		"code_canonical_hash": "abc123",
		"schedule_id":         "sched-1",
		"noise_model":         "si1000",
		"decoder":             "bplsd",
		"p_physical":          0.003,
		"rounds":              2,
		"basis":               "z",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("have-we-tried = %d: %s", w.Code, w.Body.String())
	}
	var tried struct {
		Result struct {
			AlreadyTriedExact bool `json:"already_tried_exact"`
		} `json:"result"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &tried); err != nil || !tried.Result.AlreadyTriedExact {
		t.Fatalf("have-we-tried = %s (err %v)", w.Body.String(), err)
	}

	w = doJSON(t, srv, http.MethodPost, "/api/qec/notebook", "", map[string]any{
		"campaign_id":      "camp-api",
		"session_id":       sid,
		"entry_type":       "observation",
		"body":             "notebook entry",
		"evidence_run_ids": []string{"run-api-1"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("notebook append = %d: %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodGet, "/api/qec/notebook?campaign_id=camp-api", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("notebook list = %d: %s", w.Code, w.Body.String())
	}

	w = doJSON(t, srv, http.MethodPost, "/api/qec/claims", "", map[string]any{
		"session_id":       sid,
		"subject":          "code:abc123",
		"predicate":        "logical_error_rate",
		"polarity":         "positive",
		"value":            0.0195,
		"evidence_run_ids": []string{"run-api-1"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("claim record = %d: %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodGet, "/api/qec/claims?session_id="+sid, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("claim list = %d: %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodGet, "/api/qec/disputes?session_id="+sid, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("dispute list = %d: %s", w.Code, w.Body.String())
	}

	w = doJSON(t, srv, http.MethodPost, "/api/qec/report-lint", "", map[string]any{
		"report_markdown": "LER = 0.0195 run_id = run-api-1",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("report lint = %d: %s", w.Code, w.Body.String())
	}
	var lint struct {
		OK      bool `json:"ok"`
		Checked int  `json:"claims_checked"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &lint); err != nil || !lint.OK || lint.Checked != 1 {
		t.Fatalf("report lint = %s (err %v)", w.Body.String(), err)
	}
}
