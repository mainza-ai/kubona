package api

import (
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/ifc"
)

// C-06: lifecycle/ledger tools stay trusted; literature is external. The old
// boolean flipped after ANY tool, which blocked create->start->step in one turn.
func TestToolOutputIntegrityClassification(t *testing.T) {
	for _, trusted := range []string{
		"create_mission", "start_mission", "step_mission", "pause_mission",
		"stop_mission", "get_campaign", "list_jobs", "get_anchor", "run_experiment",
	} {
		if got := toolOutputIntegrity(trusted, false); got != ifc.TrustedInternal {
			t.Fatalf("%s classified %s, want trusted_internal", trusted, got)
		}
	}
	for _, external := range []string{"query_literature", "ground_literature", "web_search", "fetch_url"} {
		if got := toolOutputIntegrity(external, true); got != ifc.ExternalUntrusted {
			t.Fatalf("%s classified %s, want external_untrusted", external, got)
		}
	}
	// Lattice join is monotone: one external read poisons the rest of the turn.
	label := ifc.TrustedInternal.Join(toolOutputIntegrity("create_mission", false))
	if label.IsExternal() {
		t.Fatal("trusted lifecycle tool must not taint the turn")
	}
	label = label.Join(toolOutputIntegrity("query_literature", true))
	if !label.IsExternal() {
		t.Fatal("literature must raise external_untrusted")
	}
	if got := label.Join(toolOutputIntegrity("step_mission", false)); !got.IsExternal() {
		t.Fatal("join must stay external after a trusted tool")
	}
}
