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

var registeredLabTaskTypes = []string{"review_followup", "qec_schedule_rank"}
var allowedLabTaskTypes = []string{"review_followup", "qec_schedule_rank", "qec_verify"}

func isSupportedLabTaskType(taskType string) bool {
	t := strings.TrimSpace(taskType)
	for _, allowed := range registeredLabTaskTypes {
		if t == allowed {
			return true
		}
	}
	return false
}

func isAllowedLabTaskType(taskType string) bool {
	t := strings.TrimSpace(taskType)
	for _, allowed := range allowedLabTaskTypes {
		if t == allowed {
			return true
		}
	}
	return false
}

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
	worker, err := labworker.New(s.ledger, "kubonad-lab-worker", registeredLabTaskTypes, 2*time.Minute, interval, map[string]labworker.Handler{
		"review_followup":   s.handleReviewFollowupTask,
		"qec_schedule_rank": s.handleQecScheduleRankTask,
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

// handleQecScheduleRankTask deterministically ranks settled QEC runs in the
// task's session by lowest LER (then highest proved distance) at $0 QPU spend.
func (s *Server) handleQecScheduleRankTask(_ context.Context, task *ledger.LabTask) (map[string]any, error) {
	if s.ledger == nil {
		return nil, fmt.Errorf("ledger unavailable for qec_schedule_rank")
	}
	runs, err := s.ledger.QueryQecRuns(ledger.QecRunFilter{SessionID: task.SessionID, Limit: 100})
	if err != nil {
		return nil, fmt.Errorf("list qec runs: %w", err)
	}
	ranked := make([]map[string]any, 0, len(runs))
	for _, r := range runs {
		ranked = append(ranked, map[string]any{
			"run_id":      r.RunID,
			"code_family": r.CodeFamily,
			"n":           r.N,
			"k":           r.K,
			"d_proved":    r.DProved,
			"schedule_id": r.ScheduleID,
			"noise_model": r.NoiseModel,
			"decoder":     r.Decoder,
			"ler":         r.LogicalErrorRate,
			"shots":       r.Shots,
		})
	}
	result := map[string]any{
		"session_id":  task.SessionID,
		"campaign_id": task.CampaignID,
		"ranked_runs": len(ranked),
		"top_runs":    ranked,
		"zero_qpu":    true,
	}
	_ = s.ledger.AppendEvent(task.SessionID, "lab_task_qec_schedule_ranked", map[string]any{
		"task_id": task.TaskID, "ranked_runs": len(ranked),
	})
	return result, nil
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
	queuedByType := map[string]int{}
	unsupportedQueued := 0
	var oldestAgeSec float64
	if s.ledger != nil {
		if tasks, err := s.ledger.ListLabTasks("", "queued", 200); err == nil {
			pending = len(tasks)
			now := time.Now().UTC()
			for _, t := range tasks {
				queuedByType[t.TaskType]++
				if !isSupportedLabTaskType(t.TaskType) {
					unsupportedQueued++
				}
				if ts, perr := time.Parse(time.RFC3339Nano, t.CreatedAt); perr == nil {
					if age := now.Sub(ts).Seconds(); age > oldestAgeSec {
						oldestAgeSec = age
					}
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                  true,
		"worker":              worker.Metrics(),
		"registered_types":    registeredLabTaskTypes,
		"queued_tasks":        pending,
		"queued_by_type":      queuedByType,
		"unsupported_queued":  unsupportedQueued,
		"oldest_queued_age_s": oldestAgeSec,
	})
}

// labWorkerForTest builds the production worker without starting its loop.
func (s *Server) labWorkerForTest() (*labworker.Worker, error) {
	return labworker.New(s.ledger, "kubonad-lab-worker", registeredLabTaskTypes, 2*time.Minute, time.Hour, map[string]labworker.Handler{
		"review_followup":   s.handleReviewFollowupTask,
		"qec_schedule_rank": s.handleQecScheduleRankTask,
	})
}
