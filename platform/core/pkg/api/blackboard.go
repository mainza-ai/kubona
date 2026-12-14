package api

import (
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
		// AUD-22: Idempotent dedupe against recent identical blackboard envelopes
		// so retries or double-clicks never create duplicate board posts.
		if existing, lerr := s.ledger.ListBlackboardMessages(env.SessionID, env.CampaignID, env.Type, 20); lerr == nil {
			envBody, _ := json.Marshal(env.Body)
			for _, ex := range existing {
				exBody, _ := json.Marshal(ex.Body)
				if ex.Author == env.Author && ex.TargetID == env.TargetID &&
					ex.Reason == env.Reason && ex.Type == env.Type && string(exBody) == string(envBody) {
					writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deduplicated": true, "message": ex})
					return
				}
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
		SessionID      string `json:"session_id"`
		CampaignID     string `json:"campaign_id"`
		MaxRuns        int    `json:"max_runs"`
		IdempotencyKey string `json:"idempotency_key,omitempty"`
		Proposals      []struct {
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
			Hx            [][]int        `json:"hx,omitempty"`
			Hz            [][]int        `json:"hz,omitempty"`
			BaselineRunID string         `json:"baseline_run_id,omitempty"`
			Domain        string         `json:"domain,omitempty"`
			Spec          map[string]any `json:"spec,omitempty"`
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
	proposalSpecHash := map[string]string{}
	props := make([]agents.CandidateProposal, 0, len(req.Proposals))
	for i, p := range req.Proposals {
		pid := strings.TrimSpace(p.ProposalID)
		if pid == "" {
			pid = fmt.Sprintf("prop_%d", i+1)
		}
		domain := strings.ToLower(strings.TrimSpace(p.Domain))
		if domain == "" {
			domain = "qec"
		}
		if !labDomainAllowlist[domain] {
			WriteAPIError(w, "bad_request", fmt.Sprintf("proposal %q: unsupported domain %q", pid, domain), map[string]any{
				"allowed": []string{"qec", "chemistry", "qaoa", "spin", "lean"},
			})
			return
		}
		if domain != "qec" {
			if _, err := labDomainJobType(domain, p.Spec); err != nil {
				WriteAPIError(w, "bad_request", fmt.Sprintf("proposal %q: %v", pid, err), nil)
				return
			}
			h, err := labCanonicalSpec(domain, p.Spec)
			if err != nil {
				WriteAPIError(w, "bad_request", fmt.Sprintf("proposal %q spec is not canonicalizable", pid), nil)
				return
			}
			proposalSpecHash[pid] = h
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
		// Non-QEC domains carry no QEC rung proof; their spec was validated above.
		rungPassed := true
		if domain == "qec" {
			runN, runK, runD, haveRun := s.settledQecRunForCode(req.SessionID, p.CodeCanonicalHash)
			rungVerdict := evaluateQecRungs(p.N, p.K, p.DProved, p.Hx, p.Hz, runN, runK, runD, haveRun)
			if p.Rung0To3Passed && !rungVerdict.Passed {
				WriteAPIError(w, "bad_request", fmt.Sprintf("proposal %q claims rung0_to_3_passed but server verification failed (source=%s)", pid, rungVerdict.Source), map[string]any{"rung_verdict": rungVerdict})
				return
			}
			rungPassed = rungVerdict.Passed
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
			Rung0To3Passed:    rungPassed,
			N:                 p.N,
			K:                 p.K,
			DProved:           p.DProved,
			Domain:            domain,
			Spec:              p.Spec,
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
			domain := strings.ToLower(strings.TrimSpace(p.Domain))
			if domain == "" {
				domain = "qec"
			}
			// A near-exact recorded QEC run is a duplicate; reviewers refuse it
			// instead of spending compute on a repeat.
			for _, ex := range in.ExistingRuns {
				if ex.CodeCanonicalHash != p.CodeCanonicalHash {
					continue
				}
				if ex.ScheduleID == p.ScheduleID && ex.NoiseModel == p.NoiseModel &&
					ex.Decoder == p.Decoder && math.Abs(ex.PPhysical-p.PPhysical) < 1e-12 && ex.Rounds == p.Rounds {
					return agents.BlindReviewDecision{
						Approve:  false,
						Reason:   fmt.Sprintf("duplicate of recorded run %s (same code, schedule, noise, decoder, p, rounds)", ex.RunID),
						Evidence: []string{"duplicate_run:" + ex.RunID},
					}
				}
			}
			if role == "theory_reviewer" {
				if domain != "qec" {
					if _, err := labDomainJobType(domain, p.Spec); err != nil {
						return agents.BlindReviewDecision{
							Approve:  false,
							Reason:   fmt.Sprintf("%s theory review rejected: %v", domain, err),
							Evidence: []string{"domain_spec_check:" + p.ProposalID},
						}
					}
					if s.labJobDuplicate(req.SessionID, domain, proposalSpecHash[p.ProposalID]) {
						return agents.BlindReviewDecision{
							Approve:  false,
							Reason:   fmt.Sprintf("%s theory review rejected: an equivalent settled job already exists", domain),
							Evidence: []string{"duplicate_job:" + p.ProposalID},
						}
					}
					return agents.BlindReviewDecision{
						Approve:  true,
						Reason:   fmt.Sprintf("blinded %s theory review accepted a validated %s spec", domain, domain),
						Evidence: []string{"domain_spec:" + p.ProposalID},
					}
				}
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
			// Simulation reviewer: allowlist + exact shot power.
			if domain == "qec" {
				if !labNoiseAllowlist[strings.TrimSpace(p.NoiseModel)] {
					return agents.BlindReviewDecision{
						Approve:  false,
						Reason:   fmt.Sprintf("simulation review rejected: noise model %q is not allowlisted", p.NoiseModel),
						Evidence: []string{"sim_allowlist:" + p.ProposalID},
					}
				}
				if !labDecoderAllowlist[strings.TrimSpace(p.Decoder)] {
					return agents.BlindReviewDecision{
						Approve:  false,
						Reason:   fmt.Sprintf("simulation review rejected: decoder %q is not allowlisted", p.Decoder),
						Evidence: []string{"sim_allowlist:" + p.ProposalID},
					}
				}
				if p.PPhysical <= 0 || p.PPhysical >= 0.5 || p.Rounds < 1 {
					return agents.BlindReviewDecision{
						Approve:  false,
						Reason:   fmt.Sprintf("simulation review rejected: invalid physical error rate p=%g or rounds=%d", p.PPhysical, p.Rounds),
						Evidence: []string{"sim_noise_check:" + p.ProposalID},
					}
				}
				shots := int64(proposalShots[p.ProposalID])
				if shots <= 0 {
					shots = 2048
				}
				ok, required, lo, hi := labShotPower(p.PPhysical, shots)
				if !ok {
					return agents.BlindReviewDecision{
						Approve:  false,
						Reason:   fmt.Sprintf("simulation review rejected: %d shots cannot separate p=%g; Clopper–Pearson needs >= %d shots", shots, p.PPhysical, required),
						Evidence: []string{"shot_power:" + p.ProposalID},
					}
				}
				return agents.BlindReviewDecision{
					Approve:  true,
					Reason:   fmt.Sprintf("blinded simulation review verified noise=%s p=%g rounds=%d decoder=%s (CP CI [%.4f, %.4f])", p.NoiseModel, p.PPhysical, p.Rounds, p.Decoder, lo, hi),
					Evidence: []string{"sim_config:" + p.ProposalID},
				}
			}
			if _, err := labDomainJobType(domain, p.Spec); err != nil {
				return agents.BlindReviewDecision{
					Approve:  false,
					Reason:   fmt.Sprintf("simulation review rejected: %v", err),
					Evidence: []string{"domain_spec_check:" + p.ProposalID},
				}
			}
			return agents.BlindReviewDecision{
				Approve:  true,
				Reason:   fmt.Sprintf("blinded %s simulation review accepted a validated %s spec", domain, domain),
				Evidence: []string{"domain_spec:" + p.ProposalID},
			}
		},
		Executor: func(p agents.CandidateProposal) (ledger.QecRunRecord, error) {
			seq++
			// C-11: QEC execution is a ledger job with an idempotency key; the
			// runner auto-mirrors a settled QEC job into qec_runs with JobID.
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
			shots := int64(proposalShots[p.ProposalID])
			if shots < 256 {
				shots = 2048
			}
			if shots > 100000 {
				shots = 100000
			}
			spec := map[string]any{
				"kind":                "qec_memory_sim",
				"family":              fam,
				"rounds":              rds,
				"shots":               float64(shots),
				"p_physical":          pp,
				"physical_error_rate": pp,
				"decoder":             dec,
				"noise_model":         nm,
				"seed":                7 + seq,
				"code_canonical_hash": p.CodeCanonicalHash,
				"schedule_id":         p.ScheduleID,
				"campaign_id":         req.CampaignID,
				"lab_domain":          "qec",
			}
			if p.Basis != "" {
				spec["basis"] = p.Basis
			}
			if specHash, herr := labCanonicalSpec("qec", spec); herr == nil {
				spec["lab_spec_hash"] = specHash
			}
			jobType, verr := validateExperimentRequest(spec, "qec_memory_sim", 1.0)
			if verr != nil {
				return ledger.QecRunRecord{}, verr
			}
			idem := strings.TrimSpace(req.IdempotencyKey)
			if idem != "" {
				idem = fmt.Sprintf("%s:%s", idem, p.ProposalID)
			} else {
				idem = fmt.Sprintf("labcycle:%s:%d", p.ProposalID, time.Now().UTC().UnixNano())
			}
			job, res, jerr := s.submitAndAwaitLabJob(r.Context(), req.SessionID, jobType, spec, idem)
			if jerr != nil {
				return ledger.QecRunRecord{}, fmt.Errorf("QEC job did not settle: %w", jerr)
			}
			if existing, gerr := s.ledger.GetQecRun("qec_" + job.ID); gerr == nil && existing != nil {
				return *existing, nil
			}
			return qecRunFromLabResult(req.SessionID, req.CampaignID, p, job.ID, spec, res, proposalBaseline[p.ProposalID], seq), nil
		},
		DomainExecutor: func(p agents.CandidateProposal) (agents.LabExecution, error) {
			domain := strings.ToLower(strings.TrimSpace(p.Domain))
			jobType, err := labDomainJobType(domain, p.Spec)
			if err != nil {
				return agents.LabExecution{}, err
			}
			params := map[string]any{}
			for k, v := range p.Spec {
				params[k] = v
			}
			if jobType == "mission_step" {
				params = map[string]any{
					"kind":         "mission_step",
					"mission_id":   "labcycle_" + req.CampaignID,
					"domain":       "math",
					"objective":    firstNonEmpty(asString(p.Spec["statement"]), asString(p.Spec["goal"]), "Lean mission step"),
					"step_index":   1,
					"tenant_id":    s.sessionTenant(req.SessionID),
					"payload":      p.Spec,
					"max_cost_usd": 1.0,
					"lab_domain":   domain,
				}
			} else {
				params["lab_domain"] = domain
			}
			specHash, herr := labCanonicalSpec(domain, p.Spec)
			if herr != nil {
				return agents.LabExecution{}, herr
			}
			params["lab_spec_hash"] = specHash
			if jobType != "mission_step" {
				if strings.TrimSpace(asString(params["kind"])) == "" {
					params["kind"] = map[string]string{"chemistry": "vqe", "qaoa": "qaoa", "spin": "spin_chain"}[domain]
				}
				if _, verr := validateExperimentRequest(params, asString(params["kind"]), 1.0); verr != nil {
					return agents.LabExecution{}, verr
				}
			}
			idem := strings.TrimSpace(req.IdempotencyKey)
			if idem != "" {
				idem = fmt.Sprintf("%s:%s", idem, p.ProposalID)
			} else {
				idem = "labcycle:" + specHash
			}
			job, res, jerr := s.submitAndAwaitLabJob(r.Context(), req.SessionID, jobType, params, idem)
			if jerr != nil {
				return agents.LabExecution{}, fmt.Errorf("%s job did not settle: %w", domain, jerr)
			}
			measured := false
			if ev, ok := res["evidence"].(map[string]any); ok {
				if m, ok := ev["measured"].(bool); ok {
					measured = m
				}
			}
			summary := asString(res["summary"])
			if summary == "" {
				summary = fmt.Sprintf("%s job %s completed", domain, job.ID)
			}
			if err := s.recordLabDomainResult(req.SessionID, domain, job.ID, res); err != nil {
				return agents.LabExecution{}, err
			}
			return agents.LabExecution{
				JobID: job.ID, Domain: domain, Measured: measured,
				Summary: summary, Evidence: res,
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
