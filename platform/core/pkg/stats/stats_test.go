package stats

import (
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"testing"
	"time"
)

func TestPreregistrationSignAndProtocolDiff(t *testing.T) {
	_, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	p := Preregistration{
		ID:              "prereg_1",
		SessionID:       "sess_1",
		PrimaryEndpoint: "logical_error_rate",
		NullHypothesis:  "LER_candidate >= LER_surface_d3",
		AlphaBudget:     0.05,
		SampleSizeRule:  "shots >= 2000",
		StopRule:        "e_value >= 20 or shots >= 10000",
		ProtocolSpec: map[string]any{
			"noise_model": "si1000",
			"decoder":     "bplsd",
			"shots":       2000,
			"seed":        7,
		},
	}
	if err := SignPreregistration(&p, priv); err != nil {
		t.Fatalf("sign prereg: %v", err)
	}
	if !VerifyPreregistrationSignature(p) {
		t.Fatal("valid preregistration signature failed verification")
	}

	// Minor deviation (more shots) keeps confirmatory status.
	minorDiff := DiffProtocol(p, map[string]any{
		"noise_model": "si1000",
		"decoder":     "bplsd",
		"shots":       4000,
		"seed":        7,
	})
	if minorDiff.HasMajorDeviation || minorDiff.ClaimClass != "confirmatory" {
		t.Fatalf("more shots should remain confirmatory, got %+v", minorDiff)
	}

	// Major deviation (noise_model changed or fewer shots) downgrades to exploratory.
	majorDiff := DiffProtocol(p, map[string]any{
		"noise_model": "uniform_depolarizing",
		"decoder":     "bplsd",
		"shots":       500,
		"seed":        7,
	})
	if !majorDiff.HasMajorDeviation || majorDiff.ClaimClass != "exploratory" {
		t.Fatalf("noise_model/fewer-shots deviation must downgrade to exploratory, got %+v", majorDiff)
	}
}

func TestAlphaWealthEGAIAndStoppedClosedEBH(t *testing.T) {
	ledger, err := NewAlphaWealthLedger("sess_1", 0.05)
	if err != nil {
		t.Fatalf("init wealth: %v", err)
	}
	// Non-rejecting test drains wealth.
	s1, err := ledger.TestEValue("t1", 3.0, 0.02)
	if err != nil || s1.Rejected {
		t.Fatalf("t1 expected non-rejection, got %+v err=%v", s1, err)
	}
	if ledger.WealthRemaining > 0.0301 || ledger.WealthRemaining < 0.0299 {
		t.Fatalf("wealth after t1 = %f, want 0.03", ledger.WealthRemaining)
	}
	// Overspending remaining wealth is refused.
	if _, err := ledger.TestEValue("t_over", 100.0, 0.04); err == nil {
		t.Fatal("expected overspend refusal")
	}
	// Strong e-value clears 1/0.02 = 50 and earns bounded reward.
	s2, err := ledger.TestEValue("t2", 80.0, 0.02)
	if err != nil || !s2.Rejected || s2.Reward <= 0 {
		t.Fatalf("t2 expected rejection with reward, got %+v err=%v", s2, err)
	}

	// StoppedClosedEBH rejects strong e-values and boosts when pool carries extra mass.
	res, err := StoppedClosedEBH([]float64{60.0, 22.0, 1.0}, 0.05)
	if err != nil {
		t.Fatalf("StoppedClosedEBH: %v", err)
	}
	if len(res.RejectedIndices) < 1 || res.RejectedIndices[0] != 0 {
		t.Fatalf("expected index 0 rejected, got %+v", res)
	}

	// Holm-Bonferroni FWER.
	holm, err := HolmBonferroni([]float64{0.005, 0.02, 0.4}, 0.05)
	if err != nil || len(holm) != 2 {
		t.Fatalf("HolmBonferroni expected 2 rejections, got %v err=%v", holm, err)
	}
}

func TestVerifyConfirmatoryClaimFiveGates(t *testing.T) {
	now := time.Now().UTC()
	p := Preregistration{
		ID:              "prereg_ok",
		SessionID:       "sess_ok",
		PrimaryEndpoint: "ler",
		NullHypothesis:  "no gain",
		AlphaBudget:     0.05,
		ProtocolSpec:    map[string]any{"noise_model": "si1000", "shots": 2000},
		CommittedAt:     now.Add(-5 * time.Minute).Format(time.RFC3339),
	}
	p.SpecHash = CanonicalSpecHash(p)

	// Passing all 5 gates yields confirmatory=true.
	okVerdict := VerifyConfirmatoryClaim(ConfirmatoryCheckInput{
		Preregistration:        &p,
		ExecutedAt:             now.Format(time.RFC3339),
		ExecutedSpec:           map[string]any{"noise_model": "si1000", "shots": 2000},
		EValue:                 50.0,
		AlphaSpend:             0.025,
		BaselineReproduced:     true,
		BaselineRunID:          "qec_base_1",
		BaselineProvenanceTier: "server_measured",
		Novelty: &NoveltyCertificate{
			Method:          "tanner_canonical_hash",
			SubjectHash:     "abc123",
			NearestDistance: 1.0,
			MinThreshold:    0.5,
			Novel:           true,
			CatalogSize:     25,
		},
	})
	if !okVerdict.Confirmatory || okVerdict.ClaimClass != "confirmatory" {
		t.Fatalf("expected confirmatory, got %+v", okVerdict)
	}

	// Lexical-only novelty or post-hoc preregistration fails closed to exploratory.
	badVerdict := VerifyConfirmatoryClaim(ConfirmatoryCheckInput{
		Preregistration:        &p,
		ExecutedAt:             now.Add(-10 * time.Minute).Format(time.RFC3339), // before commit!
		ExecutedSpec:           map[string]any{"noise_model": "si1000", "shots": 2000},
		EValue:                 50.0,
		AlphaSpend:             0.025,
		BaselineReproduced:     true,
		BaselineRunID:          "qec_base_1",
		BaselineProvenanceTier: "external_unverified", // untrusted!
		Novelty: &NoveltyCertificate{
			Method:      "lexical_jaccard", // rejected!
			SubjectHash: "abc123",
			Novel:       true,
		},
	})
	if badVerdict.Confirmatory || len(badVerdict.FailedGates) < 3 {
		t.Fatalf("expected >=3 failed gates, got %+v", badVerdict)
	}
}
