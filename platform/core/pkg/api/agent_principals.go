package api

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/agents"
)

// statusCaptureWriter records the final HTTP status for token-use audit while
// preserving flush/unwrap behavior for streaming and ResponseController users.
type statusCaptureWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusCaptureWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusCaptureWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

func (w *statusCaptureWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusCaptureWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// opaqueTokenAndPrincipal validates a Bearer kbt_ token and resolves its live
// principal (when linked). The token store enforces principal status, tenant,
// and scope intersection during Verify.
func (s *Server) opaqueTokenAndPrincipal(r *http.Request) (*agents.OpaqueToken, *agents.Principal, error) {
	if s == nil || s.agentTokens == nil || r == nil {
		return nil, nil, fmt.Errorf("token store unavailable")
	}
	auth := r.Header.Get("Authorization")
	const prefix = "Bearer kbt_"
	if !strings.HasPrefix(auth, prefix) {
		return nil, nil, fmt.Errorf("not an opaque agent token")
	}
	if err := s.agentTokens.Refresh(); err != nil {
		return nil, nil, err
	}
	rec, err := s.agentTokens.Verify(strings.TrimPrefix(auth, "Bearer "))
	if err != nil || rec == nil {
		if err == nil {
			err = fmt.Errorf("opaque token rejected")
		}
		return nil, nil, err
	}
	var principal *agents.Principal
	if rec.PrincipalID != "" {
		if s.agentPrincipals == nil {
			return nil, nil, fmt.Errorf("token principal store unavailable")
		}
		p, perr := s.agentPrincipals.Get(rec.PrincipalID)
		if perr != nil {
			return nil, nil, perr
		}
		principal = p
	}
	return rec, principal, nil
}

func (s *Server) auditPath() string {
	if s == nil {
		return ""
	}
	return s.agentAuditPath
}

func (s *Server) appendAgentAuditLine(record map[string]any) {
	path := s.auditPath()
	if path == "" {
		return
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return
	}
	raw = append(raw, '\n')
	s.agentAuditMu.Lock()
	defer s.agentAuditMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		slog.Warn("[Kubona Core] agent token audit dir failed", "error", err)
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		slog.Warn("[Kubona Core] agent token audit open failed", "error", err)
		return
	}
	_, werr := f.Write(raw)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		slog.Warn("[Kubona Core] agent token audit write failed", "write_error", werr, "close_error", cerr)
	}
}

// recordAgentTokenUse writes a durable JSONL audit record for every kbt_
// request and appends a signed-chain-taxonomy ledger event for validated
// tokens (allowed or denied by the principal gate). Invalid/unlinked tokens
// are recorded in the JSONL audit file only to avoid unauthenticated ledger
// flooding.
func (s *Server) recordAgentTokenUse(r *http.Request, rec *agents.OpaqueToken, principal *agents.Principal,
	decision, reason string, status int) {
	record := map[string]any{
		"timestamp": time.Now().UTC().Format(time.RFC3339),
		"decision":  decision,
		"reason":    reason,
		"method":    r.Method,
		"path":      r.URL.Path,
		"status":    status,
	}
	tenantID := ""
	if rec != nil {
		tenantID = rec.TenantID
		record["token_id"] = rec.ID
		record["agent_id"] = rec.Subject
		record["tenant_id"] = rec.TenantID
		record["role"] = rec.Role
		record["scopes"] = rec.Scopes
		record["principal_id"] = rec.PrincipalID
	}
	if principal != nil {
		record["principal_id"] = principal.ID
		record["principal_status"] = principal.Status
		record["principal_owner"] = principal.Owner
	}
	s.appendAgentAuditLine(record)
	if rec != nil && s.ledger != nil {
		payload := make(map[string]any, len(record))
		for k, v := range record {
			payload[k] = v
		}
		if _, err := s.ledger.AppendEventWithTenant("global", tenantID, "agent_token_used", payload, nil); err != nil {
			slog.Warn("[Kubona Core] agent token audit ledger append failed", "error", err)
		}
	}
}

// serveAgentTokenRequest wraps every request carrying Bearer kbt_: it
// validates the token and principal live, enforces the per-principal rate and
// daily call budget before dispatch, routes normally, then audits the outcome.
func (s *Server) serveAgentTokenRequest(w http.ResponseWriter, r *http.Request) {
	rec, principal, aerr := s.opaqueTokenAndPrincipal(r)
	sw := &statusCaptureWriter{ResponseWriter: w}
	if aerr != nil {
		// Let the route/auth layer produce the canonical 401/public response.
		s.mux.ServeHTTP(sw, r)
		s.recordAgentTokenUse(r, nil, nil, "denied", aerr.Error(), sw.status)
		return
	}
	if principal != nil && s.principalGate != nil {
		if ok, reason := s.principalGate.Allow(principal, time.Now().UTC()); !ok {
			WriteAPIError(sw, "rate_limited", "agent principal limit exceeded: "+reason,
				map[string]any{"principal_id": principal.ID, "reason": reason})
			s.recordAgentTokenUse(r, rec, principal, "denied", reason, sw.status)
			return
		}
	}
	s.mux.ServeHTTP(sw, r)
	decision, reason := "allowed", ""
	if sw.status == http.StatusUnauthorized || sw.status == http.StatusForbidden {
		decision, reason = "denied", "authorization_refused"
	}
	s.recordAgentTokenUse(r, rec, principal, decision, reason, sw.status)
}
