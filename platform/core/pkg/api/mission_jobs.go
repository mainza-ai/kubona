package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	pb "github.com/mainza-ai/kubona/core/proto"
)

// missionJobOutcome is the terminal (or still-running) result of one
// ledger-anchored mission step. The caller persists it exactly like a bridge
// step, but the job id makes the evidence replayable from the job ledger.
type missionJobOutcome struct {
	Status     string
	Summary    string
	Reason     string
	JobID      string
	Evidence   map[string]any
	Blame      map[string]any
	FoldedCard map[string]any
}

// missionSpecForStep derives a local-only experiment spec from a mission
// payload. QEC gets the rotated-surface defaults the in-process adapter used;
// experiment defaults to VQE. Hardware is never selectable from a mission step:
// a metered run must go through the signed mandate rail, not this shortcut.
func missionSpecForStep(domain string, payload map[string]any) map[string]any {
	spec := make(map[string]any, len(payload)+6)
	for k, v := range payload {
		spec[k] = v
	}
	kind := ""
	if raw, ok := spec["kind"].(string); ok {
		kind = strings.ToLower(strings.TrimSpace(raw))
	}
	if kind == "" {
		switch domain {
		case "qec":
			kind = "qec_memory_sim"
		default:
			kind = "vqe"
		}
	}
	spec["kind"] = kind
	spec["requested_backend"] = "local_simulator"
	switch kind {
	case "qec_memory_sim":
		if _, ok := spec["family"]; !ok {
			spec["family"] = "rotated_surface"
		}
		if _, ok := spec["noise_model"]; !ok {
			spec["noise_model"] = "uniform_depolarizing"
		}
		if d, ok := spec["distance"].(float64); ok && int(d)%2 == 0 {
			spec["distance"] = d + 1
		}
		if _, ok := spec["rounds"]; !ok {
			spec["rounds"] = 2.0
		}
		if _, ok := spec["shots"]; !ok {
			spec["shots"] = 500.0
		}
		if _, ok := spec["seed"]; !ok {
			spec["seed"] = 7.0
		}
	case "qec_code_eval", "qec_distance":
		if _, ok := spec["family"]; !ok {
			spec["family"] = "rotated_surface"
		}
		if _, ok := spec["distance"]; !ok {
			spec["distance"] = 3.0
		}
	case "qaoa":
		if _, ok := spec["layers"]; !ok {
			spec["layers"] = 2.0
		}
		if _, ok := spec["shots"]; !ok {
			spec["shots"] = 2048.0
		}
		if _, ok := spec["seed"]; !ok {
			spec["seed"] = 7.0
		}
	case "pes":
		if _, ok := spec["molecule"]; !ok {
			spec["molecule"] = "H2"
		}
		if _, ok := spec["r_min"]; !ok {
			spec["r_min"] = 0.5
		}
		if _, ok := spec["r_max"]; !ok {
			spec["r_max"] = 2.0
		}
		if _, ok := spec["steps"]; !ok {
			spec["steps"] = 5.0
		}
		if _, ok := spec["shots"]; !ok {
			spec["shots"] = 4096.0
		}
	case "spin_chain":
		if _, ok := spec["model"]; !ok {
			spec["model"] = "tfim"
		}
		if _, ok := spec["n_sites"]; !ok {
			spec["n_sites"] = 4.0
		}
		if _, ok := spec["shots"]; !ok {
			spec["shots"] = 2048.0
		}
	}
	return spec
}

func missionJobSummary(kind, jobType string, result map[string]any) string {
	switch kind {
	case "vqe":
		return fmt.Sprintf(
			"Measured %v VQE (R=%v A, %v shots): E=%v Ha vs exact %v Ha (|Δ|=%v mHa, claimable=%v)",
			result["molecule"], result["bond_distance"], result["shots"],
			result["energy"], result["fci_exact_energy"], result["delta_mha"], result["claimable"],
		)
	case "pes":
		pts := 0
		if arr, ok := result["points"].([]any); ok {
			pts = len(arr)
		}
		return fmt.Sprintf("Measured %v PES (%d bond-length points, max |Δ|=%v mHa)",
			result["molecule"], pts, result["max_delta_mha"])
	case "qaoa":
		return fmt.Sprintf("Measured QAOA MaxCut (p=%v, %v shots): cut=%v / %v (ratio=%v)",
			result["layers"], result["shots"], result["cut_value"], result["optimal_cut"], result["approximation_ratio"])
	case "spin_chain":
		return fmt.Sprintf("Measured %v spin chain (N=%v): E=%v vs exact %v",
			result["model"], result["n_sites"], result["energy"], result["energy_exact"])
	case "qec_code_eval", "qec_distance":
		return fmt.Sprintf("Evaluated QEC code %v [[%v,%v,%v]] (%v)",
			result["code_name"], result["n"], result["k"], result["d"], result["d_kind"])
	case "qec_memory_sim":
		dVal := result["distance"]
		if dVal == nil {
			dVal = result["d"]
		}
		if dVal == nil {
			dVal = result["d_circ"]
		}
		if dVal == nil {
			dVal = "?"
		}
		return fmt.Sprintf(
			"Measured %v memory (d=%v, %v rounds, %v shots): LER=%v [%v, %v]",
			result["code_name"], dVal, result["rounds"], result["shots"],
			result["ler"], result["ci_low"], result["ci_high"],
		)
	default:
		return fmt.Sprintf("%s job completed", jobType)
	}
}

func missionResultEvidence(domain, jobType, jobID, status string, result map[string]any) map[string]any {
	ev := map[string]any{
		"domain":        domain,
		"job_id":        jobID,
		"job_type":      jobType,
		"evidence_mode": "ledger_job",
		"backend":       "local_simulator",
		"job_status":    status,
		"measured":      status == "completed",
	}
	// Copy only the scientific fields a report needs. Dumping the whole result
	// would drag trajectories, histograms and circuit sources into every step.
	for _, key := range []string{
		"kind", "result_version", "molecule", "bond_distance", "shots", "seed",
		"layers", "ansatz_family", "energy", "energy_exact", "fci_exact_energy",
		"delta_mha", "uncertainty", "ci95_mha", "claimable", "chemical_accuracy",
		"below_fci", "backend", "hardware", "code_name", "family", "n", "k", "d",
		"distance", "rounds", "decoder", "basis", "physical_error_rate", "ler",
		"ci_low", "ci_high", "d_kind", "scientific_outcome",
	} {
		if v, ok := result[key]; ok {
			ev[key] = v
		}
	}
	if raw, err := json.Marshal(result); err == nil {
		sum := sha256.Sum256(raw)
		ev["result_sha256"] = hex.EncodeToString(sum[:])
	}
	return ev
}

// runMissionExperimentJob executes every non-paper mission domain on the real
// job rail and waits a bounded time for the result. experiment/qec keep their
// typed local-simulator job kinds; math/ml/advantage dispatch the bridge
// mission_step worker as a ledger job so their evidence is replayable too.
// handled=false means the domain has no server-owned adapter.
func (s *Server) runMissionExperimentJob(
	ctx context.Context,
	sessionID string,
	missionID string,
	objective string,
	tenantID string,
	domain string,
	stepIndex int,
	payload map[string]any,
) (*missionJobOutcome, bool) {
	var spec map[string]any
	var jobType string
	kind := ""
	switch domain {
	case "experiment", "qec":
		spec = missionSpecForStep(domain, payload)
		if raw, ok := spec["kind"].(string); ok {
			kind = strings.ToLower(strings.TrimSpace(raw))
		}
	case "math", "ml", "advantage":
		jobType = "mission_step"
		kind = "mission_step"
		spec = map[string]any{
			"kind":       "mission_step",
			"mission_id": missionID,
			"domain":     domain,
			"objective":  objective,
			"step_index": stepIndex,
			"tenant_id":  tenantID,
			"payload":    payload,
		}
		if v, ok := payload["budget_usd"].(float64); ok && v > 0 && v <= 5.0 {
			spec["max_cost_usd"] = v
		} else {
			spec["max_cost_usd"] = 1.0
		}
	default:
		return nil, false
	}
	budget := 1.0
	if v, ok := payload["budget_usd"].(float64); ok && v > 0 && v <= 5.0 {
		budget = v
	}
	var err error
	if jobType == "" {
		jobType, err = validateExperimentRequest(spec, kind, budget)
	}
	if err != nil {
		return &missionJobOutcome{
			Status:  "failed",
			Summary: fmt.Sprintf("%s step #%d rejected before dispatch", domain, stepIndex),
			Reason:  err.Error(),
			Blame: map[string]any{
				"layer": "input_error", "action": "fix_step_payload",
				"should_mutate_code": false, "should_retry_identical": false,
			},
			FoldedCard: map[string]any{
				"folded": true, "step_index": stepIndex, "domain": domain,
				"outcome": "failed", "reason": err.Error(),
			},
		}, true
	}
	if s.jobRunner != nil && s.jobRunner.BridgeConfigured() {
		// Start is idempotent; a server constructed without a started runner
		// (tests, embedded use) still consumes the mission job it submits.
		s.jobRunner.Start()
	}
	if s.jobRunner == nil || !s.jobRunner.BridgeConfigured() {
		return &missionJobOutcome{
			Status:  "blocked",
			Summary: fmt.Sprintf("%s step #%d not dispatched: job rail unavailable", domain, stepIndex),
			Reason:  "job runner or bridge is not configured",
			Blame: map[string]any{
				"layer": "adapter_missing", "action": "configure_job_runner",
				"should_mutate_code": false, "should_retry_identical": false,
			},
			FoldedCard: map[string]any{
				"folded": true, "step_index": stepIndex, "domain": domain, "outcome": "blocked",
			},
		}, true
	}
	params, merr := json.Marshal(spec)
	if merr != nil {
		return &missionJobOutcome{
			Status: "failed", Summary: "mission step spec could not be encoded", Reason: merr.Error(),
			Blame: map[string]any{"layer": "code_bug", "action": "patch_code", "should_mutate_code": true},
		}, true
	}
	job, serr := s.jobRunner.SubmitJob(sessionID, jobType, json.RawMessage(params))
	if serr != nil {
		code, _ := classifyJobSubmitError(serr)
		blocked := code == "ceiling_exceeded" || code == "rate_limited" ||
			code == "runner_unavailable" || code == "bridge_unavailable" ||
			code == "storage_blocked" || code == "forbidden"
		status := "failed"
		layer, action := "input_error", "fix_step_payload"
		if blocked {
			status = "blocked"
			layer, action = "environment_missing", "retry_when_available"
		}
		if code == "forbidden" {
			layer, action = "policy_refusal", "resolve_policy"
		}
		return &missionJobOutcome{
			Status:  status,
			Summary: fmt.Sprintf("%s step #%d refused by admission (%s)", domain, stepIndex, code),
			Reason:  serr.Error(),
			Blame: map[string]any{
				"layer": layer, "action": action,
				"should_mutate_code": false, "should_retry_identical": code == "rate_limited",
			},
			FoldedCard: map[string]any{
				"folded": true, "step_index": stepIndex, "domain": domain,
				"outcome": status, "reason": serr.Error(),
			},
		}, true
	}

	// Local simulator jobs normally settle in seconds. Wait long enough for a
	// cold bridge, but never hold the HTTP request indefinitely: a still-running
	// job is recorded as `running` with its job id so the ledger stays truthful.
	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) {
		current, gerr := s.jobRunner.GetJob(job.ID)
		if gerr == nil && current != nil {
			job = current
			if job.Status == pb.JobStatus_JOB_STATUS_COMPLETED ||
				job.Status == pb.JobStatus_JOB_STATUS_FAILED ||
				job.Status == pb.JobStatus_JOB_STATUS_CANCELLED {
				break
			}
		}
		select {
		case <-ctx.Done():
			return &missionJobOutcome{
				Status:  "running",
				Summary: fmt.Sprintf("%s step #%d dispatched as job %s", domain, stepIndex, job.ID),
				Reason:  "request cancelled while the job was running; poll the mission for the terminal state",
				JobID:   job.ID,
				Evidence: map[string]any{
					"domain": domain, "job_id": job.ID, "job_type": jobType,
					"evidence_mode": "ledger_job", "job_status": "running", "measured": false,
				},
				FoldedCard: map[string]any{
					"folded": true, "step_index": stepIndex, "domain": domain,
					"outcome": "running", "job_id": job.ID,
				},
			}, true
		case <-time.After(250 * time.Millisecond):
		}
	}

	status := jobStatusName(job)
	var result map[string]any
	if len(job.ResultJSON) > 0 {
		_ = json.Unmarshal(job.ResultJSON, &result)
	}
	if result == nil {
		result = map[string]any{}
	}
	outcome := &missionJobOutcome{JobID: job.ID}
	switch job.Status {
	case pb.JobStatus_JOB_STATUS_COMPLETED:
		outcome.Status = "completed"
		outcome.Summary = missionJobSummary(kind, jobType, result)
		outcome.Evidence = missionResultEvidence(domain, jobType, job.ID, "completed", result)
		if len(result) == 0 {
			// A completed job without a result cannot satisfy the measured gate.
			outcome.Status = "blocked"
			outcome.Reason = "job completed without a recorded result"
			outcome.Evidence["measured"] = false
		}
		// math/ml/advantage return their own honest status. A blocked or failed
		// worker must not be promoted to completed just because the job row
		// settled.
		if rs, _ := result["status"].(string); rs != "" && rs != "completed" && rs != "success" {
			outcome.Status = rs
			if rsn, _ := result["reason"].(string); strings.TrimSpace(rsn) != "" {
				outcome.Reason = strings.TrimSpace(rsn)
			}
			if sum, _ := result["summary"].(string); strings.TrimSpace(sum) != "" {
				outcome.Summary = strings.TrimSpace(sum)
			}
		}
		if ev, ok := result["evidence"].(map[string]any); ok {
			for k, v := range ev {
				switch k {
				case "domain", "job_id", "job_type", "evidence_mode", "job_status":
					// Go owns the ledger anchor; the worker cannot relabel it.
					continue
				}
				outcome.Evidence[k] = v
			}
			if measured, ok := ev["measured"].(bool); ok && !measured && outcome.Status == "completed" {
				outcome.Status = "blocked"
				outcome.Reason = firstNonEmpty(outcome.Reason, "job result carries no measured evidence")
			}
		}
	case pb.JobStatus_JOB_STATUS_FAILED, pb.JobStatus_JOB_STATUS_CANCELLED:
		outcome.Status = "failed"
		outcome.Summary = fmt.Sprintf("%s job %s %s", jobType, job.ID, status)
		outcome.Reason = strings.TrimSpace(fmt.Sprint(result["error"]))
		if outcome.Reason == "" {
			outcome.Reason = fmt.Sprintf("job ended %s", status)
		}
		outcome.Evidence = missionResultEvidence(domain, jobType, job.ID, status, result)
		outcome.Blame = map[string]any{
			"layer": "execution_fault", "action": "inspect_job_result",
			"should_mutate_code": false, "should_retry_identical": false,
		}
	default:
		outcome.Status = "running"
		outcome.Summary = fmt.Sprintf("%s step #%d dispatched as job %s (still %s)", domain, stepIndex, job.ID, status)
		outcome.Reason = "job has not reached a terminal state; poll the mission"
		outcome.Evidence = map[string]any{
			"domain": domain, "job_id": job.ID, "job_type": jobType,
			"evidence_mode": "ledger_job", "job_status": status, "measured": false,
		}
	}
	outcome.FoldedCard = map[string]any{
		"folded": true, "step_index": stepIndex, "domain": domain,
		"outcome": outcome.Status, "job_id": job.ID, "job_type": jobType,
	}
	for _, key := range []string{"delta_mha", "ler", "ci_low", "ci_high", "claimable"} {
		if v, ok := result[key]; ok {
			outcome.FoldedCard[key] = v
		}
	}
	return outcome, true
}

// paperMissionStages defines the 11-stage server-owned publication lifecycle
// for domain="paper" missions (P1.6). Each stage validates real ledger
// prerequisites before advancing and blocks honestly when evidence is missing.
var paperMissionStages = []string{
	"triage",
	"literature",
	"hypothesize",
	"preregister",
	"execute",
	"verify",
	"compose",
	"review",
	"revise",
	"signoff",
	"deposit",
}

func (s *Server) runPaperMissionStep(
	ctx context.Context,
	sessionID string,
	missionID string,
	stepIndex int,
	doc map[string]any,
	payload map[string]any,
) *missionJobOutcome {
	stageIdx := 0
	if cur, ok := doc["paper_stage_index"].(float64); ok && int(cur) >= 0 {
		stageIdx = int(cur)
	}
	if reqStage, ok := payload["stage"].(string); ok && strings.TrimSpace(reqStage) != "" {
		want := strings.ToLower(strings.TrimSpace(reqStage))
		for i, st := range paperMissionStages {
			if st == want {
				stageIdx = i
				break
			}
		}
	}
	if stageIdx >= len(paperMissionStages) {
		stageIdx = len(paperMissionStages) - 1
	}
	stage := paperMissionStages[stageIdx]

	counts := s.loadPaperStageCounts(sessionID)
	action, railErr := s.paperStageAction(ctx, sessionID, missionID, stepIndex, stage, doc, payload, counts)
	blockedReason := action.Blocked
	if railErr != nil {
		blockedReason = railErr.Error()
	}
	ev := map[string]any{
		"domain":            "paper",
		"stage":             stage,
		"stage_index":       stageIdx,
		"total_stages":      len(paperMissionStages),
		"hypotheses_count":  counts.Hypotheses,
		"preregistrations":  counts.Preregistrations,
		"plans_count":       counts.Plans,
		"completed_jobs":    counts.CompletedJobs,
		"manuscripts_count": counts.Manuscripts,
		"manuscript_id":     counts.LatestMSID,
		"review":            rangesafeReview(counts.LatestReview),
		"verification":      counts.LatestVerifyStatus,
		"has_signoff":       counts.HasSignoff,
		"artifact":          action.Artifact,
		"evidence_mode":     "server_rail",
		"measured":          blockedReason == "" && action.Artifact != nil,
	}
	if blockedReason != "" {
		layer := "prerequisite_missing"
		if railErr != nil {
			layer = "rail_error"
		}
		return &missionJobOutcome{
			Status:   "blocked",
			Summary:  fmt.Sprintf("Paper mission %s blocked at stage '%s' (%d/%d)", missionID, stage, stageIdx+1, len(paperMissionStages)),
			Reason:   blockedReason,
			Evidence: ev,
			Blame: map[string]any{
				"layer": layer, "action": "complete_stage_" + stage,
				"should_mutate_code": railErr != nil, "should_retry_identical": false,
			},
			FoldedCard: map[string]any{
				"folded": true, "step_index": stepIndex, "domain": "paper",
				"stage": stage, "outcome": "blocked", "reason": blockedReason,
			},
		}
	}
	if err := s.recordPaperStage(sessionID, missionID, stage, action.Artifact); err != nil {
		return &missionJobOutcome{
			Status:   "blocked",
			Summary:  fmt.Sprintf("Paper mission %s failed to record stage '%s' artifact", missionID, stage),
			Reason:   "paper stage artifact could not be persisted: " + err.Error(),
			Evidence: ev,
			Blame: map[string]any{
				"layer": "rail_error", "action": "retry_stage_" + stage,
				"should_mutate_code": false, "should_retry_identical": true,
			},
			FoldedCard: map[string]any{
				"folded": true, "step_index": stepIndex, "domain": "paper",
				"stage": stage, "outcome": "blocked", "reason": "artifact persistence failed",
			},
		}
	}
	nextStageIdx := stageIdx + 1
	if nextStageIdx >= len(paperMissionStages) {
		nextStageIdx = len(paperMissionStages) - 1
	}
	doc["paper_stage"] = stage
	doc["paper_stage_index"] = nextStageIdx
	return &missionJobOutcome{
		Status:   "completed",
		Summary:  fmt.Sprintf("Paper mission %s executed stage '%s' (%d/%d)", missionID, stage, stageIdx+1, len(paperMissionStages)),
		Evidence: ev,
		FoldedCard: map[string]any{
			"folded": true, "step_index": stepIndex, "domain": "paper",
			"stage": stage, "next_stage": paperMissionStages[nextStageIdx], "outcome": "completed",
		},
	}
}

func rangesafeReview(v string) string {
	return strings.ToLower(strings.TrimSpace(v))
}
