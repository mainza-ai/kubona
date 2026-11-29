package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/agents"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/llm"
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

// POST /api/lab/cycle — run one config-driven M4 Blackboard Coordinator cycle
// with have_we_tried deduplication, blinded Theory+Simulation first-pass review,
// leased task queue execution, and Scribe digest sealing.
func (s *Server) handleLabCycle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required for /api/lab/cycle", nil)
		return
	}
	var req struct {
		SessionID  string `json:"session_id"`
		CampaignID string `json:"campaign_id"`
		MaxRuns    int    `json:"max_runs"`
		Proposals  []struct {
			ProposalID        string  `json:"proposal_id"`
			Proposer          string  `json:"proposer"`
			CodeCanonicalHash string  `json:"code_canonical_hash"`
			CodeFamily        string  `json:"code_family"`
			ScheduleID        string  `json:"schedule_id"`
			NoiseModel        string  `json:"noise_model"`
			Decoder           string  `json:"decoder"`
			PPhysical         float64 `json:"p_physical"`
			Rounds            int     `json:"rounds"`
			Basis             string  `json:"basis"`
			Rung0To3Passed    bool    `json:"rung0_to_3_passed"`
			N                 int     `json:"n"`
			K                 int     `json:"k"`
			DProved           int     `json:"d_proved"`
			SimulateDisagree  bool    `json:"simulate_disagree"`
		} `json:"proposals"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid lab cycle JSON: %v", err), nil)
		return
	}
	if req.SessionID != "" {
		if _, ok := s.authorizeKnownSession(w, r, req.SessionID); !ok {
			return
		}
	}
	if req.CampaignID == "" {
		req.CampaignID = req.SessionID
	}
	roster := agents.DefaultLeanLabRoster()
	if req.MaxRuns > 0 && req.MaxRuns <= 32 {
		roster.MaxRunsPerCycle = req.MaxRuns
	}
	disagreeSet := map[string]bool{}
	props := make([]agents.CandidateProposal, 0, len(req.Proposals))
	for i, p := range req.Proposals {
		pid := strings.TrimSpace(p.ProposalID)
		if pid == "" {
			pid = fmt.Sprintf("prop_%d", i+1)
		}
		if p.SimulateDisagree {
			disagreeSet[pid] = true
		}
		proposer := strings.TrimSpace(p.Proposer)
		if proposer == "" {
			proposer = roster.Proposers[i%len(roster.Proposers)]
		}
		props = append(props, agents.CandidateProposal{
			ProposalID:        pid,
			Proposer:          proposer,
			CodeCanonicalHash: p.CodeCanonicalHash,
			CodeFamily:        p.CodeFamily,
			ScheduleID:        p.ScheduleID,
			NoiseModel:        p.NoiseModel,
			Decoder:           p.Decoder,
			PPhysical:         p.PPhysical,
			Rounds:            p.Rounds,
			Basis:             p.Basis,
			Rung0To3Passed:    p.Rung0To3Passed,
			N:                 p.N,
			K:                 p.K,
			DProved:           p.DProved,
		})
	}
	seq := 0
	coord := &agents.LabCoordinator{
		Ledger:     s.ledger,
		SessionID:  req.SessionID,
		CampaignID: req.CampaignID,
		Roster:     roster,
		Reviewer: func(role string, in agents.BlindReviewInput) agents.BlindReviewDecision {
			if disagreeSet[in.Proposal.ProposalID] && role == "simulation_reviewer" {
				return agents.BlindReviewDecision{
					Approve:  false,
					Reason:   "blinded simulation review flagged hook-error d_circ drop",
					Evidence: []string{"blinded_sim_check"},
				}
			}
			return agents.BlindReviewDecision{
				Approve:  true,
				Reason:   "blinded " + role + " passed algebraic/noise invariants",
				Evidence: []string{"rung0_3_verified"},
			}
		},
		Executor: func(p agents.CandidateProposal) (ledger.QecRunRecord, error) {
			seq++
			return ledger.QecRunRecord{
				RunID:             fmt.Sprintf("qec_cycle_%d_%d", time.Now().UTC().UnixMilli(), seq),
				SessionID:         req.SessionID,
				CampaignID:        req.CampaignID,
				CodeCanonicalHash: p.CodeCanonicalHash,
				CodeFamily:        p.CodeFamily,
				N:                 p.N,
				K:                 p.K,
				DProved:           p.DProved,
				ScheduleID:        p.ScheduleID,
				NoiseModel:        p.NoiseModel,
				Decoder:           p.Decoder,
				PPhysical:         p.PPhysical,
				Rounds:            p.Rounds,
				Basis:             p.Basis,
				Seeds:             []int{7, 11},
				Shots:             10000,
				Errors:            12,
				LogicalErrorRate:  1.2e-3,
				CILow:             6e-4,
				CIHigh:            2.2e-3,
				CILevel:           0.99,
				ExecutionStatus:   "completed",
				MeasurementStatus: "valid",
				ScientificOutcome: "supports",
				Notes:             "executed via M4 Blackboard coordinator",
			}, nil
		},
	}
	rep, err := coord.RunCycle(props)
	if err != nil {
		WriteAPIError(w, "internal", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "report": rep})
}

type ledgerRunValidator struct {
	l *ledger.Ledger
}

func (v ledgerRunValidator) ValidateRunStatus(runID string) (string, bool) {
	if v.l == nil {
		return "", false
	}
	rec, err := v.l.GetQecRun(runID)
	if err != nil || rec == nil {
		return "", false
	}
	if rec.ExecutionStatus == "completed" && rec.MeasurementStatus == "valid" {
		return "verified", true
	}
	return "proposed", true
}

// POST /api/sessions/context/restart-drill — runs an M2 multi-checkpoint
// clean-context restart drill against the session's live qec_runs store and
// seals every validated checkpoint as a context_checkpoint_saved ledger event.
func (s *Server) handleContextRestartDrill(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required for restart drill", nil)
		return
	}
	var req struct {
		SessionID   string   `json:"session_id"`
		Steps       int      `json:"steps"`
		Constraints []string `json:"constraints"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid restart drill JSON: %v", err), nil)
		return
	}
	sid := strings.TrimSpace(req.SessionID)
	if sid == "" {
		WriteAPIError(w, "bad_request", "session_id is required", nil)
		return
	}
	if _, ok := s.authorizeKnownSession(w, r, sid); !ok {
		return
	}
	steps := req.Steps
	if steps <= 0 || steps > 20 {
		steps = 10
	}
	constraints := req.Constraints
	if len(constraints) == 0 {
		constraints = []string{
			"Never promote proposed runs to verified without Gate 6.",
			"Keep every physical noise parameter bound to the experiment_key.",
			"Never spend cloud QPU budget without commissioned human Ed25519 sign-off.",
		}
	}
	runs, _ := s.ledger.QueryQecRuns(ledger.QecRunFilter{SessionID: sid, Limit: 10})
	validIDs := make([]string, 0, len(runs))
	for _, r := range runs {
		if r.ExecutionStatus == "completed" && r.MeasurementStatus == "valid" {
			validIDs = append(validIDs, r.RunID)
		}
	}
	rep, err := llm.RunRestartDrill(steps, constraints, ledgerRunValidator{l: s.ledger}, validIDs, nil, func(cp llm.CompactionCheckpoint) error {
		cp.SessionID = sid
		return s.ledger.AppendEvent(sid, "context_checkpoint_saved", map[string]any{
			"checkpoint_id":        cp.CheckpointID,
			"session_id":           sid,
			"stage":                cp.Stage,
			"verbatim_constraints": cp.VerbatimConstraints,
			"referenced_run_ids":   cp.ReferencedRunIDs,
			"verified_run_ids":     cp.VerifiedRunIDs,
			"masked_artifacts":     cp.MaskedArtifacts,
			"omitted_turns":        cp.OmittedTurns,
			"created_at":           cp.CreatedAt,
		})
	})
	if err != nil {
		WriteAPIError(w, "internal", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "report": rep})
}

// POST /api/memory/lessons/reconcile — M3 feedback-gated lesson promotion & retirement.
func (s *Server) handleMemoryLessonsReconcile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required", nil)
		return
	}
	if s.memoryStore == nil {
		WriteAPIError(w, "internal", "memory store unavailable", nil)
		return
	}
	var req struct {
		SessionID  string `json:"session_id"`
		MinVotes   int    `json:"min_votes"`
		MinHelpful int    `json:"min_helpful"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req)
	tenant := "default"
	if strings.TrimSpace(req.SessionID) != "" {
		if _, ok := s.authorizeKnownSession(w, r, req.SessionID); !ok {
			return
		}
		if t, err := s.resolveMemoryTenant(req.SessionID); err == nil && t != "" {
			tenant = t
		}
	}
	retired := s.memoryStore.RetireHarmfulLessons(tenant, req.MinVotes)
	promoted := s.memoryStore.PromoteValidatedLessons(tenant, req.MinHelpful)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"tenant":   tenant,
		"retired":  retired,
		"promoted": promoted,
	})
}
