package stats

// Clopper–Pearson exact binomial intervals and shot-power planning.
//
// C-11 uses these to refuse an under-powered simulation review: a proposed
// shot count must narrow the interval enough to separate the candidate from
// the recorded baseline, otherwise the cycle is spending compute on a result
// that cannot discriminate.

import (
	"errors"
	"math"
)

// betaContinuedFraction evaluates the incomplete beta function I_x(a,b)
// with the modified Lentz method (Numerical Recipes 6.4).
func betaContinuedFraction(a, b, x float64) float64 {
	const maxIter = 300
	const eps = 3e-14
	const fpMin = 1e-300

	qab := a + b
	qap := a + 1
	qam := a - 1
	c := 1.0
	d := 1 - qab*x/qap
	if math.Abs(d) < fpMin {
		d = fpMin
	}
	d = 1 / d
	h := d
	for m := 1; m <= maxIter; m++ {
		mf := float64(m)
		m2 := 2 * mf
		aa := mf * (b - mf) * x / ((qam + m2) * (a + m2))
		d = 1 + aa*d
		if math.Abs(d) < fpMin {
			d = fpMin
		}
		c = 1 + aa/c
		if math.Abs(c) < fpMin {
			c = fpMin
		}
		d = 1 / d
		h *= d * c
		aa = -(a + mf) * (qab + mf) * x / ((a + m2) * (qap + m2))
		d = 1 + aa*d
		if math.Abs(d) < fpMin {
			d = fpMin
		}
		c = 1 + aa/c
		if math.Abs(c) < fpMin {
			c = fpMin
		}
		d = 1 / d
		del := d * c
		h *= del
		if math.Abs(del-1) < eps {
			return h
		}
	}
	return h
}

func betaContinuedFractionFull(a, b, x float64) (float64, error) {
	if math.IsNaN(a) || math.IsNaN(b) || math.IsNaN(x) || a <= 0 || b <= 0 || x < 0 || x > 1 {
		return 0, errors.New("invalid beta parameters")
	}
	if x == 0 {
		return 0, nil
	}
	if x == 1 {
		return 1, nil
	}
	lga, _ := math.Lgamma(a)
	lgb, _ := math.Lgamma(b)
	lgab, _ := math.Lgamma(a + b)
	bt := math.Exp(lgab - lga - lgb + a*math.Log(x) + b*math.Log1p(-x))
	if x < (a+1)/(a+b+2) {
		return bt * betaContinuedFraction(a, b, x) / a, nil
	}
	return 1 - bt*betaContinuedFraction(b, a, 1-x)/b, nil
}

// BetaQuantile returns the inverse regularized incomplete beta at p.
func BetaQuantile(p, a, b float64) (float64, error) {
	if math.IsNaN(p) || p <= 0 || p >= 1 || a <= 0 || b <= 0 {
		return 0, errors.New("invalid beta parameters")
	}
	lo, hi := 0.0, 1.0
	for i := 0; i < 120; i++ {
		mid := (lo + hi) / 2
		cdf, err := betaContinuedFractionFull(a, b, mid)
		if err != nil {
			return 0, err
		}
		if cdf < p {
			lo = mid
		} else {
			hi = mid
		}
	}
	return (lo + hi) / 2, nil
}

// ClopperPearson returns the two-sided exact binomial interval for
// errors/shot at the requested confidence level (e.g. 0.95).
func ClopperPearson(errors, shots int64, level float64) (low, high float64, ok bool) {
	if shots <= 0 || errors < 0 || errors > shots {
		return 0, 0, false
	}
	if level <= 0 || level >= 1 {
		level = 0.95
	}
	alpha := 1 - level
	x := float64(errors)
	n := float64(shots)
	if errors == 0 {
		low = 0
	} else {
		l, err := BetaQuantile(alpha/2, x, n-x+1)
		if err != nil {
			return 0, 0, false
		}
		low = l
	}
	if errors == shots {
		high = 1
	} else {
		h, err := BetaQuantile(1-alpha/2, x+1, n-x)
		if err != nil {
			return 0, 0, false
		}
		high = h
	}
	return low, high, true
}

// RequiredShotsForHalfWidth finds the smallest shot count whose expected
// Clopper–Pearson half-width at rate p is at most halfWidth.
func RequiredShotsForHalfWidth(p, halfWidth, level float64) int64 {
	if p <= 0 || p >= 1 || halfWidth <= 0 {
		return -1
	}
	if level <= 0 || level >= 1 {
		level = 0.95
	}
	halfWidthAt := func(shots int64) float64 {
		errs := int64(math.Round(p * float64(shots)))
		if errs < 0 {
			errs = 0
		}
		if errs > shots {
			errs = shots
		}
		lo, hi, ok := ClopperPearson(errs, shots, level)
		if !ok {
			return math.Inf(1)
		}
		return (hi - lo) / 2
	}
	lo, hi := int64(8), int64(8)
	for halfWidthAt(hi) > halfWidth {
		lo = hi
		hi *= 2
		if hi > 1<<30 {
			return -1
		}
	}
	for lo+1 < hi {
		mid := (lo + hi) / 2
		if halfWidthAt(mid) <= halfWidth {
			hi = mid
		} else {
			lo = mid
		}
	}
	return hi
}
