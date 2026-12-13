package api

// A-05: advantage mission steps certified caller-supplied intervals as
// measured. The payload carried `hardware`/`classical` metric dicts straight
// to the bridge, which marked them measured:true. Intervals are evidence and
// must come from settled ledger jobs in the same session, extracted
// server-side; raw numbers are refused.

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/experimentresult"
	pb "github.com/mainza-ai/kubona/core/proto"
)

// advantageMetric is one server-extracted challenger interval.
type advantageMetric struct {
	Value       float64 `json:"value"`
	CILow       float64 `json:"ci_low"`
	CIHigh      float64 `json:"ci_high"`
	WallSeconds float64 `json:"wall_seconds"`
	CostUSD     float64 `json:"cost_usd"`
	Backend     string  `json:"backend"`
	JobID       string  `json:"job_id"`
	CIKind      string  `json:"ci_kind"` // "interval" | "point"
	Quantity    string  `json:"quantity"`
	Shots       int     `json:"shots,omitempty"`
}

// measuredAdvantageJob turns one settled ledger job into a certifiable
// interval. Status codes: 400 for unusable jobs/values, 403 for a job owned
// by another session, 500 for missing infrastructure.
func (s *Server) measuredAdvantageJob(sessionID, jobID string) (*advantageMetric, int, error) {
	if s.jobRunner == nil {
		return nil, http.StatusInternalServerError, errors.New("job runner unavailable: cannot verify advantage evidence")
	}
	job, err := s.jobRunner.GetJob(jobID)
	if err != nil || job == nil {
		return nil, http.StatusBadRequest, fmt.Errorf("evidence job %q not found", jobID)
	}
	if job.SessionID != sessionID {
		return nil, http.StatusForbidden, fmt.Errorf("evidence job %q belongs to a different session", jobID)
	}
	if job.Status != pb.JobStatus_JOB_STATUS_COMPLETED {
		return nil, http.StatusBadRequest, fmt.Errorf("evidence job %q is not completed (status=%s)", jobID, job.Status.String())
	}
	res, derr := experimentresult.Decode(job.JobType, job.ResultJSON)
	if derr != nil {
		return nil, http.StatusBadRequest, fmt.Errorf("evidence job %q result is not a canonical measured result: %v", jobID, derr)
	}
	var value *float64
	quantity := ""
	switch {
	case res.Energy != nil:
		value, quantity = res.Energy, "energy"
	case res.LER != nil:
		value, quantity = res.LER, "logical_error_rate"
	case res.MeasuredCut != nil:
		value, quantity = res.MeasuredCut, "cut_value"
	case res.FOM != nil:
		value, quantity = res.FOM, "figure_of_merit"
	}
	if value == nil {
		return nil, http.StatusBadRequest, fmt.Errorf("evidence job %q carries no measured scalar", jobID)
	}
	unc := 0.0
	if res.Uncertainty != nil && *res.Uncertainty > 0 {
		unc = *res.Uncertainty
	}
	kind := "point"
	if unc > 0 {
		kind = "interval"
	}
	hardware := res.HardwareJobID != "" || (res.Hardware != nil && *res.Hardware)
	if hardware && kind != "interval" {
		return nil, http.StatusBadRequest, fmt.Errorf("hardware job %q has no uncertainty: an interval is required to certify advantage", jobID)
	}
	wall := 0.0
	if job.CompletedAt != nil {
		wall = job.CompletedAt.Sub(job.CreatedAt).Seconds()
	}
	if wall <= 0 {
		return nil, http.StatusBadRequest, fmt.Errorf("evidence job %q has no measurable wall time", jobID)
	}
	backend := "local:" + job.JobType
	if res.HardwareJobID != "" {
		backend = "hardware:" + res.HardwareJobID
	}
	shots := 0
	if res.Shots != nil {
		shots = *res.Shots
	}
	return &advantageMetric{
		Value:       *value,
		CILow:       *value - unc,
		CIHigh:      *value + unc,
		WallSeconds: wall,
		CostUSD:     job.ReservedAmount,
		Backend:     backend,
		JobID:       jobID,
		CIKind:      kind,
		Quantity:    quantity,
		Shots:       shots,
	}, http.StatusOK, nil
}

// advantageHTTPError maps a resolver status to the API error code.
func advantageHTTPError(code int) string {
	switch code {
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusBadRequest:
		return "bad_request"
	default:
		return "internal"
	}
}

// resolveAdvantagePayload replaces any caller-supplied intervals with values
// extracted from settled ledger jobs. It returns the payload to forward.
func (s *Server) resolveAdvantagePayload(sessionID string, payload map[string]any) (map[string]any, int, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	for _, k := range []string{"hardware", "classical"} {
		if _, has := payload[k]; has {
			return nil, http.StatusBadRequest, fmt.Errorf("%s intervals are not accepted from the caller: supply %s_job_id naming a settled ledger job", k, k)
		}
	}
	hwID, _ := payload["hardware_job_id"].(string)
	clID, _ := payload["classical_job_id"].(string)
	if strings.TrimSpace(hwID) == "" || strings.TrimSpace(clID) == "" {
		return nil, http.StatusBadRequest, errors.New("advantage steps require hardware_job_id and classical_job_id naming settled ledger jobs")
	}
	hw, code, err := s.measuredAdvantageJob(sessionID, strings.TrimSpace(hwID))
	if err != nil {
		return nil, code, err
	}
	cl, code, err := s.measuredAdvantageJob(sessionID, strings.TrimSpace(clID))
	if err != nil {
		return nil, code, err
	}
	if hw.Quantity != cl.Quantity {
		return nil, http.StatusBadRequest, fmt.Errorf("challenger quantities differ (hardware %s vs classical %s): one metric must be certified", hw.Quantity, cl.Quantity)
	}
	out := make(map[string]any, len(payload)+3)
	for k, v := range payload {
		out[k] = v
	}
	out["hardware"] = hw
	out["classical"] = cl
	out["evidence_basis"] = "ledger_jobs"
	inst, _ := out["instance"].(map[string]any)
	if inst == nil {
		inst = map[string]any{}
	}
	if _, ok := inst["instance_id"]; !ok {
		inst["instance_id"] = "mission-" + hw.JobID
	}
	if _, ok := inst["metric"]; !ok {
		inst["metric"] = hw.Quantity
	}
	if _, ok := inst["direction"]; !ok {
		inst["direction"] = "lower"
	}
	if _, ok := inst["boundary"]; !ok {
		inst["boundary"] = "unclassified"
	}
	if _, ok := inst["circuit_hash"]; !ok {
		inst["circuit_hash"] = "ledger-job:" + hw.JobID
	}
	if _, ok := inst["backend"]; !ok {
		inst["backend"] = hw.Backend
	}
	if _, ok := inst["assumptions"]; !ok {
		inst["assumptions"] = []string{"intervals extracted from settled ledger jobs"}
	}
	out["instance"] = inst
	return out, http.StatusOK, nil
}
