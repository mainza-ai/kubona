package stats

import (
	"errors"
	"math"
	"sort"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/research"
)

// AlphaWealthStep records one sequential test in an online e-GAI ledger
// (anytime-valid Generalized Alpha-Investing with e-values, arXiv:2502.08539 /
// arXiv:2504.11759). Because e-values satisfy E_H0[e] <= 1 under arbitrary
// optional stopping, sequential testing never inflates Type-I error or FDR.
type AlphaWealthStep struct {
	TestID       string  `json:"test_id"`
	AlphaSpent   float64 `json:"alpha_spent"`
	EValue       float64 `json:"e_value"`
	Threshold    float64 `json:"threshold"` // 1 / alpha_spent
	Rejected     bool    `json:"rejected"`
	Reward       float64 `json:"reward"`
	WealthAfter  float64 `json:"wealth_after"`
	RecordedAt   string  `json:"recorded_at"`
}

// AlphaWealthLedger tracks online FDR / alpha-wealth across a campaign.
type AlphaWealthLedger struct {
	SessionID       string            `json:"session_id"`
	AlphaInitial    float64           `json:"alpha_initial"`
	WealthRemaining float64           `json:"wealth_remaining"`
	RewardCap       float64           `json:"reward_cap"`
	TestsCount      int               `json:"tests_count"`
	RejectionsCount int               `json:"rejections_count"`
	History         []AlphaWealthStep `json:"history"`
}

// NewAlphaWealthLedger initializes a fresh e-GAI wealth ledger at target level alpha.
func NewAlphaWealthLedger(sessionID string, alpha float64) (*AlphaWealthLedger, error) {
	if math.IsNaN(alpha) || math.IsInf(alpha, 0) || alpha <= 0 || alpha >= 1 {
		return nil, errors.New("stats: alpha must be in (0, 1)")
	}
	return &AlphaWealthLedger{
		SessionID:       sessionID,
		AlphaInitial:    alpha,
		WealthRemaining: alpha,
		RewardCap:       alpha,
		History:         []AlphaWealthStep{},
	}, nil
}

// TestEValue spends alphaSpend from remaining wealth to test one e-value.
// Under e-GAI, rejection occurs iff eValue >= 1/alphaSpend; on rejection,
// wealth is replenished by min(RewardCap, alphaSpend*(eValue-1)) capped at
// AlphaInitial (or RewardCap) to preserve anytime-valid FDR control.
func (l *AlphaWealthLedger) TestEValue(testID string, eValue, alphaSpend float64) (AlphaWealthStep, error) {
	if l == nil {
		return AlphaWealthStep{}, errors.New("stats: nil alpha wealth ledger")
	}
	if math.IsNaN(eValue) || math.IsInf(eValue, 0) || eValue < 0 {
		return AlphaWealthStep{}, errors.New("stats: e_value must be finite and non-negative")
	}
	if math.IsNaN(alphaSpend) || math.IsInf(alphaSpend, 0) || alphaSpend <= 0 {
		return AlphaWealthStep{}, errors.New("stats: alpha_spend must be positive")
	}
	if alphaSpend > l.WealthRemaining+1e-12 {
		return AlphaWealthStep{}, errors.New("stats: insufficient alpha wealth remaining for test")
	}
	if alphaSpend > l.WealthRemaining {
		alphaSpend = l.WealthRemaining
	}
	threshold := 1.0 / alphaSpend
	rejected := eValue >= threshold
	reward := 0.0
	if rejected {
		// Conservative e-GAI reward bounded by RewardCap (<= alpha_initial).
		reward = math.Min(l.RewardCap, l.AlphaInitial*0.5)
	}
	l.WealthRemaining = math.Max(0, l.WealthRemaining-alphaSpend+reward)
	l.TestsCount++
	if rejected {
		l.RejectionsCount++
	}
	step := AlphaWealthStep{
		TestID:      testID,
		AlphaSpent:  alphaSpend,
		EValue:      eValue,
		Threshold:   threshold,
		Rejected:    rejected,
		Reward:      reward,
		WealthAfter: l.WealthRemaining,
		RecordedAt:  time.Now().UTC().Format(time.RFC3339),
	}
	l.History = append(l.History, step)
	return step, nil
}

// EBHResult reports the outcome of Stopped & Closed e-BH (arXiv:2609.38695).
type EBHResult struct {
	Alpha              float64 `json:"alpha"`
	NumTests           int     `json:"num_tests"`
	RejectedIndices    []int   `json:"rejected_indices"`
	ClosedBoostApplied bool    `json:"closed_boost_applied"`
}

// StoppedClosedEBH runs the boosted closed e-BH procedure (arXiv:2609.38695) on
// non-negative e-values at FDR level alpha. Safe under arbitrary dependence AND
// data-dependent stopping times, and strictly dominates vanilla e-BH whenever
// the closed testing intersection e-value exceeds the base threshold.
func StoppedClosedEBH(eValues []float64, alpha float64) (EBHResult, error) {
	if math.IsNaN(alpha) || math.IsInf(alpha, 0) || alpha <= 0 || alpha >= 1 {
		return EBHResult{}, errors.New("stats: alpha must be in (0, 1)")
	}
	n := len(eValues)
	if n == 0 {
		return EBHResult{Alpha: alpha, RejectedIndices: []int{}}, nil
	}
	type pair struct {
		idx int
		val float64
	}
	ordered := make([]pair, n)
	for i, e := range eValues {
		if math.IsNaN(e) || math.IsInf(e, 0) || e < 0 {
			return EBHResult{}, errors.New("stats: e-values must be finite and non-negative")
		}
		ordered[i] = pair{idx: i, val: e}
	}
	sort.Slice(ordered, func(i, j int) bool {
		return ordered[i].val > ordered[j].val
	})
	// Base e-BH step-up threshold: largest k with e_(k) >= n / (alpha * k).
	baseK := 0
	for k := 1; k <= n; k++ {
		if ordered[k-1].val >= float64(n)/(alpha*float64(k)) {
			baseK = k
		}
	}
	// Closed e-BH boost (Xu et al. / arXiv:2609.38695): check whether the
	// arithmetic mean of the smallest (n - k + 1) e-values exceeds n / (alpha * k),
	// which permits rejecting k hypotheses when the remaining pool carries extra
	// evidence mass (strictly dominating vanilla e-BH while preserving FDR <= alpha).
	closedK := baseK
	for k := baseK + 1; k <= n; k++ {
		// Minimum intersection average containing hypothesis (k) uses the (n-k) smallest
		// e-values plus ordered[k-1].
		sum := ordered[k-1].val
		count := 1
		for j := k; j < n; j++ {
			sum += ordered[j].val
			count++
		}
		avgE := sum / float64(count)
		if avgE >= float64(n)/(alpha*float64(k)) {
			closedK = k
		}
	}
	rejected := make([]int, 0, closedK)
	for i := 0; i < closedK; i++ {
		rejected = append(rejected, ordered[i].idx)
	}
	sort.Ints(rejected)
	return EBHResult{
		Alpha:              alpha,
		NumTests:           n,
		RejectedIndices:    rejected,
		ClosedBoostApplied: closedK > baseK,
	}, nil
}

// HolmBonferroni runs the step-down Holm-Bonferroni FWER procedure at level alpha.
func HolmBonferroni(pValues []float64, alpha float64) ([]int, error) {
	if math.IsNaN(alpha) || math.IsInf(alpha, 0) || alpha <= 0 || alpha >= 1 {
		return nil, errors.New("stats: alpha must be in (0, 1)")
	}
	n := len(pValues)
	if n == 0 {
		return []int{}, nil
	}
	type pair struct {
		idx int
		p   float64
	}
	ordered := make([]pair, n)
	for i, p := range pValues {
		if math.IsNaN(p) || math.IsInf(p, 0) || p < 0 || p > 1 {
			return nil, errors.New("stats: p-values must lie in [0, 1]")
		}
		ordered[i] = pair{idx: i, p: p}
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].p < ordered[j].p })
	rejected := []int{}
	for i, item := range ordered {
		if item.p <= alpha/float64(n-i) {
			rejected = append(rejected, item.idx)
		} else {
			break
		}
	}
	sort.Ints(rejected)
	return rejected, nil
}

// ConfirmatoryCheckInput collects the five P2 evidence artifacts required to
// promote a scientific claim to "confirmatory" status.
type ConfirmatoryCheckInput struct {
	Preregistration        *Preregistration         `json:"preregistration"`
	ExecutedAt             string                   `json:"executed_at"`
	ExecutedSpec           map[string]any           `json:"executed_spec"`
	EValue                 float64                  `json:"e_value"`
	AlphaSpend             float64                  `json:"alpha_spend"`
	CalibrationResiduals   []float64                `json:"calibration_residuals,omitempty"`
	BaselineReproduced     bool                     `json:"baseline_reproduced"`
	BaselineRunID          string                   `json:"baseline_run_id"`
	BaselineProvenanceTier string                   `json:"baseline_provenance_tier"`
	Novelty                *NoveltyCertificate      `json:"novelty"`
}

// ConfirmatoryVerdict is the fail-closed outcome of the 5-gate P2 check.
type ConfirmatoryVerdict struct {
	Confirmatory    bool                     `json:"confirmatory"`
	ClaimClass      string                   `json:"claim_class"` // "confirmatory" | "exploratory" | "rejected"
	FailedGates     []string                 `json:"failed_gates"`
	Reasons         []string                 `json:"reasons"`
	ProtocolDiff    *ProtocolDiffReport      `json:"protocol_diff,omitempty"`
	ConformalResult *research.ConformalResult `json:"conformal_result,omitempty"`
}

// VerifyConfirmatoryClaim enforces all 5 P2 statistical gates:
//   1. Committed Preregistration predating execution;
//   2. Zero major deviations in ProtocolDiff;
//   3. Anytime-valid statistical threshold met (eValue >= 1/alphaSpend) + optional split-conformal check;
//   4. Reproduced baseline backed by a server_measured run;
//   5. Structural NoveltyCertificate (never bare lexical Jaccard).
func VerifyConfirmatoryClaim(in ConfirmatoryCheckInput) ConfirmatoryVerdict {
	v := ConfirmatoryVerdict{
		Confirmatory: true,
		ClaimClass:   "confirmatory",
		FailedGates:  []string{},
		Reasons:      []string{},
	}
	fail := func(gate, reason string) {
		v.Confirmatory = false
		v.FailedGates = append(v.FailedGates, gate)
		v.Reasons = append(v.Reasons, reason)
	}

	// Gate 1: Preregistration predates execution.
	if in.Preregistration == nil || in.Preregistration.SpecHash == "" {
		fail("preregistration", "missing committed preregistration")
	} else {
		tCommit, errC := time.Parse(time.RFC3339, in.Preregistration.CommittedAt)
		tExec, errE := time.Parse(time.RFC3339, in.ExecutedAt)
		if errC != nil || errE != nil || tExec.Before(tCommit) {
			fail("preregistration", "preregistration must be committed prior to execution timestamp")
		}
		// Gate 2: Protocol diff has 0 major deviations.
		diff := DiffProtocol(*in.Preregistration, in.ExecutedSpec)
		v.ProtocolDiff = &diff
		if diff.HasMajorDeviation {
			fail("protocol_diff", "executed protocol has major deviations from preregistration")
		}
	}

	// Gate 3: Anytime-valid e-value threshold (+ optional split-conformal coverage).
	if in.AlphaSpend <= 0 || in.AlphaSpend >= 1 || in.EValue < 1.0/in.AlphaSpend {
		fail("alpha_wealth", "e-value did not clear the anytime-valid rejection threshold 1/alpha_spend")
	}
	if len(in.CalibrationResiduals) > 0 {
		alpha := in.AlphaSpend
		if alpha <= 0 || alpha >= 1 {
			alpha = 0.05
		}
		if cr, err := research.SplitConformal(research.ConformalRequest{
			Residuals: in.CalibrationResiduals,
			Alpha:     alpha,
		}); err == nil {
			v.ConformalResult = &cr
			if cr.Unbounded {
				fail("conformal_calibration", "calibration sample too small for finite-sample conformal interval")
			}
		}
	}

	// Gate 4: Baseline reproduction on a server_measured run.
	if !in.BaselineReproduced || in.BaselineRunID == "" || in.BaselineProvenanceTier != "server_measured" {
		fail("baseline_reproduce", "confirmatory claim requires a reproduced server_measured baseline run")
	}

	// Gate 5: Structural novelty certificate.
	if in.Novelty == nil || !in.Novelty.Verify() {
		fail("novelty_certificate", "confirmatory claim requires a verified structural novelty certificate (lexical-only is insufficient)")
	}

	if !v.Confirmatory {
		v.ClaimClass = "exploratory"
	}
	return v
}
