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

// runMissionExperimentJob executes experiment/QEC mission steps on the real
// job rail and waits a bounded time for the local simulator. handled=false
// means the domain has no job adapter (math/advantage/ml keep the bridge path).
func (s *Server) runMissionExperimentJob(
	ctx context.Context,
	sessionID string,
	domain string,
	stepIndex int,
	payload map[string]any,
) (*missionJobOutcome, bool) {
	if domain != "experiment" && domain != "qec" {
		return nil, false
	}
	spec := missionSpecForStep(domain, payload)
	kind := ""
	if raw, ok := spec["kind"].(string); ok {
		kind = strings.ToLower(strings.TrimSpace(raw))
	}
	budget := 1.0
	if v, ok := payload["budget_usd"].(float64); ok && v > 0 && v <= 5.0 {
		budget = v
	}
	jobType, err := validateExperimentRequest(spec, kind, budget)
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

	var hypsCount, plansCount, completedJobs, manuscriptsCount int
	var latestMSID, latestReview, latestVerifyStatus string
	var hasSignoff bool
	if s.ledger != nil {
		if hyps, err := s.ledger.ListHypotheses(sessionID, 50); err == nil {
			hypsCount = len(hyps)
		}
		if plans, err := s.ledger.ListPlans(sessionID, 50); err == nil {
			plansCount = len(plans)
		}
		if jlist, err := s.ledger.ListJobRecords(sessionID, 50); err == nil {
			for _, j := range jlist {
				if j.Status == "completed" {
					completedJobs++
				}
			}
		}
		if mlist, err := s.ledger.ListManuscripts(sessionID); err == nil {
			manuscriptsCount = len(mlist)
			if len(mlist) > 0 {
				if full, gerr := s.ledger.GetManuscript(sessionID, mlist[0].ID); gerr == nil && full != nil {
					latestMSID = full.ID
					latestReview = reviewRecommendation(full.ReviewJSON)
					hasSignoff = full.Signoff != nil && full.Signoff.ContentHash == full.ContentHash
					var vr struct {
						Summary struct {
							Status   string `json:"status"`
							Blocking int    `json:"blocking"`
						} `json:"summary"`
					}
					if json.Unmarshal([]byte(full.VerificationJSON), &vr) == nil {
						if vr.Summary.Blocking == 0 {
							latestVerifyStatus = vr.Summary.Status
						} else {
							latestVerifyStatus = "blocked"
						}
					}
				}
			}
		}
	}

	blockedReason := ""
	switch stage {
	case "triage", "literature":
		// Ready once the mission objective is defined.
	case "hypothesize":
		if hypsCount == 0 {
			blockedReason = "paper stage 'hypothesize' requires at least one recorded hypothesis in this session"
		}
	case "preregister":
		if plansCount == 0 {
			blockedReason = "paper stage 'preregister' requires at least one pre-registered experiment plan"
		}
	case "execute":
		if completedJobs == 0 {
			blockedReason = "paper stage 'execute' requires at least one completed experiment job in the ledger"
		}
	case "verify":
		if completedJobs == 0 {
			blockedReason = "paper stage 'verify' requires completed experiment evidence before verification"
		}
	case "compose":
		if manuscriptsCount == 0 {
			blockedReason = "paper stage 'compose' requires a drafted manuscript in this session"
		}
	case "review":
		if latestMSID == "" || latestReview == "" {
			blockedReason = "paper stage 'review' requires a peer-review record on the manuscript"
		}
	case "revise":
		if latestMSID == "" {
			blockedReason = "paper stage 'revise' requires an existing manuscript"
		}
	case "signoff":
		if !hasSignoff || latestVerifyStatus != "verified" {
			blockedReason = "paper stage 'signoff' requires verified evidence (0 blockers) and a matching Ed25519 signoff"
		}
	case "deposit":
		if !hasSignoff || latestVerifyStatus != "verified" || latestReview == "REJECT" {
			blockedReason = "paper stage 'deposit' requires verified evidence, non-REJECT review, and valid Ed25519 signoff"
		}
	}

	ev := map[string]any{
		"domain":            "paper",
		"stage":             stage,
		"stage_index":       stageIdx,
		"total_stages":      len(paperMissionStages),
		"hypotheses_count":  hypsCount,
		"plans_count":       plansCount,
		"completed_jobs":    completedJobs,
		"manuscripts_count": manuscriptsCount,
		"manuscript_id":     latestMSID,
		"review":            latestReview,
		"verification":      latestVerifyStatus,
		"has_signoff":       hasSignoff,
		"evidence_mode":     "in_process",
		"measured":          blockedReason == "",
	}
	if blockedReason != "" {
		return &missionJobOutcome{
			Status:   "blocked",
			Summary:  fmt.Sprintf("Paper mission %s blocked at stage '%s' (%d/%d)", missionID, stage, stageIdx+1, len(paperMissionStages)),
			Reason:   blockedReason,
			Evidence: ev,
			Blame: map[string]any{
				"layer": "prerequisite_missing", "action": "complete_stage_" + stage,
				"should_mutate_code": false, "should_retry_identical": false,
			},
			FoldedCard: map[string]any{
				"folded": true, "step_index": stepIndex, "domain": "paper",
				"stage": stage, "outcome": "blocked", "reason": blockedReason,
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
		Summary:  fmt.Sprintf("Paper mission %s passed stage '%s' (%d/%d)", missionID, stage, stageIdx+1, len(paperMissionStages)),
		Evidence: ev,
		FoldedCard: map[string]any{
			"folded": true, "step_index": stepIndex, "domain": "paper",
			"stage": stage, "next_stage": paperMissionStages[nextStageIdx], "outcome": "completed",
		},
	}
}
