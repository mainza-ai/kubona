package api

// C-07: follow-ups are deterministic, domain-correct and evidence-derived.

import (
	"encoding/json"
	"strings"
	"testing"
)

func followLabels(list []CopilotFollowUp) string {
	parts := make([]string, 0, len(list))
	for _, f := range list {
		parts = append(parts, f.Label)
	}
	return strings.Join(parts, " | ")
}

func TestCopilotFollowUpsAreDomainDeterministic(t *testing.T) {
	vqe := []ToolObservation{{ID: "o1", Tool: "run_experiment", Data: json.RawMessage(`{"molecule":"H2","bond_distance":0.74,"energy":-1.137,"fci_exact_energy":-1.137}`)}}
	chem := followLabels(buildCopilotFollowUps(vqe, nil, nil))
	if !strings.Contains(chem, "PES") || !strings.Contains(chem, "anchor") {
		t.Fatalf("VQE observation must yield PES/anchor follow-ups, got %q", chem)
	}

	qecObs := []ToolObservation{{ID: "o2", Tool: "run_experiment", Data: json.RawMessage(`{"ler":0.01,"d_circ":3,"distance":3,"decoder":"bplsd"}`)}}
	qec := followLabels(buildCopilotFollowUps(qecObs, nil, nil))
	if !strings.Contains(qec, "Frontier view") || !strings.Contains(qec, "File a claim") {
		t.Fatalf("QEC observation must yield frontier/claim follow-ups, got %q", qec)
	}
	if strings.Contains(qec, "PES") || strings.Contains(qec, "anchor") {
		t.Fatalf("no chemistry chips on a QEC turn, got %q", qec)
	}

	// A QEC signal wins even when chemistry words appear alongside it.
	mixed := []ToolObservation{{ID: "o3", Tool: "run_experiment", Data: json.RawMessage(`{"molecule":"H2","ler":0.02,"decoder":"bplsd"}`)}}
	if got := followLabels(buildCopilotFollowUps(mixed, nil, nil)); strings.Contains(got, "PES") {
		t.Fatalf("mixed turn must classify as QEC, got %q", got)
	}

	proposal := json.RawMessage(`{"qasm":"OPENQASM 2.0;"}`)
	if got := followLabels(buildCopilotFollowUps(nil, &proposal, nil)); !strings.Contains(got, "Launch the proposal") {
		t.Fatalf("proposal turn must suggest launching it, got %q", got)
	}
	if got := followLabels(buildCopilotFollowUps(nil, nil, &CitationReport{Unverified: 2})); !strings.Contains(got, "Review citations") {
		t.Fatalf("unverified citations must be actionable, got %q", got)
	}
	if got := followLabels(buildCopilotFollowUps(nil, nil, nil)); got != "Summarize" {
		t.Fatalf("empty turn falls back to a general chip, got %q", got)
	}
}
