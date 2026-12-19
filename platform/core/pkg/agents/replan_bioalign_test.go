package agents

import (
	"encoding/json"
	"strings"
	"testing"
)

func bioAlignFoldFixture() []byte {
	return []byte(`{
		"session_id":"sess-bio",
		"research_goal":"compare protein structures",
		"target_system":"1MBO vs 1ASH",
		"quantum_factors":{},
		"classical_anchor":{},
		"trajectory":[],
		"branches":[],
		"notebook":{"id":"nb-bio","title":"Bio campaign","created_at":"2026-12-18T00:00:00Z","sections":[]},
		"updated_at":"2026-12-18T00:00:00Z"
	}`)
}

func TestReplanFoldsBioAlignAsComputationalNotClaimable(t *testing.T) {
	result := []byte(`{
		"result_version":"experiment-result-v1","success":true,"kind":"bio_align","mode":"align",
		"claimable":false,"measured":false,"hardware":false,
		"evidence_class":"computational_structure_alignment","experimental_validation":"not_assessed",
		"best":{"target_id":"1ash","tm_score":0.7901,"rmsd":1.9796,"aligned_residues":139},
		"hits":[{"target_id":"1ash","tm_score":0.7901,"rmsd":1.9796,"aligned_residues":139}]
	}`)
	updated, changed, note := ReplanWithJobResult(bioAlignFoldFixture(), "job-bio-1", "bio_align", result, "")
	if !changed {
		t.Fatalf("bio_align fold did not change state: %s", note)
	}
	var state CampaignState
	if err := json.Unmarshal(updated, &state); err != nil {
		t.Fatalf("updated state undecodable: %v", err)
	}
	if len(state.Experiments) != 1 {
		t.Fatalf("expected one campaign experiment, got %d", len(state.Experiments))
	}
	exp := state.Experiments[0]
	if exp.Kind != "bio_align" || exp.BestTarget != "1ash" || exp.AlignedResidues != 139 {
		t.Fatalf("unexpected folded experiment: %+v", exp)
	}
	if exp.Measured || exp.Claimable || exp.Hardware {
		t.Fatalf("bio_align must fold measured=false claimable=false hardware=false: %+v", exp)
	}
	if exp.TMScore == nil || *exp.TMScore < 0.79 || *exp.TMScore > 0.80 {
		t.Fatalf("TM score not preserved: %+v", exp.TMScore)
	}
	if state.Notebook == nil || len(state.Notebook.Sections) == 0 {
		t.Fatal("notebook line missing")
	}
	line := state.Notebook.Sections[len(state.Notebook.Sections)-1]
	for _, want := range []string{"bio_align", "computational", "claimable=false", "target=1ash"} {
		if !strings.Contains(line, want) {
			t.Fatalf("notebook line missing %q: %s", want, line)
		}
	}
}

func TestReplanRefusesClaimedBioAlignAndMissingEvidenceGate(t *testing.T) {
	claimed := []byte(`{
		"result_version":"experiment-result-v1","success":true,"kind":"bio_align","mode":"align",
		"claimable":true,"evidence_class":"computational_structure_alignment","experimental_validation":"not_assessed",
		"best":{"target_id":"1ash","tm_score":0.8,"rmsd":1.0,"aligned_residues":10}
	}`)
	if _, changed, _ := ReplanWithJobResult(bioAlignFoldFixture(), "job-bio-2", "bio_align", claimed, ""); changed {
		t.Fatal("claimed bio_align result must not fold")
	}
	missingGate := []byte(`{
		"result_version":"experiment-result-v1","success":true,"kind":"bio_align","mode":"align",
		"claimable":false,
		"best":{"target_id":"1ash","tm_score":0.8,"rmsd":1.0,"aligned_residues":10}
	}`)
	if _, changed, _ := ReplanWithJobResult(bioAlignFoldFixture(), "job-bio-3", "bio_align", missingGate, ""); changed {
		t.Fatal("bio_align result missing the evidence gate must not fold")
	}
}
