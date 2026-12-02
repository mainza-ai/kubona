package api

import (
	"net/http"

	"github.com/mainza-ai/kubona/core/pkg/rates"
)

// handleCostSummary serves the read-only LLM spend summary (G10/Phase 3):
// global cap (0 = track-only), summed cloud estimates, remaining (null when
// track-only), blind-stream count, per-provider subtotals, and whether the
// active provider bypasses metering as local. Public read (aggregates only,
// heuristic-labeled); no spend mutation, no secrets.
func (s *Server) handleCostSummary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "method not allowed: refusing", nil)
		return
	}
	spent, byProvider, unmetered, err := s.llmSpendSummary()
	if err != nil {
		WriteAPIError(w, "cost_summary_unavailable", "cannot verify LLM spend: "+err.Error(), nil)
		return
	}
	cap := llmBudgetCapUSD()
	var remaining *float64
	if cap > 0 {
		v := cap - spent
		remaining = &v
	}
	snap := s.llmSettings.GetPublicSnapshot()
	localBypass := false
	if prov, ok := snap.Providers[snap.ActiveProvider]; ok && prov.IsLocal {
		localBypass = true
	}
	card := rates.CardSnapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"rate_source":     rates.Source(),
		"rate_version":    card.Version,
		"effective_date":  card.EffectiveDate,
		"rate_heuristic":  card.Heuristic,
		"cap_usd":         cap,
		"spent_usd":       spent,
		"remaining_usd":   remaining,
		"unmetered_count": unmetered,
		"by_provider":     byProvider,
		"active_provider": string(snap.ActiveProvider),
		"local_bypass":    localBypass,
		"heuristic":       true,
		"currency":        "USD",
		"track_only":      cap <= 0,
	})
}
