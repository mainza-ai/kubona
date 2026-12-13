package api

// C-13: the six domain schemas and their field-scoped validation.

import (
	"strings"
	"testing"
)

func TestMissionSchemasCoverEveryDomain(t *testing.T) {
	for _, d := range []string{"experiment", "qec", "math", "advantage", "ml", "paper"} {
		if _, ok := missionDomainSchemas[d]; !ok {
			t.Fatalf("missing schema for domain %q", d)
		}
	}
	if got := missionDomainList(); len(got) != 6 || got[0] != "advantage" {
		t.Fatalf("domain list = %v", got)
	}
}

func TestValidateMissionPayload(t *testing.T) {
	cases := []struct {
		name    string
		domain  string
		payload map[string]any
		wantErr string
	}{
		{"valid qec", "qec", map[string]any{"distance": 3, "rounds": 2, "shots": 500, "decoder": "bplsd"}, ""},
		{"even distance is normalized downstream", "qec", map[string]any{"distance": 4}, ""},
		{"distance below minimum", "qec", map[string]any{"distance": 1}, "payload.distance"},
		{"distance wrong type", "qec", map[string]any{"distance": "three"}, "payload.distance"},
		{"unknown decoder", "qec", map[string]any{"decoder": "magic"}, "payload.decoder"},
		{"shots must be an integer", "experiment", map[string]any{"shots": 1.5}, "payload.shots"},
		{"bond distance out of range", "experiment", map[string]any{"bond_distance": 99}, "payload.bond_distance"},
		{"advantage needs job ids", "advantage", map[string]any{}, "payload.hardware_job_id"},
		{"advantage valid", "advantage", map[string]any{"hardware_job_id": "h", "classical_job_id": "c"}, ""},
		{"paper stage enum", "paper", map[string]any{"stage": "nope"}, "payload.stage"},
		{"ml arrays", "ml", map[string]any{"train_samples": "not-array"}, "payload.train_samples"},
		{"unknown domain", "nope", map[string]any{}, "unknown mission domain"},
	}
	for _, tc := range cases {
		err := validateMissionPayload(tc.domain, tc.payload)
		if tc.wantErr == "" {
			if err != nil {
				t.Fatalf("%s: unexpected error %v", tc.name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Fatalf("%s: got %v, want error containing %q", tc.name, err, tc.wantErr)
		}
	}
}
