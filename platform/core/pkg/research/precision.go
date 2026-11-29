package research

import (
	"errors"
	"math"
)

// PrecisionRequest is a variance-targeted shot allocation problem.
type PrecisionRequest struct {
	Mean            float64 `json:"mean"`
	Variance        float64 `json:"variance"`
	TargetHalfWidth float64 `json:"target_half_width"`
	MinShots        int     `json:"min_shots"`
	MaxShots        int     `json:"max_shots"`
	Z               float64 `json:"z,omitempty"`
}

// PrecisionPlan is the next allocation and its honest stopping reason.
type PrecisionPlan struct {
	Shots             int     `json:"shots"`
	ExpectedHalfWidth float64 `json:"expected_half_width"`
	Stop              bool    `json:"stop"`
	Reason            string  `json:"reason"`
}

// PlanPrecision chooses the smallest shot count that meets the target normal
// half-width, capped by MaxShots. A capped plan says the target is not met; it
// never reports a narrower interval than the statistics support.
func PlanPrecision(req PrecisionRequest) (PrecisionPlan, error) {
	if req.TargetHalfWidth <= 0 || math.IsNaN(req.TargetHalfWidth) || math.IsInf(req.TargetHalfWidth, 0) {
		return PrecisionPlan{}, errors.New("precision: target_half_width must be positive and finite")
	}
	if math.IsNaN(req.Variance) || math.IsInf(req.Variance, 0) || req.Variance < 0 {
		return PrecisionPlan{}, errors.New("precision: variance must be finite and non-negative")
	}
	if req.MinShots < 1 || req.MaxShots < req.MinShots {
		return PrecisionPlan{}, errors.New("precision: require 1 <= min_shots <= max_shots")
	}
	z := req.Z
	if z <= 0 {
		z = 1.959963984540054 // 95% normal
	}
	if req.Variance == 0 {
		return PrecisionPlan{Shots: req.MinShots, ExpectedHalfWidth: 0, Stop: true, Reason: "zero variance; minimum shots suffice"}, nil
	}
	need := int(math.Ceil(z * z * req.Variance / (req.TargetHalfWidth * req.TargetHalfWidth)))
	if need < req.MinShots {
		need = req.MinShots
	}
	if need > req.MaxShots {
		w := z * math.Sqrt(req.Variance/float64(req.MaxShots))
		return PrecisionPlan{Shots: req.MaxShots, ExpectedHalfWidth: w, Stop: true,
			Reason: "budget cap reached; target half-width not met"}, nil
	}
	w := z * math.Sqrt(req.Variance/float64(need))
	return PrecisionPlan{Shots: need, ExpectedHalfWidth: w, Stop: false,
		Reason: "target met; allocate next batch"}, nil
}
