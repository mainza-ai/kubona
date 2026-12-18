package jobs

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
	pb "github.com/mainza-ai/kubona/core/proto"
)

func recordTestQecJob(t *testing.T, r *Runner, l *ledger.Ledger, jobID, sessionID, jobType string, result map[string]any) *ledger.QecRunRecord {
	t.Helper()
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	j := &Job{
		ID: jobID, SessionID: sessionID, JobType: jobType,
		Status: pb.JobStatus_JOB_STATUS_COMPLETED, ParamsJSON: json.RawMessage(`{}`),
		ResultJSON: raw,
	}
	r.recordSettledQecRun(j)
	run, err := l.GetQecRun("qec_" + jobID)
	if err != nil {
		t.Fatalf("get recorded run qec_%s: %v", jobID, err)
	}
	return run
}

func TestRecordSettledQecRunDoesNotUseDistanceProofAsMemoryBaseline(t *testing.T) {
	l, err := ledger.OpenLedger(filepath.Join(t.TempDir(), "baseline.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	r := NewRunner(l, nil, 1)

	recordTestQecJob(t, r, l, "job-dist", "sess-qec", "qec_distance", map[string]any{
		"result_version": "experiment-result-v1", "success": true, "kind": "qec_distance",
		"code_canonical_hash": "hash-bb72", "code_family": "bb", "n": 72, "k": 12,
		"d": 6, "d_kind": "proved", "measured": false, "shots": 0, "code_name": "bb72",
	})
	mem := recordTestQecJob(t, r, l, "job-mem", "sess-qec", "qec_memory_sim", map[string]any{
		"result_version": "experiment-result-v1", "success": true, "kind": "qec_memory_sim",
		"measured": true, "code_canonical_hash": "hash-bb72", "code_family": "bb",
		"n": 72, "k": 12, "shots": 200, "errors": 5, "ler": 0.025,
		"ci_low": 0.010725, "ci_high": 0.057178, "ci_level": 0.95,
		"ci99_low": 0.008388, "ci99_high": 0.072115,
		"d_circ": 5, "decoder": "bposd", "seed": 7, "rounds": 2,
		"noise": map[string]any{"name": "si1000_0.003", "p_2q": 0.003},
	})
	if mem.DProved != 6 {
		t.Fatalf("d_proved = %d, want inherited 6", mem.DProved)
	}
	if mem.BaselineRunID != "" {
		t.Fatalf("distance proof must not become memory baseline: baseline_run_id=%q", mem.BaselineRunID)
	}
	if mem.ScientificOutcome != "not-assessed" {
		t.Fatalf("scientific_outcome = %q, want not-assessed", mem.ScientificOutcome)
	}
	if mem.CILow != 0.010725 || mem.CIHigh != 0.057178 || mem.CILevel != 0.95 {
		t.Fatalf("primary 95%% CI not stored: low=%v high=%v level=%v", mem.CILow, mem.CIHigh, mem.CILevel)
	}
}

func TestRecordSettledQecRunLinksCompatibleMeasuredBaseline(t *testing.T) {
	l, err := ledger.OpenLedger(filepath.Join(t.TempDir(), "baseline2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	r := NewRunner(l, nil, 1)

	recordTestQecJob(t, r, l, "job-mem-a", "sess-qec2", "qec_memory_sim", map[string]any{
		"result_version": "experiment-result-v1", "success": true, "kind": "qec_memory_sim",
		"measured": true, "code_canonical_hash": "hash-bb72", "code_family": "bb",
		"n": 72, "k": 12, "shots": 200, "errors": 10, "ler": 0.05,
		"ci_low": 0.04, "ci_high": 0.07, "ci_level": 0.95,
		"d_circ": 5, "decoder": "bposd", "seed": 7, "rounds": 2,
		"noise": map[string]any{"name": "si1000_0.003", "p_2q": 0.003},
	})
	second := recordTestQecJob(t, r, l, "job-mem-b", "sess-qec2", "qec_memory_sim", map[string]any{
		"result_version": "experiment-result-v1", "success": true, "kind": "qec_memory_sim",
		"measured": true, "code_canonical_hash": "hash-bb72", "code_family": "bb",
		"n": 72, "k": 12, "shots": 200, "errors": 5, "ler": 0.025,
		"ci_low": 0.005, "ci_high": 0.035, "ci_level": 0.95,
		"d_circ": 5, "decoder": "bposd", "seed": 7, "rounds": 2,
		"noise": map[string]any{"name": "si1000_0.003", "p_2q": 0.003},
	})
	if second.BaselineRunID != "qec_job-mem-a" {
		t.Fatalf("baseline_run_id = %q, want qec_job-mem-a", second.BaselineRunID)
	}
	if second.ScientificOutcome != "supports" {
		t.Fatalf("scientific_outcome = %q, want supports", second.ScientificOutcome)
	}
}
