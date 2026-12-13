package publish

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestZenodoPublishWithMockServer(t *testing.T) {
	t.Setenv("KUBONA_PUBLISH_ENABLE", "1")
	t.Setenv("KUBONA_AIR_GAPPED", "")
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/depositions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": 42, "links": map[string]string{"publish": "http://" + r.Host + "/api/depositions/42/actions/publish"},
				"metadata": map[string]any{"prereserve_doi": map[string]any{"doi": "10.5281/zenodo.42"}},
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/files"):
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/actions/publish"):
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 42, "doi": "10.5281/zenodo.42"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := &ZenodoClient{BaseURL: srv.URL, Token: "tok", Client: srv.Client()}
	res, err := client.Publish(Request{
		Title: "Measured H2", Description: "measured only", ContentHash: "abc123",
		Files: map[string][]byte{"main.pdf": []byte("%PDF"), "paper.html": []byte("<html>")},
	})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if res.DOI != "10.5281/zenodo.42" || res.RecordID != "42" || res.Files != 2 {
		t.Fatalf("result = %+v", res)
	}
	for _, want := range []string{"POST /api/depositions", "POST /api/depositions/42/files", "POST /api/depositions/42/actions/publish"} {
		found := false
		for _, c := range calls {
			if c == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing call %q in %v", want, calls)
		}
	}
}

func TestPublishGates(t *testing.T) {
	client := &ZenodoClient{BaseURL: "http://unused", Token: "tok"}
	t.Setenv("KUBONA_PUBLISH_ENABLE", "")
	if _, err := client.Publish(Request{ContentHash: "x"}); err != ErrDisabled {
		t.Fatalf("disabled = %v", err)
	}
	t.Setenv("KUBONA_PUBLISH_ENABLE", "1")
	t.Setenv("KUBONA_AIR_GAPPED", "1")
	if _, err := client.Publish(Request{ContentHash: "x"}); err != ErrAirGapped {
		t.Fatalf("air-gap = %v", err)
	}
	t.Setenv("KUBONA_AIR_GAPPED", "")
	if _, err := client.Publish(Request{}); err != ErrNoSignoff {
		t.Fatalf("signoff = %v", err)
	}
	client.Token = ""
	if _, err := client.Publish(Request{ContentHash: "x"}); err != ErrNoCredentials {
		t.Fatalf("credentials = %v", err)
	}
}

func TestArxivBundleIsDeterministicAndRejectsTraversal(t *testing.T) {
	first, hash1, err := BuildArxivBundle(map[string][]byte{"main.tex": []byte("\\documentclass{article}"), "fig.png": []byte("png")})
	if err != nil {
		t.Fatalf("bundle: %v", err)
	}
	_, hash2, err := BuildArxivBundle(map[string][]byte{"fig.png": []byte("png"), "main.tex": []byte("\\documentclass{article}")})
	if err != nil || hash1 != hash2 {
		t.Fatalf("bundle must be deterministic: %s vs %s (%v)", hash1, hash2, err)
	}
	if len(first) == 0 || len(hash1) != 64 {
		t.Fatalf("bad bundle bytes/hash: %d %s", len(first), hash1)
	}
	if _, _, err := BuildArxivBundle(map[string][]byte{"../escape.tex": []byte("x")}); err == nil {
		t.Fatal("path traversal must refuse")
	}
}
