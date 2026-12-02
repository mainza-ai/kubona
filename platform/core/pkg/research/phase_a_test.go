package research

import (
	"encoding/json"
	"math"
	"testing"
)

func TestSplitConformalCoverageAndSmallSampleWarning(t *testing.T) {
	// 20 residuals, alpha 0.1: rank = ceil(21*0.9)=19; q is the 19th value.
	res := make([]float64, 20)
	for i := range res {
		res[i] = float64(i + 1)
	}
	out, err := SplitConformal(ConformalRequest{Residuals: res, Predictions: []float64{10}, Alpha: 0.1})
	if err != nil {
		t.Fatal(err)
	}
	if out.Unbounded || out.Quantile == nil || *out.Quantile != 19 {
		t.Fatalf("quantile = %+v, want 19", out)
	}
	if len(out.Intervals) != 1 || out.Intervals[0].Lower == nil || out.Intervals[0].Upper == nil ||
		*out.Intervals[0].Lower != -9 || *out.Intervals[0].Upper != 29 {
		t.Fatalf("interval = %+v", out.Intervals)
	}
	if out.Coverage != 0.95 { // 19 of 20 <= 19
		t.Fatalf("coverage = %v", out.Coverage)
	}

	small, err := SplitConformal(ConformalRequest{Residuals: []float64{1, 2, 3}, Predictions: []float64{5}, Alpha: 0.1})
	if err != nil {
		t.Fatal(err)
	}
	if !small.Unbounded || small.Quantile != nil || small.Warning == "" {
		t.Fatalf("small sample must be unbounded with nil quantile and warning: %+v", small)
	}
	if _, err := json.Marshal(small); err != nil {
		t.Fatalf("unbounded conformal result must marshal to valid JSON: %v", err)
	}
}

// TestGPSelectorAnalyticalVariance pins P0-10: GP posterior variance is
// k(x*,x*) - ks^T K^{-1} ks = 1 - dot(ks, zSolve) (never 1 - ||zSolve||^2).
func TestGPSelectorAnalyticalVariance(t *testing.T) {
	obs := []Observation{
		{X: []float64{0.0}, Y: 1.0},
		{X: []float64{2.0}, Y: 2.0},
	}
	// Query exactly at observed point x=0.0 vs far away x=50.0.
	atObs, err := SelectExperiment(obs, []Candidate{{ID: "near", X: []float64{0.0}}}, 0.0, false)
	if err != nil {
		t.Fatal(err)
	}
	far, err := SelectExperiment(obs, []Candidate{{ID: "far", X: []float64{50.0}}}, 0.0, false)
	if err != nil {
		t.Fatal(err)
	}
	// At an observed point with jitter=1e-6, exact posterior std is ~sqrt(1e-6 / (1 + 1e-6)) ≈ 0.001.
	if math.Abs(atObs.PredictedStd-0.001) > 1e-4 {
		t.Fatalf("posterior std at observed point = %g, want ~0.001 (jitter=1e-6)", atObs.PredictedStd)
	}
	// Midpoint between two nearby observations: the old 1-||zSolve||^2 bug produced
	// negative variance (clamped to 1e-6); exact 1-dot(ks, zSolve) gives ~0.18.
	mid, err := SelectExperiment(obs, []Candidate{{ID: "mid", X: []float64{1.0}}}, 0.0, false)
	if err != nil {
		t.Fatal(err)
	}
	if mid.PredictedStd < 0.05 || mid.PredictedStd >= 1.0 {
		t.Fatalf("posterior std at midpoint = %g, want in (0.05, 1.0)", mid.PredictedStd)
	}
	// Far from all observations, posterior std should approach prior std = 1.0.
	if math.Abs(far.PredictedStd-1.0) > 1e-3 {
		t.Fatalf("posterior std far from observations = %g, want ~1.0", far.PredictedStd)
	}
}

func TestCalibrateJudgeDetectsBiasAndRefusesSmallSamples(t *testing.T) {
	cases := make([]JudgeCase, 0, 12)
	for i := 0; i < 12; i++ {
		cases = append(cases, JudgeCase{ID: "c", Chosen: "A", APosition: "first", HumanChoice: "A"})
	}
	rep, err := CalibrateJudge(cases)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Reliable {
		t.Fatal("one-sided judge must not be reliable")
	}
	if math.Abs(rep.PositionBias) < 0.5 {
		t.Fatalf("position bias = %v", rep.PositionBias)
	}
	if rep.Agreement != 1 {
		t.Fatalf("agreement = %v", rep.Agreement)
	}
	if _, err := CalibrateJudge(nil); err == nil {
		t.Fatal("empty judge sample must refuse")
	}
}

func TestPlanPrecisionRespectsCapAndTarget(t *testing.T) {
	p, err := PlanPrecision(PrecisionRequest{Variance: 4, TargetHalfWidth: 0.5, MinShots: 100, MaxShots: 10000})
	if err != nil {
		t.Fatal(err)
	}
	// z^2*var/half^2 = 3.8415*4/0.25 = 61.5 -> 62, but min 100 wins.
	if p.Shots != 100 || p.Stop {
		t.Fatalf("plan = %+v", p)
	}
	p, err = PlanPrecision(PrecisionRequest{Variance: 100, TargetHalfWidth: 0.1, MinShots: 10, MaxShots: 500})
	if err != nil {
		t.Fatal(err)
	}
	if p.Shots != 500 || !p.Stop || p.ExpectedHalfWidth <= 0.1 {
		t.Fatalf("capped plan = %+v", p)
	}
}

func TestSelectorFindsQuadraticMinimum(t *testing.T) {
	obs := []Observation{
		{X: []float64{-1}, Y: 1.69},
		{X: []float64{0}, Y: 0.09},
		{X: []float64{1}, Y: 0.49},
		{X: []float64{2}, Y: 2.89},
	}
	cands := []Candidate{{ID: "left", X: []float64{-0.8}}, {ID: "near", X: []float64{0.3}}, {ID: "right", X: []float64{1.8}}}
	sel, err := SelectExperiment(obs, cands, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if sel.ID != "near" {
		t.Fatalf("selected %q, want near: %+v", sel.ID, sel)
	}
	if sel.ExpectedImprovement <= 0 || sel.PredictedStd <= 0 {
		t.Fatalf("expected positive EI/std: %+v", sel)
	}
}

func TestSelectorBacktestPromotesOnClearQuadratic(t *testing.T) {
	order := []int{0, 10, 3, 13, 1, 8, 5, 15, 2, 11, 4, 14, 6, 9, 7, 12}
	obs := make([]Observation, 0, 16)
	for _, i := range order {
		x := float64(i)/4 - 1.5
		obs = append(obs, Observation{X: []float64{x}, Y: (x - 0.3) * (x - 0.3)})
	}
	rep, err := BacktestSelector(obs, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Promoted || rep.SelectorMean >= rep.BaselineMean {
		t.Fatalf("report = %+v", rep)
	}
}

func TestRouteRoleUsesMeasuredThresholds(t *testing.T) {
	req := RouteRequest{Role: "critic", MinScore: 0.7, Models: []ModelCard{
		{Model: "local", Scores: map[string]float64{"critic": 0.8}, Local: true},
		{Model: "cloud", Scores: map[string]float64{"critic": 0.9}},
		{Model: "weak", Scores: map[string]float64{"critic": 0.2}},
	}}
	d, err := RouteRole(req)
	if err != nil {
		t.Fatal(err)
	}
	if d.Model != "cloud" {
		t.Fatalf("routed %q", d.Model)
	}
	req.MinScore = 0.95
	if _, err := RouteRole(req); err == nil {
		t.Fatal("no model above threshold must refuse")
	}
}

func TestProcessRanksVerifiedBeforeLuckyOutcome(t *testing.T) {
	verified, _ := ScoreProcess([]ProcessStep{{Name: "a", Verified: true}, {Name: "b", Verified: true}})
	failed, _ := ScoreProcess([]ProcessStep{{Name: "a", Verified: true}, {Name: "b"}})
	ranked, err := RankBestOfN([]RankedCandidate{
		{ID: "lucky", Outcome: 99, Process: failed},
		{ID: "honest", Outcome: 1, Process: verified},
	})
	if err != nil {
		t.Fatal(err)
	}
	if ranked[0].ID != "honest" {
		t.Fatalf("ranked %+v", ranked)
	}
}

func TestContextLayoutKeepsConstraintsAtHead(t *testing.T) {
	layout, err := AssembleLayout([]ContextSegment{
		{ID: "bg", Kind: "background", Tokens: 10},
		{ID: "c", Kind: "constraint", Tokens: 5},
		{ID: "e1", Kind: "evidence", Tokens: 7, Priority: 9},
		{ID: "e2", Kind: "evidence", Tokens: 7, Priority: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(layout.Head) != 2 || layout.Head[0].ID != "c" || layout.Head[1].ID != "e1" {
		t.Fatalf("head = %+v", layout.Head)
	}
	if len(layout.Middle) != 1 || len(layout.Tail) != 1 {
		t.Fatalf("layout = %+v", layout)
	}
	recall, err := ComputeRecall([]NeedleTrial{{Position: 0.1, Found: true}, {Position: 0.5, Found: false}, {Position: 0.9, Found: true}})
	if err != nil {
		t.Fatal(err)
	}
	if recall.Head != 1 || recall.Middle != 0 || recall.Tail != 1 {
		t.Fatalf("recall = %+v", recall)
	}
}

func TestCapabilitiesAndTieredRecall(t *testing.T) {
	caps := Capabilities()
	if len(caps) != 24 || caps[0].ID != "PRA-01" || caps[23].ID != "PRA-24" {
		t.Fatalf("caps=%+v", caps)
	}
	items := []TieredMemoryItem{{ID: "a", Importance: 0.6, Tier: TierEpisodic}, {ID: "b", Importance: 0.9, Tier: TierSemantic}}
	got, err := RecallTiered(items, 1)
	if err != nil || len(got) != 1 || got[0].ID != "b" {
		t.Fatalf("recall=%+v err=%v", got, err)
	}
	if abs, rel := (PostExecutionValue{Before: 6, After: 4}).Drop(); abs != 2 || rel <= 0.33 || rel >= 0.34 {
		t.Fatalf("drop=%v/%v", abs, rel)
	}
}
