package agents

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func TestM4BlackboardBlindedReviewLeasedQueueAndEqualBudgetAblation(t *testing.T) {
	l, err := ledger.OpenLedger(filepath.Join(t.TempDir(), "m4_lab.db"))
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	defer l.Close()

	// 1. Verify schema enforcement rejects unsupported objections & ungrounded verdicts.
	if _, err := l.PostBlackboardMessage(ledger.BlackboardEnvelope{
		SessionID: "s1", Type: "objection", Author: "rev1", TargetID: "p1",
	}); err == nil {
		t.Fatal("unsupported objection without reason or evidence must be rejected")
	}
	if _, err := l.PostBlackboardMessage(ledger.BlackboardEnvelope{
		SessionID: "s1", Type: "verdict", Author: "exec", TargetID: "p1",
	}); err == nil {
		t.Fatal("ungrounded verdict without evidence_artifact_ids must be rejected")
	}

	// 2. Verify leased task queue expiration reclamation.
	var q ledger.TaskQueueStore = l
	enq, err := q.EnqueueLabTask(ledger.LabTask{CampaignID: "c-lease", SessionID: "s1", TaskType: "sim", Payload: map[string]any{"x": 1}})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	leased1, err := q.LeaseLabTask([]string{"sim"}, "worker-1", 10*time.Millisecond)
	if err != nil || leased1 == nil || leased1.TaskID != enq.TaskID {
		t.Fatalf("lease 1 failed: %+v err=%v", leased1, err)
	}
	time.Sleep(25 * time.Millisecond)
	leased2, err := q.LeaseLabTask([]string{"sim"}, "worker-2", 5*time.Minute)
	if err != nil || leased2 == nil || leased2.LeaseOwner != "worker-2" || leased2.AttemptCount != 2 {
		t.Fatalf("expired lease was not reclaimed: %+v err=%v", leased2, err)
	}
	if err := q.CompleteLabTask(leased2.TaskID, "worker-2", "completed", map[string]any{"ok": true}); err != nil {
		t.Fatalf("complete task: %v", err)
	}

	// 3. Verify Blinded Review + Have-We-Tried Deduplication + Equal-Budget Ablation.
	runCounter := 0
	proposals := []CandidateProposal{
		{ProposalID: "p1", Proposer: "proposer-algebraic", CodeCanonicalHash: "hash_A", CodeFamily: "weight5_bb", ScheduleID: "depth7", NoiseModel: "si1000", Decoder: "bplsd", PPhysical: 0.001, Rounds: 6, Rung0To3Passed: true, N: 72, K: 8, DProved: 6},
		// Exact duplicate of p1 -> Blackboard MUST skip without spending compute!
		{ProposalID: "p2_dup", Proposer: "proposer-schedule", CodeCanonicalHash: "hash_A", CodeFamily: "weight5_bb", ScheduleID: "depth7", NoiseModel: "si1000", Decoder: "bplsd", PPhysical: 0.001, Rounds: 6, Rung0To3Passed: true, N: 72, K: 8, DProved: 6},
		// Failed Rung 0-3 -> reviewers MUST NOT be invoked!
		{ProposalID: "p3_rung_fail", Proposer: "proposer-algebraic", CodeCanonicalHash: "hash_bad", CodeFamily: "weight5_bb", ScheduleID: "depth7", NoiseModel: "si1000", Decoder: "bplsd", PPhysical: 0.001, Rounds: 6, Rung0To3Passed: false},
		// Novel valid candidate B
		{ProposalID: "p4", Proposer: "proposer-schedule", CodeCanonicalHash: "hash_B", CodeFamily: "weight5_bb", ScheduleID: "depth7", NoiseModel: "si1000", Decoder: "bplsd", PPhysical: 0.001, Rounds: 6, Rung0To3Passed: true, N: 90, K: 8, DProved: 8},
		// Novel candidate C where simulation_reviewer disagrees with theory_reviewer
		{ProposalID: "p5_disagree", Proposer: "proposer-algebraic", CodeCanonicalHash: "hash_C", CodeFamily: "weight5_bb", ScheduleID: "depth7", NoiseModel: "si1000", Decoder: "bplsd", PPhysical: 0.001, Rounds: 6, Rung0To3Passed: true, N: 90, K: 8, DProved: 8},
	}

	reviewer := func(role string, in BlindReviewInput) BlindReviewDecision {
		if in.Proposal.ProposalID == "p5_disagree" && role == "simulation_reviewer" {
			return BlindReviewDecision{Approve: false, Reason: "hook-error path lowers d_circ below d"}
		}
		return BlindReviewDecision{Approve: true, Reason: "sound construction", Evidence: []string{"rung3_pass"}}
	}
	executor := func(p CandidateProposal) (ledger.QecRunRecord, error) {
		runCounter++
		return ledger.QecRunRecord{
			RunID:             fmt.Sprintf("qec_m4_%d", runCounter),
			SessionID:         "ablation-multi",
			CampaignID:        "camp-ablation-multi",
			CodeCanonicalHash: p.CodeCanonicalHash,
			CodeFamily:        p.CodeFamily,
			N:                 p.N,
			K:                 p.K,
			DProved:           p.DProved,
			ScheduleID:        p.ScheduleID,
			NoiseModel:        p.NoiseModel,
			Decoder:           p.Decoder,
			PPhysical:         p.PPhysical,
			Rounds:            p.Rounds,
			Basis:             "z",
			Seeds:             []int{7, 11},
			Shots:             100000,
			Errors:            12,
			LogicalErrorRate:  1.2e-4,
			ExecutionStatus:   "completed",
			MeasurementStatus: "valid",
			ScientificOutcome: "supports",
		}, nil
	}

	ablation, err := RunEqualBudgetAblation(l, proposals, 2, reviewer, executor)
	if err != nil {
		t.Fatalf("ablation failed: %v", err)
	}
	if ablation.MultiAgentVerified != 2 {
		t.Fatalf("expected multi-agent lab to verify 2 unique candidates in budget=2, got %+v", ablation)
	}
	if ablation.SingleAgentVerified != 1 || ablation.SingleAgentDuplicateRate <= 0 {
		t.Fatalf("expected single-agent baseline to waste 1 of 2 budget runs on duplicate, got %+v", ablation)
	}
	if !ablation.MultiAgentWinsPerBudget {
		t.Fatalf("multi-agent must beat single-agent per budget: %+v", ablation)
	}
}
