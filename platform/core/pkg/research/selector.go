package research

import (
	"errors"
	"math"
)

// Observation is one measured experiment point.
type Observation struct {
	X    []float64 `json:"x"`
	Y    float64   `json:"y"`
	Cost float64   `json:"cost,omitempty"`
}

// Candidate is one unmeasured experiment point.
type Candidate struct {
	ID   string    `json:"id"`
	X    []float64 `json:"x"`
	Cost float64   `json:"cost,omitempty"`
}

// Selection is the recommended candidate with its surrogate statistics.
type Selection struct {
	ID                  string  `json:"id"`
	PredictedMean       float64 `json:"predicted_mean"`
	PredictedStd        float64 `json:"predicted_std"`
	ExpectedImprovement float64 `json:"expected_improvement"`
	CostPenalty         float64 `json:"cost_penalty"`
	Score               float64 `json:"score"`
}

// SelectExperiment fits a small Gaussian process with an RBF kernel and picks
// the candidate with the best expected improvement (minimisation by default).
// It is intentionally bounded: at most 64 observations, at most 16 dimensions.
func SelectExperiment(obs []Observation, candidates []Candidate, costWeight float64, maximize bool) (Selection, error) {
	if len(obs) == 0 || len(candidates) == 0 {
		return Selection{}, errors.New("selector: observations and candidates are required")
	}
	if len(obs) > 64 {
		return Selection{}, errors.New("selector: at most 64 observations are supported")
	}
	dim := len(obs[0].X)
	if dim == 0 || dim > 16 {
		return Selection{}, errors.New("selector: 1..16 dimensions are supported")
	}
	xs := make([][]float64, len(obs))
	for i, o := range obs {
		if len(o.X) != dim || math.IsNaN(o.Y) || math.IsInf(o.Y, 0) {
			return Selection{}, errors.New("selector: inconsistent or non-finite observation")
		}
		xs[i] = o.X
	}
	for _, c := range candidates {
		if len(c.X) != dim {
			return Selection{}, errors.New("selector: candidate dimension mismatch")
		}
	}
	mean, std := normalizeX(xs)
	nx := make([][]float64, len(xs))
	for i, x := range xs {
		nx[i] = applyNorm(x, mean, std)
	}
	y := make([]float64, len(obs))
	mu := 0.0
	costs := make([]float64, len(obs))
	for i, o := range obs {
		y[i] = o.Y
		mu += o.Y
		costs[i] = o.Cost
	}
	mu /= float64(len(obs))
	best := y[0]
	for _, v := range y[1:] {
		if (maximize && v > best) || (!maximize && v < best) {
			best = v
		}
	}
	const noise = 1e-6
	const length = 0.5
	k := make([][]float64, len(nx))
	for i := range nx {
		k[i] = make([]float64, len(nx))
		for j := range nx {
			k[i][j] = rbf(nx[i], nx[j], length)
			if i == j {
				k[i][j] += noise
			}
		}
	}
	l, err := cholesky(k)
	if err != nil {
		return Selection{}, err
	}
	centered := make([]float64, len(y))
	for i := range y {
		centered[i] = y[i] - mu
	}
	alpha := cholSolve(l, centered)
	maxCost := 0.0
	for _, c := range costs {
		if c > maxCost {
			maxCost = c
		}
	}
	if costWeight <= 0 {
		costWeight = 0.1
	}
	var bestSel Selection
	bestScore := math.Inf(-1)
	for _, c := range candidates {
		z := applyNorm(c.X, mean, std)
		ks := make([]float64, len(nx))
		for i := range nx {
			ks[i] = rbf(z, nx[i], length)
		}
		meanPred := mu
		for i := range ks {
			meanPred += ks[i] * alpha[i]
		}
		zSolve := cholSolve(l, ks)
		// cholSolve(l, ks) solves K * zSolve = ks, so the GP posterior variance
		// is k(x*,x*) - ks^T K^{-1} ks = 1.0 - dot(ks, zSolve).
		v := 1.0
		for i, q := range zSolve {
			v -= ks[i] * q
		}
		if v < 1e-12 {
			v = 1e-12
		}
		stdPred := math.Sqrt(v)
		improvement := best - meanPred
		if maximize {
			improvement = meanPred - best
		}
		ei := expectedImprovement(improvement, stdPred)
		penalty := 0.0
		if maxCost > 0 {
			penalty = costWeight * c.Cost / maxCost
		}
		score := ei - penalty
		if score > bestScore {
			bestScore = score
			bestSel = Selection{ID: c.ID, PredictedMean: meanPred, PredictedStd: stdPred,
				ExpectedImprovement: ei, CostPenalty: penalty, Score: score}
		}
	}
	return bestSel, nil
}

// DecisionAwareSelection augments GP-EI with the posterior probability of
// meeting a claimability threshold (e.g. <= 1.6 mHa chemical accuracy) and
// Expected Value of Claimability per unit cost under a budget ceiling
// (Decision-Aware Bayesian Experimental Design, Lacuna direction 1938).
type DecisionAwareSelection struct {
	Selection
	ClaimabilityProb float64 `json:"claimability_prob"`
	EVoCPerDollar    float64 `json:"evoc_per_dollar"`
}

// DecisionAwareSelect picks the affordable candidate (c.Cost <= budgetUSD when
// budgetUSD > 0) maximizing Expected Value of Claimability:
//
//	EVoC = P(y meets claimThreshold) * (EI + 0.1 * std) / max(cost, 0.05)
func DecisionAwareSelect(
	obs []Observation,
	candidates []Candidate,
	claimThreshold float64,
	budgetUSD float64,
	maximize bool,
) (DecisionAwareSelection, error) {
	affordable := make([]Candidate, 0, len(candidates))
	for _, c := range candidates {
		if budgetUSD > 0 && c.Cost > budgetUSD {
			continue
		}
		affordable = append(affordable, c)
	}
	if len(affordable) == 0 {
		return DecisionAwareSelection{}, errors.New("selector: no candidate fits within budget_usd")
	}
	if len(obs) == 0 || len(obs) > 64 {
		return DecisionAwareSelection{}, errors.New("selector: 1..64 observations required")
	}
	dim := len(obs[0].X)
	if dim == 0 || dim > 16 {
		return DecisionAwareSelection{}, errors.New("selector: 1..16 dimensions required")
	}
	xs := make([][]float64, len(obs))
	for i, o := range obs {
		if len(o.X) != dim || math.IsNaN(o.Y) || math.IsInf(o.Y, 0) {
			return DecisionAwareSelection{}, errors.New("selector: inconsistent observation")
		}
		xs[i] = o.X
	}
	mean, std := normalizeX(xs)
	nx := make([][]float64, len(xs))
	for i, x := range xs {
		nx[i] = applyNorm(x, mean, std)
	}
	mu := 0.0
	best := obs[0].Y
	for _, o := range obs {
		mu += o.Y
		if (maximize && o.Y > best) || (!maximize && o.Y < best) {
			best = o.Y
		}
	}
	mu /= float64(len(obs))
	const noise = 1e-6
	const length = 0.5
	k := make([][]float64, len(nx))
	for i := range nx {
		k[i] = make([]float64, len(nx))
		for j := range nx {
			k[i][j] = rbf(nx[i], nx[j], length)
			if i == j {
				k[i][j] += noise
			}
		}
	}
	l, err := cholesky(k)
	if err != nil {
		return DecisionAwareSelection{}, err
	}
	centered := make([]float64, len(obs))
	for i, o := range obs {
		centered[i] = o.Y - mu
	}
	alpha := cholSolve(l, centered)

	var winner DecisionAwareSelection
	bestEVoC := math.Inf(-1)
	for _, c := range affordable {
		if len(c.X) != dim {
			return DecisionAwareSelection{}, errors.New("selector: candidate dimension mismatch")
		}
		z := applyNorm(c.X, mean, std)
		ks := make([]float64, len(nx))
		for i := range nx {
			ks[i] = rbf(z, nx[i], length)
		}
		meanPred := mu
		for i := range ks {
			meanPred += ks[i] * alpha[i]
		}
		zSolve := cholSolve(l, ks)
		v := 1.0
		for i, q := range zSolve {
			v -= ks[i] * q
		}
		if v < 1e-12 {
			v = 1e-12
		}
		stdPred := math.Sqrt(v)
		improvement := best - meanPred
		if maximize {
			improvement = meanPred - best
		}
		ei := expectedImprovement(improvement, stdPred)
		// Posterior probability of crossing claimThreshold.
		var zThresh float64
		if maximize {
			zThresh = (meanPred - claimThreshold) / stdPred
		} else {
			zThresh = (claimThreshold - meanPred) / stdPred
		}
		probClaim := 0.5 * math.Erfc(-zThresh/math.Sqrt2)
		denomCost := c.Cost
		if denomCost < 0.05 {
			denomCost = 0.05
		}
		evoc := probClaim * (ei + 0.1*stdPred) / denomCost
		if evoc > bestEVoC {
			bestEVoC = evoc
			winner = DecisionAwareSelection{
				Selection: Selection{
					ID:                  c.ID,
					PredictedMean:       meanPred,
					PredictedStd:        stdPred,
					ExpectedImprovement: ei,
					CostPenalty:         c.Cost,
					Score:               evoc,
				},
				ClaimabilityProb: probClaim,
				EVoCPerDollar:    evoc,
			}
		}
	}
	return winner, nil
}

func rbf(a, b []float64, length float64) float64 {
	d := 0.0
	for i := range a {
		q := a[i] - b[i]
		d += q * q
	}
	return math.Exp(-d / (2 * length * length))
}

func normalizeX(xs [][]float64) ([]float64, []float64) {
	dim := len(xs[0])
	mean := make([]float64, dim)
	std := make([]float64, dim)
	for d := 0; d < dim; d++ {
		for _, x := range xs {
			mean[d] += x[d]
		}
		mean[d] /= float64(len(xs))
		for _, x := range xs {
			q := x[d] - mean[d]
			std[d] += q * q
		}
		std[d] = math.Sqrt(std[d] / float64(len(xs)))
		if std[d] == 0 {
			std[d] = 1
		}
	}
	return mean, std
}

func applyNorm(x, mean, std []float64) []float64 {
	out := make([]float64, len(x))
	for i := range x {
		out[i] = (x[i] - mean[i]) / std[i]
	}
	return out
}

func cholesky(a [][]float64) ([][]float64, error) {
	n := len(a)
	l := make([][]float64, n)
	for i := range l {
		l[i] = make([]float64, n)
	}
	for i := 0; i < n; i++ {
		for j := 0; j <= i; j++ {
			sum := a[i][j]
			for k := 0; k < j; k++ {
				sum -= l[i][k] * l[j][k]
			}
			if i == j {
				if sum <= 0 || math.IsNaN(sum) {
					return nil, errors.New("selector: kernel matrix is not positive definite")
				}
				l[i][j] = math.Sqrt(sum)
			} else {
				l[i][j] = sum / l[j][j]
			}
		}
	}
	return l, nil
}

func cholSolve(l [][]float64, b []float64) []float64 {
	n := len(l)
	y := make([]float64, n)
	for i := 0; i < n; i++ {
		s := b[i]
		for k := 0; k < i; k++ {
			s -= l[i][k] * y[k]
		}
		y[i] = s / l[i][i]
	}
	x := make([]float64, n)
	for i := n - 1; i >= 0; i-- {
		s := y[i]
		for k := i + 1; k < n; k++ {
			s -= l[k][i] * x[k]
		}
		x[i] = s / l[i][i]
	}
	return x
}

func expectedImprovement(improvement, std float64) float64 {
	if std <= 0 {
		return math.Max(0, improvement)
	}
	z := improvement / std
	cdf := 0.5 * (1 + math.Erf(z/math.Sqrt2))
	pdf := math.Exp(-0.5*z*z) / math.Sqrt(2*math.Pi)
	return improvement*cdf + std*pdf
}
