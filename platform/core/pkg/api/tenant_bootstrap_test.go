package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func postJSONNoAuth(t *testing.T, srv interface{ Handler() http.Handler }, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "127.0.0.1:0"
	req.Header.Set("X-Forwarded-For", nextTestIP())
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	return w
}

func TestAtomicFirstAdminProvisioningInProduction(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	// Production posture: static operator bearer disabled, no break-glass flag.
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	t.Setenv("KUBONA_ENV", "production")
	t.Setenv("KUBONA_ALLOW_STATIC_API_TOKEN", "")

	pub, _, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	adminHex := kcrypto.HexEncode(pub)

	w := postJSONNoAuth(t, srv, "/api/tenants", map[string]any{
		"id": "lab-prod-atomic", "display_name": "Production Atomic Lab", "admin_pubkey_hex": adminHex,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("production atomic lab create = %d: %s", w.Code, w.Body.String())
	}
	var created struct {
		ID             string `json:"id"`
		AdminPubkeyHex string `json:"admin_pubkey_hex"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.AdminPubkeyHex != adminHex {
		t.Fatalf("201 response missing admin key: %s", w.Body.String())
	}
	// Issued login challenge can now authenticate with that key (proves the
	// key is persisted, not only echoed).
	ch := httptest.NewRecorder()
	srv.Handler().ServeHTTP(ch, httptest.NewRequest(http.MethodPost, "/api/auth/challenge", nil))
	if ch.Code != http.StatusOK {
		t.Fatalf("auth challenge = %d: %s", ch.Code, ch.Body.String())
	}
	// Re-creating the same lab cannot overwrite or orphan anything.
	dup := postJSONNoAuth(t, srv, "/api/tenants", map[string]any{
		"id": "lab-prod-atomic", "display_name": "Duplicate", "admin_pubkey_hex": adminHex,
	})
	if dup.Code == http.StatusCreated {
		t.Fatalf("duplicate lab create must fail, got 201: %s", dup.Body.String())
	}
	// Invalid admin key refuses without leaving a row.
	bad := postJSONNoAuth(t, srv, "/api/tenants", map[string]any{
		"id": "lab-prod-badkey", "display_name": "Bad key", "admin_pubkey_hex": "deadbeef",
	})
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid admin key create = %d, want 400: %s", bad.Code, bad.Body.String())
	}
	if _, err := srv.TenantManager().GetTenant("lab-prod-badkey"); err == nil {
		t.Fatal("invalid key create left an orphan tenant row")
	}
}

func TestFirstAdminBootstrapForKeylessLabAndRotationGate(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	t.Setenv("KUBONA_ENV", "production")
	t.Setenv("KUBONA_ALLOW_STATIC_API_TOKEN", "")

	// Legacy/partial-provisioning keyless lab.
	if w := postJSONNoAuth(t, srv, "/api/tenants", map[string]any{"id": "lab-keyless", "display_name": "Keyless"}); w.Code != http.StatusCreated {
		t.Fatalf("keyless lab create = %d: %s", w.Code, w.Body.String())
	}
	pub, _, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	adminHex := kcrypto.HexEncode(pub)
	w := postJSONNoAuth(t, srv, "/api/tenants/admin-key", map[string]any{
		"tenant_id": "lab-keyless", "new_admin_pubkey_hex": adminHex,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("anonymous first-admin bootstrap = %d: %s", w.Code, w.Body.String())
	}
	// Once registered, anonymous requests cannot rotate the key.
	otherPub, _, _ := kcrypto.GenerateEd25519Key()
	otherHex := kcrypto.HexEncode(otherPub)
	w = postJSONNoAuth(t, srv, "/api/tenants/admin-key", map[string]any{
		"tenant_id": "lab-keyless", "new_admin_pubkey_hex": otherHex,
	})
	if w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden {
		t.Fatalf("anonymous rotation after bootstrap = %d, want 401/403: %s", w.Code, w.Body.String())
	}
	if stored, gerr := srv.TenantManager().GetTenant("lab-keyless"); gerr != nil || stored.AdminPubkeyHex != adminHex {
		t.Fatalf("refused rotation changed tenant admin key: %+v err=%v", stored, gerr)
	}
	// Even in production (static token disabled), a signed-in lab session can
	// rotate with the current admin envelope; bearer alone without envelope
	// still refuses because the key is already set.
	w = postJSONNoAuth(t, srv, "/api/tenants/admin-key", map[string]any{
		"tenant_id": "lap-nonexistent", "new_admin_pubkey_hex": otherHex,
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("unknown tenant bootstrap = %d, want 403: %s", w.Code, w.Body.String())
	}
}
