package ledger

import (
	"path/filepath"
	"testing"
)

func TestRepairIncomparableQecOutcomes(t *testing.T) {
	l, err := OpenLedger(filepath.Join(t.TempDir(), "repair.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	if _, err := l.RecordQecRun(QecRunRecord{
		RunID: "qec_dist", SessionID: "sess-repair", CodeCanonicalHash: "hash-bb72",
		CodeFamily: "bb", N: 72, K: 12, DProved: 6, Seeds: []int{7}, Shots: 0,
		ExecutionStatus: "completed", MeasurementStatus: "valid",
		ScientificOutcome: "not-assessed", ProvenanceTier: "server_measured",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.RecordQecRun(QecRunRecord{
		RunID: "qec_mem_bad", SessionID: "sess-repair", CodeCanonicalHash: "hash-bb72",
		CodeFamily: "bb", N: 72, K: 12, DProved: 6, Seeds: []int{7}, Shots: 200, Errors: 5,
		LogicalErrorRate: 0.025, CILow: 0.010725, CIHigh: 0.057178, CILevel: 0.95,
		NoiseModel: "si1000_0.003", Decoder: "bposd", PPhysical: 0.003, Rounds: 2,
		ExecutionStatus: "completed", MeasurementStatus: "valid",
		ScientificOutcome: "contradicts", ProvenanceTier: "server_measured",
		BaselineRunID: "qec_dist",
	}); err != nil {
		t.Fatal(err)
	}

	plan, err := l.RepairIncomparableQecOutcomes(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan) != 1 || plan[0].RunID != "qec_mem_bad" || plan[0].Reason != "baseline_non_measured" {
		t.Fatalf("unexpected repair plan: %+v", plan)
	}
	before, err := l.GetQecRun("qec_mem_bad")
	if err != nil {
		t.Fatal(err)
	}
	if before.BaselineRunID != "qec_dist" || before.ScientificOutcome != "contradicts" {
		t.Fatalf("dry run mutated row: %+v", before)
	}

	applied, err := l.RepairIncomparableQecOutcomes(true)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != 1 {
		t.Fatalf("applied repairs = %d, want 1", len(applied))
	}
	after, err := l.GetQecRun("qec_mem_bad")
	if err != nil {
		t.Fatal(err)
	}
	if after.BaselineRunID != "" || after.ScientificOutcome != "not-assessed" {
		t.Fatalf("row not repaired: baseline=%q outcome=%q", after.BaselineRunID, after.ScientificOutcome)
	}
	again, err := l.RepairIncomparableQecOutcomes(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != 0 {
		t.Fatalf("repair not idempotent: %+v", again)
	}
}

func TestRepairIncomparableQecOutcomesKeepsCompatibleMeasuredBaseline(t *testing.T) {
	l, err := OpenLedger(filepath.Join(t.TempDir(), "repair2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()

	if _, err := l.RecordQecRun(QecRunRecord{
		RunID: "qec_base", SessionID: "sess-repair2", CodeCanonicalHash: "hash-bb72",
		CodeFamily: "bb", N: 72, K: 12, Seeds: []int{7}, Shots: 200, Errors: 10,
		LogicalErrorRate: 0.05, CILow: 0.04, CIHigh: 0.07, CILevel: 0.95,
		NoiseModel: "si1000_0.003", Decoder: "bposd", PPhysical: 0.003, Rounds: 2,
		ExecutionStatus: "completed", MeasurementStatus: "valid",
		ScientificOutcome: "not-assessed", ProvenanceTier: "server_measured",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.RecordQecRun(QecRunRecord{
		RunID: "qec_val", SessionID: "sess-repair2", CodeCanonicalHash: "hash-bb72",
		CodeFamily: "bb", N: 72, K: 12, Seeds: []int{7}, Shots: 200, Errors: 5,
		LogicalErrorRate: 0.025, CILow: 0.010, CIHigh: 0.050, CILevel: 0.95,
		NoiseModel: "si1000_0.003", Decoder: "bposd", PPhysical: 0.003, Rounds: 2,
		ExecutionStatus: "completed", MeasurementStatus: "valid",
		ScientificOutcome: "supports", ProvenanceTier: "server_measured",
		BaselineRunID: "qec_base",
	}); err != nil {
		t.Fatal(err)
	}
	plan, err := l.RepairIncomparableQecOutcomes(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan) != 0 {
		t.Fatalf("compatible measured baseline unexpectedly flagged: %+v", plan)
	}
}
