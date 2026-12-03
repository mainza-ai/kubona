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
	if kind == "qec_memory_sim" {
		if _, ok := spec["family"]; !ok {
			spec["family"] = "rotated_surface"
		}
		if _, ok := spec["noise_model"]; !ok {
			spec["noise_model"] = "uniform_depolarizing"
		}
		if d, ok := spec["distance"].(float64); ok && int(d)%2 == 0 {
			spec["distance"] = d + 1
		}
		// The admission validator reads numeric fields as JSON float64; ints
		// here would be rejected as "must be a number".
		if _, ok := spec["rounds"]; !ok {
			spec["rounds"] = 2.0
		}
		if _, ok := spec["shots"]; !ok {
			spec["shots"] = 500.0
		}
		if _, ok := spec["seed"]; !ok {
			spec["seed"] = 7.0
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
	case "qec_memory_sim":
		return fmt.Sprintf(
			"Measured %v memory (d=%v, %v rounds, %v shots): LER=%v [%v, %v]",
			result["code_name"], result["distance"], result["rounds"], result["shots"],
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
