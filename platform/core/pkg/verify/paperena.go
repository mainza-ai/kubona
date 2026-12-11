package verify

import (
	"fmt"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/discovery"
)

// PaperenaInput captures independent scientific validity and scientific value
// axes for non-compensatory manuscript review (Paperena, AI4Science @ NeurIPS 2026).
type PaperenaInput struct {
	// Validity axis (0..1): factual, statistical, and reproducibility soundness.
	ValidityScore    float64  `json:"validity_score"`
	ValidityBlockers []string `json:"validity_blockers,omitempty"`
	// Value axis (0..1): novelty, significance, and clarity.
	ValueScore        float64 `json:"value_score"`
	MinValidity       float64 `json:"min_validity,omitempty"`         // default 0.75
	MinValueForAccept float64 `json:"min_value_for_accept,omitempty"` // default 0.65
}

// PaperenaVerdict is the non-compensatory decision: high Value can NEVER override
// low Validity or any active validity blocker.
type PaperenaVerdict struct {
	ValidityScore float64  `json:"validity_score"`
	ValueScore    float64  `json:"value_score"`
	Valid         bool     `json:"valid"`
	Decision      string   `json:"decision"` // "accept" | "revise_value" | "reject_invalid"
	Reasons       []string `json:"reasons"`
}

// EvaluatePaperena enforces decoupled, non-compensatory Validity vs Value review.
func EvaluatePaperena(in PaperenaInput) PaperenaVerdict {
	minVal := in.MinValidity
	if minVal <= 0 {
		minVal = 0.75
	}
	minValue := in.MinValueForAccept
	if minValue <= 0 {
		minValue = 0.65
	}
	reasons := []string{}
	valid := true
	if len(in.ValidityBlockers) > 0 {
		valid = false
		reasons = append(reasons, fmt.Sprintf("active validity blockers (%d): %s",
			len(in.ValidityBlockers), strings.Join(in.ValidityBlockers, "; ")))
	}
	if in.ValidityScore < minVal {
		valid = false
		reasons = append(reasons, fmt.Sprintf("validity score %.2f < minimum %.2f (high value %.2f cannot compensate)",
			in.ValidityScore, minVal, in.ValueScore))
	}
	if !valid {
		return PaperenaVerdict{
			ValidityScore: in.ValidityScore,
			ValueScore:    in.ValueScore,
			Valid:         false,
			Decision:      "reject_invalid",
			Reasons:       reasons,
		}
	}
	if in.ValueScore < minValue {
		reasons = append(reasons, fmt.Sprintf("valid science (%.2f) but value score %.2f < %.2f",
			in.ValidityScore, in.ValueScore, minValue))
		return PaperenaVerdict{
			ValidityScore: in.ValidityScore,
			ValueScore:    in.ValueScore,
			Valid:         true,
			Decision:      "revise_value",
			Reasons:       reasons,
		}
	}
	reasons = append(reasons, fmt.Sprintf("passed non-compensatory Paperena gate (validity=%.2f, value=%.2f)",
		in.ValidityScore, in.ValueScore))
	return PaperenaVerdict{
		ValidityScore: in.ValidityScore,
		ValueScore:    in.ValueScore,
		Valid:         true,
		Decision:      "accept",
		Reasons:       reasons,
	}
}

// VenueProfile specifies publication requirements for a target venue (P6).
type VenueProfile struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	MaxMainPages        int      `json:"max_main_pages"`
	RequiresArtifactZip bool     `json:"requires_artifact_zip"`
	RequiresDualUsePass bool     `json:"requires_dual_use_pass"`
	RequiresPreregOrExp bool     `json:"requires_prereg_or_exploratory_label"`
	MinValidityScore    float64  `json:"min_validity_score"`
	RequiredSections    []string `json:"required_sections"`
}

// DefaultVenueProfiles returns built-in publication venue profiles.
func DefaultVenueProfiles() map[string]VenueProfile {
	return map[string]VenueProfile{
		"prx_quantum": {
			ID: "prx_quantum", Name: "PRX Quantum", MaxMainPages: 18,
			RequiresArtifactZip: true, RequiresDualUsePass: true, RequiresPreregOrExp: true,
			MinValidityScore: 0.80, RequiredSections: []string{"Abstract", "Introduction", "Methods", "Results", "Discussion"},
		},
		"quantum": {
			ID: "quantum", Name: "Quantum Journal", MaxMainPages: 25,
			RequiresArtifactZip: true, RequiresDualUsePass: true, RequiresPreregOrExp: true,
			MinValidityScore: 0.80, RequiredSections: []string{"Abstract", "Introduction", "Methods", "Results"},
		},
		"nature_physics": {
			ID: "nature_physics", Name: "Nature Physics", MaxMainPages: 10,
			RequiresArtifactZip: true, RequiresDualUsePass: true, RequiresPreregOrExp: true,
			MinValidityScore: 0.85, RequiredSections: []string{"Abstract", "Main", "Methods", "Data Availability"},
		},
		"neurips": {
			ID: "neurips", Name: "NeurIPS", MaxMainPages: 9,
			RequiresArtifactZip: true, RequiresDualUsePass: true, RequiresPreregOrExp: true,
			MinValidityScore: 0.78, RequiredSections: []string{"Abstract", "Introduction", "Experiments", "Limitations"},
		},
		"arxiv": {
			ID: "arxiv", Name: "arXiv Preprint", MaxMainPages: 60,
			RequiresArtifactZip: true, RequiresDualUsePass: true, RequiresPreregOrExp: false,
			MinValidityScore: 0.70, RequiredSections: []string{"Abstract", "Introduction", "Results"},
		},
	}
}

// VenueSubmissionCheck describes a manuscript package being checked against a VenueProfile.
type VenueSubmissionCheck struct {
	PageCount       int             `json:"page_count"`
	SectionsPresent []string        `json:"sections_present"`
	HasArtifactZip  bool            `json:"has_artifact_zip"`
	DualUsePassed   bool            `json:"dual_use_passed"`
	HasPreregOrExp  bool            `json:"has_prereg_or_exploratory_label"`
	Paperena        PaperenaVerdict `json:"paperena"`
}

// VenueReadinessReport reports whether a manuscript is venue-ready.
type VenueReadinessReport struct {
	VenueID  string   `json:"venue_id"`
	Ready    bool     `json:"ready"`
	Blockers []string `json:"blockers"`
}

// CheckVenueReadiness evaluates a manuscript submission against a VenueProfile.
func CheckVenueReadiness(profile VenueProfile, sub VenueSubmissionCheck) VenueReadinessReport {
	blockers := []string{}
	if !sub.Paperena.Valid || sub.Paperena.ValidityScore < profile.MinValidityScore {
		blockers = append(blockers, fmt.Sprintf("Paperena validity %.2f below %s requirement %.2f",
			sub.Paperena.ValidityScore, profile.Name, profile.MinValidityScore))
	}
	if profile.MaxMainPages > 0 && sub.PageCount > profile.MaxMainPages {
		blockers = append(blockers, fmt.Sprintf("main page count %d exceeds %s limit %d",
			sub.PageCount, profile.Name, profile.MaxMainPages))
	}
	if profile.RequiresArtifactZip && !sub.HasArtifactZip {
		blockers = append(blockers, "signed artifact bundle is required")
	}
	if profile.RequiresDualUsePass && !sub.DualUsePassed {
		blockers = append(blockers, "dual-use safety screening has not passed")
	}
	if profile.RequiresPreregOrExp && !sub.HasPreregOrExp {
		blockers = append(blockers, "preregistration seal or explicit exploratory label is required")
	}
	present := map[string]bool{}
	for _, s := range sub.SectionsPresent {
		present[strings.ToLower(strings.TrimSpace(s))] = true
	}
	for _, req := range profile.RequiredSections {
		if !present[strings.ToLower(req)] {
			blockers = append(blockers, fmt.Sprintf("missing required section %q", req))
		}
	}
	return VenueReadinessReport{
		VenueID:  profile.ID,
		Ready:    len(blockers) == 0,
		Blockers: blockers,
	}
}

// RebuttalEntry is one evidence-backed response item in a point-by-point rebuttal.
type RebuttalEntry struct {
	CritiqueID   string `json:"critique_id"`
	Category     string `json:"category"` // "factual_rebuttal" | "experiment_added" | "prose_revision"
	ResponseText string `json:"response_text"`
}

// GenerateRebuttalDraft converts PremiseCheck remediation tasks into a structured
// point-by-point rebuttal letter grounded in authoritative ledger facts (P6).
func GenerateRebuttalDraft(tasks []discovery.RemediationTask) []RebuttalEntry {
	entries := make([]RebuttalEntry, 0, len(tasks))
	for _, t := range tasks {
		switch t.ActionKind {
		case "rebut_premise_error":
			entries = append(entries, RebuttalEntry{
				CritiqueID:   t.CritiqueID,
				Category:     "factual_rebuttal",
				ResponseText: fmt.Sprintf("We respectfully clarify %s (%s): %s", t.CritiqueID, t.TargetSection, t.Instruction),
			})
		case "run_experiment":
			entries = append(entries, RebuttalEntry{
				CritiqueID:   t.CritiqueID,
				Category:     "experiment_added",
				ResponseText: fmt.Sprintf("Following %s (%s), we scheduled/added the requested empirical validation: %s", t.CritiqueID, t.TargetSection, t.Instruction),
			})
		default:
			entries = append(entries, RebuttalEntry{
				CritiqueID:   t.CritiqueID,
				Category:     "prose_revision",
				ResponseText: fmt.Sprintf("We revised section %s in response to %s: %s", t.TargetSection, t.CritiqueID, t.Instruction),
			})
		}
	}
	return entries
}
