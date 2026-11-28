package main

import (
	"path/filepath"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func TestM4KubonadReplaySubcommand(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "replay.db")
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	_, err = l.RecordQecRun(ledger.QecRunRecord{
		RunID:             "qec_replay_001",
		SessionID:         "s-replay",
		CampaignID:        "camp-replay",
		CodeCanonicalHash: "abc123",
		CodeFamily:        "weight5_bb",
		N:                 72,
		K:                 8,
		DProved:           6,
		ScheduleID:        "depth7",
		NoiseModel:        "si1000",
		Decoder:           "bplsd",
		PPhysical:         0.001,
		Rounds:            6,
		Basis:             "z",
		Seeds:             []int{7, 11},
		Shots:             10000,
		Errors:            4,
		LogicalErrorRate:  4e-4,
		ExecutionStatus:   "completed",
		MeasurementStatus: "valid",
		ScientificOutcome: "supports",
	})
	if err != nil {
		t.Fatalf("record run: %v", err)
	}
	l.Close()

	if code := runReplay([]string{"--db", dbPath, "qec_replay_001"}); code != 0 {
		t.Fatalf("expected exit 0 for valid run replay, got %d", code)
	}
	if code := runReplay([]string{"--db", dbPath, "missing_run_id"}); code != 1 {
		t.Fatalf("expected exit 1 for missing run_id, got %d", code)
	}
	if code := runReplay([]string{}); code != 2 {
		t.Fatalf("expected exit 2 for missing args, got %d", code)
	}
}
