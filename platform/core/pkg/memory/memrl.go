package memory

import (
	"errors"
	"math"
	"sort"
	"strings"
	"time"
)

// DefaultMemRLQValue is the neutral initial Q-utility prior for episodic memories.
const DefaultMemRLQValue = 0.5

// UpdateQValue applies a bounded TD-style runtime utility update:
//
//	Q <- clamp(Q + alpha * (reward - Q), 0, 1)
//
// High-Q strategic failures (e.g. "ZNE non-monotonic axis failed on ibm_fez")
// are preserved when reward > 0.5 because warning an agent away from a known
// dead end delivers positive utility.
func (s *HindsightStore) UpdateQValue(id string, reward float64, alpha float64) (float64, error) {
	if s == nil {
		return 0, errors.New("memory store is nil")
	}
	if math.IsNaN(reward) || math.IsInf(reward, 0) {
		return 0, errors.New("reward must be finite")
	}
	if reward < 0 {
		reward = 0
	} else if reward > 1 {
		reward = 1
	}
	if alpha <= 0 || alpha > 1 || math.IsNaN(alpha) {
		alpha = 0.25
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[id]
	if !ok || item == nil || item.RetractedAt != nil {
		return 0, errors.New("memory item not found or retracted")
	}
	q := item.QValue
	if q == 0 && item.HelpfulCount == 0 && item.HarmfulCount == 0 {
		q = DefaultMemRLQValue
	}
	next := q + alpha*(reward-q)
	if next < 0 {
		next = 0
	} else if next > 1 {
		next = 1
	}
	item.QValue = next
	if reward >= 0.5 {
		item.HelpfulCount++
	} else {
		item.HarmfulCount++
	}
	item.LastAccessedAt = time.Now().UTC()
	return next, nil
}

// MarkStrategicFailure tags a memory item as a negative-result warning and
// boosts its initial Q-value so two-phase retrieval protects it from premature
// eviction while it continues preventing repeat errors.
func (s *HindsightStore) MarkStrategicFailure(id string, initialQ float64) error {
	if s == nil {
		return errors.New("memory store is nil")
	}
	if initialQ <= 0 || initialQ > 1 || math.IsNaN(initialQ) {
		initialQ = 0.85
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[id]
	if !ok || item == nil || item.RetractedAt != nil {
		return errors.New("memory item not found or retracted")
	}
	item.StrategicFailure = true
	if item.QValue < initialQ {
		item.QValue = initialQ
	}
	return nil
}

// RecallTwoPhase implements MemRL two-phase retrieval:
//  1. Phase 1 filters active, non-retracted items in the requested bank by
//     semantic/lexical similarity to the query.
//  2. Phase 2 ranks candidates by (1-lambda)*similarity + lambda*QValue
//     (default lambda=0.5), applying a small tie-break preference to high-Q
//     strategic failure warnings so agents avoid repeating disconfirmed paths.
func (s *HindsightStore) RecallTwoPhase(bank MemoryBank, query string, maxTokens int, lambda float64) []*MemoryItem {
	if s == nil || maxTokens <= 0 {
		return nil
	}
	if lambda < 0 || lambda > 1 || math.IsNaN(lambda) {
		lambda = 0.5
	}

	qVec, _ := s.embedFor(query)
	var qInt8 []int8
	if len(qVec) > 0 {
		qInt8, _ = QuantizeEmbedding(qVec)
	}
	qLower := strings.ToLower(strings.TrimSpace(query))
	qTerms := strings.Fields(qLower)

	type scored struct {
		item  *MemoryItem
		score float64
	}

	s.mu.RLock()
	candidates := make([]scored, 0, len(s.items))
	for id, item := range s.items {
		if item == nil || item.RetractedAt != nil || item.ValidTo != nil {
			continue
		}
		if bank != "" && item.Bank != bank {
			continue
		}
		sim := 0.0
		if len(qInt8) > 0 {
			if vec, ok := s.vectors[id]; ok && len(vec) == len(qInt8) {
				sim = CosineSimilarityInt8(qInt8, vec)
			}
		}
		if sim < 0 {
			sim = 0
		}
		// Lexical boost so short exact technical tokens (e.g. "ibm_fez", "ZNE")
		// survive Phase 1 filtering cleanly.
		if len(qTerms) > 0 {
			contentLower := strings.ToLower(item.Content)
			hits := 0
			for _, term := range qTerms {
				if len(term) >= 2 && strings.Contains(contentLower, term) {
					hits++
				}
			}
			lex := float64(hits) / float64(len(qTerms))
			if lex > sim {
				sim = lex
			}
		}
		// Phase 1 gate: require either relevance > 0.05 or high-Q strategic failure
		// matching at least one query token.
		q := item.QValue
		if q == 0 && item.HelpfulCount == 0 && item.HarmfulCount == 0 {
			q = DefaultMemRLQValue
		}
		if sim < 0.05 && !(item.StrategicFailure && q >= 0.75 && sim > 0) {
			continue
		}
		blended := (1.0-lambda)*sim + lambda*q
		if item.StrategicFailure && q >= 0.75 {
			blended += 0.05
		}
		candidates = append(candidates, scored{item: item, score: blended})
	}
	s.mu.RUnlock()

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		return candidates[i].item.ID < candidates[j].item.ID
	})

	out := make([]*MemoryItem, 0, len(candidates))
	usedTokens := 0
	for _, c := range candidates {
		toks := c.item.TokensEstimate
		if toks <= 0 {
			toks = len(c.item.Content)/4 + 1
		}
		if usedTokens+toks > maxTokens && len(out) > 0 {
			break
		}
		cp := *c.item
		cp.EffectiveScore = c.score
		out = append(out, &cp)
		usedTokens += toks
	}
	return out
}
