package memory

import (
	"math"
	"testing"
)

func TestMemRLQValueAndTwoPhaseRetrieval(t *testing.T) {
	store := NewHindsightStore()

	// Retain two memories with identical lexical similarity to "ibm_fez VQE mitigation".
	goodItem := store.Retain(BankExperiences,
		"ibm_fez VQE mitigation: ISA virtual-RZ CDR with 2-CX Givens achieved 0.82 mHa", 0.5)
	goodID := goodItem.ID
	badItem := store.Retain(BankExperiences,
		"ibm_fez VQE mitigation: legacy ZNE global folding failed model adequacy", 0.5)
	badID := badItem.ID

	// Reinforce goodID positively and badID negatively.
	qGood, err := store.UpdateQValue(goodID, 1.0, 0.5)
	if err != nil {
		t.Fatalf("UpdateQValue good: %v", err)
	}
	if math.Abs(qGood-0.75) > 1e-9 {
		t.Fatalf("expected Q=0.75 after 0.5 + 0.5*(1-0.5), got %.6f", qGood)
	}
	qBad, err := store.UpdateQValue(badID, 0.0, 0.5)
	if err != nil {
		t.Fatalf("UpdateQValue bad: %v", err)
	}
	if math.Abs(qBad-0.25) > 1e-9 {
		t.Fatalf("expected Q=0.25, got %.6f", qBad)
	}

	// Phase-2 50/50 blended recall must rank goodID ahead of badID.
	recalled := store.RecallTwoPhase(BankExperiences, "ibm_fez VQE mitigation", 2000, 0.5)
	if len(recalled) < 2 {
		t.Fatalf("expected at least 2 recalled items, got %d", len(recalled))
	}
	if recalled[0].ID != goodID {
		t.Fatalf("expected high-Q memory %s first, got %s", goodID, recalled[0].ID)
	}

	// Mark a strategic failure warning with high utility and confirm it ranks strongly.
	warnItem := store.Retain(BankExperiences,
		"WARNING ibm_fez VQE mitigation: never use odd/even mixed folding scales", 0.5)
	warnID := warnItem.ID
	if err := store.MarkStrategicFailure(warnID, 0.95); err != nil {
		t.Fatalf("MarkStrategicFailure: %v", err)
	}
	recalled2 := store.RecallTwoPhase(BankExperiences, "ibm_fez VQE mitigation", 2000, 0.5)
	if len(recalled2) == 0 || recalled2[0].ID != warnID || !recalled2[0].StrategicFailure {
		t.Fatalf("expected high-Q strategic failure warning %s ranked first, got %+v", warnID, recalled2[0])
	}
}
