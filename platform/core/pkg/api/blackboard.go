package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/agents"
	"github.com/mainza-ai/kubona/core/pkg/autonomy"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/llm"
	"github.com/mainza-ai/kubona/core/pkg/tracing"
	pb "github.com/mainza-ai/kubona/core/proto"
)

// M4 Blackboard & Leased Task Queue HTTP handlers:
//
//	GET/POST /api/lab/board       — read/post typed schema-validated blackboard envelopes
//	GET/POST /api/lab/tasks       — list/enqueue durable leased lab tasks
//	POST     /api/lab/tasks/lease — lease, heartbeat, or complete a lab task
func (s *Server) handleLabBoard(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		sid, ok := s.authorizeLabReadScope(w, r, q.Get("session_id"))
		if !ok {
			return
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
		if _, ok := s.authorizeLabWrite(w, r, env.SessionID); !ok {
			return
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
		sid, ok := s.authorizeLabReadScope(w, r, q.Get("session_id"))
		if !ok {
			return
		}
		limit, _ := strconv.Atoi(q.Get("limit"))
		tasks, err := s.ledger.ListLabTasksForSession(sid, q.Get("campaign_id"), q.Get("status"), limit)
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
		if _, ok := s.authorizeLabWrite(w, r, task.SessionID); !ok {
			return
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
		Action    string         `json:"action"` // lease | heartbeat | complete
		SessionID string         `json:"session_id,omitempty"`
		Owner     string         `json:"owner"`
		TaskID    string         `json:"task_id,omitempty"`
		TaskTypes []string       `json:"task_types,omitempty"`
		LeaseSec  int            `json:"lease_seconds,omitempty"`
		Status    string         `json:"status,omitempty"`
		Result    map[string]any `json:"result,omitempty"`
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
		sid, ok := s.authorizeLabReadScope(w, r, req.SessionID)
		if !ok {
			return
		}
		task, err := s.ledger.LeaseLabTaskForSession(sid, req.TaskTypes, req.Owner, dur)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task": task})
	case "heartbeat":
		if _, ok := s.ensureMultiLabCallerAuth(w, r); !ok {
			return
		}
		existing, err := s.ledger.GetLabTask(req.TaskID)
		if err != nil {
			if errors.Is(err, ledger.ErrTaskNotFound) {
				WriteAPIError(w, "not_found", err.Error(), nil)
				return
			}
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		if !s.authorizeLabResourceOwner(w, r, existing.SessionID) {
			return
		}
		if err := s.ledger.HeartbeatLabTask(req.TaskID, req.Owner, dur); err != nil {
			if errors.Is(err, ledger.ErrLeaseNotOwned) {
				WriteAPIError(w, "revision_conflict", err.Error(), nil)
				return
			}
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "task_id": req.TaskID})
	case "complete":
		if _, ok := s.ensureMultiLabCallerAuth(w, r); !ok {
			return
		}
		existing, err := s.ledger.GetLabTask(req.TaskID)
		if err != nil {
			if errors.Is(err, ledger.ErrTaskNotFound) {
				WriteAPIError(w, "not_found", err.Error(), nil)
				return
			}
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		if !s.authorizeLabResourceOwner(w, r, existing.SessionID) {
			return
		}
		if err := s.ledger.CompleteLabTask(req.TaskID, req.Owner, req.Status, req.Result); err != nil {
			if errors.Is(err, ledger.ErrLeaseNotOwned) {
				WriteAPIError(w, "revision_conflict", err.Error(), nil)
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
	if s.refuseIfDiskBlocked(w) {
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
			Shots             int     `json:"shots,omitempty"`
			Basis             string  `json:"basis"`
			Rung0To3Passed    bool    `json:"rung0_to_3_passed"`
			N                 int     `json:"n"`
			K                 int     `json:"k"`
			DProved           int     `json:"d_proved"`
			// Optional binary parity-check matrices (rows of 0/1, length n).
			// When present the server checks CSS orthogonality and rank→k.
			Hx            [][]int `json:"hx,omitempty"`
			Hz            [][]int `json:"hz,omitempty"`
			BaselineRunID string  `json:"baseline_run_id,omitempty"`
		} `json:"proposals"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid lab cycle JSON: %v", err), nil)
		return
	}
	if _, ok := s.authorizeLabWrite(w, r, req.SessionID); !ok {
		return
	}
	// M-P0-3: enforce dispatch autonomy, agentic mode, and strict autonomy policy
	// before executing any proposals through /api/lab/cycle.
	if err := s.requireDispatchAutonomy(req.SessionID); err != nil {
		WriteAPIError(w, "forbidden", err.Error(), nil)
		return
	}
	if !s.requireAgentic(w, req.SessionID) {
		return
	}
	policy, _, polErr := s.loadAutonomyPolicyStrict(req.SessionID)
	if polErr != nil {
		WriteAPIError(w, "forbidden", "autonomy policy is unreadable (fail-closed): "+polErr.Error(), map[string]any{"policy_corrupt": true})
		return
	}
	if len(req.Proposals) > 0 {
		dec := autonomy.DecideExecute(policy, "proposed", autonomy.RiskInput{
			Method:          "qec_memory_sim",
			BudgetUSD:       0,
			Statement:       "lab blackboard cycle",
			MaxActBudgetUSD: policy.MaxActBudgetUSD,
		})
		if !dec.Allowed {
			code := dec.Code
			if code == "" {
				code = "risk_approval_required"
			}
			WriteAPIError(w, code, dec.Reason, map[string]any{
				"risk": dec.Risk, "execute_mode": policy.ModeFor(autonomy.StageExecute),
			})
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
	proposalShots := map[string]int{}
	proposalBaseline := map[string]string{}
	props := make([]agents.CandidateProposal, 0, len(req.Proposals))
	for i, p := range req.Proposals {
		pid := strings.TrimSpace(p.ProposalID)
		if pid == "" {
			pid = fmt.Sprintf("prop_%d", i+1)
		}
		if p.Shots > 0 {
			proposalShots[pid] = p.Shots
		}
		if strings.TrimSpace(p.BaselineRunID) != "" {
			proposalBaseline[pid] = strings.TrimSpace(p.BaselineRunID)
		}
		proposer := strings.TrimSpace(p.Proposer)
		if proposer == "" {
			proposer = roster.Proposers[i%len(roster.Proposers)]
		}
		// A-06: the rung 0-3 gate is server-computed, never the client boolean.
		// A caller claiming it passed is refused when the server cannot verify.
		runN, runK, runD, haveRun := s.settledQecRunForCode(req.SessionID, p.CodeCanonicalHash)
		rungVerdict := evaluateQecRungs(p.N, p.K, p.DProved, p.Hx, p.Hz, runN, runK, runD, haveRun)
		if p.Rung0To3Passed && !rungVerdict.Passed {
			WriteAPIError(w, "bad_request", fmt.Sprintf("proposal %q claims rung0_to_3_passed but server verification failed (source=%s)", pid, rungVerdict.Source), map[string]any{"rung_verdict": rungVerdict})
			return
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
			Rung0To3Passed:    rungVerdict.Passed,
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
			// Real deterministic invariant checks per reviewer role (no production SimulateDisagree bypass).
			p := in.Proposal
			if role == "theory_reviewer" {
				if strings.TrimSpace(p.CodeCanonicalHash) == "" || p.N <= 0 || p.K <= 0 || p.K >= p.N || p.DProved < 2 || p.DProved > p.N {
					return agents.BlindReviewDecision{
						Approve:  false,
						Reason:   fmt.Sprintf("theory review rejected: invalid code parameters [[%d,%d,%d]] or missing canonical hash", p.N, p.K, p.DProved),
						Evidence: []string{"theory_algebraic_check:" + p.ProposalID},
					}
				}
				return agents.BlindReviewDecision{
					Approve:  true,
					Reason:   fmt.Sprintf("blinded theory review verified [[%d,%d,%d]] (hash %s)", p.N, p.K, p.DProved, p.CodeCanonicalHash[:min(12, len(p.CodeCanonicalHash))]),
					Evidence: []string{"code_hash:" + p.CodeCanonicalHash},
				}
			}
			if p.PPhysical <= 0 || p.PPhysical >= 0.5 || p.Rounds < 1 {
				return agents.BlindReviewDecision{
					Approve:  false,
					Reason:   fmt.Sprintf("simulation review rejected: invalid physical error rate p=%g or rounds=%d", p.PPhysical, p.Rounds),
					Evidence: []string{"sim_noise_check:" + p.ProposalID},
				}
			}
			return agents.BlindReviewDecision{
				Approve:  true,
				Reason:   fmt.Sprintf("blinded simulation review verified noise=%s p=%g rounds=%d decoder=%s", p.NoiseModel, p.PPhysical, p.Rounds, p.Decoder),
				Evidence: []string{"sim_config:" + p.ProposalID},
			}
		},
		Executor: func(p agents.CandidateProposal) (ledger.QecRunRecord, error) {
			seq++
			// F-01: NEVER fabricate LER/shots/CI. Execute a real Stim memory
			// simulation via the Python gRPC bridge; if the bridge is offline,
			// bind only to a genuinely settled valid qec_runs row for the same
			// code hash, otherwise fail closed.
			bc := s.bridgeClient()
			if bc != nil {
				fam := strings.TrimSpace(p.CodeFamily)
				if fam == "" {
					fam = "weight5_bb"
				}
				dec := strings.TrimSpace(p.Decoder)
				if dec == "" {
					dec = "bplsd"
				}
				nm := strings.TrimSpace(p.NoiseModel)
				if nm == "" {
					nm = "si1000"
				}
				pp := p.PPhysical
				if pp <= 0 {
					pp = 0.003
				}
				rds := p.Rounds
				if rds <= 0 {
					rds = 2
				}
				reqShots := proposalShots[p.ProposalID]
				if reqShots < 256 {
					reqShots = 2048
				}
				if reqShots > 100000 {
					reqShots = 100000
				}
				specBytes, _ := json.Marshal(map[string]any{
					"kind":                "qec_memory_sim",
					"family":              fam,
					"rounds":              rds,
					"shots":               reqShots,
					"p_physical":          pp,
					"physical_error_rate": pp,
					"decoder":             dec,
					"noise_model":         nm,
					"seed":                7 + seq,
				})
				callCtx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
				resp, berr := bc.RunExperiment(callCtx, &pb.ExperimentRequest{
					SpecJson:  string(specBytes),
					SessionId: req.SessionID,
				})
				cancel()
				if berr == nil && resp != nil && resp.Ok && resp.ResultJson != "" {
					var res map[string]any
					if json.Unmarshal([]byte(resp.ResultJson), &res) == nil {
						// P0.10 / T9: NEVER coerce missing LER/CI to 0.0 or hard-code "supports".
						ler, hasLER := res["ler"].(float64)
						ciLo, hasLo := res["ci_low"].(float64)
						ciHi, hasHi := res["ci_high"].(float64)
						ciLvl, hasLvl := res["ci_level"].(float64)
						if !hasLvl || math.IsNaN(ciLvl) || ciLvl <= 0 || ciLvl >= 1 {
							ciLvl = 0.95
						}
						shotsF, _ := res["shots"].(float64)
						shots := int64(shotsF)
						if shots <= 0 {
							shots = int64(reqShots)
						}
						validMeas := hasLER && hasLo && hasHi &&
							!math.IsNaN(ler) && !math.IsInf(ler, 0) && ler >= 0 && ler <= 1 &&
							!math.IsNaN(ciLo) && !math.IsNaN(ciHi) && ciLo <= ciHi
						measStatus := "valid"
						sciOutcome := "inconclusive"
						if !validMeas {
							measStatus = "invalid"
							sciOutcome = "not-assessed"
							ler, ciLo, ciHi = 0, 0, 0
						} else if baseID := proposalBaseline[p.ProposalID]; baseID != "" && s.ledger != nil {
							if base, bErr := s.ledger.GetQecRun(baseID); bErr == nil && base != nil && base.MeasurementStatus == "valid" && base.ProvenanceTier == "server_measured" {
								if ciHi < base.CILow {
									sciOutcome = "supports"
								} else if ciLo > base.CIHigh {
									sciOutcome = "contradicts"
								}
							}
						}
						errsF, hasErrs := res["logical_errors"].(float64)
						errs := int64(errsF)
						if !hasErrs && validMeas {
							errs = int64(math.Round(ler * float64(shots)))
						}
						rt, _ := res["runtime_s"].(float64)
						return ledger.QecRunRecord{
							RunID:             fmt.Sprintf("qec_cycle_%d_%d", time.Now().UTC().UnixMilli(), seq),
							SessionID:         req.SessionID,
							CampaignID:        req.CampaignID,
							CodeCanonicalHash: p.CodeCanonicalHash,
							CodeFamily:        fam,
							N:                 p.N,
							K:                 p.K,
							DProved:           p.DProved,
							ScheduleID:        p.ScheduleID,
							NoiseModel:        nm,
							Decoder:           dec,
							PPhysical:         pp,
							Rounds:            rds,
							Basis:             p.Basis,
							Seeds:             []int{7 + seq},
							Shots:             shots,
							Errors:            errs,
							LogicalErrorRate:  ler,
							CILow:             ciLo,
							CIHigh:            ciHi,
							CILevel:           ciLvl,
							RuntimeS:          rt,
							ExecutionStatus:   "completed",
							MeasurementStatus: measStatus,
							ScientificOutcome: sciOutcome,
							ProvenanceTier:    "server_measured",
							BaselineRunID:     proposalBaseline[p.ProposalID],
							Notes:             "live Stim execution via M4 Blackboard coordinator",
						}, nil
					}
				}
			}
			return ledger.QecRunRecord{}, fmt.Errorf("bridge unavailable for %s — refusing to fabricate or clone historical LER", p.CodeCanonicalHash)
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
	if rec.ProvenanceTier != "server_measured" {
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
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid lessons reconcile JSON: %v", err), nil)
		return
	}
	tenant := "default"
	if strings.TrimSpace(req.SessionID) != "" {
		if _, ok := s.authorizeLabWrite(w, r, req.SessionID); !ok {
			return
		}
		if t, err := s.resolveMemoryTenant(req.SessionID); err == nil && t != "" {
			tenant = t
		}
	} else {
		callerTenant, ok := s.ensureMultiLabCallerAuth(w, r)
		if !ok {
			return
		}
		if !s.singleTenantStore() && callerTenant != "" {
			WriteAPIError(w, "bad_request", "session_id is required to reconcile lab lessons", nil)
			return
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
