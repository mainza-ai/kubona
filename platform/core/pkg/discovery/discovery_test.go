package discovery

import (
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/research"
)

func TestBeliefStateEIGAndSimulatorTrustAuditing(t *testing.T) {
	bs := NewBeliefState("sess-p3", []HypothesisBelief{
		{HypothesisID: "h_bb", Statement: "Weight-5 BB beats surface d=3", PriorProb: 0.5},
		{HypothesisID: "h_surf", Statement: "Surface d=3 dominates under SI1000", PriorProb: 0.5},
	})
	if bs.EntropyBits < 0.99 || bs.EntropyBits > 1.01 {
		t.Fatalf("uniform 2-hypothesis entropy = %f, want 1.0", bs.EntropyBits)
	}
	// External unverified evidence must be refused.
	if err := bs.UpdateFromEvidence("h_bb", "ext_1", "external_unverified", 2.0); err == nil {
		t.Fatal("expected refusal on external_unverified belief update")
	}

	// Candidate 1 strongly separates H_bb vs H_surf; Candidate 2 is uninformative.
	ranked, err := SelectDiscriminatingExperiment(bs, []CandidateExperiment{
		{
			ExperimentID: "exp_uninformative",
			Description:  "noisy probe",
			EstimatedUSD: 0.0,
			Likelihoods:  map[string][]float64{"h_bb": {0.5, 0.5}, "h_surf": {0.5, 0.5}},
		},
		{
			ExperimentID: "exp_discriminate",
			Description:  "SI1000 d=3 vs BB memory",
			EstimatedUSD: 0.0,
			Likelihoods:  map[string][]float64{"h_bb": {0.95, 0.05}, "h_surf": {0.05, 0.95}},
		},
	}, 0.02, 0.01) // residual 0.02 > tol 0.01 -> triggers simulator trust warning!
	if err != nil {
		t.Fatalf("SelectDiscriminatingExperiment: %v", err)
	}
	if ranked[0].ExperimentID != "exp_discriminate" {
		t.Fatalf("expected exp_discriminate first, got %+v", ranked[0])
	}
	if ranked[0].RivalA == "" || ranked[0].RivalB == "" || ranked[0].RivalA == ranked[0].RivalB {
		t.Fatalf("expected explicit distinct rival pair, got %+v", ranked[0])
	}
	if ranked[0].SimulatorTrustWarning == "" || ranked[0].AdjustedBits >= ranked[0].ExpectedBits {
		t.Fatalf("expected simulator trust discount & warning, got %+v", ranked[0])
	}

	// Server-measured Bayes update shifts posterior cleanly.
	if err := bs.UpdateFromEvidence("h_bb", "run_1", "server_measured", 2.0); err != nil {
		t.Fatalf("server_measured belief update: %v", err)
	}
	if bs.Hypotheses[0].PosteriorProb <= 0.85 {
		t.Fatalf("expected posterior > 0.85 after LLR=+2, got %f", bs.Hypotheses[0].PosteriorProb)
	}
}

func TestContradictionReviewTasksTasteAuditAndFrontierMap(t *testing.T) {
	// 1. Contradiction -> discriminating experiment (QEC).
	spec := SynthesizeContradictionExperiment(ledger.LabDispute{
		DisputeID: "disp_1", ClaimAID: "cA", ClaimBID: "cB", Subject: "bb18", Predicate: "ler", Reason: "disjoint CIs",
	}, &ledger.LabClaim{Shots: 2000, Conditions: map[string]any{"noise_model": "si1000"}}, &ledger.LabClaim{Shots: 4000})
	if spec.TargetShots != 8000 || len(spec.Seeds) < 2 {
		t.Fatalf("expected 8000 shots and 2 seeds, got %+v", spec)
	}
	if spec.Spec["kind"] != "qec_memory_sim" {
		t.Fatalf("expected qec_memory_sim for QEC dispute, got %v", spec.Spec["kind"])
	}
	// 1b. Chemistry contradiction -> discriminating VQE experiment (EXP-25).
	chemSpec := SynthesizeContradictionExperiment(ledger.LabDispute{
		DisputeID: "disp_chem", ClaimAID: "c1", ClaimBID: "c2", Subject: "H2_sto3g_0735", Predicate: "ground_state_energy", Reason: "disjoint CIs",
	}, &ledger.LabClaim{Shots: 4096, Conditions: map[string]any{"molecule": "H2", "bond_distance": 0.735}}, &ledger.LabClaim{Shots: 4096})
	if chemSpec.Spec["kind"] != "vqe" {
		t.Fatalf("expected vqe for chemistry dispute, got %v", chemSpec.Spec["kind"])
	}

	// 2. PremiseCheck review-to-tasks catches invalid reviewer premise.
	tasks := ReviewToTasks([]ReviewCritique{
		{
			CritiqueID: "R1-1", Section: "results", Severity: "major",
			Text: "Reported LER 0.05 exceeds threshold.", CitedMetric: "ler",
			ReviewerAsserted: "0.05", ActualLedgerVal: "0.004",
		},
		{
			CritiqueID: "R1-2", Section: "methods", Severity: "major",
			Text: "Add held-out decoder ablation against PyMatching.",
		},
	})
	if len(tasks) != 2 || tasks[0].ActionKind != "rebut_premise_error" || tasks[0].PremiseValid {
		t.Fatalf("PremiseCheck failed on invalid premise: %+v", tasks[0])
	}
	if tasks[1].ActionKind != "run_experiment" || !tasks[1].PremiseValid {
		t.Fatalf("expected run_experiment task, got %+v", tasks[1])
	}

	// 3. Taste audit delegates to pkg/research.CalibrateJudge.
	cases := make([]research.JudgeCase, 10)
	for i := 0; i < 10; i++ {
		pos := "first"
		if i%2 == 1 {
			pos = "second"
		}
		cases[i] = research.JudgeCase{
			ID: "j", Chosen: "A", APosition: pos, ALabeledExpert: i < 5, HumanChoice: "A",
		}
	}
	rep, err := RunTasteAudit(cases)
	if err != nil || !rep.Reliable {
		t.Fatalf("RunTasteAudit expected reliable, got %+v err=%v", rep, err)
	}

	// 4. FrontierMap rejects external_unverified, separates unproved-distance sims, and drops dominated points.
	fm := BuildFrontierMap([]ledger.QecRunRecord{
		{RunID: "ext", N: 12, K: 4, DProved: 4, CIHigh: 0.001, ExecutionStatus: "completed", MeasurementStatus: "valid", ProvenanceTier: "external_unverified"},
		{RunID: "memsim", N: 18, K: 4, DProved: 0, CIHigh: 0.010, ExecutionStatus: "completed", MeasurementStatus: "valid", ProvenanceTier: "server_measured"},
		{RunID: "dom", N: 20, K: 2, DProved: 3, CIHigh: 0.020, ExecutionStatus: "completed", MeasurementStatus: "valid", ProvenanceTier: "server_measured"},
		{RunID: "best", N: 18, K: 4, DProved: 3, CIHigh: 0.005, ExecutionStatus: "completed", MeasurementStatus: "valid", ProvenanceTier: "server_measured"},
	})
	if fm.RejectedUntrust != 1 || fm.UnprovedDistanceCount != 1 || fm.DominatedCount != 1 || len(fm.Frontier) != 1 || fm.Frontier[0].RunID != "best" {
		t.Fatalf("unexpected frontier map: %+v", fm)
	}
}
