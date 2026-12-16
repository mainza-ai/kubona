package api

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

// archiveFixture builds a real ledger with one built manuscript (artifacts
// installed) plus a parent revision, and returns a Server bound to it.
func archiveFixture(t *testing.T) (*Server, string, string) {
	t.Helper()
	l, err := ledger.OpenLedger(filepath.Join(t.TempDir(), "archives.db"))
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })

	srv := &Server{ledger: l}
	base := &ledger.Manuscript{
		ID:          "ms_base",
		SessionID:   "sess-archive",
		Title:       "Measured specimen",
		Abstract:    "First draft abstract.",
		State:       ledger.ManuscriptStateBuilt,
		ContentHash: "hash-base",
		BuildHash:   "build-base",
		AuthorsJSON: `["Ada Lovelace"]`,
		Sections: []ledger.ManuscriptSection{
			{Slug: "results", Title: "Results", LaTeX: `\section{Results} first`, Position: 0},
			{Slug: "obsolete", Title: "Obsolete", LaTeX: `\section{Obsolete}`, Position: 1},
		},
	}
	if err := l.CreateManuscript(base); err != nil {
		t.Fatalf("create base: %v", err)
	}
	cur := &ledger.Manuscript{
		ID:          "ms_cur",
		SessionID:   "sess-archive",
		Title:       "Measured specimen (revised)",
		Abstract:    "First draft abstract.",
		State:       ledger.ManuscriptStateBuilt,
		ContentHash: "hash-cur",
		BuildHash:   "build-cur",
		AuthorsJSON: `["Ada Lovelace"]`,
		EvidenceJSON: `{"_review_track":"formal","_parent_manuscript_id":"ms_base",
			"_scholarly":{"license":"MIT","affiliation":"Analytical Engine Lab"},
			"_structured_authors":[{"name":"Ada Lovelace","affiliation":"Analytical Engine","orcid":"0000-0002-1825-0097"}]}`,
		SourceDateEpoch: 1700000000,
		Sections: []ledger.ManuscriptSection{
			{Slug: "results", Title: "Results", LaTeX: `\section{Results} second, longer text`, Position: 0},
			{Slug: "methods", Title: "Methods", LaTeX: `\section{Methods}`, Position: 1},
		},
	}
	if err := l.CreateManuscript(cur); err != nil {
		t.Fatalf("create current: %v", err)
	}
	arts := map[string][]byte{
		"main.tex":       []byte(`\documentclass{article}\begin{document}measured\end{document}`),
		"main.bbl":       []byte(`\bibitem{K1} Reference`),
		"build.log":      []byte("Output written on main.pdf"),
		"paper.html":     []byte("<h1>Measured</h1>"),
		".zenodo.json":   []byte(`{"title":"staged"}`),
		"figures/a.png":  []byte("\x89PNG\r\n\x1a\n"),
		"sections/r.tex": []byte(`\section{Results}`),
	}
	if err := l.ReplaceManuscriptArtifacts("sess-archive", "ms_cur", "build-cur", arts); err != nil {
		t.Fatalf("install artifacts: %v", err)
	}
	// P0.11: release archives require ACCEPT review, clean verification, and a valid Ed25519 signoff.
	if err := l.SetManuscriptReviewState("sess-archive", "ms_cur", `{"recommendation":"ACCEPT"}`); err != nil {
		t.Fatalf("set review: %v", err)
	}
	if err := l.SetManuscriptVerification("sess-archive", "ms_cur", `{"summary":{"status":"verified","blocking":0}}`); err != nil {
		t.Fatalf("set verification: %v", err)
	}
	pub, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	expiry := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	sig := kcrypto.Ed25519Sign(priv, canonicalManuscriptSignoffPayload("sess-archive", "ms_cur", "hash-cur", expiry))
	if err := l.SetManuscriptSignoff("sess-archive", "ms_cur", ledger.ManuscriptSignoff{
		SignerPubKey: hex.EncodeToString(pub),
		Signature:    hex.EncodeToString(sig),
		ContentHash:  "hash-cur",
		Expiry:       expiry,
	}); err != nil {
		t.Fatalf("set signoff: %v", err)
	}
	return srv, "sess-archive", "ms_cur"
}

func TestBuildZenodoMetadataUsesStructuredAuthorsAndLicense(t *testing.T) {
	srv, sessionID, id := archiveFixture(t)
	ms, err := srv.ledger.GetManuscript(sessionID, id)
	if err != nil {
		t.Fatalf("get manuscript: %v", err)
	}
	meta := buildZenodoMetadata(ms, "formal")
	if meta["license"] != "MIT" {
		t.Fatalf("license = %v, want MIT", meta["license"])
	}
	if meta["publication_date"] != "2023-11-14" {
		t.Fatalf("publication_date = %v, want epoch date", meta["publication_date"])
	}
	if meta["publication_type"] != "preprint" || meta["upload_type"] != "publication" {
		t.Fatalf("types = %v/%v", meta["upload_type"], meta["publication_type"])
	}
	creators, _ := meta["creators"].([]map[string]any)
	if len(creators) != 1 || creators[0]["name"] != "Ada Lovelace" {
		t.Fatalf("creators = %#v", creators)
	}
	if creators[0]["affiliation"] != "Analytical Engine" || creators[0]["orcid"] != "0000-0002-1825-0097" {
		t.Fatalf("structured author metadata lost: %#v", creators[0])
	}
	notes, _ := meta["notes"].(string)
	if !strings.Contains(notes, "track=formal") {
		t.Fatalf("notes missing track: %q", notes)
	}

	// No structured authors and no scholarly block: named authors carry the
	// default licence and there is no fabricated affiliation.
	legacy := &ledger.Manuscript{ID: "ms_legacy", Title: "Legacy", AuthorsJSON: `["Grace Hopper",""]`}
	meta2 := buildZenodoMetadata(legacy, "empirical")
	if meta2["license"] != "CC-BY-4.0" {
		t.Fatalf("default license = %v", meta2["license"])
	}
	creators2, _ := meta2["creators"].([]map[string]any)
	if len(creators2) != 1 || creators2[0]["name"] != "Grace Hopper" {
		t.Fatalf("legacy creators = %#v", creators2)
	}
	if _, hasAff := creators2[0]["affiliation"]; hasAff {
		t.Fatalf("legacy creator gained an affiliation: %#v", creators2[0])
	}

	// Nothing recorded at all still yields one auditable creator.
	meta3 := buildZenodoMetadata(&ledger.Manuscript{ID: "ms_empty"}, "empirical")
	creators3, _ := meta3["creators"].([]map[string]any)
	if len(creators3) != 1 || creators3[0]["name"] != "Kubona Operator" {
		t.Fatalf("fallback creators = %#v", creators3)
	}
}

func TestServeROCrateZIPBundlesInstalledArtifacts(t *testing.T) {
	srv, sessionID, id := archiveFixture(t)
	ms, err := srv.ledger.GetManuscript(sessionID, id)
	if err != nil {
		t.Fatalf("get manuscript: %v", err)
	}
	rec := httptest.NewRecorder()
	srv.serveROCrateZIP(rec, sessionID, ms, map[string]any{"@context": "https://w3id.org/ro/crate/1.1/context"}, map[string]any{"@graph": []any{}}, map[string]any{"roles": []string{"writing"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatalf("zip open: %v", err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
		if !strings.HasPrefix(f.Name, "artifacts/") && !strings.HasSuffix(f.Name, ".json") {
			t.Fatalf("unexpected ro-crate entry %q", f.Name)
		}
	}
	for _, want := range []string{"ro-crate-metadata.json", "prov.json", "credit.json", "artifacts/main.tex", "artifacts/figures/a.png"} {
		if !names[want] {
			t.Fatalf("ro-crate missing %q: %v", want, names)
		}
	}
}

func TestServeArxivTarGZKeepsSubmissionSourcesOnly(t *testing.T) {
	srv, sessionID, id := archiveFixture(t)
	ms, err := srv.ledger.GetManuscript(sessionID, id)
	if err != nil {
		t.Fatalf("get manuscript: %v", err)
	}
	rec := httptest.NewRecorder()
	srv.serveArxivTarGZ(rec, sessionID, ms)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/gzip" {
		t.Fatalf("content-type = %q", ct)
	}
	gz, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip open: %v", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	names := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar next: %v", err)
		}
		names[hdr.Name] = true
	}
	if !names["00README.XXX"] || !names["main.tex"] || !names["main.bbl"] ||
		!names["figures/a.png"] || !names["sections/r.tex"] {
		t.Fatalf("arxiv bundle missing submission sources: %v", names)
	}
	for _, excluded := range []string{"build.log", "paper.html", ".zenodo.json"} {
		if names[excluded] {
			t.Fatalf("arxiv bundle leaked %q", excluded)
		}
	}
}

func TestServeArxivTarGZIncludesRootLogoAndExcludesMainPDF(t *testing.T) {
	srv, sessionID, id := archiveFixture(t)
	arts := map[string][]byte{
		"main.tex":               []byte(`\documentclass{article}\begin{document}\includegraphics{milimo_kubona_logo.png}\end{document}`),
		"main.bbl":               []byte(`\bibitem{K1} Reference`),
		"main.pdf":               []byte("%PDF-1.4\n"),
		"milimo_kubona_logo.png": []byte("\x89PNG\r\n\x1a\nlogo"),
		"custom.sty":             []byte("% custom style\n"),
		"figures/a.png":          []byte("\x89PNG\r\n\x1a\n"),
		"sections/r.tex":         []byte(`\section{Results}`),
	}
	if err := srv.ledger.ReplaceManuscriptArtifacts(sessionID, id, "build-cur", arts); err != nil {
		t.Fatalf("save extra artifacts: %v", err)
	}
	ms, err := srv.ledger.GetManuscript(sessionID, id)
	if err != nil {
		t.Fatalf("get manuscript: %v", err)
	}
	rec := httptest.NewRecorder()
	srv.serveArxivTarGZ(rec, sessionID, ms)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	gz, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip open: %v", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	names := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar next: %v", err)
		}
		names[hdr.Name] = true
	}
	if !names["milimo_kubona_logo.png"] || !names["custom.sty"] {
		t.Fatalf("arxiv bundle missing root TeX assets: %v", names)
	}
	if names["main.pdf"] {
		t.Fatalf("arxiv source bundle must not include main.pdf: %v", names)
	}
}

func TestHandleManuscriptDepositBundleDeduplicatesZenodoMetadata(t *testing.T) {
	srv, sessionID, id := archiveFixture(t)
	req := httptest.NewRequest(http.MethodGet, "/api/sessions/"+sessionID+"/manuscripts/"+id+"/deposit/bundle.zip", nil)
	rec := httptest.NewRecorder()
	srv.handleManuscriptDepositBundle(rec, req, sessionID, id)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatalf("zip open: %v", err)
	}
	seen := map[string]int{}
	for _, f := range zr.File {
		seen[f.Name]++
	}
	if seen[".zenodo.json"] != 1 {
		t.Fatalf(".zenodo.json entries = %d, want exactly 1 (%v)", seen[".zenodo.json"], seen)
	}
	if seen["main.tex"] != 1 || seen["figures/a.png"] != 1 {
		t.Fatalf("artifact entries missing: %v", seen)
	}
	raw, err := zr.Open(".zenodo.json")
	if err == nil {
		body, _ := io.ReadAll(raw)
		_ = raw.Close()
		var meta map[string]any
		if jerr := json.Unmarshal(body, &meta); jerr != nil {
			t.Fatalf(".zenodo.json is not JSON: %v", jerr)
		}
		if meta["title"] != "Measured specimen (revised)" {
			t.Fatalf(".zenodo.json title = %v (staged artifact must be regenerated, not copied)", meta["title"])
		}
	}

	// Non-GET is refused rather than silently serving bytes.
	rec2 := httptest.NewRecorder()
	srv.handleManuscriptDepositBundle(rec2, httptest.NewRequest(http.MethodPost, "/", nil), sessionID, id)
	if rec2.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status = %d, want 405", rec2.Code)
	}
}

func TestHandleManuscriptDiffLabelsAddedModifiedRemoved(t *testing.T) {
	srv, sessionID, id := archiveFixture(t)
	// Default comparison follows the recorded parent.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/?against=", nil)
	srv.handleManuscriptDiff(rec, req, sessionID, id)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		AgainstID       string           `json:"against_id"`
		TitleChanged    bool             `json:"title_changed"`
		AbstractChanged bool             `json:"abstract_changed"`
		HashChanged     bool             `json:"hash_changed"`
		SectionsChanged int              `json:"sections_changed"`
		Sections        []map[string]any `json:"sections"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode diff: %v", err)
	}
	if out.AgainstID != "ms_base" {
		t.Fatalf("against_id = %q, want parent", out.AgainstID)
	}
	if !out.TitleChanged || out.AbstractChanged || !out.HashChanged {
		t.Fatalf("change flags = title:%v abstract:%v hash:%v", out.TitleChanged, out.AbstractChanged, out.HashChanged)
	}
	statuses := map[string]string{}
	for _, sec := range out.Sections {
		slug, _ := sec["slug"].(string)
		status, _ := sec["status"].(string)
		statuses[slug] = status
	}
	if statuses["obsolete"] != "removed" || statuses["methods"] != "added" || statuses["results"] != "modified" {
		t.Fatalf("section statuses = %v", statuses)
	}

	// A manuscript with no parent requires an explicit comparison target.
	rec2 := httptest.NewRecorder()
	srv.handleManuscriptDiff(rec2, httptest.NewRequest(http.MethodGet, "/", nil), sessionID, "ms_base")
	if rec2.Code != http.StatusBadRequest {
		t.Fatalf("parentless diff status = %d, want 400", rec2.Code)
	}
}
