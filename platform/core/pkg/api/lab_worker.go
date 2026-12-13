package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/labworker"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

// StartLabTaskWorker starts the background consumer for durable lab_tasks that
// are not owned by the synchronous blackboard coordinator. It is idempotent.
func (s *Server) StartLabTaskWorker(ctx context.Context) {
	if s == nil || s.ledger == nil {
		return
	}
	interval := 2 * time.Second
	if raw := strings.TrimSpace(os.Getenv("KUBONA_LAB_WORKER_INTERVAL_MS")); raw != "" {
		if ms, err := strconv.Atoi(raw); err == nil && ms > 0 {
			interval = time.Duration(ms) * time.Millisecond
		}
	}
	worker, err := labworker.New(s.ledger, "kubonad-lab-worker", []string{"review_followup"}, 2*time.Minute, interval, map[string]labworker.Handler{
		"review_followup": s.handleReviewFollowupTask,
	})
	if err != nil {
		return
	}
	s.labWorkerMu.Lock()
	if s.labWorker != nil {
		s.labWorkerMu.Unlock()
		return
	}
	s.labWorker = worker
	s.labWorkerMu.Unlock()
	worker.Start(ctx)
}

// handleReviewFollowupTask records the premise-checked remediation as a durable
// ledger event and returns the instruction the operator (or agent) must apply.
func (s *Server) handleReviewFollowupTask(_ context.Context, task *ledger.LabTask) (map[string]any, error) {
	raw, ok := task.Payload["critique"]
	if !ok {
		return nil, fmt.Errorf("review_followup payload has no critique")
	}
	critique, ok := raw.(map[string]any)
	if !ok {
		// JSON round-trip input can decode into map[string]interface{} only, but
		// callers that build the task in process may pass a typed value.
		encoded, err := json.Marshal(raw)
		if err != nil {
			return nil, fmt.Errorf("review_followup critique is not an object: %w", err)
		}
		if err := json.Unmarshal(encoded, &critique); err != nil {
			return nil, fmt.Errorf("review_followup critique is not an object: %w", err)
		}
	}
	action := strings.TrimSpace(asStringField(critique, "action_kind"))
	instruction := strings.TrimSpace(asStringField(critique, "instruction"))
	target := strings.TrimSpace(asStringField(critique, "target_section"))
	taskID := strings.TrimSpace(asStringField(critique, "task_id"))
	if action == "" || instruction == "" {
		return nil, fmt.Errorf("review_followup critique needs action_kind and instruction")
	}
	result := map[string]any{
		"task_id": taskID, "action_kind": action, "instruction": instruction,
		"target_section": target, "session_id": task.SessionID, "campaign_id": task.CampaignID,
	}
	if s.ledger != nil {
		_ = s.ledger.AppendEvent(task.SessionID, "lab_task_review_followup_ready", result)
	}
	return result, nil
}

// handleLabWorkerHealth reports the worker snapshot and queue depth.
func (s *Server) handleLabWorkerHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "GET required", nil)
		return
	}
	s.labWorkerMu.RLock()
	worker := s.labWorker
	s.labWorkerMu.RUnlock()
	if worker == nil {
		writeJSON(w, http.StatusOK, map[string]any{"running": false, "detail": "worker not started"})
		return
	}
	pending := 0
	if s.ledger != nil {
		if tasks, err := s.ledger.ListLabTasks("", "queued", 200); err == nil {
			pending = len(tasks)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "worker": worker.Metrics(), "queued_tasks": pending,
	})
}

// labWorkerForTest builds the production worker without starting its loop.
func (s *Server) labWorkerForTest() (*labworker.Worker, error) {
	return labworker.New(s.ledger, "kubonad-lab-worker", []string{"review_followup"}, 2*time.Minute, time.Hour, map[string]labworker.Handler{
		"review_followup": s.handleReviewFollowupTask,
	})
}
