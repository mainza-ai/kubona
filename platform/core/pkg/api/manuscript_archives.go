package api

// Archival bundle exports (RO-Crate 1.2 ZIP, arXiv .tar.gz, Zenodo .zip) and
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
	modTime := archiveEpochTime(ms)
	files := map[string][]byte{}
	rawRC, err := json.MarshalIndent(roCrate, "", "  ")
	if err != nil {
		WriteAPIError(w, "internal", "RO-Crate metadata marshal failed: "+err.Error(), nil)
		return
	}
	files["ro-crate-metadata.json"] = rawRC
	rawProv, err := json.MarshalIndent(provJSON, "", "  ")
	if err != nil {
		WriteAPIError(w, "internal", "PROV-JSON marshal failed: "+err.Error(), nil)
		return
	}
	files["prov.json"] = rawProv
	rawCred, err := json.MarshalIndent(credit, "", "  ")
	if err != nil {
		WriteAPIError(w, "internal", "CRediT marshal failed: "+err.Error(), nil)
		return
	}
	files["credit.json"] = rawCred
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
			WriteAPIError(w, "internal", fmt.Sprintf("RO-Crate artifact read failed (%s): %v", name, err), nil)
			return
		}
		files["artifacts/"+strings.TrimPrefix(name, "/")] = raw
	}
	if err := s.signArchiveFiles(files); err != nil {
		WriteAPIError(w, "internal", "RO-Crate archival signing failed: "+err.Error(), nil)
		return
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	names = make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		hdr := &zip.FileHeader{Name: strings.TrimPrefix(name, "/"), Method: zip.Deflate, Modified: modTime}
		fw, err := zw.CreateHeader(hdr)
		if err != nil {
			WriteAPIError(w, "internal", fmt.Sprintf("RO-Crate ZIP write failed (%s): %v", name, err), nil)
			return
		}
		if _, err := fw.Write(files[name]); err != nil {
			WriteAPIError(w, "internal", fmt.Sprintf("RO-Crate ZIP write failed (%s): %v", name, err), nil)
			return
		}
	}
	if err := zw.Close(); err != nil {
		WriteAPIError(w, "internal", "RO-Crate ZIP assembly failed: "+err.Error(), nil)
		return
	}
	s.setFAIRSignpostingHeaders(w, sessionID, ms)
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

	if err := writeTar("00README.XXX", []byte("main.tex toplevelfile\n")); err != nil {
		WriteAPIError(w, "internal", "arXiv tarball write failed (00README.XXX): "+err.Error(), nil)
		return
	}
	names := make([]string, 0, len(ms.Artifacts))
	for _, a := range ms.Artifacts {
		if a.Name == "" {
			continue
		}
		// Keep arXiv submission bundle clean and self-contained: LaTeX sources,
		// main.bbl, figures/*, plus root-level TeX assets (brand logo PNG/JPG,
		// custom .cls/.sty/.bst) referenced by main.tex — never main.pdf or logs.
		lower := strings.ToLower(a.Name)
		isRootTexAsset := !strings.Contains(a.Name, "/") &&
			(strings.HasSuffix(lower, ".png") ||
				strings.HasSuffix(lower, ".jpg") ||
				strings.HasSuffix(lower, ".jpeg") ||
				strings.HasSuffix(lower, ".cls") ||
				strings.HasSuffix(lower, ".sty") ||
				strings.HasSuffix(lower, ".bst"))
		if a.Name == "main.tex" || a.Name == "main.bbl" || a.Name == "references.bib" ||
			strings.HasPrefix(a.Name, "sections/") || strings.HasPrefix(a.Name, "figures/") ||
			isRootTexAsset {
			names = append(names, a.Name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		raw, _, err := s.ledger.GetManuscriptArtifact(sessionID, ms.ID, name)
		if err != nil {
			WriteAPIError(w, "internal", fmt.Sprintf("arXiv artifact read failed (%s): %v", name, err), nil)
			return
		}
		if err := writeTar(name, raw); err != nil {
			WriteAPIError(w, "internal", fmt.Sprintf("arXiv tarball write failed (%s): %v", name, err), nil)
			return
		}
	}
	if err := tw.Close(); err != nil {
		WriteAPIError(w, "internal", "arXiv tar close failed: "+err.Error(), nil)
		return
	}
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

	related := []map[string]any{}
	for _, cite := range ms.Citations {
		doi := normalizeCitationDOI(cite.DOI)
		identifier := ""
		if doi != "" {
			identifier = "https://doi.org/" + doi
		} else if arxiv := extractCitationArxivID(cite.SourceID, cite.Key); arxiv != "" {
			identifier = "https://arxiv.org/abs/" + arxiv
		}
		if identifier != "" {
			related = append(related, map[string]any{"relation": "cites", "identifier": identifier})
		}
	}
	return map[string]any{
		"title":               ms.Title,
		"upload_type":         "publication",
		"publication_type":    "preprint",
		"publication_date":    pubDate,
		"description":         ms.Abstract,
		"access_right":        "open",
		"license":             license,
		"creators":            creators,
		"keywords":            []string{"quantum computing", "reproducible science", "Kubona", track},
		"related_identifiers": related,
		"notes":               fmt.Sprintf("Kubona manuscript %s (content_hash=%s, build_hash=%s, track=%s)", ms.ID, ms.ContentHash, ms.BuildHash, track),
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
	bundleTrack := inferManuscriptTrack(ms)
	// P0.11 / M-P0-5: deposit bundle GET enforces the exact same publication gate
	// (valid non-expired Ed25519 signoff, dual-use check, review + verification-v1,
	// build artifacts, completeness) as POST /deposit staging.
	if !s.requirePublicationGate(w, sessionID, ms, bundleTrack, "deposit bundle") {
		return
	}
	modTime := archiveEpochTime(ms)
	files := map[string][]byte{}
	writeEntry := func(name string, data []byte) error {
		files[name] = data
		return nil
	}
	zenodoMeta := buildZenodoMetadata(ms, bundleTrack)
	zRaw, err := json.MarshalIndent(zenodoMeta, "", "  ")
	if err != nil {
		WriteAPIError(w, "internal", "zenodo metadata marshal failed: "+err.Error(), nil)
		return
	}
	if err := writeEntry(".zenodo.json", zRaw); err != nil {
		WriteAPIError(w, "internal", "deposit bundle write failed (.zenodo.json): "+err.Error(), nil)
		return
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
			WriteAPIError(w, "internal", fmt.Sprintf("deposit bundle artifact read failed (%s): %v", name, gerr), nil)
			return
		}
		clean := path.Clean(strings.TrimPrefix(name, "/"))
		if seen[clean] {
			continue
		}
		seen[clean] = true
		if err := writeEntry(clean, raw); err != nil {
			WriteAPIError(w, "internal", fmt.Sprintf("deposit bundle write failed (%s): %v", clean, err), nil)
			return
		}
		hasParts = append(hasParts, map[string]any{"@id": clean})
	}
	// RT-25: include RO-Crate / PROV-JSON / CRediT manifests in the deposit bundle
	// so the Data Availability statement matches archived filenames verbatim.
	pbBundle := s.buildManuscriptProvBundle(sessionID, ms)
	if !seen["prov.json"] {
		raw, err := json.MarshalIndent(prov.BuildPROVJSON(pbBundle), "", "  ")
		if err != nil {
			WriteAPIError(w, "internal", "PROV-JSON marshal failed: "+err.Error(), nil)
			return
		}
		if err := writeEntry("prov.json", raw); err != nil {
			WriteAPIError(w, "internal", "deposit bundle write failed (prov.json): "+err.Error(), nil)
			return
		}
		hasParts = append(hasParts, map[string]any{"@id": "prov.json"})
	}
	if !seen["credit.json"] {
		creditDoc := map[string]any{
			"version":      "credit-v1",
			"contributors": prov.Contributors(pbBundle),
		}
		raw, err := json.MarshalIndent(creditDoc, "", "  ")
		if err != nil {
			WriteAPIError(w, "internal", "CRediT marshal failed: "+err.Error(), nil)
			return
		}
		if err := writeEntry("credit.json", raw); err != nil {
			WriteAPIError(w, "internal", "deposit bundle write failed (credit.json): "+err.Error(), nil)
			return
		}
		hasParts = append(hasParts, map[string]any{"@id": "credit.json"})
	}
	if !seen["ro-crate-metadata.json"] {
		authorRefs, authorNodes := rocrateAuthorGraph(pbBundle)
		root := map[string]any{
			"@id":           "./",
			"@type":         "Dataset",
			"name":          ms.Title,
			"description":   ms.Abstract,
			"datePublished": ms.CreatedAt,
			"identifier":    ms.ID,
			"cite-as":       "urn:kubona:manuscript:" + ms.ID,
			"contentHash":   ms.ContentHash,
			"license":       manuscriptLicense(ms),
			"author":        authorRefs,
			"hasPart":       hasParts,
		}
		baseGraph := []map[string]any{
			{
				"@id":        "ro-crate-metadata.json",
				"@type":      "CreativeWork",
				"conformsTo": map[string]any{"@id": ROCRateProfile1_2},
				"about":      map[string]any{"@id": "./"},
			},
			root,
		}
		baseGraph = append(baseGraph, authorNodes...)
		roCrate := map[string]any{
			"@context": []any{
				ROCRateContext1_2,
				map[string]any{"prov": "http://www.w3.org/ns/prov#", "kubona": "https://kubona.ai/ns#"},
			},
			"@graph": append(baseGraph, prov.ProvOGraph(pbBundle)...),
		}
		raw, err := json.MarshalIndent(roCrate, "", "  ")
		if err != nil {
			WriteAPIError(w, "internal", "RO-Crate marshal failed: "+err.Error(), nil)
			return
		}
		if err := writeEntry("ro-crate-metadata.json", raw); err != nil {
			WriteAPIError(w, "internal", "deposit bundle write failed (ro-crate-metadata.json): "+err.Error(), nil)
			return
		}
	}
	if err := s.signArchiveFiles(files); err != nil {
		WriteAPIError(w, "internal", "deposit bundle archival signing failed: "+err.Error(), nil)
		return
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	entryNames := make([]string, 0, len(files))
	for name := range files {
		entryNames = append(entryNames, name)
	}
	sort.Strings(entryNames)
	for _, name := range entryNames {
		hdr := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: modTime}
		fw, err := zw.CreateHeader(hdr)
		if err != nil {
			WriteAPIError(w, "internal", "deposit bundle ZIP failed: "+err.Error(), nil)
			return
		}
		if _, err := fw.Write(files[name]); err != nil {
			WriteAPIError(w, "internal", "deposit bundle ZIP failed: "+err.Error(), nil)
			return
		}
	}
	if err := zw.Close(); err != nil {
		WriteAPIError(w, "internal", "deposit bundle ZIP failed: "+err.Error(), nil)
		return
	}
	s.setFAIRSignpostingHeaders(w, sessionID, ms)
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
			"unified_diff": computeUnifiedDiff(b.LaTeX, c.LaTeX, 120),
		})
	}
	baseCites := map[string]string{}
	for _, c := range base.Citations {
		baseCites[c.Key] = c.Title
	}
	curCites := map[string]string{}
	for _, c := range ms.Citations {
		curCites[c.Key] = c.Title
	}
	citationsAdded := make([]string, 0)
	citationsRemoved := make([]string, 0)
	for k := range curCites {
		if _, ok := baseCites[k]; !ok {
			citationsAdded = append(citationsAdded, k)
		}
	}
	for k := range baseCites {
		if _, ok := curCites[k]; !ok {
			citationsRemoved = append(citationsRemoved, k)
		}
	}
	sort.Strings(citationsAdded)
	sort.Strings(citationsRemoved)
	out := map[string]any{
		"manuscript_id":     ms.ID,
		"against_id":        base.ID,
		"title_changed":     ms.Title != base.Title,
		"abstract_changed":  ms.Abstract != base.Abstract,
		"hash_changed":      ms.ContentHash != base.ContentHash,
		"sections_changed":  changedCount,
		"sections":          diffs,
		"citations_added":   citationsAdded,
		"citations_removed": citationsRemoved,
	}
	if ms.Title != base.Title {
		out["title_diff"] = map[string]string{"base": base.Title, "current": ms.Title}
	}
	if ms.Abstract != base.Abstract {
		out["abstract_diff"] = computeUnifiedDiff(base.Abstract, ms.Abstract, 60)
	}
	writeJSON(w, http.StatusOK, out)
}

// computeUnifiedDiff renders a unified diff with real @@ hunks and three
// lines of context. The old implementation emitted a single stream of
// +/- lines with no hunk header and chopped the first 300 input lines, so a
// change at line 450 of a 500-line section was invisible.
func computeUnifiedDiff(baseText, curText string, maxLines int) string {
	if baseText == curText {
		return ""
	}
	a := strings.Split(strings.ReplaceAll(baseText, "\r\n", "\n"), "\n")
	b := strings.Split(strings.ReplaceAll(curText, "\r\n", "\n"), "\n")
	if len(a) == 1 && a[0] == "" {
		a = nil
	}
	if len(b) == 1 && b[0] == "" {
		b = nil
	}
	const maxSeq = 2000
	truncatedInput := false
	if len(a) > maxSeq {
		a = a[:maxSeq]
		truncatedInput = true
	}
	if len(b) > maxSeq {
		b = b[:maxSeq]
		truncatedInput = true
	}
	m, n := len(a), len(b)
	dp := make([][]int32, m+1)
	for i := range dp {
		dp[i] = make([]int32, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	type op struct {
		kind byte // ' ', '-', '+'
		text string
		i, j int
	}
	ops := make([]op, 0, m+n)
	i, j := 0, 0
	for i < m || j < n {
		switch {
		case i < m && j < n && a[i] == b[j]:
			ops = append(ops, op{' ', a[i], i, j})
			i++
			j++
		case j < n && (i == m || dp[i][j+1] >= dp[i+1][j]):
			ops = append(ops, op{'+', b[j], i, j})
			j++
		default:
			ops = append(ops, op{'-', a[i], i, j})
			i++
		}
	}

	// Group changes within 2*context equal lines into one hunk.
	const context = 3
	changeIdx := make([]int, 0)
	for k, o := range ops {
		if o.kind != ' ' {
			changeIdx = append(changeIdx, k)
		}
	}
	if len(changeIdx) == 0 {
		return ""
	}
	var out strings.Builder
	lineBudget := maxLines
	if lineBudget <= 0 {
		lineBudget = 100000
	}
	written := 0
	for idx := 0; idx < len(changeIdx); {
		first := changeIdx[idx]
		last := first
		next := idx + 1
		for next < len(changeIdx) && changeIdx[next]-last <= 2*context {
			last = changeIdx[next]
			next++
		}
		start := first - context
		if start < 0 {
			start = 0
		}
		end := last + context + 1
		if end > len(ops) {
			end = len(ops)
		}
		// 1-based starts and counts for each side.
		aStart, bStart := 1, 1
		if start > 0 {
			aStart = ops[start-1].i + 2
			bStart = ops[start-1].j + 2
		}
		aCount, bCount := 0, 0
		for _, o := range ops[start:end] {
			if o.kind != '+' {
				aCount++
			}
			if o.kind != '-' {
				bCount++
			}
		}
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", aStart, aCount, bStart, bCount)
		written++
		for _, o := range ops[start:end] {
			if written >= lineBudget {
				out.WriteString("... (diff truncated)\n")
				return out.String()
			}
			out.WriteByte(o.kind)
			out.WriteString(o.text)
			out.WriteByte('\n')
			written++
		}
		idx = next
	}
	if truncatedInput {
		out.WriteString("... (input truncated at 2000 lines)\n")
	}
	return strings.TrimSuffix(out.String(), "\n")
}

func parseManuscriptEvidence(raw string) map[string]any {
	ev := map[string]any{}
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &ev)
	}
	return ev
}
