package secret

// Secret-shape screening, one shared implementation. Used before memory
// retention (B10) and available to the cloud-LLM / ledger edges (S9): a value
// that looks like a credential is never written or echoed verbatim.

import (
	"regexp"
	"sort"
	"strings"
)

type pattern struct {
	kind string
	re   *regexp.Regexp
}

var patterns = []pattern{
	{"private_key", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIV` + `ATE KEY-----[\s\S]*?-----END [A-Z ]*PRIV` + `ATE KEY-----`)},
	{"age_secret_key", regexp.MustCompile(`AGE-SECRET-KEY-1[A-Z0-9]{40,}`)},
	{"jwt", regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`)},
	{"openai_key", regexp.MustCompile(`sk-[A-Za-z0-9_-]{16,}`)},
	{"gemini_key", regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`)},
	{"huggingface_token", regexp.MustCompile(`hf_[A-Za-z0-9]{20,}`)},
	{"vault_token", regexp.MustCompile(`hvs\.[A-Za-z0-9_-]{20,}`)},
	{"github_token", regexp.MustCompile(`(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{22,})`)},
	{"aws_access_key", regexp.MustCompile(`AKIA[0-9A-Z]{16}`)},
	{"slack_token", regexp.MustCompile(`xox[baprs]-[A-Za-z0-9-]{10,}`)},
	{"generic_token", regexp.MustCompile(`\b(?:pk|tok|api|key)-[A-Za-z0-9_-]{10,}\b`)},
	{"bearer_token", regexp.MustCompile(`(?i)\b(?:Bearer|Basic)\s+[A-Za-z0-9._+/=-]{8,}`)},
	// Assignment shapes: match both bare keys (api_key=...) and underscore-
	// prefixed env vars (OPENAI_API_KEY=..., KUBONA_API_TOKEN=...,
	// KUBONA_REVIEWER_PRIVKEY_HEX=..., AWS_SECRET_ACCESS_KEY=...).
	{"credential_assignment", regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9_-])([A-Za-z0-9_-]*(?:api[_-]?key|api[_-]?token|access[_-]?token|refresh[_-]?token|client[_-]?secret|secret[_-]?key|secret[_-]?access[_-]?key|privkey[_-]?hex|password|passwd|secret))\s*[:=]\s*("[^"]{6,}"|'[^']{6,}'|[^\s,;]{6,})`)},
}

var piiAndInternalPatterns = []pattern{
	{"email", regexp.MustCompile(`\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b`)},
	{"uuid", regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)},
	{"internal_id", regexp.MustCompile(`\b(?:sess|ten|lab|mis|qec|alp|plan)_[A-Za-z0-9_-]{5,}\b`)},
	{"local_path", regexp.MustCompile(`(?:/Users/|/home/|/var/|/tmp/|/etc/|[A-Za-z]:\\)[^\s"']+`)},
}

var multiSpaceRe = regexp.MustCompile(`\s{2,}`)

// Detect reports the first secret shape found in text.
func Detect(text string) (kind string, found bool) {
	for _, p := range patterns {
		if p.re.MatchString(text) {
			return p.kind, true
		}
	}
	return "", false
}

// Redact replaces every recognised secret with a visible marker and returns
// the kinds seen (sorted, deduped). Untouched text is returned unchanged.
func Redact(text string) (string, []string) {
	return redactWith(text, patterns)
}

// RedactPII replaces both secrets and PII/internal identifiers (emails, UUIDs,
// internal Kubona IDs, local filesystem paths). Used for outbound queries and
// privacy-hardened memory retention (RT-01, RT-26).
func RedactPII(text string) (string, []string) {
	all := make([]pattern, 0, len(patterns)+len(piiAndInternalPatterns))
	all = append(all, patterns...)
	all = append(all, piiAndInternalPatterns...)
	return redactWith(text, all)
}

// RedactOutboundQuery strips secrets, PII, internal IDs, and local paths and
// bounds query length to 400 chars before any external literature/API egress.
func RedactOutboundQuery(text string) (string, []string) {
	clean, kinds := RedactPII(strings.TrimSpace(text))
	clean = strings.TrimSpace(multiSpaceRe.ReplaceAllString(clean, " "))
	if len(clean) > 400 {
		clean = clean[:400]
	}
	return clean, kinds
}

func redactWith(text string, list []pattern) (string, []string) {
	clean := text
	var kinds []string
	seen := map[string]bool{}
	for _, p := range list {
		if !p.re.MatchString(clean) {
			continue
		}
		if !seen[p.kind] {
			seen[p.kind] = true
			kinds = append(kinds, p.kind)
		}
		clean = p.re.ReplaceAllString(clean, "[redacted:"+p.kind+"]")
	}
	sort.Strings(kinds)
	return clean, kinds
}

// ContainsSecret is a cheap boolean form for pre-write checks.
func ContainsSecret(text string) bool {
	_, found := Detect(text)
	return found
}

// RedactionNote is the visible suffix appended when a memory had to be
// screened; it states what happened without repeating the value.
func RedactionNote(kinds []string) string {
	if len(kinds) == 0 {
		return ""
	}
	return " [secret redacted: " + strings.Join(kinds, ", ") + "]"
}
