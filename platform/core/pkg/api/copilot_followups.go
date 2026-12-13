package api

// C-07: deterministic follow-up suggestions. They are derived from the turn's
// own evidence (tool observations, proposal, citation report) and never from
// the model: the copilot cannot invent a next step that the server did not
// observe. One classifier keeps chemistry chips off QEC turns.

import (
	"encoding/json"
	"strings"
)

// CopilotFollowUp is one suggested next action rendered as a chip.
type CopilotFollowUp struct {
	Label  string `json:"label"`
	Prompt string `json:"prompt"`
	Kind   string `json:"kind"` // chemistry | qec | proposal | citation | general
}

// followUpMax caps the chips: a wall of suggestions is noise.
const followUpMax = 4

// classifyTurnDomain reads the observations and proposal for domain signals.
// QEC wins when both appear: a QEC session must never show chemistry chips.
func classifyTurnDomain(observations []ToolObservation, proposal *json.RawMessage) string {
	var text strings.Builder
	for _, o := range observations {
		text.WriteString(o.Tool)
		text.WriteString(" ")
		text.Write(o.Data)
		text.WriteString(" ")
	}
	if proposal != nil {
		text.Write(*proposal)
	}
	t := strings.ToLower(text.String())
	qecSignals := []string{"qec", "logical_error", "logical error", "surface_code", "surface code", "decoder", "\"ler\"", "d_circ", "bb_code", "stabilizer"}
	chemSignals := []string{"molecule", "bond_distance", "bond distance", "fci", "vqe", "pes", "hf_energy", "orbital", "chemistry", "hamiltonian"}
	hasQEC, hasChem := false, false
	for _, sig := range qecSignals {
		if strings.Contains(t, sig) {
			hasQEC = true
			break
		}
	}
	for _, sig := range chemSignals {
		if strings.Contains(t, sig) {
			hasChem = true
			break
		}
	}
	switch {
	case hasQEC:
		return "qec"
	case hasChem:
		return "chemistry"
	default:
		return "general"
	}
}

// buildCopilotFollowUps returns at most followUpMax deterministic next steps.
func buildCopilotFollowUps(observations []ToolObservation, proposal *json.RawMessage, citations *CitationReport) []CopilotFollowUp {
	out := []CopilotFollowUp{}
	switch classifyTurnDomain(observations, proposal) {
	case "qec":
		out = append(out,
			CopilotFollowUp{Label: "Next distance", Prompt: "Run the same code at the next odd distance and compare the logical error rate.", Kind: "qec"},
			CopilotFollowUp{Label: "Frontier view", Prompt: "Show the accuracy-vs-latency Pareto frontier for these decoders.", Kind: "qec"},
			CopilotFollowUp{Label: "File a claim", Prompt: "Record this measured result as a claim with its evidence.", Kind: "qec"},
		)
	case "chemistry":
		out = append(out,
			CopilotFollowUp{Label: "Scan the PES", Prompt: "Run a PES scan around this geometry and report the minimum.", Kind: "chemistry"},
			CopilotFollowUp{Label: "Check the anchor", Prompt: "Compare this energy against the FCI classical anchor and report the gap in mHa.", Kind: "chemistry"},
		)
	}
	if proposal != nil && len(*proposal) > 0 {
		out = append(out, CopilotFollowUp{Label: "Launch the proposal", Prompt: "Launch the proposed experiment now.", Kind: "proposal"})
	}
	if citations != nil && citations.Unverified > 0 {
		out = append(out, CopilotFollowUp{Label: "Review citations", Prompt: "Show the citations for this answer and their verification status.", Kind: "citation"})
	}
	if len(out) == 0 {
		out = append(out, CopilotFollowUp{Label: "Summarize", Prompt: "Summarize the evidence in this turn.", Kind: "general"})
	}
	if len(out) > followUpMax {
		out = out[:followUpMax]
	}
	return out
}
