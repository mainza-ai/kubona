package llm

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Secrets at rest: provider API keys are the only sensitive fields in the
// llm_settings blob. When KUBONA_SECRET_KEY is configured (32-byte hex or
// base64), Save seals each key with AES-256-GCM; Load opens it. New writes
// use enc:v2: (algorithm-tagged, AAD context-bound); legacy enc:v1: rows stay
// readable. Without the variable, legacy plaintext remains readable in dev so
// an existing database is not bricked; production refuses plaintext writes.
const sealedPrefix = "enc:v2:"
const legacySealedPrefix = "enc:v1:"
const llmSecretAAD = "llm-provider-api-key:v1"

// HasSecretKey reports whether KUBONA_SECRET_KEY is configured and valid for
// AES-256-GCM credential sealing at rest. Never returns key bytes.
func HasSecretKey() bool {
	key, err := secretKey()
	return err == nil && key != nil
}

func secretKey() ([]byte, error) {
	raw := strings.TrimSpace(os.Getenv("KUBONA_SECRET_KEY"))
	if raw == "" {
		return nil, nil
	}
	if b, err := hex.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	return nil, errors.New("KUBONA_SECRET_KEY must be 32 bytes encoded as hex or base64")
}

func sealSecret(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	key, err := secretKey()
	if err != nil {
		return "", err
	}
	if key == nil {
		if os.Getenv("KUBONA_ENV") == "production" {
			return "", errors.New("KUBONA_SECRET_KEY is required in production to seal provider credentials at rest")
		}
		return plain, nil
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := gcm.Seal(nonce, nonce, []byte(plain), []byte(llmSecretAAD))
	return sealedPrefix + base64.RawStdEncoding.EncodeToString(out), nil
}

func openSecret(stored string) (string, error) {
	prefix := ""
	aad := []byte(nil)
	switch {
	case strings.HasPrefix(stored, sealedPrefix):
		prefix = sealedPrefix
		aad = []byte(llmSecretAAD)
	case strings.HasPrefix(stored, legacySealedPrefix):
		prefix = legacySealedPrefix
	default:
		return stored, nil
	}
	key, err := secretKey()
	if err != nil {
		return "", err
	}
	if key == nil {
		return "", errors.New("encrypted LLM secret found but KUBONA_SECRET_KEY is unset")
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(stored, prefix))
	if err != nil {
		return "", fmt.Errorf("invalid sealed secret encoding: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("sealed secret is truncated")
	}
	nonce, ciphertext := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return "", fmt.Errorf("sealed secret authentication failed: %w", err)
	}
	return string(plain), nil
}

func isSealedSecret(v string) bool {
	return strings.HasPrefix(v, sealedPrefix) || strings.HasPrefix(v, legacySealedPrefix)
}

// SecretPosture is the preflight view of provider secrets stored in the
// ledger. KeyConfigured means KUBONA_SECRET_KEY is present and valid; only
// stored keys are counted (env-only credentials never enter the ledger).
type SecretPosture struct {
	KeyConfigured bool
	Plaintext     int
	Sealed        int
}

// AuditSecretsAtRest reports whether stored provider credentials are
// sealed. It never returns or logs key material. A malformed settings blob
// is an error: preflight must not bless a state it cannot inspect.
func AuditSecretsAtRest(db *sql.DB) (SecretPosture, error) {
	var posture SecretPosture
	key, err := secretKey()
	if err != nil {
		return posture, err
	}
	posture.KeyConfigured = key != nil
	var raw string
	err = db.QueryRow("SELECT value_json FROM llm_settings WHERE key = 'active_settings'").Scan(&raw)
	if err == sql.ErrNoRows {
		return posture, nil
	}
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "no such table") {
			return posture, nil
		}
		return posture, err
	}
	var stored Settings
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return posture, fmt.Errorf("stored LLM settings are unparseable: %w", err)
	}
	for _, pc := range stored.Providers {
		if pc.APIKey == "" {
			continue
		}
		if isSealedSecret(pc.APIKey) {
			posture.Sealed++
		} else {
			posture.Plaintext++
		}
	}
	return posture, nil
}
