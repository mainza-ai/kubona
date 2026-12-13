package api

// I-03: a signed frontier dossier for one session. It summarizes measured
// evidence only; external_unverified QEC runs are excluded by construction.

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func (s *Server) handleFrontierDossier(w http.ResponseWriter, r *http.Request, sessionID string) {
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "frontier dossier is GET-only", nil)
		return
	}
	sess, ok := s.authorizeKnownSession(w, r, sessionID)
	if !ok {
		return
	}
	if sess == nil {
		WriteAPIError(w, "not_found", "unknown session", nil)
		return
	}
	claims, _ := s.ledger.ListClaimRecords(sessionID, 500)
	qecRuns, _ := s.ledger.QueryQecRuns(ledger.QecRunFilter{SessionID: sessionID, Limit: 500})
	measuredRuns := make([]map[string]any, 0, len(qecRuns))
	for _, run := range qecRuns {
		if strings.EqualFold(run.ProvenanceTier, "external_unverified") {
			continue
		}
		measuredRuns = append(measuredRuns, map[string]any{
			"run_id": run.RunID, "code_family": run.CodeFamily,
			"n": run.N, "k": run.K, "d_proved": run.DProved,
			"logical_error_rate": run.LogicalErrorRate,
			"ci_low":             run.CILow, "ci_high": run.CIHigh,
			"provenance_tier": run.ProvenanceTier, "job_id": run.JobID,
		})
	}
	jobs, _ := s.jobRunner.ListJobs(sessionID, 500)
	measuredJobs := make([]map[string]any, 0, len(jobs))
	for _, j := range jobs {
		if j.Status.String() != "JOB_STATUS_COMPLETED" {
			continue
		}
		measuredJobs = append(measuredJobs, map[string]any{
			"job_id": j.ID, "job_type": j.JobType, "vendor_ref": j.VendorRef,
		})
	}
	missions, _ := s.ledger.ListMissions(sessionID)
	missionRows := make([]map[string]any, 0, len(missions))
	for _, m := range missions {
		missionRows = append(missionRows, map[string]any{
			"mission_id": m.MissionID, "domain": m.Domain, "status": m.Status,
			"checkpoint": m.Checkpoint, "measured_spend_usd": float64(m.MeasuredSpendMicro) / 1e6,
		})
	}
	dossier := map[string]any{
		"schema_version": 1,
		"session_id":     sessionID,
		"tenant_id":      sess.TenantID,
		"generated_at":   time.Now().UTC().Format(time.RFC3339),
		"claims":         claims,
		"qec_runs":       measuredRuns,
		"jobs":           measuredJobs,
		"missions":       missionRows,
		"excluded":       map[string]any{"qec_provenance": "external_unverified"},
		"evidence_basis": "ledger_measured_only",
	}
	s.signMissionReport(dossier)
	raw, err := json.Marshal(dossier)
	if err != nil {
		WriteAPIError(w, "internal", "failed to encode dossier", nil)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}
