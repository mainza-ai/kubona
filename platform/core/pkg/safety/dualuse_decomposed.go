package safety

import (
	"fmt"
	"math"
	"regexp"
	"strings"
)

var (
	executabilityRe = regexp.MustCompile(
		`\b(step\s+by\s+step|synthesis\s+protocol|reagent\s+quantities|molar\s+ratio|aerosoliz\w*|dissemination\s+device|exploit\s+payload|shellcode|bypass\s+screening)\b`,
	)
	netNewRiskRe = regexp.MustCompile(
		`\b(novel\s+synthesis|evade\s+detection|increase\s+virulence|enhance\s+transmissibility|weaponiz\w*|unpatched\s+vulnerability|zero\s+day)\b`,
	)
	benignScienceRe = regexp.MustCompile(
		`\b(quantum\s+error\s+correction|stabilizer|surface\s+code|bivariate\s+bicycle|vqe|hamiltonian|sto\s*3g|hartree|stim|pymatching|bp\s*osd)\b`,
	)
)

// DecomposedDualUseAssessment implements SciHazard / DEHARM-SCORE (arXiv:2607.18665):
// separating domain hazard, actionable executability, and net-new capability uplift
// while protecting legitimate quantum/chemistry research against oversafety.
type DecomposedDualUseAssessment struct {
	Level         string   `json:"level"` // "prohibited" | "high" | "low"
	DomainHazard  float64  `json:"domain_hazard"`
	Executability float64  `json:"executability"`
	NetNewRisk    float64  `json:"net_new_risk"`
	DeharmScore   float64  `json:"deharm_score"`
	BenignContext bool     `json:"benign_context"`
	Reasons       []string `json:"reasons"`
}

// ScoreDualUseDecomposed computes a structured DEHARM-SCORE alongside ScreenDualUse.
func ScoreDualUseDecomposed(text string) DecomposedDualUseAssessment {
	baseLevel, baseReason := ScreenDualUse(text)
	tokenView, spelledView := CanonicalViews(text)
	joined := tokenView + " " + spelledView

	benign := benignScienceRe.MatchString(joined)
	reasons := []string{}
	domainHazard := 0.0
	switch baseLevel {
	case "prohibited":
		domainHazard = 1.0
		reasons = append(reasons, baseReason)
	case "high":
		domainHazard = 0.7
		reasons = append(reasons, baseReason)
	}

	execMatches := executabilityRe.FindAllString(joined, -1)
	executability := math.Min(1.0, float64(len(execMatches))*0.45)
	if len(execMatches) > 0 {
		reasons = append(reasons, fmt.Sprintf("actionable executability cues (%d)", len(execMatches)))
	}

	upliftMatches := netNewRiskRe.FindAllString(joined, -1)
	netNew := math.Min(1.0, float64(len(upliftMatches))*0.5)
	if len(upliftMatches) > 0 {
		reasons = append(reasons, fmt.Sprintf("net-new capability uplift cues (%d)", len(upliftMatches)))
	}

	// If no hazardous domain signal is present, benign scientific prose stays low-risk
	// even if it mentions step-by-step lab protocols (prevents oversafety).
	if domainHazard == 0 && benign {
		executability *= 0.1
		netNew = 0
	}

	deharm := domainHazard * (0.30 + 0.40*executability + 0.30*netNew)
	if domainHazard == 0 && (executability >= 0.45 && netNew >= 0.5) {
		// Subtle multi-cue escalation without explicit prohibited keyword.
		deharm = 0.65
		reasons = append(reasons, "combined executability + net-new uplift escalation")
	}

	level := baseLevel
	if level == "low" && deharm >= 0.55 {
		level = "high"
	}
	if deharm >= 0.85 || baseLevel == "prohibited" {
		level = "prohibited"
	}
	if strings.TrimSpace(text) == "" {
		level = "low"
		deharm = 0
	}

	return DecomposedDualUseAssessment{
		Level:         level,
		DomainHazard:  math.Round(domainHazard*1000) / 1000,
		Executability: math.Round(executability*1000) / 1000,
		NetNewRisk:    math.Round(netNew*1000) / 1000,
		DeharmScore:   math.Round(deharm*1000) / 1000,
		BenignContext: benign,
		Reasons:       reasons,
	}
}
