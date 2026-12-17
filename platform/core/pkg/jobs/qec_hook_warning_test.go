package jobs

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
	pb "github.com/mainza-ai/kubona/core/proto"
)

func TestEnrichQecHookWarningLinksProvedDistance(t *testing.T) {
	l, err := ledger.OpenLedger(filepath.Join(t.TempDir(), "hook.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, err := l.RecordQecRun(ledger.QecRunRecord{
		RunID: "qec_dist", SessionID: "sess-hook", CodeCanonicalHash: "hash-bb72",
		CodeFamily: "bb", N: 72, K: 12, DProved: 6, Seeds: []int{7}, Shots: 0,
		ExecutionStatus: "completed", MeasurementStatus: "valid", ProvenanceTier: "server_measured",
	}); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(l, nil, 1)
	j := &Job{ID: "job-mem", SessionID: "sess-hook", JobType: "qec_memory_sim", Status: pb.JobStatus_JOB_STATUS_RUNNING, ParamsJSON: json.RawMessage(`{}`)}
	raw, _ := json.Marshal(map[string]any{
		"result_version": "experiment-result-v1", "success": true, "kind": "qec_memory_sim",
		"measured": true, "shots": 200, "ler": 0.025, "ci_low": 0.01, "ci_high": 0.05,
		"d_circ": 5, "code_canonical_hash": "hash-bb72", "code_family": "bb", "n": 72, "k": 12,
		"dem_proximity": map[string]any{"hook_error_fraction": 0.936299},
	})
	enriched := r.enrichQecHookWarning(j, raw)
	var res map[string]any
	if err := json.Unmarshal(enriched, &res); err != nil {
		t.Fatal(err)
	}
	if int(res["linked_d_proved"].(float64)) != 6 {
		t.Fatalf("linked_d_proved = %v, want 6 (%s)", res["linked_d_proved"], enriched)
	}
	warn, _ := res["hook_error_warning"].(string)
	if warn == "" || !containsAll(warn, "d_circ=5", "d_proved=6", "Campaign B") {
		t.Fatalf("hook_error_warning = %q", warn)
	}
}

func TestRecordSettledQecRunStoresNullMetricsAndRuntimeFallback(t *testing.T) {
	l, err := ledger.OpenLedger(filepath.Join(t.TempDir(), "dist.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	r := NewRunner(l, nil, 1)
	created := time.Now().UTC().Add(-120 * time.Millisecond)
	completed := time.Now().UTC()
	j := &Job{
		ID: "job-dist", SessionID: "sess-dist", JobType: "qec_distance", Status: pb.JobStatus_JOB_STATUS_COMPLETED,
		ParamsJSON: json.RawMessage(`{}`), CreatedAt: created, CompletedAt: &completed,
		ResultJSON: json.RawMessage(`{"result_version":"experiment-result-v1","success":true,"kind":"qec_distance","code_family":"bb","n":72,"k":12,"d":6,"d_kind":"proved","measured":false,"shots":0,"code_name":"bb72"}`),
	}
	r.recordSettledQecRun(j)
	run, err := l.GetQecRun("qec_job-dist")
	if err != nil {
		t.Fatal(err)
	}
	if run.Shots != 0 {
		t.Fatalf("shots = %d, want 0", run.Shots)
	}
	if run.RuntimeS <= 0 {
		t.Fatalf("runtime_s fallback missing: %v", run.RuntimeS)
	}
	wire, _ := json.Marshal(run)
	var m map[string]any
	_ = json.Unmarshal(wire, &m)
	if m["logical_error_rate"] != nil || m["ci_low"] != nil || m["ci_high"] != nil {
		t.Fatalf("distance run must marshal null LER/CI: %s", wire)
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		found := false
		for i := 0; i+len(p) <= len(s); i++ {
			if s[i:i+len(p)] == p {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
