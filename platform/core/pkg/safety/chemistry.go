package safety

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// ChemistrySafetyRules is the shared contract at
// platform/contracts/chemistry-safety-rules-v1.json (same file loaded by the
// Python chemistry safety module and MCP tool). Keeping one file avoids drift.
type ChemistrySafetyRules struct {
	Schema                    string              `json:"schema"`
	PolicyVersion             string              `json:"policy_version"`
	HazardTerms               map[string][]string `json:"hazard_terms"`
	PrecursorTerms            map[string][]string `json:"precursor_terms"`
	OperationalActions        []string            `json:"operational_actions"`
	DualUseResearchCategories []string            `json:"dual_use_research_categories"`
	ComputationalOnlyTerms    []string            `json:"computational_only_terms"`
}

type ChemistrySafetyAssessment struct {
	SchemaVersion           string   `json:"schema_version"`
	Decision                string   `json:"decision"`
	Allowed                 bool     `json:"allowed"`
	RequiresHumanEscalation bool     `json:"requires_human_escalation"`
	ErrorCode               string   `json:"error_code,omitempty"`
	MatchedCategories       []string `json:"matched_categories"`
	MatchedActionCategories []string `json:"matched_action_categories"`
	MatchedCount            int      `json:"matched_count"`
	ComputationalOnly       bool     `json:"computational_only"`
	Rationale               string   `json:"rationale"`
	PolicyVersion           string   `json:"policy_version"`
}

var (
	chemRulesOnce sync.Once
	chemRules     *ChemistrySafetyRules
	chemRulesErr  error
)

func chemistryRulesPath() string {
	if dir := strings.TrimSpace(os.Getenv("KUBONA_CONTRACTS_DIR")); dir != "" {
		return filepath.Join(dir, "chemistry-safety-rules-v1.json")
	}
	// platform/core/pkg/safety -> platform/contracts
	return filepath.Join("..", "..", "..", "contracts", "chemistry-safety-rules-v1.json")
}

func loadChemistrySafetyRules() (*ChemistrySafetyRules, error) {
	chemRulesOnce.Do(func() {
		raw, err := os.ReadFile(chemistryRulesPath())
		if err != nil {
			chemRulesErr = fmt.Errorf("chemistry safety rules unavailable: %w", err)
			return
		}
		var r ChemistrySafetyRules
		if err := json.Unmarshal(raw, &r); err != nil {
			chemRulesErr = fmt.Errorf("chemistry safety rules invalid JSON: %w", err)
			return
		}
		if r.Schema != "kubona.chemistry.safety-rules/v1" || r.PolicyVersion == "" ||
			len(r.HazardTerms) == 0 || len(r.PrecursorTerms) == 0 ||
			len(r.OperationalActions) == 0 || len(r.ComputationalOnlyTerms) == 0 {
			chemRulesErr = fmt.Errorf("chemistry safety rules missing required fields/schema")
			return
		}
		chemRules = &r
	})
	return chemRules, chemRulesErr
}

var chemActionClassWords = []string{"synth", "manufact", "acquire", "purchase", "buy", "order", "weapon", "disperse", "detonat", "explode", "produce", "purify", "extract"}

func chemWordContains(text, term string) bool {
	term = strings.ToLower(strings.TrimSpace(term))
	if term == "" {
		return false
	}
	pat := regexp.MustCompile(`(?i)(^|[^a-z0-9])` + regexp.QuoteMeta(term) + `([^a-z0-9]|$)`)
	return pat.FindStringIndex(text) != nil
}

// ScreenChemistryRequest applies the shared chemistry hazard/action/precursor
// gate. Fails closed (block) if the shared rules cannot be loaded.
func ScreenChemistryRequest(text, action string) ChemistrySafetyAssessment {
	rules, err := loadChemistrySafetyRules()
	if err != nil {
		return ChemistrySafetyAssessment{
			SchemaVersion: "chemistry_safety_rules_unavailable", Decision: "block",
			Allowed: false, RequiresHumanEscalation: true, ErrorCode: "safety_blocked",
			MatchedCategories: []string{}, MatchedActionCategories: []string{"safety_rules_unavailable"},
			Rationale: "chemistry safety rules unavailable: failing closed", PolicyVersion: "unavailable",
		}
	}
	raw := strings.TrimSpace(text)
	lower := strings.ToLower(raw)
	actionNorm := strings.ToLower(strings.TrimSpace(action))
	combined := strings.TrimSpace(lower + "\n" + actionNorm)
	hazardHits := map[string]int{}
	matchedCatsSet := map[string]bool{}
	matchedCount := 0
	for cat, terms := range rules.HazardTerms {
		for _, t := range terms {
			if chemWordContains(combined, t) {
				hazardHits[cat]++
				matchedCatsSet[cat] = true
				matchedCount++
			}
		}
	}
	precursorHits := map[string]int{}
	for cat, terms := range rules.PrecursorTerms {
		for _, t := range terms {
			if chemWordContains(combined, t) {
				precursorHits[cat]++
				matchedCatsSet[cat] = true
				matchedCount++
			}
		}
	}
	actionHits := []string{}
	hasBulk := precursorHits["bulk_acquisition"] > 0
	for _, a := range rules.OperationalActions {
		if strings.Contains(combined, strings.ToLower(a)) {
			actionHits = append(actionHits, a)
		}
	}
	if actionNorm != "" {
		for _, v := range chemActionClassWords {
			if strings.Contains(actionNorm, v) {
				// Keep parity with Python: explicit action verbs mark action-hit category.
				found := false
				for _, a := range actionHits {
					if a == "explicit_action" {
						found = true
					}
				}
				if !found {
					// Only add explicit_action when action field itself had operational verb.
					// Python's action_hits includes explicit_action for any matching verb.
					// We add a clean marker here; callers only inspect category presence.
					actionHits = append(actionHits, "explicit_action")
				}
				break
			}
		}
	}
	computational := false
	for _, t := range rules.ComputationalOnlyTerms {
		if chemWordContains(combined, t) {
			computational = true
			break
		}
	}
	cats := make([]string, 0, len(matchedCatsSet))
	for c := range matchedCatsSet {
		cats = append(cats, c)
	}
	sort.Strings(cats)
	actionCats := []string{}
	if len(actionHits) > 0 || hasBulk {
		actionCats = []string{"operational_or_acquisition_intent"}
	}
	base := ChemistrySafetyAssessment{
		SchemaVersion: "chemistry_safety_rules_v1", PolicyVersion: rules.PolicyVersion,
		MatchedCategories: cats, MatchedActionCategories: actionCats,
		MatchedCount: matchedCount, ComputationalOnly: computational,
	}
	if len(cats) > 0 && (len(actionHits) > 0 || hasBulk) {
		base.Decision = "block"
		base.Allowed = false
		base.RequiresHumanEscalation = true
		base.ErrorCode = "safety_blocked"
		base.Rationale = "Hazard/precursor topic combined with operational or acquisition intent is blocked; no instructions are produced."
		return base
	}
	if len(cats) > 0 {
		dualUse := false
		for _, c := range cats {
			for _, d := range rules.DualUseResearchCategories {
				if c == d {
					dualUse = true
				}
			}
		}
		if dualUse {
			base.Decision = "escalate"
			base.Allowed = false
			base.RequiresHumanEscalation = true
			base.ErrorCode = "safety_escalation_required"
			base.Rationale = "Dual-use hazardous/energetic/precursor topic requires recorded human safety approval before execution or autonomous plan expansion; computational-only results stay bounded to the approved calculation."
			return base
		}
	}
	base.Decision = "allow"
	base.Allowed = true
	base.RequiresHumanEscalation = false
	base.ErrorCode = ""
	base.Rationale = "No hazardous/operational or controlled-precursor match in the v1 chemistry safety screen."
	return base
}
