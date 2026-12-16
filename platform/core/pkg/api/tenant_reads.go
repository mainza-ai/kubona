package api

// T-09: caller-vs-session tenant binding for session-scoped reads
// (D-09: single-lab open mode).
//
// Threat: session IDs are guessable UUIDs across labs, and every
// session-keyed read resolved only the *session's* tenant — never the
// *caller's* — so any network-adjacent party could enumerate the list
// and replay IDs across 13 endpoints into another lab's transcripts,
// campaign state, claims, events, and ledger exports.
//
// Rule:
//   - cookie caller: sees only sessions of its own lab (403 otherwise);
//   - bearer caller: operator token, carries no tenant — full access;
//   - anonymous (no cookie, no bearer header): allowed only while the
//     store holds at most one distinct tenant; the moment a second lab
//     exists, anonymous reads 401 with a named reason. This preserves
//     the zero-login local flow (the primary topology) and closes the
//     hole exactly where it can occur.
// Fail-closed notes: DB errors refuse (never default-allow); a stale
// cookie falls through to bearer and 401s (no downgrade to anonymous).

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/session"
)

// hasNoCredentials reports a truly anonymous request: no session cookie
// and no Authorization header. A stale cookie is NOT anonymous —
// checkAuth falls it through to bearer, which then 401s.
func hasNoCredentials(r *http.Request) bool {
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		return false
	}
	return strings.TrimSpace(r.Header.Get("Authorization")) == ""
}

// singleTenantStore reports whether the sessions table holds at most one
// distinct tenant and single-lab mode is declared. Errors fail closed.
func (s *Server) singleTenantStore() bool {
	if !singleLabDeclared() {
		return false
	}
	n, err := s.sessionMgr.CountDistinctTenants()
	if err != nil {
		return false
	}
	return n <= 1
}

// checkCallerAuth maps checkAuth onto the D-09 caller model, writing the
// refusal for anything but an authenticated caller. Returns the lab tenant
// ("" for the bearer operator) and whether to proceed. CSRF 403s keep
// their status — they are a distinct protection, never masked as 401.
func (s *Server) checkCallerAuth(w http.ResponseWriter, r *http.Request) (tenant string, ok bool) {
	tenant, _, code := s.checkAuth(r)
	if code != http.StatusOK {
		switch code {
		case http.StatusForbidden:
			if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer kbt_") {
				WriteAPIError(w, "forbidden", "opaque agent token lacks the required scope for this route", nil)
			} else {
				WriteAPIError(w, "forbidden", "cross-site session use refused: retry same-origin", nil)
			}
		case http.StatusServiceUnavailable:
			WriteAPIError(w, "server_misconfigured", "operator token not configured: cannot authenticate reads", nil)
		default:
			WriteAPIError(w, "unauthorized", "session required: log in or present the operator token", nil)
		}
		return "", false
	}
	return tenant, true
}

// checkSessionTenant is the pure D-09 decision (no writes): whether this
// request may touch sess, and if not, the refusal to report. HTTP
// handlers report via authorizeSessionRead (status codes); SSE reports
// via error events (headers already sent) — one rule, two reporters.
func (s *Server) checkSessionTenant(r *http.Request, sess *session.Session) (allow bool, code int, msg string) {
	if hasNoCredentials(r) {
		if s.singleTenantStore() {
			return true, http.StatusOK, ""
		}
		return false, http.StatusUnauthorized, "multi-lab store: log in or present the operator token to touch sessions"
	}
	tenant, _, code := s.checkAuth(r)
	if code != http.StatusOK {
		switch code {
		case http.StatusForbidden:
			return false, code, "cross-site session use refused: retry same-origin"
		case http.StatusServiceUnavailable:
			return false, code, "operator token not configured: cannot authenticate"
		default:
			return false, code, "session required: log in or present the operator token"
		}
	}
	if tenant == "" {
		return true, http.StatusOK, "" // bearer operator: no tenant to scope to, full access
	}
	if sess != nil && tenant != sess.TenantID {
		return false, http.StatusForbidden, "session belongs to another lab: refused"
	}
	return true, http.StatusOK, ""
}

// authorizeSessionRead enforces D-09 on one resolved session row.
// Callers resolve the session first (ghosts keep their legacy behavior —
// 404 or empty list — via authorizeKnownSession); this function only
// compares caller vs session tenant.
func (s *Server) authorizeSessionRead(w http.ResponseWriter, r *http.Request, sess *session.Session) bool {
	allow, code, msg := s.checkSessionTenant(r, sess)
	if allow {
		return true
	}
	if code == http.StatusServiceUnavailable {
		WriteAPIError(w, "server_misconfigured", msg, nil)
		return false
	}
	if code == http.StatusForbidden {
		WriteAPIError(w, "forbidden", msg, nil)
		return false
	}
	WriteAPIError(w, "unauthorized", msg, nil)
	return false
}

// authorizeKnownSession resolves the session and, when it exists,
// enforces the caller-vs-session binding. Ghosts return (nil, true) so
// each endpoint's legacy ghost behavior (404 or empty list) continues
// untouched — the gate only narrows what was previously cross-tenant.
func (s *Server) authorizeKnownSession(w http.ResponseWriter, r *http.Request, sessionID string) (*session.Session, bool) {
	if strings.TrimSpace(sessionID) == "" {
		WriteAPIError(w, "bad_request", "session_id is required", nil)
		return nil, false
	}
	// In multi-lab mode, require valid caller credentials BEFORE checking
	// whether sessionID exists so unauthenticated probes cannot enumerate
	// session IDs or write against ghost session IDs.
	if !s.singleTenantStore() && hasNoCredentials(r) {
		WriteAPIError(w, "unauthorized", "multi-lab store: log in or present the operator token to touch sessions", nil)
		return nil, false
	}
	sess, err := s.sessionMgr.GetSession(sessionID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) || strings.Contains(err.Error(), "session not found") {
			if !s.singleTenantStore() {
				if _, ok := s.checkCallerAuth(w, r); !ok {
					return nil, false
				}
			}
			// A ghost session is a 404 on every session-scoped surface.
			// Returning 200 with an empty projection made the contract
			// depend on which handler forgot its own nil check (2026-11-30
			// E2E audit AUTH-01). The caller already authenticated above,
			// so this reveals nothing an authenticated caller cannot list.
			WriteAPIError(w, "ghost_session", fmt.Sprintf("unknown session %q: refusing to read another session", sessionID), nil)
			return nil, false
		}
		WriteAPIError(w, "internal", "session lookup failed", nil)
		return nil, false
	}
	if !s.authorizeSessionRead(w, r, sess) {
		return nil, false
	}
	// E-01: a viewer member may read but may not mutate the lab.
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
		if role, ok := s.requestRole(r); ok && role == "viewer" {
			WriteAPIError(w, "forbidden", "viewer role cannot write: ask an owner/admin to elevate the member", map[string]any{"role": role})
			return nil, false
		}
	}
	return sess, true
}

// ensureMultiLabCallerAuth enforces valid caller credentials before an ID-based
// lookup in multi-lab mode so unauthenticated callers cannot probe row existence.
func (s *Server) ensureMultiLabCallerAuth(w http.ResponseWriter, r *http.Request) (tenant string, ok bool) {
	if hasNoCredentials(r) {
		if s.singleTenantStore() {
			return "", true
		}
		WriteAPIError(w, "unauthorized", "multi-lab store: log in or present the operator token", nil)
		return "", false
	}
	return s.checkCallerAuth(w, r)
}

// authorizeLabWrite requires a known session_id and binds caller to its tenant.
func (s *Server) authorizeLabWrite(w http.ResponseWriter, r *http.Request, sessionID string) (*session.Session, bool) {
	return s.authorizeKnownSession(w, r, strings.TrimSpace(sessionID))
}

// authorizeLabReadScope binds caller to sessionID when supplied, or enforces
// operator-only access for cross-session reads in multi-lab mode.
func (s *Server) authorizeLabReadScope(w http.ResponseWriter, r *http.Request, sessionID string) (string, bool) {
	sid := strings.TrimSpace(sessionID)
	if sid != "" {
		if _, ok := s.authorizeKnownSession(w, r, sid); !ok {
			return "", false
		}
		return sid, true
	}
	tenant, ok := s.ensureMultiLabCallerAuth(w, r)
	if !ok {
		return "", false
	}
	if !s.singleTenantStore() && tenant != "" {
		WriteAPIError(w, "bad_request", "session_id is required for lab-scoped queries", nil)
		return "", false
	}
	return "", true
}

// authorizeLabResourceOwner authorizes access to an ID-addressed lab row using
// its owning session_id (never trusting a caller-supplied session_id).
func (s *Server) authorizeLabResourceOwner(w http.ResponseWriter, r *http.Request, ownerSessionID string) bool {
	sid := strings.TrimSpace(ownerSessionID)
	if sid != "" {
		_, ok := s.authorizeKnownSession(w, r, sid)
		return ok
	}
	tenant, ok := s.ensureMultiLabCallerAuth(w, r)
	if !ok {
		return false
	}
	if !s.singleTenantStore() && tenant != "" {
		WriteAPIError(w, "forbidden", "operator authority required for unscoped lab resource", nil)
		return false
	}
	return true
}

// checkLabResourceOwnerSilent checks whether caller may view a row owned by
// ownerSessionID without writing an HTTP response (used by report-lint so
// cross-tenant run IDs cannot be probed as an existence/LER oracle).
func (s *Server) checkLabResourceOwnerSilent(r *http.Request, ownerSessionID string) bool {
	sid := strings.TrimSpace(ownerSessionID)
	if sid == "" {
		if hasNoCredentials(r) {
			return s.singleTenantStore()
		}
		tenant, _, code := s.checkAuth(r)
		return code == http.StatusOK && (tenant == "" || s.singleTenantStore())
	}
	if s.sessionMgr == nil {
		return false
	}
	sess, err := s.sessionMgr.GetSession(sid)
	if err != nil || sess == nil {
		return false
	}
	allow, _, _ := s.checkSessionTenant(r, sess)
	return allow
}

// operatorOrLocal reports whether the caller is the operator bearer (no lab
// tenant) or the zero-login single-lab local flow. Used where a resource's
// owner cannot be resolved and the safe fallback is operator-only.
func (s *Server) operatorOrLocal(r *http.Request) bool {
	if hasNoCredentials(r) {
		return s.singleTenantStore()
	}
	tenant, _, code := s.checkAuth(r)
	return code == http.StatusOK && (tenant == "" || s.singleTenantStore())
}
