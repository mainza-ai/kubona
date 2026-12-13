package api

// E-01: lab member CRUD. Owner/admin sessions manage their own lab; the
// operator bearer may manage any lab. Member keys log in like the admin key
// and carry a bounded role.

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/tenants"
)

func (s *Server) sessionTenantScope(r *http.Request) (tenant string, hasSession bool) {
	if s == nil || s.authSessions == nil {
		return "", false
	}
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		return "", false
	}
	tid, _, _, ok := s.authSessions.validateTokenFull(c.Value)
	if !ok {
		return "", false
	}
	return tid, true
}

func (s *Server) handleLabMembers(w http.ResponseWriter, r *http.Request) {
	if !s.requireOperatorRole(w, r, "lab member management") {
		return
	}
	var body struct {
		TenantID  string `json:"tenant_id"`
		PubkeyHex string `json:"pubkey_hex"`
		Role      string `json:"role"`
		MemberID  string `json:"member_id"`
	}
	if r.Method != http.MethodGet {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&body); err != nil {
			WriteAPIError(w, "bad_request", "invalid member JSON", nil)
			return
		}
	}
	if r.Method == http.MethodGet {
		body.TenantID = r.URL.Query().Get("tenant_id")
	}
	body.TenantID = strings.TrimSpace(body.TenantID)
	if body.TenantID == "" {
		body.TenantID = tenants.DefaultTenantID
	}
	// A lab session may only manage its own members; the bearer is global.
	if sessionTenant, hasSession := s.sessionTenantScope(r); hasSession && sessionTenant != body.TenantID {
		WriteAPIError(w, "forbidden", "a lab session cannot manage another lab's members", nil)
		return
	}
	switch r.Method {
	case http.MethodGet:
		members, err := s.tenantMgr.ListMembers(body.TenantID)
		if err != nil {
			WriteAPIError(w, "internal", "member list failed", nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "tenant_id": body.TenantID, "members": members})
	case http.MethodPost:
		invitedBy := "operator"
		if _, fp, ok := s.authSessions.validateToken(cookieValue(r)); ok {
			invitedBy = fp
		}
		member, err := s.tenantMgr.AddMember(body.TenantID, body.PubkeyHex, body.Role, invitedBy)
		if err != nil {
			WriteAPIError(w, "bad_request", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "member": member})
	case http.MethodDelete:
		member, err := s.tenantMgr.RevokeMember(body.TenantID, body.MemberID)
		if err != nil {
			WriteAPIError(w, "not_found", err.Error(), nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "member": member})
	default:
		WriteAPIError(w, "method_not_allowed", "lab members support GET, POST, DELETE", nil)
	}
}

func cookieValue(r *http.Request) string {
	if c, err := r.Cookie(sessionCookieName); err == nil {
		return c.Value
	}
	return ""
}
