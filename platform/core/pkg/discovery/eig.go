package discovery

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

// CandidateExperiment is one proposed experiment with predicted outcome
// distributions P(outcome | H_i) under each rival hypothesis and estimated USD cost.
type CandidateExperiment struct {
	ExperimentID string         `json:"experiment_id"`
	Description  string         `json:"description"`
	Spec         map[string]any `json:"spec"`
	EstimatedUSD float64        `json:"estimated_usd"`
	// Likelihoods maps hypothesis_id -> probability distribution over discrete outcomes (summing to 1).
	Likelihoods map[string][]float64 `json:"likelihoods"`
}

// EIGSelection is the chosen maximally discriminating experiment with explicit
// rival attribution and mechanism-level simulator trust auditing (Lacuna 704e20641ca635a8).
type EIGSelection struct {
	ExperimentID          string         `json:"experiment_id"`
	Description           string         `json:"description"`
	Spec                  map[string]any `json:"spec"`
	RivalA                string         `json:"rival_a"`
	RivalB                string         `json:"rival_b"`
	ExpectedBits          float64        `json:"expected_bits"`
	AdjustedBits          float64        `json:"adjusted_bits"`
	EstimatedUSD          float64        `json:"estimated_usd"`
	EIGPerUSD             float64        `json:"eig_per_usd"`
	SimulatorTrustFactor  float64        `json:"simulator_trust_factor"`
	SimulatorTrustWarning string         `json:"simulator_trust_warning,omitempty"`
}

// ComputeExpectedInformationGain calculates mutual information I(Y; H) in bits
// for one candidate experiment given the current BeliefState.
func ComputeExpectedInformationGain(beliefs *BeliefState, cand CandidateExperiment) (float64, error) {
	if beliefs == nil || len(beliefs.Hypotheses) < 2 {
		return 0, errors.New("discovery: at least 2 rival hypotheses are required for EIG")
	}
	numOutcomes := 0
	for _, dist := range cand.Likelihoods {
		if len(dist) > numOutcomes {
			numOutcomes = len(dist)
		}
	}
	if numOutcomes < 2 {
		return 0, errors.New("discovery: candidate likelihoods must specify >=2 outcomes")
	}
	marginal := make([]float64, numOutcomes)
	normLik := make(map[string][]float64, len(beliefs.Hypotheses))
	for _, h := range beliefs.Hypotheses {
		raw := cand.Likelihoods[h.HypothesisID]
		dist := make([]float64, numOutcomes)
		sum := 0.0
		for j := 0; j < numOutcomes; j++ {
			if j < len(raw) && raw[j] > 0 && !math.IsNaN(raw[j]) {
				dist[j] = raw[j]
				sum += raw[j]
			}
		}
		if sum <= 0 {
			for j := range dist {
				dist[j] = 1.0 / float64(numOutcomes)
			}
		} else {
			for j := range dist {
				dist[j] /= sum
			}
		}
		normLik[h.HypothesisID] = dist
		for j := range dist {
			marginal[j] += h.PosteriorProb * dist[j]
		}
	}
	// I(Y; H) = H(Y) - sum_h P(h) H(Y | h)
	hY := shannonEntropy(marginal)
	condH := 0.0
	for _, h := range beliefs.Hypotheses {
		condH += h.PosteriorProb * shannonEntropy(normLik[h.HypothesisID])
	}
	eig := hY - condH
	if eig < 0 {
		eig = 0
	}
	return eig, nil
}

func shannonEntropy(probs []float64) float64 {
	h := 0.0
	for _, p := range probs {
		if p > 1e-15 {
			h -= p * math.Log2(p)
		}
	}
	return h
}

// SelectDiscriminatingExperiment ranks candidate experiments by simulator-trust-
// adjusted EIG per USD and names the exact top rival pair (RivalA, RivalB) it
// discriminates (P3.1 + Lacuna 704e20641ca635a8).
func SelectDiscriminatingExperiment(
	beliefs *BeliefState,
	candidates []CandidateExperiment,
	simCalibrationResidual float64,
	simCalibrationTolerance float64,
) ([]EIGSelection, error) {
	if beliefs == nil || len(beliefs.Hypotheses) < 2 {
		return nil, errors.New("discovery: at least 2 rival hypotheses are required")
	}
	if len(candidates) == 0 {
		return nil, errors.New("discovery: at least 1 candidate experiment is required")
	}
	rivalA, rivalB, _ := beliefs.TopRivals()
	trustFactor := 1.0
	trustWarning := ""
	if simCalibrationTolerance > 0 && simCalibrationResidual > simCalibrationTolerance {
		ratio := simCalibrationResidual / simCalibrationTolerance
		trustFactor = 1.0 / (1.0 + (ratio - 1.0))
		trustWarning = fmt.Sprintf(
			"simulator calibration residual %.4f exceeds tolerance %.4f; discounting EIG by %.2fx — prioritize hardware/exact anchor check",
			simCalibrationResidual, simCalibrationTolerance, trustFactor,
		)
	}

	ranked := make([]EIGSelection, 0, len(candidates))
	for _, c := range candidates {
		eig, err := ComputeExpectedInformationGain(beliefs, c)
		if err != nil {
			continue
		}
		adj := eig * trustFactor
		cost := c.EstimatedUSD
		if cost <= 0 {
			// Local zero-USD simulator runs use a small virtual compute floor ($0.01) so EIG/USD stays finite.
			cost = 0.01
		}
		ranked = append(ranked, EIGSelection{
			ExperimentID:          c.ExperimentID,
			Description:           c.Description,
			Spec:                  c.Spec,
			RivalA:                rivalA.HypothesisID,
			RivalB:                rivalB.HypothesisID,
			ExpectedBits:          eig,
			AdjustedBits:          adj,
			EstimatedUSD:          c.EstimatedUSD,
			EIGPerUSD:             adj / cost,
			SimulatorTrustFactor:  trustFactor,
			SimulatorTrustWarning: trustWarning,
		})
	}
	if len(ranked) == 0 {
		return nil, errors.New("discovery: no valid candidates produced EIG")
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].EIGPerUSD != ranked[j].EIGPerUSD {
			return ranked[i].EIGPerUSD > ranked[j].EIGPerUSD
		}
		return ranked[i].AdjustedBits > ranked[j].AdjustedBits
	})
	return ranked, nil
}

// ContradictionExperimentSpec is an actionable experiment designed to settle
// an open scientific dispute between two incompatible claims (P3.3).
type ContradictionExperimentSpec struct {
	DisputeID   string         `json:"dispute_id"`
	ClaimAID    string         `json:"claim_a_id"`
	ClaimBID    string         `json:"claim_b_id"`
	Subject     string         `json:"subject"`
	Predicate   string         `json:"predicate"`
	TargetShots int64          `json:"target_shots"`
	Seeds       []int          `json:"seeds"`
	Spec        map[string]any `json:"spec"`
	Rationale   string         `json:"rationale"`
}

func inferDisputeExperimentKind(d ledger.LabDispute, claimA, claimB *ledger.LabClaim) string {
	joined := strings.ToLower(strings.Join([]string{
		d.Subject, d.Predicate, d.Reason,
	}, " "))
	condHas := func(keys ...string) bool {
		for _, c := range []*ledger.LabClaim{claimA, claimB} {
			if c == nil {
				continue
			}
			for _, k := range keys {
				if _, ok := c.Conditions[k]; ok {
					return true
				}
			}
		}
		return false
	}
	if condHas("molecule", "bond_distance", "atom") ||
		strings.Contains(joined, "h2") ||
		strings.Contains(joined, "lih") ||
		strings.Contains(joined, "beh2") ||
		strings.Contains(joined, "h2o") ||
		strings.Contains(joined, "sto3g") ||
		strings.Contains(joined, "vqe") ||
		strings.Contains(joined, "ground_state_energy") ||
		strings.Contains(joined, "hartree") ||
		strings.Contains(joined, "fci") {
		return "vqe"
	}
	if strings.Contains(joined, "qaoa") || strings.Contains(joined, "maxcut") || strings.Contains(joined, "approximation_ratio") {
		return "qaoa"
	}
	if strings.Contains(joined, "tfim") || strings.Contains(joined, "heisenberg") || strings.Contains(joined, "dmrg") {
		return "spin_chain"
	}
	return "qec_memory_sim"
}

// SynthesizeContradictionExperiment converts an open LabDispute into a high-power
// discriminating experiment specification with fresh independent seeds (P3.3).
func SynthesizeContradictionExperiment(d ledger.LabDispute, claimA, claimB *ledger.LabClaim) ContradictionExperimentSpec {
	shots := int64(4096)
	if claimA != nil && claimA.Shots*2 > shots {
		shots = claimA.Shots * 2
	}
	if claimB != nil && claimB.Shots*2 > shots {
		shots = claimB.Shots * 2
	}
	if shots > 50000 {
		shots = 50000
	}
	spec := map[string]any{
		"kind":       inferDisputeExperimentKind(d, claimA, claimB),
		"subject":    d.Subject,
		"predicate":  d.Predicate,
		"shots":      shots,
		"seeds":      []int{101, 211},
		"dispute_id": d.DisputeID,
	}
	if claimA != nil {
		for k, v := range claimA.Conditions {
			spec[k] = v
		}
	}
	for k, v := range d.DiscriminatingSpec {
		spec[k] = v
	}
	return ContradictionExperimentSpec{
		DisputeID:   d.DisputeID,
		ClaimAID:    d.ClaimAID,
		ClaimBID:    d.ClaimBID,
		Subject:     d.Subject,
		Predicate:   d.Predicate,
		TargetShots: shots,
		Seeds:       []int{101, 211},
		Spec:        spec,
		Rationale:   fmt.Sprintf("Settle open dispute %s (%s) between %s and %s with %d shots across 2 independent seeds", d.DisputeID, d.Reason, d.ClaimAID, d.ClaimBID, shots),
	}
}
