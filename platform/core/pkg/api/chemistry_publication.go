package api

// Chemistry publication bundle build/verify/sign routes (C5.3).
//
// Build/verify proxy to the Python bridge's deterministic RO-Crate-like
// chemistry publication bundle builder/verifier. Signing requires the
// operator bearer and uses the server's commissioned reviewer dual
// Ed25519+ML-DSA-65 signer over the bundle hash, appends a sealed
// `chemistry_publication_signed` ledger event, and returns a detached
// signed envelope verifiable offline. No QPU/cloud spend is possible.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

const chemistrySignedPublicationSchema = "kubona.chemistry.signed_publication_bundle/v1"

func (s *Server) handleChemistryPublicationBuild(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeChemistryBody(w, r)
	if !ok {
		return
	}
	resultObj, okResult := body["result"].(map[string]any)
	problemObj, okProblem := body["problem"].(map[string]any)
	if !okResult || len(resultObj) == 0 || !okProblem || len(problemObj) == 0 {
		WriteAPIError(w, "bad_request", "publication build requires non-empty result and problem objects", nil)
		return
	}
	spec := map[string]any{
		"kind":   "chemistry_publication_build",
		"result": resultObj, "problem": problemObj,
	}
	if title, ok := body["title"].(string); ok {
		spec["title"] = title
	}
	if desc, ok := body["description"].(string); ok {
		spec["description"] = desc
	}
	if authors, ok := body["authors"].([]any); ok {
		spec["authors"] = authors
	}
	if license, ok := body["license"].(string); ok {
		spec["license"] = license
	}
	if identifier, ok := body["identifier"].(string); ok {
		spec["identifier"] = identifier
	}
	out, ok := s.chemistryInternalCall(w, r, spec, 60*time.Second)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleChemistryPublicationVerify(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeChemistryBody(w, r)
	if !ok {
		return
	}
	spec := map[string]any{"kind": "chemistry_publication_verify"}
	if signed, ok := body["signed_bundle"].(map[string]any); ok && len(signed) > 0 {
		spec["signed_bundle"] = signed
	} else if bundle, ok := body["bundle"].(map[string]any); ok && len(bundle) > 0 {
		spec["bundle"] = bundle
	} else {
		WriteAPIError(w, "bad_request", "publication verify requires a bundle or signed_bundle object", nil)
		return
	}
	out, ok := s.chemistryInternalCall(w, r, spec, 60*time.Second)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleChemistryPublicationSign(w http.ResponseWriter, r *http.Request) {
	// Signing uses the server's operator/reviewer key: only the operator
	// bearer (no lab tenant scope) may invoke it.
	if !s.hasExplicitOperatorBearer(r) {
		WriteAPIError(w, "forbidden", "publication signing requires the operator bearer (server reviewer key)", nil)
		return
	}
	body, ok := decodeChemistryBody(w, r)
	if !ok {
		return
	}
	bundle, okBundle := body["bundle"].(map[string]any)
	if !okBundle || len(bundle) == 0 {
		WriteAPIError(w, "bad_request", "publication sign requires a bundle object", nil)
		return
	}
	// Verify the deterministic bundle before signing anything.
	verifyOut, ok := s.chemistryInternalCall(w, r, map[string]any{
		"kind": "chemistry_publication_verify", "bundle": bundle,
	}, 30*time.Second)
	if !ok {
		return
	}
	if verified, _ := verifyOut["verified"].(bool); !verified {
		WriteAPIError(w, "bad_request", "publication bundle did not verify; refusing to sign", nil)
		return
	}
	sha := strings.ToLower(strings.TrimSpace(chemistryString(verifyOut["bundle_sha256"])))
	if !chemistrySHA256RE.MatchString(sha) {
		WriteAPIError(w, "internal", "verified bundle returned no valid bundle_sha256", nil)
		return
	}
	signerPub, signerPriv, signerConfigured, signerErr := s.currentReviewerSigner()
	if signerErr != nil || (!signerConfigured && !ephemeralAllowed()) || len(signerPriv) == 0 {
		msg := "no commissioned reviewer key is configured for publication signing"
		if signerErr != nil {
			msg = signerErr.Error()
		}
		WriteAPIError(w, "reviewer_key_unconfigured", msg, nil)
		return
	}
	mlPriv, err := kcrypto.DeriveMLDSA65FromEd25519Seed(signerPriv.Seed())
	if err != nil {
		WriteAPIError(w, "internal", "publication dual signer derivation failed: "+err.Error(), nil)
		return
	}
	edPubHex := strings.ToLower(kcrypto.HexEncode(signerPub))
	mlPubRaw := mlPriv.PublicKey().Bytes()
	mlPubHex := strings.ToLower(kcrypto.HexEncode(mlPubRaw))
	domain := "kubona.chemistry.publication.v1:" + mlPubHex
	payload := []byte("kubona:chemistry_publication:v1:" + sha)
	kid := "ed25519:" + edPubHex[:16]
	env, err := kcrypto.SignDual(domain, payload, kid, signerPriv, mlPriv)
	if err != nil {
		WriteAPIError(w, "internal", "publication dual signing failed: "+err.Error(), nil)
		return
	}
	if err := kcrypto.VerifyDualEnvelopeRaw(env, payload, signerPub, mlPubRaw); err != nil {
		WriteAPIError(w, "internal", "publication dual signature self-verification failed: "+err.Error(), nil)
		return
	}
	signedBundle := map[string]any{
		"schema":                    chemistrySignedPublicationSchema,
		"bundle":                    bundle,
		"bundle_sha256":             sha,
		"signature_domain":          domain,
		"signature":                 env,
		"signer_ed25519_pubkey_hex": edPubHex,
		"signer_mldsa65_pubkey_hex": mlPubHex,
		"kid":                       kid,
		"signed":                    true,
	}
	rawEnv, err := json.Marshal(env)
	if err != nil {
		WriteAPIError(w, "internal", "publication signature encoding failed", nil)
		return
	}
	_ = rawEnv
	eventPayload := map[string]any{
		"bundle_sha256":             sha,
		"bundle_schema":             chemistryString(bundle["schema"]),
		"signature_domain":          domain,
		"kid":                       kid,
		"signer_ed25519_pubkey_hex": edPubHex,
		"signer_mldsa65_pubkey_hex": mlPubHex,
	}
	var eventID int64
	if s.ledger != nil {
		ev, lerr := s.ledger.AppendSignedEvent("chemistry-publication", "chemistry_publication_signed", eventPayload, signerPriv)
		if lerr != nil {
			if errors.Is(lerr, ledger.ErrManuscriptNotFound) {
				WriteAPIError(w, "internal", "publication ledger event failed", nil)
				return
			}
			WriteAPIError(w, "internal", "publication ledger event failed: "+lerr.Error(), nil)
			return
		}
		if ev != nil {
			eventID = ev.ID
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success":                   true,
		"kind":                      "chemistry_signed_publication_bundle",
		"signed":                    true,
		"bundle":                    bundle,
		"signed_bundle":             signedBundle,
		"bundle_sha256":             sha,
		"verified":                  true,
		"self_verified":             true,
		"signature_verified":        true,
		"signature_domain":          domain,
		"signature":                 env,
		"signer_ed25519_pubkey_hex": edPubHex,
		"signer_mldsa65_pubkey_hex": mlPubHex,
		"kid":                       kid,
		"ledger_event_id":           eventID,
		"measured":                  false,
		"hardware":                  false,
		"claimable":                 false,
		"evidence_class":            "signed_chemistry_publication_bundle",
		"limitations": fmt.Sprintf(
			"Detached dual Ed25519+ML-DSA-65 signature over deterministic bundle_sha256 %s; "+
				"offline verification requires the returned signer public keys or a trusted ledger "+
				"checkpoint. No external repository deposit was performed.", sha[:12],
		),
	})
}

// hasExplicitOperatorBearer checks the Authorization bearer itself, ignoring
// any ambient lab session cookie. A browser operator who is also signed into
// a lab session must still be able to present the operator bearer for
// server-reviewer-key signing; a lab-session-only cookie is refused.
func (s *Server) hasExplicitOperatorBearer(r *http.Request) bool {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		return false
	}
	clone := r.Clone(r.Context())
	clone.Header.Del("Cookie")
	tenant, _, code := s.checkAuth(clone)
	return code == http.StatusOK && tenant == ""
}
