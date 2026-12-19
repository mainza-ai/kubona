package jobs

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestHardwareExperimentNonH2RequiresExplicitFCIAnchor(t *testing.T) {
	r := &Runner{}
	p := HardwareExperimentParams{
		Kind:                 "vqe_hardware",
		Molecule:             "LiH",
		BondDistance:         1.5,
		Shots:                512,
		Seed:                 7,
		PauliCoefficients:    map[string]float64{"II": -1, "ZZ": 0.25},
		FCIExactEnergy:       0,
		Provider:             "ibm-qiskit",
		RequestedBackend:     "ibm_fez",
		QASM:                 "OPENQASM 2.0;\ninclude \"qelib1.inc\";\nqreg q[2];\nh q[0];\ncx q[0],q[1];\n",
		FidelityQASM:         "OPENQASM 2.0;\ninclude \"qelib1.inc\";\nqreg q[2];\nh q[0];\ncx q[0],q[1];\n",
		MaxCostUSD:           8.0,
		CallerJurisdictions:  []string{"US"},
	}
	raw, _ := json.Marshal(p)
	if _, _, err := r.planHardwareExperiment("t1", "s1", "hardware_experiment", raw); err == nil || !strings.Contains(err.Error(), "fci_exact_energy") {
		t.Fatalf("expected non-H2 hardware experiment without anchor to refuse, got %v", err)
	}
}
