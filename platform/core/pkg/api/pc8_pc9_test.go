package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSessionBibliographyRoundTripAndSync(t *testing.T) {
	bridge := &fakeManuscriptBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")

	// Empty list returns both count and total = 0.
	w := doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/bibliography", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET bibliography = %d: %s", w.Code, w.Body.String())
	}
	var listResp struct {
		OK      bool             `json:"ok"`
		Count   int              `json:"count"`
		Total   int              `json:"total"`
		Entries []map[string]any `json:"entries"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if !listResp.OK || listResp.Count != 0 || listResp.Total != 0 {
		t.Fatalf("expected empty bibliography, got %+v", listResp)
	}

	// POST with string "year" auto-populates publication_year.
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/bibliography", "", map[string]any{
		"id":      "arxiv:2401.00001",
		"title":   "High-threshold quantum LDPC codes",
		"authors": "Bravyi et al.",
		"year":    "2024",
		"doi":     "10.1038/s41586-024-07107-7",
		"source":  "arxiv",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("POST bibliography (year string) = %d: %s", w.Code, w.Body.String())
	}
	var postResp struct {
		OK    bool           `json:"ok"`
		Count int            `json:"count"`
		Entry map[string]any `json:"entry"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &postResp)
	if !postResp.OK || postResp.Count != 1 || int(postResp.Entry["publication_year"].(float64)) != 2024 {
		t.Fatalf("unexpected postResp: %+v", postResp)
	}

	// POST with integer publication_year and DOI-only ID fallback.
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/bibliography", "", map[string]any{
		"title":            "Hardware-efficient variational eigensolver",
		"publication_year": 2025,
		"doi":              "10.1103/PhysRevX.15.011001",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("POST bibliography (doi fallback) = %d: %s", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(w.Body.Bytes(), &postResp)
	if postResp.Count != 2 || postResp.Entry["year"] != "2025" || postResp.Entry["id"] != "10.1103/PhysRevX.15.011001" {
		t.Fatalf("unexpected doi fallback response: %+v", postResp)
	}

	// Validation & method refusals.
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/bibliography", "", map[string]any{"title": "no id"}); w.Code != http.StatusBadRequest {
		t.Fatalf("missing id/doi expected 400, got %d", w.Code)
	}
	if w := doJSON(t, srv, http.MethodPut, "/api/sessions/"+sid+"/bibliography", "", map[string]any{}); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT expected 405, got %d", w.Code)
	}
	if w := doJSON(t, srv, http.MethodDelete, "/api/sessions/"+sid+"/bibliography", "", nil); w.Code != http.StatusBadRequest {
		t.Fatalf("DELETE without id expected 400, got %d", w.Code)
	}
	if w := doJSON(t, srv, http.MethodGet, "/api/sessions/nonexistent-session-id/bibliography", "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("unknown session expected 404, got %d", w.Code)
	}

	// DELETE via path segment and via ?entry_id=.
	w = doJSON(t, srv, http.MethodDelete, "/api/sessions/"+sid+"/bibliography/arxiv:2401.00001", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE path = %d: %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodDelete, "/api/sessions/"+sid+"/bibliography?entry_id=10.1103/PhysRevX.15.011001", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE query = %d: %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/bibliography", "", nil)
	_ = json.Unmarshal(w.Body.Bytes(), &listResp)
	if listResp.Count != 0 {
		t.Fatalf("expected 0 entries after deletes, got %d", listResp.Count)
	}
}

func TestStatsAndDiscoveryLoopRoutes(t *testing.T) {
	bridge := &fakeManuscriptBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")

	// 1. Preregistration GET/POST + Protocol diff + Confirmatory check.
	w := doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/preregistrations", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET preregistrations = %d: %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/preregistrations", "", map[string]any{
		"primary_endpoint": "energy_error_mha",
		"null_hypothesis":  "error >= 1.6 mHa",
		"sample_size_rule": "shots >= 8192",
		"stop_rule":        "single confirmatory shot budget",
		"protocol_spec": map[string]any{
			"primary_endpoint": "energy_error_mha",
			"noise_model":      "depolarizing",
			"shots":            8192,
		},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("POST preregistration = %d: %s", w.Code, w.Body.String())
	}
	var preregResp struct {
		Preregistration struct {
			ID string `json:"id"`
		} `json:"preregistration"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &preregResp)
	preregID := preregResp.Preregistration.ID
	if preregID == "" {
		t.Fatalf("missing preregistration id: %s", w.Body.String())
	}

	// Protocol diff (clean and drifted) + 404 unknown.
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/stats/protocol-diff", "", map[string]any{
		"preregistration_id": preregID,
		"executed_spec": map[string]any{
			"primary_endpoint": "energy_error_mha",
			"noise_model":      "amplitude_damping",
			"shots":            8192,
		},
	})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "exploratory") {
		t.Fatalf("protocol-diff = %d: %s", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/stats/protocol-diff", "", map[string]any{
		"preregistration_id": "missing-id",
		"executed_spec":      map[string]any{},
	}); w.Code != http.StatusNotFound {
		t.Fatalf("unknown prereg diff expected 404, got %d", w.Code)
	}

	// Alpha-wealth GET & POST.
	if w := doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/stats/alpha-wealth", "", nil); w.Code != http.StatusOK {
		t.Fatalf("GET alpha-wealth = %d: %s", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/stats/alpha-wealth", "", map[string]any{
		"test_id": "t1", "e_value": 120.0, "alpha_spend": 0.01,
	}); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"rejected":true`) {
		t.Fatalf("POST alpha-wealth = %d: %s", w.Code, w.Body.String())
	}

	// Confirmatory check & e-BH.
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/stats/confirmatory-check", "", map[string]any{
		"preregistration_id": preregID,
		"executed_at":        time.Now().UTC().Add(time.Minute).Format(time.RFC3339),
		"executed_spec": map[string]any{
			"primary_endpoint": "energy_error_mha",
			"noise_model":      "depolarizing",
			"shots":            8192,
		},
		"e_value":               150.0,
		"alpha_spend":           0.01,
		"calibration_residuals": []float64{0.01, 0.02, 0.015},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("confirmatory-check = %d: %s", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/stats/ebh", "", map[string]any{
		"e_values": []float64{50.0, 40.0, 0.5}, "alpha": 0.05,
	}); w.Code != http.StatusOK {
		t.Fatalf("ebh = %d: %s", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/stats/unknown-sub", "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("unknown stats subroute expected 404, got %d", w.Code)
	}
	if w := doJSON(t, srv, http.MethodDelete, "/api/sessions/"+sid+"/preregistrations", "", nil); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE preregistrations expected 405, got %d", w.Code)
	}

	// 2. Discovery loop: EIG, contradiction, review-tasks, taste-audit, frontier.
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/discovery-loop/eig", "", map[string]any{
		"hypotheses": []map[string]any{
			{"hypothesis_id": "h1", "statement": "Surface code wins", "posterior": 0.5},
			{"hypothesis_id": "h2", "statement": "BB code wins", "posterior": 0.5},
		},
		"non_stationary_decay": 0.05,
		"candidates": []map[string]any{
			{
				"experiment_id": "exp1",
				"description":   "Discriminator",
				"estimated_usd": 1.0,
				"likelihoods": map[string][]float64{
					"h1": {0.9, 0.1},
					"h2": {0.1, 0.9},
				},
			},
		},
		"sim_calibration_residual":  0.01,
		"sim_calibration_tolerance": 0.05,
	})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"selected"`) {
		t.Fatalf("POST eig = %d: %s", w.Code, w.Body.String())
	}

	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/discovery-loop/contradiction", "", map[string]any{})
	if w.Code != http.StatusOK {
		t.Fatalf("POST contradiction = %d: %s", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/discovery-loop/contradiction", "", map[string]any{
		"dispute_id": "missing-dispute",
	}); w.Code != http.StatusNotFound {
		t.Fatalf("unknown dispute expected 404, got %d", w.Code)
	}

	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/discovery-loop/review-tasks", "", map[string]any{
		"critiques": []map[string]any{
			{
				"critique_id":       "c1",
				"section":           "Results",
				"severity":          "major",
				"text":              "Claimed distance does not match",
				"cited_metric":      "distance",
				"reviewer_asserted": "d=2",
				"actual_ledger_val": "d=6",
			},
			{
				"critique_id": "c2",
				"section":     "Methods",
				"severity":    "minor",
				"text":        "Clarify noise model parameters",
			},
		},
	})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "rebut_premise_error") {
		t.Fatalf("POST review-tasks = %d: %s", w.Code, w.Body.String())
	}

	// Balanced 12-case Taste Audit (PC-9 P1-5 contract): exact 2x2x2 balance -> 0 position/label bias.
	type tc struct {
		chosen string
		pos    string
		expert bool
	}
	balanced := []tc{
		{"A", "first", true}, {"A", "first", false}, {"A", "second", true}, {"A", "second", false},
		{"B", "first", true}, {"B", "first", false}, {"B", "second", true}, {"B", "second", false},
		{"A", "first", true}, {"A", "second", false}, {"B", "first", false}, {"B", "second", true},
	}
	cases := make([]map[string]any, len(balanced))
	for i, c := range balanced {
		cases[i] = map[string]any{
			"id":               "case-" + string(rune('a'+i)),
			"chosen":           c.chosen,
			"a_position":       c.pos,
			"a_labeled_expert": c.expert,
			"human_choice":     c.chosen,
		}
	}
	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/discovery-loop/taste-audit", "", map[string]any{"cases": cases})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"reliable":true`) {
		t.Fatalf("POST taste-audit = %d: %s", w.Code, w.Body.String())
	}
	// Invalid chosen value is refused with 400.
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/discovery-loop/taste-audit", "", map[string]any{
		"cases": []map[string]any{{"id": "bad", "chosen": "invalid", "a_position": "first"}},
	}); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid taste-audit expected 400, got %d", w.Code)
	}

	if w := doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/discovery-loop/frontier", "", nil); w.Code != http.StatusOK {
		t.Fatalf("GET frontier = %d: %s", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/discovery-loop/frontier", "", nil); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST frontier expected 405, got %d", w.Code)
	}
	if w := doJSON(t, srv, http.MethodGet, "/api/sessions/"+sid+"/discovery-loop/unknown", "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("unknown discovery-loop subroute expected 404, got %d", w.Code)
	}
}

func TestZeroSpendCapAndManuscriptAcknowledgeUnverified(t *testing.T) {
	// PC-9 P2-1: explicit spend_limit_usd = 0 must persist as 0, never default to 100.
	srvZero, cleanupZero := setupManuscriptServer(t, nil)
	defer cleanupZero()
	w := doJSON(t, srvZero, http.MethodPost, "/api/sessions", "", map[string]any{
		"title":           "Zero Spend Cap Session",
		"spend_limit_usd": 0,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("POST /api/sessions (0 cap) = %d: %s", w.Code, w.Body.String())
	}
	var sessResp struct {
		ID            string  `json:"id"`
		SpendLimitUSD float64 `json:"spend_limit_usd"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &sessResp)
	if sessResp.ID == "" || sessResp.SpendLimitUSD != 0 {
		t.Fatalf("expected spend_limit_usd=0, got %+v (%s)", sessResp, w.Body.String())
	}

	// Create manuscript draft and update document_type + venue + figures (PC-8).
	bridge := &fakeManuscriptBridge{}
	srv, cleanup := setupManuscriptServer(t, bridge)
	defer cleanup()
	sid := createSession(t, srv, "default")
	seedCampaign(t, srv, sid)

	w = doJSON(t, srv, http.MethodPost, "/api/sessions/"+sid+"/manuscripts", "", map[string]any{
		"title":          "Zero-Spend Paper",
		"authors":        []string{"Operator"},
		"layout_profile": "twocolumn",
		"document_type":  "whitepaper",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("POST manuscript = %d: %s", w.Code, w.Body.String())
	}
	var msResp struct {
		Manuscript struct {
			ID string `json:"id"`
		} `json:"manuscript"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &msResp)
	mid := msResp.Manuscript.ID
	if mid == "" {
		t.Fatalf("missing manuscript id: %s", w.Body.String())
	}

	w = doJSON(t, srv, http.MethodPut, "/api/sessions/"+sid+"/manuscripts/"+mid, "", map[string]any{
		"title":          "Zero-Spend Paper Updated",
		"layout_profile": "single",
		"document_type":  "technical_report",
		"figures": []map[string]any{
			{"name": "fig1.png", "caption": "Convergence trace", "content_b64": "iVBORw0KGgo="},
		},
	})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "technical_report") {
		t.Fatalf("PUT manuscript = %d: %s", w.Code, w.Body.String())
	}

	// Tenant agentic default error paths (401 / 400 / 404 / 405).
	if w := doJSON(t, srv, http.MethodGet, "/api/tenants/agentic-default", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated expected 401, got %d", w.Code)
	}
	if w := doJSON(t, srv, http.MethodGet, "/api/tenants/agentic-default", "op-token", nil); w.Code != http.StatusBadRequest {
		t.Fatalf("missing tenant_id expected 400, got %d", w.Code)
	}
	if w := doJSON(t, srv, http.MethodPut, "/api/tenants/agentic-default", "op-token", map[string]any{
		"tenant_id": "nonexistent-tenant-xyz", "enabled": true,
	}); w.Code != http.StatusNotFound {
		t.Fatalf("unknown tenant expected 404, got %d", w.Code)
	}
	if w := doJSON(t, srv, http.MethodDelete, "/api/tenants/agentic-default", "op-token", nil); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE tenant agentic default expected 405, got %d", w.Code)
	}
}

func TestBlackboardHTTPAndRestartDrill(t *testing.T) {
	srv, cleanup := setupManuscriptServer(t, nil)
	defer cleanup()
	sid := createSession(t, srv, "default")

	// Post & list blackboard envelopes.
	w := doJSON(t, srv, http.MethodPost, "/api/lab/board", "op-token", map[string]any{
		"session_id": sid,
		"type":       "proposal",
		"author":     "scientist-1",
		"body":       map[string]any{"summary": "Try BB(6,6)"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("POST /api/lab/board = %d: %s", w.Code, w.Body.String())
	}
	var propResp struct {
		Message struct {
			MessageID string `json:"message_id"`
		} `json:"message"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &propResp)

	// Ungrounded verdict fails closed (400).
	if w := doJSON(t, srv, http.MethodPost, "/api/lab/board", "op-token", map[string]any{
		"session_id": sid,
		"type":       "verdict",
		"author":     "coordinator",
		"target_id":  propResp.Message.MessageID,
	}); w.Code != http.StatusBadRequest {
		t.Fatalf("ungrounded verdict expected 400, got %d: %s", w.Code, w.Body.String())
	}

	// Grounded verdict succeeds (201).
	if w := doJSON(t, srv, http.MethodPost, "/api/lab/board", "op-token", map[string]any{
		"session_id":            sid,
		"type":                  "verdict",
		"author":                "coordinator",
		"target_id":             propResp.Message.MessageID,
		"evidence_artifact_ids": []string{"qec_run_1"},
		"reason":                "verified",
	}); w.Code != http.StatusCreated {
		t.Fatalf("grounded verdict = %d: %s", w.Code, w.Body.String())
	}

	if w := doJSON(t, srv, http.MethodGet, "/api/lab/board?session_id="+sid+"&limit=20", "op-token", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), propResp.Message.MessageID) {
		t.Fatalf("GET /api/lab/board = %d: %s", w.Code, w.Body.String())
	}

	// Lab tasks enqueue -> lease -> heartbeat -> complete -> list.
	w = doJSON(t, srv, http.MethodPost, "/api/lab/tasks", "op-token", map[string]any{
		"session_id": sid,
		"task_type":  "qec_verify",
		"priority":   5,
		"payload":    map[string]any{"code": "steane"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("POST /api/lab/tasks = %d: %s", w.Code, w.Body.String())
	}
	var taskResp struct {
		Task struct {
			TaskID string `json:"task_id"`
		} `json:"task"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &taskResp)
	tid := taskResp.Task.TaskID

	if w := doJSON(t, srv, http.MethodGet, "/api/lab/tasks?session_id="+sid, "op-token", nil); w.Code != http.StatusOK {
		t.Fatalf("GET /api/lab/tasks = %d: %s", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, http.MethodPost, "/api/lab/tasks/lease", "op-token", map[string]any{
		"action": "lease", "session_id": sid, "owner": "worker-alpha", "task_types": []string{"qec_verify"}, "lease_seconds": 60,
	}); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), tid) {
		t.Fatalf("lease = %d: %s", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, http.MethodPost, "/api/lab/tasks/lease", "op-token", map[string]any{
		"action": "heartbeat", "task_id": tid, "owner": "wrong-owner", "lease_seconds": 60,
	}); w.Code != http.StatusConflict {
		t.Fatalf("wrong-owner heartbeat expected 409, got %d: %s", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, http.MethodPost, "/api/lab/tasks/lease", "op-token", map[string]any{
		"action": "heartbeat", "task_id": tid, "owner": "worker-alpha", "lease_seconds": 60,
	}); w.Code != http.StatusOK {
		t.Fatalf("heartbeat = %d: %s", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, http.MethodPost, "/api/lab/tasks/lease", "op-token", map[string]any{
		"action": "complete", "task_id": tid, "owner": "worker-alpha", "status": "completed", "result": map[string]any{"ok": true},
	}); w.Code != http.StatusOK {
		t.Fatalf("complete = %d: %s", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, http.MethodPost, "/api/lab/tasks/lease", "op-token", map[string]any{
		"action": "bogus", "owner": "worker-alpha",
	}); w.Code != http.StatusBadRequest {
		t.Fatalf("bogus lease action expected 400, got %d", w.Code)
	}

	// Context restart drill & memory lessons reconcile.
	if w := doJSON(t, srv, http.MethodPost, "/api/sessions/context/restart-drill", "op-token", map[string]any{
		"session_id":  sid,
		"checkpoints": 3,
	}); w.Code != http.StatusOK {
		t.Fatalf("restart-drill = %d: %s", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, http.MethodPost, "/api/memory/lessons/reconcile", "op-token", map[string]any{
		"session_id": sid,
	}); w.Code != http.StatusOK {
		t.Fatalf("reconcile = %d: %s", w.Code, w.Body.String())
	}
}
