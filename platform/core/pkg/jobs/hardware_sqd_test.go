package jobs

import (
	"encoding/json"
	"strings"
	"testing"
)

func sqdHardwareParams() HardwareExperimentParams {
	return HardwareExperimentParams{
		Kind:                "vqe_hardware",
		Molecule:            "N2",
		BondDistance:        1.1,
		Layers:              1,
		Shots:               4096,
		Seed:                7,
		Theta:               []float64{0.1, 0.2, 0.3, 0.4},
		PauliCoefficients:   map[string]float64{"II": -1.0, "ZZ": 0.2},
		FCIExactEnergy:      -107.5,
		Provider:            "ibm-qiskit",
		RequestedBackend:    "ibm_fez",
		QASM:                "OPENQASM 2.0;\ninclude \"qelib1.inc\";\nqreg q[4];\ncx q[0],q[1];\n",
		FidelityQASM:        "OPENQASM 2.0;\ninclude \"qelib1.inc\";\nqreg q[4];\ncx q[0],q[1];\n",
		Mitigation:          "SQD",
		SQDBatches:          6,
		SQDMaxSubspaceDim:   128,
		SQDIterations:       4,
		SQDBasis:            "sto-3g",
		SQDCharge:           0,
		SQDSpin:             0,
		SQDAtom:             "N 0 0 0; N 0 0 1.1",
		SQDIntegrals:        map[string]any{"e_core": 1.0},
		MaxCostUSD:          8.0,
		CallerJurisdictions: []string{"US"},
	}
}

func TestHardwareSQDParamsBindingAndValidation(t *testing.T) {
	r, cleanup := setupRunner(t, &fakeBridge{})
	defer cleanup()
	base := sqdHardwareParams()
	seedSignedMandateReceipt(t, r.ledger, "sess-1", "sqd-parent-receipt", "default",
		CanonicalHardwareExperimentBinding("sess-1", base), 8.0)
	base.MandateRef = "sqd-parent-receipt"
	raw, _ := json.Marshal(base)
	if _, _, err := r.planHardwareExperiment("default", "sess-1", "hardware_experiment", raw); err != nil {
		t.Fatalf("valid SQD hardware params refused: %v", err)
	}
	bBase := CanonicalHardwareExperimentBinding("sess-1", base)
	// SQD-specific settings must alter the parent mandate binding.
	changed := base
	changed.SQDBatches = 8
	if CanonicalHardwareExperimentBinding("sess-1", changed) == bBase {
		t.Fatal("sqd_batches change must alter the parent mandate binding")
	}
	changed = base
	changed.SQDMaxSubspaceDim = 64
	if CanonicalHardwareExperimentBinding("sess-1", changed) == bBase {
		t.Fatal("sqd_max_subspace_dim change must alter the parent mandate binding")
	}
	changed = base
	changed.SQDIntegrals = map[string]any{"e_core": 2.0}
	if CanonicalHardwareExperimentBinding("sess-1", changed) == bBase {
		t.Fatal("sqd_integrals change must alter the parent mandate binding")
	}
	// Invalid fields fail closed before any dispatch/mandate.
	bad := []struct {
		name string
		mut  func(*HardwareExperimentParams)
		want string
	}{
		{"batches", func(p *HardwareExperimentParams) { p.SQDBatches = 17 }, "sqd_batches"},
		{"maxdim", func(p *HardwareExperimentParams) { p.SQDMaxSubspaceDim = 2 }, "sqd_max_subspace_dim"},
		{"iterations", func(p *HardwareExperimentParams) { p.SQDIterations = 21 }, "sqd_iterations"},
		{"basis", func(p *HardwareExperimentParams) { p.SQDBasis = "made-up" }, "sqd_basis"},
		{"charge", func(p *HardwareExperimentParams) { p.SQDCharge = 3 }, "sqd_charge"},
		{"spin", func(p *HardwareExperimentParams) { p.SQDSpin = 5 }, "sqd_spin"},
		{"anchor", func(p *HardwareExperimentParams) { p.FCIExactEnergy = 0 }, "fci_exact_energy"},
	}
	for _, tc := range bad {
		p := base
		tc.mut(&p)
		raw, _ := json.Marshal(p)
		_, _, err := r.planHardwareExperiment("default", "sess-1", "hardware_experiment", raw)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: expected refusal mentioning %q, got %v", tc.name, tc.want, err)
		}
	}
	// SQD is VQE-parent only; QAOA/PES hardware refuses.
	q := base
	q.Kind = "qaoa_hardware"
	q.Nodes = 2
	q.Edges = [][2]int{{0, 1}}
	q.OptimalCut = 1
	rawQ, _ := json.Marshal(q)
	if _, _, err := r.planHardwareExperiment("default", "sess-1", "qaoa_hardware", rawQ); err == nil || !strings.Contains(err.Error(), "SQD") {
		t.Fatalf("SQD on qaoa_hardware must refuse, got %v", err)
	}
}
