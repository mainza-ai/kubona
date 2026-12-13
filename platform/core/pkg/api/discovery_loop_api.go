package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/discovery"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/research"
)

func discoveryLoopSubpath(id string) (sessionID, rest string, ok bool) {
	if idx := strings.Index(id, "/discovery-loop"); idx > 0 {
		return id[:idx], id[idx:], true
	}
	return "", "", false
}

// handleDiscoveryLoopRoute serves P3 closed-loop discovery endpoints under /api/sessions/{id}/discovery-loop:
//
//	POST /discovery-loop/eig           — rank candidate experiments by simulator-trust-adjusted EIG/USD
//	POST /discovery-loop/contradiction — synthesize discriminating experiment specs for open LabDisputes
//	POST /discovery-loop/review-tasks  — convert peer-review critiques via PremiseCheck into tasks/rebuttals
//	POST /discovery-loop/taste-audit   — calibrate automated hypothesis/manuscript judge bias
//	GET  /discovery-loop/frontier      — build strict server_measured QEC Pareto frontier map
func (s *Server) handleDiscoveryLoopRoute(w http.ResponseWriter, r *http.Request, sessionID, rest string) {
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	switch rest {
	case "/discovery-loop/eig":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "POST required", nil)
			return
		}
		var req struct {
			Hypotheses              []discovery.HypothesisBelief            `json:"hypotheses"`
			ProposerPools           map[string][]discovery.HypothesisBelief `json:"proposer_pools,omitempty"`
			NonStationaryDecay      float64                                 `json:"non_stationary_decay,omitempty"`
			Candidates              []discovery.CandidateExperiment         `json:"candidates"`
			SimCalibrationResidual  float64                                 `json:"sim_calibration_residual"`
			SimCalibrationTolerance float64                                 `json:"sim_calibration_tolerance"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10)).Decode(&req); err != nil {
			WriteAPIError(w, "bad_request", "invalid EIG request JSON: "+err.Error(), nil)
			return
		}
		hyps := req.Hypotheses
		if len(req.ProposerPools) > 0 {
			hyps = append(hyps, discovery.MergeUnionProposerPool(req.ProposerPools)...)
		}
		beliefs := discovery.NewBeliefState(sessionID, hyps)
		if req.NonStationaryDecay > 0 {
			beliefs.ApplyNonStationaryDecay(req.NonStationaryDecay)
		}
		ranked, err := discovery.SelectDiscriminatingExperiment(
			beliefs, req.Candidates, req.SimCalibrationResidual, req.SimCalibrationTolerance,
		)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		if err := s.ledger.SaveBeliefState(sessionID, beliefs); err != nil {
			WriteAPIError(w, "internal", "failed to persist belief state: "+err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"selected":     ranked[0],
			"ranked":       ranked,
			"belief_state": beliefs,
		})

	case "/discovery-loop/contradiction":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "POST required", nil)
			return
		}
		var req struct {
			DisputeID string `json:"dispute_id,omitempty"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req)
		var disputes []ledger.LabDispute
		if strings.TrimSpace(req.DisputeID) != "" {
			d, err := s.ledger.GetLabDispute(strings.TrimSpace(req.DisputeID))
			if err != nil || d == nil || d.SessionID != sessionID {
				WriteAPIError(w, "not_found", "unknown dispute for session", nil)
				return
			}
			disputes = []ledger.LabDispute{*d}
		} else {
			list, err := s.ledger.ListLabDisputes(ledger.LabDisputeFilter{
				SessionID: sessionID,
				Status:    "open",
				Limit:     25,
			})
			if err != nil {
				WriteAPIError(w, "internal", err.Error(), nil)
				return
			}
			disputes = list
		}
		specs := make([]discovery.ContradictionExperimentSpec, 0, len(disputes))
		for _, d := range disputes {
			var claimA, claimB *ledger.LabClaim
			if d.ClaimAID != "" {
				if c, err := s.ledger.GetLabClaim(d.ClaimAID); err == nil && c != nil && c.SessionID == sessionID {
					claimA = c
				}
			}
			if d.ClaimBID != "" {
				if c, err := s.ledger.GetLabClaim(d.ClaimBID); err == nil && c != nil && c.SessionID == sessionID {
					claimB = c
				}
			}
			specs = append(specs, discovery.SynthesizeContradictionExperiment(d, claimA, claimB))
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":    true,
			"count": len(specs),
			"specs": specs,
		})

	case "/discovery-loop/review-tasks":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "POST required", nil)
			return
		}
		var req struct {
			Critiques []discovery.ReviewCritique `json:"critiques"`
			Enqueue   bool                       `json:"enqueue"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10)).Decode(&req); err != nil {
			WriteAPIError(w, "bad_request", "invalid review-tasks JSON: "+err.Error(), nil)
			return
		}
		tasks := discovery.ReviewToTasks(req.Critiques)
		enqueued := 0
		if req.Enqueue {
			for _, t := range tasks {
				payload := map[string]any{"critique": t}
				if _, err := s.ledger.EnqueueLabTask(ledger.LabTask{
					SessionID: sessionID, CampaignID: sessionID,
					TaskType: "review_followup", Priority: 5, Payload: payload,
				}); err == nil {
					enqueued++
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "count": len(tasks), "tasks": tasks, "enqueued": enqueued,
		})

	case "/discovery-loop/taste-audit":
		if r.Method != http.MethodPost {
			WriteAPIError(w, "method_not_allowed", "POST required", nil)
			return
		}
		var req struct {
			Cases []research.JudgeCase `json:"cases"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10)).Decode(&req); err != nil {
			WriteAPIError(w, "bad_request", "invalid taste-audit JSON: "+err.Error(), nil)
			return
		}
		rep, err := discovery.RunTasteAudit(req.Cases)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		auditID, err := s.ledger.SaveTasteAudit(sessionID, rep)
		if err != nil {
			WriteAPIError(w, "internal", "failed to persist taste audit: "+err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "report": rep, "audit_id": auditID,
		})

	case "/discovery-loop/beliefs":
		if r.Method != http.MethodGet {
			WriteAPIError(w, "method_not_allowed", "GET required", nil)
			return
		}
		raw, err := s.ledger.LoadBeliefState(sessionID)
		if err != nil {
			WriteAPIError(w, "internal", "failed to read belief state: "+err.Error(), nil)
			return
		}
		if raw == nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "belief_state": nil})
			return
		}
		// C-12: fold any newly settled server_measured run into the posterior
		// exactly once (run ids are recorded in EvidenceRuns).
		var state discovery.BeliefState
		if err := json.Unmarshal(raw, &state); err != nil {
			WriteAPIError(w, "internal", "stored belief state is unreadable: "+err.Error(), nil)
			return
		}
		runs, _ := s.ledger.QueryQecRuns(ledger.QecRunFilter{SessionID: sessionID, Limit: 500})
		applied := map[string]bool{}
		for _, h := range state.Hypotheses {
			for _, rid := range h.EvidenceRuns {
				applied[rid] = true
			}
		}
		changed := false
		for _, run := range runs {
			if run.ProvenanceTier != "server_measured" || run.HypothesisID == "" || applied[run.RunID] {
				continue
			}
			llr := 0.5
			switch run.ScientificOutcome {
			case "supports":
				llr = 2.0
			case "refutes":
				llr = -2.0
			}
			if err := state.UpdateFromEvidence(run.HypothesisID, run.RunID, "server_measured", llr); err == nil {
				applied[run.RunID] = true
				changed = true
			}
		}
		if changed {
			if err := s.ledger.SaveBeliefState(sessionID, &state); err == nil {
				raw, _ = json.Marshal(&state)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "belief_state": json.RawMessage(raw)})

	case "/discovery-loop/frontier":
		if r.Method != http.MethodGet {
			WriteAPIError(w, "method_not_allowed", "GET required", nil)
			return
		}
		runs, err := s.ledger.QueryQecRuns(ledger.QecRunFilter{
			SessionID: sessionID,
			Limit:     500,
		})
		if err != nil {
			WriteAPIError(w, "internal", err.Error(), nil)
			return
		}
		fm := discovery.BuildFrontierMap(runs)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"frontier": fm,
		})

	default:
		WriteAPIError(w, "not_found", "unknown discovery-loop subroute "+rest, nil)
	}
}
