package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func TestManuscriptArtifactMIME(t *testing.T) {
	cases := map[string]string{
		"main.pdf":       "application/pdf",
		"paper.html":     "text/html; charset=utf-8",
		"paper.md":       "text/markdown; charset=utf-8",
		"figures/a.png":  "image/png",
		"figures/a.svg":  "image/svg+xml",
		"jobs.csv":       "text/csv; charset=utf-8",
		"result.json":    "application/json; charset=utf-8",
		"counts.json.gz": "application/gzip",
		"main.tex":       "text/plain; charset=utf-8",
		"main.bib":       "text/plain; charset=utf-8",
		"circuit.qasm":   "text/plain; charset=utf-8",
		"unknown.bin":    "application/octet-stream",
	}
	for name, want := range cases {
		if got := manuscriptArtifactMIME(name); got != want {
			t.Fatalf("mime %q = %q, want %q", name, got, want)
		}
	}
}

func TestArchiveEpochTime(t *testing.T) {
	ms := &ledger.Manuscript{SourceDateEpoch: 1700000000}
	if got := archiveEpochTime(ms); !got.Equal(time.Unix(1700000000, 0).UTC()) {
		t.Fatalf("epoch = %v", got)
	}
	if got := archiveEpochTime(nil); !got.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("fallback epoch = %v", got)
	}
}

func TestServeROCrateZIPEmptyArtifacts(t *testing.T) {
	srv := &Server{}
	rec := httptest.NewRecorder()
	srv.serveROCrateZIP(rec, "sess", &ledger.Manuscript{ID: "ms-archive"}, map[string]any{"@context": "https://w3id.org/ro/crate/1.1/context"}, map[string]any{}, map[string]any{})
	if rec.Code != http.StatusOK {
		t.Fatalf("ro-crate zip status = %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/zip" {
		t.Fatalf("content-type = %q", ct)
	}
	if rec.Body.Len() < 100 {
		t.Fatalf("zip body too small: %d", rec.Body.Len())
	}
}

func TestServeArxivTarGZRequiresBuild(t *testing.T) {
	srv := &Server{}
	rec := httptest.NewRecorder()
	srv.serveArxivTarGZ(rec, "sess", &ledger.Manuscript{ID: "ms-archive"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("arxiv tar status = %d: %s", rec.Code, rec.Body.String())
	}
}
