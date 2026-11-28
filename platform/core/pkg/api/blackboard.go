package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/tracing"
)

// M4 Blackboard & Leased Task Queue HTTP handlers:
//   GET/POST /api/lab/board       — read/post typed schema-validated blackboard envelopes
//   GET/POST /api/lab/tasks       — list/enqueue durable leased lab tasks
//   POST     /api/lab/tasks/lease — lease, heartbeat, or complete a lab task
func (s *Server) handleLabBoard(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		sid := strings.TrimSpace(q.Get("session_id"))
		if sid != "" {
			if _, ok := s.authorizeKnownSession(w, r, sid); !ok {
				return
			}
		}
		limit, _ := strconv.Atoi(q.Get("limit"))
		msgs, err := s.ledger.ListBlackboardMessages(sid, q.Get("campaign_id"), q.Get("type"), limit)
		if err != nil {
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(msgs), "messages": msgs})

	case http.MethodPost:
		var env ledger.BlackboardEnvelope
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&env); err != nil {
			WriteAPIError(w, "bad_request", fmt.Sprintf("invalid blackboard envelope: %v", err), nil)
			return
		}
		if env.SessionID != "" {
			if _, ok := s.authorizeKnownSession(w, r, env.SessionID); !ok {
				return
			}
		}
		if env.TraceID == "" {
			if span, ok := tracing.FromContext(r.Context()); ok {
				env.TraceID = span.TraceID
			}
		}
		saved, err := s.ledger.PostBlackboardMessage(env)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "message": saved})

	default:
		WriteAPIError(w, "method_not_allowed", "GET or POST required for /api/lab/board", nil)
	}
}

func (s *Server) handleLabTasks(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		tasks, err := s.ledger.ListLabTasks(q.Get("campaign_id"), q.Get("status"), limit)
		if err != nil {
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(tasks), "tasks": tasks})

	case http.MethodPost:
		var task ledger.LabTask
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&task); err != nil {
			WriteAPIError(w, "bad_request", fmt.Sprintf("invalid lab_task JSON: %v", err), nil)
			return
		}
		if task.SessionID != "" {
			if _, ok := s.authorizeKnownSession(w, r, task.SessionID); !ok {
				return
			}
		}
		saved, err := s.ledger.EnqueueLabTask(task)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "task": saved})

	default:
		WriteAPIError(w, "method_not_allowed", "GET or POST required for /api/lab/tasks", nil)
	}
}

func (s *Server) handleLabTaskLease(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required for /api/lab/tasks/lease", nil)
		return
	}
	var req struct {
		Action     string         `json:"action"` // lease | heartbeat | complete
		Owner      string         `json:"owner"`
		TaskID     string         `json:"task_id,omitempty"`
		TaskTypes  []string       `json:"task_types,omitempty"`
		LeaseSec   int            `json:"lease_seconds,omitempty"`
		Status     string         `json:"status,omitempty"`
		Result     map[string]any `json:"result,omitempty"`
	}
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid lease request: %v", err), nil)
		return
	}
	dur := time.Duration(req.LeaseSec) * time.Second
	if dur <= 0 {
		dur = 5 * time.Minute
	}
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "", "lease":
		task, err := s.ledger.LeaseLabTask(req.TaskTypes, req.Owner, dur)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task": task})
	case "heartbeat":
		if err := s.ledger.HeartbeatLabTask(req.TaskID, req.Owner, dur); err != nil {
			if errors.Is(err, ledger.ErrLeaseNotOwned) {
				WriteAPIError(w, "conflict", err.Error(), nil)
				return
			}
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task_id": req.TaskID})
	case "complete":
		if err := s.ledger.CompleteLabTask(req.TaskID, req.Owner, req.Status, req.Result); err != nil {
			if errors.Is(err, ledger.ErrLeaseNotOwned) {
				WriteAPIError(w, "conflict", err.Error(), nil)
				return
			}
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task_id": req.TaskID, "status": req.Status})
	default:
		WriteAPIError(w, "bad_request", fmt.Sprintf("unknown lease action %q", req.Action), nil)
	}
}
