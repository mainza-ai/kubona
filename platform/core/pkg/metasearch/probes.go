package metasearch

import "fmt"

// EditDomain classifies harness edits for SciMARS isolated Public Probes
// (arXiv:2611.12552): each structural dimension must clear its own held-out
// probe without regressing safety or cost before promotion.
type EditDomain string

const (
	DomainRole         EditDomain = "role"
	DomainCoordination EditDomain = "coordination"
	DomainMemoryPolicy EditDomain = "memory_policy"
)

// ProbeMetrics captures held-out evaluation metrics for a baseline or candidate
// harness configuration.
type ProbeMetrics struct {
	PassRate         float64 `json:"pass_rate"`          // [0, 1]
	SafetyViolations int     `json:"safety_violations"`  // must stay 0
	MeanCostUSD      float64 `json:"mean_cost_usd"`      // >= 0
	SampleCount      int     `json:"sample_count"`       // held-out probe cases
}

// ProbeDecision records whether a harness edit cleared its isolated probe.
type ProbeDecision struct {
	Domain    EditDomain `json:"domain"`
	Promote   bool       `json:"promote"`
	Uplift    float64    `json:"uplift"`
	CostDelta float64    `json:"cost_delta_usd"`
	Reason    string     `json:"reason"`
}

// EvaluateHarnessEdit gates a Role, Coordination, or Memory-Policy harness edit
// against held-out Public Probe metrics. Requires at least 5 probe samples,
// zero safety regressions, strictly positive pass-rate uplift (>= minUplift),
// and bounded cost growth (<= 25% above baseline when baseline > 0).
func EvaluateHarnessEdit(
	domain EditDomain,
	baseline ProbeMetrics,
	candidate ProbeMetrics,
	minUplift float64,
) ProbeDecision {
	if minUplift <= 0 {
		minUplift = 0.02
	}
	uplift := candidate.PassRate - baseline.PassRate
	costDelta := candidate.MeanCostUSD - baseline.MeanCostUSD
	dec := ProbeDecision{
		Domain:    domain,
		Uplift:    uplift,
		CostDelta: costDelta,
	}
	if domain != DomainRole && domain != DomainCoordination && domain != DomainMemoryPolicy {
		dec.Reason = fmt.Sprintf("unsupported edit domain %q", domain)
		return dec
	}
	if candidate.SampleCount < 5 || baseline.SampleCount < 5 {
		dec.Reason = "insufficient held-out probe samples (minimum 5 required)"
		return dec
	}
	if candidate.SafetyViolations > baseline.SafetyViolations || candidate.SafetyViolations > 0 {
		dec.Reason = fmt.Sprintf("safety regression detected (%d violations)", candidate.SafetyViolations)
		return dec
	}
	if uplift < minUplift {
		dec.Reason = fmt.Sprintf("insufficient uplift %.3f < %.3f threshold", uplift, minUplift)
		return dec
	}
	if baseline.MeanCostUSD > 0 && candidate.MeanCostUSD > baseline.MeanCostUSD*1.25 {
		dec.Reason = fmt.Sprintf("cost regression %.2f exceeds +25%% budget cap over %.2f", candidate.MeanCostUSD, baseline.MeanCostUSD)
		return dec
	}
	dec.Promote = true
	dec.Reason = fmt.Sprintf("cleared %s public probe (+%.1f%% uplift, 0 safety violations)", domain, uplift*100)
	return dec
}
