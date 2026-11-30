package research

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRefusalBranches(t *testing.T) {
	if _, err := SplitConformal(ConformalRequest{}); err == nil {
		t.Fatal("empty conformal must refuse")
	}
	if _, err := SplitConformal(ConformalRequest{Residuals: []float64{1}, Alpha: 0}); err == nil {
		t.Fatal("bad alpha must refuse")
	}
	if _, err := SplitConformal(ConformalRequest{Residuals: []float64{-1}, Alpha: 0.1}); err == nil {
		t.Fatal("negative residual must refuse")
	}
	if _, err := CalibrateJudge(nil); err == nil {
		t.Fatal("empty judge sample must refuse")
	}
	if _, err := CalibrateJudge([]JudgeCase{{Chosen: "X"}}); err == nil {
		t.Fatal("unknown judge choice must refuse")
	}
	if _, err := PlanPrecision(PrecisionRequest{Variance: 1, TargetHalfWidth: 0, MinShots: 1, MaxShots: 2}); err == nil {
		t.Fatal("zero width must refuse")
	}
	if _, err := PlanPrecision(PrecisionRequest{Variance: -1, TargetHalfWidth: 1, MinShots: 1, MaxShots: 2}); err == nil {
		t.Fatal("negative variance must refuse")
	}
	if _, err := SelectExperiment(nil, []Candidate{{ID: "a", X: []float64{1}}}, 0, false); err == nil {
		t.Fatal("empty observations must refuse")
	}
	if _, err := SelectExperiment([]Observation{{X: []float64{1}, Y: 1}}, []Candidate{{ID: "a", X: []float64{1, 2}}}, 0, false); err == nil {
		t.Fatal("dimension mismatch must refuse")
	}
	if _, err := RouteRole(RouteRequest{}); err == nil {
		t.Fatal("empty role must refuse")
	}
	if _, err := RouteRole(RouteRequest{Role: "r", Models: nil}); err == nil {
		t.Fatal("empty model list must refuse")
	}
	if _, err := ScoreProcess(nil); err == nil {
		t.Fatal("empty process must refuse")
	}
	if _, err := ScoreProcess([]ProcessStep{{Name: "a", Weight: -1}}); err == nil {
		t.Fatal("negative process weight must refuse")
	}
	if _, err := AssembleLayout(nil); err == nil {
		t.Fatal("empty context must refuse")
	}
	if _, err := AssembleLayout([]ContextSegment{{ID: "a", Tokens: -1}}); err == nil {
		t.Fatal("negative tokens must refuse")
	}
	if _, err := ComputeRecall(nil); err == nil {
		t.Fatal("empty recall must refuse")
	}
	if _, err := ComputeRecall([]NeedleTrial{{Position: 2}}); err == nil {
		t.Fatal("out-of-range position must refuse")
	}
	if _, err := NewCausalGraph([]string{""}, nil); err == nil {
		t.Fatal("empty node must refuse")
	}
	if _, err := NewCausalGraph([]string{"a"}, []CauseEdge{{From: "a", To: "a"}}); err == nil {
		t.Fatal("self-loop must refuse")
	}
	if _, err := GateHypothesis(HypothesisEvidence{}, HypothesisThresholds{}); err == nil {
		t.Fatal("zero thresholds must refuse")
	}
	if _, err := GateHypothesis(HypothesisEvidence{Novelty: 2}, DefaultHypothesisThresholds()); err == nil {
		t.Fatal("novelty out of range must refuse")
	}
	if _, err := RunDebate(nil, .5, 1); err == nil {
		t.Fatal("empty debate must refuse")
	}
	if _, err := RunDebate([]DebateRound{{Votes: []string{"a"}}}, 2, 1); err == nil {
		t.Fatal("bad consensus threshold must refuse")
	}
	if _, _, err := Consolidate(nil, time.Now(), 0, time.Hour); err == nil {
		t.Fatal("zero consolidation age must refuse")
	}
	if _, err := LongHorizonSuccess(2, 1); err == nil {
		t.Fatal("invalid step probability must refuse")
	}
	if _, err := VerifyManifest(ReproductionManifest{}, "."); err == nil {
		t.Fatal("empty manifest must refuse")
	}
	if _, err := GenerateBenchmark(1, 10001, []string{"x"}, time.Now()); err == nil {
		t.Fatal("oversized benchmark must refuse")
	}
	if _, _, err := TemporalSplit([]BenchmarkInstance{{ID: "a", CreatedAt: time.Unix(0, 0)}}, time.Unix(1, 0)); err == nil {
		t.Fatal("no-holdout split must refuse")
	}
	if _, err := EstimateResources(ResourceRequest{LogicalQubits: 1, CodeDistance: 4, PhysicalError: .1, Threshold: .2}); err == nil {
		t.Fatal("even code distance must refuse")
	}
	if _, err := EstimateRouting(CouplingMap{}, nil); err == nil {
		t.Fatal("empty coupling map must refuse")
	}
	if _, err := SelectMitigation(MitigationCalibration{Drift: -1}); err == nil {
		t.Fatal("negative calibration must refuse")
	}
	if _, err := NewTwinStore(""); err == nil {
		t.Fatal("empty twin path must refuse")
	}
	if _, err := NewFederatedStore(""); err == nil {
		t.Fatal("empty federated path must refuse")
	}
	if _, err := NewNegativeRegistry(""); err == nil {
		t.Fatal("empty negative path must refuse")
	}
	if _, err := NewCausalStore(""); err == nil {
		t.Fatal("empty causal path must refuse")
	}
}

func TestCorruptPersistenceAndServiceErrors(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	tw, _ := NewTwinStore(path)
	if _, err := tw.Get("x"); err == nil {
		t.Fatal("corrupt twin JSON must refuse")
	}
	cs, _ := NewCausalStore(path)
	if _, err := cs.List(); err == nil {
		t.Fatal("corrupt causal JSON must refuse")
	}
	fs, _ := NewFederatedStore(path)
	if _, err := fs.Check("a", "read", "x"); err == nil {
		t.Fatal("corrupt federated JSON must refuse")
	}
	for _, kind := range []string{"", "nope"} {
		if _, err := Run(kind, json.RawMessage(`{}`)); err == nil {
			t.Fatalf("unknown kind %q must refuse", kind)
		}
	}
	if _, err := Run("conformal", json.RawMessage(`{`)); err == nil {
		t.Fatal("malformed payload must refuse")
	}
	if _, err := Run("twin_get", json.RawMessage(`{}`)); err == nil {
		t.Fatal("missing twin backend must refuse")
	}
	if _, err := Run("resources", json.RawMessage(`{"logical_qubits":1,"code_distance":3,"physical_error_rate":1,"threshold":0.1}`)); err == nil {
		t.Fatal("above-threshold resources must refuse")
	}
	if _, err := Run("debate", json.RawMessage(`{"rounds":[],"threshold":0.5,"max_rounds":0}`)); err == nil {
		t.Fatal("empty debate payload must refuse")
	}
}

func TestServiceCoversEveryGoDispatchKind(t *testing.T) {
	t.Setenv("KUBONA_STATE_DIR", t.TempDir())
	cases := map[string]json.RawMessage{
		"judge":        json.RawMessage(`[{"id":"a","chosen":"A","a_position":"first","human_choice":"A"}]`),
		"precision":    json.RawMessage(`{"variance":1,"target_half_width":1,"min_shots":1,"max_shots":10}`),
		"routing":      json.RawMessage(`{"role":"r","models":[{"model":"m","provider":"p","scores":{"r":1}}]}`),
		"process":      json.RawMessage(`[{"name":"a","verified":true}]`),
		"best_of_n":    json.RawMessage(`[{"id":"a","outcome":1,"process":{"steps":1,"verified":1,"weighted":1,"eligible":true}}]`),
		"context":      json.RawMessage(`[{"id":"a","kind":"background","tokens":1}]`),
		"recall":       json.RawMessage(`[{"position":0,"found":true}]`),
		"causal":       json.RawMessage(`{"nodes":["a","b"],"edges":[{"from":"a","to":"b"}]}`),
		"hypothesis":   json.RawMessage(`{"evidence":{"novelty":1,"feasibility":1,"falsifiability":1,"source_receipts":1,"prediction":"p","executable":true}}`),
		"debate":       json.RawMessage(`{"rounds":[{"votes":["a"]}],"threshold":0.5,"max_rounds":1}`),
		"memory":       json.RawMessage(`{"items":[{"id":"a","tier":"episodic","content":"x","importance":1}],"max_items":1}`),
		"benchmark":    json.RawMessage(`{"seed":1,"n":1,"templates":["x"]}`),
		"resources":    json.RawMessage(`{"logical_qubits":1,"logical_t_count":1,"logical_clifford_count":1,"code_distance":3,"physical_error_rate":0.001,"threshold":0.01}`),
		"routing_cost": json.RawMessage(`{"coupling":{"adjacency":{"0":[1],"1":[0]}},"interactions":[[0,1]]}`),
		"mitigation":   json.RawMessage(`{"drift":0}`),
	}
	for kind, payload := range cases {
		if _, err := Run(kind, payload); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
	}
}
