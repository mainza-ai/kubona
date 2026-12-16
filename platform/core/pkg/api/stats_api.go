package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/stats"
)

func statsSubpath(id string) (sessionID, rest string, ok bool) {
	if idx := strings.Index(id, "/preregistrations"); idx > 0 {
		return id[:idx], id[idx:], true
	}
	if idx := strings.Index(id, "/stats"); idx > 0 {
		return id[:idx], id[idx:], true
	}
	return "", "", false
}

// handleStatsRoute serves P2 statistical rigor endpoints under /api/sessions/{id}/:
//
//	GET/POST /preregistrations
//	GET/POST /stats/alpha-wealth
//	POST     /stats/protocol-diff
//	POST     /stats/confirmatory-check
//	POST     /stats/ebh
func (s *Server) handleStatsRoute(w http.ResponseWriter, r *http.Request, sessionID, rest string) {
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	switch rest {
	case "/preregistrations":
		switch r.Method {
		case http.MethodGet:
			list, err := s.ledger.ListPreregistrations(sessionID, 100)
			if err != nil {
				WriteAPIError(w, "internal", err.Error(), nil)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(list), "preregistrations": list})
		case http.MethodPost:
			var p stats.Preregistration
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&p); err != nil {
				WriteAPIError(w, "bad_request", "invalid preregistration JSON: "+err.Error(), nil)
				return
			}
			p.SessionID = sessionID
			if strings.TrimSpace(p.ID) == "" {
				p.ID = fmt.Sprintf("prereg_%d", time.Now().UTC().UnixNano())
			}
			if p.AlphaBudget == 0 {
				p.AlphaBudget = 0.05
			}
			preregKey := s.signingKeyOrNil()
			if len(preregKey) == 0 {
				WriteAPIError(w, "server_misconfigured", "reviewer signing key is required to seal preregistrations", nil)
				return
			}
			if err := stats.SignPreregistration(&p, preregKey); err != nil {
				WriteAPIError(w, "bad_request", err.Error(), nil)
				return
			}
			raw, _ := json.Marshal(p)
			if err := s.ledger.SavePreregistration(ledger.PreregRecord{
				ID: p.ID, SessionID: sessionID, PlanID: p.PlanID, HypothesisID: p.HypothesisID,
				SpecHash: p.SpecHash, PreregJSON: string(raw), CommittedAt: p.CommittedAt,
				SignerPubkeyHex: p.SignerPubkeyHex, SignatureHex: p.SignatureHex,
			}); err != nil {
				WriteAPIError(w, "bad_request", err.Error(), nil)
				return
			}
			_ = s.ledger.AppendEvent(sessionID, "annotation", map[string]any{
				"kind": "preregistration_committed", "preregistration_id": p.ID, "spec_hash": p.SpecHash, "alpha_budget": p.AlphaBudget,
			})
			writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "preregistration": p})
		default:
			WriteAPIError(w, "method_not_allowed", "GET or POST required", nil)
		}

	case "/stats/alpha-wealth":
		row, err := s.ledger.GetOrInitAlphaWealth(sessionID, 0.05)
		if err != nil {
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		var hist []stats.AlphaWealthStep
		_ = json.Unmarshal([]byte(row.HistoryJSON), &hist)
		aw := &stats.AlphaWealthLedger{
			SessionID:       row.SessionID,
			AlphaInitial:    row.AlphaInitial,
			WealthRemaining: row.WealthRemaining,
			RewardCap:       row.AlphaInitial,
			TestsCount:      row.TestsCount,
			RejectionsCount: row.RejectionsCount,
			History:         hist,
		}
		if r.Method == http.MethodGet {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "alpha_wealth": aw})
			return
		}
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "GET or POST required", nil)
			return
		}
		var req struct {
			TestID     string  `json:"test_id"`
			EValue     float64 `json:"e_value"`
			AlphaSpend float64 `json:"alpha_spend"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			WriteAPIError(w, "bad_request", "invalid alpha-wealth test JSON", nil)
			return
		}
		step, err := aw.TestEValue(req.TestID, req.EValue, req.AlphaSpend)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		histRaw, _ := json.Marshal(aw.History)
		if err := s.ledger.SaveAlphaWealth(ledger.AlphaWealthRow{
			SessionID: sessionID, AlphaInitial: aw.AlphaInitial, WealthRemaining: aw.WealthRemaining,
			TestsCount: aw.TestsCount, RejectionsCount: aw.RejectionsCount, HistoryJSON: string(histRaw),
		}); err != nil {
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "step": step, "alpha_wealth": aw})

	case "/stats/protocol-diff":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "POST required", nil)
			return
		}
		var req struct {
			PreregistrationID string         `json:"preregistration_id"`
			ExecutedSpec      map[string]any `json:"executed_spec"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(&req); err != nil {
			WriteAPIError(w, "bad_request", "invalid protocol-diff JSON", nil)
			return
		}
		rec, err := s.ledger.GetPreregistration(sessionID, req.PreregistrationID)
		if errors.Is(err, ledger.ErrPreregNotFound) {
			WriteAPIError(w, "not_found", "unknown preregistration", nil)
			return
		}
		if err != nil {
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		var p stats.Preregistration
		_ = json.Unmarshal([]byte(rec.PreregJSON), &p)
		diff := stats.DiffProtocol(p, req.ExecutedSpec)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "diff": diff})

	case "/stats/confirmatory-check":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "POST required", nil)
			return
		}
		var req struct {
			PreregistrationID    string                    `json:"preregistration_id"`
			ExecutedAt           string                    `json:"executed_at"`
			ExecutedSpec         map[string]any            `json:"executed_spec"`
			EValue               float64                   `json:"e_value"`
			AlphaSpend           float64                   `json:"alpha_spend"`
			CalibrationResiduals []float64                 `json:"calibration_residuals,omitempty"`
			BaselineRunID        string                    `json:"baseline_run_id"`
			Novelty              *stats.NoveltyCertificate `json:"novelty"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
			WriteAPIError(w, "bad_request", "invalid confirmatory-check JSON", nil)
			return
		}
		var pPtr *stats.Preregistration
		if strings.TrimSpace(req.PreregistrationID) != "" {
			if rec, err := s.ledger.GetPreregistration(sessionID, req.PreregistrationID); err == nil && rec != nil {
				var p stats.Preregistration
				if json.Unmarshal([]byte(rec.PreregJSON), &p) == nil {
					pPtr = &p
				}
			}
		}
		baseRepro := false
		baseTier := ""
		if strings.TrimSpace(req.BaselineRunID) != "" && s.ledger != nil {
			if bRun, bErr := s.ledger.GetQecRun(req.BaselineRunID); bErr == nil && bRun != nil &&
				bRun.SessionID == sessionID && bRun.ExecutionStatus == "completed" && bRun.MeasurementStatus == "valid" {
				baseRepro = true
				baseTier = bRun.ProvenanceTier
			}
		}
		verdict := stats.VerifyConfirmatoryClaim(stats.ConfirmatoryCheckInput{
			Preregistration:        pPtr,
			ExecutedAt:             req.ExecutedAt,
			ExecutedSpec:           req.ExecutedSpec,
			EValue:                 req.EValue,
			AlphaSpend:             req.AlphaSpend,
			CalibrationResiduals:   req.CalibrationResiduals,
			BaselineReproduced:     baseRepro,
			BaselineRunID:          req.BaselineRunID,
			BaselineProvenanceTier: baseTier,
			Novelty:                req.Novelty,
		})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "verdict": verdict})

	case "/stats/ebh":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "POST required", nil)
			return
		}
		var req struct {
			EValues []float64 `json:"e_values"`
			Alpha   float64   `json:"alpha"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(&req); err != nil {
			WriteAPIError(w, "bad_request", "invalid ebh JSON", nil)
			return
		}
		if req.Alpha == 0 {
			req.Alpha = 0.05
		}
		res, err := stats.StoppedClosedEBH(req.EValues, req.Alpha)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ebh": res})

	default:
		WriteAPIError(w, "not_found", "unknown stats subroute "+rest, nil)
	}
}
