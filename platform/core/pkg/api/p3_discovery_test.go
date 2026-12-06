package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/discovery"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/research"
)

func TestP3DiscoveryLoopEndpoints(t *testing.T) {
	srv, sid, cleanup := newP0TrustServer(t)
	defer cleanup()

	// 1. EIG endpoint selects maximally discriminating experiment and names rivals.
	eigBody := map[string]any{
		"hypotheses": []discovery.HypothesisBelief{
			{HypothesisID: "h_bb", Statement: "BB(6,6) outperforms surface at p=0.003", PriorProb: 0.5},
			{HypothesisID: "h_surf", Statement: "Surface d=7 matches BB(6,6) at p=0.003", PriorProb: 0.5},
		},
		"candidates": []discovery.CandidateExperiment{
			{
				ExperimentID: "exp_uninformative",
				Description:  "Low-shot probe",
				EstimatedUSD: 0.0,
				Likelihoods: map[string][]float64{
					"h_bb":   {0.5, 0.5},
					"h_surf": {0.5, 0.5},
				},
			},
			{
				ExperimentID: "exp_discriminating",
				Description:  "Matched-p=0.003 BP+OSD memory comparison",
				EstimatedUSD: 0.0,
				Likelihoods: map[string][]float64{
					"h_bb":   {0.95, 0.05},
					"h_surf": {0.05, 0.95},
				},
			},
		},
		"sim_calibration_residual":  0.002,
		"sim_calibration_tolerance": 0.005,
	}
	resp := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/discovery-loop/eig", "op-token", eigBody)
	if resp.Code != http.StatusOK {
		t.Fatalf("EIG status %d: %s", resp.Code, resp.Body.String())
	}
	var eigOut struct {
		OK       bool                   `json:"ok"`
		Selected discovery.EIGSelection `json:"selected"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &eigOut); err != nil {
		t.Fatalf("decode eig: %v", err)
	}
	if eigOut.Selected.ExperimentID != "exp_discriminating" {
		t.Fatalf("expected exp_discriminating, got %s", eigOut.Selected.ExperimentID)
	}
	if eigOut.Selected.RivalA == "" || eigOut.Selected.RivalB == "" {
		t.Fatalf("expected explicit rival pair, got %+v", eigOut.Selected)
	}

	// 2. Review-tasks endpoint runs PremiseCheck: catches reviewer factual error -> rebut_premise_error.
	revResp := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/discovery-loop/review-tasks", "op-token", map[string]any{
		"critiques": []discovery.ReviewCritique{
			{
				CritiqueID:       "R1-C1",
				Section:          "Results",
				Severity:         "major",
				Text:             "Distance is only 4",
				CitedMetric:      "d_proved",
				ReviewerAsserted: "4",
				ActualLedgerVal:  "6",
			},
			{
				CritiqueID: "R2-C1",
				Section:    "Methods",
				Severity:   "major",
				Text:       "Add an ablation comparing BP+OSD against MWPM decoder",
			},
		},
	})
	if revResp.Code != http.StatusOK {
		t.Fatalf("review-tasks status %d: %s", revResp.Code, revResp.Body.String())
	}
	var revOut struct {
		Tasks []discovery.RemediationTask `json:"tasks"`
	}
	_ = json.Unmarshal(revResp.Body.Bytes(), &revOut)
	if len(revOut.Tasks) != 2 || revOut.Tasks[0].ActionKind != "rebut_premise_error" || revOut.Tasks[1].ActionKind != "run_experiment" {
		t.Fatalf("unexpected review tasks: %+v", revOut.Tasks)
	}

	// 3. Taste-audit endpoint delegates to pkg/research.CalibrateJudge.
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
	auditResp := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/discovery-loop/taste-audit", "op-token", map[string]any{
		"cases": cases,
	})
	if auditResp.Code != http.StatusOK {
		t.Fatalf("taste-audit status %d: %s", auditResp.Code, auditResp.Body.String())
	}

	// 4. Contradiction endpoint synthesizes discriminating experiments for open session disputes.
	if _, err := srv.ledger.ClassifyAndRecordClaim(ledger.LabClaim{
		SessionID: sid, Subject: "bb72", Predicate: "ler", Value: 0.002, CILow: 0.001, CIHigh: 0.003,
		Shots: 2000, Status: "accepted", ProvenanceTier: "server_measured",
	}); err != nil {
		t.Fatalf("record claim A: %v", err)
	}
	if _, err := srv.ledger.ClassifyAndRecordClaim(ledger.LabClaim{
		SessionID: sid, Subject: "bb72", Predicate: "ler", Value: 0.025, CILow: 0.020, CIHigh: 0.030,
		Shots: 2000, Status: "accepted", ProvenanceTier: "server_measured",
	}); err != nil {
		t.Fatalf("record claim B: %v", err)
	}
	conResp := p0Do(t, srv, http.MethodPost, "/api/sessions/"+sid+"/discovery-loop/contradiction", "op-token", map[string]any{})
	if conResp.Code != http.StatusOK {
		t.Fatalf("contradiction status %d: %s", conResp.Code, conResp.Body.String())
	}
	var conOut struct {
		Count int                                     `json:"count"`
		Specs []discovery.ContradictionExperimentSpec `json:"specs"`
	}
	_ = json.Unmarshal(conResp.Body.Bytes(), &conOut)
	if conOut.Count < 1 || conOut.Specs[0].TargetShots < 4000 {
		t.Fatalf("expected >=1 synthesized contradiction spec, got %s", conResp.Body.String())
	}

	// 5. Frontier endpoint strictly admits server_measured runs and excludes external_unverified.
	_, err := srv.ledger.RecordQecRun(ledger.QecRunRecord{
		RunID:             "p3_bb72_run",
		SessionID:         sid,
		CodeFamily:        "bivariate_bicycle",
		CodeCanonicalHash: "bb72_hash",
		N:                 72,
		K:                 12,
		DProved:           6,
		NoiseModel:        "circuit_depolarizing",
		Decoder:           "bp_osd",
		Seeds:             []int{42},
		Shots:             2000,
		LogicalErrorRate:  0.002,
		CIHigh:            0.003,
		ExecutionStatus:   "completed",
		MeasurementStatus: "valid",
		ProvenanceTier:    "server_measured",
	})
	if err != nil {
		t.Fatalf("record server_measured run: %v", err)
	}
	_, err = srv.ledger.RecordQecRun(ledger.QecRunRecord{
		RunID:             "p3_fake_run",
		SessionID:         sid,
		CodeFamily:        "fake_supercode",
		CodeCanonicalHash: "fake_hash",
		N:                 10,
		K:                 8,
		DProved:           10,
		NoiseModel:        "circuit_depolarizing",
		Decoder:           "bp_osd",
		Seeds:             []int{42},
		Shots:             2000,
		LogicalErrorRate:  0.0001,
		CIHigh:            0.0002,
		ExecutionStatus:   "completed",
		MeasurementStatus: "valid",
		ProvenanceTier:    "external_unverified",
	})
	if err != nil {
		t.Fatalf("record external_unverified run: %v", err)
	}

	frResp := p0Do(t, srv, http.MethodGet, "/api/sessions/"+sid+"/discovery-loop/frontier", "op-token", nil)
	if frResp.Code != http.StatusOK {
		t.Fatalf("frontier status %d: %s", frResp.Code, frResp.Body.String())
	}
	var frOut struct {
		Frontier discovery.FrontierMap `json:"frontier"`
	}
	_ = json.Unmarshal(frResp.Body.Bytes(), &frOut)
	if frOut.Frontier.AdmittedCount != 1 || frOut.Frontier.RejectedUntrust != 1 {
		t.Fatalf("expected 1 admitted and 1 rejected untrusted, got %+v", frOut.Frontier)
	}
	if frOut.Frontier.Frontier[0].CodeCanonicalHash != "bb72_hash" {
		t.Fatalf("unexpected frontier winner: %+v", frOut.Frontier.Frontier[0])
	}
}
