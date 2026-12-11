package stats

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"
	"time"
)

// Preregistration binds a hypothesis and experiment protocol BEFORE execution
// so post-hoc endpoint switching, noise-model cherry-picking, or threshold
// relaxation is detected deterministically by ProtocolDiff (P2.1 / P2.2).
type Preregistration struct {
	ID              string         `json:"id"`
	SessionID       string         `json:"session_id"`
	PlanID          string         `json:"plan_id,omitempty"`
	HypothesisID    string         `json:"hypothesis_id,omitempty"`
	PrimaryEndpoint string         `json:"primary_endpoint"`
	NullHypothesis  string         `json:"null_hypothesis"`
	AlphaBudget     float64        `json:"alpha_budget"`
	SampleSizeRule  string         `json:"sample_size_rule"`
	StopRule        string         `json:"stop_rule"`
	BaselineSpec    map[string]any `json:"baseline_spec,omitempty"`
	ProtocolSpec    map[string]any `json:"protocol_spec"`
	SpecHash        string         `json:"spec_hash"`
	CommittedAt     string         `json:"committed_at"`
	SignerPubkeyHex string         `json:"signer_pubkey_hex,omitempty"`
	SignatureHex    string         `json:"signature_hex,omitempty"`
}

// ProtocolDeviation is one recorded difference between a committed
// Preregistration and an executed run spec.
type ProtocolDeviation struct {
	Field     string `json:"field"`
	Committed any    `json:"committed"`
	Executed  any    `json:"executed"`
	Severity  string `json:"severity"` // "major" | "minor"
	Reason    string `json:"reason"`
}

// ProtocolDiffReport summarizes all deviations between preregistered and
// executed protocols. Any major deviation automatically downgrades a claim from
// confirmatory to exploratory.
type ProtocolDiffReport struct {
	PreregistrationID string              `json:"preregistration_id"`
	SpecHash          string              `json:"spec_hash"`
	HasMajorDeviation bool                `json:"has_major_deviation"`
	Deviations        []ProtocolDeviation `json:"deviations"`
	ClaimClass        string              `json:"claim_class"` // "confirmatory" | "exploratory"
}

// majorProtocolFields are fields whose post-hoc mutation invalidates a
// confirmatory inference and forces downgrade to exploratory.
var majorProtocolFields = map[string]bool{
	"primary_endpoint":    true,
	"noise_model":         true,
	"decoder":             true,
	"schedule_id":         true,
	"basis":               true,
	"physical_error_rate": true,
	"p_physical":          true,
	"rounds":              true,
	"alpha":               true,
	"alpha_budget":        true,
	"baseline_run_id":     true,
	"baseline_spec":       true,
	"molecule":            true,
	"bond_distance":       true,
	"ansatz":              true,
	"mitigation":          true,
}

// CanonicalSpecHash returns the SHA-256 hex digest of a preregistration's
// scientific protocol fields.
func CanonicalSpecHash(p Preregistration) string {
	material := map[string]any{
		"primary_endpoint": strings.TrimSpace(p.PrimaryEndpoint),
		"null_hypothesis":  strings.TrimSpace(p.NullHypothesis),
		"alpha_budget":     p.AlphaBudget,
		"sample_size_rule": strings.TrimSpace(p.SampleSizeRule),
		"stop_rule":        strings.TrimSpace(p.StopRule),
		"baseline_spec":    p.BaselineSpec,
		"protocol_spec":    p.ProtocolSpec,
	}
	raw, _ := json.Marshal(material)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// SignPreregistration seals the preregistration's canonical spec hash and
// timestamp with Ed25519.
func SignPreregistration(p *Preregistration, priv ed25519.PrivateKey) error {
	if p == nil {
		return fmt.Errorf("preregistration is nil")
	}
	if strings.TrimSpace(p.PrimaryEndpoint) == "" || strings.TrimSpace(p.NullHypothesis) == "" {
		return fmt.Errorf("primary_endpoint and null_hypothesis are required")
	}
	if p.AlphaBudget <= 0 || p.AlphaBudget >= 1 {
		return fmt.Errorf("alpha_budget must be in (0, 1)")
	}
	if p.CommittedAt == "" {
		p.CommittedAt = time.Now().UTC().Format(time.RFC3339)
	}
	p.SpecHash = CanonicalSpecHash(*p)
	if len(priv) == ed25519.PrivateKeySize {
		msg := []byte("kubona:prereg:v1:" + p.SessionID + ":" + p.ID + ":" + p.SpecHash + ":" + p.CommittedAt)
		pub := priv.Public().(ed25519.PublicKey)
		p.SignerPubkeyHex = hex.EncodeToString(pub)
		p.SignatureHex = hex.EncodeToString(ed25519.Sign(priv, msg))
	}
	return nil
}

// VerifyPreregistrationSignature verifies the Ed25519 seal on a preregistration.
func VerifyPreregistrationSignature(p Preregistration) bool {
	if p.SpecHash == "" || p.SpecHash != CanonicalSpecHash(p) {
		return false
	}
	pub, perr := hex.DecodeString(strings.TrimSpace(p.SignerPubkeyHex))
	sig, serr := hex.DecodeString(strings.TrimSpace(p.SignatureHex))
	if perr != nil || len(pub) != ed25519.PublicKeySize || serr != nil || len(sig) != ed25519.SignatureSize {
		return false
	}
	msg := []byte("kubona:prereg:v1:" + p.SessionID + ":" + p.ID + ":" + p.SpecHash + ":" + p.CommittedAt)
	return ed25519.Verify(ed25519.PublicKey(pub), msg, sig)
}

// DiffProtocol compares a committed Preregistration against an executed run
// specification and classifies every deviation as major or minor.
func DiffProtocol(p Preregistration, executed map[string]any) ProtocolDiffReport {
	rep := ProtocolDiffReport{
		PreregistrationID: p.ID,
		SpecHash:          p.SpecHash,
		Deviations:        []ProtocolDeviation{},
		ClaimClass:        "confirmatory",
	}
	keysSet := map[string]struct{}{}
	for k := range p.ProtocolSpec {
		keysSet[k] = struct{}{}
	}
	for k := range executed {
		keysSet[k] = struct{}{}
	}
	keys := make([]string, 0, len(keysSet))
	for k := range keysSet {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		cv, okC := p.ProtocolSpec[k]
		ev, okE := executed[k]
		if okC && okE && protocolValuesEqual(cv, ev) {
			continue
		}
		sev := "minor"
		reason := "non-primary parameter changed after preregistration"
		if majorProtocolFields[strings.ToLower(k)] {
			sev = "major"
			reason = "primary experimental condition or statistical parameter deviated from preregistration"
		} else if strings.EqualFold(k, "shots") {
			// Fewer shots than preregistered is a major power violation; more shots is minor.
			cf, okCF := asFloat(cv)
			ef, okEF := asFloat(ev)
			if okCF && okEF && ef < cf {
				sev = "major"
				reason = "executed shots below preregistered minimum sample size"
			}
		}
		if sev == "major" {
			rep.HasMajorDeviation = true
		}
		rep.Deviations = append(rep.Deviations, ProtocolDeviation{
			Field:     k,
			Committed: cv,
			Executed:  ev,
			Severity:  sev,
			Reason:    reason,
		})
	}
	if rep.HasMajorDeviation {
		rep.ClaimClass = "exploratory"
	}
	return rep
}

func protocolValuesEqual(a, b any) bool {
	fa, okA := asFloat(a)
	fb, okB := asFloat(b)
	if okA && okB {
		scale := math.Max(1.0, math.Max(math.Abs(fa), math.Abs(fb)))
		return math.Abs(fa-fb) <= 1e-9*scale
	}
	return reflect.DeepEqual(a, b)
}

func asFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, !math.IsNaN(x) && !math.IsInf(x, 0)
	case float32:
		return float64(x), !math.IsNaN(float64(x)) && !math.IsInf(float64(x), 0)
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}
