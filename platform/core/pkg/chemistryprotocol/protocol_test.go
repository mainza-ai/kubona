package chemistryprotocol

import "testing"

func hx(c byte) string {
	b := []byte("0000000000000000000000000000000000000000000000000000000000000000")
	b[0] = c
	return string(b)
}

func TestConsistentProtocolPasses(t *testing.T) {
	h := hx('a')
	rep := Check([]Point{{0, h}, {1, h}}, h, nil)
	if !rep.OK || !rep.Consistent || !rep.Allowed || rep.ProtocolDiff != nil {
		t.Fatalf("unexpected report: %+v", rep)
	}
}

func TestChangedPolicyBlocksWithoutMatchingApproval(t *testing.T) {
	a, b := hx('a'), hx('b')
	rep := Check([]Point{{0, a}, {1, b}}, "", nil)
	if rep.OK || rep.Allowed || rep.ErrorCode != "protocol_diff_unapproved" {
		t.Fatalf("expected refusal, got %+v", rep)
	}
	if rep.ProtocolDiff == nil || len(rep.ProtocolDiff.ChangedPoints) != 1 || rep.ProtocolDiff.ChangedPoints[0].Index != 1 {
		t.Fatalf("protocol diff missing/wrong: %+v", rep.ProtocolDiff)
	}
	// Approval that covers only one observed hash is rejected.
	bad := Check([]Point{{0, a}, {1, b}}, "", &Approval{Approved: true, ApprovedBy: "op", Rationale: "expand", PolicyHash: []string{a}})
	if bad.Allowed {
		t.Fatalf("partial approval must reject: %+v", bad)
	}
	// Approval without signer/rationale is rejected.
	missing := Check([]Point{{0, a}, {1, b}}, "", &Approval{Approved: true, PolicyHash: []string{a, b}})
	if missing.Allowed {
		t.Fatalf("unsigned approval must reject: %+v", missing)
	}
	good := Check([]Point{{0, a}, {1, b}}, "", &Approval{Approved: true, ApprovedBy: "operator", Rationale: "expand active space", PolicyHash: []string{a, b}})
	if !good.OK || !good.Allowed || good.Consistent {
		t.Fatalf("approved change must be allowed but not consistent: %+v", good)
	}
	if good.ProtocolDiff == nil || !good.ProtocolDiff.ApprovalValid {
		t.Fatalf("approval must be recorded: %+v", good.ProtocolDiff)
	}
}

func TestMissingHashRefused(t *testing.T) {
	rep := Check([]Point{{0, ""}, {1, hx('a')}}, "", nil)
	if rep.OK || rep.ErrorCode != "active_space_policy_missing" {
		t.Fatalf("expected missing policy refusal: %+v", rep)
	}
}
