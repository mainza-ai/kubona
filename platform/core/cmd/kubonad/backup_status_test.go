package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func touchBackup(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	body := []byte("not-a-real-ledger")
	if strings.HasSuffix(name, ".age") {
		body = []byte("age-encryption.org/v1\n")
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatalf("write backup: %v", err)
	}
	sum, _, err := fileSHA256(path)
	if err != nil {
		t.Fatalf("hash backup: %v", err)
	}
	if err := os.WriteFile(path+".sha256", []byte(sum+"  "+name+"\n"), 0o600); err != nil {
		t.Fatalf("write backup receipt: %v", err)
	}
	return path
}

func TestBackupStatusFreshAndStale(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	fresh := touchBackup(t, dir, "kubona.db.backup-"+now.Format("20060102T150405Z"))
	st := inspectBackups(dir, 26*time.Hour)
	if !st.Fresh || st.Path != fresh || st.Encrypted {
		t.Fatalf("fresh status = %+v", st)
	}

	old := now.Add(-72 * time.Hour)
	oldPath := touchBackup(t, dir, "kubona.db.backup-"+old.Format("20060102T150405Z"))
	st = inspectBackups(dir, 26*time.Hour)
	if !st.Fresh || st.Path != fresh || st.Path == oldPath || st.BackupCount != 2 {
		t.Fatalf("newest selection = %+v", st)
	}
}

func TestBackupStatusStaleNewest(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().UTC().Add(-72 * time.Hour)
	touchBackup(t, dir, "kubona.db.backup-"+old.Format("20060102T150405Z"))
	st := inspectBackups(dir, 26*time.Hour)
	if st.Fresh || st.BackupCount != 1 {
		t.Fatalf("stale status = %+v", st)
	}
}

func TestBackupStatusFailureMarkerIsUnhealthy(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	touchBackup(t, dir, "kubona.db.backup-"+now.Format("20060102T150405Z"))
	if err := os.WriteFile(filepath.Join(dir, ".last-success"), []byte(now.Add(-time.Hour).Format(time.RFC3339)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".last-failure"), []byte(now.Format(time.RFC3339)), 0o600); err != nil {
		t.Fatal(err)
	}
	st := inspectBackups(dir, 26*time.Hour)
	if st.Fresh || st.Error == "" {
		t.Fatalf("failure marker status = %+v", st)
	}
}

func TestBackupStatusEncryptedAndMissing(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	touchBackup(t, dir, "kubona.db.backup-"+now.Format("20060102T150405Z")+".age")
	st := inspectBackups(dir, 26*time.Hour)
	if !st.Fresh || !st.Encrypted {
		t.Fatalf("encrypted status = %+v", st)
	}

	empty := t.TempDir()
	st = inspectBackups(empty, 26*time.Hour)
	if st.Fresh || st.Error == "" {
		t.Fatalf("missing status = %+v", st)
	}
}

func TestBackupStatusEnforcesDeclaredEncryption(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	touchBackup(t, dir, "kubona.db.backup-"+now.Format("20060102T150405Z"))

	t.Setenv("KUBONA_BACKUP_REQUIRE_ENCRYPTION", "1")
	if code := runBackupStatus([]string{"--dir", dir}); code == 0 {
		t.Fatal("plaintext backup passed while encryption is required")
	}

	// With the requirement off, the same directory is healthy.
	t.Setenv("KUBONA_BACKUP_REQUIRE_ENCRYPTION", "0")
	if code := runBackupStatus([]string{"--dir", dir}); code != 0 {
		t.Fatalf("plaintext backup failed without a requirement: exit %d", code)
	}

	// An encrypted newest artifact satisfies the requirement.
	t.Setenv("KUBONA_BACKUP_REQUIRE_ENCRYPTION", "1")
	touchBackup(t, dir, "kubona.db.backup-"+now.Add(time.Minute).Format("20060102T150405Z")+".age")
	if code := runBackupStatus([]string{"--dir", dir}); code != 0 {
		t.Fatalf("encrypted backup failed under the requirement: exit %d", code)
	}
}

func TestBackupStatusPlaintextWaiverAllowsPlaintext(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	touchBackup(t, dir, "kubona.db.backup-"+now.Format("20060102T150405Z"))
	t.Setenv("KUBONA_BACKUP_REQUIRE_ENCRYPTION", "1")
	t.Setenv("KUBONA_BACKUP_PLAINTEXT_ACK", "1")
	if code := runBackupStatus([]string{"--dir", dir}); code != 0 {
		t.Fatalf("explicit plaintext waiver must allow plaintext backup: exit %d", code)
	}
}

func TestBackupStatusRejectsBadEnvelopeAndChecksum(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	path := touchBackup(t, dir, "kubona.db.backup-"+now.Format("20060102T150405Z")+".age")
	// Bad sidecar checksum fails closed.
	if err := os.WriteFile(path+".sha256", []byte(strings.Repeat("0", 64)+"  x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := inspectBackups(dir, 26*time.Hour)
	if st.Fresh || st.Error == "" {
		t.Fatalf("bad checksum must fail: %+v", st)
	}
	// Bad age header fails closed even with valid receipt.
	if err := os.WriteFile(path, []byte("plaintext-impostor"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum, _, err := fileSHA256(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".sha256", []byte(sum+"  x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st = inspectBackups(dir, 26*time.Hour)
	if st.Fresh || !strings.Contains(st.Error, "not a valid age") {
		t.Fatalf("bad envelope must fail: %+v", st)
	}
	// Restore a valid age header, then remove the receipt under the
	// production integrity requirement.
	if err := os.WriteFile(path, []byte("age-encryption.org/v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBONA_BACKUP_REQUIRE_INTEGRITY", "1")
	if err := os.Remove(path + ".sha256"); err != nil {
		t.Fatal(err)
	}
	st = inspectBackups(dir, 26*time.Hour)
	if st.Fresh || !strings.Contains(st.Error, "no sha256 receipt") {
		t.Fatalf("missing receipt must fail under production integrity: %+v", st)
	}
}

func TestBackupStatusIgnoresPlaintextSiblingDuringEncryption(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	name := "kubona.db.backup-" + now.Format("20060102T150405Z")
	touchBackup(t, dir, name)
	touchBackup(t, dir, name+".age")
	st := inspectBackups(dir, 26*time.Hour)
	if !st.Encrypted || st.Path != filepath.Join(dir, name+".age") || !st.Fresh {
		t.Fatalf("in-flight plaintext sibling must be ignored: %+v", st)
	}
}
