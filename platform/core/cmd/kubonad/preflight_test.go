package main

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func TestPreflightFreshStateIsClean(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBONA_PREFLIGHT_REQUIRE_BACKUP", "0")
	if code := runPreflight([]string{
		"--db", filepath.Join(dir, "fresh.db"),
		"--backup-dir", filepath.Join(dir, "backups"),
		"--rate-card=false",
	}); code != 0 {
		t.Fatalf("fresh preflight exit %d, want 0", code)
	}
}

func TestPreflightFailsOnFaultedChain(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "kubona.db")
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := l.AppendEvent("sess-preflight", "annotation", map[string]any{"x": 1}); err != nil {
		t.Fatalf("append: %v", err)
	}
	l.Close()
	raw, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatalf("raw: %v", err)
	}
	if _, err := raw.Exec(`UPDATE ledger_events SET payload = '{"x":2}' WHERE id = (SELECT MIN(id) FROM ledger_events)`); err != nil {
		t.Fatalf("tamper: %v", err)
	}
	raw.Close()
	if code := runPreflight([]string{
		"--db", dbPath,
		"--backup-dir", filepath.Join(dir, "backups"),
		"--rate-card=false",
	}); code == 0 {
		t.Fatal("preflight accepted a faulted chain")
	}
}

func TestPreflightRequiresFreshBackupWhenConfigured(t *testing.T) {
	dir := t.TempDir()
	backups := filepath.Join(dir, "backups")
	if err := os.Mkdir(backups, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBONA_PREFLIGHT_REQUIRE_BACKUP", "1")
	if code := runPreflight([]string{
		"--db", filepath.Join(dir, "fresh.db"),
		"--backup-dir", backups,
		"--rate-card=false",
	}); code == 0 {
		t.Fatal("preflight accepted an empty required backup directory")
	}
}

func TestPreflightNotifiesWebhookOnFailure(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if !strings.Contains(r.Header.Get("Content-Type"), "application/json") {
			t.Errorf("webhook content-type = %q", r.Header.Get("Content-Type"))
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	dir := t.TempDir()
	backups := filepath.Join(dir, "backups")
	if err := os.Mkdir(backups, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBONA_PREFLIGHT_REQUIRE_BACKUP", "1")
	t.Setenv("KUBONA_ALERT_WEBHOOK_URL", srv.URL)
	if code := runPreflight([]string{
		"--db", filepath.Join(dir, "fresh.db"),
		"--backup-dir", backups,
		"--rate-card=false",
	}); code == 0 {
		t.Fatal("preflight did not fail")
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("webhook hits = %d, want 1", hits)
	}
}

func TestPreflightRefusesPlaintextProviderKeyInProduction(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "kubona.db")
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE llm_settings (key TEXT PRIMARY KEY, value_json TEXT NOT NULL, updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO llm_settings (key, value_json) VALUES ('active_settings', ?)`, `{"providers":{"nvidia":{"api_key":"plaintext-secret"}}}`); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	t.Setenv("KUBONA_ENV", "production")
	t.Setenv("KUBONA_SECRET_KEY", "")
	if code := runPreflight([]string{"--db", dbPath, "--backup-dir", filepath.Join(dir, "backups"), "--rate-card=false"}); code == 0 {
		t.Fatal("production preflight accepted a plaintext stored provider key")
	}
}

func TestPreflightStrictRefusesUnacknowledgedPlaintextBackup(t *testing.T) {
	dir := t.TempDir()
	backups := filepath.Join(dir, "backups")
	if err := os.Mkdir(backups, 0o700); err != nil {
		t.Fatal(err)
	}
	touchBackup(t, backups, "kubona.db.backup-"+time.Now().UTC().Format("20060102T150405Z"))

	t.Setenv("KUBONA_BACKUP_PLAINTEXT_ACK", "")
	if code := runPreflight([]string{
		"--db", filepath.Join(dir, "fresh.db"),
		"--backup-dir", backups,
		"--rate-card=false",
		"--strict",
	}); code == 0 {
		t.Fatal("strict preflight accepted an unacknowledged plaintext backup")
	}

	t.Setenv("KUBONA_BACKUP_PLAINTEXT_ACK", "1")
	if code := runPreflight([]string{
		"--db", filepath.Join(dir, "fresh.db"),
		"--backup-dir", backups,
		"--rate-card=false",
		"--strict",
	}); code != 0 {
		t.Fatalf("acknowledged plaintext backup failed strict preflight: exit %d", code)
	}
}

func TestCheckSingleLabPostureWarnsOnMultiTenantLedger(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "kubona.db")
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.DB().Exec(`INSERT INTO sessions (id, title, tenant_id, created_at, updated_at) VALUES
		('sess-a', 'A', 'default', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
		('sess-b', 'B', 'lab-b', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`); err != nil {
		l.Close()
		t.Fatalf("seed sessions: %v", err)
	}
	l.Close()
	t.Setenv("KUBONA_ENV", "production")
	t.Setenv("KUBONA_SINGLE_LAB", "1")
	var warned string
	checkSingleLabPosture(dbPath, func(label, detail string) { warned = label + ": " + detail })
	if warned == "" || !strings.Contains(warned, "2 tenants") {
		t.Fatalf("expected multi-tenant posture warning, got %q", warned)
	}
	t.Setenv("KUBONA_ENV", "development")
	warned = ""
	checkSingleLabPosture(dbPath, func(label, detail string) { warned = label + ": " + detail })
	if warned != "" {
		t.Fatalf("non-production should not warn, got %q", warned)
	}
}

func TestPreflightRequiresEncryptionUnlessExplicitlyWaived(t *testing.T) {
	dir := t.TempDir()
	backups := filepath.Join(dir, "backups")
	if err := os.Mkdir(backups, 0o700); err != nil {
		t.Fatal(err)
	}
	touchBackup(t, backups, "kubona.db.backup-"+time.Now().UTC().Format("20060102T150405Z"))
	t.Setenv("KUBONA_BACKUP_REQUIRE_ENCRYPTION", "1")
	t.Setenv("KUBONA_BACKUP_PLAINTEXT_ACK", "")
	if code := runPreflight([]string{
		"--db", filepath.Join(dir, "fresh.db"),
		"--backup-dir", backups,
		"--rate-card=false",
	}); code == 0 {
		t.Fatal("required-encryption preflight accepted an unwaived plaintext backup")
	}
	t.Setenv("KUBONA_BACKUP_PLAINTEXT_ACK", "1")
	if code := runPreflight([]string{
		"--db", filepath.Join(dir, "fresh.db"),
		"--backup-dir", backups,
		"--rate-card=false",
	}); code != 0 {
		t.Fatalf("explicitly waived plaintext backup failed preflight: exit %d", code)
	}
}

func TestPreflightFailsOnUnreadableOrMalformedCBOM(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KUBONA_CBOM_PATH", filepath.Join(dir, "missing-cbom.cdx.json"))
	if code := runPreflight([]string{
		"--db", filepath.Join(dir, "fresh.db"),
		"--backup-dir", filepath.Join(dir, "backups"),
		"--rate-card=false",
	}); code == 0 {
		t.Fatal("preflight accepted an unreadable CBOM")
	}
	bad := filepath.Join(dir, "bad.cdx.json")
	if err := os.WriteFile(bad, []byte(`{"bomFormat":"CycloneDX","specVersion":"1.7","components":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBONA_CBOM_PATH", bad)
	if code := runPreflight([]string{
		"--db", filepath.Join(dir, "fresh.db"),
		"--backup-dir", filepath.Join(dir, "backups"),
		"--rate-card=false",
	}); code == 0 {
		t.Fatal("preflight accepted an empty CBOM component list")
	}
}
