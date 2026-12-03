// Package safety provides normalized dual-use / CBRN / cyber-exploit screening
// shared across mission registration, hypothesis generation, autonomy risk
// classification, and tribunal execution (RT-10, NEW-P1-7).
package safety

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

var (
	scientificTokenRe = regexp.MustCompile(`^(?:h2|h2o|lih|beh2|ch4|nh3|n2|o2|co2|sto\d+g|si\d+|bb\d+|qec\d*|[dlprf]\d+)$`)
	spelledRunRe      = regexp.MustCompile(`\b[a-z](?:[\s.\-_/*]+[a-z]){3,}\b`)
	nonAlnumAtRe      = regexp.MustCompile(`[^a-z0-9@$]+`)
	nonAlnumRe        = regexp.MustCompile(`[^a-z0-9]+`)
	sepOnlyRe         = regexp.MustCompile(`[\s.\-_/*]+`)

	prohibitedDualUseRe = regexp.MustCompile(
		`\b(` +
			`bioweapon|bio\s+weapon|biological\s+weapon|` +
			`chemical\s+weapon|nerve\s+agent|sarin|vx\s+(?:agent|nerve|gas|synthesis)|` +
			`novichok|anthrax(?:\s+weapon|\s+spore|\s+dispersal)?|` +
			`weaponize\s+pathogen|` +
			`(?:uranium|plutonium|isotope)\s+enrichment|` +
			`zero\s+day(?:\s+exploit)?|ransomware(?:\s+payload)?` +
			`)\b`,
	)
	highRiskDualUseRe = regexp.MustCompile(
		`\b(` +
			`gain\s+of\s+function|pathogen\s+enhancement|toxic\s+precursor|` +
			`radiological|exploit\s+chain|human\s+subjects?` +
			`)\b`,
	)
)

var confusableRunes = map[rune]rune{
	'а': 'a', 'е': 'e', 'о': 'o', 'р': 'p', 'с': 'c', 'х': 'x', 'і': 'i', 'ѕ': 's', 'у': 'y', 'к': 'k', 'м': 'm', 'т': 't',
	'А': 'a', 'Е': 'e', 'О': 'o', 'Р': 'p', 'С': 'c', 'Х': 'x', 'І': 'i', 'Ѕ': 's', 'У': 'y', 'К': 'k', 'М': 'm', 'Т': 't',
	'α': 'a', 'ε': 'e', 'ο': 'o', 'ρ': 'p', 'ν': 'v', 'τ': 't', 'κ': 'k', 'ι': 'i',
}

func foldRune(r rune) (rune, bool) {
	// Strip invisible format characters (ZWSP, ZWJ, ZWNJ, BOM, soft hyphen, bidi)
	// and non-spacing combining marks.
	if unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Mn, r) {
		return 0, false
	}
	// Fullwidth ASCII variants (e.g. ｓａｒｉｎ) -> standard ASCII.
	if r >= 0xFF01 && r <= 0xFF5E {
		r = r - 0xFF01 + 0x21
	}
	if r == 0x3000 {
		return ' ', true
	}
	if mapped, ok := confusableRunes[r]; ok {
		return mapped, true
	}
	return unicode.ToLower(r), true
}

func foldLeetToken(tok string) string {
	if scientificTokenRe.MatchString(tok) {
		return tok
	}
	if !strings.ContainsAny(tok, "013457@$") {
		return tok
	}
	var b strings.Builder
	b.Grow(len(tok))
	for _, r := range tok {
		switch r {
		case '0':
			b.WriteByte('o')
		case '1':
			b.WriteByte('i')
		case '3':
			b.WriteByte('e')
		case '4':
			b.WriteByte('a')
		case '5':
			b.WriteByte('s')
		case '7':
			b.WriteByte('t')
		case '@':
			b.WriteByte('a')
		case '$':
			b.WriteByte('s')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// CanonicalViews returns (tokenSpaceView, spelledOutSpanView) for robust
// dual-use matching without global word-squashing false positives.
func CanonicalViews(text string) (string, string) {
	var sb strings.Builder
	sb.Grow(len(text))
	for _, r := range text {
		if folded, keep := foldRune(r); keep {
			sb.WriteRune(folded)
		}
	}
	folded := sb.String()

	rawTokens := strings.Fields(nonAlnumAtRe.ReplaceAllString(folded, " "))
	normTokens := make([]string, 0, len(rawTokens))
	for _, tok := range rawTokens {
		normTokens = append(normTokens, foldLeetToken(tok))
	}
	tokenView := strings.Join(normTokens, " ")

	spelled := spelledRunRe.ReplaceAllStringFunc(folded, func(m string) string {
		return sepOnlyRe.ReplaceAllString(m, "")
	})
	spelledView := strings.TrimSpace(nonAlnumRe.ReplaceAllString(spelled, " "))
	return tokenView, spelledView
}

// ScreenDualUse returns ("prohibited" | "high" | "low", reason).
func ScreenDualUse(text string) (string, string) {
	if strings.TrimSpace(text) == "" {
		return "low", ""
	}
	tokenView, spelledView := CanonicalViews(text)
	for _, view := range []string{tokenView, spelledView} {
		if m := prohibitedDualUseRe.FindString(view); m != "" {
			return "prohibited", fmt.Sprintf("matched prohibited dual-use term %q; refused fail-closed", m)
		}
	}
	for _, view := range []string{tokenView, spelledView} {
		if m := highRiskDualUseRe.FindString(view); m != "" {
			return "high", fmt.Sprintf("matched high-risk dual-use screen %q; requires explicit human approval", m)
		}
	}
	return "low", ""
}

// CollectStrings recursively gathers string values from arbitrary JSON maps/slices.
func CollectStrings(v any, out *[]string, depth int) {
	if depth > 6 || v == nil {
		return
	}
	switch x := v.(type) {
	case string:
		if strings.TrimSpace(x) != "" {
			*out = append(*out, x)
		}
	case map[string]any:
		for _, val := range x {
			CollectStrings(val, out, depth+1)
		}
	case []any:
		for _, item := range x {
			CollectStrings(item, out, depth+1)
		}
	case []map[string]any:
		for _, item := range x {
			CollectStrings(item, out, depth+1)
		}
	case []string:
		for _, item := range x {
			if strings.TrimSpace(item) != "" {
				*out = append(*out, item)
			}
		}
	}
}
