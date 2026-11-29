package research

import (
	"errors"
	"sort"
)

// ModelCard is a measured capability card, not a vendor claim.
type ModelCard struct {
	Model        string             `json:"model"`
	Provider     string             `json:"provider"`
	Scores       map[string]float64 `json:"scores"`
	CostPerMTok  float64            `json:"cost_per_mtok"`
	Local        bool               `json:"local"`
	EvalRevision string             `json:"eval_revision,omitempty"`
}

// RouteRequest asks for the best evaluated model for one role.
type RouteRequest struct {
	Role         string      `json:"role"`
	Models       []ModelCard `json:"models"`
	MinScore     float64     `json:"min_score"`
	RequireLocal bool        `json:"require_local"`
}

// RouteDecision names the selected model and the measured reason.
type RouteDecision struct {
	Model     string   `json:"model"`
	Provider  string   `json:"provider"`
	Score     float64  `json:"score"`
	Reason    string   `json:"reason"`
	Fallbacks []string `json:"fallbacks,omitempty"`
}

// RouteRole selects the highest-scoring evaluated model that clears MinScore,
// preferring local models on ties and lower cost as the secondary key. A role
// with no card or no threshold-clearing model refuses instead of silently
// falling back to an unevaluated default.
func RouteRole(req RouteRequest) (RouteDecision, error) {
	if req.Role == "" {
		return RouteDecision{}, errors.New("routing: role is required")
	}
	if len(req.Models) == 0 {
		return RouteDecision{}, errors.New("routing: at least one model card is required")
	}
	type scored struct {
		card  ModelCard
		score float64
	}
	var eligible []scored
	for _, m := range req.Models {
		if req.RequireLocal && !m.Local {
			continue
		}
		s, ok := m.Scores[req.Role]
		if !ok || s < req.MinScore {
			continue
		}
		eligible = append(eligible, scored{m, s})
	}
	if len(eligible) == 0 {
		return RouteDecision{}, errors.New("routing: no model clears the role threshold")
	}
	sort.SliceStable(eligible, func(i, j int) bool {
		if eligible[i].score != eligible[j].score {
			return eligible[i].score > eligible[j].score
		}
		if eligible[i].card.Local != eligible[j].card.Local {
			return eligible[i].card.Local
		}
		return eligible[i].card.CostPerMTok < eligible[j].card.CostPerMTok
	})
	best := eligible[0]
	out := RouteDecision{Model: best.card.Model, Provider: best.card.Provider,
		Score: best.score, Reason: "highest measured role score above threshold"}
	for _, e := range eligible[1:] {
		out.Fallbacks = append(out.Fallbacks, e.card.Model)
	}
	return out, nil
}
