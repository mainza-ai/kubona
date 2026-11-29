package research

import "errors"

// DebateRound is one round of independent positions.
type DebateRound struct {
	Votes []string `json:"votes"`
}

// DebateResult reports the consensus and the honest stop reason.
type DebateResult struct {
	Rounds    int     `json:"rounds"`
	Winner    string  `json:"winner"`
	Share     float64 `json:"share"`
	Consensus bool    `json:"consensus"`
	Stopped   string  `json:"stopped"`
}

// RunDebate aggregates positions per round and stops at consensus, the round
// cap, or a non-improving round. It does not call a model; callers supply the
// votes, so the aggregation is testable and cannot invent agreement.
func RunDebate(rounds []DebateRound, threshold float64, maxRounds int) (DebateResult, error) {
	if len(rounds) == 0 || maxRounds <= 0 {
		return DebateResult{}, errors.New("debate: rounds and max_rounds are required")
	}
	if threshold <= 0 || threshold > 1 {
		return DebateResult{}, errors.New("debate: threshold must be in (0,1]")
	}
	if maxRounds > len(rounds) {
		maxRounds = len(rounds)
	}
	out := DebateResult{}
	lastShare := -1.0
	for i := 0; i < maxRounds; i++ {
		if len(rounds[i].Votes) == 0 {
			return DebateResult{}, errors.New("debate: every round needs at least one vote")
		}
		counts := map[string]int{}
		for _, v := range rounds[i].Votes {
			counts[v]++
		}
		winner := ""
		best := 0
		for v, n := range counts {
			if n > best || (n == best && v < winner) {
				winner, best = v, n
			}
		}
		share := float64(best) / float64(len(rounds[i].Votes))
		out.Rounds = i + 1
		out.Winner, out.Share = winner, share
		if share >= threshold {
			out.Consensus = true
			out.Stopped = "consensus reached"
			return out, nil
		}
		if share <= lastShare {
			out.Stopped = "consensus stopped improving"
			return out, nil
		}
		lastShare = share
	}
	out.Stopped = "round cap reached"
	return out, nil
}
