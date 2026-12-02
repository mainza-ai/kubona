package research

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/metasearch"
	"github.com/mainza-ai/kubona/core/pkg/skills"
)

func TestWave2FrontierRunDispatchesAllKinds(t *testing.T) {
	// F-05a: judge_transitivity
	transIn, _ := json.Marshal(map[string]any{
		"comparisons": []PairwiseComparison{
			{Winner: "a", Loser: "b"},
			{Winner: "b", Loser: "c"},
			{Winner: "c", Loser: "a"},
		},
	})
	res, err := Run("judge_transitivity", transIn)
	if err != nil {
		t.Fatalf("judge_transitivity: %v", err)
	}
	tr, ok := res.(TransitivityReport)
	if !ok || tr.Cycles != 1 {
		t.Fatalf("expected 1 transitivity cycle, got %#v", res)
	}

	// F-05b: judge_rubric
	rubricIn, _ := json.Marshal(map[string]any{
		"judge":           JudgeReport{Reliable: true},
		"transitivity":    tr,
		"conformal_width": 0.5,
		"max_width":       1.0,
	})
	res, err = Run("judge_rubric", rubricIn)
	if err != nil {
		t.Fatalf("judge_rubric: %v", err)
	}
	rd, ok := res.(RubricDecision)
	if !ok || !rd.Abstain || rd.Verdict != "CANNOT_ASSESS" {
		t.Fatalf("expected CANNOT_ASSESS on transitivity violation, got %#v", res)
	}

	// F-07c: select_decision_aware
	selIn, _ := json.Marshal(map[string]any{
		"observations": []Observation{
			{X: []float64{0.5}, Y: 1.2},
			{X: []float64{1.0}, Y: 2.5},
		},
		"candidates": []Candidate{
			{ID: "c1", X: []float64{0.6}, Cost: 0.5},
			{ID: "c2", X: []float64{1.2}, Cost: 5.0},
		},
		"claim_threshold": 1.6,
		"budget_usd":      2.0,
		"maximize":        false,
	})
	res, err = Run("select_decision_aware", selIn)
	if err != nil {
		t.Fatalf("select_decision_aware: %v", err)
	}
	das, ok := res.(DecisionAwareSelection)
	if !ok || das.ID != "c1" {
		t.Fatalf("expected affordable candidate c1, got %#v", res)
	}

	// F-02: compile_trace_skill
	skillIn, _ := json.Marshal(skills.TraceBundle{
		Name:        "qec-bplsd-recipe",
		Description: "Decode BB code with BP+LSD",
		Domain:      "qec",
		Steps:       []string{"Run qec_memory_sim with bplsd decoder"},
		Traces: []skills.TraceRecord{
			{EventID: "ev1", Summary: "decode bb ok", Passed: true},
			{EventID: "ev2", Summary: "decode bb ok", Passed: true},
			{EventID: "ev3", Summary: "decode bb ok", Passed: true},
			{EventID: "ev4", Summary: "decode bb ok", Passed: true},
			{EventID: "ev5", Summary: "decode bb ok", Passed: true},
			{EventID: "ev6", Summary: "decode bb ok", Passed: true},
			{EventID: "ev7", Summary: "decode bb ok", Passed: true},
			{EventID: "ev8", Summary: "decode bb ok", Passed: true},
		},
	})
	if _, err := Run("compile_trace_skill", skillIn); err != nil {
		t.Fatalf("compile_trace_skill: %v", err)
	}

	// F-04: probe_harness_edit
	probeIn, _ := json.Marshal(map[string]any{
		"domain":     metasearch.DomainRole,
		"baseline":   metasearch.ProbeMetrics{PassRate: 0.6, SafetyViolations: 0, MeanCostUSD: 1.0, SampleCount: 10},
		"candidate":  metasearch.ProbeMetrics{PassRate: 0.8, SafetyViolations: 0, MeanCostUSD: 1.1, SampleCount: 10},
		"min_uplift": 0.05,
	})
	res, err = Run("probe_harness_edit", probeIn)
	if err != nil {
		t.Fatalf("probe_harness_edit: %v", err)
	}
	pd, ok := res.(metasearch.ProbeDecision)
	if !ok || !pd.Promote {
		t.Fatalf("expected Promote=true, got %#v", res)
	}

	// Python-forwarded Frontier & QEM worker kinds return ExternalWorkerError.
	for _, kind := range []string{"coset_ensemble", "mission_blame", "circuit_prover", "cut_gnn_qem", "mcweeny_purify"} {
		_, err := Run(kind, json.RawMessage(`{}`))
		var ext *ExternalWorkerError
		if !errors.As(err, &ext) || ext.Kind != kind {
			t.Fatalf("kind %s expected ExternalWorkerError, got %v", kind, err)
		}
	}
}
