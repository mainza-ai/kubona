package autoresearch

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/sandbox"
)

func TestParameterizedAnsatzHarnessRejectsInvalidSpecs(t *testing.T) {
	if _, err := NewParameterizedAnsatzHarness(AnsatzTargetSpec{}); err == nil {
		t.Fatal("expected error on empty target spec")
	}
	if _, err := NewParameterizedAnsatzHarness(AnsatzTargetSpec{
		Name:       "bad-pauli",
		PauliTerms: []PauliTerm{{Pauli: "IQ", Coeff: 1.0}},
	}); err == nil {
		t.Fatal("expected error on invalid Pauli char")
	}
	if _, err := NewParameterizedAnsatzHarness(AnsatzTargetSpec{
		Name:       "bad-width",
		PauliTerms: []PauliTerm{{Pauli: "II", Coeff: 1.0}, {Pauli: "ZZZ", Coeff: -1.0}},
	}); err == nil {
		t.Fatal("expected error on mismatched Pauli width")
	}
}

func TestParameterizedAnsatzHarnessEvaluatesNonH2Target(t *testing.T) {
	hHeH, err := NewParameterizedAnsatzHarness(HeHPlusTargetSpec())
	if err != nil {
		t.Fatalf("NewParameterizedAnsatzHarness(HeH+): %v", err)
	}
	if !strings.Contains(hHeH.FixedSetup(), "HeH+") {
		t.Fatalf("FixedSetup did not reflect HeH+: %s", hHeH.FixedSetup())
	}

	hH2 := NewAnsatzSearchHarness(0)

	ansatzCode := `
from qiskit import QuantumCircuit
from qiskit.circuit import Parameter

def build_circuit():
    qc = QuantumCircuit(2)
    t0 = Parameter('t0')
    qc.ry(t0, 0)
    qc.cx(0, 1)
    qc.rz(t0, 1)
    return qc
`
	cfg := sandbox.DefaultConfig()
	cfg.Timeout = 15 * time.Second
	cfg.AllowHostFallback = true
	runner := sandbox.NewSandboxRunnerWithConfig(cfg)

	resHeH, err := hHeH.Evaluate(runner, ansatzCode)
	if err != nil || !resHeH.Valid {
		t.Fatalf("HeH+ evaluate failed: err=%v res=%+v", err, resHeH)
	}
	resH2, err := hH2.Evaluate(runner, ansatzCode)
	if err != nil || !resH2.Valid {
		t.Fatalf("H2 evaluate failed: err=%v res=%+v", err, resH2)
	}
	// The exact same ansatz MUST yield genuinely different energies under HeH+ vs H2.
	if math.Abs(resHeH.PhysicalValue-resH2.PhysicalValue) < 0.1 {
		t.Fatalf("expected distinct physical energies for HeH+ (%.5f) vs H2 (%.5f)",
			resHeH.PhysicalValue, resH2.PhysicalValue)
	}
	if math.Abs(resHeH.ReferenceValue-HeHPlusTargetSpec().TargetFCI) > 1e-4 {
		t.Fatalf("expected HeH+ reference value %.5f, got %.5f",
			HeHPlusTargetSpec().TargetFCI, resHeH.ReferenceValue)
	}
}
