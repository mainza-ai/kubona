package api

// C-01: durable, leased background mission runner. `/run` with a large step
// budget enqueues; one worker executes steps up to the budget, reloading the
// doc after every step so the next planner sees prior evidence. Status is
// re-read between steps, so pause/stop is honored. A boot scan re-enqueues
// running missions whose lease expired (crash/restart reconciliation).

import (
	"context"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/autonomy"
)

type missionRunRequest struct {
	SessionID    string
	MissionID    string
	TenantID     string
	Action       string
	Payload      map[string]any
	MaxSteps     int
	AutoComplete bool
}

var (
	missionRunnerOnce sync.Once
	missionRunQueue   = make(chan missionRunRequest, 64)
)

func missionStepBudget(requested int) int {
	limit := 50
	if raw := strings.TrimSpace(os.Getenv("KUBONA_MISSION_MAX_STEPS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	if requested <= 0 {
		requested = 3
	}
	if requested > limit {
		requested = limit
	}
	return requested
}

// StartMissionRunner starts the single worker and re-enqueues running missions.
func (s *Server) StartMissionRunner(ctx context.Context) {
	missionRunnerOnce.Do(func() {
		go s.missionRunnerLoop(ctx)
		s.resumeRunningMissions()
	})
}

func (s *Server) resumeRunningMissions() {
	rows, err := s.ledger.DB().Query(`SELECT session_id, mission_id, tenant_id FROM missions WHERE status = 'running'`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var sid, mid, tenant string
		if rows.Scan(&sid, &mid, &tenant) != nil {
			continue
		}
		select {
		case missionRunQueue <- missionRunRequest{SessionID: sid, MissionID: mid, TenantID: tenant, MaxSteps: 3}:
		default:
		}
	}
}

func (s *Server) enqueueMissionRun(req missionRunRequest) bool {
	select {
	case missionRunQueue <- req:
		return true
	default:
		return false
	}
}

func (s *Server) missionRunnerLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case req := <-missionRunQueue:
			s.executeMissionRun(ctx, req)
		}
	}
}

func (s *Server) executeMissionRun(ctx context.Context, req missionRunRequest) {
	owner := "mission-runner:" + req.MissionID
	if ok, err := s.ledger.AcquireMissionLease(req.SessionID, req.MissionID, owner, 2*time.Minute); err != nil || !ok {
		// Crash/restart reconciliation: the old lease may still be live. Retry
		// shortly so a resumed mission is not abandoned forever.
		time.AfterFunc(30*time.Second, func() { s.enqueueMissionRun(req) })
		return
	}
	defer func() { _ = s.ledger.ReleaseMissionLease(req.SessionID, req.MissionID, owner) }()
	policy, _, polErr := s.loadAutonomyPolicyStrict(req.SessionID)
	if polErr != nil {
		policy = autonomy.Policy{}
	}
	steps := 0
	for steps < req.MaxSteps {
		select {
		case <-ctx.Done():
			return
		default:
		}
		row, doc, err := s.loadMissionDoc(req.SessionID, req.MissionID)
		if err != nil || row == nil {
			return
		}
		switch row.Status {
		case "paused", "aborted", "completed", "failed":
			return
		}
		action := strings.TrimSpace(req.Action)
		if action == "" {
			action = row.Domain
		}
		payload := map[string]any{}
		for k, v := range mergeMissionDefaultSpec(doc, req.Payload) {
			payload[k] = v
		}
		if row.Domain == "advantage" {
			resolved, code, aerr := s.resolveAdvantagePayload(req.SessionID, payload)
			if aerr != nil {
				s.emitMissionEvent(req.MissionID, req.SessionID, "mission_step_blocked", map[string]any{
					"code": code, "error": aerr.Error(),
				})
				return
			}
			payload = resolved
		}
		stepRow, stepErr := s.executeSingleMissionStep(ctx, req.SessionID, req.MissionID, row, doc, action, payload)
		if stepErr != nil {
			s.emitMissionEvent(req.MissionID, req.SessionID, "mission_step_failed", map[string]any{"error": stepErr.Error()})
			return
		}
		steps++
		_, _ = s.ledger.RenewMissionLease(req.SessionID, req.MissionID, owner, 2*time.Minute)
		s.emitMissionEvent(req.MissionID, req.SessionID, "mission_run_step", map[string]any{
			"index": stepRow.StepIndex, "status": stepRow.Status, "summary": stepRow.Summary,
			"job_id": stepRow.JobID,
		})
		if stepRow.Status != "completed" {
			return
		}
		if row.Domain == "paper" {
			if stage, _ := doc["paper_stage"].(string); stage == "deposit" {
				break
			}
		}
		_ = policy
	}
	if !req.AutoComplete {
		return
	}
	row, doc, err := s.loadMissionDoc(req.SessionID, req.MissionID)
	if err != nil || row == nil || row.Status == "completed" {
		return
	}
	all, _ := s.ledger.ListMissionSteps(req.MissionID)
	rep, measured := s.buildServerMissionReport(row, req.SessionID, req.MissionID, all, "completed")
	if measured == 0 {
		return
	}
	row.Status = "completed"
	doc["status"] = "completed"
	doc["report"] = rep
	_ = s.saveMissionDoc(*row, doc)
	s.emitMissionEvent(req.MissionID, req.SessionID, "mission_completed", map[string]any{
		"signed": rep["signed"], "verification_status": rep["verification_status"], "measured_steps": measured,
	})
}
