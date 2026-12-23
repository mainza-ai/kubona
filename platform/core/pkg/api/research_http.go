package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/research"
	"github.com/mainza-ai/kubona/core/pkg/tenants"
	pb "github.com/mainza-ai/kubona/core/proto"
)

var safeTenantDirRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// handleResearchCapabilities lists the Go evidence kernel operations and the
// Python-worker operations. It is a read-only catalogue.
func (s *Server) handleResearchCapabilities(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		WriteAPIError(w, "method_not_allowed", "GET required", nil)
		return
	}
	pythonIDs := []string{"PRA-10", "PRA-16", "PRA-19", "PRA-21", "PRA-23", "F-03", "F-06", "F-07a", "F-07b", "QEM-RDM"}
	payload := map[string]any{
		"go":                    research.Capabilities(),
		"python":                pythonIDs,
		"frontier_capabilities": research.FrontierCapabilities(),
	}
	detailParam := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("detail")))
	if detailParam == "1" || detailParam == "true" || detailParam == "full" {
		details := research.DetailedCapabilities()
		byKind := map[string][]research.CapabilityDetail{"go": {}, "frontier": {}, "python": {}}
		pythonSet := map[string]bool{}
		for _, id := range pythonIDs {
			pythonSet[id] = true
		}
		frontierSet := map[string]bool{}
		for _, c := range research.FrontierCapabilities() {
			frontierSet[c.ID] = true
		}
		for _, d := range details {
			if pythonSet[d.ID] {
				byKind["python"] = append(byKind["python"], d)
			} else if frontierSet[d.ID] {
				byKind["frontier"] = append(byKind["frontier"], d)
			} else {
				byKind["go"] = append(byKind["go"], d)
			}
		}
		artifactRoot := strings.TrimSpace(os.Getenv("KUBONA_ARTIFACTS_DIR"))
		if artifactRoot == "" {
			artifactRoot = filepath.Join(kubonaStateDir(), "artifacts")
		}
		payload["detail"] = true
		payload["capabilities"] = details
		payload["go_detail"] = byKind["go"]
		payload["python_detail"] = byKind["python"]
		payload["frontier_detail"] = byKind["frontier"]
		payload["artifact_root"] = map[string]any{
			"env":         "KUBONA_ARTIFACTS_DIR",
			"resolved":    artifactRoot,
			"default":     filepath.Join(kubonaStateDir(), "artifacts"),
			"confinement": "reproduce/reproduce_run roots must resolve strictly inside the artifact root (no traversal/symlink escape); relative roots resolve under it and outside roots refuse before execution",
		}
		payload["docs"] = []string{"docs/local-deployment.md", "docs/security-review.md", "platform/contracts/server-openapi-operations-v1.json"}
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) researchCallerTenant(r *http.Request) (tenant string, isOperator bool) {
	if s == nil {
		return "", true
	}
	// When called directly in dependency-free unit tests without auth stores or
	// credentials, treat as default operator scope.
	if s.sessionMgr == nil && s.ledger == nil && hasNoCredentials(r) {
		return "", true
	}
	t, _, code := s.checkAuth(r)
	if code != http.StatusOK {
		return "", false
	}
	if t == "" || (t == tenants.DefaultTenantID && s.singleTenantStore()) {
		return t, true
	}
	return t, false
}

// handleResearchRun dispatches one evidence-kernel operation. Storage-backed
// operations are strictly server-owned and partitioned by caller tenant;
// container reproduction and federated grants require operator authority.
func (s *Server) handleResearchRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		WriteAPIError(w, "method_not_allowed", "POST required", nil)
		return
	}
	var req struct {
		Kind        string          `json:"kind"`
		Payload     json.RawMessage `json:"payload"`
		SessionID   string          `json:"session_id"`
		RequestID   string          `json:"request_id"`
		SealReceipt bool            `json:"seal_receipt"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		WriteAPIError(w, "bad_request", "invalid research request", nil)
		return
	}
	if strings.TrimSpace(req.Kind) == "" {
		WriteAPIError(w, "bad_request", "kind is required", nil)
		return
	}
	if req.SealReceipt {
		s.handleResearchRunReceipt(w, r, req.Kind, req.Payload, req.SessionID, req.RequestID)
		return
	}
	callerTenant, isOperator := s.researchCallerTenant(r)

	// Operator-only operations: container execution and cross-tenant federated grants.
	if req.Kind == "reproduce_run" || req.Kind == "federated_grant" {
		if !isOperator {
			WriteAPIError(w, "forbidden", "operator authority required for "+req.Kind, nil)
			return
		}
	}

	// Confine reproduce/reproduce_run root strictly inside $KUBONA_STATE_DIR/artifacts.
	if req.Kind == "reproduce" || req.Kind == "reproduce_run" {
		var fields map[string]any
		if err := json.Unmarshal(req.Payload, &fields); err != nil {
			WriteAPIError(w, "bad_request", req.Kind+" payload must be an object", nil)
			return
		}
		rawRoot, _ := fields["root"].(string)
		safeRoot, err := research.ConfineRootUnder(filepath.Join(kubonaStateDir(), "artifacts"), rawRoot)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		fields["root"] = safeRoot
		raw, err := json.Marshal(fields)
		if err != nil {
			WriteAPIError(w, "internal", "could not encode research payload", nil)
			return
		}
		req.Payload = raw
	}

	// Storage-backed operations must never accept a caller-controlled path and
	// are partitioned per authenticated lab tenant in multi-lab mode.
	switch req.Kind {
	case "negatives_add", "negatives_list",
		"causal_save", "causal_get", "causal_list",
		"twin", "twin_get",
		"federated_add_claim", "federated_grant", "federated_check":
		fields := map[string]any{}
		if len(strings.TrimSpace(string(req.Payload))) > 0 {
			if err := json.Unmarshal(req.Payload, &fields); err != nil {
				WriteAPIError(w, "bad_request", req.Kind+" payload must be an object", nil)
				return
			}
		}
		switch req.Kind {
		case "negatives_add", "negatives_list":
			fields["path"] = researchTenantStorePath(callerTenant, "negative-results.jsonl")
		case "causal_save", "causal_get", "causal_list":
			fields["path"] = researchTenantStorePath(callerTenant, "causal-graphs.json")
		case "twin", "twin_get":
			fields["path"] = researchTenantStorePath(callerTenant, "twins.json")
		case "federated_add_claim":
			fields["path"] = researchTenantStorePath("", "federated.json")
			if callerTenant != "" && !isOperator {
				fields["tenant"] = callerTenant
			}
		case "federated_grant":
			fields["path"] = researchTenantStorePath("", "federated.json")
		case "federated_check":
			fields["path"] = researchTenantStorePath("", "federated.json")
			if callerTenant != "" && !isOperator {
				fields["requester"] = callerTenant
			}
		}
		raw, err := json.Marshal(fields)
		if err != nil {
			WriteAPIError(w, "internal", "could not encode research payload", nil)
			return
		}
		req.Payload = raw
	}

	out, err := research.Run(req.Kind, req.Payload)
	if err != nil {
		var ext *research.ExternalWorkerError
		if errors.As(err, &ext) {
			// Dispatch Python PRA workers through the live gRPC bridge when
			// connected; fail closed with 501 external_worker if bridge is offline.
			if req.Kind == "lacuna" && s.llmSettings != nil && s.llmSettings.GetPublicSnapshot().AirGapped {
				WriteAPIError(w, "forbidden", "lacuna search is blocked by the sovereign air-gap", nil)
				return
			}
			if bc := s.bridgeClient(); bc != nil {
				payloadObj := map[string]any{}
				if len(strings.TrimSpace(string(req.Payload))) > 0 {
					_ = json.Unmarshal(req.Payload, &payloadObj)
				}
				specBytes, _ := json.Marshal(map[string]any{
					"kind":        "pra_worker",
					"worker_kind": req.Kind,
					"payload":     payloadObj,
				})
				cctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
				resp, berr := bc.RunExperiment(cctx, &pb.ExperimentRequest{SpecJson: string(specBytes)})
				cancel()
				if berr != nil {
					WriteAPIError(w, "bridge_unavailable", "python research worker RPC failed: "+berr.Error(), map[string]any{"kind": ext.Kind})
					return
				}
				if resp == nil || !resp.Ok {
					msg := "python research worker failed"
					if resp != nil && resp.ErrorMessage != "" {
						msg = resp.ErrorMessage
					}
					WriteAPIError(w, "bad_request", msg, map[string]any{"kind": ext.Kind})
					return
				}
				var parsed any
				if uerr := json.Unmarshal([]byte(resp.ResultJson), &parsed); uerr != nil {
					WriteAPIError(w, "internal", "python research worker returned invalid JSON", map[string]any{"kind": ext.Kind})
					return
				}
				writeJSON(w, http.StatusOK, parsed)
				return
			}
			WriteAPIError(w, "external_worker", ext.Error(), map[string]any{"kind": ext.Kind})
			return
		}
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// researchNegativesPath returns the default-tenant negative-results path.
func researchNegativesPath() string {
	return researchTenantStorePath("", "negative-results.jsonl")
}

// researchTenantStorePath is server-owned and partitioned by tenant ID for
// non-default labs so multi-lab deployments cannot cross-contaminate stores.
func researchTenantStorePath(tenant, filename string) string {
	base := filepath.Join(kubonaStateDir(), "research")
	t := strings.TrimSpace(tenant)
	if t != "" && t != tenants.DefaultTenantID && safeTenantDirRe.MatchString(t) {
		return filepath.Join(base, "tenants", t, filename)
	}
	return filepath.Join(base, filename)
}

const researchReceiptSchema = "kubona.pra.receipt/v1"

// researchReceiptKindSupported bounds sealed receipts to deterministic,
// pure-computation PRA operations. Storage-backed, network/literature,
// sandboxed-reproduction, operator-only, and wall-clock-dependent workers
// (benchmark timestamps; qec_lab/coset_ensemble latency telemetry) are refused
// before any request-id claim or computation.
func researchReceiptKindSupported(kind string) bool {
	switch kind {
	case "conformal", "selector", "selector_backtest", "precision",
		"judge", "judge_transitivity", "judge_rubric", "select_decision_aware",
		"compile_trace_skill", "probe_harness_edit", "routing", "process",
		"best_of_n", "context", "recall", "hypothesis", "debate",
		"resources", "routing_cost", "mitigation", "barren_plateau",
		"symbolic_regression", "mlip", "mission_blame",
		"mcweeny_purify", "cut_gnn_qem", "circuit_prover":
		return true
	default:
		return false
	}
}

// runResearchReceiptOperation evaluates one pure PRA operation using the same
// Go kernel / Python bridge dispatch as /api/research/run. It returns a typed
// catalog code on failure so the caller can fail closed without sealing.
func (s *Server) runResearchReceiptOperation(r *http.Request, kind string, payload json.RawMessage) (any, string, string) {
	out, err := research.Run(kind, payload)
	if err == nil {
		return out, "", ""
	}
	var ext *research.ExternalWorkerError
	if !errors.As(err, &ext) {
		return nil, "bad_request", err.Error()
	}
	bc := s.bridgeClient()
	if bc == nil {
		return nil, "external_worker", ext.Error()
	}
	payloadObj := map[string]any{}
	if len(strings.TrimSpace(string(payload))) > 0 {
		_ = json.Unmarshal(payload, &payloadObj)
	}
	specBytes, _ := json.Marshal(map[string]any{
		"kind": "pra_worker", "worker_kind": kind, "payload": payloadObj,
	})
	cctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	resp, berr := bc.RunExperiment(cctx, &pb.ExperimentRequest{SpecJson: string(specBytes)})
	if berr != nil {
		return nil, "bridge_unavailable", "python research worker RPC failed: " + berr.Error()
	}
	if resp == nil || !resp.Ok {
		msg := "python research worker failed"
		if resp != nil && resp.ErrorMessage != "" {
			msg = resp.ErrorMessage
		}
		return nil, "bad_request", msg
	}
	var parsed any
	if uerr := json.Unmarshal([]byte(resp.ResultJson), &parsed); uerr != nil {
		return nil, "internal", "python research worker returned invalid JSON"
	}
	return parsed, "", ""
}

func (s *Server) writeResearchReceiptFailure(w http.ResponseWriter, idem *idemTicket, code, message string) {
	if idem != nil && idem.active && s.ledger != nil {
		_ = s.ledger.IdemDelete(idem.sessionID, idem.requestID)
	}
	WriteAPIError(w, code, message, nil)
}

// handleResearchRunReceipt seals a deterministic PRA computation into a
// hash-chained ledger event and idempotency receipt after replay verification.
func (s *Server) handleResearchRunReceipt(w http.ResponseWriter, r *http.Request, kind string, payload json.RawMessage, sessionID, requestID string) {
	kind = strings.TrimSpace(kind)
	if !researchReceiptKindSupported(kind) {
		WriteAPIError(w, "bad_request", "receipt_unsupported_kind: sealed PRA receipts support deterministic pure-computation operations only", map[string]any{"kind": kind})
		return
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		WriteAPIError(w, "bad_request", "session_id is required to seal a PRA receipt", nil)
		return
	}
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		WriteAPIError(w, "bad_request", "request_id is required to seal an idempotent PRA receipt", nil)
		return
	}
	if err := ValidateRequestID(requestID); err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	if s.ledger == nil || s.sessionMgr == nil {
		WriteAPIError(w, "internal", "ledger/session store unavailable for sealed receipts", nil)
		return
	}
	if _, ok := s.authorizeKnownSession(w, r, sessionID); !ok {
		return
	}
	var payloadAny any
	if err := json.Unmarshal(payload, &payloadAny); err != nil {
		WriteAPIError(w, "bad_request", "payload must be valid JSON", nil)
		return
	}
	content := map[string]any{
		"session_id": sessionID, "kind": kind, "payload": payloadAny, "seal_receipt": true,
	}
	idem, iref := s.idemBegin(sessionID, requestID, content, idemRailSlow)
	if iref != nil {
		iref.write(w)
		return
	}
	if idem.replay {
		s.idemReplay(w, idem)
		return
	}
	first, code, msg := s.runResearchReceiptOperation(r, kind, payload)
	if code != "" {
		s.writeResearchReceiptFailure(w, idem, code, msg)
		return
	}
	second, code, msg := s.runResearchReceiptOperation(r, kind, payload)
	if code != "" {
		s.writeResearchReceiptFailure(w, idem, code, msg)
		return
	}
	inputHash, err := ledger.CanonicalHash(payloadAny)
	if err != nil {
		s.writeResearchReceiptFailure(w, idem, "bad_request", "input payload not hashable: "+err.Error())
		return
	}
	resultHash, err := ledger.CanonicalHash(first)
	if err != nil {
		s.writeResearchReceiptFailure(w, idem, "internal", "PRA result not hashable: "+err.Error())
		return
	}
	replayHash, err := ledger.CanonicalHash(second)
	if err != nil {
		s.writeResearchReceiptFailure(w, idem, "internal", "PRA replay not hashable: "+err.Error())
		return
	}
	if resultHash != replayHash {
		s.writeResearchReceiptFailure(w, idem, "internal", "deterministic replay mismatch: refusing to seal PRA receipt because replay hash differs from first result")
		return
	}
	receiptID := "pra_" + requestID
	event, lerr := s.ledger.AppendSignedEvent(sessionID, "pra_run_sealed", map[string]any{
		"receipt_id": receiptID, "request_id": requestID, "kind": kind,
		"input_sha256": inputHash, "result_sha256": resultHash,
		"replay_sha256": replayHash, "replay_verified": true,
	}, s.signingKeyOrNil())
	if lerr != nil {
		s.writeResearchReceiptFailure(w, idem, "internal", "PRA receipt ledger seal failed: "+lerr.Error())
		return
	}
	receipt := map[string]any{
		"schema": researchReceiptSchema, "receipt_id": receiptID,
		"session_id": sessionID, "request_id": requestID, "kind": kind,
		"input_sha256": inputHash, "result_sha256": resultHash,
		"replay_sha256": replayHash, "replay_verified": true,
		"ledger_event_id": event.ID, "ledger_entry_hash": event.EntryHash,
		"receipt_url": "/api/operations/" + url.PathEscape(requestID) + "?session_id=" + url.QueryEscape(sessionID),
		"authority":   "computation_only",
		"limitations": "Deterministic PRA computation sealed after immediate replay hash verification; this is an audit receipt, not a scientific claim or hardware measurement.",
	}
	response := map[string]any{}
	if mapped, ok := first.(map[string]any); ok {
		for k, v := range mapped {
			response[k] = v
		}
	} else {
		response["result"] = first
	}
	response["pra_receipt"] = receipt
	s.idemFinishJSON(w, idem, http.StatusOK, response)
}
