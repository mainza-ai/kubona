package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestStaticAPITokenRequiresProductionBreakGlass(t *testing.T) {
	s := &Server{}
	req := func(token string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/api/ledger/verify", nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		return r
	}
	t.Setenv("KUBONA_API_TOKEN", "op-token")
	t.Setenv("KUBONA_ENV", "production")
	t.Setenv("KUBONA_ALLOW_STATIC_API_TOKEN", "")
	if _, _, code := s.checkAuth(req("op-token")); code != http.StatusForbidden {
		t.Fatalf("production static token without break-glass must be refused (403), got %d", code)
	}
	t.Setenv("KUBONA_ALLOW_STATIC_API_TOKEN", "true")
	if _, _, code := s.checkAuth(req("op-token")); code != http.StatusForbidden {
		t.Fatalf("break-glass flag must require exact 1, got %d", code)
	}
	t.Setenv("KUBONA_ALLOW_STATIC_API_TOKEN", "1")
	if _, _, code := s.checkAuth(req("op-token")); code != http.StatusOK {
		t.Fatalf("explicit production break-glass must allow valid token, got %d", code)
	}
	t.Setenv("KUBONA_ENV", "development")
	t.Setenv("KUBONA_ALLOW_STATIC_API_TOKEN", "")
	if _, _, code := s.checkAuth(req("op-token")); code != http.StatusOK {
		t.Fatalf("development static token remains allowed, got %d", code)
	}
	// A2A static token path is gated too.
	t.Setenv("KUBONA_ENV", "production")
	a2a := s.requireA2AAuth(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	r := httptest.NewRequest(http.MethodPost, "/api/a2a", nil)
	r.Header.Set("X-Kubona-A2A-Token", "op-token")
	w := httptest.NewRecorder()
	a2a(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("A2A static token without break-glass must be refused (403), got %d (%s)", w.Code, w.Body.String())
	}
	t.Setenv("KUBONA_ALLOW_STATIC_API_TOKEN", "1")
	w = httptest.NewRecorder()
	a2a(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("A2A static token with break-glass must pass, got %d (%s)", w.Code, w.Body.String())
	}
}
