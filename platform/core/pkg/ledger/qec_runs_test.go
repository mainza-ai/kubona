package ledger

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"os"
	"path/filepath"
	"testing"
)

func TestQecRunsHaveWeTried50QueryBenchmarkAnd3AxisStatus(t *testing.T) {
	dir := t.TempDir()
	l, err := OpenLedger(filepath.Join(dir, "m1_qec_runs.db"))
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	defer l.Close()

	// Seed 50 labeled runs: 25 completed/valid/supports, 15 completed/valid/contradicts (negative result),
	// 10 failed-to-execute/invalid/not-assessed (infrastructure crash).
	var queries []HaveWeTriedQuery
	for i := 0; i < 50; i++ {
		execStatus := "completed"
		measStatus := "valid"
		sciOutcome := "supports"
		notes := fmt.Sprintf("clean bb code run %d", i)
		if i >= 25 && i < 40 {
			sciOutcome = "contradicts"
			notes = fmt.Sprintf("negative result: worse than surface baseline at idx %d", i)
		} else if i >= 40 {
			execStatus = "failed-to-execute"
			measStatus = "invalid"
			sciOutcome = "not-assessed"
			notes = fmt.Sprintf("OOM crash during sinter worker idx %d", i)
		}
		codeHash := fmt.Sprintf("canon_hash_%02d", i)
		p := 0.001 * float64(1+(i%5))
		rec, err := l.RecordQecRun(QecRunRecord{
			RunID:             fmt.Sprintf("run_%03d", i),
			CampaignID:        "camp_m1",
			CodeCanonicalHash: codeHash,
			CodeFamily:        "bb_w5",
			N:                 144,
			K:                 12,
			DProved:           12,
			ScheduleID:        "depth8_v1",
			NoiseModel:        "si1000",
			NoiseParamsJSON:   `{"p_2q":0.001}`,
			Decoder:           "bposd",
			DecoderParamsJSON: `{"osd_order":10}`,
			PPhysical:         p,
			Rounds:            6,
			Basis:             "z",
			Seeds:             []int{7 + i},
			Shots:             10000,
			Errors:            12,
			LogicalErrorRate:  0.0012,
			CILow:             0.0007,
			CIHigh:            0.0020,
			ExecutionStatus:   execStatus,
			MeasurementStatus: measStatus,
			ScientificOutcome: sciOutcome,
			Notes:             notes,
		})
		if err != nil {
			t.Fatalf("record run %d: %v", i, err)
		}
		if rec.ExperimentKey == "" {
			t.Fatalf("expected non-empty experiment_key on run %d", i)
		}
		queries = append(queries, HaveWeTriedQuery{
			CampaignID:        "camp_m1",
			CodeCanonicalHash: codeHash,
			ScheduleID:        "depth8_v1",
			NoiseModel:        "si1000",
			NoiseParamsJSON:   `{"p_2q":0.001}`,
			Decoder:           "bposd",
			DecoderParamsJSON: `{"osd_order":10}`,
			PPhysical:         p,
			Rounds:            6,
			Basis:             "z",
		})
	}

	// M1 Acceptance Test: 50 labeled queries (50% failed/negative) >= 0.95 exact recall
	hits := 0
	for i, q := range queries {
		res, err := l.HaveWeTried(q)
		if err != nil {
			t.Fatalf("have_we_tried %d: %v", i, err)
		}
		if res.AlreadyTriedExact && len(res.ExactMatches) == 1 {
			hits++
			// Verify 3-axis status distinguishes crash vs negative finding
			got := res.ExactMatches[0]
			if i >= 25 && i < 40 && !(got.ExecutionStatus == "completed" && got.ScientificOutcome == "contradicts") {
				t.Fatalf("negative result status wrong at %d: %+v", i, got)
			}
			if i >= 40 && !(got.ExecutionStatus == "failed-to-execute" && got.MeasurementStatus == "invalid") {
				t.Fatalf("crash status wrong at %d: %+v", i, got)
			}
		}
	}
	recall := float64(hits) / float64(len(queries))
	if recall < 0.95 {
		t.Fatalf("have_we_tried exact recall = %.3f < 0.95", recall)
	}

	// Near-match check: same code at different p_physical reports exact difference and AlreadyTriedExact=false
	nearRes, err := l.HaveWeTried(HaveWeTriedQuery{
		CampaignID:        "camp_m1",
		CodeCanonicalHash: "canon_hash_00",
		ScheduleID:        "depth8_v1",
		NoiseModel:        "si1000",
		NoiseParamsJSON:   `{"p_2q":0.001}`,
		Decoder:           "bposd",
		DecoderParamsJSON: `{"osd_order":10}`,
		PPhysical:         0.009,
		Rounds:            6,
		Basis:             "z",
		TextQuery:         "OOM crash",
	})
	if err != nil {
		t.Fatalf("near query: %v", err)
	}
	if nearRes.AlreadyTriedExact {
		t.Fatal("different p_physical must not claim AlreadyTriedExact=true")
	}
	if len(nearRes.NearMatches) != 1 || len(nearRes.NearMatches[0].Differences) == 0 {
		t.Fatalf("expected 1 near match with differences, got %+v", nearRes.NearMatches)
	}
	if len(nearRes.TextMatches) == 0 {
		t.Fatal("expected Stage 3 text fallback to surface OOM crash runs")
	}

	// Missing seeds MUST fail closed
	if _, err := l.RecordQecRun(QecRunRecord{RunID: "run_noseeds", CodeCanonicalHash: "h"}); err == nil {
		t.Fatal("missing seeds must be refused")
	}
}

func TestQecSearchCheckpointOptimisticConcurrencyAndNotebook(t *testing.T) {
	dir := t.TempDir()
	l, err := OpenLedger(filepath.Join(dir, "m1_cp.db"))
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	defer l.Close()

	cp1, err := l.SaveQecSearchCheckpoint(QecSearchCheckpoint{
		CampaignID: "camp_a", Generation: 1, StateJSON: `{"islands":4}`,
	}, 0)
	if err != nil || cp1.Version != 1 {
		t.Fatalf("save initial checkpoint: %v %+v", err, cp1)
	}
	// Stale version conflict MUST fail closed
	if _, err := l.SaveQecSearchCheckpoint(QecSearchCheckpoint{
		CampaignID: "camp_a", Generation: 2, StateJSON: `{"islands":4,"gen":2}`,
	}, 0); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict, got %v", err)
	}
	cp2, err := l.SaveQecSearchCheckpoint(QecSearchCheckpoint{
		CampaignID: "camp_a", Generation: 2, StateJSON: `{"islands":4,"gen":2}`,
	}, 1)
	if err != nil || cp2.Version != 2 {
		t.Fatalf("save version 2: %v %+v", err, cp2)
	}
	loaded, err := l.LoadQecSearchCheckpoint("camp_a")
	if err != nil || loaded == nil || loaded.Generation != 2 || loaded.Version != 2 {
		t.Fatalf("load checkpoint mismatch: %+v err=%v", loaded, err)
	}

	// Typed notebook append & list
	if _, err := l.AppendNotebookEntry(NotebookEntry{
		CampaignID: "camp_a", EntryType: "invalid_kind", Body: "bad",
	}); err == nil {
		t.Fatal("invalid notebook entry type must be refused")
	}
	if _, err := l.AppendNotebookEntry(NotebookEntry{
		CampaignID: "camp_a", EntryType: "decision", Author: "pi", Body: "Prioritize weight-5 PBB", EvidenceRunIDs: []string{"run_001"},
	}); err != nil {
		t.Fatalf("append notebook: %v", err)
	}
	entries, err := l.ListNotebookEntries("camp_a", 10)
	if err != nil || len(entries) != 1 || entries[0].EntryType != "decision" {
		t.Fatalf("list notebook mismatch: %+v err=%v", entries, err)
	}
}

func TestIngestPythonSpoolVerifiesHashChainAndRejectsTampering(t *testing.T) {
	dir := t.TempDir()
	l, err := OpenLedger(filepath.Join(dir, "m1_spool.db"))
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	defer l.Close()

	// Build a 2-record Python-format hash-chained JSONL spool
	makeRec := func(id, prev, kind, label string, payload map[string]any) (string, string) {
		spaced, _ := pythonSpacedJSON(payload)
		cSum := kcrypto.HashSHA256([]byte(spaced + "\nlabel:" + label))
		cHex := hex.EncodeToString(cSum[:])
		rSum := kcrypto.HashSHA256([]byte(prev + ":" + cHex))
		rHex := hex.EncodeToString(rSum[:])
		line, _ := json.Marshal(map[string]any{
			"record_id": id, "prev_hash": prev, "content_hash": cHex, "record_hash": rHex,
			"ts": 1732800000.0, "kind": kind, "payload": payload, "label": label,
		})
		return string(line), rHex
	}
	line1, h1 := makeRec("rec1", "0000000000000000000000000000000000000000000000000000000000000000", "trial", "tenant/default", map[string]any{"n": 144, "k": 12})
	line2, h2 := makeRec("rec2", h1, "analysis", "tenant/default", map[string]any{"ler": 0.0012})

	spoolPath := filepath.Join(dir, "events.jsonl")
	if err := os.WriteFile(spoolPath, []byte(line1+"\n"+line2+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	receipt, err := l.IngestPythonSpool("sess_spool", "run_airgap_1", spoolPath)
	if err != nil {
		t.Fatalf("valid spool must ingest cleanly: %v", err)
	}
	if receipt.RecordCount != 2 || receipt.HeadRecordHash != h2 || len(receipt.SpoolSHA256) != 64 {
		t.Fatalf("unexpected spool receipt: %+v", receipt)
	}

	// Tamper 1 byte in payload -> MUST fail closed
	tampered := filepath.Join(dir, "events_tampered.jsonl")
	if err := os.WriteFile(tampered, []byte(line1+"\n"+`{"record_id":"rec2","prev_hash":"`+h1+`","content_hash":"deadbeef","record_hash":"`+h2+`","ts":1732800000.0,"kind":"analysis","payload":{"ler":0.9999},"label":"tenant/default"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := l.IngestPythonSpool("sess_spool", "run_airgap_2", tampered); err == nil {
		t.Fatal("tampered Python spool MUST be refused fail-closed")
	}
}
