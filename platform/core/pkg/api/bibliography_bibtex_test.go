package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const sampleBib = `@article{smith2024,
  title = {Quantum Advantage in {H2} Simulations},
  author = {Smith, Alice and Doe, Bob},
  year = {2024},
  doi = {10.1000/xyz123},
  journal = {Quantum},
  keywords = {vqe, h2}
}

@misc{lee2023,
  title = {Error Mitigation Review},
  author = {Lee, Carol},
  year = {2023},
  url = {https://example.org/paper}
}
`

func TestBibliographyBibTeXImportExportRoundTrip(t *testing.T) {
	srv, cleanup := setupTestServer(t)
	defer cleanup()
	sid := createLensTestSession(t, srv, 100.0)

	body, _ := json.Marshal(map[string]any{"bibtex": sampleBib})
	req := httptest.NewRequest(http.MethodPost, "/api/sessions/"+sid+"/bibliography", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("import = %d %s", w.Code, w.Body.String())
	}
	var imported struct {
		Imported int `json:"imported"`
		Count    int `json:"count"`
	}
	_ = json.NewDecoder(w.Body).Decode(&imported)
	if imported.Imported != 2 || imported.Count != 2 {
		t.Fatalf("import counts = %+v", imported)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/sessions/"+sid+"/bibliography?format=bibtex", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w = httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("export = %d %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("export content-type = %q", ct)
	}
	out := w.Body.String()
	for _, want := range []string{
		"@article{smith2024", "@misc{lee2023",
		"doi = {10.1000/xyz123}",
		"author = {Smith, Alice and Doe, Bob}",
		"title = {Quantum Advantage in H2 Simulations}",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("export missing %q:\n%s", want, out)
		}
	}
}

func TestBibliographyPatchUpdatesEntry(t *testing.T) {
	srv, cleanup := setupTestServer(t)
	defer cleanup()
	sid := createLensTestSession(t, srv, 100.0)

	post := func(method string, payload map[string]any) {
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest(method, "/api/sessions/"+sid+"/bibliography", bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer test-token")
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", method, w.Code, w.Body.String())
		}
	}
	post(http.MethodPost, map[string]any{"id": "k1", "title": "Original", "doi": "10.1/a"})
	post(http.MethodPatch, map[string]any{"id": "k1", "title": "Revised", "doi": "10.1/a"})

	req := httptest.NewRequest(http.MethodGet, "/api/sessions/"+sid+"/bibliography", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	var resp struct {
		Entries []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"entries"`
	}
	_ = json.NewDecoder(w.Body).Decode(&resp)
	if len(resp.Entries) != 1 || resp.Entries[0].Title != "Revised" {
		t.Fatalf("patch did not replace entry: %+v", resp.Entries)
	}
}
