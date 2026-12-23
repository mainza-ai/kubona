package api_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

// F-05 regression: explicit operator bearer must win for operator-gated
// settings writes even when the browser also holds a lab session cookie, and
// /api/access must advertise the exact backend write capability.
func TestLLMSettingsOperatorBearerPrecedenceAndAccessCapability(t *testing.T) {
	srv, cleanup := setupTestServer(t)
	defer cleanup()
	h := srv.Handler()

	pub, priv, _ := kcrypto.GenerateEd25519Key()
	pubHex := hex.EncodeToString(pub)
	authTestSetup(t, srv, pubHex)
	nonce, _ := authChallenge(t, srv)
	w, cookie := authLogin(t, srv, "lab-auth", pubHex, priv, nonce)
	if w.Code != http.StatusOK || cookie == "" {
		t.Fatalf("login: %d %s", w.Code, w.Body.String())
	}
	withCookie := func(req *http.Request) *http.Request {
		req.AddCookie(&http.Cookie{Name: "kubona_session", Value: cookie})
		return req
	}
	access := func(req *http.Request) (int, map[string]any) {
		req = withCookie(req)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body
	}

	// Lab-session-only access must report settings writes unavailable.
	code, body := access(httptest.NewRequest(http.MethodGet, "/api/access", nil))
	if code != http.StatusOK || body["settings_write_allowed"] != false {
		t.Fatalf("lab session access capability wrong: %d %v", code, body)
	}

	// Lab-session-only settings PUT is refused with 403.
	getReq := withCookie(httptest.NewRequest(http.MethodGet, "/api/llm/settings", nil))
	getW := httptest.NewRecorder()
	h.ServeHTTP(getW, getReq)
	var snap map[string]any
	if getW.Code != http.StatusOK || json.Unmarshal(getW.Body.Bytes(), &snap) != nil {
		t.Fatalf("settings GET: %d %s", getW.Code, getW.Body.String())
	}
	snap["temperature"] = 0.31
	raw, _ := json.Marshal(snap)
	putReq := withCookie(httptest.NewRequest(http.MethodPut, "/api/llm/settings", bytes.NewReader(raw)))
	putReq.Header.Set("Content-Type", "application/json")
	putW := httptest.NewRecorder()
	h.ServeHTTP(putW, putReq)
	if putW.Code != http.StatusForbidden {
		t.Fatalf("lab-session-only settings PUT must 403, got %d: %s", putW.Code, putW.Body.String())
	}

	// Invalid explicit bearer with a valid cookie must fail closed (401), not
	// silently fall back to the lab session.
	badReq := withCookie(httptest.NewRequest(http.MethodPut, "/api/llm/settings", bytes.NewReader(raw)))
	badReq.Header.Set("Content-Type", "application/json")
	badReq.Header.Set("Authorization", "Bearer wrong-token")
	badW := httptest.NewRecorder()
	h.ServeHTTP(badW, badReq)
	if badW.Code != http.StatusUnauthorized {
		t.Fatalf("invalid explicit bearer must 401 despite cookie, got %d: %s", badW.Code, badW.Body.String())
	}

	// Explicit valid operator bearer + lab cookie succeeds.
	okReq := withCookie(httptest.NewRequest(http.MethodPut, "/api/llm/settings", bytes.NewReader(raw)))
	okReq.Header.Set("Content-Type", "application/json")
	okReq.Header.Set("Authorization", "Bearer test-token")
	okW := httptest.NewRecorder()
	h.ServeHTTP(okW, okReq)
	if okW.Code != http.StatusOK {
		t.Fatalf("operator bearer + cookie settings PUT must 200, got %d: %s", okW.Code, okW.Body.String())
	}
	// Access now reports write capability for operator bearer + cookie.
	okAccessReq := httptest.NewRequest(http.MethodGet, "/api/access", nil)
	okAccessReq = withCookie(okAccessReq)
	okAccessReq.Header.Set("Authorization", "Bearer test-token")
	okAccessW := httptest.NewRecorder()
	h.ServeHTTP(okAccessW, okAccessReq)
	var capability map[string]any
	if okAccessW.Code != http.StatusOK || json.Unmarshal(okAccessW.Body.Bytes(), &capability) != nil || capability["settings_write_allowed"] != true {
		t.Fatalf("operator access capability wrong: %d %s", okAccessW.Code, okAccessW.Body.String())
	}
}
