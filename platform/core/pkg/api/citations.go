package api

// B5 — citation-checked numeric claims. Deterministic, no LLM judge: every
// significant number in a copilot reply either cites the tool observation it
// came from and matches it within tolerance, or it is reported unverified.

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
	pb "github.com/mainza-ai/kubona/core/proto"
)

// ToolObservation is one observation the model saw, addressable by [oN].
type ToolObservation struct {
	ID   string          `json:"id"`
	Tool string          `json:"tool"`
	Data json.RawMessage `json:"data"`
}

const (
	citationMaxClaims = 100
	citationLookahead = 12
)

type CitationClaim struct {
	Number   string `json:"number"`
	Citation string `json:"citation,omitempty"`
	Status   string `json:"status"` // verified | uncited | unknown_observation | not_in_observation
}

type CitationReport struct {
	Observations []struct {
		ID   string `json:"id"`
		Tool string `json:"tool"`
	} `json:"observations"`
	Claims     []CitationClaim `json:"claims"`
	Verified   int             `json:"verified"`
	Unverified int             `json:"unverified"`
}

var (
	citationMarkRe = regexp.MustCompile(`\[o(\d{1,6})\]`)
	uuidRe         = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	hexIDRe        = regexp.MustCompile(`(?i)\b(?:sha256:|qec_|claim_|disp_|ms_|mis_|bb_|task_|plan_|hyp_|ob_|cs_|kn_|run-|prereg_|eig_|cp_|stp_)[0-9a-z_-]{5,}\b`)
	shortHexIDRe   = regexp.MustCompile(`(?i)\b(?:[0-9a-f]{8}|[0-9a-f]{12,64})\b`)
	isoDateRe      = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}(?:T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?)?\b`)
	numberRe       = regexp.MustCompile(`-?\d+(?:\.\d+)?`)
	fenceRe        = regexp.MustCompile("(?s)```.*?```")
)

func isMixedHexToken(s string) bool {
	hasDigit, hasAlpha := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			hasDigit = true
		} else if (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			hasAlpha = true
		}
	}
	return hasDigit && hasAlpha
}

// citationsInTableRow returns all [oN] citations appearing on the same
// markdown table line (| ... |) as pos so cells citing their row's [oN] tag
// verify accurately without weakening fabricated-number checks.
func citationsInTableRow(text string, pos int) []string {
	lineStart := strings.LastIndexByte(text[:pos], '\n') + 1
	lineEnd := len(text)
	if nl := strings.IndexByte(text[pos:], '\n'); nl >= 0 {
		lineEnd = pos + nl
	}
	line := text[lineStart:lineEnd]
	if !strings.HasPrefix(strings.TrimSpace(line), "|") {
		return nil
	}
	matches := citationMarkRe.FindAllStringSubmatch(line, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		id := "o" + m[1]
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// rowScopedEntityIDs returns normalized lowercase 8+ hex job/run ID prefixes
// appearing on the same markdown table row (or same line/sentence) as pos so
// numbers on a row naming e.g. `33d3832d` attribute strictly to `job:33d3832d`
// before falling back to earlier session runs (AUD-21).
func rowScopedEntityIDs(text string, pos int) []string {
	lineStart := strings.LastIndexByte(text[:pos], '\n') + 1
	lineEnd := len(text)
	if nl := strings.IndexByte(text[pos:], '\n'); nl >= 0 {
		lineEnd = pos + nl
	}
	scope := text[lineStart:lineEnd]
	seen := map[string]bool{}
	out := []string{}
	add := func(tok string) {
		t := strings.ToLower(strings.TrimSpace(tok))
		if len(t) >= 8 && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	for _, m := range uuidRe.FindAllString(scope, -1) {
		add(m)
		if len(m) >= 8 {
			add(m[:8])
		}
	}
	for _, m := range hexIDRe.FindAllString(scope, -1) {
		add(m)
	}
	for _, m := range shortHexIDRe.FindAllString(scope, -1) {
		if isMixedHexToken(m) {
			add(m)
		}
	}
	return out
}

// significantNumber skips prose counts that carry no measurement meaning:
// bare small integers (qubit counts, list indices). Decimals and counts of
// 100+ are checked; a quote of "2" cannot fail verification.
func significantNumber(raw string) bool {
	if strings.Contains(raw, ".") {
		return true
	}
	v, err := strconv.ParseFloat(raw, 64)
	return err == nil && math.Abs(v) >= 100
}

func citationAt(text string, from int) (id string, ok bool) {
	end := from + citationLookahead
	if end > len(text) {
		end = len(text)
	}
	tail := strings.TrimLeft(text[from:end], " \t\n\r")
	m := citationMarkRe.FindStringSubmatch(tail)
	if m == nil {
		return "", false
	}
	return "o" + m[1], true
}

// observationNumbers walks the observation JSON and collects every numeric
// value (including numeric strings) a model could quote.
func observationNumbers(raw json.RawMessage) []float64 {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil
	}
	var out []float64
	var walk func(any)
	walk = func(node any) {
		switch typed := node.(type) {
		case float64:
			out = append(out, typed)
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(typed), 64); err == nil {
				out = append(out, f)
			}
		case []any:
			for _, item := range typed {
				walk(item)
			}
		case map[string]any:
			for _, item := range typed {
				walk(item)
			}
		}
	}
	walk(value)
	return out
}

func halfULP(raw string) float64 {
	idx := strings.IndexByte(raw, '.')
	if idx < 0 {
		return 0.5
	}
	decimals := len(raw) - idx - 1
	if decimals <= 0 || decimals > 12 {
		return 0
	}
	return 0.5 * math.Pow10(-decimals)
}

func numberMatches(reply float64, candidates []float64) bool {
	return numberMatchesRaw("", reply, candidates)
}

func numberMatchesRaw(raw string, reply float64, candidates []float64) bool {
	ulp := 0.0
	if raw != "" && strings.Contains(raw, ".") {
		ulp = halfULP(raw) + 1e-9
	}
	for _, candidate := range candidates {
		tol := math.Max(1e-6+0.001*math.Abs(candidate), ulp)
		if math.Abs(reply-candidate) <= tol {
			return true
		}
	}
	return false
}

// CheckCitations produces the persisted citation report for one reply.
func CheckCitations(reply string, observations []ToolObservation) CitationReport {
	return CheckCitationsWithEvidence(reply, observations, nil)
}

// CheckCitationsWithEvidence verifies explicit [oN] citations against tool
// observations and additionally grounds uncited numbers against settled
// session jobs and authoritative qec_runs (G-11) without relaxing strict
// mismatch detection on explicit [oN] tags or fabricated numbers.
func CheckCitationsWithEvidence(reply string, observations []ToolObservation, sessionEvidence []ToolObservation) CitationReport {
	report := CitationReport{Claims: []CitationClaim{}}
	numbersByID := make(map[string][]float64, len(observations))
	seenObs := make(map[string]bool, len(observations))
	for _, obs := range observations {
		report.Observations = append(report.Observations, struct {
			ID   string `json:"id"`
			Tool string `json:"tool"`
		}{ID: obs.ID, Tool: obs.Tool})
		seenObs[obs.ID] = true
		numbersByID[obs.ID] = observationNumbers(obs.Data)
	}
	type evEntry struct {
		id   string
		tool string
		nums []float64
	}
	evList := make([]evEntry, 0, len(sessionEvidence))
	for _, ev := range sessionEvidence {
		nums := observationNumbers(ev.Data)
		if len(nums) > 0 {
			evList = append(evList, evEntry{id: ev.ID, tool: ev.Tool, nums: nums})
		}
	}
	// Fenced code is machine text (QASM), not a numeric claim.
	// Normalize Unicode minus (U+2212) to ASCII '-' so negative energies like
	// "−1.1376015" keep their sign during extraction and observation matching.
	scanned := strings.ReplaceAll(fenceRe.ReplaceAllString(reply, " "), "\u2212", "-")
	// Mask citation marks, UUIDs, prefixed ledger/receipt IDs, bare 8/12+ hex
	// job IDs (e.g. 02ddf299, 98c715ba), and ISO timestamps so identifier digits
	// are never falsely flagged as unverified numeric claims.
	maskWithSpaces := func(s string) string { return strings.Repeat(" ", len(s)) }
	masked := citationMarkRe.ReplaceAllStringFunc(scanned, maskWithSpaces)
	masked = uuidRe.ReplaceAllStringFunc(masked, maskWithSpaces)
	masked = hexIDRe.ReplaceAllStringFunc(masked, maskWithSpaces)
	masked = shortHexIDRe.ReplaceAllStringFunc(masked, func(s string) string {
		if isMixedHexToken(s) {
			return maskWithSpaces(s)
		}
		return s
	})
	masked = isoDateRe.ReplaceAllStringFunc(masked, maskWithSpaces)
	for _, loc := range numberRe.FindAllStringIndex(masked, -1) {
		if len(report.Claims) >= citationMaxClaims {
			break
		}
		raw := masked[loc[0]:loc[1]]
		if !significantNumber(raw) {
			continue
		}
		val := parseNumber(raw)
		claim := CitationClaim{Number: raw, Status: "uncited"}
		// The citation must follow the number (the rule the prompt states), or
		// appear in the same markdown table row (| ... | [oN] |).
		if id, ok := citationAt(scanned, loc[1]); ok {
			claim.Citation = id
			candidates, known := numbersByID[id]
			switch {
			case !known:
				claim.Status = "unknown_observation"
			case numberMatchesRaw(raw, val, candidates):
				claim.Status = "verified"
			default:
				claim.Status = "not_in_observation"
			}
		} else if rowIDs := citationsInTableRow(scanned, loc[0]); len(rowIDs) > 0 {
			for _, id := range rowIDs {
				if candidates, known := numbersByID[id]; known && numberMatchesRaw(raw, val, candidates) {
					claim.Citation = id
					claim.Status = "verified"
					break
				}
			}
		}
		if claim.Status == "uncited" && len(evList) > 0 {
			// AUD-21: Strict row/sentence-scoped job/run UUID attribution FIRST
			// before falling back to arbitrary session-wide observation order.
			scopeIDs := rowScopedEntityIDs(scanned, loc[0])
			matched := false
			if len(scopeIDs) > 0 {
				for _, ev := range evList {
					evLower := strings.ToLower(ev.id)
					inScope := false
					for _, sid := range scopeIDs {
						if strings.Contains(evLower, sid) {
							inScope = true
							break
						}
					}
					if inScope && numberMatchesRaw(raw, val, ev.nums) {
						claim.Citation = ev.id
						claim.Status = "verified"
						matched = true
						if !seenObs[ev.id] {
							seenObs[ev.id] = true
							report.Observations = append(report.Observations, struct {
								ID   string `json:"id"`
								Tool string `json:"tool"`
							}{ID: ev.id, Tool: ev.tool})
						}
						break
					}
				}
			}
			// G-11: session-wide fallback only when no row-scoped match resolved.
			if !matched {
				for _, ev := range evList {
					if numberMatchesRaw(raw, val, ev.nums) {
						claim.Citation = ev.id
						claim.Status = "verified"
						if !seenObs[ev.id] {
							seenObs[ev.id] = true
							report.Observations = append(report.Observations, struct {
								ID   string `json:"id"`
								Tool string `json:"tool"`
							}{ID: ev.id, Tool: ev.tool})
						}
						break
					}
				}
			}
		}
		if claim.Status == "verified" {
			report.Verified++
		} else {
			report.Unverified++
		}
		report.Claims = append(report.Claims, claim)
	}
	return report
}

func parseNumber(raw string) float64 {
	v, _ := strconv.ParseFloat(raw, 64)
	return v
}

// CitationStreamFilter holds back a trailing incomplete [oN marker so a
// streamed reply never tears a citation in half. The concatenation of all
// Push results plus Flush equals the input exactly.
type CitationStreamFilter struct {
	pending string
}

func (f *CitationStreamFilter) Push(token string) string {
	data := f.pending + token
	f.pending = ""
	idx := strings.LastIndex(data, "[")
	if idx >= 0 && incompleteCitation(data[idx:]) {
		f.pending = data[idx:]
		return data[:idx]
	}
	return data
}

func (f *CitationStreamFilter) Flush() string {
	out := f.pending
	f.pending = ""
	return out
}

func incompleteCitation(tail string) bool {
	if tail == "" || tail[0] != '[' {
		return false
	}
	rest := tail[1:]
	if rest == "" {
		return true
	}
	if rest[0] != 'o' {
		return false
	}
	rest = rest[1:]
	if rest == "" {
		return true
	}
	if len(rest) > 6 {
		return false
	}
	for _, r := range rest {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// citationReport checks one reply and returns the persistable JSON.
func (s *Server) citationReport(reply string, observations []ToolObservation) (CitationReport, *json.RawMessage) {
	return s.citationReportForSession("", reply, observations)
}

// citationReportForSession checks one reply against tool observations and,
// when sessionID is provided, settled jobs and authoritative qec_runs in that
// session (G-11).
func (s *Server) citationReportForSession(sessionID, reply string, observations []ToolObservation) (CitationReport, *json.RawMessage) {
	var sessionEvidence []ToolObservation
	if sessionID != "" {
		sessionEvidence = s.sessionEvidenceObservations(sessionID)
	}
	report := CheckCitationsWithEvidence(reply, observations, sessionEvidence)
	raw, err := json.Marshal(report)
	if err != nil {
		return report, nil
	}
	msg := json.RawMessage(raw)
	return report, &msg
}

func (s *Server) sessionEvidenceObservations(sessionID string) []ToolObservation {
	var out []ToolObservation
	if s.jobRunner != nil {
		if jobsList, err := s.jobRunner.ListJobs(sessionID, 100); err == nil {
			for _, j := range jobsList {
				if j == nil || j.Status != pb.JobStatus_JOB_STATUS_COMPLETED || len(j.ResultJSON) == 0 {
					continue
				}
				shortID := j.ID
				if len(shortID) > 8 {
					shortID = shortID[:8]
				}
				// Include raw job result numbers plus derived unit conversions
				// (mHa delta, absolute magnitude, percentage LER).
				var parsed map[string]any
				derived := map[string]any{}
				if json.Unmarshal([]byte(j.ResultJSON), &parsed) == nil {
					if e, ok := parsed["energy"].(float64); ok {
						if fci, ok2 := parsed["fci_exact_energy"].(float64); ok2 {
							dmha := (e - fci) * 1000.0
							derived["delta_mha_signed"] = dmha
							derived["delta_mha_abs"] = math.Abs(dmha)
						} else if ex, ok2 := parsed["energy_exact"].(float64); ok2 {
							dmha := (e - ex) * 1000.0
							derived["delta_mha_signed"] = dmha
							derived["delta_mha_abs"] = math.Abs(dmha)
						}
					}
					if dmha, ok := parsed["delta_mha"].(float64); ok {
						derived["delta_mha_abs"] = math.Abs(dmha)
						derived["delta_ha"] = dmha / 1000.0
					}
					if ler, ok := parsed["logical_error_rate"].(float64); ok {
						derived["ler_pct"] = ler * 100.0
					}
					if len(derived) > 0 {
						parsed["_derived_units"] = derived
						if raw, merr := json.Marshal(parsed); merr == nil {
							out = append(out, ToolObservation{
								ID:   "job:" + shortID,
								Tool: j.JobType,
								Data: raw,
							})
							continue
						}
					}
				}
				out = append(out, ToolObservation{
					ID:   "job:" + shortID,
					Tool: j.JobType,
					Data: json.RawMessage(j.ResultJSON),
				})
			}
		}
	}
	if s.ledger != nil {
		if runs, err := s.ledger.QueryQecRuns(ledger.QecRunFilter{SessionID: sessionID, Limit: 100}); err == nil {
			for _, qr := range runs {
				shortID := qr.RunID
				if len(shortID) > 8 {
					shortID = shortID[:8]
				}
				payload := map[string]any{
					"n":                  qr.N,
					"k":                  qr.K,
					"d_proved":           qr.DProved,
					"p_physical":         qr.PPhysical,
					"p_physical_pct":     qr.PPhysical * 100.0,
					"rounds":             qr.Rounds,
					"shots":              qr.Shots,
					"errors":             qr.Errors,
					"logical_error_rate": qr.LogicalErrorRate,
					"ler_pct":            qr.LogicalErrorRate * 100.0,
					"ci_low":             qr.CILow,
					"ci_low_pct":         qr.CILow * 100.0,
					"ci_high":            qr.CIHigh,
					"ci_high_pct":        qr.CIHigh * 100.0,
					"ci_level":           qr.CILevel,
					"ci_level_pct":       qr.CILevel * 100.0,
					"runtime_s":          qr.RuntimeS,
				}
				if qr.N > 0 && qr.DProved > 0 {
					payload["fom_kd2_over_n"] = float64(qr.K*qr.DProved*qr.DProved) / float64(qr.N)
				}
				if raw, merr := json.Marshal(payload); merr == nil {
					out = append(out, ToolObservation{
						ID:   "qec:" + shortID,
						Tool: "qec_run",
						Data: raw,
					})
				}
			}
		}
	}
	return out
}

// settledJobsContextSummary builds a compact, deterministic index of the latest
// completed result per distinct job_type in this session (F-06) so Copilot
// never falsely reports settled jobs (e.g. geometry_optimization, spin_chain,
// thermodynamic_limit) as "not observed" when a campaign holds 10+ runs.
func (s *Server) settledJobsContextSummary(sessionID string) string {
	if sessionID == "" || s.jobRunner == nil {
		return ""
	}
	jobsList, err := s.jobRunner.ListJobs(sessionID, 100)
	if err != nil || len(jobsList) == 0 {
		return ""
	}
	seenKind := map[string]bool{}
	var lines []string
	for _, j := range jobsList {
		if j == nil || j.Status != pb.JobStatus_JOB_STATUS_COMPLETED || len(j.ResultJSON) == 0 {
			continue
		}
		if seenKind[j.JobType] {
			continue
		}
		seenKind[j.JobType] = true
		var res map[string]any
		if json.Unmarshal(j.ResultJSON, &res) != nil {
			continue
		}
		var parts []string
		for _, k := range []string{
			"molecule", "code_name", "model", "n", "k", "d", "d_kind", "fom",
			"energy", "energy_exact", "fci_exact_energy", "delta_mha",
			"optimized_bond_distance", "reaction_energy", "reaction_energy_exact",
			"gap", "optimal_cut", "ler", "ci_low", "ci_high", "d_circ",
			"best_schedule", "p_physical", "decoder", "gamma", "verified",
			"bond_dim", "shots", "claimable",
		} {
			if v, ok := res[k]; ok && v != nil {
				parts = append(parts, k+"="+formatCompactScalar(v))
			}
		}
		if tl, ok := res["thermodynamic_limit"].(map[string]any); ok {
			if eps, ok2 := tl["energy_per_site"]; ok2 {
				parts = append(parts, "limit_energy_per_site="+formatCompactScalar(eps))
			}
		}
		if len(parts) > 0 {
			lines = append(lines, "- "+j.JobType+" (job_id="+j.ID+"): "+strings.Join(parts, ", "))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n\nSettled experiment index for active session " + sessionID + " (latest completed job per experiment kind — authoritative ledger measurements; when calling get_job always pass both the full job_id and session_id=" + sessionID + "):\n" + strings.Join(lines, "\n") + "\n"
}

func formatCompactScalar(v any) string {
	switch x := v.(type) {
	case float64:
		if math.Trunc(x) == x && math.Abs(x) < 1e9 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', 6, 64)
	case bool:
		return strconv.FormatBool(x)
	case string:
		if len(x) > 48 {
			return x[:48]
		}
		return x
	default:
		b, _ := json.Marshal(x)
		s := string(b)
		if len(s) > 48 {
			return s[:48]
		}
		return s
	}
}

// citationPromptRule is the fixed instruction appended to the copilot prompt.
const citationPromptRule = "When you state a numeric value that came from a tool observation, put its observation id in square brackets immediately after the number (for example -1.13727 [o2]). Never cite an id that was not shown in an observation. A significant number without a citation is treated as unverified by the console."
