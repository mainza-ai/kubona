package hypotheses

import (
	"math"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/research"
)

// GateCandidates applies the PRA-11 three-axis gate to generated probes.
// Falsifiability and executability are hard requirements; novelty uses the
// measured distance when present and a neutral 0.5 when the caller has no
// corpus (unmeasured is never upgraded to a novelty claim).
func GateCandidates(candidates []Candidate, priorArt []PriorArt) ([]Candidate, []string) {
	kept := make([]Candidate, 0, len(candidates))
	var rejected []string
	th := research.HypothesisThresholds{Novelty: 0.5, Feasibility: 0.5, Falsifiability: 0.5, MinReceipts: 0}
	for _, c := range candidates {
		novelty := 0.5
		if c.NoveltyDistance != nil {
			novelty = math.Max(0, math.Min(1, *c.NoveltyDistance))
		}
		feasibility := 0.0
		if strings.TrimSpace(c.ExperimentKind) != "" && knownExperimentKinds[c.ExperimentKind] {
			feasibility = 1
		}
		falsifiability := 0.0
		if strings.TrimSpace(c.Falsifier) != "" && !strings.EqualFold(strings.TrimSpace(c.Falsifier), strings.TrimSpace(c.Statement)) {
			falsifiability = 1
		}
		decision, err := research.GateHypothesis(research.HypothesisEvidence{
			Novelty: novelty, Feasibility: feasibility, Falsifiability: falsifiability,
			SourceReceipts: len(priorArt), Prediction: c.Falsifier, Executable: feasibility == 1,
		}, th)
		if err != nil || !decision.Pass {
			reason := strings.Join(decision.Reasons, "; ")
			if err != nil {
				reason = err.Error()
			}
			rejected = append(rejected, c.Statement+": "+reason)
			continue
		}
		kept = append(kept, c)
	}
	return kept, rejected
}
