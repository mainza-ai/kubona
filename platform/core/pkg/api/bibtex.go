package api

// E-08: BibTeX import/export for the session bibliography. The previous
// store was JSON-only, so a researcher could not move references in or out.

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var bibEntryRe = regexp.MustCompile(`(?s)@([A-Za-z]+)\s*\{\s*([^,\s]+)\s*,([^@]*)\}`)
var bibFieldRe = regexp.MustCompile(`(?s)([A-Za-z][A-Za-z0-9_-]*)\s*=\s*(\{(?:[^{}]|\{[^{}]*\})*\}|"[^"]*"|[^,\n]+)`)

func stripBibBraces(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && ((v[0] == '{' && v[len(v)-1] == '}') || (v[0] == '"' && v[len(v)-1] == '"')) {
		v = v[1 : len(v)-1]
	}
	// Unwrap one level of nested braces around the whole value, then flatten
	// simple brace groups like {H2} used for capitalization.
	for len(v) >= 2 && v[0] == '{' && v[len(v)-1] == '}' {
		v = v[1 : len(v)-1]
	}
	v = strings.ReplaceAll(v, "{", "")
	v = strings.ReplaceAll(v, "}", "")
	return strings.TrimSpace(strings.Join(strings.Fields(v), " "))
}

func parseBibTeX(raw string) ([]BibliographyEntry, error) {
	matches := bibEntryRe.FindAllStringSubmatch(raw, -1)
	if len(matches) == 0 {
		return nil, fmt.Errorf("no BibTeX entries found")
	}
	out := make([]BibliographyEntry, 0, len(matches))
	for _, m := range matches {
		kind := strings.ToLower(m[1])
		key := strings.TrimSpace(m[2])
		fields := map[string]string{}
		for _, fm := range bibFieldRe.FindAllStringSubmatch(m[3], -1) {
			fields[strings.ToLower(fm[1])] = stripBibBraces(fm[2])
		}
		title := fields["title"]
		if title == "" {
			continue
		}
		year := fields["year"]
		pubYear := 0
		if y := strings.TrimSpace(year); y != "" {
			fmt.Sscanf(y, "%d", &pubYear)
		}
		entry := BibliographyEntry{
			ID:              key,
			Title:           title,
			Authors:         strings.ReplaceAll(fields["author"], " and ", "; "),
			PublicationYear: pubYear,
			Year:            year,
			DOI:             fields["doi"],
			URL:             fields["url"],
			Source:          "bibtex:" + kind,
			Abstract:        fields["abstract"],
			Notes:           fields["note"],
		}
		if entry.ID == "" {
			entry.ID = entry.DOI
		}
		if fields["keywords"] != "" {
			for _, tag := range strings.Split(fields["keywords"], ",") {
				if tag = strings.TrimSpace(tag); tag != "" {
					entry.Tags = append(entry.Tags, tag)
				}
			}
		}
		out = append(out, entry)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("BibTeX entries carried no title")
	}
	return out, nil
}

var bibKeySanitizeRE = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

func bibEscape(v string) string {
	r := strings.NewReplacer(
		"{", "",
		"}", "",
		"\u2009", " ",
		"\u200a", " ",
		"\u202f", " ",
		"\u00a0", " ",
		"\u2018", "'",
		"\u2019", "'",
		"\u201c", "\"",
		"\u201d", "\"",
	)
	return strings.TrimSpace(r.Replace(v))
}

func bibKey(raw string) string {
	k := strings.Trim(bibKeySanitizeRE.ReplaceAllString(strings.TrimSpace(raw), "_"), "_")
	if k == "" {
		return "entry"
	}
	return k
}

func formatBibTeX(entries []BibliographyEntry) string {
	sorted := make([]BibliographyEntry, len(entries))
	copy(sorted, entries)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	var b strings.Builder
	for _, e := range sorted {
		kind := "article"
		if strings.HasPrefix(e.Source, "bibtex:") {
			if k := strings.TrimPrefix(e.Source, "bibtex:"); k != "" {
				kind = k
			}
		}
		key := bibKey(e.ID)
		if strings.TrimSpace(e.ID) == "" && strings.TrimSpace(e.DOI) != "" {
			key = bibKey(e.DOI)
		}
		fmt.Fprintf(&b, "@%s{%s,\n", kind, key)
		fmt.Fprintf(&b, "  title = {%s},\n", bibEscape(e.Title))
		if e.Authors != "" {
			fmt.Fprintf(&b, "  author = {%s},\n", bibEscape(strings.ReplaceAll(e.Authors, "; ", " and ")))
		}
		if e.Year != "" {
			fmt.Fprintf(&b, "  year = {%s},\n", bibEscape(e.Year))
		} else if e.PublicationYear > 0 {
			fmt.Fprintf(&b, "  year = {%d},\n", e.PublicationYear)
		}
		if e.DOI != "" {
			fmt.Fprintf(&b, "  doi = {%s},\n", bibEscape(e.DOI))
		}
		if e.URL != "" {
			fmt.Fprintf(&b, "  url = {%s},\n", bibEscape(e.URL))
		}
		if e.Abstract != "" {
			fmt.Fprintf(&b, "  abstract = {%s},\n", bibEscape(e.Abstract))
		}
		if len(e.Tags) > 0 {
			fmt.Fprintf(&b, "  keywords = {%s},\n", bibEscape(strings.Join(e.Tags, ", ")))
		}
		b.WriteString("}\n\n")
	}
	return strings.TrimSpace(b.String())
}

// bibliographyCitations maps saved entries onto manuscript citations so the
// composed references.bib includes them without the caller re-typing them.
func bibliographyCitations(entries []BibliographyEntry) []manuscriptCiteIn {
	out := make([]manuscriptCiteIn, 0, len(entries))
	for _, e := range entries {
		key := strings.TrimSpace(e.ID)
		if key == "" {
			key = strings.TrimSpace(e.DOI)
		}
		if key == "" || e.Title == "" {
			continue
		}
		year := e.Year
		if year == "" && e.PublicationYear > 0 {
			year = fmt.Sprintf("%d", e.PublicationYear)
		}
		out = append(out, manuscriptCiteIn{
			Key:      key,
			Title:    e.Title,
			Authors:  e.Authors,
			Year:     year,
			DOI:      e.DOI,
			SourceID: e.ID,
		})
	}
	return out
}
