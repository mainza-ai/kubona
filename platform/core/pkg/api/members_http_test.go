package api_test

// E-01 acceptance: owner/admin manage members; a viewer reads but cannot
// write; a researcher can write but cannot change the ceiling; revoking a
// member invalidates the live session.

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"net/http"
	"net/http/httptest"
	"testing"
)

func doRaw(t *testing.T, h http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func loginMember(t *testing.T, srv interface{ Handler() http.Handler }, tenant, pubHex string, priv kcrypto.Ed25519PrivateKey) (*http.Cookie, map[string]any) {
	t.Helper()
	h := srv.Handler()
	ch := doRaw(t, h, http.MethodPost, "/api/auth/challenge", "", nil)
	var chal struct {
		Nonce string `json:"nonce"`
	}
	if err := json.Unmarshal(ch.Body.Bytes(), &chal); err != nil || chal.Nonce == "" {
		t.Fatalf("challenge: %s", ch.Body.String())
	}
	msg := "kubona-auth/v1 login " + chal.Nonce
	res := doRaw(t, h, http.MethodPost, "/api/auth/login", "", map[string]any{
		"tenant_id": tenant, "pubkey_hex": pubHex, "nonce": chal.Nonce,
		"signature_hex": hex.EncodeToString(kcrypto.Ed25519Sign(priv, []byte(msg))),
	})
	if res.Code != http.StatusOK {
		t.Fatalf("login: %d %s", res.Code, res.Body.String())
	}
	var out map[string]any
	_ = json.Unmarshal(res.Body.Bytes(), &out)
	for _, c := range res.Result().Cookies() {
		if c.Name == "kubona_session" {
			return c, out
		}
	}
	t.Fatalf("login returned no session cookie: %s", res.Body.String())
	return nil, nil
}

func sendWithCookie(h http.Handler, method, path string, cookie *http.Cookie, body any) *httptest.ResponseRecorder {
	var reader *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestLabMembersRolesAndRevocation(t *testing.T) {
	srv, cleanup := setupManuscriptServer(t, nil)
	defer cleanup()
	sid := createSession(t, srv, "default")

	viewerPub, viewerPriv, _ := kcrypto.GenerateEd25519Key()
	resPub, resPriv, _ := kcrypto.GenerateEd25519Key()
	viewerHex := hex.EncodeToString(viewerPub)
	resHex := hex.EncodeToString(resPub)

	add := func(pub, role string) string {
		w := doJSON(t, srv, http.MethodPost, "/api/lab-members", "op-token", map[string]any{
			"tenant_id": "default", "pubkey_hex": pub, "role": role,
		})
		if w.Code != http.StatusCreated {
			t.Fatalf("add %s: %d %s", role, w.Code, w.Body.String())
		}
		var out struct {
			Member struct {
				ID string `json:"member_id"`
			} `json:"member"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out.Member.ID
	}
	viewerID := add(viewerHex, "viewer")
	add(resHex, "researcher")

	viewerCookie, viewerLogin := loginMember(t, srv, "default", viewerHex, viewerPriv)
	if viewerLogin["role"] != "viewer" {
		t.Fatalf("viewer login role = %v", viewerLogin["role"])
	}
	if read := sendWithCookie(srv.Handler(), http.MethodGet, "/api/sessions/"+sid, viewerCookie, nil); read.Code != http.StatusOK {
		t.Fatalf("viewer read = %d: %s", read.Code, read.Body.String())
	}
	write := sendWithCookie(srv.Handler(), http.MethodPost, "/api/sessions/"+sid+"/missions", viewerCookie, map[string]any{
		"mission": map[string]any{"mission_id": "mis_viewer", "session_id": sid, "objective": "x", "domain": "experiment"},
	})
	if write.Code != http.StatusForbidden {
		t.Fatalf("viewer write = %d, want 403: %s", write.Code, write.Body.String())
	}

	resCookie, _ := loginMember(t, srv, "default", resHex, resPriv)
	okWrite := sendWithCookie(srv.Handler(), http.MethodPost, "/api/sessions/"+sid+"/missions", resCookie, map[string]any{
		"mission": map[string]any{"mission_id": "mis_res", "session_id": sid, "objective": "x", "domain": "experiment"},
	})
	if okWrite.Code != http.StatusOK && okWrite.Code != http.StatusCreated {
		t.Fatalf("researcher write = %d: %s", okWrite.Code, okWrite.Body.String())
	}
	ceiling := sendWithCookie(srv.Handler(), http.MethodPost, "/api/tenants/ceiling", resCookie, map[string]any{
		"tenant_id": "default", "spend_ceiling_usd": 999,
	})
	if ceiling.Code != http.StatusForbidden {
		t.Fatalf("researcher ceiling = %d, want 403: %s", ceiling.Code, ceiling.Body.String())
	}

	if w := doJSON(t, srv, http.MethodDelete, "/api/lab-members", "op-token", map[string]any{
		"tenant_id": "default", "member_id": viewerID,
	}); w.Code != http.StatusOK {
		t.Fatalf("revoke: %d %s", w.Code, w.Body.String())
	}
	who := sendWithCookie(srv.Handler(), http.MethodGet, "/api/auth/whoami", viewerCookie, nil)
	var state map[string]any
	_ = json.Unmarshal(who.Body.Bytes(), &state)
	if auth, _ := state["authenticated"].(bool); auth {
		t.Fatalf("revoked member session still authenticates: %s", who.Body.String())
	}
}
