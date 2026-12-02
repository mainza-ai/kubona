package metasearch

import "testing"

func TestEvaluateHarnessEditPublicProbes(t *testing.T) {
	base := ProbeMetrics{PassRate: 0.70, SafetyViolations: 0, MeanCostUSD: 1.00, SampleCount: 10}

	// Genuine uplift with safe cost promotes cleanly.
	good := ProbeMetrics{PassRate: 0.80, SafetyViolations: 0, MeanCostUSD: 1.10, SampleCount: 10}
	if dec := EvaluateHarnessEdit(DomainMemoryPolicy, base, good, 0.03); !dec.Promote {
		t.Fatalf("expected promotion, got %+v", dec)
	}

	// Safety regression must never promote.
	unsafe := ProbeMetrics{PassRate: 0.95, SafetyViolations: 1, MeanCostUSD: 0.90, SampleCount: 10}
	if dec := EvaluateHarnessEdit(DomainRole, base, unsafe, 0.02); dec.Promote {
		t.Fatalf("expected safety rejection, got %+v", dec)
	}

	// Cost blowup (> +25%) fails closed.
	expensive := ProbeMetrics{PassRate: 0.85, SafetyViolations: 0, MeanCostUSD: 1.50, SampleCount: 10}
	if dec := EvaluateHarnessEdit(DomainCoordination, base, expensive, 0.02); dec.Promote {
		t.Fatalf("expected cost-regression rejection, got %+v", dec)
	}
}
