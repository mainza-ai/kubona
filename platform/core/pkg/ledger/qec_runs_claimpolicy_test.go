package ledger

import (
	"encoding/json"
	"testing"
)

// WP-01 regression: every QEC result kind and provenance tier projects
// claimable=false under policy v1, even with valid measured shot metrics.
func TestQecClaimPolicyAllKindsAndProvenanceTiers(t *testing.T) {
	kinds := []string{
		"qec_code_eval", "qec_distance", "qec_memory_sim",
		"qec_campaign_a", "qec_campaign_b", "qec_magic_state_search",
	}
	for _, kind := range kinds {
		for _, tier := range []string{"server_measured", "external_unverified"} {
			for _, shots := range []int64{0, 2000} {
				rec := QecRunRecord{
					RunID: "run_" + kind, SessionID: "s1", Kind: kind,
					CodeCanonicalHash: "hash", CodeFamily: "surface", Shots: shots,
					LogicalErrorRate: 0.01, CILow: 0.005, CIHigh: 0.02,
					ExecutionStatus: "completed", MeasurementStatus: "valid",
					ScientificOutcome: "supports", ProvenanceTier: tier,
				}
				claimable, evidenceClass, limitations, policy := ProjectQecRunClaimability(rec)
				if claimable || policy != QecClaimPolicyVersion || evidenceClass == "" || limitations == "" {
					t.Fatalf("%s/%s shots=%d claimable=%v evidence=%q limitations=%q policy=%q", kind, tier, shots, claimable, evidenceClass, limitations, policy)
				}
				raw, err := json.Marshal(rec)
				if err != nil {
					t.Fatal(err)
				}
				var view map[string]any
				if err := json.Unmarshal(raw, &view); err != nil {
					t.Fatal(err)
				}
				if view["claimable"] != false || view["claim_policy_version"] != QecClaimPolicyVersion {
					t.Fatalf("row projection drifted for %s/%s shots=%d: %v", kind, tier, shots, view)
				}
			}
		}
	}
}
