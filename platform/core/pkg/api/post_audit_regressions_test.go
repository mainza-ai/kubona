package api

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/agents"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func TestAdaptMissionSpecEscalatesShotsAndNeverRepeatsSeed(t *testing.T) {
	basePayload := map[string]any{
		"kind":     "vqe",
		"molecule": "H2",
		"shots":    2048.0,
	}
	spec1, note1, key1 := adaptMissionSpecForStep("sess-1", "mis-1", "experiment", 1, nil, basePayload)
	if key1 == "" {
		t.Fatal("expected non-empty experiment_key on step 1")
	}
	if spec1["seed"] == 7.0 {
		t.Fatalf("step 1 should derive deterministic seed, not hardcoded 7: %+v", spec1)
	}
	_ = note1

	ev1, _ := json.Marshal(map[string]any{
		"experiment_key": key1,
		"shots":          2048.0,
		"ci95_mha":       4.2,
		"delta_mha":      2.1,
		"claimable":      false,
	})
	prior1 := []ledger.MissionStepRow{{StepIndex: 1, Status: "completed", Evidence: ev1}}
	spec2, note2, key2 := adaptMissionSpecForStep("sess-1", "mis-1", "experiment", 2, prior1, basePayload)
	if key2 == key1 {
		t.Fatalf("step 2 must not duplicate step 1 key: %s", key2)
	}
	if sh, _ := spec2["shots"].(float64); sh <= 2048.0 {
		t.Fatalf("step 2 should escalate shots from 2048 when ci95 > 1.6 mHa, got %v (note=%s)", sh, note2)
	}

	ev2, _ := json.Marshal(map[string]any{
		"experiment_key": key2,
		"shots":          spec2["shots"],
		"ci95_mha":       2.1,
		"delta_mha":      1.9,
		"claimable":      false,
	})
	prior2 := append(prior1, ledger.MissionStepRow{StepIndex: 2, Status: "completed", Evidence: ev2})
	spec3, note3, key3 := adaptMissionSpecForStep("sess-1", "mis-1", "experiment", 3, prior2, basePayload)
	if key3 == key1 || key3 == key2 {
		t.Fatalf("step 3 must have distinct experiment_key from steps 1 & 2: %s", key3)
	}
	if sh3, _ := spec3["shots"].(float64); sh3 <= spec2["shots"].(float64) {
		t.Fatalf("step 3 should escalate shots beyond step 2, got %v <= %v (note=%s)", sh3, spec2["shots"], note3)
	}
}

func TestNormalizeSupplementDeltaPreventsUnitMixing(t *testing.T) {
	// Reaction energy: 0.002973 Ha -> 2.973 mHa (NOT 0.002973 mHa)
	_, _, dv, du, dm := normalizeSupplementDelta(map[string]any{
		"kind":                  "reaction",
		"reaction_energy":       0.165000,
		"reaction_energy_exact": 0.167973,
		"delta":                 0.002973,
	})
	if du != "mHa" {
		t.Fatalf("reaction unit = %q, want mHa", du)
	}
	if f, ok := dm.(float64); !ok || math.Abs(f-2.973) > 1e-3 {
		t.Fatalf("reaction delta_mha = %v, want ~2.973", dm)
	}
	if f, ok := dv.(float64); !ok || math.Abs(f-2.973) > 1e-3 {
		t.Fatalf("reaction delta_value = %v, want ~2.973", dv)
	}

	// Dimensionless DMRG: J/site and delta_mha == nil
	_, _, dv2, du2, dm2 := normalizeSupplementDelta(map[string]any{
		"kind":                  "thermodynamic_limit",
		"energy_per_site":       -1.727939,
		"exact_energy_per_site": -1.772589,
		"delta":                 0.04465,
	})
	if du2 != "J/site" || dm2 != nil {
		t.Fatalf("DMRG must be J/site with nil delta_mha, got unit=%q delta_mha=%v", du2, dm2)
	}
	if f, ok := dv2.(float64); !ok || math.Abs(f-0.04465) > 1e-5 {
		t.Fatalf("DMRG delta_value = %v, want ~0.04465", dv2)
	}
}

func TestReplanDoesNotRegressClaimableMeasurementAndTracksDomainBest(t *testing.T) {
	initial := agents.CampaignState{
		SessionID:    "sess-reg",
		TargetSystem: "H2",
		QuantumFactors: agents.QuantumFactors{
			TargetMolecule: "H2",
			BondDistance:   0.735,
		},
	}
	raw0, _ := json.Marshal(initial)
	claimableRes := `{"success":true,"molecule":"H2","energy":-1.137602,"fci_exact_energy":-1.137306,"delta_mha":0.296,"uncertainty":0.0005,"shots":100000,"claimable":true,"measured":true,"method":"VQE Givens"}`
	raw1, changed1, _ := agents.ReplanWithJobResult(raw0, "job-claimable-1", "vqe_run", []byte(claimableRes), "clm-1")
	if !changed1 {
		t.Fatal("expected claimable run to update campaign state")
	}

	noisyRes := `{"success":true,"molecule":"H2","energy":-1.126923,"fci_exact_energy":-1.137306,"delta_mha":10.383,"uncertainty":0.003,"shots":2048,"claimable":false,"measured":true,"method":"VQE HEA"}`
	raw2, _, _ := agents.ReplanWithJobResult(raw1, "job-noisy-2", "vqe_run", []byte(noisyRes), "clm-2")
	var final agents.CampaignState
	if err := json.Unmarshal(raw2, &final); err != nil {
		t.Fatalf("unmarshal final: %v", err)
	}
	if final.Measurement == nil || final.Measurement.JobID != "job-claimable-1" || !final.Measurement.Claimable {
		t.Fatalf("noisy run regressed claimable top-level measurement: %+v", final.Measurement)
	}
	if best := final.DomainBest["vqe_run:H2"]; best == nil || best.JobID != "job-claimable-1" {
		t.Fatalf("expected DomainBest[vqe_run:H2] to preserve job-claimable-1, got %+v", best)
	}
	if len(final.Trajectory) != 2 || final.Trajectory[0].JobID != "job-claimable-1" || final.Trajectory[1].Molecule != "H2" {
		t.Fatalf("expected tagged trajectory entries, got %+v", final.Trajectory)
	}
}
