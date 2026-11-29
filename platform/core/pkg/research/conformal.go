package research

import (
	"errors"
	"math"
	"sort"
)

// ConformalRequest calibrates a split-conformal interval from absolute
// residuals (|y - yhat|) and optionally reports intervals for predictions.
type ConformalRequest struct {
	Residuals   []float64 `json:"residuals"`
	Predictions []float64 `json:"predictions,omitempty"`
	Alpha       float64   `json:"alpha"`
}

// Interval is one prediction interval.
type Interval struct {
	Prediction float64 `json:"prediction"`
	Lower      float64 `json:"lower"`
	Upper      float64 `json:"upper"`
}

// ConformalResult carries the finite-sample quantile, empirical coverage, and
// the honest small-sample warning. A +Inf quantile means the requested
// coverage is not attainable with these calibration points.
type ConformalResult struct {
	Alpha     float64    `json:"alpha"`
	N         int        `json:"n"`
	Quantile  float64    `json:"quantile"`
	Coverage  float64    `json:"coverage"`
	Intervals []Interval `json:"intervals,omitempty"`
	Warning   string     `json:"warning,omitempty"`
}

// SplitConformal computes the split-conformal absolute-residual quantile.
// Rank = ceil((n+1)(1-alpha)); if the rank exceeds n the interval is infinite
// and the result says so rather than pretending to a guarantee it cannot meet.
func SplitConformal(req ConformalRequest) (ConformalResult, error) {
	if len(req.Residuals) == 0 {
		return ConformalResult{}, errors.New("conformal: residuals are required")
	}
	if math.IsNaN(req.Alpha) || math.IsInf(req.Alpha, 0) || req.Alpha <= 0 || req.Alpha >= 1 {
		return ConformalResult{}, errors.New("conformal: alpha must be in (0,1)")
	}
	res := make([]float64, 0, len(req.Residuals))
	for _, r := range req.Residuals {
		if math.IsNaN(r) || math.IsInf(r, 0) || r < 0 {
			return ConformalResult{}, errors.New("conformal: residuals must be finite and non-negative")
		}
		res = append(res, r)
	}
	sort.Float64s(res)
	n := len(res)
	rank := int(math.Ceil(float64(n+1) * (1 - req.Alpha)))
	out := ConformalResult{Alpha: req.Alpha, N: n}
	if rank > n {
		out.Quantile = math.Inf(1)
		out.Coverage = 1
		out.Warning = "finite-sample coverage requires more calibration points than provided; interval is unbounded"
	} else {
		out.Quantile = res[rank-1]
		covered := 0
		for _, r := range res {
			if r <= out.Quantile {
				covered++
			}
		}
		out.Coverage = float64(covered) / float64(n)
	}
	for _, p := range req.Predictions {
		lo, hi := p-out.Quantile, p+out.Quantile
		out.Intervals = append(out.Intervals, Interval{Prediction: p, Lower: lo, Upper: hi})
	}
	return out, nil
}
