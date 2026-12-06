package api_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestLabBoardTasksLeaseAndCycleHandlers(t *testing.T) {
	srv, cleanup := setupManuscriptServer(t, nil)
	defer cleanup()
	sid := createSession(t, srv, "default")

	// Typed Blackboard envelope: accepted and listed.
	w := doJSON(t, srv, http.MethodPost, "/api/lab/board", "", map[string]any{
		"session_id": sid,
		"type":       "lesson_candidate",
		"author":     "tester",
		"body":       map[string]any{"note": "board ok"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("post board = %d: %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodGet, "/api/lab/board?session_id="+sid, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list board = %d: %s", w.Code, w.Body.String())
	}
	var board struct {
		Count    int `json:"count"`
		Messages []struct {
			Type string `json:"type"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &board); err != nil {
		t.Fatalf("decode board: %v", err)
	}
	if board.Count != 1 || len(board.Messages) != 1 || board.Messages[0].Type != "lesson_candidate" {
		t.Fatalf("board = %+v", board)
	}

	// An unknown envelope type is refused before it reaches the ledger.
	w = doJSON(t, srv, http.MethodPost, "/api/lab/board", "", map[string]any{
		"session_id": sid,
		"type":       "not-a-real-type",
		"author":     "tester",
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid board type = %d: %s", w.Code, w.Body.String())
	}

	// Durable leased task queue: enqueue, lease, heartbeat, complete, list.
	w = doJSON(t, srv, http.MethodPost, "/api/lab/tasks", "", map[string]any{
		"session_id":  sid,
		"campaign_id": "camp-1",
		"task_type":   "rank",
		"payload":     map[string]any{"x": 1},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("enqueue task = %d: %s", w.Code, w.Body.String())
	}
	var enqueued struct {
		Task struct {
			TaskID string `json:"task_id"`
		} `json:"task"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &enqueued); err != nil {
		t.Fatalf("decode task: %v", err)
	}
	if enqueued.Task.TaskID == "" {
		t.Fatalf("task id missing: %s", w.Body.String())
	}

	w = doJSON(t, srv, http.MethodGet, "/api/lab/tasks?campaign_id=camp-1", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list tasks = %d: %s", w.Code, w.Body.String())
	}
	var listed struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listed); err != nil || listed.Count != 1 {
		t.Fatalf("list tasks = %s (err %v)", w.Body.String(), err)
	}

	w = doJSON(t, srv, http.MethodPost, "/api/lab/tasks/lease", "", map[string]any{
		"action":        "lease",
		"owner":         "tester",
		"task_types":    []string{"rank"},
		"lease_seconds": 30,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("lease task = %d: %s", w.Code, w.Body.String())
	}
	var leased struct {
		Task struct {
			TaskID     string `json:"task_id"`
			LeaseOwner string `json:"lease_owner"`
			Status     string `json:"status"`
		} `json:"task"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &leased); err != nil {
		t.Fatalf("decode leased task: %v", err)
	}
	if leased.Task.TaskID == "" || leased.Task.LeaseOwner != "tester" || leased.Task.Status != "leased" {
		t.Fatalf("leased task = %+v", leased.Task)
	}

	w = doJSON(t, srv, http.MethodPost, "/api/lab/tasks/lease", "", map[string]any{
		"action":        "heartbeat",
		"owner":         "tester",
		"task_id":       leased.Task.TaskID,
		"lease_seconds": 30,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("heartbeat = %d: %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodPost, "/api/lab/tasks/lease", "", map[string]any{
		"action":  "complete",
		"owner":   "tester",
		"task_id": leased.Task.TaskID,
		"status":  "completed",
		"result":  map[string]any{"rank": 1},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("complete = %d: %s", w.Code, w.Body.String())
	}

	// M-P0-3: coordinator cycle with executable proposals respects session execute autonomy (default approve -> 409).
	w = doJSON(t, srv, http.MethodPost, "/api/lab/cycle", "", map[string]any{
		"session_id":  sid,
		"campaign_id": "camp-1",
		"proposals": []any{
			map[string]any{
				"proposal_id": "p-gated", "code_family": "steane", "n": 7, "k": 1, "d_proved": 3,
				"rung0_to_3_passed": true,
			},
		},
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("lab cycle with proposals without execute=act expected 409, got %d: %s", w.Code, w.Body.String())
	}
	w = doJSON(t, srv, http.MethodPut, "/api/sessions/"+sid+"/autonomy", "op-token", map[string]any{
		"stages": map[string]any{"execute": "act"},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("autonomy = %d: %s", w.Code, w.Body.String())
	}
	// One bounded coordinator cycle. No proposals means no bridge dispatch and
	// a deterministic zero-work report, which still exercises the handler.
	w = doJSON(t, srv, http.MethodPost, "/api/lab/cycle", "", map[string]any{
		"session_id":  sid,
		"campaign_id": "camp-1",
		"proposals":   []any{},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("lab cycle = %d: %s", w.Code, w.Body.String())
	}
	var cycle struct {
		OK     bool `json:"ok"`
		Report struct {
			ProposalsSeen int `json:"proposals_seen"`
		} `json:"report"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &cycle); err != nil || !cycle.OK || cycle.Report.ProposalsSeen != 0 {
		t.Fatalf("cycle = %s (err %v)", w.Body.String(), err)
	}
}
