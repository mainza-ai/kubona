// Package archivalsign implements long-term archival co-signatures using the
// OpenSSL 3.5+ CLI for the standardized FIPS 204/205 algorithms ML-DSA-65 and
// SLH-DSA-SHA2-128s. No custom cryptography is implemented here: OpenSSL owns
// keygen, signing and verification; this package only handles canonical
// encoding, file hygiene, and mandatory verification after signing.
package archivalsign

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

const (
	AlgMLDSA65     = "ML-DSA-65"
	AlgSLHDSA128s  = "SLH-DSA-SHA2-128s"
	BundleVersion  = 1
	BundleType     = "kubona.archive-signatures"
	ManifestType   = "kubona.archive-manifest"
	ManifestVer    = 1
	algorithmOrder = "ML-DSA-65,SLH-DSA-SHA2-128s"
)

// Bundle is a self-describing algorithm-tagged signature bundle over exact
// payload bytes (for releases, manuscript archives, or archival roots).
type Bundle struct {
	V          int               `json:"v"`
	Type       string            `json:"type"`
	Alg        []string          `json:"alg"`
	Kid        string            `json:"kid"`
	Digest     string            `json:"digest"`
	SignedAt   string            `json:"signed_at"`
	Signatures map[string]string `json:"signatures"`
	PublicKeys map[string]string `json:"public_keys"`
}

// Manifest is a deterministic file listing bound by a Bundle.
type Manifest struct {
	V     int            `json:"v"`
	Type  string         `json:"type"`
	Files []ManifestFile `json:"files"`
}

// ManifestFile records one archive member's relative path, SHA-256, and size.
type ManifestFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

func runOpenSSL(ctx context.Context, args []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "openssl", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 400 {
			msg = msg[:400]
		}
		return nil, fmt.Errorf("openssl %s failed: %w: %s", strings.Join(args[:min(2, len(args))], " "), err, msg)
	}
	return stdout.Bytes(), nil
}

func privateKeyFile(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("archivalsign: private key path is required")
	}
	st, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("archivalsign: private key %s: %w", path, err)
	}
	if st.IsDir() {
		return "", fmt.Errorf("archivalsign: private key %s is a directory", path)
	}
	if st.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("archivalsign: private key %s has unsafe permissions %o (want 0600)", path, st.Mode().Perm())
	}
	return path, nil
}

func withTempFile(dir, name string, data []byte) (string, error) {
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		return "", err
	}
	return p, nil
}

func signVerified(alg, keyPath string, payload []byte) (string, []byte, error) {
	keyPath, err := privateKeyFile(keyPath)
	if err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp("", "kubona-archivalsign-*")
	if err != nil {
		return "", nil, err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	src, err := withTempFile(dir, "payload.bin", payload)
	if err != nil {
		return "", nil, err
	}
	pub := filepath.Join(dir, "pub.pem")
	if _, err := runOpenSSL(ctx, []string{"pkey", "-in", keyPath, "-pubout", "-out", pub}); err != nil {
		return "", nil, err
	}
	sigPath := filepath.Join(dir, "sig.bin")
	if _, err := runOpenSSL(ctx, []string{"pkeyutl", "-sign", "-inkey", keyPath, "-rawin", "-in", src, "-out", sigPath}); err != nil {
		return "", nil, err
	}
	if _, err := runOpenSSL(ctx, []string{"pkeyutl", "-verify", "-pubin", "-inkey", pub, "-rawin", "-in", src, "-sigfile", sigPath}); err != nil {
		return "", nil, fmt.Errorf("archivalsign: %s self-verification failed: %w", alg, err)
	}
	sig, err := os.ReadFile(sigPath)
	if err != nil {
		return "", nil, err
	}
	pubPEM, err := os.ReadFile(pub)
	if err != nil {
		return "", nil, err
	}
	if len(sig) == 0 || len(pubPEM) == 0 {
		return "", nil, fmt.Errorf("archivalsign: %s produced empty signature/public key", alg)
	}
	return base64.StdEncoding.EncodeToString(sig), pubPEM, nil
}

func verifyRaw(alg string, payload, sig []byte, pubPEM []byte) error {
	if len(payload) == 0 {
		return fmt.Errorf("archivalsign: empty payload")
	}
	if len(sig) == 0 || len(pubPEM) == 0 {
		return fmt.Errorf("archivalsign: %s missing signature or public key", alg)
	}
	dir, err := os.MkdirTemp("", "kubona-archivalverify-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	src, err := withTempFile(dir, "payload.bin", payload)
	if err != nil {
		return err
	}
	pub, err := withTempFile(dir, "pub.pem", pubPEM)
	if err != nil {
		return err
	}
	sigPath, err := withTempFile(dir, "sig.bin", sig)
	if err != nil {
		return err
	}
	if _, err := runOpenSSL(ctx, []string{"pkeyutl", "-verify", "-pubin", "-inkey", pub, "-rawin", "-in", src, "-sigfile", sigPath}); err != nil {
		return fmt.Errorf("archivalsign: %s verification failed: %w", alg, err)
	}
	return nil
}

// SignBundle signs payload with both ML-DSA-65 and SLH-DSA-SHA2-128s and
// returns a deterministic versioned bundle. It self-verifies both signatures
// before returning anything, and refuses group/world-readable private keys.
func SignBundle(payload []byte, kid, mldsaKeyPath, slhdsaKeyPath string) (*Bundle, error) {
	if len(payload) == 0 {
		return nil, fmt.Errorf("archivalsign: payload is empty")
	}
	kid = strings.TrimSpace(kid)
	if kid == "" {
		return nil, fmt.Errorf("archivalsign: kid is required")
	}
	keys := map[string]string{
		AlgMLDSA65:    mldsaKeyPath,
		AlgSLHDSA128s: slhdsaKeyPath,
	}
	b := &Bundle{
		V: BundleVersion, Type: BundleType,
		Alg: []string{AlgMLDSA65, AlgSLHDSA128s}, Kid: kid,
		Digest:     "sha256:" + hex.EncodeToString(sha256Sum(payload)),
		SignedAt:   time.Now().UTC().Format(time.RFC3339),
		Signatures: map[string]string{}, PublicKeys: map[string]string{},
	}
	for _, alg := range b.Alg {
		sigB64, pubPEM, err := signVerified(alg, keys[alg], payload)
		if err != nil {
			return nil, err
		}
		b.Signatures[alg] = sigB64
		b.PublicKeys[alg] = string(pubPEM)
	}
	if err := VerifyBundle(b, payload, nil); err != nil {
		return nil, err
	}
	return b, nil
}

// SignSLHDSA creates a standalone SLH-DSA-SHA2-128s co-signature.
func SignSLHDSA(payload []byte, keyPath string) (sigB64 string, pubPEM []byte, err error) {
	if len(payload) == 0 {
		return "", nil, fmt.Errorf("archivalsign: payload is empty")
	}
	return signVerified(AlgSLHDSA128s, keyPath, payload)
}

// VerifySLHDSA verifies a standalone SLH-DSA-SHA2-128s co-signature.
func VerifySLHDSA(payload []byte, sigB64 string, pubPEM []byte) error {
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sigB64))
	if err != nil || len(sig) == 0 {
		return fmt.Errorf("archivalsign: invalid SLH-DSA signature encoding")
	}
	return verifyRaw(AlgSLHDSA128s, payload, sig, pubPEM)
}

// VerifyBundle verifies a dual ML-DSA-65 + SLH-DSA-SHA2-128s bundle over exact
// payload bytes. When pinnedPubs maps an algorithm to a PEM public key, that
// pinned key is authoritative (and any embedded key must match it); without a
// pinned key the embedded key is used.
func VerifyBundle(b *Bundle, payload []byte, pinnedPubs map[string][]byte) error {
	if b == nil {
		return fmt.Errorf("archivalsign: bundle is nil")
	}
	if b.V != BundleVersion || b.Type != BundleType {
		return fmt.Errorf("archivalsign: unsupported bundle version/type")
	}
	if len(b.Alg) != 2 || b.Alg[0] != AlgMLDSA65 || b.Alg[1] != AlgSLHDSA128s {
		return fmt.Errorf("archivalsign: bundle algorithm list must be [%s]", algorithmOrder)
	}
	if strings.TrimSpace(b.Kid) == "" {
		return fmt.Errorf("archivalsign: bundle kid is required")
	}
	wantDigest := "sha256:" + hex.EncodeToString(sha256Sum(payload))
	if b.Digest != wantDigest {
		return fmt.Errorf("archivalsign: payload digest mismatch")
	}
	for _, alg := range b.Alg {
		sigB64 := strings.TrimSpace(b.Signatures[alg])
		if sigB64 == "" {
			return fmt.Errorf("archivalsign: missing %s signature", alg)
		}
		sig, err := base64.StdEncoding.DecodeString(sigB64)
		if err != nil || len(sig) == 0 {
			return fmt.Errorf("archivalsign: invalid %s signature encoding", alg)
		}
		var pubPEM []byte
		if pinned, ok := pinnedPubs[alg]; ok && len(pinned) > 0 {
			pubPEM = pinned
			if embedded := strings.TrimSpace(b.PublicKeys[alg]); embedded != "" && embedded != strings.TrimSpace(string(pubPEM)) {
				return fmt.Errorf("archivalsign: %s embedded public key differs from pinned key", alg)
			}
		} else {
			embedded := b.PublicKeys[alg]
			if strings.TrimSpace(embedded) == "" {
				return fmt.Errorf("archivalsign: no %s public key in bundle", alg)
			}
			pubPEM = []byte(embedded)
		}
		if err := verifyRaw(alg, payload, sig, pubPEM); err != nil {
			return err
		}
	}
	return nil
}

// BuildManifest walks dir and returns canonical manifest bytes for every
// regular file except excluded base names (archive-manifest.json /
// archive-signatures.json). Paths are slash-normalized, relative, sorted, and
// must not escape the root or traverse symlinks.
func BuildManifest(dir string, exclude ...string) ([]byte, *Manifest, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, nil, err
	}
	skip := map[string]bool{}
	for _, e := range exclude {
		skip[e] = true
	}
	m := &Manifest{V: ManifestVer, Type: ManifestType, Files: []ManifestFile{}}
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if path == root {
			return nil
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil {
			return rerr
		}
		rel = filepath.ToSlash(rel)
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("archivalsign: symlink refused in archive: %s", rel)
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("archivalsign: non-regular file refused in archive: %s", rel)
		}
		if skip[rel] {
			return nil
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		m.Files = append(m.Files, ManifestFile{
			Path: rel, SHA256: hex.EncodeToString(sha256Sum(raw)), Size: int64(len(raw)),
		})
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	sortManifestFiles(m.Files)
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return append(raw, '\n'), m, nil
}

// BuildManifestFiles returns canonical manifest bytes for an in-memory
// archive map (HTTP ZIP exports). Names must be relative slash paths with no
// traversal; excluded names are omitted from the manifest.
func BuildManifestFiles(files map[string][]byte, exclude ...string) ([]byte, *Manifest, error) {
	if len(files) == 0 {
		return nil, nil, fmt.Errorf("archivalsign: archive has no files")
	}
	skip := map[string]bool{}
	for _, e := range exclude {
		skip[e] = true
	}
	m := &Manifest{V: ManifestVer, Type: ManifestType, Files: []ManifestFile{}}
	for name, data := range files {
		if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") ||
			strings.Contains(name, "..") || filepath.IsAbs(name) {
			return nil, nil, fmt.Errorf("archivalsign: unsafe archive path %q", name)
		}
		if skip[name] {
			continue
		}
		m.Files = append(m.Files, ManifestFile{
			Path: name, SHA256: hex.EncodeToString(sha256Sum(data)), Size: int64(len(data)),
		})
	}
	sortManifestFiles(m.Files)
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return append(raw, '\n'), m, nil
}

// VerifyManifest checks dir against manifest bytes and rejects traversal,
// duplicates, hash/size mismatches, and missing files. Extra files not in the
// manifest are tolerated as long as the manifest itself verifies, but every
// manifest entry must be present and byte-identical.
func VerifyManifest(dir string, manifestBytes []byte) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(manifestBytes, &m); err != nil {
		return nil, fmt.Errorf("archivalsign: manifest JSON invalid: %w", err)
	}
	if m.V != ManifestVer || m.Type != ManifestType {
		return nil, fmt.Errorf("archivalsign: unsupported manifest version/type")
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, f := range m.Files {
		if f.Path == "" || strings.HasPrefix(f.Path, "/") || strings.Contains(f.Path, "\\") ||
			strings.Contains(f.Path, "..") || filepath.IsAbs(f.Path) {
			return nil, fmt.Errorf("archivalsign: unsafe manifest path %q", f.Path)
		}
		if seen[f.Path] {
			return nil, fmt.Errorf("archivalsign: duplicate manifest path %q", f.Path)
		}
		seen[f.Path] = true
		full := filepath.Join(root, filepath.FromSlash(f.Path))
		st, serr := os.Lstat(full)
		if serr != nil {
			return nil, fmt.Errorf("archivalsign: manifest file %q: %w", f.Path, serr)
		}
		if !st.Mode().IsRegular() {
			return nil, fmt.Errorf("archivalsign: manifest file %q is not a regular file", f.Path)
		}
		raw, rerr := os.ReadFile(full)
		if rerr != nil {
			return nil, rerr
		}
		if int64(len(raw)) != f.Size {
			return nil, fmt.Errorf("archivalsign: manifest file %q size mismatch: got %d want %d", f.Path, len(raw), f.Size)
		}
		if got := hex.EncodeToString(sha256Sum(raw)); got != f.SHA256 {
			return nil, fmt.Errorf("archivalsign: manifest file %q sha256 mismatch: got %s want %s", f.Path, got, f.SHA256)
		}
	}
	return &m, nil
}

func sha256Sum(data []byte) []byte {
	sum := kcrypto.HashSHA256(data)
	return sum[:]
}

func sortManifestFiles(files []ManifestFile) {
	// Small local insertion sort keeps this package dependency-light while
	// guaranteeing canonical path order.
	for i := 1; i < len(files); i++ {
		for j := i; j > 0 && files[j].Path < files[j-1].Path; j-- {
			files[j], files[j-1] = files[j-1], files[j]
		}
	}
}
