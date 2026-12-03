package api

import "testing"

func TestMissionSpecForStepDefaultsToLocalVQE(t *testing.T) {
	spec := missionSpecForStep("experiment", map[string]any{"molecule": "H2", "shots": 512})
	if spec["kind"] != "vqe" {
		t.Fatalf("kind = %v, want vqe", spec["kind"])
	}
	if spec["requested_backend"] != "local_simulator" {
		t.Fatalf("backend = %v, want local_simulator", spec["requested_backend"])
	}
	// The caller's payload must not be mutated by adapter defaults.
	payload := map[string]any{"molecule": "H2"}
	_ = missionSpecForStep("experiment", payload)
	if _, leaked := payload["kind"]; leaked {
		t.Fatal("adapter defaults leaked into the caller payload")
	}
}

func TestMissionSpecForStepQECNormalizesOddDistance(t *testing.T) {
	spec := missionSpecForStep("qec", map[string]any{"distance": 4.0})
	if spec["kind"] != "qec_memory_sim" || spec["family"] != "rotated_surface" {
		t.Fatalf("qec defaults = %+v", spec)
	}
	if spec["distance"] != 5.0 {
		t.Fatalf("distance = %v, want odd 5", spec["distance"])
	}
	if spec["requested_backend"] != "local_simulator" {
		t.Fatalf("backend = %v", spec["requested_backend"])
	}
}

func TestMissionResultEvidenceIsLedgerLabelled(t *testing.T) {
	ev := missionResultEvidence("experiment", "vqe_run", "job-1", "completed", map[string]any{
		"molecule": "H2", "energy": -1.13, "delta_mha": 7.0, "claimable": false,
		"trajectory": []any{map[string]any{"secret": "not copied"}},
	})
	if ev["evidence_mode"] != "ledger_job" || ev["job_id"] != "job-1" {
		t.Fatalf("evidence basis = %+v", ev)
	}
	if ev["measured"] != true || ev["delta_mha"] != 7.0 {
		t.Fatalf("scientific fields missing: %+v", ev)
	}
	if _, leaked := ev["trajectory"]; leaked {
		t.Fatal("bulk result fields must not be copied into step evidence")
	}
	if ev["result_sha256"] == "" {
		t.Fatal("result hash missing")
	}
}

func TestMissionEvidenceBasisNamesTheBacking(t *testing.T) {
	cases := []struct {
		ledger, inProcess int
		want              string
	}{
		{1, 0, "ledger_jobs"},
		{2, 1, "mixed"},
		{0, 3, "in_process"},
		{0, 0, "none"},
	}
	for _, c := range cases {
		if got := missionEvidenceBasis(c.ledger, c.inProcess); got != c.want {
			t.Fatalf("basis(%d,%d) = %q, want %q", c.ledger, c.inProcess, got, c.want)
		}
	}
}
