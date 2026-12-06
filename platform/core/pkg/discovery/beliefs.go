package discovery

import (
	"errors"
	"math"
	"sort"
	"strings"
	"time"
)

// HypothesisBelief tracks one hypothesis's posterior probability, rival links,
// and non-stationary recency decay (arXiv:2606.29182).
type HypothesisBelief struct {
	HypothesisID  string   `json:"hypothesis_id"`
	Statement     string   `json:"statement"`
	ProposerPool  string   `json:"proposer_pool,omitempty"`
	PriorProb     float64  `json:"prior_prob"`
	PosteriorProb float64  `json:"posterior_prob"`
	LogOdds       float64  `json:"log_odds"`
	EvidenceRuns  []string `json:"evidence_runs"`
	LastUpdatedAt string   `json:"last_updated_at"`
}

// BeliefState is the normalized posterior distribution over active rival hypotheses.
type BeliefState struct {
	SessionID   string             `json:"session_id"`
	Hypotheses  []HypothesisBelief `json:"hypotheses"`
	EntropyBits float64            `json:"entropy_bits"`
	UpdatedAt   string             `json:"updated_at"`
}

// NewBeliefState initializes a normalized belief distribution with structural
// deduplication so near-identical statements do not split posterior mass.
func NewBeliefState(sessionID string, items []HypothesisBelief) *BeliefState {
	seen := map[string]bool{}
	deduped := make([]HypothesisBelief, 0, len(items))
	for _, it := range items {
		key := strings.ToLower(strings.TrimSpace(it.Statement))
		if key == "" {
			key = it.HypothesisID
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		if it.PriorProb <= 0 {
			it.PriorProb = 1.0
		}
		if it.PosteriorProb <= 0 {
			it.PosteriorProb = it.PriorProb
		}
		if it.EvidenceRuns == nil {
			it.EvidenceRuns = []string{}
		}
		if it.LastUpdatedAt == "" {
			it.LastUpdatedAt = time.Now().UTC().Format(time.RFC3339)
		}
		deduped = append(deduped, it)
	}
	bs := &BeliefState{
		SessionID:  sessionID,
		Hypotheses: deduped,
		UpdatedAt:  time.Now().UTC().Format(time.RFC3339),
	}
	bs.Normalize()
	return bs
}

// Normalize enforces sum(PosteriorProb) == 1 and updates Shannon entropy (bits).
func (b *BeliefState) Normalize() {
	if b == nil || len(b.Hypotheses) == 0 {
		if b != nil {
			b.EntropyBits = 0
		}
		return
	}
	sum := 0.0
	for _, h := range b.Hypotheses {
		if h.PosteriorProb > 0 && !math.IsNaN(h.PosteriorProb) {
			sum += h.PosteriorProb
		}
	}
	if sum <= 0 {
		u := 1.0 / float64(len(b.Hypotheses))
		for i := range b.Hypotheses {
			b.Hypotheses[i].PosteriorProb = u
		}
		sum = 1.0
	} else {
		for i := range b.Hypotheses {
			b.Hypotheses[i].PosteriorProb /= sum
		}
	}
	ent := 0.0
	for i := range b.Hypotheses {
		p := b.Hypotheses[i].PosteriorProb
		if p > 1e-12 && p < 1-1e-12 {
			b.Hypotheses[i].LogOdds = math.Log(p / (1 - p))
		}
		if p > 1e-15 {
			ent -= p * math.Log2(p)
		}
	}
	b.EntropyBits = ent
}

// ApplyNonStationaryDecay blends old posteriors slightly back toward uniform
// prior when stale (arXiv:2606.29182 non-stationary scientific beliefs).
func (b *BeliefState) ApplyNonStationaryDecay(lambda float64) {
	if b == nil || len(b.Hypotheses) == 0 || lambda <= 0 || lambda >= 1 {
		return
	}
	u := 1.0 / float64(len(b.Hypotheses))
	for i := range b.Hypotheses {
		b.Hypotheses[i].PosteriorProb = (1-lambda)*b.Hypotheses[i].PosteriorProb + lambda*u
	}
	b.Normalize()
}

// UpdateFromEvidence applies a Bayes factor update strictly from server_measured
// evidence. Untrusted/external provenance is refused fail-closed.
func (b *BeliefState) UpdateFromEvidence(hypID, runID, provenanceTier string, logLikelihoodRatio float64) error {
	if b == nil {
		return errors.New("discovery: nil belief state")
	}
	if provenanceTier != "server_measured" {
		return errors.New("discovery: belief updates require provenance_tier=server_measured")
	}
	if math.IsNaN(logLikelihoodRatio) || math.IsInf(logLikelihoodRatio, 0) {
		return errors.New("discovery: non-finite log likelihood ratio")
	}
	found := false
	for i := range b.Hypotheses {
		if b.Hypotheses[i].HypothesisID == hypID {
			// Clamp extreme LLR to prevent numerical collapse to exact 0/1.
			llr := math.Max(-20, math.Min(20, logLikelihoodRatio))
			b.Hypotheses[i].PosteriorProb *= math.Exp(llr)
			if runID != "" {
				b.Hypotheses[i].EvidenceRuns = append(b.Hypotheses[i].EvidenceRuns, runID)
			}
			b.Hypotheses[i].LastUpdatedAt = time.Now().UTC().Format(time.RFC3339)
			found = true
			break
		}
	}
	if !found {
		return errors.New("discovery: unknown hypothesis_id")
	}
	b.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	b.Normalize()
	return nil
}

// TopRivals returns the two highest-posterior rival hypotheses currently competing.
func (b *BeliefState) TopRivals() (HypothesisBelief, HypothesisBelief, bool) {
	if b == nil || len(b.Hypotheses) < 2 {
		return HypothesisBelief{}, HypothesisBelief{}, false
	}
	cp := make([]HypothesisBelief, len(b.Hypotheses))
	copy(cp, b.Hypotheses)
	sort.Slice(cp, func(i, j int) bool {
		return cp[i].PosteriorProb > cp[j].PosteriorProb
	})
	return cp[0], cp[1], true
}
