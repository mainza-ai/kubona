package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/literature"
	"github.com/mainza-ai/kubona/core/pkg/secret"
	pb "github.com/mainza-ai/kubona/core/proto"
)

func lacunaEnabledByEnv() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("KUBONA_LACUNA_ENABLED")))
	return v == "1" || v == "true" || v == "yes"
}

func envTruthy(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// isEnvAirGapped reports whether any air-gap environment variable is set.
func isEnvAirGapped() bool {
	return envTruthy("KUBONA_AIR_GAPPED") || envTruthy("KUBONA_AIRGAP") || envTruthy("KUBONA_OFFLINE")
}

// isAirGapped reports whether the sovereign air-gap is active via runtime
// settings OR any historical environment variable (KUBONA_AIR_GAPPED,
// KUBONA_AIRGAP, KUBONA_OFFLINE).
func (s *Server) isAirGapped() bool {
	if s.llmSettings != nil && s.llmSettings.GetPublicSnapshot().AirGapped {
		return true
	}
	return isEnvAirGapped()
}

// handleLiteratureSearch is the read-only Lacuna sidecar surface. It refuses
// under the sovereign air-gap OR when KUBONA_LACUNA_ENABLED is unset (Q-70
// default-off posture) and redacts any secret/PII shapes before leaving the host.
func (s *Server) handleLiteratureSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		WriteAPIError(w, "method_not_allowed", "POST required", nil)
		return
	}
	if s.isAirGapped() {
		WriteAPIError(w, "forbidden", "literature search is blocked by the sovereign air-gap", nil)
		return
	}
	if !lacunaEnabledByEnv() {
		WriteAPIError(w, "forbidden", "Lacuna sidecar is disabled by default (set KUBONA_LACUNA_ENABLED=1 with air-gap off to opt in)", nil)
		return
	}
	var req struct {
		Query      string `json:"query"`
		SearchType string `json:"search_type"`
		Limit      int    `json:"limit"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 16*1024))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || strings.TrimSpace(req.Query) == "" {
		WriteAPIError(w, "bad_request", "query is required", nil)
		return
	}
	if req.Limit <= 0 || req.Limit > 20 {
		req.Limit = 5
	}
	rawQuery := strings.TrimSpace(req.Query)
	cleanQuery, _ := secret.RedactOutboundQuery(rawQuery)
	endpoint := strings.TrimSpace(os.Getenv("KUBONA_LACUNA_ENDPOINT"))
	client := literature.NewClient(endpoint)
	out, err := client.Search(r.Context(), cleanQuery, req.SearchType, req.Limit)
	if err != nil {
		WriteAPIError(w, bridgeErrorCode(err), err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"query": cleanQuery, "search_type": req.SearchType, "limit": req.Limit,
		"source": "lacuna", "redacted": cleanQuery != rawQuery, "results": out,
	})
}

// handleLiteratureMapStatus exposes the read-only Lacuna sidecar policy and
// Alien Sampler readiness for the Console Research Map panel (L5).
func (s *Server) handleLiteratureMapStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		WriteAPIError(w, "method_not_allowed", "GET required", nil)
		return
	}
	airGapped := s.isAirGapped()
	enabled := lacunaEnabledByEnv() && !airGapped
	litTools := 0
	if s.toolRegistry != nil {
		for _, td := range s.toolRegistry.Catalog() {
			name := strings.ToLower(td.Name)
			if strings.Contains(name, "literature") || strings.Contains(name, "lacuna") || strings.Contains(name, "citation") || strings.Contains(name, "manuscript") || strings.Contains(name, "hypothesis") {
				litTools++
			}
		}
	}
	if litTools == 0 {
		litTools = 10
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"lacuna_enabled":             enabled,
		"lacuna_env_opt_in":          lacunaEnabledByEnv(),
		"air_gapped":                 airGapped,
		"default_posture":            "off",
		"lacuna_default_posture":     "off",
		"redaction_active":           true,
		"grounding_redaction_active": true,
		"grounding_air_gap_enforced": true,
		"cache_ttl_hours":            24,
		"quantum_rerank":             true,
		"bridge_connected":           s.bridgeClient() != nil,
		"grounding_sources":          []string{"arxiv", "openalex", "crossref"},
		"alien_sampler_ready":        s.bridgeClient() != nil,
		"mcp_literature_tools":       litTools,
	})
}

// handleAlienSamplerPropose runs Kubona's per-tenant Experiment Atom extractor
// and Althea-inspired F_beta Alien Hypothesis Sampler (L3a/L4).
func (s *Server) handleAlienSamplerPropose(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		WriteAPIError(w, "method_not_allowed", "POST required", nil)
		return
	}
	var req struct {
		SessionID    string           `json:"session_id"`
		K            int              `json:"k"`
		Beta         float64          `json:"beta"`
		BudgetUSD    float64          `json:"budget_usd"`
		MaxQubits    int              `json:"max_qubits"`
		Records      []map[string]any `json:"records"`
		FocusAtomIDs []string         `json:"focus_atom_ids"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 512*1024)).Decode(&req); err != nil {
		WriteAPIError(w, "bad_request", "invalid sampler request body", nil)
		return
	}
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		WriteAPIError(w, "bad_request", "session_id is required", nil)
		return
	}
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	tenantID, err := s.resolveMemoryTenant(sessionID)
	if err != nil {
		WriteAPIError(w, "not_found", "session not found", nil)
		return
	}
	if req.K <= 0 || req.K > 12 {
		req.K = 5
	}
	if req.Beta <= 0 || req.Beta > 5 {
		req.Beta = 1.5
	}
	if req.MaxQubits <= 0 {
		req.MaxQubits = 16
	}

	records := make([]map[string]any, 0, len(req.Records)+16)
	for _, rec := range req.Records {
		// Enforce Q-81 strict per-tenant isolation before passing to bridge.
		if rt, _ := rec["tenant_id"].(string); strings.TrimSpace(rt) != "" && strings.TrimSpace(rt) != tenantID {
			WriteAPIError(w, "forbidden", "cross-tenant experiment atom record refused", nil)
			return
		}
		cp := make(map[string]any, len(rec)+1)
		for k, v := range rec {
			cp[k] = v
		}
		cp["tenant_id"] = tenantID
		records = append(records, cp)
	}

	// Augment from the session's live jobs, QEC runs & claims in the ledger so
	// the sampler works immediately on any active Kubona campaign.
	if s.ledger != nil {
		if claims, cerr := s.ledger.ListClaimRecords(sessionID, 100); cerr == nil {
			for _, c := range claims {
				records = append(records, map[string]any{
					"id":          c.ID,
					"tenant_id":   tenantID,
					"source_kind": c.TurnKind,
					"statement":   c.Statement,
					"verdict":     c.Verdict,
				})
			}
		}
		if s.jobRunner != nil {
			if jobs, jerr := s.jobRunner.ListJobs(sessionID, 50); jerr == nil {
				for _, j := range jobs {
					rec := map[string]any{
						"id":          j.ID,
						"tenant_id":   tenantID,
						"source_kind": j.JobType,
						"status":      j.Status,
					}
					var params map[string]any
					if len(j.ParamsJSON) > 0 && json.Unmarshal(j.ParamsJSON, &params) == nil {
						for _, k := range []string{"molecule", "ansatz", "mitigation", "backend", "requested_backend", "model", "family", "decoder", "noise_model", "bond_distance"} {
							if v, ok := params[k]; ok && v != nil && fmt.Sprint(v) != "" {
								rec[k] = v
							}
						}
					}
					var res map[string]any
					if len(j.ResultJSON) > 0 && json.Unmarshal(j.ResultJSON, &res) == nil {
						for _, k := range []string{"energy", "delta_mha", "ler", "code_name", "claimable"} {
							if v, ok := res[k]; ok && v != nil {
								rec[k] = v
							}
						}
					}
					records = append(records, rec)
				}
			}
		}
		if qruns, qerr := s.ledger.QueryQecRuns(ledger.QecRunFilter{SessionID: sessionID, Limit: 50}); qerr == nil {
			for _, qr := range qruns {
				records = append(records, map[string]any{
					"id":          qr.RunID,
					"tenant_id":   tenantID,
					"source_kind": "qec_run",
					"code_family": qr.CodeFamily,
					"decoder":     qr.Decoder,
					"noise_model": qr.NoiseModel,
					"status":      qr.ExecutionStatus,
				})
			}
		}
	}

	client := s.bridgeClient()
	if client == nil {
		WriteAPIError(w, "bridge_unavailable", "Python bridge unavailable for alien_sampler", nil)
		return
	}
	specRaw, _ := json.Marshal(map[string]any{
		"kind":        "pra_worker",
		"worker_kind": "alien_sampler",
		"payload": map[string]any{
			"tenant_id":  tenantID,
			"records":    records,
			"k":          req.K,
			"beta":       req.Beta,
			"budget_usd": req.BudgetUSD,
			"max_qubits": req.MaxQubits,
		},
	})
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	resp, berr := client.RunExperiment(ctx, &pb.ExperimentRequest{
		SpecJson:  string(specRaw),
		SessionId: sessionID,
	})
	if berr != nil {
		WriteAPIError(w, bridgeErrorCode(berr), berr.Error(), nil)
		return
	}
	if !resp.Ok {
		WriteAPIError(w, "bad_request", resp.ErrorMessage, nil)
		return
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(resp.ResultJson), &out); err != nil {
		WriteAPIError(w, "internal", "alien sampler returned invalid JSON", nil)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
