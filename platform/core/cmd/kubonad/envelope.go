package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

type envelopePrivateKeyFile struct {
	V      int      `json:"v"`
	Type   string   `json:"type"`
	Kid    string   `json:"kid"`
	Alg    []string `json:"alg"`
	Sealed string   `json:"sealed"`
}

type envelopeRecipientsFile struct {
	V          int                       `json:"v"`
	Type       string                    `json:"type"`
	Recipients []kcrypto.RecipientPublic `json:"recipients"`
}

type envelopeSeedPayload struct {
	X25519Seed   string `json:"x25519_seed"`
	MLKEM768Seed string `json:"mlkem768_seed"`
}

const envelopeKeyAADPrefix = "kubona-envelope-recipient-key:v1:"

func runEnvelope(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: kubonad envelope <keygen|encrypt|decrypt> [flags]")
		return 2
	}
	switch args[0] {
	case "keygen":
		return runEnvelopeKeygen(args[1:])
	case "encrypt":
		return runEnvelopeEncrypt(args[1:])
	case "decrypt":
		return runEnvelopeDecrypt(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "unknown envelope subcommand %q\n", args[0])
		return 2
	}
}

func runEnvelopeKeygen(args []string) int {
	fs := flag.NewFlagSet("envelope keygen", flag.ContinueOnError)
	kid := fs.String("kid", "", "recipient key id (required)")
	keyFile := fs.String("key-file", "", "private sealed key output path (required, 0600)")
	recipientsFile := fs.String("recipients-file", "", "public recipients JSON output path (required)")
	force := fs.Bool("force", false, "overwrite existing output files")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*kid) == "" || *keyFile == "" || *recipientsFile == "" {
		fmt.Fprintln(os.Stderr, "envelope keygen requires --kid, --key-file, and --recipients-file")
		return 2
	}
	if !*force {
		for _, p := range []string{*keyFile, *recipientsFile} {
			if _, err := os.Stat(p); err == nil {
				fmt.Fprintf(os.Stderr, "error: refusing to overwrite existing %s (use --force)\n", p)
				return 1
			}
		}
	}
	if strings.TrimSpace(os.Getenv("KUBONA_SECRET_KEY")) == "" {
		fmt.Fprintln(os.Stderr, "error: KUBONA_SECRET_KEY is required to seal the envelope private key")
		return 1
	}
	rk, err := kcrypto.GenerateRecipientKey(*kid)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: keygen:", err)
		return 1
	}
	xSeed, mlSeed := rk.MarshalSeeds()
	payload, err := json.Marshal(envelopeSeedPayload{
		X25519Seed: kcrypto.B64(xSeed), MLKEM768Seed: kcrypto.B64(mlSeed),
	})
	if err != nil {
		return 1
	}
	sealed, err := kcrypto.SealSecretString(string(payload), envelopeKeyAADPrefix+*kid)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: seal envelope key:", err)
		return 1
	}
	if !strings.HasPrefix(sealed, "enc:v2:") {
		fmt.Fprintln(os.Stderr, "error: envelope private key was not sealed (enc:v2 expected)")
		return 1
	}
	priv := envelopePrivateKeyFile{
		V: 1, Type: "kubona.envelope-recipient-key", Kid: *kid,
		Alg: []string{"X25519", "ML-KEM-768"}, Sealed: sealed,
	}
	pub := envelopeRecipientsFile{
		V: 1, Type: "kubona.envelope-recipients",
		Recipients: []kcrypto.RecipientPublic{rk.Public()},
	}
	if err := writeEnvelopeJSON(*keyFile, &priv, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "error: write private key:", err)
		return 1
	}
	if err := writeEnvelopeJSON(*recipientsFile, &pub, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "error: write recipients file:", err)
		return 1
	}
	fmt.Printf("envelope-key: kid=%s fingerprint=%s\n", rk.Kid, rk.Public().Fingerprint)
	return 0
}

func writeEnvelopeJSON(path string, v any, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".envelope-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

func loadEnvelopeRecipients(path string) ([]kcrypto.RecipientPublic, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var file envelopeRecipientsFile
	if err := json.Unmarshal(raw, &file); err == nil && len(file.Recipients) > 0 {
		return file.Recipients, nil
	}
	var list []kcrypto.RecipientPublic
	if err := json.Unmarshal(raw, &list); err == nil && len(list) > 0 {
		return list, nil
	}
	var one kcrypto.RecipientPublic
	if err := json.Unmarshal(raw, &one); err == nil && one.Kid != "" {
		return []kcrypto.RecipientPublic{one}, nil
	}
	return nil, fmt.Errorf("unparseable recipients file %s", path)
}

func loadEnvelopePrivateKey(path string) (*kcrypto.RecipientKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if st, err := os.Stat(path); err == nil && st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("envelope private key %s has unsafe permissions %o (want 0600)", path, st.Mode().Perm())
	}
	var file envelopePrivateKeyFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("invalid envelope private key file: %w", err)
	}
	if file.V != 1 || file.Type != "kubona.envelope-recipient-key" || file.Kid == "" || !strings.HasPrefix(file.Sealed, "enc:v2:") {
		return nil, fmt.Errorf("unsupported envelope private key file")
	}
	payload, err := kcrypto.OpenSecretString(file.Sealed, envelopeKeyAADPrefix+file.Kid)
	if err != nil {
		return nil, fmt.Errorf("unseal envelope private key: %w", err)
	}
	var seeds envelopeSeedPayload
	if err := json.Unmarshal([]byte(payload), &seeds); err != nil {
		return nil, fmt.Errorf("invalid sealed envelope key payload")
	}
	xb, err1 := base64.StdEncoding.DecodeString(seeds.X25519Seed)
	mb, err2 := base64.StdEncoding.DecodeString(seeds.MLKEM768Seed)
	if err1 != nil || err2 != nil {
		return nil, fmt.Errorf("invalid sealed envelope seed encoding")
	}
	return kcrypto.ParseRecipientKey(file.Kid, xb, mb)
}

func runEnvelopeEncrypt(args []string) int {
	fs := flag.NewFlagSet("envelope encrypt", flag.ContinueOnError)
	inPath := fs.String("in", "", "plaintext input file (required)")
	outPath := fs.String("out", "", "encrypted envelope output file (required)")
	recipientsFile := fs.String("recipients-file", "", "recipients JSON file (required)")
	purpose := fs.String("purpose", "backup", "AAD purpose string")
	force := fs.Bool("force", false, "overwrite existing output file")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *inPath == "" || *outPath == "" || *recipientsFile == "" {
		fmt.Fprintln(os.Stderr, "envelope encrypt requires --in, --out, and --recipients-file")
		return 2
	}
	if *outPath == *inPath {
		fmt.Fprintln(os.Stderr, "error: --in and --out must differ")
		return 1
	}
	if !*force {
		if _, err := os.Stat(*outPath); err == nil {
			fmt.Fprintf(os.Stderr, "error: refusing to overwrite existing %s (use --force)\n", *outPath)
			return 1
		}
	}
	recipients, err := loadEnvelopeRecipients(*recipientsFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: recipients:", err)
		return 1
	}
	in, err := os.Open(*inPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: open input:", err)
		return 1
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: stat input:", err)
		return 1
	}
	if !st.Mode().IsRegular() {
		fmt.Fprintln(os.Stderr, "error: input must be a regular file")
		return 1
	}
	if err := os.MkdirAll(filepath.Dir(*outPath), 0o700); err != nil {
		fmt.Fprintln(os.Stderr, "error: output directory:", err)
		return 1
	}
	tmp, err := os.CreateTemp(filepath.Dir(*outPath), ".kbenv-*.tmp")
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: create output:", err)
		return 1
	}
	tmpName := tmp.Name()
	cleanup := func() { tmp.Close(); os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return 1
	}
	if err := kcrypto.SealEnvelopeStream(in, st.Size(), tmp, map[string]string{"purpose": *purpose}, recipients); err != nil {
		cleanup()
		fmt.Fprintln(os.Stderr, "error: encrypt:", err)
		return 1
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return 1
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return 1
	}
	if err := os.Rename(tmpName, *outPath); err != nil {
		os.Remove(tmpName)
		fmt.Fprintln(os.Stderr, "error: install output:", err)
		return 1
	}
	fmt.Printf("envelope: %s (%d bytes, %d recipient(s))\n", *outPath, st.Size(), len(recipients))
	return 0
}

func runEnvelopeDecrypt(args []string) int {
	fs := flag.NewFlagSet("envelope decrypt", flag.ContinueOnError)
	inPath := fs.String("in", "", "encrypted envelope input file (required)")
	outPath := fs.String("out", "", "plaintext output file (required)")
	keyFile := fs.String("key-file", "", "sealed private key file (required)")
	force := fs.Bool("force", false, "overwrite existing output file")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *inPath == "" || *outPath == "" || *keyFile == "" {
		fmt.Fprintln(os.Stderr, "envelope decrypt requires --in, --out, and --key-file")
		return 2
	}
	if *outPath == *inPath {
		fmt.Fprintln(os.Stderr, "error: --in and --out must differ")
		return 1
	}
	if !*force {
		if _, err := os.Stat(*outPath); err == nil {
			fmt.Fprintf(os.Stderr, "error: refusing to overwrite existing %s (use --force)\n", *outPath)
			return 1
		}
	}
	rk, err := loadEnvelopePrivateKey(*keyFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: key-file:", err)
		return 1
	}
	in, err := os.Open(*inPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: open input:", err)
		return 1
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(*outPath), 0o700); err != nil {
		fmt.Fprintln(os.Stderr, "error: output directory:", err)
		return 1
	}
	tmp, err := os.CreateTemp(filepath.Dir(*outPath), ".kbenv-plain-*.tmp")
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: create output:", err)
		return 1
	}
	tmpName := tmp.Name()
	cleanup := func() { tmp.Close(); os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return 1
	}
	if err := kcrypto.OpenEnvelopeStream(in, rk, tmp); err != nil {
		cleanup()
		fmt.Fprintln(os.Stderr, "error: decrypt:", err)
		return 1
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return 1
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return 1
	}
	if err := os.Rename(tmpName, *outPath); err != nil {
		os.Remove(tmpName)
		fmt.Fprintln(os.Stderr, "error: install output:", err)
		return 1
	}
	fmt.Printf("envelope: decrypted to %s (kid=%s)\n", *outPath, rk.Kid)
	return 0
}

// decryptEnvelopeToWriter decrypts a stream envelope file using a sealed
// private key file, writing plaintext to out (used by backup-status).
func decryptEnvelopeToWriter(envelopePath, keyPath string, out io.Writer) error {
	rk, err := loadEnvelopePrivateKey(keyPath)
	if err != nil {
		return err
	}
	f, err := os.Open(envelopePath)
	if err != nil {
		return err
	}
	defer f.Close()
	return kcrypto.OpenEnvelopeStream(f, rk, out)
}

// verifyEnvelopeHeader validates a stream envelope's magic/header without
// decrypting or buffering the ciphertext (constant-memory health check).
func verifyEnvelopeHeader(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open envelope backup: %w", err)
	}
	defer f.Close()
	magicBuf := make([]byte, len(kcrypto.StreamMagic))
	if _, err := io.ReadFull(f, magicBuf); err != nil || !bytes.Equal(magicBuf, kcrypto.StreamMagic) {
		return fmt.Errorf("backup %s is not a valid hybrid envelope (bad magic)", filepath.Base(path))
	}
	var lb [4]byte
	if _, err := io.ReadFull(f, lb[:]); err != nil {
		return fmt.Errorf("backup %s has truncated envelope header", filepath.Base(path))
	}
	n := int(lb[0])<<24 | int(lb[1])<<16 | int(lb[2])<<8 | int(lb[3])
	if n <= 0 || n > 4<<20 {
		return fmt.Errorf("backup %s has invalid envelope header length", filepath.Base(path))
	}
	hdrBytes := make([]byte, n)
	if _, err := io.ReadFull(f, hdrBytes); err != nil {
		return fmt.Errorf("backup %s has truncated envelope header", filepath.Base(path))
	}
	var hdr kcrypto.StreamHeader
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil {
		return fmt.Errorf("backup %s has invalid envelope header JSON", filepath.Base(path))
	}
	if hdr.V != 2 || hdr.Type != kcrypto.StreamEnvelopeType ||
		hdr.Suite != kcrypto.SuiteHybridV1 || hdr.KEM != kcrypto.KEMHybrid ||
		hdr.KDF != kcrypto.KDFHKDF384 || hdr.AEAD != kcrypto.AEADAES256GCM ||
		hdr.ChunkSize <= 0 || hdr.ChunkSize > 64<<20 || hdr.PlaintextSize < 0 {
		return fmt.Errorf("backup %s has unsupported/invalid envelope header", filepath.Base(path))
	}
	return nil
}

var _ = time.Now
