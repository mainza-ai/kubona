package crypto

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
)

const sealedV2Prefix = "enc:v2:"

func secretKeyFromEnv() ([]byte, error) {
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

// SealSecretString seals a secret field as enc:v2:<base64(nonce||ciphertext)>
// with AAD context binding. Production refuses when KUBONA_SECRET_KEY is unset.
func SealSecretString(plain, aad string) (string, error) {
	if plain == "" {
		return "", nil
	}
	key, err := secretKeyFromEnv()
	if err != nil {
		return "", err
	}
	if key == nil {
		if os.Getenv("KUBONA_ENV") == "production" {
			return "", errors.New("KUBONA_SECRET_KEY is required in production to seal secrets at rest")
		}
		return plain, nil
	}
	nonce, ct, err := SealAEAD(key, []byte(plain), []byte(aad))
	if err != nil {
		return "", err
	}
	return sealedV2Prefix + base64.RawStdEncoding.EncodeToString(append(nonce, ct...)), nil
}

// OpenSecretString opens enc:v2 sealed values. Legacy enc:v1 and plaintext are
// handled by the caller's legacy reader where needed.
func OpenSecretString(stored, aad string) (string, error) {
	if !strings.HasPrefix(stored, sealedV2Prefix) {
		return stored, nil
	}
	key, err := secretKeyFromEnv()
	if err != nil {
		return "", err
	}
	if key == nil {
		return "", errors.New("sealed secret found but KUBONA_SECRET_KEY is unset")
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(stored, sealedV2Prefix))
	if err != nil {
		return "", fmt.Errorf("invalid sealed secret encoding: %w", err)
	}
	if len(raw) < 12 {
		return "", errors.New("sealed secret is truncated")
	}
	nonce, ct := raw[:12], raw[12:]
	plain, err := OpenAEAD(key, nonce, ct, []byte(aad))
	if err != nil {
		return "", err
	}
	return string(plain), nil
}
