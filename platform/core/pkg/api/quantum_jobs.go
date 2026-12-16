package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/mandates"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/tenants"
	pb "github.com/mainza-ai/kubona/core/proto"
)

// Human quantum dispatch proxy (R-34) + provider cancel (R-33) + refund
// history read (R-32). Thin transport over the bridge RPCs, which call
// the SAME submit_job the agents use — no parallel governance exists
// here. Every handler: bearer auth, tenant autonomy (suspended/L0
// refuse), provider allowlist validation, Sovereign Air-Gap gate,
// cross-tenant session isolation, then proxy. Go's SQLite ledger is the
// single book of record for session + tenant spend (F-NEW-01): Go mirrors
// session ceiling + current spend into Python's preflight via
// QuantumSubmitRequest, and atomically reserves estimated_usd in SQLite on
// non-replay non-dry-run admissions so POST /api/sessions/refund,
// DeleteBlockers, and console spend bars operate on one unified ledger.

// quantumJobTimeout bounds the proxy call. Submit/status/cancel return
// fast (async dispatch, store read, fence); the bridge never blocks on
// hardware. Canary gets its own longer budget below.
const quantumJobTimeout = 60 * time.Second

// defaultHumanJurisdictions returns the jurisdiction set applied when an
// operator console dispatch omits caller_jurisdictions. Overridable via
// KUBONA_DEFAULT_JURISDICTIONS (comma-separated ISO/region codes); an
// explicit empty array in the JSON request ([]string{}) is preserved as
// empty so jurisdiction-mismatch refusals remain testable and enforceable.
func defaultHumanExportClass() string {
	if raw := strings.TrimSpace(os.Getenv("KUBONA_DEFAULT_EXPORT_CLASS")); raw != "" {
		return raw
	}
	return "allied"
}

func defaultHumanJurisdictions() []string {
	if raw := strings.TrimSpace(os.Getenv("KUBONA_DEFAULT_JURISDICTIONS")); raw != "" {
		var out []string
		for _, p := range strings.Split(raw, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return []string{"US", "UK", "EU", "CA", "DE"}
}

func (s *Server) quantumBridge(w http.ResponseWriter, computation string) pb.QuantumBridgeServiceClient {
	bridge := s.bridgeClient()
	if bridge == nil {
		writeBridgeUnavailable(w, computation, "bridge client is nil.")
		return nil
	}
	return bridge
}

// POST /api/quantum/jobs — human dispatch. Body: session_id (optional;
// empty = implicit capped session, same W0.16 rule as agents), qasm,
// provider, shots, idempotency_key (REQUIRED — no key, no dispatch),
// dry_run (estimate-only: full validation, no spend, no enqueue),
// tenant_id is DERIVED from the session or authenticated caller, never
// trusted from the request body.
func (s *Server) handleQuantumJobs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required to submit a quantum job", nil)
		return
	}
	if s.refuseIfDiskBlocked(w) {
		return
	}
	var req struct {
		SessionID           string    `json:"session_id"`
		QASM                string    `json:"qasm"`
		Provider            string    `json:"provider"`
		Harness             string    `json:"harness,omitempty"`
		Shots               int       `json:"shots"`
		IdempotencyKey      string    `json:"idempotency_key"`
		DryRun              bool      `json:"dry_run"`
		MandateRef          string    `json:"mandate_ref"`
		CallerJurisdictions *[]string `json:"caller_jurisdictions"`
		CallerExportClass   string    `json:"caller_export_class"`
		RequireReview       bool      `json:"require_review"`
		Mitigation          string    `json:"mitigation,omitempty"`
		EnforcePowerGate    *bool     `json:"enforce_power_gate,omitempty"`
	}
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid quantum job request: %v", err), nil)
		return
	}
	mitUpper := strings.ToUpper(strings.TrimSpace(req.Mitigation))
	switch mitUpper {
	case "", "NONE", "AUTO", "CDR", "VNCDR", "VD", "EV", "M3", "CVAR", "ZNE", "PEA", "PEC", "QSE", "SQD":
	default:
		WriteAPIError(w, "bad_request", fmt.Sprintf("unsupported mitigation %q (use NONE, AUTO, CDR, VNCDR, VD, EV, M3, CVAR, ZNE, PEA, PEC, QSE, or SQD)", req.Mitigation), nil)
		return
	}
	if req.IdempotencyKey == "" {
		WriteAPIError(w, "bad_request", "idempotency_key is required: retries without a key risk double hardware spend", nil)
		return
	}
	provider := s.ResolveBackendForHarness(req.Harness, req.Provider)
	if !knownQuantumProvider(provider) {
		WriteAPIError(w, "bad_request", "unknown provider "+provider+": pick one from /api/quantum/backends", nil)
		return
	}
	// Sovereign Air-Gap Gate: zero outbound cloud QPU egress when active.
	// Local exact/SA D-Wave annealing executes in-process with zero egress.
	if s.isAirGapped() && isHardwareQuantumProvider(provider) {
		WriteAPIError(w, "forbidden", "Sovereign Air-Gap active: external cloud QPU dispatch refused", nil)
		return
	}
	shots := req.Shots
	if shots <= 0 {
		shots = 1024
	}
	// Session attribution + autonomy + cross-tenant isolation:
	// - Known sessions resolve their tenant, enforce caller-vs-session
	//   tenant binding (T-09c), and enforce tenant autonomy.
	// - Unknown explicit sessions refuse (ghost_session).
	// - Empty session_id means implicit (W0.16 $10 cap), but STILL enforces
	//   the caller tenant's autonomy (suspended/L0 tenants cannot bypass
	//   autonomy by omitting session_id — F-NEW-05).
	tenantID := ""
	sessionVerified := false
	sessionCeilingUSD := 0.0
	sessionSpentUSD := 0.0
	if req.SessionID != "" {
		sess, err := s.sessionMgr.GetSession(req.SessionID)
		if err != nil || sess == nil {
			WriteAPIError(w, "ghost_session", "unknown session_id: dispatch refused", nil)
			return
		}
		if !s.authorizeSessionRead(w, r, sess) {
			return
		}
		tenantID = sess.TenantID
		if err := s.requireDispatchAutonomy(req.SessionID); err != nil {
			WriteAPIError(w, "forbidden", err.Error(), nil)
			return
		}
		// R-08: Epistemic calibration gate for autonomous hardware dispatch.
		if isHardwareQuantumProvider(provider) && !req.DryRun {
			if err := s.ledger.CheckBrierCalibration(req.SessionID); err != nil {
				WriteAPIError(w, "forbidden", err.Error(), nil)
				return
			}
		}
		sessionVerified = true
		sessionCeilingUSD = sess.SpendLimitUSD
		if sessionCeilingUSD <= 0 {
			sessionCeilingUSD = session.DefaultBudgetUSD
		}
		sessionSpentUSD = sess.CurrentSpendUSD
		if t, terr := s.tenantMgr.GetTenant(tenantID); terr == nil && t != nil && t.SpendCeilingUSD > 0 {
			tenantRem := t.SpendCeilingUSD - t.SpentUSD
			if tenantRem < 0 {
				tenantRem = 0
			}
			if sessionSpentUSD+tenantRem < sessionCeilingUSD {
				sessionCeilingUSD = sessionSpentUSD + tenantRem
			}
		}
	} else {
		callerTenant, _, _ := s.checkAuth(r)
		if callerTenant == "" {
			callerTenant = tenants.DefaultTenantID
		}
		tenantID = callerTenant
		if err := s.requireTenantDispatchAutonomy(tenantID); err != nil {
			WriteAPIError(w, "forbidden", err.Error(), nil)
			return
		}
	}

	var jurisdictions []string
	if req.CallerJurisdictions != nil {
		jurisdictions = *req.CallerJurisdictions
	} else {
		jurisdictions = defaultHumanJurisdictions()
	}
	exportClass := strings.TrimSpace(req.CallerExportClass)
	if exportClass == "" && req.CallerJurisdictions == nil {
		exportClass = "allied"
	}

	mandateTenant := tenantID
	if mandateTenant == "" {
		if sess, serr := s.sessionMgr.GetSession(req.SessionID); serr == nil && sess != nil {
			mandateTenant = sess.TenantID
		}
	}
	if !req.DryRun && isHardwareQuantumProvider(provider) {
		if err := verifyMandateRef(req.MandateRef, mandateTenant, req.SessionID, req.QASM, 0); err != nil {
			WriteAPIError(w, "forbidden", "mandate refused before dispatch: "+err.Error(), nil)
			return
		}
	}

	bridge := s.quantumBridge(w, "quantum_submit")
	if bridge == nil {
		return
	}
	leaseID, leaseErr := s.issueProviderLease(provider, tenantID, req.SessionID)
	if leaseErr != nil {
		WriteAPIError(w, "provider_lease_unavailable", leaseErr.Error(), nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), quantumJobTimeout)
	defer cancel()
	resp, err := bridge.QuantumSubmit(ctx, &pb.QuantumSubmitRequest{
		Qasm:                    req.QASM,
		Provider:                provider,
		Shots:                   int32(shots),
		SessionId:               req.SessionID,
		TenantId:                tenantID,
		IdempotencyKey:          req.IdempotencyKey,
		DryRun:                  req.DryRun,
		MandateRefJson:          req.MandateRef,
		CallerJurisdictions:     jurisdictions,
		CallerExportClass:       exportClass,
		RequireReview:           req.RequireReview,
		SessionVerified:         sessionVerified,
		SessionBudgetCeilingUsd: sessionCeilingUSD,
		SessionSpentUsd:         sessionSpentUSD,
		ProviderLeaseId:         leaseID,
	})
	if err != nil {
		writeBridgeUnavailable(w, "quantum_submit", "QuantumSubmit RPC failed: "+err.Error())
		return
	}
	// A refused/replayed/dry-run call did not leave a worker consuming the
	// lease; clean it up (best-effort, it also expires at TTL).
	if leaseID != "" && (!resp.Ok || resp.IdempotentReplay || req.DryRun) {
		s.releaseProviderLease(leaseID)
	}
	if !resp.Ok {
		lowerErr := strings.ToLower(resp.ErrorMessage)
		isAdmissionRefusal := strings.Contains(lowerErr, "fidelity") ||
			strings.Contains(lowerErr, "below floor") ||
			strings.Contains(lowerErr, "stale calibration") ||
			strings.Contains(lowerErr, "qubit") ||
			strings.Contains(lowerErr, "budget") ||
			strings.Contains(lowerErr, "exceeds remaining")
		if isAdmissionRefusal {
			var fid any
			if resp.FidelityJson != "" {
				_ = json.Unmarshal([]byte(resp.FidelityJson), &fid)
			}
			var est any
			if resp.EstimateJson != "" {
				_ = json.Unmarshal([]byte(resp.EstimateJson), &est)
			}
			if req.DryRun {
				writeJSON(w, http.StatusOK, map[string]any{
					"ok":       true,
					"dry_run":  true,
					"queued":   false,
					"admitted": false,
					"reason":   resp.ErrorMessage,
					"fidelity": fid,
					"estimate": est,
				})
				return
			}
			WriteAPIError(w, "request_conflict", resp.ErrorMessage, map[string]any{
				"admitted": false,
				"fidelity": fid,
				"estimate": est,
			})
			return
		}
		WriteAPIError(w, "bridge_unavailable", resp.ErrorMessage, nil)
		return
	}

	// Single book of record (F-NEW-01 / F-NEW-05): when a real (non-dry-run,
	// non-replay) job is admitted, ensure the target session exists in SQLite,
	// reserve positive estimated_usd against tenant + session ceilings, and
	// record the job row in SQLite jobs so DeleteBlockers, ListJobs,
	// POST /api/sessions/refund, and console spend bars operate on one unified
	// ledger.
	if !req.DryRun && !resp.IdempotentReplay {
		var est struct {
			EstimatedUSD float64 `json:"estimated_usd"`
		}
		_ = json.Unmarshal([]byte(resp.EstimateJson), &est)
		targetSessionID := resp.SessionId
		if targetSessionID == "" {
			targetSessionID = req.SessionID
		}
		if req.SessionID == "" && targetSessionID != "" {
			_, _ = s.sessionMgr.EnsureSessionWithID(targetSessionID, "Implicit Quantum Session", 10.0, tenantID)
		}
		// Verify a canonical mandate when one is supplied. Legacy receipt/hash
		// refs are recorded but not enforced here (Q-40 policy is still open);
		// the console sends the full signed mandate so its path is enforced.
		if est.EstimatedUSD > 0 && isHardwareQuantumProvider(provider) {
			if err := verifyMandateRef(req.MandateRef, mandateTenant, targetSessionID, req.QASM, est.EstimatedUSD); err != nil {
				// The bridge already accepted the job; cancel it before refusing
				// so unmandated hardware cannot run underneath the refusal.
				_, _ = bridge.QuantumCancel(ctx, &pb.QuantumCancelRequest{JobId: resp.JobId, Reason: "mandate budget refused"})
				WriteAPIError(w, "forbidden", "mandate refused: "+err.Error(), nil)
				return
			}
		}

		if est.EstimatedUSD > 0 {
			if err := s.tenantMgr.ReserveSpend(tenantID, est.EstimatedUSD); err != nil {
				_, _ = bridge.QuantumCancel(ctx, &pb.QuantumCancelRequest{JobId: resp.JobId, Reason: "tenant ceiling exceeded"})
				WriteAPIError(w, "ceiling_exceeded", err.Error(), nil)
				return
			}
			if targetSessionID != "" {
				if err := s.sessionMgr.ReserveSpend(targetSessionID, est.EstimatedUSD); err != nil {
					_ = s.tenantMgr.ReleaseSpend(tenantID, est.EstimatedUSD)
					_, _ = bridge.QuantumCancel(ctx, &pb.QuantumCancelRequest{JobId: resp.JobId, Reason: "session ceiling exceeded"})
					WriteAPIError(w, "ceiling_exceeded", err.Error(), nil)
					return
				}
			}
		}
		if targetSessionID != "" && resp.JobId != "" {
			_ = s.jobRunner.RecordQuantumBridgeJob(
				resp.JobId, targetSessionID, provider, req.QASM, shots,
				tenantID, est.EstimatedUSD, req.MandateRef,
			)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "job_id": resp.JobId, "queued": resp.Queued,
		"session_id": resp.SessionId, "dry_run": req.DryRun,
		"estimate": json.RawMessage(firstNonEmpty(resp.EstimateJson, "{}")),
		"fidelity": json.RawMessage(firstNonEmpty(resp.FidelityJson, "{}")),
	})
}

// GET /api/quantum/jobs + POST /api/quantum/jobs/:id/cancel share the
// subpath router. Reads are session-scoped (same rule as ledger export);
// cancel is bearer + autonomy gated like dispatch.
func (s *Server) handleQuantumJobActions(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/quantum/jobs/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		WriteAPIError(w, "bad_request", "job_id is required", nil)
		return
	}
	jobID, verb := parts[0], ""
	if len(parts) > 1 {
		verb = parts[1]
	}
	switch {
	case r.Method == http.MethodGet && verb == "":
		s.handleQuantumJobStatus(w, r, jobID)
	case r.Method == http.MethodPost && verb == "cancel":
		s.handleQuantumJobCancel(w, r, jobID)
	default:
		WriteAPIError(w, "method_not_allowed", "GET job status, POST job cancel", nil)
	}
}

func (s *Server) handleQuantumJobStatus(w http.ResponseWriter, r *http.Request, jobID string) {
	bridge := s.quantumBridge(w, "quantum_job_status")
	if bridge == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), quantumJobTimeout)
	defer cancel()
	// Ownership comes from the Go record, never from the bridge response:
	// a missing attribution used to skip the tenant check entirely.
	sid, ok := s.jobRunner.JobSession(jobID)
	if !ok {
		WriteAPIError(w, "not_found", "job is not recorded in this daemon: refusing status read", nil)
		return
	}
	sess, serr := s.sessionMgr.GetSession(sid)
	if serr != nil || sess == nil {
		WriteAPIError(w, "not_found", "job session no longer exists: refusing status read", nil)
		return
	}
	if !s.authorizeSessionRead(w, r, sess) {
		return
	}
	provider := ""
	if job, jerr := s.jobRunner.GetJob(jobID); jerr == nil && job != nil {
		provider = jobProvider(job.ParamsJSON)
	}
	leaseID, leaseErr := s.issueProviderLease(provider, sess.TenantID, sid)
	if leaseErr != nil {
		WriteAPIError(w, "provider_lease_unavailable", leaseErr.Error(), nil)
		return
	}
	defer s.releaseProviderLease(leaseID)
	resp, err := bridge.QuantumJobStatus(ctx, &pb.QuantumJobStatusRequest{
		JobId:           jobID,
		CallerSessionId: sid,
		CallerTenantId:  sess.TenantID,
		ProviderLeaseId: leaseID,
	})
	if err != nil {
		writeBridgeUnavailable(w, "quantum_job_status", "QuantumJobStatus RPC failed: "+err.Error())
		return
	}
	if !resp.Ok {
		WriteAPIError(w, "not_found", resp.ErrorMessage, nil)
		return
	}
	s.jobRunner.SyncQuantumBridgeJobStatus(resp.JobId, resp.Status, firstNonEmpty(resp.ResultJson, "{}"))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "job_id": resp.JobId, "status": resp.Status,
		"session_id": resp.SessionId,
		"result":     json.RawMessage(firstNonEmpty(resp.ResultJson, "{}")),
	})
}

func (s *Server) handleQuantumJobCancel(w http.ResponseWriter, r *http.Request, jobID string) {
	var req struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req) // reason optional; empty allowed
	bridge := s.quantumBridge(w, "quantum_cancel")
	if bridge == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), quantumJobTimeout)
	defer cancel()
	sid, ok := s.jobRunner.JobSession(jobID)
	if !ok {
		WriteAPIError(w, "not_found", "job is not recorded in this daemon: refusing cancel", nil)
		return
	}
	sess, serr := s.sessionMgr.GetSession(sid)
	if serr != nil || sess == nil {
		WriteAPIError(w, "not_found", "job session no longer exists: refusing cancel", nil)
		return
	}
	if !s.authorizeSessionRead(w, r, sess) {
		return
	}
	if err := s.requireDispatchAutonomy(sid); err != nil {
		WriteAPIError(w, "forbidden", err.Error(), nil)
		return
	}
	provider := ""
	if job, jerr := s.jobRunner.GetJob(jobID); jerr == nil && job != nil {
		provider = jobProvider(job.ParamsJSON)
	}
	leaseID, leaseErr := s.issueProviderLease(provider, sess.TenantID, sid)
	if leaseErr != nil {
		WriteAPIError(w, "provider_lease_unavailable", leaseErr.Error(), nil)
		return
	}
	defer s.releaseProviderLease(leaseID)
	resp, err := bridge.QuantumCancel(ctx, &pb.QuantumCancelRequest{
		JobId:           jobID,
		Reason:          req.Reason,
		CallerSessionId: sid,
		CallerTenantId:  sess.TenantID,
		ProviderLeaseId: leaseID,
	})
	if err != nil {
		writeBridgeUnavailable(w, "quantum_cancel", "QuantumCancel RPC failed: "+err.Error())
		return
	}
	if !resp.Ok {
		WriteAPIError(w, "bridge_unavailable", resp.ErrorMessage, nil)
		return
	}
	// Do not assume cancel won the race. A provider job may already be DONE
	// when the recall arrives; marking it cancelled locally would release the
	// reservation as zero-usage while the vendor actually charged QPU time.
	// Ask the bridge for the terminal status and settle from that result.
	// (Observed live 2026-10-30: ibm_fez job dbha28pq260s73busu70 reported
	// DONE/2s at the vendor while the local ledger recorded cancelled/$0.)
	status := "cancelled"
	// Mark the job as post-vendor even when the status RPC fails: the
	// settlement path then keeps the reservation (unknown usage) instead of
	// releasing the full estimate as if the vendor never ran. Never refund
	// unverified vendor work on a fallback path.
	resultJSON := fmt.Sprintf(`{"cancelled":true,"hardware_job_id":%q,"provider_recall_attempted":%t,"provider_recall_status":%q}`,
		resp.JobId, resp.ProviderRecallAttempted, resp.ProviderRecallStatus)
	statusLease, statusLeaseErr := s.issueProviderLease(provider, sess.TenantID, sid)
	if statusLeaseErr == nil {
		defer s.releaseProviderLease(statusLease)
	}
	if st, serr := bridge.QuantumJobStatus(ctx, &pb.QuantumJobStatusRequest{
		JobId:           resp.JobId,
		CallerSessionId: sid,
		CallerTenantId:  sess.TenantID,
		ProviderLeaseId: statusLease,
	}); serr == nil && st != nil && st.Ok && st.Status != "" {
		status = st.Status
		if st.ResultJson != "" {
			resultJSON = st.ResultJson
		}
	}
	s.jobRunner.SyncQuantumBridgeJobStatus(resp.JobId, status, resultJSON)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "job_id": resp.JobId, "status": status,
		"provider_recall_attempted": resp.ProviderRecallAttempted,
		"provider_recall_status":    resp.ProviderRecallStatus,
	})
}

// isHardwareQuantumProvider is the closed set of non-simulator providers.
// Human hardware dispatch must carry a signed mandate before the bridge is
// called, so an unmandated request cannot enqueue hardware and then be
// refused after the fact.
func isHardwareQuantumProvider(id string) bool {
	switch id {
	case "local-simulator", "qiskit-aer-simulator", "dwave-annealing":
		return false
	default:
		return true
	}
}

// verifyMandateRef requires a full signed mandate for a non-zero human
// hardware dispatch. The job hash must bind the exact session + program,
// the tenant must match, the signature must verify, the budget must cover
// the estimate, and the mandate must be unexpired. A bare receipt/hash ref
// is not a mandate and refuses (Q-40; the console sends the full JSON).
func verifyMandateRef(ref, tenantID, sessionID, qasm string, costUSD float64) error {
	if strings.TrimSpace(ref) == "" {
		return fmt.Errorf("a signed mandate is required for non-zero hardware dispatch")
	}
	var m mandates.SpendMandate
	if err := json.Unmarshal([]byte(ref), &m); err != nil {
		return fmt.Errorf("mandate_ref must be the signed mandate JSON: %w", err)
	}
	if m.SignatureHex == "" || m.JobHash == "" || m.PublicKeyHex == "" {
		return fmt.Errorf("unsigned or unbound mandate refused")
	}
	expected := mandates.CanonicalJobBinding("circuit_run", sessionID, qasm)
	return m.Verify(tenantID, expected, costUSD)
}
