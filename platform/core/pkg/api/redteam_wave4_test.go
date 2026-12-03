package api_test

import (
	"net/http"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/jobs"
)

func TestWave4SynchronousExperimentValidationRejectsInvalidMolecule(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	sid := memoryTestSession(t, srv, "wave4-val", "")

	// RT-30: invalid molecule must be refused synchronously with 400 before queuing a job.
	w := doJSON(t, srv, http.MethodPost, "/api/experiments", "op-token", map[string]any{
		"session_id": sid,
		"kind":       "vqe",
		"budget_usd": 1.0,
		"spec": map[string]any{
			"molecule":      "UNOBTAINIUM",
			"bond_distance": 0.74,
			"shots":         512,
		},
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid molecule expected 400, got %d (%s)", w.Code, w.Body.String())
	}

	// Out-of-bounds shots (< 128 for VQE) must also fail synchronously with 400.
	w = doJSON(t, srv, http.MethodPost, "/api/experiments", "op-token", map[string]any{
		"session_id": sid,
		"kind":       "vqe",
		"budget_usd": 1.0,
		"spec": map[string]any{
			"molecule":      "H2",
			"bond_distance": 0.74,
			"shots":         16,
		},
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("shots=16 VQE expected 400, got %d (%s)", w.Code, w.Body.String())
	}

	// Custom atom geometry bypasses named-molecule allowlist cleanly (passes validation).
	w = doJSON(t, srv, http.MethodPost, "/api/experiments", "op-token", map[string]any{
		"session_id": sid,
		"kind":       "vqe",
		"budget_usd": 1.0,
		"spec": map[string]any{
			"molecule":      "HeH+",
			"atom":          "He 0 0 0; H 0 0 0.77",
			"bond_distance": 0.77,
			"shots":         512,
		},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("explicit atom geometry expected 201, got %d (%s)", w.Code, w.Body.String())
	}
}

func TestWave4PowerGateBindingDiffersWhenToggled(t *testing.T) {
	tr := true
	fa := false
	base := jobs.HardwareExperimentParams{
		Molecule: "H2", Provider: "ibm-qiskit", RequestedBackend: "ibm_fez",
		Shots: 8192, QASM: "OPENQASM 2.0;", EnforcePowerGate: &tr,
	}
	b1 := jobs.CanonicalHardwareExperimentBinding("s1", base)
	base.EnforcePowerGate = &fa
	b2 := jobs.CanonicalHardwareExperimentBinding("s1", base)
	if b1 == b2 {
		t.Fatalf("EnforcePowerGate must be cryptographically bound into the parent mandate hash")
	}
}
