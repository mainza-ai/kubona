package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/grants"
	"github.com/mainza-ai/kubona/core/pkg/tenants"
)

// trustRoots builds the did:key -> tenant map from registered lab admin keys.
func (s *Server) trustRoots() (map[string]string, error) {
	all, err := s.tenantMgr.ListTenants()
	if err != nil {
		return nil, err
	}
	admins := make([]grants.AdminDID, 0, len(all))
	for _, t := range all {
		admins = append(admins, grants.AdminDID{TenantID: t.ID, AdminPubkeyHex: t.AdminPubkeyHex, Status: t.Status})
	}
	return grants.TrustRootsForTenants(admins), nil
}

// handleGrantRegister verifies a presented cross-lab UCAN grant chain and
// seals it as a grant_issued ledger event. Registration is what makes the
// chain's CIDs discoverable for revocation; verification here is identical
// to dispatch-time verification (same function, no second rule).
func (s *Server) handleGrantRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "method not allowed", nil)
		return
	}
	if !s.grantLimiter.allow(clientKey(r)) {
		WriteAPIError(w, "rate_limited", "rate limit exceeded: slow down and retry", nil)
		return
	}
	var req struct {
		Chain []string `json:"chain"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteAPIError(w, "bad_request", "invalid request body", nil)
		return
	}
	chain, err := grants.DecodeChainB64(req.Chain)
	if err != nil {
		WriteAPIError(w, "bad_request", err.Error(), nil)
		return
	}
	roots, err := s.trustRoots()
	if err != nil {
		WriteAPIError(w, "internal", err.Error(), nil)
		return
	}
	revoked, rerr := grants.RevokedCIDs(s.ledger.DB())
	if rerr != nil {
		WriteAPIError(w, "not_ready", rerr.Error(), nil)
		return
	}
	vg, err := grants.VerifyChain(chain, grants.VerifyOptions{
		TrustedRoots: roots,
		Revoked:      revoked,
	})
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	rec, err := s.ledger.AppendSignedEvent(vg.TargetTenant, "grant_issued", map[string]any{
		"root_cid": vg.RootCID, "leaf_cid": vg.LeafCID,
		"granting_tenant": vg.GrantingTenant, "target_tenant": vg.TargetTenant,
		"max_budget_usd": vg.MaxBudgetUSD, "scopes": vg.Scopes, "command": vg.Command,
	}, s.signingKeyOrNil())
	if err != nil {
		WriteAPIError(w, "internal", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "root_cid": vg.RootCID, "leaf_cid": vg.LeafCID,
		"granting_tenant": vg.GrantingTenant, "target_tenant": vg.TargetTenant,
		"max_budget_usd": vg.MaxBudgetUSD, "scopes": vg.Scopes,
		"ledger_receipt": rec.EntryHash,
	})
}

// handleGrantRevoke revokes a grant chain by root CID (whole chain refuses)
// or leaf CID (chains containing that exact envelope refuse — W0.8).
// Exactly one of the two is required. Authorization: the caller must present
// a valid admin envelope for the GRANTING tenant (looked up from the stored
// grant_issued event) — only the lab that issued a grant can revoke it.
// Revocation is a ledger event, effective on next dispatch.
func (s *Server) handleGrantRevoke(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "method not allowed", nil)
		return
	}
	if !s.grantLimiter.allow(clientKey(r)) {
		WriteAPIError(w, "rate_limited", "rate limit exceeded: slow down and retry", nil)
		return
	}
	var req struct {
		RootCID string              `json:"root_cid"`
		LeafCID string              `json:"leaf_cid"`
		Reason  string              `json:"reason"`
		Action  tenants.AdminAction `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteAPIError(w, "bad_request", "invalid request body", nil)
		return
	}
	// Exactly one target: revoking "everything" is not an operation.
	if (req.RootCID == "") == (req.LeafCID == "") {
		WriteAPIError(w, "bad_request", "exactly one of root_cid, leaf_cid is required", nil)
		return
	}
	granting, err := s.grantingTenantFor(req.RootCID, req.LeafCID)
	if err != nil {
		WriteAPIError(w, "not_found", err.Error(), nil)
		return
	}
	params := map[string]string{"reason": req.Reason}
	if req.RootCID != "" {
		params["root_cid"] = req.RootCID
	} else {
		params["leaf_cid"] = req.LeafCID
	}
	bound, err := s.bindAdminActionOrSession(r, granting, "revoke_grant", params, req.Action)
	if err != nil {
		WriteAPIError(w, "forbidden", err.Error(), nil)
		return
	}
	// Cryptographic verification against the granting lab's CURRENT admin key
	// (rotation-safe): envelope must be signed by the key on the tenant row.
	verified, err := s.tenantMgr.VerifyAdminAction(bound)
	if err != nil || verified.ID != granting {
		msg := "admin signature verification failed"
		if err != nil {
			msg = err.Error()
		}
		WriteAPIError(w, "forbidden", msg, nil)
		return
	}
	rec, err := s.ledger.AppendSignedEvent(granting, "grant_revoked", map[string]any{
		"root_cid": req.RootCID, "leaf_cid": req.LeafCID,
		"reason": req.Reason, "revoked_by": bound.PubkeyHex, "via_session": bound.ViaSession,
	}, s.signingKeyOrNil())
	if err != nil {
		WriteAPIError(w, "internal", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "root_cid": req.RootCID, "leaf_cid": req.LeafCID,
		"ledger_receipt": rec.EntryHash,
	})
}

// handleUcanGrantsList lists registered cross-lab UCAN grant chains, folded
// from the grant_issued / grant_revoked ledger events and scoped like tenant
// grants: operator bearer sees all; a lab session sees chains where its lab is
// the grantor or the target; single-lab anonymous sees everything.
func (s *Server) handleUcanGrantsList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "UCAN grants list is GET-only", nil)
		return
	}
	scopeTenant := ""
	if hasNoCredentials(r) {
		if !s.singleTenantStore() {
			WriteAPIError(w, "unauthorized", "multi-lab store: log in or present the operator token to list grants", nil)
			return
		}
	} else {
		t, _, code := s.checkAuth(r)
		if code != http.StatusOK {
			WriteAPIError(w, "unauthorized", "authentication required to list grants", nil)
			return
		}
		scopeTenant = t
	}
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	rows, err := s.ledger.DB().Query(
		`SELECT event_type, payload, timestamp FROM ledger_events
		 WHERE event_type IN ('grant_issued','grant_revoked') ORDER BY id ASC`)
	if err != nil {
		WriteAPIError(w, "internal", "failed to read grants", nil)
		return
	}
	defer rows.Close()
	type grantRow struct {
		RootCID        string   `json:"root_cid"`
		LeafCID        string   `json:"leaf_cid"`
		GrantingTenant string   `json:"granting_tenant"`
		TargetTenant   string   `json:"target_tenant"`
		MaxBudgetUSD   float64  `json:"max_budget_usd"`
		Scopes         []string `json:"scopes"`
		Command        string   `json:"command"`
		IssuedAt       string   `json:"issued_at"`
		Revoked        bool     `json:"revoked"`
		RevokedAt      string   `json:"revoked_at,omitempty"`
		RevokedBy      string   `json:"revoked_by,omitempty"`
		RevokeReason   string   `json:"revoke_reason,omitempty"`
		ViaSession     bool     `json:"via_session,omitempty"`
	}
	byCID := map[string]*grantRow{}
	order := []string{}
	for rows.Next() {
		var evType, payloadStr, ts string
		if rows.Scan(&evType, &payloadStr, &ts) != nil {
			continue
		}
		var p map[string]any
		if json.Unmarshal([]byte(payloadStr), &p) != nil {
			continue
		}
		str := func(k string) string { v, _ := p[k].(string); return v }
		root, leaf := str("root_cid"), str("leaf_cid")
		if evType == "grant_issued" {
			if leaf == "" {
				continue
			}
			scopes := []string{}
			if raw, ok := p["scopes"].([]any); ok {
				for _, v := range raw {
					if sv, ok := v.(string); ok {
						scopes = append(scopes, sv)
					}
				}
			}
			budget, _ := p["max_budget_usd"].(float64)
			byCID[leaf] = &grantRow{
				RootCID: root, LeafCID: leaf, GrantingTenant: str("granting_tenant"),
				TargetTenant: str("target_tenant"), MaxBudgetUSD: budget, Scopes: scopes,
				Command: str("command"), IssuedAt: ts,
			}
			order = append(order, leaf)
			continue
		}
		// grant_revoked: fold by leaf when named, else every leaf under the root.
		mark := func(row *grantRow) {
			if row == nil || row.Revoked {
				return
			}
			row.Revoked = true
			row.RevokedAt = ts
			row.RevokedBy = str("revoked_by")
			row.RevokeReason = str("reason")
			row.ViaSession, _ = p["via_session"].(bool)
		}
		if leaf != "" {
			mark(byCID[leaf])
		} else if root != "" {
			for _, k := range order {
				if byCID[k].RootCID == root {
					mark(byCID[k])
				}
			}
		}
	}
	out := make([]grantRow, 0, len(order))
	for i := len(order) - 1; i >= 0; i-- {
		row := byCID[order[i]]
		if scopeTenant != "" && row.GrantingTenant != scopeTenant && row.TargetTenant != scopeTenant {
			continue
		}
		out = append(out, *row)
		if len(out) >= limit {
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"grants": out, "count": len(out)})
}

// handleTenantGrantIssue records a cross-tenant read grant. Authorization is
// the grantor signature itself, verified inside IssueGrant against the SOURCE
// tenant's CURRENT admin key (rotation-safe; self-signed foreign grantors
// refuse). Bearer-gated at the edge like every other grant writer; the
// signature is the authority, the bearer is the transport gate. Grant IDs are
// content-addressed, so replaying an identical issue is idempotent.
func (s *Server) handleTenantGrantIssue(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "grant issue is POST-only", nil)
		return
	}
	if !s.grantLimiter.allow(clientKey(r)) {
		WriteAPIError(w, "rate_limited", "rate limit exceeded: slow down and retry", nil)
		return
	}
	var req struct {
		SourceTenant     string                     `json:"source_tenant"`
		TargetTenant     string                     `json:"target_tenant"`
		Scopes           []string                   `json:"scopes"`
		ExpiryRFC3339    string                     `json:"expiry"`
		GrantorPubkeyHex string                     `json:"grantor_pubkey_hex"`
		SignatureHex     string                     `json:"signature_hex"`
		Alg              []string                   `json:"alg,omitempty"`
		Kid              string                     `json:"kid,omitempty"`
		MLDSAPubkeyHex   string                     `json:"mldsa_pubkey_hex,omitempty"`
		DualSignature    *kcrypto.SignatureEnvelope `json:"dual_signature,omitempty"`
	}
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid request body: %v", err), nil)
		return
	}
	expiry, err := time.Parse(time.RFC3339, req.ExpiryRFC3339)
	if err != nil {
		WriteAPIError(w, "bad_request", "expiry must be RFC3339", nil)
		return
	}
	var dualOpt []tenants.GrantDual
	if len(req.Alg) > 0 || req.Kid != "" || req.MLDSAPubkeyHex != "" || req.DualSignature != nil {
		dualOpt = []tenants.GrantDual{{
			Alg: req.Alg, Kid: req.Kid, MLDSAPubkeyHex: strings.ToLower(strings.TrimSpace(req.MLDSAPubkeyHex)),
			DualSignature: req.DualSignature,
		}}
	}
	g, err := s.tenantMgr.IssueGrant(req.SourceTenant, req.TargetTenant, req.Scopes, expiry, req.GrantorPubkeyHex, req.SignatureHex, dualOpt...)
	if err != nil {
		WriteAPIError(w, "forbidden", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

// handleTenantGrantRevoke revokes a tenant grant. Authorization: a signature
// over the revoke payload by the grant's SOURCE tenant current admin key —
// only the lab that issued a grant can revoke it. Effective on next check.
func (s *Server) handleTenantGrantRevoke(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "grant revoke is POST-only", nil)
		return
	}
	if !s.grantLimiter.allow(clientKey(r)) {
		WriteAPIError(w, "rate_limited", "rate limit exceeded: slow down and retry", nil)
		return
	}
	var req struct {
		SourceTenant     string                     `json:"source_tenant"`
		GrantID          string                     `json:"grant_id"`
		Reason           string                     `json:"reason"`
		GrantorPubkeyHex string                     `json:"grantor_pubkey_hex"`
		SignatureHex     string                     `json:"signature_hex"`
		Alg              []string                   `json:"alg,omitempty"`
		Kid              string                     `json:"kid,omitempty"`
		MLDSAPubkeyHex   string                     `json:"mldsa_pubkey_hex,omitempty"`
		DualSignature    *kcrypto.SignatureEnvelope `json:"dual_signature,omitempty"`
	}
	if err := decodeStrict(r, &req); err != nil {
		WriteAPIError(w, "bad_request", fmt.Sprintf("invalid request body: %v", err), nil)
		return
	}
	var dualOpt []tenants.GrantDual
	if len(req.Alg) > 0 || req.Kid != "" || req.MLDSAPubkeyHex != "" || req.DualSignature != nil {
		dualOpt = []tenants.GrantDual{{
			Alg: req.Alg, Kid: req.Kid, MLDSAPubkeyHex: strings.ToLower(strings.TrimSpace(req.MLDSAPubkeyHex)),
			DualSignature: req.DualSignature,
		}}
	}
	if err := s.tenantMgr.RevokeGrant(req.SourceTenant, req.GrantID, req.Reason, req.GrantorPubkeyHex, req.SignatureHex, dualOpt...); err != nil {
		WriteAPIError(w, "forbidden", err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "grant_id": req.GrantID})
}

// handleTenantGrantsList lists cross-lab read grants visible to the caller:
// operator bearer sees all; lab session cookie sees grants involving their lab;
// anonymous single-lab sees default lab grants; multi-lab anonymous refuses 401.
func (s *Server) handleTenantGrantsList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "tenant grants list is GET-only", nil)
		return
	}
	scopeTenant := ""
	if hasNoCredentials(r) {
		if !s.singleTenantStore() {
			WriteAPIError(w, "unauthorized", "multi-lab store: log in or present the operator token to list grants", nil)
			return
		}
	} else {
		tenant, ok := s.checkCallerAuth(w, r)
		if !ok {
			return
		}
		scopeTenant = tenant
	}
	grantsList, err := s.tenantMgr.ListGrants(scopeTenant)
	if err != nil {
		WriteAPIError(w, "internal", "failed to list tenant grants: "+err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"grants": grantsList})
}

// grantingTenantFor resolves which lab issued a registered grant chain,
// matching by root CID (whole chain) or leaf CID (exact envelope) — W0.8.
// The scan covers ALL grant_issued events: the old LIMIT 50 made grants
// older than fifty registrations irrevocable while still spendable.
func (s *Server) grantingTenantFor(rootCID, leafCID string) (string, error) {
	rows, err := s.ledger.DB().Query(
		`SELECT payload FROM ledger_events WHERE event_type = 'grant_issued' ORDER BY id DESC`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var payloadStr string
		var rec struct {
			RootCID        string `json:"root_cid"`
			LeafCID        string `json:"leaf_cid"`
			GrantingTenant string `json:"granting_tenant"`
		}
		if err := rows.Scan(&payloadStr); err != nil {
			continue
		}
		if err := json.Unmarshal([]byte(payloadStr), &rec); err != nil {
			continue
		}
		if rootCID != "" && rec.RootCID == rootCID {
			return rec.GrantingTenant, nil
		}
		if leafCID != "" && rec.LeafCID == leafCID {
			return rec.GrantingTenant, nil
		}
	}
	return "", fmt.Errorf("no registered grant matches root %q leaf %q", rootCID, leafCID)
}
