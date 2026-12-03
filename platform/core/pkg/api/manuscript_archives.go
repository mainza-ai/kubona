package api

// Archival bundle exports (RO-Crate 1.1 ZIP, arXiv .tar.gz, Zenodo .zip) and
// revision diffing for manuscripts (Waves P4 & P5: P-18, P-22).

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/prov"
)

func manuscriptArtifactMIME(name string) string {
	low := strings.ToLower(name)
	switch {
	case strings.HasSuffix(low, ".pdf"):
		return "application/pdf"
	case strings.HasSuffix(low, ".html"), strings.HasSuffix(low, ".htm"):
		return "text/html; charset=utf-8"
	case strings.HasSuffix(low, ".md"):
		return "text/markdown; charset=utf-8"
	case strings.HasSuffix(low, ".png"):
		return "image/png"
	case strings.HasSuffix(low, ".svg"):
		return "image/svg+xml"
	case strings.HasSuffix(low, ".csv"):
		return "text/csv; charset=utf-8"
	case strings.HasSuffix(low, ".json"):
		return "application/json; charset=utf-8"
	case strings.HasSuffix(low, ".gz"):
		return "application/gzip"
	case strings.HasSuffix(low, ".tex"), strings.HasSuffix(low, ".bib"),
		strings.HasSuffix(low, ".bbl"), strings.HasSuffix(low, ".qasm"),
		strings.HasSuffix(low, ".log"), strings.HasSuffix(low, ".txt"):
		return "text/plain; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}

func archiveEpochTime(ms *ledger.Manuscript) time.Time {
	if ms != nil && ms.SourceDateEpoch > 0 {
		return time.Unix(ms.SourceDateEpoch, 0).UTC()
	}
	return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
}

func (s *Server) serveROCrateZIP(w http.ResponseWriter, sessionID string, ms *ledger.Manuscript, roCrate, provJSON, credit map[string]any) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	modTime := archiveEpochTime(ms)

	writeZipEntry := func(name string, data []byte) error {
		hdr := &zip.FileHeader{
			Name:     strings.TrimPrefix(name, "/"),
			Method:   zip.Deflate,
			Modified: modTime,
		}
		fw, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		_, err = fw.Write(data)
		return err
	}

	if raw, err := json.MarshalIndent(roCrate, "", "  "); err == nil {
		_ = writeZipEntry("ro-crate-metadata.json", raw)
	}
	if raw, err := json.MarshalIndent(provJSON, "", "  "); err == nil {
		_ = writeZipEntry("prov.json", raw)
	}
	if raw, err := json.MarshalIndent(credit, "", "  "); err == nil {
		_ = writeZipEntry("credit.json", raw)
	}
	names := make([]string, 0, len(ms.Artifacts))
	for _, a := range ms.Artifacts {
		if a.Name != "" {
			names = append(names, a.Name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		raw, _, err := s.ledger.GetManuscriptArtifact(sessionID, ms.ID, name)
		if err != nil {
			continue
		}
		_ = writeZipEntry("artifacts/"+strings.TrimPrefix(name, "/"), raw)
	}
	if err := zw.Close(); err != nil {
		WriteAPIError(w, "internal", "RO-Crate ZIP assembly failed: "+err.Error(), nil)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", ms.ID+"_ro-crate.zip"))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

// serveArxivTarGZ emits a clean arXiv-submittable source tarball containing
// main.tex, sections/*.tex, figures/*, main.bbl (no .bib required when .bbl
// is present, though references.bib is included for transparency), and
// 00README.XXX declaring pdflatex compilation.
func (s *Server) serveArxivTarGZ(w http.ResponseWriter, sessionID string, ms *ledger.Manuscript) {
	if len(ms.Artifacts) == 0 {
		WriteAPIError(w, "build_required", "arXiv tarball export requires a built manuscript (run build first)", nil)
		return
	}
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	modTime := archiveEpochTime(ms)

	writeTar := func(name string, data []byte) error {
		hdr := &tar.Header{
			Name:    strings.TrimPrefix(name, "/"),
			Mode:    0o644,
			Size:    int64(len(data)),
			ModTime: modTime,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}

	_ = writeTar("00README.XXX", []byte("main.tex toplevelfile\n"))
	names := make([]string, 0, len(ms.Artifacts))
	for _, a := range ms.Artifacts {
		if a.Name == "" {
			continue
		}
		// Keep arXiv submission bundle clean: LaTeX sources, main.bbl, and figures only.
		if a.Name == "main.tex" || a.Name == "main.bbl" || a.Name == "references.bib" ||
			strings.HasPrefix(a.Name, "sections/") || strings.HasPrefix(a.Name, "figures/") {
			names = append(names, a.Name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		raw, _, err := s.ledger.GetManuscriptArtifact(sessionID, ms.ID, name)
		if err != nil {
			continue
		}
		_ = writeTar(name, raw)
	}
	_ = tw.Close()
	if err := gw.Close(); err != nil {
		WriteAPIError(w, "internal", "arXiv tarball assembly failed: "+err.Error(), nil)
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", ms.ID+"_arxiv.tar.gz"))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

// buildZenodoMetadata produces a conformant Zenodo deposit metadata object
// (.zenodo.json / Zenodo REST API metadata payload) from manuscript fields.
func buildZenodoMetadata(ms *ledger.Manuscript, track string) map[string]any {
	var authors []string
	if strings.TrimSpace(ms.AuthorsJSON) != "" {
		_ = json.Unmarshal([]byte(ms.AuthorsJSON), &authors)
	}
	ev := parseManuscriptEvidence(ms.EvidenceJSON)
	scholarly, _ := ev["_scholarly"].(map[string]any)
	defaultAff, _ := scholarly["affiliation"].(string)
	license, _ := scholarly["license"].(string)
	if strings.TrimSpace(license) == "" {
		license = "CC-BY-4.0"
	}

	creators := []map[string]any{}
	if sa, ok := ev["_structured_authors"].([]any); ok && len(sa) > 0 {
		for _, item := range sa {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			name, _ := m["name"].(string)
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			c := map[string]any{"name": name}
			if aff, _ := m["affiliation"].(string); strings.TrimSpace(aff) != "" {
				c["affiliation"] = strings.TrimSpace(aff)
			} else if strings.TrimSpace(defaultAff) != "" {
				c["affiliation"] = strings.TrimSpace(defaultAff)
			}
			if orcid, _ := m["orcid"].(string); strings.TrimSpace(orcid) != "" {
				c["orcid"] = strings.TrimSpace(orcid)
			}
			creators = append(creators, c)
		}
	}
	if len(creators) == 0 {
		for _, a := range authors {
			a = strings.TrimSpace(a)
			if a == "" {
				continue
			}
			c := map[string]any{"name": a}
			if strings.TrimSpace(defaultAff) != "" {
				c["affiliation"] = strings.TrimSpace(defaultAff)
			}
			creators = append(creators, c)
		}
	}
	if len(creators) == 0 {
		creators = append(creators, map[string]any{"name": "Kubona Operator"})
	}

	pubDate := time.Now().UTC().Format("2006-01-02")
	if ms.SourceDateEpoch > 0 {
		pubDate = time.Unix(ms.SourceDateEpoch, 0).UTC().Format("2006-01-02")
	}

	return map[string]any{
		"title":            ms.Title,
		"upload_type":      "publication",
		"publication_type": "preprint",
		"publication_date": pubDate,
		"description":      ms.Abstract,
		"access_right":     "open",
		"license":          license,
		"creators":         creators,
		"keywords":         []string{"quantum computing", "reproducible science", "Kubona", track},
		"notes":            fmt.Sprintf("Kubona manuscript %s (content_hash=%s, build_hash=%s, track=%s)", ms.ID, ms.ContentHash, ms.BuildHash, track),
	}
}

func (s *Server) handleManuscriptDepositBundle(w http.ResponseWriter, r *http.Request, sessionID, id string) {
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "deposit bundle is GET-only", nil)
		return
	}
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if errors.Is(err, ledger.ErrManuscriptNotFound) {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	if err != nil {
		WriteAPIError(w, "internal", "manuscript read failed", nil)
		return
	}
	if len(ms.Artifacts) == 0 {
		WriteAPIError(w, "build_required", "deposit bundle requires a built manuscript", nil)
		return
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	modTime := archiveEpochTime(ms)
	writeEntry := func(name string, data []byte) error {
		hdr := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: modTime}
		fw, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		_, err = fw.Write(data)
		return err
	}
	// The deposit track is chosen per request and is not persisted; the
	// manuscript's review track is the closest recorded signal. Empirical is
	// the conservative default for a deposit bundle.
	bundleTrack := "empirical"
	if ev := parseManuscriptEvidence(ms.EvidenceJSON); ev != nil {
		if rt, _ := ev["_review_track"].(string); strings.EqualFold(rt, "formal") || strings.EqualFold(rt, "formal_proof") {
			bundleTrack = "formal"
		}
	}
	zenodoMeta := buildZenodoMetadata(ms, bundleTrack)
	if raw, err := json.MarshalIndent(zenodoMeta, "", "  "); err == nil {
		_ = writeEntry(".zenodo.json", raw)
	}
	names := make([]string, 0, len(ms.Artifacts))
	seen := map[string]bool{".zenodo.json": true}
	for _, a := range ms.Artifacts {
		if a.Name != "" {
			names = append(names, a.Name)
		}
	}
	sort.Strings(names)
	var hasParts []map[string]any
	for _, name := range names {
		raw, _, gerr := s.ledger.GetManuscriptArtifact(sessionID, id, name)
		if gerr != nil {
			continue
		}
		clean := path.Clean(strings.TrimPrefix(name, "/"))
		if seen[clean] {
			continue
		}
		seen[clean] = true
		_ = writeEntry(clean, raw)
		hasParts = append(hasParts, map[string]any{"@id": clean})
	}
	// RT-25: include RO-Crate / PROV-JSON / CRediT manifests in the deposit bundle
	// so the Data Availability statement matches archived filenames verbatim.
	pbBundle := s.buildManuscriptProvBundle(sessionID, ms)
	if !seen["prov.json"] {
		if raw, err := json.MarshalIndent(prov.BuildPROVJSON(pbBundle), "", "  "); err == nil {
			_ = writeEntry("prov.json", raw)
			hasParts = append(hasParts, map[string]any{"@id": "prov.json"})
		}
	}
	if !seen["credit.json"] {
		creditDoc := map[string]any{
			"version":      "credit-v1",
			"contributors": prov.Contributors(pbBundle),
		}
		if raw, err := json.MarshalIndent(creditDoc, "", "  "); err == nil {
			_ = writeEntry("credit.json", raw)
			hasParts = append(hasParts, map[string]any{"@id": "credit.json"})
		}
	}
	if !seen["ro-crate-metadata.json"] {
		roCrate := map[string]any{
			"@context": "https://w3id.org/ro/crate/1.1/context",
			"@graph": append([]map[string]any{
				{
					"@id":        "ro-crate-metadata.json",
					"@type":      "CreativeWork",
					"conformsTo": map[string]any{"@id": "https://w3id.org/ro/crate/1.1"},
					"about":      map[string]any{"@id": "./"},
				},
				{
					"@id":           "./",
					"@type":         "Dataset",
					"name":          ms.Title,
					"description":   ms.Abstract,
					"datePublished": ms.CreatedAt,
					"identifier":    ms.ID,
					"contentHash":   ms.ContentHash,
					"hasPart":       hasParts,
				},
			}, prov.ProvOGraph(pbBundle)...),
		}
		if raw, err := json.MarshalIndent(roCrate, "", "  "); err == nil {
			_ = writeEntry("ro-crate-metadata.json", raw)
		}
	}
	if err := zw.Close(); err != nil {
		WriteAPIError(w, "internal", "deposit bundle ZIP failed: "+err.Error(), nil)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", ms.ID+"_zenodo_deposit.zip"))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

// handleManuscriptDiff computes a section-by-section comparison between two
// manuscripts in the same session: GET .../manuscripts/{id}/diff?against={otherId}.
func (s *Server) handleManuscriptDiff(w http.ResponseWriter, r *http.Request, sessionID, id string) {
	if r.Method != http.MethodGet {
		WriteAPIError(w, "method_not_allowed", "manuscript diff is GET-only", nil)
		return
	}
	againstID := strings.TrimSpace(r.URL.Query().Get("against"))
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if errors.Is(err, ledger.ErrManuscriptNotFound) {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	if err != nil {
		WriteAPIError(w, "internal", "manuscript read failed", nil)
		return
	}
	if againstID == "" {
		ev := parseManuscriptEvidence(ms.EvidenceJSON)
		againstID, _ = ev["_parent_manuscript_id"].(string)
	}
	if againstID == "" {
		WriteAPIError(w, "bad_request", "supply ?against=<manuscript_id> or clone from a parent manuscript", nil)
		return
	}
	base, err := s.ledger.GetManuscript(sessionID, againstID)
	if errors.Is(err, ledger.ErrManuscriptNotFound) {
		WriteAPIError(w, "not_found", "comparison manuscript not found", nil)
		return
	}
	if err != nil {
		WriteAPIError(w, "internal", "comparison manuscript read failed", nil)
		return
	}

	baseSecs := make(map[string]ledger.ManuscriptSection, len(base.Sections))
	for _, s := range base.Sections {
		baseSecs[s.Slug] = s
	}
	curSecs := make(map[string]ledger.ManuscriptSection, len(ms.Sections))
	order := []string{}
	seen := map[string]bool{}
	for _, s := range base.Sections {
		order = append(order, s.Slug)
		seen[s.Slug] = true
	}
	for _, s := range ms.Sections {
		curSecs[s.Slug] = s
		if !seen[s.Slug] {
			order = append(order, s.Slug)
			seen[s.Slug] = true
		}
	}

	diffs := make([]map[string]any, 0, len(order))
	changedCount := 0
	for _, slug := range order {
		b, hasB := baseSecs[slug]
		c, hasC := curSecs[slug]
		status := "unchanged"
		if !hasB && hasC {
			status = "added"
			changedCount++
		} else if hasB && !hasC {
			status = "removed"
			changedCount++
		} else if b.Title != c.Title || b.LaTeX != c.LaTeX {
			status = "modified"
			changedCount++
		}
		diffs = append(diffs, map[string]any{
			"slug":         slug,
			"status":       status,
			"base_title":   b.Title,
			"cur_title":    c.Title,
			"base_chars":   len(b.LaTeX),
			"cur_chars":    len(c.LaTeX),
			"delta_chars":  len(c.LaTeX) - len(b.LaTeX),
			"base_excerpt": clipText(b.LaTeX, 240),
			"cur_excerpt":  clipText(c.LaTeX, 240),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"manuscript_id":    ms.ID,
		"against_id":       base.ID,
		"title_changed":    ms.Title != base.Title,
		"abstract_changed": ms.Abstract != base.Abstract,
		"hash_changed":     ms.ContentHash != base.ContentHash,
		"sections_changed": changedCount,
		"sections":         diffs,
	})
}

func parseManuscriptEvidence(raw string) map[string]any {
	ev := map[string]any{}
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &ev)
	}
	return ev
}
