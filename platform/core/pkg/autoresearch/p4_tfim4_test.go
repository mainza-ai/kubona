package autoresearch

// B-10: the ansatz harness optimizes against the resolved target for any
// width. Stage 1 used to hard-code the 2-qubit H2 Hamiltonian and zero every
// other width, so a 4-qubit target was never optimized.

import (
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/sandbox"
)

func TestStage1OptimizesFourQubitTarget(t *testing.T) {
	h, err := NewParameterizedAnsatzHarness(TFIM4TargetSpec())
	if err != nil {
		t.Fatalf("harness: %v", err)
	}
	parameterized := `
from qiskit import QuantumCircuit
from qiskit.circuit import Parameter

def build_circuit():
    qc = QuantumCircuit(4)
    ps = [Parameter(f'a{i}') for i in range(8)]
    for layer in range(2):
        for q in range(4):
            qc.ry(ps[layer * 4 + q], q)
        for q in range(3):
            qc.cz(q, q + 1)
    return qc
`
	// Same circuit with every angle fixed at zero: Stage 1 has nothing to
	// optimize, so its energy is the zero-theta baseline.
	zeroTheta := `
from qiskit import QuantumCircuit

def build_circuit():
    qc = QuantumCircuit(4)
    for layer in range(2):
        for q in range(4):
            qc.ry(0.0, q)
        for q in range(3):
            qc.cz(q, q + 1)
    return qc
`
	cfg := sandbox.DefaultConfig()
	cfg.Timeout = 30 * time.Second
	cfg.AllowHostFallback = true
	runner := sandbox.NewSandboxRunnerWithConfig(cfg)

	opt, err := h.Evaluate(runner, parameterized)
	if err != nil || !opt.Valid {
		t.Fatalf("parameterized evaluate: err=%v res=%+v", err, opt)
	}
	base, err := h.Evaluate(runner, zeroTheta)
	if err != nil || !base.Valid {
		t.Fatalf("zero-theta evaluate: err=%v res=%+v", err, base)
	}
	if base.PhysicalValue-opt.PhysicalValue <= 0.5 {
		t.Fatalf("optimized TFIM-4 energy (%.5f) must beat zero-theta (%.5f) by > 0.5",
			opt.PhysicalValue, base.PhysicalValue)
	}
}
