package research

import (
	"errors"
	"fmt"
	"math"
)

// ShadowReport is a time-ordered backtest of the selector against a
// first-candidate baseline. `Promoted` is a measured recommendation, never an
// automatic rewrite of the active policy.
type ShadowReport struct {
	Steps        int     `json:"steps"`
	SelectorMean float64 `json:"selector_mean"`
	BaselineMean float64 `json:"baseline_mean"`
	Uplift       float64 `json:"uplift"`
	Promoted     bool    `json:"promoted"`
	Reason       string  `json:"reason"`
}

// BacktestSelector walks forward: at each step it fits on all earlier
// observations, chooses among the remaining candidate parameters, and scores
// the chosen point's true outcome against the first remaining candidate.
// Candidate X values are known; their outcomes are never used before selection.
func BacktestSelector(obs []Observation, costWeight float64, maximize bool) (ShadowReport, error) {
	if len(obs) < 8 {
		return ShadowReport{}, errors.New("selector backtest: at least 8 observations are required")
	}
	start := 3
	if start >= len(obs)-2 {
		start = len(obs) - 3
	}
	var selVals, baseVals []float64
	for i := start; i < len(obs); i++ {
		train := obs[:i]
		cands := make([]Candidate, 0, len(obs)-i)
		for j := i; j < len(obs); j++ {
			cands = append(cands, Candidate{ID: fmt.Sprintf("c%d", j), X: obs[j].X, Cost: obs[j].Cost})
		}
		if len(cands) < 1 {
			break
		}
		sel, err := SelectExperiment(train, cands, costWeight, maximize)
		if err != nil {
			return ShadowReport{}, err
		}
		var chosen *Observation
		for j := i; j < len(obs); j++ {
			if fmt.Sprintf("c%d", j) == sel.ID {
				chosen = &obs[j]
				break
			}
		}
		if chosen == nil {
			return ShadowReport{}, errors.New("selector backtest: selected candidate not found")
		}
		selVals = append(selVals, chosen.Y)
		baseVals = append(baseVals, obs[i].Y)
	}
	if len(selVals) == 0 {
		return ShadowReport{}, errors.New("selector backtest: no steps")
	}
	selMean := mean(selVals)
	baseMean := mean(baseVals)
	better := selMean < baseMean
	if maximize {
		better = selMean > baseMean
	}
	den := math.Abs(baseMean)
	if den == 0 {
		den = 1
	}
	uplift := (selMean - baseMean) / den
	if !better {
		uplift = -math.Abs(uplift)
	} else {
		uplift = math.Abs(uplift)
	}
	promoted := better && math.Abs(selMean-baseMean) >= 0.01
	reason := "selector has not demonstrated a promotion-worthy uplift"
	if promoted {
		reason = "selector beats the first-candidate baseline on the forward backtest"
	}
	return ShadowReport{Steps: len(selVals), SelectorMean: selMean, BaselineMean: baseMean,
		Uplift: uplift, Promoted: promoted, Reason: reason}, nil
}

func mean(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := 0.0
	for _, x := range v {
		s += x
	}
	return s / float64(len(v))
}
