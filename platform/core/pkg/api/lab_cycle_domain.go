package api

// C-11: domain-general Blackboard cycles. QEC keeps its canonical-code path;
// chemistry, QAOA, spin-chain and Lean proposals run through the same
// submission, review and ledger-job rails instead of being QEC-shaped.

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/agents"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/stats"
	pb "github.com/mainza-ai/kubona/core/proto"
)

var labDomainAllowlist = map[string]bool{
	"qec": true, "chemistry": true, "qaoa": true, "spin": true, "lean": true,
}

var labNoiseAllowlist = map[string]bool{
	"": true, "si1000": true, "uniform_depolarizing": true, "biased": true, "heron_calibration": true,
}

var labDecoderAllowlist = map[string]bool{
	"": true, "auto": true, "pymatching": true, "bposd": true, "bplsd": true, "ebposd": true,
}

// labCanonicalSpec returns a stable hash of a proposal spec without the
// admission-only fields, so a duplicate stays detectable across cycles.
func labCanonicalSpec(domain string, spec map[string]any) (string, error) {
	clean := map[string]any{}
	for k, v := range spec {
		switch k {
		case "max_cost_usd", "kubona_job_id", "lab_spec_hash", "budget_usd":
			continue
		}
		clean[k] = v
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return "", err
	}
	sum := kcrypto.HashSHA256([]byte(strings.ToLower(domain) + "|" + string(raw)))
	return hex.EncodeToString(sum[:]), nil
}

// labDomainJobType validates a non-QEC spec and maps it onto a real job type.
func labDomainJobType(domain string, spec map[string]any) (string, error) {
	switch strings.ToLower(strings.TrimSpace(domain)) {
	case "qec":
		return "", fmt.Errorf("qec has its own executor")
	case "chemistry":
		if strings.TrimSpace(asString(spec["molecule"])) == "" {
			return "", fmt.Errorf("chemistry proposal needs a molecule")
		}
		return "vqe_run", nil
	case "qaoa":
		if n, ok := spec["layers"].(float64); ok && (n < 1 || n > 20) {
			return "", fmt.Errorf("qaoa layers must be 1..20")
		}
		return "qaoa_run", nil
	case "spin":
		return "spin_chain", nil
	case "lean":
		if strings.TrimSpace(firstNonEmpty(asString(spec["statement"]), asString(spec["goal"]), asString(spec["lean_source"]))) == "" {
			return "", fmt.Errorf("lean proposal needs a statement, goal or lean_source")
		}
		return "mission_step", nil
	default:
		return "", fmt.Errorf("unsupported lab domain %q: use qec, chemistry, qaoa, spin or lean", domain)
	}
}

// labJobDuplicate reports whether an equivalent domain job already ran in the
// session. Only completed/failed jobs count; a live job is not a duplicate.
func (s *Server) labJobDuplicate(sessionID, domain, specHash string) bool {
	if s.ledger == nil || specHash == "" {
		return false
	}
	rows, err := s.ledger.DB().Query(
		`SELECT params_json FROM jobs WHERE session_id = ? AND status IN ('JOB_STATUS_COMPLETED','JOB_STATUS_FAILED','completed','failed')`,
		sessionID)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			continue
		}
		var params map[string]any
		if json.Unmarshal([]byte(raw), &params) != nil {
			continue
		}
		if strings.EqualFold(asString(params["lab_domain"]), domain) && asString(params["lab_spec_hash"]) == specHash {
			return true
		}
	}
	return false
}

// submitAndAwaitLabJob submits one ledger job and waits for its terminal row.
func (s *Server) submitAndAwaitLabJob(ctx context.Context, sessionID, jobType string, params map[string]any, idemKey string) (*jobs.Job, map[string]any, error) {
	if s.jobRunner == nil {
		return nil, nil, fmt.Errorf("job runner is not configured")
	}
	if s.jobRunner.BridgeConfigured() {
		s.jobRunner.Start()
	}
	if !s.jobRunner.BridgeConfigured() {
		return nil, nil, fmt.Errorf("bridge is not configured: refusing to queue a job that can never execute")
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, nil, err
	}
	reqID := strings.TrimSpace(idemKey)
	if reqID == "" {
		reqID = fmt.Sprintf("lab-%d", time.Now().UTC().UnixNano())
	}
	job, err := s.jobRunner.SubmitJobWithRequest(sessionID, jobType, json.RawMessage(raw), reqID)
	if err != nil {
		return nil, nil, err
	}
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
			return job, nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	if job.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		errMsg := ""
		if len(job.ResultJSON) > 0 {
			var res map[string]any
			if json.Unmarshal(job.ResultJSON, &res) == nil {
				errMsg = asString(res["error"])
			}
		}
		return job, nil, fmt.Errorf("lab job %s ended %s %s", job.ID, jobStatusName(job), strings.TrimSpace(errMsg))
	}
	var result map[string]any
	if len(job.ResultJSON) > 0 {
		_ = json.Unmarshal(job.ResultJSON, &result)
	}
	return job, result, nil
}

// labShotPower rejects a proposal whose interval cannot separate the candidate
// from the recorded baseline (Clopper–Pearson exact interval).
func labShotPower(p float64, shots int64) (bool, int64, float64, float64) {
	if p <= 0 || p >= 0.5 {
		return true, 0, 0, 0
	}
	targetHalfWidth := math.Max(0.005, 0.25*p)
	required := stats.RequiredShotsForHalfWidth(p, targetHalfWidth, 0.95)
	if shots <= 0 {
		shots = 2048
	}
	errs := int64(math.Round(p * float64(shots)))
	lo, hi, ok := stats.ClopperPearson(errs, shots, 0.95)
	if !ok {
		return false, required, 0, 0
	}
	if required > 0 && shots < required {
		return false, required, lo, hi
	}
	return true, required, lo, hi
}

// recordLabDomainRunResult stores a non-QEC execution as a ledger event so the
// Scribe verdict and the report can cite a durable artifact.
func (s *Server) recordLabDomainResult(sessionID, domain, jobID string, result map[string]any) error {
	if s.ledger == nil {
		return nil
	}
	return s.ledger.AppendEvent(sessionID, "lab_domain_run_completed", map[string]any{
		"domain": domain, "job_id": jobID, "result": result,
	})
}

// qecRunFromLabResult folds a settled qec_memory_sim job result into a
// qec_runs row carrying the ledger job id. Missing LER/CI is invalid, never
// coerced to zero.
func qecRunFromLabResult(sessionID, campaignID string, p agents.CandidateProposal, jobID string, spec map[string]any, res map[string]any, baselineRunID string, seq int) ledger.QecRunRecord {
	fam := asString(spec["family"])
	dec := asString(spec["decoder"])
	nm := asString(spec["noise_model"])
	pp, _ := spec["p_physical"].(float64)
	rds, _ := spec["rounds"].(float64)
	shotsF, _ := res["shots"].(float64)
	shots := int64(shotsF)
	if shots <= 0 {
		shots = int64(spec["shots"].(float64))
	}
	ler, hasLER := res["ler"].(float64)
	ciLo, hasLo := res["ci_low"].(float64)
	ciHi, hasHi := res["ci_high"].(float64)
	ciLvl, hasLvl := res["ci_level"].(float64)
	if !hasLvl || math.IsNaN(ciLvl) || ciLvl <= 0 || ciLvl >= 1 {
		ciLvl = 0.95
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
	}
	errsF, hasErrs := res["logical_errors"].(float64)
	errs := int64(errsF)
	if !hasErrs && validMeas {
		errs = int64(math.Round(ler * float64(shots)))
	}
	rt, _ := res["runtime_s"].(float64)
	return ledger.QecRunRecord{
		RunID:             "qec_" + jobID,
		SessionID:         sessionID,
		CampaignID:        campaignID,
		CodeCanonicalHash: p.CodeCanonicalHash,
		CodeFamily:        fam,
		Kind:              "qec_memory_sim",
		CodeName:          asString(res["code_name"]),
		N:                 p.N,
		K:                 p.K,
		DProved:           p.DProved,
		DKind:             map[bool]string{true: "proved", false: "upper_bound"}[p.DProved > 0],
		ScheduleID:        p.ScheduleID,
		NoiseModel:        nm,
		Decoder:           dec,
		PPhysical:         pp,
		Rounds:            int(rds),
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
		JobID:             jobID,
		BaselineRunID:     baselineRunID,
		Notes:             "settled ledger job via M4 Blackboard coordinator",
	}
}
