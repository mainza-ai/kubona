package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/llm"
	"github.com/mainza-ai/kubona/core/pkg/rates"
)

// kubonad preflight checks the host/state posture before the stack serves:
// rate card validity, ledger chain/FK/schema, and optional backup freshness.
// It is read-only and exits non-zero on a hard failure, so compose can gate
// kubonad on service_completed_successfully.
func runPreflight(args []string) int {
	fs := flag.NewFlagSet("preflight", flag.ContinueOnError)
	dbPath := fs.String("db", "", "ledger path (absolute; default KUBONA_DB_PATH or ~/.kubona/kubona.db)")
	backupDir := fs.String("backup-dir", "", "backup directory (absolute; default KUBONA_BACKUP_DIR)")
	maxAge := fs.Duration("max-backup-age", 26*time.Hour, "maximum backup age when checking a configured directory")
	checkRate := fs.Bool("rate-card", true, "validate the configured/embedded rate card")
	checkChain := fs.Bool("verify-chain", true, "verify the ledger hash chain")
	checkCBOM := fs.Bool("check-cbom", true, "require the tracked CycloneDX 1.7 CBOM contract")
	strict := fs.Bool("strict", false, "treat posture warnings (plaintext backups) as failures")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	fail := false
	var failures []string
	report := func(label string, ok bool, detail string) {
		status := "ok"
		if !ok {
			status = "FAIL"
			fail = true
			failures = append(failures, label+": "+detail)
		}
		fmt.Printf("preflight: %-14s %s %s\n", label, status, detail)
	}
	warn := func(label, detail string) {
		fmt.Printf("preflight: %-14s warn %s\n", label, detail)
	}

	if *checkRate {
		cloudEnabled := strings.TrimSpace(os.Getenv("KUBONA_LLM_CLOUD")) == "1"
		paidHW := strings.TrimSpace(os.Getenv("KUBONA_IBM_QISKIT_TOKEN")) != "" ||
			strings.TrimSpace(os.Getenv("WORLDLABS_API_KEY")) != ""
		if err := rates.ConfigureFromEnv(context.Background()); err != nil {
			if errors.Is(err, rates.ErrStale) && !cloudEnabled && !paidHW {
				warn("rate card", err.Error()+" (air-gapped/local-only mode: non-blocking)")
			} else {
				report("rate card", false, err.Error())
			}
		} else if err := rates.Validate(time.Now().UTC()); err != nil {
			if errors.Is(err, rates.ErrStale) && !cloudEnabled && !paidHW {
				warn("rate card", err.Error()+" (air-gapped/local-only mode: non-blocking)")
			} else {
				report("rate card", false, err.Error())
			}
		} else {
			report("rate card", true, fmt.Sprintf("source=%s version=%d", rates.Source(), rates.CardSnapshot().Version))
		}
	}

	// CBOM contract gate: /api/crypto/policy always advertises the crypto
	// posture, so a missing/stale CBOM is a deployment defect, not an optional
	// warning. The production image bakes /contracts/kubona-cbom.cdx.json.
	if *checkCBOM {
		path, detail, err := inspectCryptoCBOM()
		if err != nil {
			report("crypto cbom", false, err.Error())
		} else {
			report("crypto cbom", true, detail+" ("+path+")")
		}
	}

	resolvedDB := *dbPath
	if resolvedDB == "" {
		resolvedDB = os.Getenv("KUBONA_DB_PATH")
	}
	if resolvedDB == "" {
		home, _ := os.UserHomeDir()
		resolvedDB = filepath.Join(home, ".kubona", "kubona.db")
	}
	if resolvedDB != "" && !filepath.IsAbs(resolvedDB) {
		report("ledger", false, "--db/KUBONA_DB_PATH must be absolute")
	} else if _, err := os.Stat(resolvedDB); os.IsNotExist(err) {
		report("ledger", true, "absent (fresh state)")
	} else if err != nil {
		report("ledger", false, err.Error())
	} else if *checkChain {
		l, err := ledger.OpenLedgerReadOnly(resolvedDB)
		if err != nil {
			report("ledger", false, err.Error())
		} else {
			version, verr := l.SchemaVersion()
			faults, cerr := l.VerifyChainWithConfiguredTrust("")
			l.Close()
			switch {
			case verr != nil:
				report("ledger", false, "schema: "+verr.Error())
			case version > ledger.CurrentSchemaVersion:
				report("ledger", false, fmt.Sprintf("schema %d newer than binary %d", version, ledger.CurrentSchemaVersion))
			case cerr != nil:
				report("ledger", false, "chain: "+cerr.Error())
			case len(faults) > 0:
				report("ledger", false, fmt.Sprintf("%d chain fault(s)", len(faults)))
			default:
				report("ledger", true, fmt.Sprintf("schema=%d chain clean", version))
			}
		}
	}

	if resolvedDB != "" && filepath.IsAbs(resolvedDB) {
		if _, err := os.Stat(resolvedDB); err == nil {
			if err := checkForeignKeys(resolvedDB); err != nil {
				report("foreign keys", false, err.Error())
			} else {
				report("foreign keys", true, "clean")
			}
			auditSecretsAtRest(resolvedDB, report, warn)
			checkSingleLabPosture(resolvedDB, warn)
		}
	}

	dir := *backupDir
	if dir == "" {
		dir = os.Getenv("KUBONA_BACKUP_DIR")
	}
	requireBackup := os.Getenv("KUBONA_PREFLIGHT_REQUIRE_BACKUP") == "1"
	requireEncryption := os.Getenv("KUBONA_BACKUP_REQUIRE_ENCRYPTION") == "1"
	plaintextAck := os.Getenv("KUBONA_BACKUP_PLAINTEXT_ACK") == "1"
	if dir == "" {
		report("backups", !requireBackup, "not configured (optional)")
	} else if !filepath.IsAbs(dir) {
		report("backups", false, "--backup-dir/KUBONA_BACKUP_DIR must be absolute")
	} else if _, err := os.Stat(dir); os.IsNotExist(err) {
		report("backups", !requireBackup, "directory absent (optional)")
	} else {
		st := inspectBackups(dir, *maxAge)
		if st.Fresh && requireEncryption && !plaintextAck && !st.Encrypted {
			report("backups", false, "newest backup is plaintext but KUBONA_BACKUP_REQUIRE_ENCRYPTION=1 (set KUBONA_BACKUP_AGE_RECIPIENT, or explicitly waive with KUBONA_BACKUP_PLAINTEXT_ACK=1)")
		} else if st.Fresh && !st.Encrypted && *strict && !plaintextAck {
			report("backups", false, "newest backup is plaintext: set KUBONA_BACKUP_AGE_RECIPIENT + KUBONA_BACKUP_REQUIRE_ENCRYPTION=1, or acknowledge with KUBONA_BACKUP_PLAINTEXT_ACK=1")
		} else if st.Fresh && !st.Encrypted && plaintextAck {
			warn("backups", fmt.Sprintf("newest backup is plaintext (explicitly acknowledged with KUBONA_BACKUP_PLAINTEXT_ACK=1), %s old", time.Duration(st.AgeSeconds)*time.Second))
		} else if st.Fresh {
			report("backups", true, fmt.Sprintf("newest %s old", time.Duration(st.AgeSeconds)*time.Second))
		} else if requireBackup {
			report("backups", false, st.Error)
		} else {
			warn("backups", strings.TrimSpace(st.Error+" (set KUBONA_PREFLIGHT_REQUIRE_BACKUP=1 to make this fatal)"))
		}
	}

	if fail {
		notifyPreflight(failures)
		fmt.Fprintln(os.Stderr, "preflight: FAILED")
		return 1
	}
	fmt.Println("preflight: clean")
	return 0
}

// auditSecretsAtRest is a read-only posture check for provider credentials
// stored in llm_settings. It never prints key material. Production refuses
// plaintext stored keys (existing rows must be re-saved with a key), and
// refuses sealed rows it cannot open. A production install with no stored
// keys and no key is warned, not failed: env-only credentials remain valid,
// and future UI writes will refuse rather than land plaintext.
func auditSecretsAtRest(path string, report func(string, bool, string), warn func(string, string)) {
	db, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=ro&_query_only=1&_busy_timeout=5000", path))
	if err != nil {
		report("secrets", false, err.Error())
		return
	}
	defer db.Close()
	posture, err := llm.AuditSecretsAtRest(db)
	if err != nil {
		report("secrets", false, err.Error())
		return
	}
	production := os.Getenv("KUBONA_ENV") == "production"
	switch {
	case posture.Sealed > 0 && !posture.KeyConfigured:
		report("secrets", false, fmt.Sprintf("%d sealed provider key(s) cannot be opened: set KUBONA_SECRET_KEY", posture.Sealed))
	case posture.Plaintext > 0 && production:
		report("secrets", false, fmt.Sprintf("%d provider key(s) stored in plaintext: set KUBONA_SECRET_KEY and re-save", posture.Plaintext))
	case posture.Plaintext > 0:
		warn("secrets", fmt.Sprintf("%d provider key(s) stored in plaintext (dev); production refuses this", posture.Plaintext))
	case !posture.KeyConfigured && production:
		warn("secrets", "KUBONA_SECRET_KEY unset: future UI provider-key writes will be refused; env-only credentials are unaffected")
	case posture.Sealed > 0:
		report("secrets", true, fmt.Sprintf("%d sealed provider key(s)", posture.Sealed))
	default:
		report("secrets", true, "no stored provider keys")
	}
}

// checkSingleLabPosture warns when the deployment declares single-lab mode
// but the existing ledger holds sessions from more than one tenant. The
// daemon then reports multi_lab (auth required); no data is deleted.
func checkSingleLabPosture(path string, warn func(string, string)) {
	if os.Getenv("KUBONA_ENV") != "production" || os.Getenv("KUBONA_SINGLE_LAB") != "1" {
		return
	}
	db, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=ro&_query_only=1&_busy_timeout=5000", path))
	if err != nil {
		return
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(DISTINCT tenant_id) FROM sessions`).Scan(&n); err != nil {
		return // fresh/pre-sessions schema: nothing to warn about
	}
	if n > 1 {
		warn("posture", fmt.Sprintf("KUBONA_SINGLE_LAB=1 is declared but the ledger holds %d tenants; the daemon will operate as multi_lab (auth required). Reset to a fresh state volume for single-lab, or accept multi-lab explicitly with local-deployment-check --allow-multi-lab (no data deleted)", n))
	}
}

func notifyPreflight(failures []string) {
	url := strings.TrimSpace(os.Getenv("KUBONA_ALERT_WEBHOOK_URL"))
	if url == "" {
		return
	}
	host, _ := os.Hostname()
	body, _ := json.Marshal(map[string]string{
		"text": "Kubona preflight failed on " + host + ": " + strings.Join(failures, "; "),
	})
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err == nil {
		_ = resp.Body.Close()
	}
}

// resolvePreflightCBOM resolves the deployment CBOM path. An explicit env
// override is authoritative (missing override fails instead of silently
// falling back to another checkout's file).
func resolvePreflightCBOM() string {
	if v := strings.TrimSpace(os.Getenv("KUBONA_CBOM_PATH")); v != "" {
		return v
	}
	if dir := strings.TrimSpace(os.Getenv("KUBONA_CONTRACTS_DIR")); dir != "" {
		return filepath.Join(dir, "kubona-cbom.cdx.json")
	}
	candidates := []string{
		filepath.Join("/contracts", "kubona-cbom.cdx.json"),
		filepath.Join("contracts", "kubona-cbom.cdx.json"),
		filepath.Join("..", "..", "..", "contracts", "kubona-cbom.cdx.json"),
		filepath.Join("..", "..", "..", "..", "platform", "contracts", "kubona-cbom.cdx.json"),
		filepath.Join("platform", "contracts", "kubona-cbom.cdx.json"),
		filepath.Join("..", "contracts", "kubona-cbom.cdx.json"),
	}
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return candidates[0]
}

// inspectCryptoCBOM validates the tracked deployment CBOM readability and
// schema metadata before the daemon starts.
func inspectCryptoCBOM() (path, detail string, err error) {
	path = resolvePreflightCBOM()
	raw, rerr := os.ReadFile(path)
	if rerr != nil {
		return path, "", fmt.Errorf("CBOM unreadable: %w", rerr)
	}
	var doc struct {
		BOMFormat   string `json:"bomFormat"`
		SpecVersion string `json:"specVersion"`
		Components  []any  `json:"components"`
	}
	if jerr := json.Unmarshal(raw, &doc); jerr != nil {
		return path, "", fmt.Errorf("CBOM malformed: %w", jerr)
	}
	if doc.BOMFormat != "CycloneDX" || doc.SpecVersion != "1.7" {
		return path, "", fmt.Errorf("CBOM is %q %q; want CycloneDX 1.7", doc.BOMFormat, doc.SpecVersion)
	}
	if len(doc.Components) == 0 {
		return path, "", fmt.Errorf("CBOM has 0 components; refusing an empty crypto posture")
	}
	return path, fmt.Sprintf("CycloneDX %s, %d assets", doc.SpecVersion, len(doc.Components)), nil
}

func checkForeignKeys(path string) error {
	db, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=ro&_query_only=1&_busy_timeout=5000", path))
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.Query("PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if count > 0 {
		return fmt.Errorf("%d orphan row(s); run kubonad fk-quarantine --apply after a verified backup", count)
	}
	return nil
}
