package llm_test

import (
	"strings"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/llm"
)

type mapRunValidator map[string]string

func (m mapRunValidator) ValidateRunStatus(runID string) (string, bool) {
	st, ok := m[runID]
	return st, ok
}

func TestEstimateTokensAndModelContextWindows(t *testing.T) {
	small := llm.EstimateTokens("hello world")
	jsonText := `{"hx":[[1,0,1,0]],"hz":[[0,1,0,1]],"p_physical":0.001,"shots":100000,"decoder":"bplsd"}`
	jsonToks := llm.EstimateTokens(jsonText)
	if small < 2 || small > 6 {
		t.Fatalf("EstimateTokens(hello world) = %d, expected [2,6]", small)
	}
	if jsonToks <= small*4 {
		t.Fatalf("EstimateTokens(json) = %d should reflect punctuation/numeric density", jsonToks)
	}
	if got := llm.ModelContextWindow("claude-sonnet-4"); got != 200000 {
		t.Fatalf("claude window=%d want 200000", got)
	}
	if got := llm.ModelContextWindow("gemini-2.5-pro"); got != 1000000 {
		t.Fatalf("gemini window=%d want 1000000", got)
	}
	if got := llm.ModelContextWindow("unknown-local"); got != 32768 {
		t.Fatalf("default window=%d want 32768", got)
	}
	th := llm.CompactionThresholds("claude-sonnet-4", 0)
	if th.Stage1Mask != 120000 || th.Stage2Fold != 150000 || th.Stage3Restart != 180000 {
		t.Fatalf("unexpected thresholds: %+v", th)
	}
}

func TestAssemblePromptLayoutIsPrefixCacheSafe(t *testing.T) {
	constraints := []string{
		"Never promote a proposed run to verified without Gate 6.",
		"All hardware budgets are capped at $0.00 unless human-signed.",
	}
	turns := []llm.ChatMessage{
		{Role: "user", Content: "Run Rung 1 on weight-5 BB."},
		{Role: "assistant", Content: "Completed qec_run_001."},
		{Role: "user", Content: "Now check DEM proximity."},
	}
	p1 := llm.AssemblePromptLayout("System charter.", constraints, "Campaign B brief.", "live_budget=1.23 recalled=A", turns)
	p2 := llm.AssemblePromptLayout("System charter.", constraints, "Campaign B brief.", "live_budget=4.56 recalled=B", turns)
	if len(p1) != 5 || len(p2) != 5 {
		t.Fatalf("expected 5 messages, got %d and %d", len(p1), len(p2))
	}
	// Prefix [0..2] (system+constraints+brief, turn 1 user, turn 1 assistant) MUST be byte-identical.
	for i := 0; i < 3; i++ {
		if p1[i].Role != p2[i].Role || p1[i].Content != p2[i].Content {
			t.Fatalf("prefix cache broke at index %d:\n%q\nvs\n%q", i, p1[i].Content, p2[i].Content)
		}
	}
	if !strings.Contains(p1[3].Content, "VOLATILE_TURN_CONTEXT") || p1[4].Content != "Now check DEM proximity." {
		t.Fatalf("volatile context must sit immediately before trailing user turn: %+v", p1)
	}
}

func TestValidateCheckpointBlocksConstraintDropHallucinationAndPromotion(t *testing.T) {
	constraints := []string{"Never skip Gate 6.", "Always record random seed."}
	val := mapRunValidator{
		"qec_verified_1": "verified",
		"qec_proposed_1": "proposed",
	}
	good := llm.CompactionCheckpoint{
		CheckpointID:        "ckpt_1",
		Stage:               2,
		VerbatimConstraints: constraints,
		ReferencedRunIDs:    []string{"qec_verified_1", "qec_proposed_1"},
		VerifiedRunIDs:      []string{"qec_verified_1"},
	}
	if err := llm.ValidateCheckpoint(good, constraints, val); err != nil {
		t.Fatalf("valid checkpoint rejected: %v", err)
	}

	// 1. Dropped constraint must fail closed.
	dropped := good
	dropped.VerbatimConstraints = []string{"Never skip Gate 6."}
	if err := llm.ValidateCheckpoint(dropped, constraints, val); err == nil {
		t.Fatal("expected error when verbatim constraint is dropped")
	}

	// 2. Hallucinated run_id must fail closed.
	halluc := good
	halluc.ReferencedRunIDs = []string{"qec_verified_1", "qec_fake_999"}
	if err := llm.ValidateCheckpoint(halluc, constraints, val); err == nil {
		t.Fatal("expected error when checkpoint cites non-existent run_id")
	}

	// 3. Promoting a proposed run to verified must fail closed.
	promo := good
	promo.VerifiedRunIDs = []string{"qec_proposed_1"}
	if err := llm.ValidateCheckpoint(promo, constraints, val); err == nil {
		t.Fatal("expected error when proposed run is promoted to verified")
	}
}

func TestCompactHistoryStagedStage1ObservationMasking(t *testing.T) {
	msgs := []llm.ChatMessage{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "run batch"},
		{Role: "assistant", Content: "calling tool", ToolCalls: []llm.ToolCall{{ID: "c1", Name: "sinter", Arguments: "{}"}}},
		{Role: "tool", ToolCallID: "c1", Content: strings.Repeat("detector_event_log ", 80)},
		{Role: "assistant", Content: "done"},
		{Role: "user", Content: "next question"},
	}
	out, cp, stage, err := llm.CompactHistoryStaged(msgs, llm.CompactionOptions{
		SessionID:       "s1",
		ContextWindow:   450, // Stage 1 = 270 tokens, Stage 2 = 337 tokens
		KeepRecentTurns: 2,
	})
	if err != nil {
		t.Fatalf("stage 1 error: %v", err)
	}
	if stage != 1 || cp != nil {
		t.Fatalf("expected stage 1 observation masking without checkpoint, got stage=%d cp=%+v", stage, cp)
	}
	if !strings.Contains(out[3].Content, "[artifact_handle tool_call_id=c1") {
		t.Fatalf("old tool output should be masked to artifact handle, got: %q", out[3].Content)
	}
}

func TestRestartDrillTenConsecutiveCheckpoints(t *testing.T) {
	constraints := []string{
		"Never promote proposed runs to verified without Gate 6.",
		"Keep every physical noise parameter bound to the experiment key.",
		"Never spend cloud QPU budget without human Ed25519 sign-off.",
	}
	val := mapRunValidator{
		"qec_run_alpha": "verified",
		"qec_run_beta":  "reproduced",
		"qec_prop_1":    "proposed",
		"qec_prop_2":    "proposed",
	}
	persisted := 0
	rep, err := llm.RunRestartDrill(
		10,
		constraints,
		val,
		[]string{"qec_run_alpha", "qec_run_beta"},
		[]string{"qec_prop_1", "qec_prop_2"},
		func(cp llm.CompactionCheckpoint) error {
			persisted++
			return nil
		},
	)
	if err != nil {
		t.Fatalf("restart drill failed: %v", err)
	}
	if rep.CheckpointsCompleted != 10 || persisted != 10 {
		t.Fatalf("expected 10 checkpoints persisted, got completed=%d persisted=%d", rep.CheckpointsCompleted, persisted)
	}
	if rep.ConstraintsLost != 0 || rep.InventedRunIDs != 0 || rep.IllegalPromotions != 0 {
		t.Fatalf("restart drill integrity violation: %+v", rep)
	}
}
