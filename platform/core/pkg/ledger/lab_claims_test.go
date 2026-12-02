package ledger

import (
	"fmt"
	"path/filepath"
	"testing"
)

// TestM3SeededFortyPairContradictionSuite plants 40 deterministic claim pairs
// (8 per relation type: duplicate, supports, condition-dependent, contradicts,
// supersedes) and asserts 100% classification accuracy, no same-lineage
// corroboration inflation, dispute creation on contradictions, and 0 leakage
// of superseded or retracted claims in ListActiveClaims.
func TestM3SeededFortyPairContradictionSuite(t *testing.T) {
	l, err := OpenLedger(filepath.Join(t.TempDir(), "m3_claims.db"))
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	defer l.Close()

	// Verify interface satisfaction at compile time.
	var store LabClaimStore = l

	baseCond := map[string]any{"p_physical": 0.001, "noise_model": "si1000", "decoder": "bplsd", "rounds": 6}
	correct := 0
	total := 0

	// 1. 8 duplicate pairs (same lineage_hash -> must merge, corroboration stays 1)
	for i := 0; i < 8; i++ {
		subj := fmt.Sprintf("bb_dup_%d", i)
		r1, err := store.ClassifyAndRecordClaim(LabClaim{
			SessionID: "s1", CampaignID: "c1", Subject: subj, Predicate: "ler_below_surface",
			Conditions: baseCond, Value: 1e-4, HasValue: true, CILow: 8e-5, CIHigh: 1.2e-4, HasCI: true,
			Shots: 100000, Polarity: "positive", EvidenceRunIDs: []string{fmt.Sprintf("run_dup_%d", i)}, Status: "executed",
		})
		if err != nil {
			t.Fatalf("dup base %d: %v", i, err)
		}
		r2, err := store.ClassifyAndRecordClaim(LabClaim{
			SessionID: "s1", CampaignID: "c1", Subject: subj, Predicate: "ler_below_surface",
			Conditions: baseCond, Value: 1e-4, HasValue: true, CILow: 8e-5, CIHigh: 1.2e-4, HasCI: true,
			Shots: 100000, Polarity: "positive", EvidenceRunIDs: []string{fmt.Sprintf("run_dup_%d", i)}, Status: "executed",
		})
		if err != nil {
			t.Fatalf("dup second %d: %v", i, err)
		}
		total++
		if r2.Relation == ClaimRelDuplicate && r2.Claim.ClaimID == r1.Claim.ClaimID && r2.Claim.CorroborationCount == 1 {
			correct++
		} else {
			t.Errorf("dup %d: got rel=%s corr=%d", i, r2.Relation, r2.Claim.CorroborationCount)
		}
	}

	// 2. 8 supports pairs (independent lineage + compatible CI -> corroboration becomes 2, promoted to reproduced)
	for i := 0; i < 8; i++ {
		subj := fmt.Sprintf("bb_sup_%d", i)
		r1, err := store.ClassifyAndRecordClaim(LabClaim{
			SessionID: "s1", CampaignID: "c1", Subject: subj, Predicate: "ler_measurement",
			Conditions: baseCond, Value: 1.0e-4, HasValue: true, CILow: 0.7e-4, CIHigh: 1.3e-4, HasCI: true,
			Shots: 100000, Polarity: "positive", EvidenceRunIDs: []string{fmt.Sprintf("run_supA_%d", i)}, Status: "executed",
			ValidFrom: "2026-11-28T00:00:00Z",
		})
		if err != nil {
			t.Fatalf("sup base %d: %v", i, err)
		}
		r2, err := store.ClassifyAndRecordClaim(LabClaim{
			SessionID: "s1", CampaignID: "c1", Subject: subj, Predicate: "ler_measurement",
			Conditions: baseCond, Value: 1.1e-4, HasValue: true, CILow: 0.8e-4, CIHigh: 1.4e-4, HasCI: true,
			Shots: 100000, Polarity: "positive", EvidenceRunIDs: []string{fmt.Sprintf("run_supB_%d", i)}, Status: "executed",
			ValidFrom: "2026-11-28T00:00:00Z",
		})
		if err != nil {
			t.Fatalf("sup second %d: %v", i, err)
		}
		updated, err := store.GetLabClaim(r1.Claim.ClaimID)
		if err != nil {
			t.Fatalf("get sup %d: %v", i, err)
		}
		total++
		if r2.Relation == ClaimRelSupports && updated.CorroborationCount == 2 && updated.Status == "reproduced" {
			correct++
		} else {
			t.Errorf("sup %d: got rel=%s corr=%d status=%s", i, r2.Relation, updated.CorroborationCount, updated.Status)
		}
	}

	// 3. 8 condition-dependent pairs (disjoint conditions -> no dispute, both active)
	for i := 0; i < 8; i++ {
		subj := fmt.Sprintf("bb_cond_%d", i)
		condA := map[string]any{"p_physical": 0.001, "noise_model": "si1000", "decoder": "bplsd"}
		condB := map[string]any{"p_physical": 0.005, "noise_model": "si1000", "decoder": "bplsd"}
		if i%2 == 1 {
			condB = map[string]any{"p_physical": 0.001, "noise_model": "biased_eta10", "decoder": "bplsd"}
		}
		if _, err := store.ClassifyAndRecordClaim(LabClaim{
			SessionID: "s1", CampaignID: "c1", Subject: subj, Predicate: "beats_surface",
			Conditions: condA, Polarity: "positive", EvidenceRunIDs: []string{fmt.Sprintf("run_cA_%d", i)}, Status: "accepted",
		}); err != nil {
			t.Fatalf("condA %d: %v", i, err)
		}
		r2, err := store.ClassifyAndRecordClaim(LabClaim{
			SessionID: "s1", CampaignID: "c1", Subject: subj, Predicate: "beats_surface",
			Conditions: condB, Polarity: "negative", EvidenceRunIDs: []string{fmt.Sprintf("run_cB_%d", i)}, Status: "accepted",
		})
		if err != nil {
			t.Fatalf("condB %d: %v", i, err)
		}
		total++
		if r2.Relation == ClaimRelConditionDependent && r2.Dispute == nil {
			correct++
		} else {
			t.Errorf("cond %d: got rel=%s dispute=%v", i, r2.Relation, r2.Dispute)
		}
	}

	// 4. 8 contradicts pairs (4 opposite polarity + 4 disjoint CIs -> must open dispute & mark contested)
	for i := 0; i < 8; i++ {
		subj := fmt.Sprintf("bb_contra_%d", i)
		if _, err := store.ClassifyAndRecordClaim(LabClaim{
			SessionID: "s1", CampaignID: "c1", Subject: subj, Predicate: "ler_check",
			Conditions: baseCond, Value: 1e-4, HasValue: true, CILow: 0.8e-4, CIHigh: 1.2e-4, HasCI: true,
			Shots: 50000, Polarity: "positive", EvidenceRunIDs: []string{fmt.Sprintf("run_xA_%d", i)}, Status: "accepted",
		}); err != nil {
			t.Fatalf("contraA %d: %v", i, err)
		}
		incoming := LabClaim{
			SessionID: "s1", CampaignID: "c1", Subject: subj, Predicate: "ler_check",
			Conditions: baseCond, Value: 5e-4, HasValue: true, CILow: 4.5e-4, CIHigh: 5.5e-4, HasCI: true,
			Shots: 50000, Polarity: "positive", EvidenceRunIDs: []string{fmt.Sprintf("run_xB_%d", i)}, Status: "accepted",
		}
		if i < 4 {
			incoming.Polarity = "negative"
			incoming.HasCI = false
		}
		r2, err := store.ClassifyAndRecordClaim(incoming)
		if err != nil {
			t.Fatalf("contraB %d: %v", i, err)
		}
		total++
		if r2.Relation == ClaimRelContradicts && r2.Dispute != nil && r2.Claim.Status == "contested" {
			correct++
		} else {
			t.Errorf("contra %d: got rel=%s status=%s dispute=%v", i, r2.Relation, r2.Claim.Status, r2.Dispute)
		}
	}

	// 5. 8 supersedes pairs (higher shots or newer valid_from -> old marked superseded with valid_to)
	supersededIDs := make([]string, 0, 8)
	for i := 0; i < 8; i++ {
		subj := fmt.Sprintf("bb_super_%d", i)
		r1, err := store.ClassifyAndRecordClaim(LabClaim{
			SessionID: "s1", CampaignID: "c1", Subject: subj, Predicate: "ler_refined",
			Conditions: baseCond, Value: 1.0e-4, HasValue: true, CILow: 0.5e-4, CIHigh: 1.5e-4, HasCI: true,
			Shots: 10000, Polarity: "positive", EvidenceRunIDs: []string{fmt.Sprintf("run_sA_%d", i)}, Status: "accepted",
			ValidFrom: "2026-11-27T00:00:00Z",
		})
		if err != nil {
			t.Fatalf("superA %d: %v", i, err)
		}
		r2, err := store.ClassifyAndRecordClaim(LabClaim{
			SessionID: "s1", CampaignID: "c1", Subject: subj, Predicate: "ler_refined",
			Conditions: baseCond, Value: 1.05e-4, HasValue: true, CILow: 0.9e-4, CIHigh: 1.2e-4, HasCI: true,
			Shots: 1000000, Polarity: "positive", EvidenceRunIDs: []string{fmt.Sprintf("run_sB_%d", i)}, Status: "accepted",
			ValidFrom: "2026-11-28T00:00:00Z",
		})
		if err != nil {
			t.Fatalf("superB %d: %v", i, err)
		}
		old, err := store.GetLabClaim(r1.Claim.ClaimID)
		if err != nil {
			t.Fatalf("get old %d: %v", i, err)
		}
		supersededIDs = append(supersededIDs, old.ClaimID)
		total++
		if r2.Relation == ClaimRelSupersedes && old.Status == "superseded" && old.ValidTo != "" && old.SupersededBy == r2.Claim.ClaimID {
			correct++
		} else {
			t.Errorf("super %d: got rel=%s old.status=%s old.valid_to=%q", i, r2.Relation, old.Status, old.ValidTo)
		}
	}

	if total != 40 || correct != 40 {
		t.Fatalf("40-pair seeded contradiction suite: %d/%d correct (want 40/40)", correct, total)
	}

	// Verify 0 superseded/retracted leakage in ListActiveClaims.
	if err := store.RetractLabClaim(supersededIDs[0], "test retraction"); err != nil {
		t.Fatalf("retract claim: %v", err)
	}
	active, err := store.ListActiveClaims(LabClaimFilter{CampaignID: "c1", Limit: 500})
	if err != nil {
		t.Fatalf("list active claims: %v", err)
	}
	for _, c := range active {
		if c.Status == "superseded" || c.Status == "retracted" || c.ValidTo != "" {
			t.Fatalf("LEAKAGE: superseded/retracted claim returned in active retrieval: %+v", c)
		}
	}

	// Verify open disputes exist and resolve cleanly.
	disputes, err := store.ListLabDisputes(LabDisputeFilter{CampaignID: "c1", Status: "open"})
	if err != nil || len(disputes) != 8 {
		t.Fatalf("expected 8 open disputes, got %d err=%v", len(disputes), err)
	}
	if err := store.ResolveLabDispute(disputes[0].DisputeID, "high-shot reproduction confirmed claim B", disputes[0].ClaimBID, "pi-agent"); err != nil {
		t.Fatalf("resolve dispute: %v", err)
	}
	openAfter, _ := store.ListLabDisputes(LabDisputeFilter{CampaignID: "c1", Status: "open"})
	if len(openAfter) != 7 {
		t.Fatalf("expected 7 open disputes after resolving 1, got %d", len(openAfter))
	}
}

func TestSameAuthorDisjointCIContradictsNotDuplicate(t *testing.T) {
	store, err := OpenLedger(filepath.Join(t.TempDir(), "claims_contradict.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()

	res1, err := store.ClassifyAndRecordClaim(LabClaim{
		CampaignID: "c-same", Subject: "w5_bb", Predicate: "ler_p003",
		Conditions: map[string]any{"noise": "si1000"},
		Value:      0.015, HasValue: true, CILow: 0.010, CIHigh: 0.020, HasCI: true,
		Author: "researcher", Status: "executed",
	})
	if err != nil || res1.Relation != ClaimRelNovel {
		t.Fatalf("claim 1: rel=%v err=%v", res1, err)
	}
	res2, err := store.ClassifyAndRecordClaim(LabClaim{
		CampaignID: "c-same", Subject: "w5_bb", Predicate: "ler_p003",
		Conditions: map[string]any{"noise": "si1000"},
		Value:      0.095, HasValue: true, CILow: 0.085, CIHigh: 0.105, HasCI: true,
		Author: "researcher", Status: "executed",
	})
	if err != nil {
		t.Fatalf("claim 2: %v", err)
	}
	if res2.Relation != ClaimRelContradicts || res2.Dispute == nil {
		t.Fatalf("expected contradicts + open dispute for same-author disjoint CIs, got rel=%q dispute=%v", res2.Relation, res2.Dispute)
	}
	if err := ValidateBlackboardEnvelope(BlackboardEnvelope{
		Type: "objection", Author: "rev", TargetID: "bb_1", Reason: "prose only",
	}); err == nil {
		t.Fatal("expected ungrounded objection without evidence_artifact_ids to fail closed")
	}
}

// TestWave1OmittedValidFromSupportsAndNonCIContradiction pins P0-06:
// omitting ValidFrom must reach 'supports' for compatible independent lineages
// AND trigger 'contradicts' for >25% non-CI scalar divergence.
func TestWave1OmittedValidFromSupportsAndNonCIContradiction(t *testing.T) {
	store, err := OpenLedger(filepath.Join(t.TempDir(), "wave1_claims.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()

	// 1. Compatible independent lineages without ValidFrom -> supports!
	r1, err := store.ClassifyAndRecordClaim(LabClaim{
		SessionID: "s1", CampaignID: "c1", Subject: "code_x", Predicate: "ler",
		Conditions: map[string]any{"p": 0.003}, Value: 0.010, HasValue: true,
		EvidenceRunIDs: []string{"run1"}, Status: "executed",
	})
	if err != nil || r1.Relation != ClaimRelNovel {
		t.Fatalf("r1: %+v %v", r1, err)
	}
	r2, err := store.ClassifyAndRecordClaim(LabClaim{
		SessionID: "s1", CampaignID: "c1", Subject: "code_x", Predicate: "ler",
		Conditions: map[string]any{"p": 0.003}, Value: 0.011, HasValue: true,
		EvidenceRunIDs: []string{"run2"}, Status: "executed",
	})
	if err != nil || r2.Relation != ClaimRelSupports {
		t.Fatalf("omitted ValidFrom must reach supports, got rel=%q err=%v", r2.Relation, err)
	}

	// 2. >25% non-CI scalar divergence without ValidFrom -> contradicts!
	r3, err := store.ClassifyAndRecordClaim(LabClaim{
		SessionID: "s1", CampaignID: "c1", Subject: "code_y", Predicate: "ler",
		Conditions: map[string]any{"p": 0.003}, Value: 0.010, HasValue: true,
		EvidenceRunIDs: []string{"run3"}, Status: "accepted",
	})
	if err != nil || r3.Relation != ClaimRelNovel {
		t.Fatalf("r3: %+v %v", r3, err)
	}
	r4, err := store.ClassifyAndRecordClaim(LabClaim{
		SessionID: "s1", CampaignID: "c1", Subject: "code_y", Predicate: "ler",
		Conditions: map[string]any{"p": 0.003}, Value: 0.050, HasValue: true,
		EvidenceRunIDs: []string{"run4"}, Status: "accepted",
	})
	if err != nil || r4.Relation != ClaimRelContradicts || r4.Dispute == nil {
		t.Fatalf("omitted ValidFrom >25%% non-CI divergence must contradict, got rel=%q dispute=%v err=%v", r4.Relation, r4.Dispute, err)
	}

	// 3. Session isolation: Lab B claim on same subject/predicate must NOT cross-classify Lab A.
	r5, err := store.ClassifyAndRecordClaim(LabClaim{
		SessionID: "s2", CampaignID: "c1", Subject: "code_y", Predicate: "ler",
		Conditions: map[string]any{"p": 0.003}, Value: 0.090, HasValue: true,
		EvidenceRunIDs: []string{"run5"}, Status: "accepted",
	})
	if err != nil || r5.Relation != ClaimRelNovel {
		t.Fatalf("different session must classify as novel, got rel=%q err=%v", r5.Relation, err)
	}
}
