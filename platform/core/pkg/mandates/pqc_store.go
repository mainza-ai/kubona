package mandates

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

// writeHybridRecipientKey writes the seeded private recipient key atomically
// with 0600 permissions. When seal is true the seed is sealed with enc:v2
// under KUBONA_SECRET_KEY; otherwise the raw seed is written (dev-only).
func writeHybridRecipientKey(path string, kp *HybridRecipientKeypair, seal bool) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	payload := kp.MarshalSeed()
	if seal {
		sealed, serr := kcrypto.SealSecretString(hex.EncodeToString(payload), "pqc-recipient-key:v1")
		if serr != nil {
			return serr
		}
		payload = []byte(sealed)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pqc-key-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return os.Chmod(path, 0o600)
}

// LoadHybridRecipientKeypair loads an existing persisted recipient key with
// the same fail-closed rules as the server: unsafe permissions refuse, sealed
// files require KUBONA_SECRET_KEY, production refuses unsealed legacy seeds,
// and legacy formats are migrated to sealed hybrid v2 when a secret key is
// available.
func LoadHybridRecipientKeypair(path string, production bool, secretKey string) (*HybridRecipientKeypair, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, fmt.Errorf("persisted PQC keypair path is empty")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if st, serr := os.Stat(path); serr == nil && st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("persisted PQC keypair %s has unsafe permissions %o (want 0600)", path, st.Mode().Perm())
	}
	secretKey = strings.TrimSpace(secretKey)
	trimmed := strings.TrimSpace(string(raw))
	var seedPayload []byte
	wasSealed := false
	if strings.HasPrefix(trimmed, "enc:v2:") {
		wasSealed = true
		if secretKey == "" {
			return nil, fmt.Errorf("persisted PQC keypair at %s is sealed but KUBONA_SECRET_KEY is unset", path)
		}
		plain, oerr := kcrypto.OpenSecretString(trimmed, "pqc-recipient-key:v1")
		if oerr != nil {
			return nil, fmt.Errorf("persisted PQC keypair at %s cannot be unsealed: %w", path, oerr)
		}
		decoded, derr := hex.DecodeString(plain)
		if derr != nil {
			return nil, fmt.Errorf("persisted PQC keypair at %s has invalid hex payload", path)
		}
		seedPayload = decoded
	} else {
		if production && secretKey == "" {
			return nil, fmt.Errorf("unsealed legacy PQC keypair at %s refused in production: set KUBONA_SECRET_KEY for sealed migration", path)
		}
		seedPayload = raw
	}
	kp, perr := ParseHybridRecipientKeypair(seedPayload)
	if perr != nil {
		return nil, fmt.Errorf("invalid persisted PQC keypair at %s: %w", path, perr)
	}
	isHybridFormat := strings.HasPrefix(strings.TrimSpace(string(seedPayload)), HybridRecipientSeedTag+":")
	if !isHybridFormat || !wasSealed {
		if secretKey != "" {
			if werr := writeHybridRecipientKey(path, kp, true); werr != nil {
				return nil, fmt.Errorf("persisted PQC keypair migration failed: %w", werr)
			}
		} else if production {
			return nil, fmt.Errorf("persisted PQC keypair at %s requires sealed hybrid migration (set KUBONA_SECRET_KEY)", path)
		}
	}
	return kp, nil
}

// LoadOrCreateHybridRecipientKeypair loads a persisted key when present or
// creates and seals a new hybrid recipient key. An empty path creates an
// ephemeral in-memory keypair (development/tests only).
func LoadOrCreateHybridRecipientKeypair(path string, production bool, secretKey string) (*HybridRecipientKeypair, error) {
	path = strings.TrimSpace(path)
	secretKey = strings.TrimSpace(secretKey)
	if path == "" {
		return GenerateHybridRecipientKeypair()
	}
	kp, err := LoadHybridRecipientKeypair(path, production, secretKey)
	if err == nil {
		return kp, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	kp, gerr := GenerateHybridRecipientKeypair()
	if gerr != nil {
		return nil, gerr
	}
	seal := secretKey != ""
	if !seal && production {
		return nil, fmt.Errorf("KUBONA_SECRET_KEY is required in production to seal the PQC recipient key")
	}
	if werr := writeHybridRecipientKey(path, kp, seal); werr != nil {
		return nil, werr
	}
	return kp, nil
}
