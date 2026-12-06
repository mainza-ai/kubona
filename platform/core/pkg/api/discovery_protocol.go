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

	"github.com/mainza-ai/kubona/core/pkg/autonomy"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/llm"
	pb "github.com/mainza-ai/kubona/core/proto"
)

type discoveryStep struct {
	Kind         string         `json:"kind"`
	Spec         map[string]any `json:"spec"`
	BudgetUSD    float64        `json:"budget_usd"`
	RequestID    string         `json:"request_id"`
	AllowFailure bool           `json:"allow_failure"`
}

type discoveryRequest struct {
	SessionID    string          `json:"session_id"`
	PlanID       string          `json:"plan_id,omitempty"`
	Goal         string          `json:"goal"`
	Steps        []discoveryStep `json:"steps"`
	StepTimeout  int             `json:"step_timeout_s"`
	RequestID    string          `json:"request_id"`
	AllowFailure bool            `json:"allow_failure"`
}

type discoveryStepResult struct {
	JobID  string          `json:"job_id"`
	Kind   string          `json:"kind"`
	Status string          `json:"status"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

func targetMoleculeFromGoal(g string) (string, float64) {
	switch {
	case strings.Contains(g, "water") || strings.Contains(g, "h2o"):
		return "H2O", 0.96
	case strings.Contains(g, "beh2"):
		return "BeH2", 1.326
	case strings.Contains(g, "lih"):
		return "LiH", 1.595
	default:
		return "H2", 0.7414
	}
}

func planSingleDiscoveryClause(g, defaultMol string, defaultBond float64) (discoveryStep, string, error) {
	mol, bond := targetMoleculeFromGoal(g)
	if mol == "H2" && !strings.Contains(g, "h2") && defaultMol != "" {
		mol, bond = defaultMol, defaultBond
	}
	switch {
	case strings.Contains(g, "conjecture") || strings.Contains(g, "sequence"):
		return discoveryStep{}, "", fmt.Errorf("conjecture goals need explicit values; supply steps with the exact sequence terms")
	case strings.Contains(g, "thermodynamic") || strings.Contains(g, "dmrg"):
		model := "tfim"
		if strings.Contains(g, "heisenberg") {
			model = "heisenberg"
		} else if strings.Contains(g, "xxz") {
			model = "xxz"
		}
		return discoveryStep{Kind: "thermodynamic_limit", Spec: map[string]any{
			"kind": "thermodynamic_limit", "model": model, "coupling": 1.0,
			"field": 1.0, "bond_dim": 32,
		}}, fmt.Sprintf("%s thermodynamic-limit DMRG plan", model), nil
	case strings.Contains(g, "quench") || strings.Contains(g, "dynamics"):
		return discoveryStep{Kind: "lattice_dynamics", Spec: map[string]any{
			"kind": "lattice_dynamics", "coupling": 1.0,
			"field_initial": 2.0, "field_final": 0.5,
		}}, "2D TFIM lattice-dynamics quench plan", nil
	case strings.Contains(g, "geometry") || strings.Contains(g, "relax"):
		return discoveryStep{Kind: "geometry_optimization", Spec: map[string]any{
			"kind": "geometry_optimization", "molecule": mol, "bond_distance": bond,
			"layers": 2, "shots": 16384, "max_iterations": 80,
		}}, fmt.Sprintf("%s geometry-optimization plan", mol), nil
	case strings.Contains(g, "repeat") || strings.Contains(g, "reproducib"):
		return discoveryStep{Kind: "vqe_repeats", Spec: map[string]any{
			"kind": "vqe_repeats", "molecule": mol, "bond_distance": bond,
			"repeats": 3, "layers": 2, "shots": 16384, "max_iterations": 80,
		}}, fmt.Sprintf("%s multi-seed VQE repeats plan", mol), nil
	case strings.Contains(g, "reaction"):
		return discoveryStep{Kind: "reaction", Spec: map[string]any{
			"kind": "reaction", "reaction": "H2_plus_H2_to_2H2",
			"layers": 2, "shots": 8192, "max_iterations": 60,
		}}, "reaction-energy VQE plan", nil
	case strings.Contains(g, "qaoa") || strings.Contains(g, "maxcut"):
		return discoveryStep{Kind: "qaoa", Spec: map[string]any{
			"kind": "qaoa", "layers": 2, "shots": 8192,
		}}, "QAOA MaxCut plan", nil
	case strings.Contains(g, "excited"):
		return discoveryStep{Kind: "excited_state", Spec: map[string]any{
			"kind": "excited_state", "molecule": mol, "bond_distance": bond,
			"layers": 2, "shots": 16384, "max_iterations": 80, "penalty": 10.0,
		}}, fmt.Sprintf("excited-state %s plan", mol), nil
	case strings.Contains(g, "xxz"):
		return discoveryStep{Kind: "spin_chain", Spec: map[string]any{
			"kind": "spin_chain", "model": "xxz", "n_sites": 4,
			"coupling": 1.0, "field": 0.0, "anisotropy": 1.5, "periodic": true,
			"layers": 3, "shots": 16384, "max_iterations": 180,
		}}, "XXZ spin-chain plan", nil
	case strings.Contains(g, "heisenberg"):
		return discoveryStep{Kind: "spin_chain", Spec: map[string]any{
			"kind": "spin_chain", "model": "heisenberg", "n_sites": 4,
			"coupling": 1.0, "field": 0.0, "periodic": true,
			"layers": 3, "shots": 16384, "max_iterations": 180,
		}}, "Heisenberg spin-chain plan", nil
	case strings.Contains(g, "ising") || strings.Contains(g, "tfim") || strings.Contains(g, "spin"):
		return discoveryStep{Kind: "spin_chain", Spec: map[string]any{
			"kind": "spin_chain", "model": "tfim", "n_sites": 4,
			"coupling": 1.0, "field": 0.8, "periodic": true,
			"layers": 3, "shots": 16384, "max_iterations": 180,
		}}, "transverse-field Ising spin-chain plan", nil
	case strings.Contains(g, "pes") || strings.Contains(g, "dissociation") || strings.Contains(g, "potential"):
		return discoveryStep{Kind: "pes", Spec: map[string]any{
			"kind": "pes", "molecule": mol, "r_min": 0.5, "r_max": 2.0,
			"steps": 5, "layers": 2, "shots": 8192, "max_iterations": 60,
		}}, fmt.Sprintf("%s potential-energy scan plan", mol), nil
	case strings.Contains(g, "water") || strings.Contains(g, "h2o") || mol == "H2O":
		return discoveryStep{Kind: "vqe", Spec: map[string]any{
			"kind": "vqe", "molecule": "H2O", "bond_distance": 0.96,
			"layers": 2, "shots": 8192, "max_iterations": 60, "full_space": false,
		}}, "H2O active-space VQE plan", nil
	default:
		return discoveryStep{Kind: "vqe", Spec: map[string]any{
			"kind": "vqe", "molecule": mol, "bond_distance": bond,
			"layers": 2, "shots": 16384, "max_iterations": 80, "full_space": false,
		}}, fmt.Sprintf("%s ground-state VQE baseline plan", mol), nil
	}
}

// planDiscovery is a deterministic, bounded planner. It never invents a
// sequence for a conjecture or an arbitrary molecule; ambiguous goals fall
// through to the target molecule VQE baseline or refuse when data is required.
// Multi-clause goals separated by " then ", " -> ", or ";" produce up to 5 steps.
func planDiscovery(goal string) ([]discoveryStep, string, error) {
	g := strings.ToLower(strings.TrimSpace(goal))
	if g == "" {
		return nil, "", fmt.Errorf("goal is required")
	}
	defaultMol, defaultBond := targetMoleculeFromGoal(g)
	normalized := strings.ReplaceAll(g, " and then ", " then ")
	normalized = strings.ReplaceAll(normalized, " -> ", " then ")
	normalized = strings.ReplaceAll(normalized, ";", " then ")
	rawClauses := strings.Split(normalized, " then ")
	clauses := make([]string, 0, len(rawClauses))
	for _, c := range rawClauses {
		if trimmed := strings.TrimSpace(c); trimmed != "" {
			clauses = append(clauses, trimmed)
		}
	}
	if len(clauses) > 5 {
		return nil, "", fmt.Errorf("discovery protocol requires 1..5 steps")
	}
	steps := make([]discoveryStep, 0, len(clauses))
	reasons := make([]string, 0, len(clauses))
	for _, clause := range clauses {
		step, reason, err := planSingleDiscoveryClause(clause, defaultMol, defaultBond)
		if err != nil {
			return nil, "", err
		}
		steps = append(steps, step)
		reasons = append(reasons, reason)
	}
	return steps, strings.Join(reasons, " -> "), nil
}

// allowedDiscoveryKind delegates to experimentJobType (single source of truth,
// Phase 0 B7) so the planner allowlist can never drift from executable job types.
func allowedDiscoveryKind(kind string) bool {
	_, ok := experimentJobType(kind)
	return ok
}

// discoveryPlannerKinds returns the canonical pipe-separated list of executable
// experiment kinds for the planner system prompt (single source of truth, B7).
var discoveryPlannerKinds = []string{
	"vqe",
	"pes",
	"excited_state",
	"spin_chain",
	"qaoa",
	"reaction",
	"vqe_repeats",
	"geometry_optimization",
	"lattice_dynamics",
	"thermodynamic_limit",
	"conjecture",
}

func discoveryLLMTimeout() time.Duration {
	if raw := strings.TrimSpace(os.Getenv("KUBONA_LLM_TIMEOUT_SECONDS")); raw != "" {
		if sec, err := strconv.Atoi(raw); err == nil && sec > 0 {
			return time.Duration(sec) * time.Second
		}
	}
	return 120 * time.Second
}

// normalizeDiscoveryStepSpec ensures LLM-emitted specs carry the flat fields
// Kubona's job runner expects (e.g. molecule + bond_distance) without erasing
// valid caller/model-supplied fields.
func normalizeDiscoveryStepSpec(goal string, step *discoveryStep) {
	if step == nil {
		return
	}
	if step.Spec == nil {
		step.Spec = map[string]any{}
	}
	if _, ok := step.Spec["kind"]; !ok {
		step.Spec["kind"] = step.Kind
	}
	switch step.Kind {
	case "vqe", "pes", "excited_state", "vqe_repeats", "geometry_optimization", "reaction":
		defaultMol, defaultBond := targetMoleculeFromGoal(goal)
		if mol, _ := step.Spec["molecule"].(string); strings.TrimSpace(mol) == "" {
			step.Spec["molecule"] = defaultMol
		}
		if _, ok := step.Spec["bond_distance"]; !ok {
			if bl, ok := step.Spec["bond_length"]; ok {
				step.Spec["bond_distance"] = bl
			} else if step.Kind == "vqe" || step.Kind == "excited_state" || step.Kind == "vqe_repeats" {
				step.Spec["bond_distance"] = defaultBond
			}
		}
	}
}

// buildDiscoveryLabContext summarizes recent session runs, QEC outcomes, and
// failures so the discovery planner reasons from actual lab history instead of
// a blind goal-only prompt (M2 / Doc 2 #5).
func (s *Server) buildDiscoveryLabContext(sessionID string) string {
	if s == nil || s.ledger == nil || strings.TrimSpace(sessionID) == "" {
		return ""
	}
	var b strings.Builder
	if runs, err := s.ledger.QueryQecRuns(ledger.QecRunFilter{SessionID: sessionID, Limit: 8}); err == nil && len(runs) > 0 {
		b.WriteString("Recent QEC runs in this session (do not repeat identical failed/executed keys):\n")
		for _, r := range runs {
			fmt.Fprintf(&b, "- run_id=%s code=%s n=%d k=%d d=%d p=%.4g shots=%d decoder=%s exec=%s meas=%s outcome=%s",
				r.RunID, r.CodeFamily, r.N, r.K, r.DProved, r.PPhysical, r.Shots, r.Decoder, r.ExecutionStatus, r.MeasurementStatus, r.ScientificOutcome)
			if r.LogicalErrorRate > 0 {
				fmt.Fprintf(&b, " ler=%.4e", r.LogicalErrorRate)
			}
			b.WriteString("\n")
		}
	}
	if events, err := s.ledger.GetRecentEvents(sessionID, 25); err == nil && len(events) > 0 {
		failures := 0
		for _, ev := range events {
			payloadStr := string(ev.Payload)
			if ev.EventType == "discovery_protocol_failed" || ev.EventType == "job_failed" || ev.EventType == "discovery_step" {
				if strings.Contains(payloadStr, `"failed"`) || strings.Contains(payloadStr, `"refused"`) || strings.Contains(payloadStr, `"timeout"`) {
					if failures == 0 {
						b.WriteString("Recent failed/refused steps (avoid repeating the same failure mode):\n")
					}
					snippet := payloadStr
					if len(snippet) > 180 {
						snippet = snippet[:180] + "…"
					}
					fmt.Fprintf(&b, "- [%s] %s\n", ev.EventType, snippet)
					failures++
					if failures >= 5 {
						break
					}
				}
			}
		}
	}
	out := strings.TrimSpace(b.String())
	if len(out) > 3000 {
		out = out[:3000] + "…"
	}
	return out
}

func planDiscoveryWithLLM(ctx context.Context, cli *llm.Client, goal string, labContext string) ([]discoveryStep, string, string, error) {
	if strings.TrimSpace(goal) == "" {
		return nil, "", "", fmt.Errorf("goal is required")
	}
	if cli == nil {
		steps, reason, err := planDiscovery(goal)
		return steps, reason, "no LLM client configured", err
	}
	callCtx, cancel := context.WithTimeout(ctx, discoveryLLMTimeout())
	defer cancel()
	stableSys := "You are Kubona's scientific discovery planner. Output ONLY valid JSON: {\"reason\":\"...\",\"steps\":[{\"kind\":\"" + strings.Join(discoveryPlannerKinds, "|") + "\",\"spec\":{...},\"budget_usd\":0}]}. Max 5 steps. Use flat Kubona spec fields: for vqe/vqe_repeats/excited_state/geometry_optimization/reaction include \"molecule\" (e.g. \"H2\",\"LiH\",\"H2O\"), \"bond_distance\" (number), \"layers\" (int), \"shots\" (int), \"max_iterations\" (int); for pes include \"molecule\",\"r_min\",\"r_max\",\"steps\",\"layers\",\"shots\",\"max_iterations\"; for spin_chain/lattice_dynamics/thermodynamic_limit include \"num_qubits\",\"layers\",\"shots\",\"max_iterations\"."
	msgs := llm.AssemblePromptLayout(
		stableSys,
		[]string{
			"Only emit supported Kubona experiment kinds.",
			"Never repeat a previously failed identical experiment without changing a parameter.",
		},
		"",
		labContext,
		[]llm.ChatMessage{{Role: "user", Content: goal}},
	)
	content, _, _, err := cli.CompleteCapped(callCtx, "copilot", msgs, 1024)
	fallbackReason := ""
	if err != nil {
		fallbackReason = "llm error: " + err.Error()
	} else if strings.TrimSpace(content) == "" {
		fallbackReason = "llm returned empty response"
	} else {
		var parsed struct {
			Reason string          `json:"reason"`
			Steps  []discoveryStep `json:"steps"`
		}
		raw := strings.TrimSpace(content)
		if idx := strings.Index(raw, "{"); idx >= 0 {
			if end := strings.LastIndex(raw, "}"); end > idx {
				raw = raw[idx : end+1]
			}
		}
		if uerr := json.Unmarshal([]byte(raw), &parsed); uerr != nil {
			fallbackReason = "llm output was not valid JSON plan"
		} else if len(parsed.Steps) < 1 || len(parsed.Steps) > 5 {
			fallbackReason = "llm plan step count outside 1..5"
		} else {
			valid := true
			for i := range parsed.Steps {
				if !allowedDiscoveryKind(parsed.Steps[i].Kind) || parsed.Steps[i].Spec == nil {
					valid = false
					fallbackReason = fmt.Sprintf("llm emitted unsupported step kind %q", parsed.Steps[i].Kind)
					break
				}
				normalizeDiscoveryStepSpec(goal, &parsed.Steps[i])
			}
			if valid {
				reason := strings.TrimSpace(parsed.Reason)
				if reason == "" {
					reason = "llm-structured discovery plan"
				}
				return parsed.Steps, reason, "", nil
			}
		}
	}
	steps, reason, perr := planDiscovery(goal)
	return steps, reason, fallbackReason, perr
}

func terminalJobStatus(status pb.JobStatus) bool {
	switch status {
	case pb.JobStatus_JOB_STATUS_COMPLETED, pb.JobStatus_JOB_STATUS_FAILED, pb.JobStatus_JOB_STATUS_CANCELLED,
		pb.JobStatus_JOB_STATUS_INTERRUPTED, pb.JobStatus_JOB_STATUS_OUTCOME_UNKNOWN:
		return true
	default:
		return false
	}
}

func (s *Server) waitForJob(ctx context.Context, sessionID, jobID string, timeout time.Duration) (*jobs.Job, error) {
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		j, err := s.jobRunner.GetJob(jobID)
		if err == nil && j != nil && j.SessionID == sessionID && terminalJobStatus(j.Status) {
			return j, nil
		}
		if time.Now().After(deadline) {
			return j, fmt.Errorf("job %s did not reach a terminal state within %s", jobID, timeout)
		}
		select {
		case <-ctx.Done():
			return j, ctx.Err()
		case <-ticker.C:
		}
	}
}

// POST /api/discovery/run — bounded measured-discovery protocol.
// Steps are submitted to the real job rail in order; each result is the
// stored job result (no LLM synthesis, no invented fields). When steps are
// omitted a deterministic planner selects one measured experiment from the
// goal, or refuses if the goal needs caller-supplied data.
func (s *Server) handleDiscoveryRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required for discovery protocol", nil)
		return
	}
	if s.refuseIfDiskBlocked(w) {
		return
	}
	var req discoveryRequest
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid discovery request: %v", err), nil)
		return
	}
	sid, err := s.requireSession(req.SessionID)
	if err != nil {
		WriteAPIError(w, "not_found", err.Error(), nil)
		return
	}
	if err := s.requireDispatchAutonomy(sid); err != nil {
		WriteAPIError(w, "forbidden", err.Error(), nil)
		return
	}
	if _, ok := s.authorizeKnownSession(w, r, sid); !ok {
		return
	}
	if !s.requireAgentic(w, sid) {
		return
	}
	// M0 + P0.5/P0.6: fail closed on corrupt autonomy policy and bind any
	// approved plan_id strictly to the executed steps (single-use consumption).
	policy, _, polErr := s.loadAutonomyPolicyStrict(sid)
	if polErr != nil {
		WriteAPIError(w, "forbidden", "autonomy policy is unreadable (fail-closed): "+polErr.Error(), map[string]any{"policy_corrupt": true})
		return
	}
	planStatus := "proposed"
	var approvedPlan *ledger.ExperimentPlan
	pid := strings.TrimSpace(req.PlanID)
	if pid != "" {
		planRec, pErr := s.ledger.GetPlan(sid, pid)
		if pErr != nil || planRec == nil || planRec.SessionID != sid {
			WriteAPIError(w, "not_found", fmt.Sprintf("plan %q not found in session %q", pid, sid), nil)
			return
		}
		planStatus = planRec.Status
		approvedPlan = planRec
	}

	steps := req.Steps
	plannedBy := "caller"
	if len(steps) == 0 {
		planDec := autonomy.DecideStage(policy, autonomy.StagePlan, planStatus, autonomy.RiskInput{
			Method:          "discovery_plan",
			Statement:       req.Goal,
			MaxActBudgetUSD: policy.MaxActBudgetUSD,
		})
		if !planDec.Allowed {
			code := planDec.Code
			if code == "" {
				code = "plan_not_approved"
			}
			WriteAPIError(w, code, planDec.Reason, map[string]any{
				"risk":      planDec.Risk,
				"plan_mode": policy.ModeFor(autonomy.StagePlan),
			})
			return
		}
		planned, reason, _, perr := planDiscoveryWithLLM(r.Context(), s.llmClient, req.Goal, s.buildDiscoveryLabContext(sid))
		if perr != nil {
			WriteAPIError(w, "bad_request", perr.Error(), nil)
			return
		}
		steps = planned
		plannedBy = reason
	}
	if len(steps) == 0 || len(steps) > 5 {
		WriteAPIError(w, "bad_request", "discovery protocol requires 1..5 steps", nil)
		return
	}
	// P0.5: an approved plan authorizes ONLY steps matching its registered
	// method, budget ceiling, and spec parameters, and can be consumed once.
	if approvedPlan != nil {
		if err := validateDiscoveryStepsAgainstPlan(approvedPlan, steps); err != nil {
			WriteAPIError(w, "forbidden", "discovery steps do not match approved plan: "+err.Error(), map[string]any{
				"plan_id": approvedPlan.ID, "plan_method": approvedPlan.Method,
			})
			return
		}
	}
	for _, st := range steps {
		dec := autonomy.DecideExecute(policy, planStatus, autonomy.RiskInput{
			Method:          st.Kind,
			Spec:            st.Spec,
			BudgetUSD:       st.BudgetUSD,
			Statement:       req.Goal,
			MaxActBudgetUSD: policy.MaxActBudgetUSD,
		})
		if !dec.Allowed {
			code := dec.Code
			if code == "" {
				code = "risk_approval_required"
			}
			WriteAPIError(w, code, dec.Reason, map[string]any{
				"risk":               dec.Risk,
				"plan_status":        planStatus,
				"execute_mode":       policy.ModeFor(autonomy.StageExecute),
				"max_act_budget_usd": policy.MaxActBudgetUSD,
			})
			return
		}
	}
	if approvedPlan != nil {
		claimed, cerr := s.ledger.CASPlanRunning(sid, approvedPlan.ID)
		if cerr != nil {
			WriteAPIError(w, "internal", "plan consumption lock failed: "+cerr.Error(), nil)
			return
		}
		if !claimed {
			WriteAPIError(w, "conflict", "plan approval has already been consumed or is not executable", map[string]any{
				"plan_id": approvedPlan.ID, "plan_status": approvedPlan.Status,
			})
			return
		}
	}
	timeout := time.Duration(req.StepTimeout) * time.Second
	if req.StepTimeout <= 0 {
		timeout = 5 * time.Minute
	}
	if timeout > 15*time.Minute {
		timeout = 15 * time.Minute
	}
	var idem *idemTicket
	if req.RequestID != "" {
		var refusal *idemRefusal
		idem, refusal = s.idemBegin(sid, req.RequestID, req, idemRailSlow)
		if refusal != nil {
			refusal.write(w)
			return
		}
		if idem.replay {
			s.idemReplay(w, idem)
			return
		}
	}
	appendDiscoveryEvent := func(eventType string, evPayload map[string]any) error {
		if err := s.ledger.AppendEvent(sid, eventType, evPayload); err != nil {
			if idem != nil && idem.active {
				_ = s.ledger.IdemDelete(idem.sessionID, idem.requestID)
			}
			WriteAPIError(w, "internal", fmt.Sprintf("failed to record ledger event %s: %v", eventType, err), nil)
			return err
		}
		return nil
	}
	protocolID := fmt.Sprintf("disc-%d", time.Now().UTC().UnixNano())
	if err := appendDiscoveryEvent("discovery_protocol_started", map[string]any{
		"protocol_id": protocolID, "goal": req.Goal, "planned_by": plannedBy,
		"plan_id": strings.TrimSpace(req.PlanID), "plan_status": planStatus,
		"steps": len(steps),
	}); err != nil {
		return
	}
	results := make([]discoveryStepResult, 0, len(steps))
	stopped := false
	for i, step := range steps {
		kind := strings.ToLower(strings.TrimSpace(step.Kind))
		if kind == "" {
			kind, _ = step.Spec["kind"].(string)
			kind = strings.ToLower(strings.TrimSpace(kind))
		}
		jobType, ok := experimentJobType(kind)
		if !ok {
			if err := appendDiscoveryEvent("discovery_protocol_failed", map[string]any{
				"protocol_id": protocolID, "step": i, "reason": "unknown_kind",
			}); err != nil {
				return
			}
			WriteAPIError(w, "bad_request", fmt.Sprintf("step %d: unknown experiment kind %q", i, kind), nil)
			if idem != nil && idem.active {
				_ = s.ledger.IdemDelete(idem.sessionID, idem.requestID)
			}
			return
		}
		spec := step.Spec
		if spec == nil {
			spec = map[string]any{}
		}
		spec["kind"] = kind
		budget := step.BudgetUSD
		if budget <= 0 {
			budget = 1.0
		}
		spec["max_cost_usd"] = budget
		job, err := s.jobRunner.SubmitJob(sid, jobType, spec)
		if err != nil {
			result := discoveryStepResult{Kind: kind, Status: "refused", Error: err.Error()}
			results = append(results, result)
			if aerr := appendDiscoveryEvent("discovery_step", map[string]any{
				"protocol_id": protocolID, "step": i, "kind": kind,
				"status": "refused", "error": err.Error(),
			}); aerr != nil {
				return
			}
			if !step.AllowFailure && !req.AllowFailure {
				stopped = true
				break
			}
			continue
		}
		final, waitErr := s.waitForJob(r.Context(), sid, job.ID, timeout)
		result := discoveryStepResult{JobID: job.ID, Kind: kind}
		if waitErr != nil {
			result.Status = "timeout"
			result.Error = waitErr.Error()
			if aerr := appendDiscoveryEvent("discovery_step", map[string]any{
				"protocol_id": protocolID, "step": i, "kind": kind,
				"job_id": job.ID, "status": "timeout", "error": waitErr.Error(),
			}); aerr != nil {
				return
			}
			results = append(results, result)
			if !step.AllowFailure && !req.AllowFailure {
				stopped = true
				break
			}
			continue
		}
		result.Status = final.Status.String()
		if len(final.ResultJSON) > 0 {
			result.Result = final.ResultJSON
		}
		if aerr := appendDiscoveryEvent("discovery_step", map[string]any{
			"protocol_id": protocolID, "step": i, "kind": kind,
			"job_id": job.ID, "status": result.Status,
		}); aerr != nil {
			return
		}
		results = append(results, result)
		if final.Status != pb.JobStatus_JOB_STATUS_COMPLETED && !step.AllowFailure && !req.AllowFailure {
			stopped = true
			break
		}
	}
	completed, failed, claimable, measured := 0, 0, 0, 0
	for _, result := range results {
		if result.Status == pb.JobStatus_JOB_STATUS_COMPLETED.String() {
			completed++
		} else {
			failed++
		}
		var probe struct {
			Claimable bool `json:"claimable"`
			Measured  bool `json:"measured"`
		}
		if len(result.Result) > 0 && json.Unmarshal(result.Result, &probe) == nil {
			if probe.Claimable {
				claimable++
			}
			if probe.Measured {
				measured++
			}
		}
	}
	stepReports := make([]map[string]any, 0, len(results))
	for _, result := range results {
		report := map[string]any{
			"kind": result.Kind, "status": result.Status,
		}
		if result.JobID != "" {
			report["job_id"] = result.JobID
		}
		if result.Error != "" {
			report["error"] = result.Error
		}
		if len(result.Result) > 0 {
			var probe struct {
				Claimable bool `json:"claimable"`
				Measured  bool `json:"measured"`
			}
			if json.Unmarshal(result.Result, &probe) == nil {
				report["measured"] = probe.Measured
				report["claimable"] = probe.Claimable
			}
		}
		stepReports = append(stepReports, report)
	}
	payload := map[string]any{
		"ok": true, "protocol_id": protocolID, "goal": req.Goal,
		"planned_by": plannedBy, "steps_requested": len(steps),
		"steps_completed": completed, "steps_failed": failed,
		"measured_results": measured, "claimable_results": claimable,
		"stopped_on_failure": stopped, "results": results,
	}
	if approvedPlan != nil {
		finalStatus := ledger.PlanCompleted
		if failed > 0 && completed == 0 {
			finalStatus = ledger.PlanFailed
		}
		lastJobID := ""
		if len(results) > 0 {
			lastJobID = results[len(results)-1].JobID
		}
		planSummary, _ := json.Marshal(map[string]any{
			"protocol_id": protocolID, "steps_completed": completed, "steps_failed": failed,
		})
		_ = s.ledger.SetPlanResult(sid, approvedPlan.ID, finalStatus, lastJobID, string(planSummary))
	}
	if err := appendDiscoveryEvent("discovery_protocol_completed", map[string]any{
		"protocol_id": protocolID, "goal": req.Goal, "planned_by": plannedBy,
		"completed": completed, "failed": failed,
		"measured": measured, "claimable": claimable, "stopped": stopped,
		"steps": stepReports,
	}); err != nil {
		return
	}
	if idem != nil && idem.active {
		s.idemFinishJSON(w, idem, http.StatusOK, payload)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

// POST /api/discovery/plan — inspect the LLM-assisted or deterministic plan without running.
func (s *Server) handleDiscoveryPlan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required for discovery plan", nil)
		return
	}
	var req struct {
		SessionID string `json:"session_id,omitempty"`
		Goal      string `json:"goal"`
	}
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid plan request: %v", err), nil)
		return
	}
	steps, reason, fallbackReason, err := planDiscoveryWithLLM(r.Context(), s.llmClient, req.Goal, s.buildDiscoveryLabContext(req.SessionID))
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	out := map[string]any{"ok": true, "goal": req.Goal, "planned_by": reason, "steps": steps}
	if fallbackReason != "" {
		out["fallback_reason"] = fallbackReason
	}
	writeJSON(w, http.StatusOK, out)
}

// validateDiscoveryStepsAgainstPlan enforces P0.5: an approved plan_id may only
// authorize steps whose method, budget ceiling, and registered spec fields
// match the stored plan.
func validateDiscoveryStepsAgainstPlan(plan *ledger.ExperimentPlan, steps []discoveryStep) error {
	if plan == nil {
		return nil
	}
	if plan.Status != ledger.PlanApproved && plan.Status != ledger.PlanProposed {
		return fmt.Errorf("plan %s is in status %q and cannot be executed", plan.ID, plan.Status)
	}
	if len(steps) != 1 {
		return fmt.Errorf("approved plan %s authorizes 1 bound step, got %d", plan.ID, len(steps))
	}
	st := steps[0]
	wantMethod := strings.ToLower(strings.TrimSpace(plan.Method))
	gotMethod := strings.ToLower(strings.TrimSpace(st.Kind))
	if wantMethod != "" && gotMethod != wantMethod {
		return fmt.Errorf("step kind %q does not match approved plan method %q", st.Kind, plan.Method)
	}
	if st.BudgetUSD > plan.BudgetUSD+1e-9 {
		return fmt.Errorf("step budget %.4f exceeds approved plan ceiling %.4f", st.BudgetUSD, plan.BudgetUSD)
	}
	var wantSpec map[string]any
	if err := json.Unmarshal([]byte(plan.SpecJSON), &wantSpec); err != nil {
		return fmt.Errorf("stored plan spec unreadable: %w", err)
	}
	for k, wantVal := range wantSpec {
		if k == "kind" || k == "max_cost_usd" {
			continue
		}
		gotVal, exists := st.Spec[k]
		if !exists {
			return fmt.Errorf("step spec missing approved parameter %q", k)
		}
		wantBytes, _ := json.Marshal(wantVal)
		gotBytes, _ := json.Marshal(gotVal)
		if string(wantBytes) != string(gotBytes) {
			return fmt.Errorf("step spec parameter %q (%s) differs from approved plan (%s)", k, string(gotBytes), string(wantBytes))
		}
	}
	return nil
}
