package stats

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

// Preregistration binds a hypothesis and experiment protocol BEFORE execution
// so post-hoc endpoint switching, noise-model cherry-picking, or threshold
// relaxation is detected deterministically by ProtocolDiff (P2.1 / P2.2).
type Preregistration struct {
	ID              string                     `json:"id"`
	SessionID       string                     `json:"session_id"`
	PlanID          string                     `json:"plan_id,omitempty"`
	HypothesisID    string                     `json:"hypothesis_id,omitempty"`
	PrimaryEndpoint string                     `json:"primary_endpoint"`
	NullHypothesis  string                     `json:"null_hypothesis"`
	AlphaBudget     float64                    `json:"alpha_budget"`
	SampleSizeRule  string                     `json:"sample_size_rule"`
	StopRule        string                     `json:"stop_rule"`
	BaselineSpec    map[string]any             `json:"baseline_spec,omitempty"`
	ProtocolSpec    map[string]any             `json:"protocol_spec"`
	SpecHash        string                     `json:"spec_hash"`
	CommittedAt     string                     `json:"committed_at"`
	SignerPubkeyHex string                     `json:"signer_pubkey_hex,omitempty"`
	SignatureHex    string                     `json:"signature_hex,omitempty"`
	Alg             []string                   `json:"alg,omitempty"`
	Kid             string                     `json:"kid,omitempty"`
	MLDSAPubkeyHex  string                     `json:"mldsa_pubkey_hex,omitempty"`
	DualSignature   *kcrypto.SignatureEnvelope `json:"dual_signature,omitempty"`
}

func preregDualDomain(mlPubHex string) string {
	return "kubona:prereg-v1:" + strings.ToLower(strings.TrimSpace(mlPubHex))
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
// timestamp with Ed25519 + ML-DSA-65 dual signatures.
func SignPreregistration(p *Preregistration, priv kcrypto.Ed25519PrivateKey) error {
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
	if len(priv) == kcrypto.Ed25519PrivateKeySize {
		msg := []byte("kubona:prereg:v1:" + p.SessionID + ":" + p.ID + ":" + p.SpecHash + ":" + p.CommittedAt)
		pub := priv.Public().(kcrypto.Ed25519PublicKey)
		pubHex := hex.EncodeToString(pub)
		kid := "ed25519:" + pubHex[:16]
		sig, _ := kcrypto.SignEd25519(priv, msg)
		p.SignerPubkeyHex = pubHex
		p.SignatureHex = hex.EncodeToString(sig)
		if mlPriv, err := kcrypto.DeriveMLDSA65FromEd25519Seed(priv.Seed()); err == nil {
			mlPubHex := strings.ToLower(hex.EncodeToString(mlPriv.PublicKey().Bytes()))
			if env, err := kcrypto.SignDual(preregDualDomain(mlPubHex), msg, kid, priv, mlPriv); err == nil {
				p.Alg = []string{kcrypto.AlgEd25519, kcrypto.AlgMLDSA65}
				p.Kid = kid
				p.MLDSAPubkeyHex = mlPubHex
				p.DualSignature = env
			}
		}
	}
	return nil
}

// VerifyPreregistrationSignature verifies the Ed25519 seal and optional dual
// Ed25519+ML-DSA-65 envelope on a preregistration. Legacy Ed25519-only rows
// remain valid; incomplete/tampered dual metadata refuses.
func VerifyPreregistrationSignature(p Preregistration) bool {
	if p.SpecHash == "" || p.SpecHash != CanonicalSpecHash(p) {
		return false
	}
	pub, perr := hex.DecodeString(strings.TrimSpace(p.SignerPubkeyHex))
	sig, serr := hex.DecodeString(strings.TrimSpace(p.SignatureHex))
	if perr != nil || len(pub) != kcrypto.Ed25519PublicKeySize || serr != nil || len(sig) != kcrypto.Ed25519SignatureSize {
		return false
	}
	msg := []byte("kubona:prereg:v1:" + p.SessionID + ":" + p.ID + ":" + p.SpecHash + ":" + p.CommittedAt)
	if err := kcrypto.VerifyLegacyEd25519(kcrypto.Ed25519PublicKey(pub), msg, sig); err != nil {
		return false
	}
	hasAny := len(p.Alg) > 0 || p.Kid != "" || p.MLDSAPubkeyHex != "" || p.DualSignature != nil
	if !hasAny {
		return true
	}
	if len(p.Alg) != 2 || p.Alg[0] != kcrypto.AlgEd25519 || p.Alg[1] != kcrypto.AlgMLDSA65 ||
		strings.TrimSpace(p.Kid) == "" || strings.TrimSpace(p.MLDSAPubkeyHex) == "" || p.DualSignature == nil {
		return false
	}
	if p.DualSignature.Domain != preregDualDomain(p.MLDSAPubkeyHex) || p.DualSignature.Kid != p.Kid {
		return false
	}
	mlPub, err := kcrypto.HexDecode(p.MLDSAPubkeyHex)
	if err != nil || len(mlPub) == 0 {
		return false
	}
	return kcrypto.VerifyDualEnvelopeRaw(p.DualSignature, msg, pub, mlPub) == nil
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
