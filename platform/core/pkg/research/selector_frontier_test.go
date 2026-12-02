package research

import "testing"

func TestDecisionAwareSelectRespectsBudgetAndClaimability(t *testing.T) {
	obs := []Observation{
		{X: []float64{0.0}, Y: 10.0, Cost: 1.0},
		{X: []float64{0.5}, Y: 3.0, Cost: 1.0},
		{X: []float64{1.0}, Y: 1.2, Cost: 1.0},
	}
	candidates := []Candidate{
		{ID: "too-expensive", X: []float64{1.05}, Cost: 10.0},
		{ID: "high-error-cheap", X: []float64{0.05}, Cost: 0.5},
		{ID: "claimable-affordable", X: []float64{0.95}, Cost: 1.0},
	}
	sel, err := DecisionAwareSelect(obs, candidates, 1.6, 2.0, false)
	if err != nil {
		t.Fatalf("DecisionAwareSelect failed: %v", err)
	}
	if sel.ID != "claimable-affordable" {
		t.Fatalf("expected claimable-affordable candidate, got %+v", sel)
	}
	if sel.ClaimabilityProb <= 0.5 {
		t.Fatalf("expected ClaimabilityProb > 0.5 near Y=1.2 vs threshold 1.6, got %.3f", sel.ClaimabilityProb)
	}
}
