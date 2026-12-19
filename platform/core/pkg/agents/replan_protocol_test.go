package agents

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/chemistryprotocol"
)

func chemPolicyHash(c byte) string {
	return string(c) + strings.Repeat("0", 63)
}

func chemVQEResult(energy float64, policy string) []byte {
	raw, _ := json.Marshal(map[string]any{
		"success": true, "result_version": "experiment-result-v1", "kind": "vqe",
		"molecule": "H2", "energy": energy, "fci_exact_energy": -1.13727,
		"uncertainty": 1e-4, "delta_mha": 0.1, "claimable": true, "measured": true,
		"hardware": false, "active_space_policy_hash": policy,
	})
	return raw
}

func TestReplanActiveSpaceProtocolDiffBlocksSilentMixing(t *testing.T) {
	state, _ := json.Marshal(&CampaignState{SessionID: "s1", QuantumFactors: QuantumFactors{TargetMolecule: "H2"}})
	oldH, newH := chemPolicyHash('a'), chemPolicyHash('b')
	// First result establishes the campaign baseline.
	updated, changed, note := ReplanWithJobResult(state, "job1", "vqe_run", chemVQEResult(-1.1372, oldH), "")
	if !changed {
		t.Fatalf("first fold should change campaign: %s", note)
	}
	var cs CampaignState
	if err := json.Unmarshal(updated, &cs); err != nil {
		t.Fatal(err)
	}
	if cs.ActiveSpacePolicyHash != oldH {
		t.Fatalf("baseline hash not stored: %q", cs.ActiveSpacePolicyHash)
	}
	measuredBefore := cs.Measurement
	// Second result with a different active space must be blocked and recorded.
	updated2, changed2, _ := ReplanWithJobResult(updated, "job2", "vqe_run", chemVQEResult(-1.1372, newH), "")
	if !changed2 {
		t.Fatalf("blocked protocol diff should record the diff in the campaign")
	}
	var cs2 CampaignState
	if err := json.Unmarshal(updated2, &cs2); err != nil {
		t.Fatal(err)
	}
	if cs2.ActiveSpacePolicyHash != oldH {
		t.Fatalf("blocked result must not overwrite campaign baseline: %q", cs2.ActiveSpacePolicyHash)
	}
	if len(cs2.ProtocolDiffs) != 1 || cs2.ProtocolDiffs[0].ApprovalValid {
		t.Fatalf("expected one unapproved diff, got %+v", cs2.ProtocolDiffs)
	}
	if cs2.ProtocolDiffs[0].ChangedPoints[0].JobID != "job2" {
		t.Fatalf("diff must cite the blocked job: %+v", cs2.ProtocolDiffs[0].ChangedPoints)
	}
	if len(cs2.Experiments) != len(cs.Experiments) || (measuredBefore == nil) != (cs2.Measurement == nil) {
		t.Fatalf("blocked result was folded into campaign evidence")
	}
	// A matching recorded approval allows the transition and records the diff.
	cs.ProtocolApprovals = []chemistryprotocol.Approval{{
		Approved: true, ApprovedBy: "operator", Rationale: "expand active space for stretched bond",
		PolicyHash: []string{oldH, newH},
	}}
	stateWithApproval, _ := json.Marshal(&cs)
	updated3, changed3, note3 := ReplanWithJobResult(stateWithApproval, "job3", "vqe_run", chemVQEResult(-1.1373, newH), "")
	if !changed3 {
		t.Fatalf("approved protocol change should fold: %s", note3)
	}
	var cs3 CampaignState
	if err := json.Unmarshal(updated3, &cs3); err != nil {
		t.Fatal(err)
	}
	if cs3.ActiveSpacePolicyHash != newH {
		t.Fatalf("approved transition should update baseline: %q", cs3.ActiveSpacePolicyHash)
	}
	if len(cs3.ProtocolDiffs) == 0 || !cs3.ProtocolDiffs[len(cs3.ProtocolDiffs)-1].ApprovalValid {
		t.Fatalf("approved diff not recorded: %+v", cs3.ProtocolDiffs)
	}
}
