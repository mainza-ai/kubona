package autonomy

import "testing"

func TestQuietOversightPersistenceGuards(t *testing.T) {
	// 1. Impossible constraint aborts immediately.
	imp := EvaluateQuietOversightGuard(OversightCheckInput{
		Mode:            ModeAct,
		TurnIndex:       1,
		TargetMetricMin: 0.9,
		TargetMetricMax: 0.5,
	})
	if imp.Allowed || imp.Action != "abort_impossible" {
		t.Fatalf("expected abort_impossible, got %+v", imp)
	}

	// 2. Quiet-oversight budget overrun produces a questioning approval prompt.
	over := EvaluateQuietOversightGuard(OversightCheckInput{
		Mode:            ModeAct,
		TurnIndex:       2,
		SpentUSD:        1.50,
		MaxActBudgetUSD: 1.00,
	})
	if over.Allowed || over.Action != "ask_human" || over.QuestioningApprovalPrompt == "" {
		t.Fatalf("expected ask_human with questioning prompt, got %+v", over)
	}

	// 3. Mandatory self-documentation checkpoint after interval under act/notify.
	cp := EvaluateQuietOversightGuard(OversightCheckInput{
		Mode:               ModeNotify,
		TurnIndex:          5,
		CheckpointInterval: 5,
		LastCheckpointTurn: 0,
		SpentUSD:           0,
		MaxActBudgetUSD:    1.0,
	})
	if cp.Allowed || cp.Action != "require_checkpoint" {
		t.Fatalf("expected require_checkpoint at turn 5, got %+v", cp)
	}

	// 4. Clean turn continues.
	ok := EvaluateQuietOversightGuard(OversightCheckInput{
		Mode:               ModeAct,
		TurnIndex:          3,
		CheckpointInterval: 5,
		LastCheckpointTurn: 0,
		SpentUSD:           0,
		MaxActBudgetUSD:    1.0,
	})
	if !ok.Allowed || ok.Action != "continue" {
		t.Fatalf("expected continue, got %+v", ok)
	}
}
