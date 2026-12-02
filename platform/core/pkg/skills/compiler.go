package skills

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
)

// TraceRecord is one verified ledger trace outcome used by the Reflector +
// Curator skill compiler (Learning by Doing / arXiv:2611.01386).
type TraceRecord struct {
	EventID string `json:"event_id"`
	Summary string `json:"summary"`
	Passed  bool   `json:"passed"`
}

// TraceBundle is the input to CompileTraceSkill.
type TraceBundle struct {
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Domain      string        `json:"domain"`
	Steps       []string      `json:"steps"`
	Guardrails  []string      `json:"guardrails,omitempty"`
	Traces      []TraceRecord `json:"traces"`
	MinTrust    float64       `json:"min_trust,omitempty"` // default 0.50 Wilson 95% lower bound
}

// CompiledSkill is a validated, event-cited procedural SKILL.md artifact ready
// for runtime loading by local oMLX/Ollama or cloud executors.
type CompiledSkill struct {
	Name        string   `json:"name"`
	WilsonLower float64  `json:"wilson_lower"`
	PassCount   int      `json:"pass_count"`
	TotalCount  int      `json:"total_count"`
	EventIDs    []string `json:"event_ids"`
	Markdown    string   `json:"markdown"`
}

var skillSlugRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,48}$`)

// WilsonLowerBound returns the conservative lower bound of the 95% Wilson
// score interval (z = 1.96) for k successes out of n Bernoulli trials.
func WilsonLowerBound(successes, total int) float64 {
	if total <= 0 || successes <= 0 {
		return 0
	}
	if successes > total {
		successes = total
	}
	n := float64(total)
	p := float64(successes) / n
	const z = 1.96
	z2 := z * z
	denom := 1.0 + z2/n
	center := p + z2/(2.0*n)
	radius := z * math.Sqrt((p*(1.0-p)+z2/(4.0*n))/n)
	lb := (center - radius) / denom
	if lb < 0 {
		return 0
	}
	return lb
}

// CompileTraceSkill distills verified ledger traces into a Wilson-trust-scored,
// event-cited procedural SKILL.md document. Fails closed when traces are empty,
// uncited, or below the conservative Wilson trust threshold.
func CompileTraceSkill(b TraceBundle) (CompiledSkill, error) {
	name := strings.TrimSpace(strings.ToLower(b.Name))
	if !skillSlugRE.MatchString(name) {
		return CompiledSkill{}, fmt.Errorf("skills compiler: invalid skill name %q (use lowercase slug)", b.Name)
	}
	if strings.TrimSpace(b.Description) == "" {
		return CompiledSkill{}, errors.New("skills compiler: description is required")
	}
	if len(b.Steps) == 0 {
		return CompiledSkill{}, errors.New("skills compiler: at least one procedural step is required")
	}
	if len(b.Traces) == 0 {
		return CompiledSkill{}, errors.New("skills compiler: at least one verified ledger trace is required")
	}

	passed := 0
	eventIDs := make([]string, 0, len(b.Traces))
	seen := make(map[string]struct{}, len(b.Traces))
	for _, tr := range b.Traces {
		eid := strings.TrimSpace(tr.EventID)
		if eid == "" {
			return CompiledSkill{}, errors.New("skills compiler: every trace must cite a non-empty ledger event_id")
		}
		if _, dup := seen[eid]; dup {
			continue
		}
		seen[eid] = struct{}{}
		eventIDs = append(eventIDs, eid)
		if tr.Passed {
			passed++
		}
	}
	total := len(eventIDs)
	lb := WilsonLowerBound(passed, total)
	minTrust := b.MinTrust
	if minTrust <= 0 {
		minTrust = 0.50
	}
	if lb < minTrust {
		return CompiledSkill{}, fmt.Errorf(
			"skills compiler: Wilson 95%% trust lower bound %.3f (%d/%d) below threshold %.2f",
			lb, passed, total, minTrust,
		)
	}

	var md strings.Builder
	md.WriteString("---\n")
	md.WriteString(fmt.Sprintf("name: %s\n", name))
	md.WriteString(fmt.Sprintf("description: %s\n", strings.ReplaceAll(strings.TrimSpace(b.Description), "\n", " ")))
	if strings.TrimSpace(b.Domain) != "" {
		md.WriteString(fmt.Sprintf("domain: %s\n", strings.TrimSpace(b.Domain)))
	}
	md.WriteString(fmt.Sprintf("wilson_trust_95: %.4f\n", lb))
	md.WriteString(fmt.Sprintf("verified_traces: %d/%d\n", passed, total))
	md.WriteString("---\n\n")
	md.WriteString(fmt.Sprintf("# %s\n\n", name))
	md.WriteString(strings.TrimSpace(b.Description) + "\n\n")
	md.WriteString("## Procedure\n\n")
	for i, step := range b.Steps {
		md.WriteString(fmt.Sprintf("%d. %s\n", i+1, strings.TrimSpace(step)))
	}
	if len(b.Guardrails) > 0 {
		md.WriteString("\n## Guardrails\n\n")
		for _, g := range b.Guardrails {
			md.WriteString(fmt.Sprintf("- %s\n", strings.TrimSpace(g)))
		}
	}
	md.WriteString("\n## Verified Ledger Citations\n\n")
	for _, eid := range eventIDs {
		md.WriteString(fmt.Sprintf("- `%s`\n", eid))
	}

	return CompiledSkill{
		Name:        name,
		WilsonLower: lb,
		PassCount:   passed,
		TotalCount:  total,
		EventIDs:    eventIDs,
		Markdown:    md.String(),
	}, nil
}
