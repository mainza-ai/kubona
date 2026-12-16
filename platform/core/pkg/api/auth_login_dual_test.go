package api_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func TestAuthLoginDualSignatureAndRetrofit(t *testing.T) {
	srv, cleanup := setupTestServer(t)
	defer cleanup()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubHex := hex.EncodeToString(pub)
	authTestSetup(t, srv, pubHex)
	mlPriv, err := kcrypto.DeriveMLDSA65FromEd25519Seed(priv.Seed())
	if err != nil {
		t.Fatal(err)
	}
	mlPubHex := strings.ToLower(hex.EncodeToString(mlPriv.PublicKey().Bytes()))
	kid := "ed25519:" + pubHex[:16]
	post := func(nonce string, fields map[string]any) *httptest.ResponseRecorder {
		sig := ed25519.Sign(priv, []byte("kubona-auth/v1 login "+nonce))
		body := map[string]any{
			"tenant_id": "lab-auth", "pubkey_hex": pubHex, "nonce": nonce,
			"signature_hex": hex.EncodeToString(sig),
		}
		for k, v := range fields {
			body[k] = v
		}
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", bytes.NewReader(raw))
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		return w
	}
	// Valid dual login: both signatures verify over the exact challenge message.
	nonce, _ := authChallenge(t, srv)
	msg := []byte("kubona-auth/v1 login " + nonce)
	dual, err := kcrypto.SignDual("kubona:auth-login-v1:"+mlPubHex, msg, kid, priv, mlPriv)
	if err != nil {
		t.Fatal(err)
	}
	w := post(nonce, map[string]any{
		"alg": []string{kcrypto.AlgEd25519, kcrypto.AlgMLDSA65}, "kid": kid,
		"mldsa_pubkey_hex": mlPubHex, "dual_signature": dual,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("dual login = %d: %s", w.Code, w.Body.String())
	}
	// Tampered dual signature refuses.
	nonce, _ = authChallenge(t, srv)
	badDual := *dual
	badSigs := map[string]string{}
	for k, v := range dual.Sigs {
		badSigs[k] = v
	}
	badSigs[kcrypto.AlgMLDSA65] = "AAAA" + badSigs[kcrypto.AlgMLDSA65]
	badDual.Sigs = badSigs
	w = post(nonce, map[string]any{
		"alg": []string{kcrypto.AlgEd25519, kcrypto.AlgMLDSA65}, "kid": kid,
		"mldsa_pubkey_hex": mlPubHex, "dual_signature": &badDual,
	})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("tampered dual login = %d, want 401", w.Code)
	}
	// Incomplete dual metadata refuses (no silent downgrade to Ed25519-only).
	nonce, _ = authChallenge(t, srv)
	w = post(nonce, map[string]any{"alg": []string{kcrypto.AlgEd25519, kcrypto.AlgMLDSA65}, "kid": kid})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("incomplete dual login = %d, want 401", w.Code)
	}
	// Legacy Ed25519-only login remains accepted.
	nonce, _ = authChallenge(t, srv)
	if w := post(nonce, nil); w.Code != http.StatusOK {
		t.Fatalf("legacy login = %d: %s", w.Code, w.Body.String())
	}
}
