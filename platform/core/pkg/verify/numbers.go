package verify

// Numeric-claim verification (AG-5).
//
// A manuscript's prose is scanned for numbers that look like measured results
// (unit-bearing values, percentages, and decimals with at least three
// fractional digits). Each is compared with numbers actually recorded in the
// ledger — job results, claim evidence, and the campaign snapshot — within the
// rounding tolerance implied by how the number was written.
//
// This is deliberately conservative in one direction: it can only say
// "matched a recorded value" or "no recorded value matches". It never declares
// a number physically correct. A number that is not recorded anywhere is
// flagged, because publication must not present an unrecorded measurement.

import (
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Document is one JSON evidence source (a job result, a claim's evidence, a
// campaign snapshot). The ID is surfaced on a match so a reviewer can follow it.
type Document struct {
	ID   string
	JSON string
}

// Evidence is the recorded state a manuscript is checked against.
type Evidence struct {
	Documents []Document
}

// EvidenceValue is one numeric leaf with its path and source.
type EvidenceValue struct {
	Path   string
	Value  float64
	Source string
}

// NumericFinding is one number found in the manuscript.
type NumericFinding struct {
	Text         string   `json:"text"`
	Value        float64  `json:"value"`
	Unit         string   `json:"unit,omitempty"`
	Status       string   `json:"status"`
	MatchedPath  string   `json:"matched_path,omitempty"`
	MatchedValue *float64 `json:"matched_value,omitempty"`
	SourceID     string   `json:"source_id,omitempty"`
	Tolerance    float64  `json:"tolerance"`
}

const (
	NumberMatched      = "matched"
	NumberUnmatched    = "unmatched"
	NumberUnverifiable = "unverifiable"
)

var unitNumber = regexp.MustCompile(`(?i)(?:^|[^a-z0-9_])([-+]?\d+(?:\.\d+)?(?:[eE][-+]?\d+)?)\s*((?:mha|hartrees?|kcal/mol|angstroms?|seconds?|milliseconds?|microseconds?|nanoseconds?|qubits?|shots?|ha|ev|ms|us|µs|μs|ns|mhz|ghz|mk|ru)\b|%|å)`)

// The sign must be captured with the digits: a leading \b before an optional
// sign would match "1.13" inside "-1.13" and silently drop the minus.
// Also captures scientific notation (e.g. 1.2e-4, 3e-5) so QEC logical error
// rates are verified with full scientific precision.
var bareDecimal = regexp.MustCompile(`[-+]?(?:\b\d+(?:\.\d+)?[eE][-+]?\d+\b|\b\d+\.\d{3,}\b)`)

// nonMeasurementConfigKeys are parameter/metadata/internal keys that must not
// accidentally validate an energy/measurement claim in manuscript prose (D-02).
var nonMeasurementConfigKeys = map[string]bool{
	"seed": true, "layers": true, "max_iterations": true,
	"max_geometry_steps": true, "max_cost_usd": true, "budget_usd": true,
	"repeats": true, "steps": true, "timeout": true, "timeout_s": true,
	"schema_version": true, "version": true, "attempt_count": true,
	"http_status": true, "port": true,
	// Variational parameters / internal optimizer trajectories (radians, not observables).
	"theta": true, "angles": true, "gammas": true, "betas": true,
	"params": true, "parameters": true, "trajectory": true,
	"pauli_coefficients": true, "coefficients": true,
	"iteration": true, "step": true, "index": true,
	// Hardware calibration constants (separate domain from measured energies).
	"calibration_max_age_hours": true, "chemical_accuracy_limit_mha": true,
	// Raw bitstring / per-qubit maps must not consume the 50k leaf cap (P-13).
	"counts": true, "bitstring_counts": true, "counts_by_term": true,
	"counts_by_scale": true, "cdr_training_counts": true,
	"readout_cal_counts": true, "vd_counts": true,
}

func unitCompatiblePath(unit, path string) bool {
	if unit == "" {
		return true
	}
	p := strings.ToLower(path)
	switch unit {
	case "ha", "hartree", "hartrees", "mha", "kcal/mol", "ev":
		// Energy claims must not match shot counts, qubit counts, durations,
		// variational angles, QEC metrics, USD costs, Elo ratings, or bond lengths (D-02 / P-13).
		for _, bad := range []string{
			"shot", "qubit", "duration", "time_ms", "theta", "angle",
			"trajectory", "bond_distance", "ratio", "probability",
			"ler", "logical_error", "p_physical", "physical_error",
			"gamma", "fom", "actual_usd", "usage_seconds", "cost",
			"elo", "r_squared", "chi2", "lack_of_fit", "p_value",
			"ci_low", "ci_high", "d_circ", "d_proved", "n_sites",
			"latency", "loschmidt", "correlator",
		} {
			if strings.Contains(p, bad) {
				return false
			}
		}
		return true
	case "shots", "shot":
		return strings.Contains(p, "shot")
	case "qubits", "qubit":
		return strings.Contains(p, "qubit") || strings.Contains(p, "n_sites") || p == "n" || strings.HasSuffix(p, ".n")
	case "ms", "millisecond", "milliseconds", "s", "second", "seconds", "us", "µs", "μs", "microsecond", "microseconds", "ns", "nanosecond", "nanoseconds":
		return strings.Contains(p, "time") || strings.Contains(p, "duration") || strings.Contains(p, "latency") || strings.Contains(p, "sec") || strings.Contains(p, "ms") || strings.Contains(p, "t1") || strings.Contains(p, "t2") || strings.Contains(p, "_us")
	case "mhz", "ghz":
		return strings.Contains(p, "freq") || strings.Contains(p, "hz")
	case "mk":
		return strings.Contains(p, "temp") || strings.Contains(p, "mk")
	case "ru":
		return strings.Contains(p, "ru") || strings.Contains(p, "usage")
	default:
		return true
	}
}

// isStandardReferenceConstant identifies canonical domain constants (chemical
// accuracy threshold, standard CI levels) that appear in methodology prose and
// should not be flagged as fabricated experimental measurements (P-13).
func isStandardReferenceConstant(n ExtractedNumber) bool {
	switch n.Unit {
	case "mha":
		return math.Abs(n.Value-1.6) < 1e-6 || math.Abs(n.Value-1.594) < 1e-3
	case "kcal/mol":
		return math.Abs(n.Value-1.0) < 1e-6
	case "%":
		return math.Abs(n.Value-95.0) < 1e-6 || math.Abs(n.Value-99.0) < 1e-6 || math.Abs(n.Value-68.0) < 1e-6 || math.Abs(n.Value-68.3) < 1e-3 || math.Abs(n.Value-100.0) < 1e-6
	}
	return false
}

// ExtractedNumber is one candidate measurement in text.
type ExtractedNumber struct {
	Raw      string
	Value    float64
	Unit     string
	Decimals int
	Start    int
	End      int
}

// nonClaimIdentifier scrubs URLs, LaTeX \href{...}{...} commands, and DOI
// identifiers (e.g., 10.1038/s41586-023-06096-3) before numeric claim
// extraction so DOI prefixes like "10.1038" are never flagged as unmatched
// measurements (W4-04).
var nonClaimIdentifier = regexp.MustCompile(`(?i)\\href\{[^}]*\}\{[^}]*\}|https?://[^\s}]+|doi:\s*10\.\d{4,9}/[^\s},)]+|\b10\.\d{4,9}/[^\s},)]+|\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)

var (
	latexTimesPow10 = regexp.MustCompile(`([-+]?\d+(?:\.\d+)?)\s*\\times\s*10\^\{\s*([-+]?\d+)\s*\}`)
	latexTextCmd    = regexp.MustCompile(`\\(?:text|mathrm|operatorname)\{([^{}]+)\}`)
)

// latexCodeCmd carries identifiers/code (job short IDs, UUIDs, filenames),
// not measured claims. Remove its contents before number extraction so
//
//	exttt{533693e9} is not read as 5.33693e14 (E2E 2026-11-30).
var latexCodeCmd = regexp.MustCompile(`\\(?:texttt|seqsplit|verb)\{[^{}]*\}`)

func normalizeLatexNumbers(text string) string {
	s := latexCodeCmd.ReplaceAllString(text, " ")
	s = latexTimesPow10.ReplaceAllString(s, "${1}e${2}")
	s = latexTextCmd.ReplaceAllString(s, " $1 ")
	replacer := strings.NewReplacer(
		`\,`, " ",
		`\;`, " ",
		`\!`, "",
		`~`, " ",
		`\%`, "%",
		`\pm`, " ",
		`\leq`, " ",
		`\le`, " ",
		`\geq`, " ",
		`\ge`, " ",
		`\AA`, "Å",
		`\mu`, "µ",
		`$`, " ",
	)
	return replacer.Replace(s)
}

func scrubNonClaimIdentifiers(text string) string {
	return nonClaimIdentifier.ReplaceAllStringFunc(text, func(m string) string {
		return strings.Repeat(" ", len(m))
	})
}

// isHexIdentifier reports a bare 8+ character hex token with at least one
// letter and no decimal point. Job short IDs and hashes match scientific
// notation (533693e9 -> 5.33693e14) but are identifiers, not measurements.
// A decimal scientific value (5.33693e14) contains a dot and is not skipped.
func isHexIdentifier(raw string) bool {
	if len(raw) < 8 || strings.Contains(raw, ".") {
		return false
	}
	hasLetter := false
	for _, r := range raw {
		switch {
		case r >= '0' && r <= '9':
		case r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
			hasLetter = true
		default:
			return false
		}
	}
	return hasLetter
}

// ExtractNumbers finds measurement-like numbers in text. Unit-bearing values
// and decimals with at least three fractional digits (or scientific notation)
// qualify; years, small enumerations, DOIs/URLs, and reference markers do not.
func ExtractNumbers(text string) []ExtractedNumber {
	cleaned := normalizeLatexNumbers(scrubNonClaimIdentifiers(text))
	out := []ExtractedNumber{}
	seen := [][2]int{}
	for _, m := range unitNumber.FindAllStringSubmatchIndex(cleaned, -1) {
		raw := cleaned[m[2]:m[3]]
		if isHexIdentifier(raw) {
			continue
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			continue
		}
		unit := strings.ToLower(strings.TrimSpace(cleaned[m[4]:m[5]]))
		cand := ExtractedNumber{
			Raw: raw, Value: v, Unit: unit, Decimals: decimals(raw),
			Start: m[2], End: m[5],
		}
		seen = append(seen, [2]int{m[2], m[5]})
		if isStandardReferenceConstant(cand) {
			continue
		}
		out = append(out, cand)
	}
	for _, m := range bareDecimal.FindAllStringIndex(cleaned, -1) {
		if overlapsAny(m, seen) {
			continue
		}
		raw := cleaned[m[0]:m[1]]
		if isHexIdentifier(raw) {
			continue
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			continue
		}
		out = append(out, ExtractedNumber{
			Raw: raw, Value: v, Decimals: decimals(raw), Start: m[0], End: m[1],
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

// VerifyNumbers checks every extracted number against the recorded evidence.
func VerifyNumbers(text string, ev Evidence) []NumericFinding {
	extracted := ExtractNumbers(text)
	if len(extracted) == 0 {
		return []NumericFinding{}
	}
	values := ev.Values()
	findings := make([]NumericFinding, 0, len(extracted))
	for _, n := range extracted {
		tol := toleranceForRaw(n.Raw)
		f := NumericFinding{
			Text: n.Raw, Value: n.Value, Unit: n.Unit,
			Tolerance: tol,
		}
		if len(values) == 0 {
			f.Status = NumberUnverifiable
			findings = append(findings, f)
			continue
		}
		best, bestVal, bestDiff := EvidenceValue{}, 0.0, math.Inf(1)
		for _, v := range values {
			if !unitCompatiblePath(n.Unit, v.Path) {
				continue
			}
			for _, cand := range scaledCandidates(n.Unit, v.Path, v.Value) {
				diff := math.Abs(cand - n.Value)
				if diff < bestDiff {
					best, bestVal, bestDiff = v, cand, diff
				}
			}
		}
		limit := f.Tolerance + 1e-9*math.Abs(bestVal)
		if bestDiff <= limit {
			f.Status = NumberMatched
			f.MatchedPath, f.SourceID = best.Path, best.Source
			matched := bestVal
			f.MatchedValue = &matched
		} else {
			f.Status = NumberUnmatched
		}
		findings = append(findings, f)
	}
	return findings
}

func scaledCandidates(unit, path string, val float64) []float64 {
	cands := []float64{val}
	p := strings.ToLower(path)
	switch unit {
	case "ha", "hartree", "hartrees":
		if strings.Contains(p, "mha") {
			cands = append(cands, val/1000.0)
		}
	case "mha":
		if strings.Contains(p, "delta") && !strings.Contains(p, "mha") {
			cands = append(cands, val*1000.0)
		}
	case "%":
		if val >= 0 && val <= 1.0 && (strings.Contains(p, "rate") || strings.Contains(p, "ratio") || strings.Contains(p, "fidelity") || strings.Contains(p, "error") || strings.Contains(p, "ler") || strings.Contains(p, "fraction") || strings.Contains(p, "accuracy")) {
			cands = append(cands, val*100.0)
		}
	}
	return cands
}

// Values flattens every document into numeric leaves. Arrays use [i] paths so
// a reviewer can locate the value; the traversal is bounded and deterministic.
func (e Evidence) Values() []EvidenceValue {
	out := []EvidenceValue{}
	for _, doc := range e.Documents {
		if strings.TrimSpace(doc.JSON) == "" {
			continue
		}
		var v any
		dec := json.NewDecoder(strings.NewReader(doc.JSON))
		if err := dec.Decode(&v); err != nil {
			continue
		}
		flatten(doc.ID, "", v, 0, &out)
		if len(out) > 50000 {
			out = out[:50000]
			break
		}
	}
	return out
}

func flatten(source, prefix string, v any, depth int, out *[]EvidenceValue) {
	if depth > 12 || len(*out) > 50000 {
		return
	}
	switch val := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		// W4-04: emit scalar leaves and derived deltas BEFORE descending into
		// nested arrays/maps so large time-series (e.g. 60-step lattice_dynamics)
		// never crowd out scalar job measurements.
		nested := make([]string, 0, len(keys))
		for _, k := range keys {
			if nonMeasurementConfigKeys[strings.ToLower(k)] {
				continue
			}
			path := k
			if prefix != "" {
				path = prefix + "." + k
			}
			switch val[k].(type) {
			case float64, json.Number:
				flatten(source, path, val[k], depth+1, out)
			default:
				nested = append(nested, k)
			}
		}
		// D-05 / W4-04: record explicit derived |measured - exact| deltas (Ha & mHa)
		// so auto-synthesized multi-job tables verify without coincidence matching.
		emitDerivedDeltas(source, prefix, val, out)
		for _, k := range nested {
			path := k
			if prefix != "" {
				path = prefix + "." + k
			}
			flatten(source, path, val[k], depth+1, out)
		}
	case []any:
		for i, item := range val {
			flatten(source, prefix+"["+strconv.Itoa(i)+"]", item, depth+1, out)
		}
	case float64:
		*out = append(*out, EvidenceValue{Path: prefix, Value: val, Source: source})
	case json.Number:
		if f, err := val.Float64(); err == nil {
			*out = append(*out, EvidenceValue{Path: prefix, Value: f, Source: source})
		}
	}
}

func emitDerivedDeltas(source, prefix string, obj map[string]any, out *[]EvidenceValue) {
	pairs := [][2]string{
		{"energy", "fci_exact_energy"},
		{"energy", "active_space_fci_energy"},
		{"energy", "energy_exact"},
		{"energy", "exact_energy"},
		{"energy_measured", "fci_exact_energy"},
		{"reaction_energy", "reaction_energy_exact"},
		{"ground_energy", "ground_energy_exact"},
		{"ground_energy", "fci_exact_energy"},
		{"ground_energy", "active_space_fci_energy"},
		{"ground_state_energy", "exact_energy"},
		{"ground_state_energy", "fci_exact_energy"},
		{"gap", "gap_exact"},
	}
	numOf := func(k string) (float64, bool) {
		raw, ok := obj[k]
		if !ok {
			return 0, false
		}
		switch t := raw.(type) {
		case float64:
			return t, !math.IsNaN(t) && !math.IsInf(t, 0)
		case json.Number:
			f, err := t.Float64()
			return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
		default:
			return 0, false
		}
	}
	base := "derived"
	if prefix != "" {
		base = prefix + ".derived"
	}
	for _, p := range pairs {
		a, okA := numOf(p[0])
		b, okB := numOf(p[1])
		if !okA || !okB {
			continue
		}
		diffHa := math.Abs(a - b)
		*out = append(*out,
			EvidenceValue{Path: base + "." + p[0] + "_delta_ha", Value: diffHa, Source: source},
			EvidenceValue{Path: base + "." + p[0] + "_delta_mha", Value: diffHa * 1000.0, Source: source},
		)
	}
	// W5-01: derive summary statistics over lattice_dynamics `times[]` series
	// (min loschmidt_echo and mean zz_correlator_mean) printed in the results table.
	if rawTimes, ok := obj["times"].([]any); ok && len(rawTimes) > 0 {
		minLE := math.Inf(1)
		hasLE := false
		var sumZZ float64
		var countZZ int
		for _, item := range rawTimes {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if le, ok := m["loschmidt_echo"].(float64); ok && !math.IsNaN(le) && !math.IsInf(le, 0) {
				if le < minLE {
					minLE = le
					hasLE = true
				}
			}
			if zz, ok := m["zz_correlator_mean"].(float64); ok && !math.IsNaN(zz) && !math.IsInf(zz, 0) {
				sumZZ += zz
				countZZ++
			}
		}
		if hasLE {
			*out = append(*out, EvidenceValue{Path: base + ".times_min_loschmidt_echo", Value: minLE, Source: source})
		}
		if countZZ > 0 {
			*out = append(*out, EvidenceValue{Path: base + ".times_mean_zz_correlator", Value: sumZZ / float64(countZZ), Source: source})
		}
	}
}

func toleranceFor(decimals int) float64 {
	if decimals <= 0 {
		return 0.5
	}
	return 0.5 * math.Pow(10, float64(-decimals))
}

// toleranceForRaw computes the rounding half-ULP tolerance directly from the
// written numeric token, correctly handling scientific notation (e.g. 1.2e-4 ->
// mantissa 1 decimal, exponent -4 -> 0.5 * 10^(-5) = 5e-6 instead of 0.5).
func toleranceForRaw(raw string) float64 {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if idx := strings.IndexByte(lower, 'e'); idx >= 0 {
		mant := lower[:idx]
		exp, err := strconv.Atoi(lower[idx+1:])
		if err == nil {
			mantDec := 0
			if dot := strings.IndexByte(mant, '.'); dot >= 0 {
				mantDec = len(mant) - dot - 1
			}
			return 0.5 * math.Pow(10, float64(exp-mantDec))
		}
	}
	return toleranceFor(decimals(raw))
}

func decimals(raw string) int {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if idx := strings.IndexByte(lower, 'e'); idx >= 0 {
		mant := lower[:idx]
		if dot := strings.IndexByte(mant, '.'); dot >= 0 {
			return len(mant) - dot - 1
		}
		return 0
	}
	if i := strings.Index(lower, "."); i >= 0 {
		return len(lower) - i - 1
	}
	return 0
}

func overlapsAny(span []int, seen [][2]int) bool {
	for _, s := range seen {
		if span[0] < s[1] && s[0] < span[1] {
			return true
		}
	}
	return false
}
