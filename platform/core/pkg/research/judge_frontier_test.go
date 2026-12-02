package research

import (
	"math"
	"testing"
)

func TestTransitivityAndConformalAbstention(t *testing.T) {
	// Pure 3-cycle A > B > C > A must yield violation rate = 1.0 and CANNOT_ASSESS.
	cyclic := AnalyzeTransitivity([]PairwiseComparison{
		{Winner: "A", Loser: "B"},
		{Winner: "B", Loser: "C"},
		{Winner: "C", Loser: "A"},
	})
	if cyclic.Triples != 1 || cyclic.Cycles != 1 || math.Abs(cyclic.ViolationRate-1.0) > 1e-9 {
		t.Fatalf("unexpected cyclic transitivity report: %+v", cyclic)
	}

	reliableJudge := JudgeReport{Reliable: true}
	decCyclic := EvaluateRubricDecision(reliableJudge, cyclic, 0.2, 1.0)
	if !decCyclic.Abstain || decCyclic.Verdict != "CANNOT_ASSESS" {
		t.Fatalf("expected CANNOT_ASSESS on cyclic judge, got %+v", decCyclic)
	}

	// Transitive order A > B > C with narrow conformal set passes ASSESS.
	order := AnalyzeTransitivity([]PairwiseComparison{
		{Winner: "A", Loser: "B"},
		{Winner: "B", Loser: "C"},
		{Winner: "A", Loser: "C"},
	})
	if order.Cycles != 0 || order.ViolationRate != 0 {
		t.Fatalf("expected 0 cycles, got %+v", order)
	}
	if dec := EvaluateRubricDecision(reliableJudge, order, 0.5, 1.0); dec.Abstain || dec.Verdict != "ASSESS" {
		t.Fatalf("expected ASSESS, got %+v", dec)
	}
	// Wide conformal set triggers CANNOT_ASSESS even when judge is transitive.
	if dec := EvaluateRubricDecision(reliableJudge, order, 2.5, 1.0); !dec.Abstain || dec.Verdict != "CANNOT_ASSESS" {
		t.Fatalf("expected conformal-width abstention, got %+v", dec)
	}
}
