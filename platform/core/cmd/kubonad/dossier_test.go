package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRunDossierFetchesSignedJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sessions/s1/frontier-dossier" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"schema_version":1,"signed":true}`))
	}))
	defer srv.Close()
	if code := runDossier([]string{"--session", "s1", "--api", srv.URL, "--token", "tok"}); code != 0 {
		t.Fatalf("runDossier = %d", code)
	}
}
