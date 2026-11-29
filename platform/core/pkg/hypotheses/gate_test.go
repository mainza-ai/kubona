package hypotheses

import "testing"

func TestGateCandidatesRejectsNonFalsifiableAndUnrunnable(t *testing.T) {
	in := []Candidate{
		{Statement: "valid", Falsifier: "energy below -1.0", ExperimentKind: "vqe"},
		{Statement: "no falsifier", ExperimentKind: "vqe"},
		{Statement: "unknown rail", Falsifier: "x", ExperimentKind: "made-up"},
	}
	kept, rejected := GateCandidates(in, nil)
	if len(kept) != 1 || kept[0].Statement != "valid" {
		t.Fatalf("kept=%+v", kept)
	}
	if len(rejected) != 2 {
		t.Fatalf("rejected=%v", rejected)
	}
}
