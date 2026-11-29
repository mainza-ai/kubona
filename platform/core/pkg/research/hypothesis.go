package research

import "errors"

// HypothesisEvidence is the three-axis gate from PRA-11. Scores are measured
// or explicitly marked unmeasured by the caller; the gate never fills them in.
type HypothesisEvidence struct {
	Novelty        float64 `json:"novelty"`
	Feasibility    float64 `json:"feasibility"`
	Falsifiability float64 `json:"falsifiability"`
	SourceReceipts int     `json:"source_receipts"`
	Prediction     string  `json:"prediction"`
	Executable     bool    `json:"executable"`
}

// HypothesisThresholds are v1 heuristics, named as such.
type HypothesisThresholds struct {
	Novelty        float64 `json:"novelty"`
	Feasibility    float64 `json:"feasibility"`
	Falsifiability float64 `json:"falsifiability"`
	MinReceipts    int     `json:"min_receipts"`
}

// DefaultHypothesisThresholds returns the v1 gate.
func DefaultHypothesisThresholds() HypothesisThresholds {
	return HypothesisThresholds{Novelty: 0.6, Feasibility: 0.6, Falsifiability: 0.6, MinReceipts: 1}
}

// HypothesisDecision is pass/fail with named reasons.
type HypothesisDecision struct {
	Pass    bool     `json:"pass"`
	Reasons []string `json:"reasons,omitempty"`
}

// Gate applies the three-axis hypothesis gate. A missing prediction or source
// receipt fails closed even when the numeric scores are high.
func GateHypothesis(ev HypothesisEvidence, th HypothesisThresholds) (HypothesisDecision, error) {
	if th.Novelty <= 0 || th.Feasibility <= 0 || th.Falsifiability <= 0 {
		return HypothesisDecision{}, errors.New("hypothesis: thresholds must be positive")
	}
	for name, v := range map[string]float64{"novelty": ev.Novelty, "feasibility": ev.Feasibility, "falsifiability": ev.Falsifiability} {
		if v < 0 || v > 1 {
			return HypothesisDecision{}, errors.New("hypothesis: " + name + " must be in [0,1]")
		}
	}
	var reasons []string
	if ev.Novelty < th.Novelty {
		reasons = append(reasons, "novelty below threshold")
	}
	if ev.Feasibility < th.Feasibility {
		reasons = append(reasons, "feasibility below threshold")
	}
	if ev.Falsifiability < th.Falsifiability {
		reasons = append(reasons, "falsifiability below threshold")
	}
	if ev.SourceReceipts < th.MinReceipts {
		reasons = append(reasons, "insufficient prior-work receipts")
	}
	if ev.Prediction == "" {
		reasons = append(reasons, "no testable prediction")
	}
	if !ev.Executable {
		reasons = append(reasons, "not executable with current providers/budget")
	}
	return HypothesisDecision{Pass: len(reasons) == 0, Reasons: reasons}, nil
}

// PostExecutionValue captures the ideation-execution gap: the same proposal
// scored before and after execution.
type PostExecutionValue struct {
	Before float64 `json:"before"`
	After  float64 `json:"after"`
}

// Drop returns the absolute and relative post-execution decline.
func (v PostExecutionValue) Drop() (absolute, relative float64) {
	absolute = v.Before - v.After
	if v.Before != 0 {
		relative = absolute / v.Before
	}
	return absolute, relative
}
