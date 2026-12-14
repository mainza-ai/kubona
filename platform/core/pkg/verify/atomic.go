package verify

import (
	"regexp"
	"strings"
)

// AtomicClaim represents one decomposed factual sentence extracted from
// manuscript prose beyond raw numeric-regex matching (F-04).
type AtomicClaim struct {
	Index    int    `json:"index"`
	Kind     string `json:"kind"` // "numeric", "comparative", "citation", "assertion"
	Text     string `json:"text"`
	Grounded bool   `json:"grounded"`
	Evidence string `json:"evidence,omitempty"`
}

// AtomicClaimReport summarizes sentence-level factual grounding across prose.
type AtomicClaimReport struct {
	Total       int           `json:"total"`
	Grounded    int           `json:"grounded"`
	Unsupported int           `json:"unsupported"`
	Claims      []AtomicClaim `json:"claims"`
}

var (
	sentenceSplitRE     = regexp.MustCompile(`(?m)(?:[.!?]\s+|\n+)`)
	numericTokenRE      = regexp.MustCompile(`\b\d+(?:\.\d+)?\s*(?:mHa|Ha|%|us|µs|ms|s|qubits?|RU)\b`)
	comparativeRE       = regexp.MustCompile(`(?i)\b(outperform\w*|lower\s+than|higher\s+than|beat\w*|reduces?\s+error|improves?\s+by|achieves?\s+chemical\s+accuracy|proves?)\b`)
	citationTagRE       = regexp.MustCompile(`(?:\\cite[a-zA-Z]*\{[^}]+\}|\[[A-Za-z0-9_.:-]+\])`)
	latexOptBracketRE   = regexp.MustCompile(`\\(?:begin|end)\{[^}]+\}\s*\[[^\]]*\]|\\(?:includegraphics|documentclass|usepackage|caption|section|subsection|subsubsection|paragraph|item|makebox|parbox|raisebox|rule|newcommand|renewcommand|tabularx|longtable|multicolumn)\*?(?:\{[^}]*\})?\s*\[[^\]]*\]|\\\\\s*\[[^\]]*\]`)
	latexStructuralOnly = regexp.MustCompile(`^\s*(?:\\(?:begin|end)\{[^}]+\}(?:\s*\[[^\]]*\])?(?:\{[^}]*\})*|\\(?:centering|toprule|midrule|bottomrule|hline|FloatBarrier|clearpage|newpage|noindent|footnotesize|scriptsize|small|normalsize|label\{[^}]*\}|setlength\{[^}]*\}\{[^}]*\}|renewcommand\{[^}]*\}\{[^}]*\}|vspace\*?\{[^}]*\}|hspace\*?\{[^}]*\})\s*)+$`)
	wordTokenRE         = regexp.MustCompile(`[a-z0-9_.-]{3,}`)
)

func stripLaTeXOptionBrackets(s string) string {
	return latexOptBracketRE.ReplaceAllString(s, " ")
}

func tokenSet(s string) map[string]struct{} {
	out := make(map[string]struct{})
	for _, tok := range wordTokenRE.FindAllString(strings.ToLower(s), -1) {
		out[tok] = struct{}{}
	}
	return out
}

// DecomposeAtomicClaims splits prose into atomic factual statements and checks
// each claim against ledger-grounded fact strings (normalized token overlap +
// numeric token match) so unsupported comparative/causal prose cannot slip past
// numeric-only checks.
func DecomposeAtomicClaims(markdown string, ledgerFacts []string) AtomicClaimReport {
	factTokens := make([]map[string]struct{}, len(ledgerFacts))
	for i, f := range ledgerFacts {
		factTokens[i] = tokenSet(f)
	}

	rawParts := sentenceSplitRE.Split(markdown, -1)
	claims := make([]AtomicClaim, 0)
	groundedCount := 0
	idx := 0
	for _, raw := range rawParts {
		s := strings.TrimSpace(strings.TrimLeft(raw, "#-*0123456789. "))
		if len(s) < 12 {
			continue
		}
		if latexStructuralOnly.MatchString(s) {
			continue
		}
		cleaned := stripLaTeXOptionBrackets(s)
		hasNum := numericTokenRE.MatchString(cleaned)
		hasComp := comparativeRE.MatchString(cleaned)
		hasCite := citationTagRE.MatchString(cleaned)
		if !hasNum && !hasComp && !hasCite {
			continue
		}
		idx++
		kind := "assertion"
		switch {
		case hasNum && hasComp:
			kind = "comparative"
		case hasNum:
			kind = "numeric"
		case hasComp:
			kind = "comparative"
		case hasCite:
			kind = "citation"
		}
		claimToks := tokenSet(s)
		bestScore := 0.0
		bestFact := ""
		for i, ft := range factTokens {
			if len(claimToks) == 0 {
				continue
			}
			hits := 0
			for tok := range claimToks {
				if _, ok := ft[tok]; ok {
					hits++
				}
			}
			score := float64(hits) / float64(len(claimToks))
			if score > bestScore {
				bestScore = score
				bestFact = ledgerFacts[i]
			}
		}
		// Require >= 0.35 token overlap with a ledger fact AND every explicit numeric
		// value present in the sentence to appear in that fact.
		grounded := bestScore >= 0.35
		if grounded && hasNum {
			bestLower := strings.ToLower(bestFact)
			for _, numTok := range numericTokenRE.FindAllString(s, -1) {
				numPart := strings.Fields(numTok)[0]
				if !strings.Contains(bestLower, strings.ToLower(numPart)) {
					grounded = false
					break
				}
			}
		}
		if grounded {
			groundedCount++
		}
		claims = append(claims, AtomicClaim{
			Index:    idx,
			Kind:     kind,
			Text:     s,
			Grounded: grounded,
			Evidence: func() string {
				if grounded {
					return bestFact
				}
				return ""
			}(),
		})
	}
	return AtomicClaimReport{
		Total:       len(claims),
		Grounded:    groundedCount,
		Unsupported: len(claims) - groundedCount,
		Claims:      claims,
	}
}
