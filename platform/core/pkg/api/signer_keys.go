package api

import (
	"fmt"
	"log/slog"
	"os"
	"strings"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/keysource"
)

func keyringPathFromEnv() string {
	return strings.TrimSpace(os.Getenv("KUBONA_KEYRING_PATH"))
}

// currentReviewerSigner resolves the live active reviewer signing key. When
// KUBONA_KEYRING_PATH is configured it reloads the keyring on every call so
// rotation/revocation takes effect without a daemon restart; otherwise it
// falls back to the statically loaded env key (or test-injected fields).
func (s *Server) currentReviewerSigner() (kcrypto.Ed25519PublicKey, kcrypto.Ed25519PrivateKey, bool, error) {
	if path := keyringPathFromEnv(); path != "" {
		kid, pub, priv, err := keysource.ActiveEd25519(path, keysource.PurposeReviewer, keysource.Options{})
		if err != nil {
			return nil, nil, false, fmt.Errorf("reviewer keyring resolution failed (kid=%s): %w", kid, err)
		}
		return pub, priv, true, nil
	}
	if s == nil {
		return nil, nil, false, fmt.Errorf("server unavailable")
	}
	pub := s.signerPubKey
	if len(pub) == 0 && len(s.signerPrivKey) == kcrypto.Ed25519PrivateKeySize {
		derived, derr := kcrypto.Ed25519PublicKeyFromPrivate(s.signerPrivKey)
		if derr != nil {
			return nil, nil, false, derr
		}
		pub = derived
	}
	return pub, s.signerPrivKey, s.reviewerKeyConfigured, nil
}

// currentResultSigner resolves the live result-signing key: keyring purpose
// "result" first, then "reviewer"; env fallback is handled by jobs.LoadResultSigningKey.
func (s *Server) currentResultSigner() (kcrypto.Ed25519PrivateKey, bool) {
	if path := keyringPathFromEnv(); path != "" {
		_, _, priv, err := keysource.ActiveEd25519Any(path, []string{keysource.PurposeResult, keysource.PurposeReviewer}, keysource.Options{})
		if err == nil {
			return priv, true
		}
		slog.Warn("[Kubona Core] result signer keyring resolution failed", "error", err)
		return nil, false
	}
	if s != nil && len(s.signerPrivKey) == kcrypto.Ed25519PrivateKeySize && (s.reviewerKeyConfigured || ephemeralAllowed()) {
		return s.signerPrivKey, true
	}
	return nil, false
}

// reviewerVerifyKeys returns all active + verify-only reviewer public keys so
// records signed before a rotation still verify until the old kid is revoked.
func (s *Server) reviewerVerifyKeys() []kcrypto.Ed25519PublicKey {
	if path := keyringPathFromEnv(); path != "" {
		keys, err := keysource.VerifyEd25519Keys(path, keysource.PurposeReviewer)
		if err != nil {
			slog.Warn("[Kubona Core] verify-key keyring resolution failed", "error", err)
			return nil
		}
		return keys
	}
	if s != nil {
		if len(s.signerPubKey) > 0 {
			return []kcrypto.Ed25519PublicKey{s.signerPubKey}
		}
		if len(s.signerPrivKey) == kcrypto.Ed25519PrivateKeySize {
			if derived, err := kcrypto.Ed25519PublicKeyFromPrivate(s.signerPrivKey); err == nil {
				return []kcrypto.Ed25519PublicKey{derived}
			}
		}
	}
	return nil
}

func (s *Server) isReviewerPublicKey(pubHex string) bool {
	want := strings.ToLower(strings.TrimSpace(pubHex))
	if want == "" {
		return false
	}
	for _, pub := range s.reviewerVerifyKeys() {
		if strings.EqualFold(kcrypto.HexEncode(pub), want) {
			return true
		}
	}
	return false
}

func (s *Server) activeReviewerPubHex() string {
	pub, _, ok, err := s.currentReviewerSigner()
	if err != nil || !ok || len(pub) == 0 {
		return ""
	}
	return kcrypto.HexEncode(pub)
}

// reviewerKeyConfiguredNow reports whether an active reviewer key currently
// resolves (keyring-aware; static env key when no keyring is configured).
func (s *Server) reviewerKeyConfiguredNow() bool {
	_, _, configured, err := s.currentReviewerSigner()
	return err == nil && configured
}

// reviewerKeyMatches reports whether pubHex identifies a commissioned
// reviewer signing/verification key (active or verify-only, never revoked).
func (s *Server) reviewerKeyMatches(pubHex string) bool {
	if keyringPathFromEnv() != "" {
		if !s.reviewerKeyConfiguredNow() && !s.isReviewerPublicKey(pubHex) {
			return false
		}
		return s.isReviewerPublicKey(pubHex)
	}
	return (s.reviewerKeyConfigured || ephemeralAllowed()) && s.isReviewerPublicKey(pubHex)
}

// signingKeyOrNil returns the live reviewer signing key, logging resolution
// failures (callers that require a signed result still fail closed when nil).
func (s *Server) signingKeyOrNil() kcrypto.Ed25519PrivateKey {
	_, priv, _, err := s.currentReviewerSigner()
	if err != nil {
		slog.Warn("[Kubona Core] signing key resolution failed", "error", err)
		return nil
	}
	return priv
}

// leaseHMACKey resolves the lease-signing HMAC secret: live keyring purpose
// "lease" alg HMAC-SHA256 when configured, else KUBONA_LEASE_HMAC_KEY (>=32).
func (s *Server) leaseHMACKey() (string, error) {
	if path := keyringPathFromEnv(); path != "" {
		_, secret, err := keysource.ActiveSecret(path, keysource.PurposeLease, kcrypto.AlgHMACSHA256, 32, keysource.Options{})
		if err != nil {
			return "", err
		}
		return secret, nil
	}
	key := strings.TrimSpace(os.Getenv("KUBONA_LEASE_HMAC_KEY"))
	if len(key) < 32 {
		return "", fmt.Errorf("lease signing key not configured: set KUBONA_LEASE_HMAC_KEY (min 32 chars) or keyring purpose=lease alg=HMAC-SHA256")
	}
	return key, nil
}
