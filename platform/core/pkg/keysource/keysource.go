// Package keysource resolves active signing keys from the versioned keyring,
// loading private material from sealed file, OpenBao KV-v2, or explicit
// transitional env references. It never logs private material and fails closed
// on permissions, missing/revoked keys, or public-key mismatch.
package keysource

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/egress"
	"github.com/mainza-ai/kubona/core/pkg/vault"
)

const (
	PurposeReviewer = "reviewer"
	PurposeResult   = "result"
	PurposeOperator = "operator"
	PurposeLease    = "lease"
	PurposeImport   = "import"
	PurposeWitness  = "witness"

	keyRefAADPrefix = "keyring:"
)

// Options tunes production safety. Zero values read deployment env when needed.
type Options struct {
	Production   bool
	AllowEnvKeys bool // explicit break-glass for refs of the form env:VAR
}

func defaultOptions(opt Options) Options {
	if !opt.Production {
		opt.Production = strings.EqualFold(strings.TrimSpace(os.Getenv("KUBONA_ENV")), "production")
	}
	if !opt.AllowEnvKeys {
		opt.AllowEnvKeys = strings.TrimSpace(os.Getenv("KUBONA_ALLOW_ENV_SIGNING_KEYS")) == "1"
	}
	return opt
}

// ActiveEd25519 resolves the newest active key for purpose+Ed25519 from the
// keyring at path, loads its private material, and verifies the recorded
// public key matches. Calling it per signature gives live rotation semantics.
func ActiveEd25519(path, purpose string, opt Options) (kid string, pub kcrypto.Ed25519PublicKey, priv kcrypto.Ed25519PrivateKey, err error) {
	purpose = strings.TrimSpace(purpose)
	if purpose == "" {
		return "", nil, nil, fmt.Errorf("keysource: purpose is required")
	}
	kr, err := kcrypto.LoadKeyring(path)
	if err != nil {
		return "", nil, nil, fmt.Errorf("keysource: load keyring: %w", err)
	}
	rec, err := kr.ActiveFor(purpose, kcrypto.AlgEd25519)
	if err != nil {
		return "", nil, nil, fmt.Errorf("keysource: %w", err)
	}
	pub, priv, err = loadRecordKey(rec, defaultOptions(opt))
	if err != nil {
		return "", nil, nil, err
	}
	return rec.Kid, pub, priv, nil
}

// ActiveEd25519Any resolves the first active key across ordered purposes
// (for example result then reviewer fallback).
func ActiveEd25519Any(path string, purposes []string, opt Options) (kid string, pub kcrypto.Ed25519PublicKey, priv kcrypto.Ed25519PrivateKey, err error) {
	if len(purposes) == 0 {
		return "", nil, nil, fmt.Errorf("keysource: at least one purpose is required")
	}
	kr, lerr := kcrypto.LoadKeyring(path)
	if lerr != nil {
		return "", nil, nil, fmt.Errorf("keysource: load keyring: %w", lerr)
	}
	opt = defaultOptions(opt)
	var lastErr error
	for _, purpose := range purposes {
		purpose = strings.TrimSpace(purpose)
		if purpose == "" {
			continue
		}
		rec, rerr := kr.ActiveFor(purpose, kcrypto.AlgEd25519)
		if rerr != nil {
			lastErr = rerr
			continue
		}
		p, s, kerr := loadRecordKey(rec, opt)
		if kerr != nil {
			return "", nil, nil, kerr
		}
		return rec.Kid, p, s, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no active Ed25519 signing keys")
	}
	return "", nil, nil, fmt.Errorf("keysource: %w", lastErr)
}

// ActiveSecret resolves the newest active symmetric/HMAC secret for
// purpose+alg from the keyring and enforces a minimum secret length. Used for
// lease/import HMAC keys; private_ref schemes are shared with Ed25519 keys.
func ActiveSecret(path, purpose, alg string, minLen int, opt Options) (kid, secret string, err error) {
	kr, err := kcrypto.LoadKeyring(path)
	if err != nil {
		return "", "", fmt.Errorf("keysource: load keyring: %w", err)
	}
	rec, err := kr.ActiveFor(strings.TrimSpace(purpose), strings.TrimSpace(alg))
	if err != nil {
		return "", "", fmt.Errorf("keysource: %w", err)
	}
	secret, err = resolveSecretRef(rec, defaultOptions(opt))
	if err != nil {
		return "", "", err
	}
	if minLen > 0 && len(secret) < minLen {
		return "", "", fmt.Errorf("keysource: key %s secret shorter than %d bytes", rec.Kid, minLen)
	}
	return rec.Kid, secret, nil
}

// VerifySecrets returns all usable secrets (active and verify-only, excluding
// revoked/retired) for purpose+alg keyed by kid, enforcing minLen. Any
// unresolvable/unsafe key fails closed.
func VerifySecrets(path, purpose, alg string, minLen int, opt Options) (map[string]string, error) {
	kr, err := kcrypto.LoadKeyring(path)
	if err != nil {
		return nil, err
	}
	opt = defaultOptions(opt)
	out := map[string]string{}
	for _, rec := range kr.Keys {
		if rec.Status != "active" && rec.Status != "verify-only" {
			continue
		}
		okP, okA := false, false
		for _, p := range rec.Purpose {
			if p == purpose {
				okP = true
				break
			}
		}
		for _, a := range rec.Alg {
			if a == alg {
				okA = true
				break
			}
		}
		if !okP || !okA {
			continue
		}
		secret, serr := resolveSecretRef(rec, opt)
		if serr != nil {
			return nil, serr
		}
		if minLen > 0 && len(secret) < minLen {
			return nil, fmt.Errorf("keysource: key %s secret shorter than %d bytes", rec.Kid, minLen)
		}
		out[rec.Kid] = secret
	}
	return out, nil
}

// VerifyEd25519Keys returns all usable verification public keys (active and
// verify-only, excluding revoked/retired) for purpose in the keyring. It fails
// closed on load errors; an empty list is a valid "no keys configured" result
// only when the keyring itself has no matching records (caller decides).
func VerifyEd25519Keys(path, purpose string) ([]kcrypto.Ed25519PublicKey, error) {
	kr, err := kcrypto.LoadKeyring(path)
	if err != nil {
		return nil, err
	}
	purpose = strings.TrimSpace(purpose)
	out := []kcrypto.Ed25519PublicKey{}
	for _, rec := range kr.Keys {
		if rec.Status != "active" && rec.Status != "verify-only" {
			continue
		}
		found := false
		for _, p := range rec.Purpose {
			if p == purpose {
				found = true
				break
			}
		}
		if !found {
			continue
		}
		algOK := false
		for _, a := range rec.Alg {
			if a == kcrypto.AlgEd25519 {
				algOK = true
				break
			}
		}
		if !algOK {
			continue
		}
		raw, herr := hex.DecodeString(strings.TrimSpace(rec.PublicKeys[kcrypto.AlgEd25519]))
		if herr != nil || len(raw) != kcrypto.Ed25519PublicKeySize {
			return nil, fmt.Errorf("keysource: key %s has invalid recorded Ed25519 public key", rec.Kid)
		}
		out = append(out, kcrypto.Ed25519PublicKey(raw))
	}
	return out, nil
}

func loadRecordKey(rec kcrypto.KeyRecord, opt Options) (kcrypto.Ed25519PublicKey, kcrypto.Ed25519PrivateKey, error) {
	if strings.TrimSpace(rec.Kid) == "" {
		return nil, nil, fmt.Errorf("keysource: empty kid")
	}
	if strings.TrimSpace(rec.PrivateRef) == "" {
		return nil, nil, fmt.Errorf("keysource: key %s has no private_ref", rec.Kid)
	}
	rawHex, err := resolveSecretRef(rec, opt)
	if err != nil {
		return nil, nil, err
	}
	raw, err := hex.DecodeString(strings.TrimSpace(rawHex))
	if err != nil {
		return nil, nil, fmt.Errorf("keysource: key %s private material is not hex", rec.Kid)
	}
	priv, err := kcrypto.Ed25519PrivateKeyFromBytes(raw)
	if err != nil {
		return nil, nil, fmt.Errorf("keysource: key %s: %w", rec.Kid, err)
	}
	pub, err := kcrypto.Ed25519PublicKeyFromPrivate(priv)
	if err != nil {
		return nil, nil, err
	}
	wantPubHex := strings.ToLower(strings.TrimSpace(rec.PublicKeys[kcrypto.AlgEd25519]))
	if wantPubHex == "" {
		return nil, nil, fmt.Errorf("keysource: key %s lacks recorded Ed25519 public key", rec.Kid)
	}
	if got := hex.EncodeToString(pub); got != wantPubHex {
		return nil, nil, fmt.Errorf("keysource: key %s private material does not match recorded public key", rec.Kid)
	}
	return pub, priv, nil
}

func resolveSecretRef(rec kcrypto.KeyRecord, opt Options) (string, error) {
	ref := strings.TrimSpace(rec.PrivateRef)
	switch {
	case strings.HasPrefix(ref, "file:"):
		path := strings.TrimPrefix(ref, "file:")
		if !filepath.IsAbs(path) {
			return "", fmt.Errorf("keysource: file private_ref must be absolute")
		}
		st, err := os.Stat(path)
		if err != nil {
			return "", fmt.Errorf("keysource: private key file %s: %w", path, err)
		}
		if st.IsDir() {
			return "", fmt.Errorf("keysource: private key path %s is a directory", path)
		}
		if st.Mode().Perm()&0o077 != 0 {
			return "", fmt.Errorf("keysource: private key file %s has unsafe permissions %o (want 0600)", path, st.Mode().Perm())
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		text := strings.TrimSpace(string(raw))
		if strings.HasPrefix(text, "enc:v2:") {
			plain, oerr := kcrypto.OpenSecretString(text, keyRefAADPrefix+rec.Kid)
			if oerr != nil {
				return "", fmt.Errorf("keysource: open sealed key %s: %w", rec.Kid, oerr)
			}
			return plain, nil
		}
		if opt.Production {
			return "", fmt.Errorf("keysource: unsealed private key file for %s refused in production (seal with enc:v2)", rec.Kid)
		}
		return text, nil
	case strings.HasPrefix(ref, "env:"):
		name := strings.TrimSpace(strings.TrimPrefix(ref, "env:"))
		if name == "" {
			return "", fmt.Errorf("keysource: empty env private_ref")
		}
		if opt.Production && !opt.AllowEnvKeys {
			return "", fmt.Errorf("keysource: env private_ref %s refused in production without KUBONA_ALLOW_ENV_SIGNING_KEYS=1", name)
		}
		val := strings.TrimSpace(os.Getenv(name))
		if val == "" {
			return "", fmt.Errorf("keysource: env %s is unset", name)
		}
		return val, nil
	case strings.HasPrefix(ref, "openbao:"):
		return resolveOpenBao(strings.TrimPrefix(ref, "openbao:"), rec.Kid)
	default:
		return "", fmt.Errorf("keysource: unsupported private_ref scheme in %q", ref)
	}
}

func resolveOpenBao(path, kid string) (string, error) {
	addr := strings.TrimSpace(os.Getenv("KUBONA_OPENBAO_ADDR"))
	if addr == "" {
		addr = strings.TrimSpace(os.Getenv("BAO_ADDR"))
	}
	if addr == "" {
		return "", fmt.Errorf("keysource: openbao private_ref requires KUBONA_OPENBAO_ADDR")
	}
	validated, err := egress.ValidateURL(addr)
	if err != nil {
		return "", fmt.Errorf("keysource: openbao address refused: %w", err)
	}
	token := strings.TrimSpace(os.Getenv("KUBONA_OPENBAO_TOKEN"))
	if token == "" {
		token = strings.TrimSpace(os.Getenv("BAO_TOKEN"))
	}
	roleID := strings.TrimSpace(os.Getenv("KUBONA_OPENBAO_ROLE_ID"))
	if roleID == "" {
		roleID = strings.TrimSpace(os.Getenv("BAO_ROLE_ID"))
	}
	secretID := strings.TrimSpace(os.Getenv("KUBONA_OPENBAO_SECRET_ID"))
	if secretID == "" {
		secretID = strings.TrimSpace(os.Getenv("BAO_SECRET_ID"))
	}
	cfg := vault.OpenBaoConfig{
		Addr: validated, RoleID: roleID, SecretID: secretID, Token: token,
		Timeout: 5 * time.Second, HTTPClient: egress.NewHTTPClient(5*time.Second, "openbao"),
	}
	client, err := vault.NewOpenBaoClient(cfg)
	if err != nil {
		return "", fmt.Errorf("keysource: openbao client: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	secret, err := client.GetSecret(ctx, strings.TrimLeft(strings.TrimSpace(path), "/"))
	if err != nil {
		return "", fmt.Errorf("keysource: openbao key %s: %w", kid, err)
	}
	for _, field := range []string{"private_key_hex", "seed_hex", "secret", "value"} {
		if v, ok := secret.Data[field].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), nil
		}
	}
	return "", fmt.Errorf("keysource: openbao secret for %s missing private_key_hex/seed_hex", kid)
}
