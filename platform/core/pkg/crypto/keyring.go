package crypto

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// KeyRecord is the public registry row for one key id (never contains private
// material; storage locators/secrets live in a sealed store or KMS).
type KeyRecord struct {
	Kid        string            `json:"kid"`
	Purpose    []string          `json:"purpose"`
	Alg        []string          `json:"alg"`
	Owner      string            `json:"owner"`
	Status     string            `json:"status"` // active | verify-only | retired | revoked
	CreatedAt  string            `json:"created_at"`
	RotatedAt  *string           `json:"rotated_at,omitempty"`
	NotAfter   *string           `json:"not_after,omitempty"`
	PublicKeys map[string]string `json:"public_keys"`
	PrivateRef string            `json:"private_ref,omitempty"`
}

// Keyring is a versioned public key registry.
type Keyring struct {
	Version int                  `json:"version"`
	Keys    map[string]KeyRecord `json:"keys"`
}

// NewKeyring creates an empty keyring.
func NewKeyring() *Keyring { return &Keyring{Version: 1, Keys: map[string]KeyRecord{}} }

// LoadKeyring reads a registry file fail-closed.
func LoadKeyring(path string) (*Keyring, error) {
	if st, serr := os.Stat(path); serr == nil && st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("crypto: keyring %s has unsafe permissions %o (want 0600)", path, st.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var kr Keyring
	if err := json.Unmarshal(raw, &kr); err != nil {
		return nil, fmt.Errorf("crypto: invalid keyring JSON: %w", err)
	}
	if kr.Version != 1 || kr.Keys == nil {
		return nil, fmt.Errorf("crypto: unsupported keyring version")
	}
	return &kr, nil
}

// Save writes atomically with 0600.
func (k *Keyring) Save(path string) error {
	raw, err := json.MarshalIndent(k, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".keyring-*.tmp")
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
	if _, err := tmp.Write(raw); err != nil {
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

// Register adds a new active record (refuses duplicate kid).
func (k *Keyring) Register(rec KeyRecord) error {
	if rec.Kid == "" || len(rec.Alg) == 0 || len(rec.Purpose) == 0 {
		return fmt.Errorf("crypto: key record needs kid, alg, purpose")
	}
	if k.Keys == nil {
		k.Keys = map[string]KeyRecord{}
	}
	if _, exists := k.Keys[rec.Kid]; exists {
		return fmt.Errorf("crypto: kid %q already registered", rec.Kid)
	}
	if rec.Status == "" {
		rec.Status = "active"
	}
	if rec.CreatedAt == "" {
		rec.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	k.Keys[rec.Kid] = rec
	return nil
}

// Rotate marks oldKid verify-only and registers newKid active.
func (k *Keyring) Rotate(oldKid string, rec KeyRecord) error {
	old, ok := k.Keys[oldKid]
	if !ok {
		return fmt.Errorf("crypto: unknown old kid %q", oldKid)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	old.Status = "verify-only"
	old.RotatedAt = &now
	k.Keys[oldKid] = old
	if rec.Kid == "" || rec.Kid == oldKid {
		return fmt.Errorf("crypto: rotation requires a new kid")
	}
	return k.Register(rec)
}

// Revoke marks a key revoked so it can no longer sign/verify under policy.
func (k *Keyring) Revoke(kid string) error {
	rec, ok := k.Keys[kid]
	if !ok {
		return fmt.Errorf("crypto: unknown kid %q", kid)
	}
	rec.Status = "revoked"
	k.Keys[kid] = rec
	return nil
}

// ActiveFor returns the newest active kid supporting purpose+alg.
func (k *Keyring) ActiveFor(purpose, alg string) (KeyRecord, error) {
	var best KeyRecord
	found := false
	for _, rec := range k.Keys {
		if rec.Status != "active" {
			continue
		}
		okP, okA := false, false
		for _, p := range rec.Purpose {
			if p == purpose {
				okP = true
			}
		}
		for _, a := range rec.Alg {
			if a == alg {
				okA = true
			}
		}
		if !okP || !okA {
			continue
		}
		if !found || rec.CreatedAt > best.CreatedAt {
			best, found = rec, true
		}
	}
	if !found {
		return KeyRecord{}, fmt.Errorf("crypto: no active key for purpose=%q alg=%q", purpose, alg)
	}
	return best, nil
}
