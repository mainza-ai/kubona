package api

// Detached dual-signed manuscript artifact manifests (E-06): Ed25519 +
// ML-DSA-65 over a deterministic manifest of every built artifact hash, plus
// RO-Crate/profile binding and non-secret X-Kubona-Signature-* headers.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

const (
	artifactSignatureSchema      = "kubona.manuscript.artifact_signature/v1"
	artifactSignaturePayloadPref = "kubona:manuscript:artifact:v1:"
	artifactSignatureDomainPref  = "kubona.manuscript.artifact.v1:"
	artifactSignatureAlgorithm   = "Ed25519+ML-DSA-65"
)

func artifactManifestFiles(ms *ledger.Manuscript) []map[string]any {
	type entry struct {
		name string
		sha  string
		size int64
	}
	entries := make([]entry, 0, len(ms.Artifacts))
	for _, a := range ms.Artifacts {
		if strings.TrimSpace(a.Name) == "" {
			continue
		}
		entries = append(entries, entry{a.Name, a.SHA256, a.Size})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })
	out := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		out = append(out, map[string]any{"name": e.name, "sha256": e.sha, "size": e.size})
	}
	return out
}

func artifactManifestBase(sessionID string, ms *ledger.Manuscript) map[string]any {
	return map[string]any{
		"schema":           artifactSignatureSchema,
		"manuscript_id":    ms.ID,
		"session_id":       sessionID,
		"title":            ms.Title,
		"content_hash":     ms.ContentHash,
		"build_hash":       ms.BuildHash,
		"ro_crate_profile": ROCRateProfile1_2,
		"license":          manuscriptLicense(ms),
		"files":            artifactManifestFiles(ms),
		"created_at":       ms.CreatedAt,
		"updated_at":       ms.UpdatedAt,
	}
}

func (s *Server) buildDetachedArtifactSignature(sessionID string, ms *ledger.Manuscript) (map[string]any, error) {
	if ms == nil {
		return nil, fmt.Errorf("manuscript is nil")
	}
	if len(ms.Artifacts) == 0 {
		return nil, fmt.Errorf("build_required: manuscript has no built artifacts")
	}
	signerPub, signerPriv, signerConfigured, signerErr := s.currentReviewerSigner()
	if signerErr != nil {
		return nil, fmt.Errorf("reviewer_key_unconfigured: %w", signerErr)
	}
	if len(signerPriv) == 0 || (!signerConfigured && !ephemeralAllowed()) {
		return nil, fmt.Errorf("reviewer_key_unconfigured: no commissioned reviewer key is configured for detached signatures")
	}
	manifest := artifactManifestBase(sessionID, ms)
	manifestRaw, err := json.Marshal(manifest)
	if err != nil {
		return nil, fmt.Errorf("artifact manifest marshal failed: %w", err)
	}
	sum := kcrypto.HashSHA256(manifestRaw)
	manifestSHA := strings.ToLower(kcrypto.HexEncode(sum[:]))
	mlPriv, err := kcrypto.DeriveMLDSA65FromEd25519Seed(signerPriv.Seed())
	if err != nil {
		return nil, fmt.Errorf("dual signer derivation failed: %w", err)
	}
	edPubHex := strings.ToLower(kcrypto.HexEncode(signerPub))
	mlPubRaw := mlPriv.PublicKey().Bytes()
	mlPubHex := strings.ToLower(kcrypto.HexEncode(mlPubRaw))
	domain := artifactSignatureDomainPref + mlPubHex
	payload := []byte(artifactSignaturePayloadPref + manifestSHA)
	kid := "ed25519:" + edPubHex[:16]
	env, err := kcrypto.SignDual(domain, payload, kid, signerPriv, mlPriv)
	if err != nil {
		return nil, fmt.Errorf("detached dual signing failed: %w", err)
	}
	if err := kcrypto.VerifyDualEnvelopeRaw(env, payload, signerPub, mlPubRaw); err != nil {
		return nil, fmt.Errorf("detached signature self-verification failed: %w", err)
	}
	return map[string]any{
		"schema":                    artifactSignatureSchema,
		"manuscript_id":             ms.ID,
		"session_id":                sessionID,
		"content_hash":              ms.ContentHash,
		"build_hash":                ms.BuildHash,
		"ro_crate_profile":          ROCRateProfile1_2,
		"license":                   manuscriptLicense(ms),
		"manifest":                  manifest,
		"manifest_sha256":           manifestSHA,
		"signature_algorithm":       artifactSignatureAlgorithm,
		"signature_domain":          domain,
		"signature":                 env,
		"signer_ed25519_pubkey_hex": edPubHex,
		"signer_mldsa65_pubkey_hex": mlPubHex,
		"kid":                       kid,
		"signed":                    true,
		"trusted_signer":            s.reviewerKeyMatches(edPubHex),
		"main_pdf_sig":              "kubona:manuscript:artifact:v1:" + ms.ID + ":main.pdf",
	}, nil
}

func (s *Server) applyDetachedSignatureHeaders(w http.ResponseWriter, sessionID string, ms *ledger.Manuscript) {
	if w == nil || ms == nil {
		return
	}
	w.Header().Set("X-Kubona-Signature-Algorithm", artifactSignatureAlgorithm)
	w.Header().Set("X-Kubona-Signature-Detached", fmt.Sprintf("/api/sessions/%s/manuscripts/%s/detached-signature", sessionID, ms.ID))
	sig, err := s.buildDetachedArtifactSignature(sessionID, ms)
	if err != nil || sig == nil {
		w.Header().Set("X-Kubona-Signature-Available", "false")
		return
	}
	w.Header().Set("X-Kubona-Signature-Available", "true")
	w.Header().Set("X-Kubona-Signature-Manifest-SHA256", fmt.Sprint(sig["manifest_sha256"]))
	w.Header().Set("X-Kubona-Signature-Kid", fmt.Sprint(sig["kid"]))
	w.Header().Set("X-Kubona-Signature-Domain", fmt.Sprint(sig["signature_domain"]))
	w.Header().Set("X-Kubona-Signature-Pubkey-Ed25519", fmt.Sprint(sig["signer_ed25519_pubkey_hex"]))
	w.Header().Set("X-Kubona-Signature-Pubkey-ML-DSA-65", fmt.Sprint(sig["signer_mldsa65_pubkey_hex"]))
}

func (s *Server) handleManuscriptDetachedSignature(w http.ResponseWriter, r *http.Request, sessionID, id string) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "detached signature is GET-only (POST is equivalent)", nil)
		return
	}
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if err != nil {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	sig, berr := s.buildDetachedArtifactSignature(sessionID, ms)
	if berr != nil {
		if strings.Contains(berr.Error(), "build_required") {
			WriteAPIError(w, "build_required", berr.Error(), nil)
			return
		}
		WriteAPIError(w, "reviewer_key_unconfigured", berr.Error(), nil)
		return
	}
	s.setFAIRSignpostingHeaders(w, sessionID, ms)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, sig)
}

func verifyDetachedSignaturePayload(raw map[string]any, ms *ledger.Manuscript, sessionID string, artifactOverrides map[string]string) (bool, []string) {
	errs := []string{}
	if raw == nil {
		return false, []string{"detached signature payload missing"}
	}
	// Normalize through JSON so both wire-decoded payloads and direct Go-built
	// envelopes share identical shapes (slices vs []any, signature struct map).
	if rawBytes, merr := json.Marshal(raw); merr == nil {
		var normalized map[string]any
		if json.Unmarshal(rawBytes, &normalized) == nil && normalized != nil {
			raw = normalized
		}
	}
	if strings.TrimSpace(fmt.Sprint(raw["schema"])) != artifactSignatureSchema {
		errs = append(errs, "unsupported detached signature schema")
	}
	manifest, ok := raw["manifest"].(map[string]any)
	if !ok {
		// Try manifest_json string? no; fail closed
		return false, append(errs, "manifest object missing")
	}
	manifestRaw, merr := json.Marshal(manifest)
	if merr != nil {
		return false, append(errs, "manifest not serializable")
	}
	sum := kcrypto.HashSHA256(manifestRaw)
	expectedSHA := strings.ToLower(kcrypto.HexEncode(sum[:]))
	gotSHA := strings.ToLower(strings.TrimSpace(fmt.Sprint(raw["manifest_sha256"])))
	if gotSHA == "" || gotSHA != expectedSHA {
		errs = append(errs, "manifest_sha256 mismatch (manifest tampered or incomplete)")
	}
	edPubHex := strings.ToLower(strings.TrimSpace(fmt.Sprint(raw["signer_ed25519_pubkey_hex"])))
	mlPubHex := strings.ToLower(strings.TrimSpace(fmt.Sprint(raw["signer_mldsa65_pubkey_hex"])))
	domain := strings.TrimSpace(fmt.Sprint(raw["signature_domain"]))
	expectedDomain := artifactSignatureDomainPref + mlPubHex
	if domain == "" || domain != expectedDomain {
		errs = append(errs, "signature_domain does not bind the ML-DSA-65 signer key")
	}
	if edPubHex == "" || mlPubHex == "" {
		errs = append(errs, "signer public keys missing")
	}
	sigEnv, sigOK := raw["signature"].(map[string]any)
	if !sigOK || len(sigEnv) == 0 {
		errs = append(errs, "signature envelope missing")
	}
	if len(errs) == 0 {
		edRaw, eerr := decodeHexStrict(edPubHex)
		mlRaw, merr2 := decodeHexStrict(mlPubHex)
		if eerr != nil || merr2 != nil || len(edRaw) != 32 || len(mlRaw) == 0 {
			errs = append(errs, "invalid signer public key encoding")
		} else {
			payload := []byte(artifactSignaturePayloadPref + expectedSHA)
			envForVerify := &kcrypto.SignatureEnvelope{}
			// Re-marshal/unmarshal through the shared envelope type so Go's
			// canonical encoder checks field structure, never trusting raw bytes.
			rawEnv, _ := json.Marshal(sigEnv)
			if jerr := json.Unmarshal(rawEnv, envForVerify); jerr != nil {
				errs = append(errs, "signature envelope malformed")
			} else if verr := kcrypto.VerifyDualEnvelopeRaw(envForVerify, payload, edRaw, mlRaw); verr != nil {
				errs = append(errs, "dual signature verification failed: "+verr.Error())
			}
		}
	}
	// Bind manifest hashes to the stored manuscript artifacts. A tampered
	// manifest or artifact hash is a hard failure.
	if strings.TrimSpace(fmt.Sprint(manifest["manuscript_id"])) != ms.ID {
		errs = append(errs, "manifest manuscript_id mismatch")
	}
	if ch, _ := manifest["content_hash"].(string); ch != "" && ch != ms.ContentHash {
		errs = append(errs, "manifest content_hash mismatch")
	}
	expectedFiles := map[string]string{}
	for _, a := range ms.Artifacts {
		if a.Name != "" {
			expectedFiles[a.Name] = a.SHA256
		}
	}
	manifestFiles, _ := manifest["files"].([]any)
	seen := map[string]bool{}
	if len(manifestFiles) == 0 && len(expectedFiles) > 0 {
		errs = append(errs, "manifest files empty for a built manuscript")
	}
	for _, item := range manifestFiles {
		m, ok := item.(map[string]any)
		if !ok {
			errs = append(errs, "manifest file entry malformed")
			continue
		}
		name, _ := m["name"].(string)
		sha, _ := m["sha256"].(string)
		seen[name] = true
		if want, exists := expectedFiles[name]; !exists {
			errs = append(errs, fmt.Sprintf("manifest file %q not present in stored manuscript artifacts", name))
		} else if !strings.EqualFold(strings.TrimSpace(sha), strings.TrimSpace(want)) {
			errs = append(errs, fmt.Sprintf("manifest sha256 mismatch for %s", name))
		}
	}
	for name := range expectedFiles {
		if !seen[name] && len(manifestFiles) > 0 {
			errs = append(errs, fmt.Sprintf("stored artifact %q missing from signed manifest", name))
		}
	}
	for name, sha := range artifactOverrides {
		if want, ok := expectedFiles[name]; !ok {
			errs = append(errs, fmt.Sprintf("override artifact %q is not a stored artifact", name))
		} else if !strings.EqualFold(strings.TrimSpace(sha), strings.TrimSpace(want)) {
			errs = append(errs, fmt.Sprintf("tampered artifact bytes for %s: sha256 does not match signed manifest", name))
		}
	}
	return len(errs) == 0, errs
}

func decodeHexStrict(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s)%2 != 0 {
		return nil, fmt.Errorf("invalid hex")
	}
	out := make([]byte, len(s)/2)
	for i := 0; i < len(s); i += 2 {
		hi, ok1 := hexNibble(s[i])
		lo, ok2 := hexNibble(s[i+1])
		if !ok1 || !ok2 {
			return nil, fmt.Errorf("invalid hex character")
		}
		out[i/2] = (hi << 4) | lo
	}
	return out, nil
}

func hexNibble(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}

func (s *Server) handleManuscriptVerifySignature(w http.ResponseWriter, r *http.Request, sessionID, id string) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "verify-signature is POST-only", nil)
		return
	}
	if s.refuseIfDiskBlocked(w) {
		return
	}
	ms, err := s.ledger.GetManuscript(sessionID, id)
	if err != nil {
		WriteAPIError(w, "not_found", "unknown manuscript", nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 512*1024)
	var req struct {
		DetachedSignature map[string]any    `json:"detached_signature"`
		Signature         map[string]any    `json:"signature"`
		Manifest          map[string]any    `json:"manifest"`
		ArtifactHashes    map[string]string `json:"artifact_hashes"`
		ArtifactName      string            `json:"artifact_name"`
		ArtifactSHA256    string            `json:"artifact_sha256"`
	}
	raw, _ := ioReadAllLimit(r, 512*1024)
	if len(bytes.TrimSpace(raw)) > 0 {
		if jerr := json.Unmarshal(raw, &req); jerr != nil {
			WriteAPIError(w, "bad_request", "invalid verify-signature JSON: "+jerr.Error(), nil)
			return
		}
	}
	sig := req.DetachedSignature
	if sig == nil {
		sig = req.Signature
	}
	if sig == nil {
		built, berr := s.buildDetachedArtifactSignature(sessionID, ms)
		if berr != nil {
			WriteAPIError(w, "reviewer_key_unconfigured", berr.Error(), nil)
			return
		}
		sig = built
	} else if req.Manifest != nil {
		// Allow caller to supply a tampered/replacement manifest inside an
		// otherwise signed envelope; verification must reject it.
		sig = cloneMap(sig)
		sig["manifest"] = req.Manifest
	}
	overrides := req.ArtifactHashes
	if req.ArtifactName != "" || req.ArtifactSHA256 != "" {
		if overrides == nil {
			overrides = map[string]string{}
		}
		overrides[req.ArtifactName] = req.ArtifactSHA256
	}
	ok, errs := verifyDetachedSignaturePayload(sig, ms, sessionID, overrides)
	if !ok {
		WriteAPIError(w, "signature_invalid", "detached signature verification failed: "+strings.Join(errs, "; "), map[string]any{
			"verified": false, "signature_verified": false, "files_verified": false,
			"errors": errs, "manifest_sha256": sig["manifest_sha256"],
			"manuscript_id": ms.ID, "session_id": sessionID,
		})
		return
	}
	s.setFAIRSignpostingHeaders(w, sessionID, ms)
	signerEd, _ := sig["signer_ed25519_pubkey_hex"].(string)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "verified": true, "signature_verified": true, "files_verified": true,
		"manuscript_id": ms.ID, "session_id": sessionID,
		"content_hash": ms.ContentHash, "build_hash": ms.BuildHash,
		"manifest_sha256": sig["manifest_sha256"], "signature_domain": sig["signature_domain"],
		"kid": sig["kid"], "signature_algorithm": artifactSignatureAlgorithm,
		"signer_ed25519_pubkey_hex": signerEd,
		"signer_mldsa65_pubkey_hex": sig["signer_mldsa65_pubkey_hex"],
		"trusted_signer":            s.reviewerKeyMatches(signerEd),
		"errors":                    []string{},
	})
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// ioReadAllLimit reads at most limit bytes from a request body.
func ioReadAllLimit(r *http.Request, limit int64) ([]byte, error) {
	if r == nil || r.Body == nil {
		return nil, nil
	}
	return io.ReadAll(io.LimitReader(r.Body, limit))
}

var _ = time.Now
