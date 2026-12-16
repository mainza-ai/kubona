package api

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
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

// deriveDeterministicSeed returns a reproducible positive 31-bit integer seed
// uniquely bound to (sessionID, missionID, stepIndex) so omitted seeds never
// collapse onto a hardcoded constant (AUD-11).
func deriveDeterministicSeed(sessionID, missionID string, stepIndex int) int {
	sum := kcrypto.HashSHA256([]byte(fmt.Sprintf("kubona-seed|%s|%s|%d", sessionID, missionID, stepIndex)))
	v := int(binary.BigEndian.Uint32(sum[:4]) & 0x7fffffff)
	if v == 0 {
		return 1
	}
	return v
}

// canonicalMissionSpecKey hashes the normalized JSON encoding of a mission step
// spec (excluding transient "_" metadata keys) so duplicate dispatches are detected.
func canonicalMissionSpecKey(spec map[string]any) string {
	clean := make(map[string]any, len(spec))
	for k, v := range spec {
		if strings.HasPrefix(k, "_") {
			continue
		}
		clean[k] = v
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return ""
	}
	sum := kcrypto.HashSHA256(raw)
	return hex.EncodeToString(sum[:16])
}

func missionFloat(m map[string]any, keys ...string) (float64, bool) {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if f, okF := asFloatVal(v); okF {
				return f, true
			}
		}
	}
	return 0, false
}

// adaptMissionSpecForStep inspects completed prior mission steps and adapts
// shots, ansatz/layers, physical error rate, distance, and derived seed so an
// autonomous mission progresses rationally instead of repeating identical runs
// (AUD-11, AUD-17).
func adaptMissionSpecForStep(
	sessionID, missionID, domain string,
	stepIndex int,
	priorSteps []ledger.MissionStepRow,
	payload map[string]any,
) (map[string]any, string, string) {
	spec := missionSpecForStep(domain, payload)
	kind, _ := spec["kind"].(string)
	kind = strings.ToLower(strings.TrimSpace(kind))
	_, callerPinnedSeed := payload["seed"]

	seenKeys := map[string]bool{}
	seenP := map[string]bool{}
	seenDist := map[int]bool{}
	var lastEv map[string]any
	maxPriorShots := 0.0
	maxPriorLayers := 0.0

	for _, st := range priorSteps {
		if st.Status != "completed" || len(st.Evidence) == 0 {
			continue
		}
		var ev map[string]any
		if json.Unmarshal(st.Evidence, &ev) != nil || ev == nil {
			continue
		}
		if ek, _ := ev["experiment_key"].(string); ek != "" {
			seenKeys[ek] = true
		}
		if sh, ok := missionFloat(ev, "shots"); ok && sh > maxPriorShots {
			maxPriorShots = sh
		}
		if ly, ok := missionFloat(ev, "layers"); ok && ly > maxPriorLayers {
			maxPriorLayers = ly
		}
		if p, ok := missionFloat(ev, "physical_error_rate", "p_physical"); ok && p > 0 {
			seenP[fmt.Sprintf("%.6g", p)] = true
		}
		if d, ok := missionFloat(ev, "distance", "d"); ok && d > 0 {
			seenDist[int(math.Round(d))] = true
		}
		lastEv = ev
	}

	adaptNote := ""
	if lastEv != nil && stepIndex > 1 {
		switch kind {
		case "vqe", "pes", "qaoa", "spin_chain":
			curShots, hasShots := missionFloat(spec, "shots")
			if !hasShots || curShots <= 0 {
				curShots = 2048
			}
			if maxPriorShots > curShots {
				curShots = maxPriorShots
			}
			ci95, hasCI := missionFloat(lastEv, "ci95_mha")
			deltaMha, hasDelta := missionFloat(lastEv, "delta_mha")
			claimable, _ := lastEv["claimable"].(bool)

			shotLadder := []float64{2048, 8192, 32768, 65536, 100000}
			nextShots := 0.0
			for _, rung := range shotLadder {
				if rung > curShots {
					nextShots = rung
					break
				}
			}

			if (hasCI && ci95 > 1.6 && nextShots > 0) || (!claimable && nextShots > 0 && curShots < 32768) {
				spec["shots"] = nextShots
				adaptNote = fmt.Sprintf("shot_escalation:%.0f->%.0f", curShots, nextShots)
			} else if hasDelta && deltaMha > 1.6 {
				// Ansatz/optimizer refinement when shots are already high or variance is small.
				curLayers, hasL := missionFloat(spec, "layers")
				if !hasL || curLayers < 1 {
					curLayers = 2
				}
				if maxPriorLayers > curLayers {
					curLayers = maxPriorLayers
				}
				if curLayers < 4 {
					spec["layers"] = curLayers + 1
					adaptNote = fmt.Sprintf("ansatz_depth_upgrade:layers=%.0f", curLayers+1)
				} else if nextShots > 0 {
					spec["shots"] = nextShots
					adaptNote = fmt.Sprintf("high_precision_shots:%.0f", nextShots)
				}
				if kind == "vqe" {
					mol := strings.ToUpper(strings.TrimSpace(fmtVal(spec["molecule"])))
					curAns := strings.ToLower(strings.TrimSpace(fmtVal(spec["ansatz"])))
					if mol == "H2" && (curAns == "" || curAns == "hea" || curAns == "ryrz") {
						spec["ansatz"] = "givens"
						adaptNote = "ansatz_upgrade:givens"
					}
					if mi, ok := missionFloat(spec, "max_iterations"); !ok || mi < 200 {
						spec["max_iterations"] = 200.0
					}
				}
			} else if nextShots > 0 {
				spec["shots"] = nextShots
				adaptNote = fmt.Sprintf("verification_replication:shots=%.0f", nextShots)
			} else {
				adaptNote = "independent_seed_replication"
			}
		case "qec_memory_sim":
			pLadder := []float64{0.001, 0.003, 0.005, 0.008, 0.01}
			pickedP := false
			for _, p := range pLadder {
				if !seenP[fmt.Sprintf("%.6g", p)] {
					spec["physical_error_rate"] = p
					spec["p_physical"] = p
					adaptNote = fmt.Sprintf("qec_threshold_sweep:p=%g", p)
					pickedP = true
					break
				}
			}
			if !pickedP {
				curShots, _ := missionFloat(spec, "shots")
				if maxPriorShots > curShots {
					curShots = maxPriorShots
				}
				if curShots < 8000 {
					spec["shots"] = math.Min(8000, math.Max(2000, curShots*2))
					adaptNote = fmt.Sprintf("qec_shot_escalation:%.0f", spec["shots"])
				}
			}
		case "qec_code_eval", "qec_distance":
			for _, d := range []int{3, 5, 7} {
				if !seenDist[d] {
					spec["distance"] = float64(d)
					adaptNote = fmt.Sprintf("qec_distance_sweep:d=%d", d)
					break
				}
			}
		}
	}

	if !callerPinnedSeed {
		spec["seed"] = float64(deriveDeterministicSeed(sessionID, missionID, stepIndex))
	}
	expKey := canonicalMissionSpecKey(spec)
	// Guarantee we never re-dispatch an identical (spec, seed) key in the same mission.
	for attempt := 1; seenKeys[expKey] && attempt <= 16; attempt++ {
		spec["seed"] = float64(deriveDeterministicSeed(sessionID, missionID, stepIndex+attempt*97))
		expKey = canonicalMissionSpecKey(spec)
		if adaptNote == "" {
			adaptNote = "deduped_seed_advance"
		}
	}
	return spec, adaptNote, expKey
}

// extractSessionMLRecords compiles settled session qec_runs and jobs into
// labeled tabular feature records compatible with kubona.ml.datasets so `ml`
// missions can train & cross-validate real advisory surrogate predictors
// without manual CSV uploads (AUD-19).
func (s *Server) extractSessionMLRecords(sessionID, tenantID string) []any {
	if s == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		tenant = "default"
	}
	out := make([]any, 0, 32)
	if s.ledger != nil {
		if qecRuns, err := s.ledger.QueryQecRuns(ledger.QecRunFilter{SessionID: sessionID, Limit: 64}); err == nil {
			for _, qr := range qecRuns {
				status := "completed"
				if qr.MeasurementStatus != "valid" || qr.ExecutionStatus != "completed" {
					status = "failed"
				}
				out = append(out, map[string]any{
					"record_id":           qr.RunID,
					"tenant_id":           tenant,
					"kind":                "qec_memory_sim",
					"code_family":         qr.CodeFamily,
					"n_qubits":            math.Max(2, float64(qr.N)),
					"depth":               math.Max(1, float64(qr.Rounds)),
					"shots":               math.Max(1, float64(qr.Shots)),
					"physical_error_rate": qr.PPhysical,
					"budget_usd":          qr.CostUSD,
					"backend":             "stim-local",
					"hardware":            false,
					"status":              status,
					"created_at":          qr.CreatedAt,
				})
			}
		}
	}
	if s.jobRunner != nil {
		if allJobs, err := s.jobRunner.ListAllSessionJobs(sessionID); err == nil {
			for _, j := range allJobs {
				if j == nil || j.JobType == "mission_step" {
					continue
				}
				var res, params map[string]any
				_ = json.Unmarshal(j.ResultJSON, &res)
				_ = json.Unmarshal(j.ParamsJSON, &params)
				status := "completed"
				if j.Status == pb.JobStatus_JOB_STATUS_FAILED || j.Status == pb.JobStatus_JOB_STATUS_CANCELLED {
					status = "failed"
				} else if res != nil {
					if cl, ok := res["claimable"].(bool); ok && !cl {
						status = "contested"
					}
				}
				nq := 4.0
				if v, ok := missionFloat(res, "qubit_count", "n", "n_sites"); ok && v > 0 {
					nq = v
				}
				depth := 4.0
				if v, ok := missionFloat(res, "ansatz_depth", "layers", "rounds"); ok && v > 0 {
					depth = v
				}
				shots := 1024.0
				if v, ok := missionFloat(res, "shots"); ok && v > 0 {
					shots = v
				} else if v, ok := missionFloat(params, "shots"); ok && v > 0 {
					shots = v
				}
				pErr := 0.003
				if v, ok := missionFloat(res, "p_physical", "physical_error_rate"); ok && v > 0 {
					pErr = v
				}
				hw, _ := res["hardware"].(bool)
				backend := fmtVal(res["backend"])
				if backend == "" {
					backend = "local_simulator"
				}
				out = append(out, map[string]any{
					"record_id":           j.ID,
					"tenant_id":           tenant,
					"kind":                j.JobType,
					"n_qubits":            nq,
					"depth":               depth,
					"shots":               shots,
					"physical_error_rate": pErr,
					"budget_usd":          j.ReservedAmount,
					"backend":             backend,
					"hardware":            hw,
					"status":              status,
					"created_at":          j.CreatedAt.UTC().Format(time.RFC3339),
				})
			}
		}
	}
	return out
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
	case "mission_step":
		if sum, _ := result["summary"].(string); strings.TrimSpace(sum) != "" {
			return strings.TrimSpace(sum)
		}
		// Format structured ML / math / advantage mission_step outputs instead of generic text (BRW-03).
		stage, _ := result["stage"].(string)
		if stage == "" {
			stage, _ = result["action"].(string)
		}
		if metrics, ok := result["metrics"].(map[string]any); ok && len(metrics) > 0 {
			parts := make([]string, 0, 4)
			for _, k := range []string{"brier_score", "brier", "ece", "accuracy", "auc", "f1", "sample_count", "n_samples", "n_train", "n_eval"} {
				if v, exists := metrics[k]; exists && v != nil {
					if f, ok := v.(float64); ok {
						parts = append(parts, fmt.Sprintf("%s=%.4f", k, f))
					} else {
						parts = append(parts, fmt.Sprintf("%s=%v", k, v))
					}
				}
			}
			if len(parts) > 0 {
				prefix := "ML step"
				if stage != "" {
					prefix = fmt.Sprintf("ML %s", stage)
				}
				return fmt.Sprintf("%s: %s", prefix, strings.Join(parts, ", "))
			}
		}
		parts := make([]string, 0, 5)
		for _, k := range []string{"sample_count", "n_samples", "train_count", "eval_count", "brier_score", "ece", "accuracy", "model_id", "artifact_id"} {
			if v, exists := result[k]; exists && v != nil && fmt.Sprintf("%v", v) != "" {
				if f, ok := v.(float64); ok && (k == "brier_score" || k == "ece" || k == "accuracy") {
					parts = append(parts, fmt.Sprintf("%s=%.4f", k, f))
				} else {
					parts = append(parts, fmt.Sprintf("%s=%v", k, v))
				}
			}
		}
		if len(parts) > 0 {
			prefix := "mission_step"
			if stage != "" {
				prefix = fmt.Sprintf("stage %s", stage)
			}
			return fmt.Sprintf("%s completed (%s)", prefix, strings.Join(parts, ", "))
		}
		if stage != "" {
			return fmt.Sprintf("mission_step (%s) completed", stage)
		}
		return fmt.Sprintf("%s job completed", jobType)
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
		"stage", "sample_count", "n_samples", "train_count", "eval_count",
		"brier_score", "ece", "accuracy", "model_id", "metrics",
		"adaptation_note", "experiment_key",
	} {
		if v, ok := result[key]; ok {
			ev[key] = v
		}
	}
	if raw, err := json.Marshal(result); err == nil {
		sum := kcrypto.HashSHA256(raw)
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
		var priorSteps []ledger.MissionStepRow
		if s.ledger != nil {
			if rows, lerr := s.ledger.ListMissionSteps(missionID); lerr == nil {
				priorSteps = rows
			}
		}
		var adaptNote, expKey string
		spec, adaptNote, expKey = adaptMissionSpecForStep(sessionID, missionID, domain, stepIndex, priorSteps, payload)
		if raw, ok := spec["kind"].(string); ok {
			kind = strings.ToLower(strings.TrimSpace(raw))
		}
		if adaptNote != "" {
			spec["_adaptation_note"] = adaptNote
		}
		if expKey != "" {
			spec["_experiment_key"] = expKey
		}
	case "math", "ml", "advantage":
		jobType = "mission_step"
		kind = "mission_step"
		stepPayload := make(map[string]any, len(payload)+2)
		for k, v := range payload {
			stepPayload[k] = v
		}
		// AUD-19: For ml missions where caller did not supply >=4 labeled records,
		// automatically compile settled session qec_runs and jobs into ML dataset
		// rows so the real advisory predictor trains & cross-validates out-of-the-box.
		if domain == "ml" {
			existingRecs, _ := stepPayload["records"].([]any)
			if len(existingRecs) < 4 {
				if extracted := s.extractSessionMLRecords(sessionID, tenantID); len(extracted) >= 4 {
					stepPayload["records"] = extracted
				}
			}
		}
		spec = map[string]any{
			"kind":       "mission_step",
			"mission_id": missionID,
			"domain":     domain,
			"objective":  objective,
			"step_index": stepIndex,
			"tenant_id":  tenantID,
			"payload":    stepPayload,
		}
		if v, ok := payload["budget_usd"].(float64); ok && v > 0 && v <= 5.0 {
			spec["max_cost_usd"] = v
		} else {
			spec["max_cost_usd"] = 1.0
		}
	default:
		return nil, false
	}
	adaptNote, _ := spec["_adaptation_note"].(string)
	expKey, _ := spec["_experiment_key"].(string)
	delete(spec, "_adaptation_note")
	delete(spec, "_experiment_key")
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
	if outcome.Evidence != nil {
		if expKey != "" {
			outcome.Evidence["experiment_key"] = expKey
		}
		if adaptNote != "" {
			outcome.Evidence["adaptation_note"] = adaptNote
		}
		if sh, ok := spec["shots"]; ok && outcome.Evidence["shots"] == nil {
			outcome.Evidence["shots"] = sh
		}
		if sd, ok := spec["seed"]; ok && outcome.Evidence["seed"] == nil {
			outcome.Evidence["seed"] = sd
		}
	}
	if adaptNote != "" {
		outcome.FoldedCard["adaptation_note"] = adaptNote
	}
	if expKey != "" {
		outcome.FoldedCard["experiment_key"] = expKey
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
