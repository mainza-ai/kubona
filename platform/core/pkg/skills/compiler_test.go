package skills

import (
	"strings"
	"testing"
)

func TestCompileTraceSkillTrustAndCitations(t *testing.T) {
	// Low-support trace (1/1 -> Wilson LB ~0.206) must fail closed against default 0.50 gate.
	_, err := CompileTraceSkill(TraceBundle{
		Name:        "cdr-givens-h2",
		Description: "Compile-once ISA virtual-RZ CDR workflow for 2-CX Givens H2",
		Steps:       []string{"Run pre-dispatch power gate", "Dispatch compile-once ISA-RZ CDR"},
		Traces:      []TraceRecord{{EventID: "evt-1", Passed: true}},
	})
	if err == nil {
		t.Fatal("expected low-support 1/1 trace to fail closed below Wilson threshold")
	}

	// 5/5 verified traces (Wilson LB ~0.566) passes and renders cited SKILL.md.
	compiled, err := CompileTraceSkill(TraceBundle{
		Name:        "cdr-givens-h2",
		Description: "Compile-once ISA virtual-RZ CDR workflow for 2-CX Givens H2",
		Domain:      "qem",
		Steps:       []string{"Run pre-dispatch power gate", "Dispatch compile-once ISA-RZ CDR"},
		Guardrails:  []string{"Never dispatch legacy ZNE on Heron without monotonic axis verification"},
		Traces: []TraceRecord{
			{EventID: "evt-101", Passed: true},
			{EventID: "evt-102", Passed: true},
			{EventID: "evt-103", Passed: true},
			{EventID: "evt-104", Passed: true},
			{EventID: "evt-105", Passed: true},
		},
	})
	if err != nil {
		t.Fatalf("CompileTraceSkill failed: %v", err)
	}
	if compiled.WilsonLower < 0.50 {
		t.Fatalf("expected WilsonLower >= 0.50, got %.4f", compiled.WilsonLower)
	}
	for _, want := range []string{"name: cdr-givens-h2", "wilson_trust_95:", "evt-101", "evt-105", "## Guardrails"} {
		if !strings.Contains(compiled.Markdown, want) {
			t.Fatalf("compiled markdown missing %q:\n%s", want, compiled.Markdown)
		}
	}
}
