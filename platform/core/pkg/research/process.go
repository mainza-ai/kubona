package research

import "errors"

// ProcessStep is one trace step with a verifier verdict.
type ProcessStep struct {
	Name     string  `json:"name"`
	Verified bool    `json:"verified"`
	Weight   float64 `json:"weight,omitempty"`
	Reason   string  `json:"reason,omitempty"`
}

// ProcessScore is a step-level evaluation, not an outcome-only score.
type ProcessScore struct {
	Steps     int      `json:"steps"`
	Verified  int      `json:"verified"`
	Weighted  float64  `json:"weighted"`
	FirstFail int      `json:"first_fail"`
	Eligible  bool     `json:"eligible"`
	Reasons   []string `json:"reasons,omitempty"`
}

// ScoreProcess requires every weighted step to be verified before a candidate
// is eligible. Weights default to 1; non-positive weights are rejected.
func ScoreProcess(steps []ProcessStep) (ProcessScore, error) {
	if len(steps) == 0 {
		return ProcessScore{}, errors.New("process: at least one step is required")
	}
	out := ProcessScore{FirstFail: -1}
	total := 0.0
	for i, s := range steps {
		w := s.Weight
		if w == 0 {
			w = 1
		}
		if w < 0 {
			return ProcessScore{}, errors.New("process: weights must be non-negative")
		}
		out.Steps++
		total += w
		if s.Verified {
			out.Verified++
			out.Weighted += w
		} else if out.FirstFail == -1 {
			out.FirstFail = i
			out.Reasons = append(out.Reasons, "step "+s.Name+" failed verification")
		}
	}
	if total > 0 {
		out.Weighted /= total
	}
	out.Eligible = out.Verified == out.Steps && out.Steps > 0
	if !out.Eligible && len(out.Reasons) == 0 {
		out.Reasons = append(out.Reasons, "not every step verified")
	}
	return out, nil
}

// RankedCandidate is one best-of-N candidate with its verifier and process
// scores.
type RankedCandidate struct {
	ID      string       `json:"id"`
	Outcome float64      `json:"outcome"`
	Process ProcessScore `json:"process"`
}

// RankBestOfN orders candidates by process eligibility/score first, then
// outcome. A candidate with a failed step never outranks a fully verified one.
func RankBestOfN(cands []RankedCandidate) ([]RankedCandidate, error) {
	if len(cands) == 0 {
		return nil, errors.New("process: at least one candidate is required")
	}
	out := append([]RankedCandidate(nil), cands...)
	for i := range out {
		if out[i].Process.Steps == 0 {
			return nil, errors.New("process: every candidate needs a process score")
		}
	}
	// Deterministic insertion sort keeps the comparison explicit.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0; j-- {
			a, b := out[j-1], out[j]
			better := b.Process.Eligible && !a.Process.Eligible
			if a.Process.Eligible == b.Process.Eligible {
				if b.Process.Weighted != a.Process.Weighted {
					better = b.Process.Weighted > a.Process.Weighted
				} else {
					better = b.Outcome > a.Outcome
				}
			}
			if !better {
				break
			}
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
	return out, nil
}
