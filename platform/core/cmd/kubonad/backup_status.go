package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var backupStatusNameRE = regexp.MustCompile(`\.backup-(\d{8}T\d{6}Z)(?:\.age|\.kbenv)?$`)

type backupStatus struct {
	Dir         string `json:"dir"`
	Path        string `json:"path,omitempty"`
	Timestamp   string `json:"timestamp,omitempty"`
	AgeSeconds  int64  `json:"age_seconds,omitempty"`
	MaxAge      string `json:"max_age"`
	Encrypted   bool   `json:"encrypted"`
	Format      string `json:"format"`
	Verified    bool   `json:"integrity_verified"`
	Fresh       bool   `json:"fresh"`
	BackupCount int    `json:"backup_count"`
	LastSuccess string `json:"last_success,omitempty"`
	LastFailure string `json:"last_failure,omitempty"`
	Error       string `json:"error,omitempty"`
}

// kubonad backup-status --dir /abs/backups [--max-age 26h] [--json]
//
// Reports the newest verified backup age. It does not re-verify every file
// (that would read the whole ledger on every health probe); `backup` already
// verified the copy when it wrote it. Exits 1 when no backup exists or the
// newest is older than --max-age.
func runBackupStatus(args []string) int {
	fs := flag.NewFlagSet("backup-status", flag.ContinueOnError)
	dir := fs.String("dir", "", "absolute backup directory")
	maxAge := fs.Duration("max-age", 26*time.Hour, "maximum acceptable age of the newest backup")
	jsonOut := fs.Bool("json", false, "JSON output")
	verifyDecrypt := fs.Bool("verify-decrypt", false, "decrypt/authenticate the newest encrypted backup")
	ageIdentity := fs.String("age-identity", "", "age identity file for --verify-decrypt (default KUBONA_BACKUP_AGE_IDENTITY)")
	envelopeKey := fs.String("envelope-key-file", "", "sealed private key file for hybrid envelope --verify-decrypt (default KUBONA_BACKUP_ENVELOPE_KEY)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *dir == "" || !filepath.IsAbs(*dir) {
		fmt.Fprintln(os.Stderr, "error: --dir must be an absolute path")
		return 1
	}
	if *maxAge <= 0 {
		fmt.Fprintln(os.Stderr, "error: --max-age must be positive")
		return 1
	}
	st := inspectBackups(*dir, *maxAge)
	if *verifyDecrypt && st.Fresh {
		idPath := strings.TrimSpace(*ageIdentity)
		if idPath == "" {
			idPath = strings.TrimSpace(os.Getenv("KUBONA_BACKUP_AGE_IDENTITY"))
		}
		envKey := strings.TrimSpace(*envelopeKey)
		if envKey == "" {
			envKey = strings.TrimSpace(os.Getenv("KUBONA_BACKUP_ENVELOPE_KEY"))
		}
		if err := verifyNewestBackup(st, idPath, envKey); err != nil {
			st.Fresh = false
			st.Verified = false
			st.Error = "backup decrypt/authentication verification failed: " + err.Error()
		} else {
			st.Verified = true
		}
	}
	requireEncryption := os.Getenv("KUBONA_BACKUP_REQUIRE_ENCRYPTION") == "1"
	plaintextAck := os.Getenv("KUBONA_BACKUP_PLAINTEXT_ACK") == "1"
	if requireEncryption && !plaintextAck && st.Fresh && !st.Encrypted {
		st.Fresh = false
		st.Error = "newest backup is plaintext but KUBONA_BACKUP_REQUIRE_ENCRYPTION=1 (set KUBONA_BACKUP_AGE_RECIPIENT, or explicitly waive with KUBONA_BACKUP_PLAINTEXT_ACK=1)"
	}
	if *jsonOut {
		out, _ := json.MarshalIndent(st, "", "  ")
		fmt.Println(string(out))
	} else if st.Error != "" {
		fmt.Fprintln(os.Stderr, "backup-status:", st.Error)
	} else {
		enc := "plaintext"
		switch st.Format {
		case "age":
			enc = "age-encrypted"
		case "hybrid":
			enc = "hybrid-envelope-encrypted"
		}
		fmt.Printf("backup-status: %s\nnewest: %s\nage: %s\nmax-age: %s\nbackups: %d\n", enc, st.Path, time.Duration(st.AgeSeconds)*time.Second, st.MaxAge, st.BackupCount)
	}
	if !st.Fresh {
		return 1
	}
	return 0
}

func inspectBackups(dir string, maxAge time.Duration) backupStatus {
	st := backupStatus{Dir: dir, MaxAge: maxAge.String(), Fresh: false}
	entries, err := os.ReadDir(dir)
	if err != nil {
		st.Error = fmt.Sprintf("read backup directory: %v", err)
		return st
	}
	type candidate struct {
		path   string
		name   string
		at     time.Time
		format string
	}
	names := make(map[string]bool, len(entries))
	for _, e := range entries {
		names[e.Name()] = true
	}
	var found []candidate
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		m := backupStatusNameRE.FindStringSubmatch(entry.Name())
		if m == nil {
			continue
		}
		at, err := time.Parse("20060102T150405Z", m[1])
		if err != nil {
			continue
		}
		format := ""
		if strings.HasSuffix(entry.Name(), ".age") {
			format = "age"
		} else if strings.HasSuffix(entry.Name(), ".kbenv") {
			format = "hybrid"
		}
		// During encryption the plaintext temp and its encrypted output
		// briefly coexist; the encrypted artifact is authoritative, so do
		// not report the in-flight plaintext sibling as a plaintext backup.
		if format == "" && (names[entry.Name()+".age"] || names[entry.Name()+".kbenv"]) {
			continue
		}
		found = append(found, candidate{
			path: filepath.Join(dir, entry.Name()), name: entry.Name(), at: at, format: format,
		})
	}
	st.BackupCount = len(found)
	st.LastSuccess = readMarker(filepath.Join(dir, ".last-success"))
	st.LastFailure = readMarker(filepath.Join(dir, ".last-failure"))
	if len(found) == 0 {
		st.Error = "no backup files found"
		return st
	}
	sort.Slice(found, func(i, j int) bool { return found[i].at.After(found[j].at) })
	newest := found[0]
	st.Path = newest.path
	st.Timestamp = newest.at.UTC().Format(time.RFC3339)
	st.Format = newest.format
	st.Encrypted = newest.format != ""
	st.AgeSeconds = int64(time.Since(newest.at).Seconds())
	if st.AgeSeconds < 0 {
		st.AgeSeconds = 0
	}
	if err := verifyBackupIntegrity(newest.path, newest.format); err != nil {
		st.Fresh = false
		st.Error = err.Error()
		return st
	}
	st.Verified = true
	st.Fresh = time.Since(newest.at) <= maxAge
	if st.LastFailure != "" && st.LastFailure > st.LastSuccess {
		st.Fresh = false
		st.Error = "last backup attempt failed at " + st.LastFailure
	}
	return st
}

// verifyBackupIntegrity verifies the encrypted envelope header and, when a
// .sha256 receipt exists (always written by backup-loop), the file hash.
// KUBONA_BACKUP_REQUIRE_INTEGRITY=1 makes a missing receipt fatal (production
// compose default); legacy fixtures without a receipt remain readable in dev.
func verifyBackupIntegrity(path, format string) error {
	switch format {
	case "age":
		f, err := os.Open(path)
		if err != nil {
			return fmt.Errorf("open encrypted backup: %w", err)
		}
		var hdr [32]byte
		n, _ := f.Read(hdr[:])
		f.Close()
		if n == 0 || !strings.HasPrefix(string(hdr[:n]), "age-encryption.org/v1") {
			return fmt.Errorf("backup %s is not a valid age artifact (bad header)", filepath.Base(path))
		}
	case "hybrid":
		if err := verifyEnvelopeHeader(path); err != nil {
			return err
		}
	}
	sidecar := path + ".sha256"
	data, err := os.ReadFile(sidecar)
	if os.IsNotExist(err) {
		if os.Getenv("KUBONA_BACKUP_REQUIRE_INTEGRITY") == "1" {
			return fmt.Errorf("backup %s has no sha256 receipt", filepath.Base(path))
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("read backup sha256 receipt: %w", err)
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return fmt.Errorf("backup sha256 receipt is empty")
	}
	want := strings.ToLower(fields[0])
	got, _, err := fileSHA256(path)
	if err != nil {
		return fmt.Errorf("hash backup: %w", err)
	}
	if !strings.EqualFold(got, want) {
		return fmt.Errorf("backup %s sha256 receipt mismatch", filepath.Base(path))
	}
	return nil
}

// verifyNewestBackup performs an actual decrypt/authentication verification
// for --verify-decrypt. Plaintext backups are hash-verified; encrypted ones
// stream through `age -d` into SHA-256 and must match the receipt.
func verifyNewestBackup(st backupStatus, identityPath, envelopeKeyPath string) error {
	// First verify the encrypted file itself against its receipt/header, then
	// perform a full streaming decrypt/authentication pass.
	if err := verifyBackupIntegrity(st.Path, st.Format); err != nil {
		return err
	}
	if !st.Encrypted {
		return nil
	}
	if st.Format == "hybrid" {
		if envelopeKeyPath == "" {
			return fmt.Errorf("envelope private key required (--envelope-key-file or KUBONA_BACKUP_ENVELOPE_KEY)")
		}
		if err := decryptEnvelopeToWriter(st.Path, envelopeKeyPath, io.Discard); err != nil {
			return err
		}
		return nil
	}
	if identityPath == "" {
		return fmt.Errorf("age identity file required (--age-identity or KUBONA_BACKUP_AGE_IDENTITY)")
	}
	if _, err := os.Stat(identityPath); err != nil {
		return fmt.Errorf("age identity unreadable: %w", err)
	}
	cmd := exec.Command("age", "-d", "-i", identityPath, st.Path)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start age decrypt: %w", err)
	}
	_, copyErr := io.Copy(io.Discard, out)
	waitErr := cmd.Wait()
	if copyErr != nil {
		return fmt.Errorf("read decrypted backup: %w", copyErr)
	}
	if waitErr != nil {
		return fmt.Errorf("age decrypt failed: %w", waitErr)
	}
	return nil
}

func readMarker(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
