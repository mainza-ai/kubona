package api

// A-05: advantage step intervals are extracted server-side from settled
// ledger jobs. Caller-supplied metric dicts are refused; jobs from another
// session are refused; only completed jobs with canonical results count.

import (
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/supervisor"
	"github.com/mainza-ai/kubona/core/pkg/watchdog"
)

const (
	advHWResult = `{"result_version":"experiment-result-v1","success":true,"kind":"vqe","energy":0.9,"uncertainty":0.05,"hardware":true,"hardware_job_id":"vendor-1","shots":1024,"fci_exact_energy":-1.137}`
	advCLResult = `{"result_version":"experiment-result-v1","success":true,"kind":"vqe","energy":1.5,"uncertainty":0.1,"fci_exact_energy":-1.137}`
)

func setupAdvantageDrill(t *testing.T) (*Server, *ledger.Ledger) {
	t.Helper()
	l, err := ledger.OpenLedger(t.TempDir() + "/adv.db")
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	t.Cleanup(func() { l.Close() })
	sm := session.NewManager(l)
	jr := jobs.NewRunner(l, nil, 1)
	sup := supervisor.NewSupervisor(l)
	wd := watchdog.NewTaskWatchdog(l, sup)
	srv := NewServer(l, sm, jr, sup, wd)
	for _, sid := range []string{"ses-a", "ses-b"} {
		if _, err := l.DB().Exec(`INSERT INTO sessions (id, tenant_id) VALUES (?, ?)`, sid, "lab-a"); err != nil {
			t.Fatalf("seed session %s: %v", sid, err)
		}
	}
	return srv, l
}

func insertAdvantageJob(t *testing.T, l *ledger.Ledger, id, sessionID, result string, completed bool) {
	t.Helper()
	status := "JOB_STATUS_RUNNING"
	var completedAt any
	if completed {
		status = "JOB_STATUS_COMPLETED"
		completedAt = time.Now().UTC()
	}
	if _, err := l.DB().Exec(
		`INSERT INTO jobs (id, session_id, status, job_type, params_json, result_json, created_at, completed_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, sessionID, status, "vqe_run", "{}", result, time.Now().UTC().Add(-2*time.Second), completedAt); err != nil {
		t.Fatalf("seed job %s: %v", id, err)
	}
}

func TestAdvantagePayloadRefusesCallerIntervals(t *testing.T) {
	srv, _ := setupAdvantageDrill(t)
	_, code, err := srv.resolveAdvantagePayload("ses-a", map[string]any{
		"hardware":         map[string]any{"value": 0.1, "ci_low": 0.0, "ci_high": 0.2},
		"classical_job_id": "job-cl",
	})
	if err == nil || code != 400 {
		t.Fatalf("caller-supplied intervals must be refused with 400, got code=%d err=%v", code, err)
	}
}

func TestAdvantagePayloadRequiresBothJobIDs(t *testing.T) {
	srv, _ := setupAdvantageDrill(t)
	_, code, err := srv.resolveAdvantagePayload("ses-a", map[string]any{"hardware_job_id": "job-hw"})
	if err == nil || code != 400 {
		t.Fatalf("missing classical_job_id must be 400, got code=%d err=%v", code, err)
	}
}

func TestAdvantagePayloadRefusesCrossSessionJob(t *testing.T) {
	srv, l := setupAdvantageDrill(t)
	insertAdvantageJob(t, l, "job-hw", "ses-b", advHWResult, true)
	insertAdvantageJob(t, l, "job-cl", "ses-a", advCLResult, true)
	_, code, err := srv.resolveAdvantagePayload("ses-a", map[string]any{
		"hardware_job_id": "job-hw", "classical_job_id": "job-cl",
	})
	if err == nil || code != 403 {
		t.Fatalf("cross-session job must be 403, got code=%d err=%v", code, err)
	}
}

func TestAdvantagePayloadRefusesUnsettledJob(t *testing.T) {
	srv, l := setupAdvantageDrill(t)
	insertAdvantageJob(t, l, "job-hw", "ses-a", advHWResult, false)
	insertAdvantageJob(t, l, "job-cl", "ses-a", advCLResult, true)
	_, code, err := srv.resolveAdvantagePayload("ses-a", map[string]any{
		"hardware_job_id": "job-hw", "classical_job_id": "job-cl",
	})
	if err == nil || code != 400 {
		t.Fatalf("unsettled job must be 400, got code=%d err=%v", code, err)
	}
}

func TestAdvantagePayloadExtractsLedgerIntervals(t *testing.T) {
	srv, l := setupAdvantageDrill(t)
	insertAdvantageJob(t, l, "job-hw", "ses-a", advHWResult, true)
	insertAdvantageJob(t, l, "job-cl", "ses-a", advCLResult, true)
	out, code, err := srv.resolveAdvantagePayload("ses-a", map[string]any{
		"hardware_job_id": "job-hw", "classical_job_id": "job-cl",
		"instance": map[string]any{"boundary": "certifiable"},
	})
	if err != nil || code != 200 {
		t.Fatalf("resolve: code=%d err=%v", code, err)
	}
	if out["evidence_basis"] != "ledger_jobs" {
		t.Fatalf("evidence_basis must be ledger_jobs, got %v", out["evidence_basis"])
	}
	hw, ok := out["hardware"].(*advantageMetric)
	if !ok {
		t.Fatalf("hardware metric missing: %T", out["hardware"])
	}
	if hw.Value != 0.9 || hw.CILow < 0.849999 || hw.CIHigh > 0.950001 || hw.JobID != "job-hw" || hw.CIKind != "interval" {
		t.Fatalf("hardware interval not extracted from the job: %+v", hw)
	}
	cl, _ := out["classical"].(*advantageMetric)
	if cl == nil || cl.Value != 1.5 || cl.CIKind != "interval" {
		t.Fatalf("classical interval not extracted from the job: %+v", cl)
	}
	inst, _ := out["instance"].(map[string]any)
	if inst["boundary"] != "certifiable" || inst["direction"] != "lower" {
		t.Fatalf("instance metadata not preserved/defaulted: %v", inst)
	}
}
