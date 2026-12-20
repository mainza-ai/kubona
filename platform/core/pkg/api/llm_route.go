package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/research"
)

// handleLLMRoute selects a role model from persisted eval cards. It never
// calls a model; a role with no evaluated candidate refuses.
func (s *Server) handleLLMRoute(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		WriteAPIError(w, "method_not_allowed", "POST required", nil)
		return
	}
	if s.llmSettings == nil {
		WriteAPIError(w, "server_misconfigured", "LLM routing settings unavailable", nil)
		return
	}
	var req struct {
		Role         string  `json:"role"`
		MinScore     float64 `json:"min_score"`
		RequireLocal bool    `json:"require_local"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 64*1024))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || strings.TrimSpace(req.Role) == "" {
		WriteAPIError(w, "bad_request", "role is required", nil)
		return
	}
	if req.MinScore <= 0 {
		req.MinScore = 0.6
	}
	snap := s.llmSettings.GetPublicSnapshot()
	var cards []research.ModelCard
	seen := map[string]bool{}
	for provider, pc := range snap.Providers {
		if !pc.Enabled {
			continue
		}
		model := pc.DefaultModel
		if a, ok := snap.RoleAssignments[req.Role]; ok && a.Provider == provider && a.Model != "" {
			model = a.Model
		}
		if strings.TrimSpace(model) == "" {
			continue
		}
		key := string(provider) + "\x00" + model
		if seen[key] {
			continue
		}
		seen[key] = true
		report, err := s.evalStore.Read(req.Role, string(provider), model)
		if err != nil || report == nil || report.Total == 0 {
			continue
		}
		// Brier is a proper score in [0,2]; map it to [0,1] capability.
		score := 1 - report.Brier
		if score < 0 {
			score = 0
		}
		costPerMTok := 0.0
		if !pc.IsLocal {
			// Conservative non-zero cost tie-breaker for cloud providers when
			// comparing equal-scoring evaluated models (local stays 0.0).
			costPerMTok = 3.0
		}
		cards = append(cards, research.ModelCard{
			Model: model, Provider: string(provider), Scores: map[string]float64{req.Role: score},
			CostPerMTok: costPerMTok, Local: pc.IsLocal, EvalRevision: report.FixturesSHA256,
		})
	}
	if len(cards) == 0 {
		WriteAPIError(w, "needs_evaluation",
			fmt.Sprintf("no evaluated model cards exist for role %q; run a bounded decision eval first", req.Role),
			map[string]any{
				"readiness": "needs_evaluation",
				"role":      req.Role,
				"required":  []string{"role", "provider", "model"},
				"command":   "kubonad eval-llm --role " + req.Role + " --live --provider <provider> --model <model> --db <kubona.db>",
				"docs":      "platform/console/README.md",
			})
		return
	}
	decision, err := research.RouteRole(research.RouteRequest{
		Role: req.Role, Models: cards, MinScore: req.MinScore, RequireLocal: req.RequireLocal,
	})
	if err != nil {
		WriteAPIError(w, "not_found", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, decision)
}
