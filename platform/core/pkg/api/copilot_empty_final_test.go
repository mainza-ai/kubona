package api

import (
	"strings"
	"testing"
)

func TestEnsureAssistantTextNeverReturnsEmpty(t *testing.T) {
	cases := []struct {
		name         string
		reply        string
		observations []ToolObservation
		proposal     bool
		wantPrefix   string
	}{
		{"model text wins", "measured -1.1 Ha", []ToolObservation{{Tool: "run_experiment"}}, true, "measured"},
		{"tool-only turn summarizes", "", []ToolObservation{{Tool: "run_experiment"}, {Tool: "get_anchor"}}, false, emptyFinalPrefix},
		{"proposal-only turn explains", "", nil, true, emptyFinalPrefix},
		{"silent turn explains", "", nil, false, emptyFinalPrefix},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ensureAssistantText(tc.reply, tc.observations, tc.proposal)
			if strings.TrimSpace(got) == "" {
				t.Fatalf("empty assistant text returned")
			}
			if !strings.HasPrefix(got, tc.wantPrefix) {
				t.Fatalf("got %q, want prefix %q", got, tc.wantPrefix)
			}
		})
	}
}

func TestChatOutcomeReportsEmptyFinal(t *testing.T) {
	if got := chatOutcome("", false, nil); got != "empty-final" {
		t.Fatalf("empty reply outcome = %q", got)
	}
	if got := chatOutcome("", true, nil); got != "empty-final-with-proposal" {
		t.Fatalf("empty proposal outcome = %q", got)
	}
	if got := chatOutcome(emptyFinalPrefix+". Nothing executed.", false, nil); got != "empty-final" {
		t.Fatalf("synthesized summary outcome = %q", got)
	}
	if got := chatOutcome("answered", false, nil); got != "answered" {
		t.Fatalf("normal outcome = %q", got)
	}
}
