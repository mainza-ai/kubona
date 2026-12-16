package api

import (
	"net/http"
	"os"
	"strings"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
)

// ledgerTrustAnchors returns the signer public keys permitted for this
// deployment: explicit env anchors, commissioned server/reviewer/result keys,
// and tenant admin/member public keys from the ledger. Verification fails
// closed against attacker-signed rewritten chains.
func (s *Server) ledgerTrustAnchors() []string {
	var anchors []string
	add := func(v string) {
		v = strings.ToLower(strings.TrimSpace(v))
		if v != "" {
			anchors = append(anchors, v)
		}
	}
	for _, k := range strings.Split(os.Getenv("KUBONA_TRUSTED_PUBKEYS"), ",") {
		add(k)
	}
	if s != nil {
		if len(s.signerPubKey) > 0 {
			add(kcrypto.HexEncode(s.signerPubKey))
		}
		if key, ok := jobs.LoadResultSigningKey(); ok {
			if pubHex, ok := kcrypto.Ed25519PublicKeyHex(key); ok {
				add(pubHex)
			}
		}
		if s.ledger != nil && s.ledger.DB() != nil {
			for _, q := range []string{
				`SELECT admin_pubkey_hex FROM tenants WHERE admin_pubkey_hex != ''`,
				`SELECT pubkey_hex FROM tenant_members WHERE pubkey_hex != ''`,
			} {
				rows, err := s.ledger.DB().Query(q)
				if err != nil {
					continue
				}
				for rows.Next() {
					var k string
					if rows.Scan(&k) == nil {
						add(k)
					}
				}
				rows.Close()
			}
		}
	}
	return anchors
}

// handleLedgerVerify exposes the chain audit as a production read surface.
// An optional session_id scopes it; otherwise every session is verified.
// The response is a report, not a mutation: ok is false when any fault is
// found, so an operator or CI can gate on it.
func (s *Server) handleLedgerVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sessionID := r.URL.Query().Get("session_id")
	faults, err := s.ledger.VerifyChainWithTrust(sessionID, s.ledgerTrustAnchors())
	if err != nil {
		WriteAPIError(w, "ledger_verify_failed", err.Error(), nil)
		return
	}
	// Durable Merkle transparency root over the events in scope; a leaf
	// mismatch is verdict-bearing (ok=false) just like a chain fault.
	transparencyRoot, transparencyLeaves, transparencyErr := s.ledger.VerifyTransparencyLog(sessionID)
	ok := len(faults) == 0 && transparencyErr == nil
	resp := map[string]any{
		"ok":                  ok,
		"session_id":          sessionID,
		"fault_count":         len(faults),
		"faults":              faults,
		"transparency_leaves": transparencyLeaves,
		"transparency_root":   transparencyRoot,
	}
	if transparencyErr != nil {
		resp["transparency_error"] = transparencyErr.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}
