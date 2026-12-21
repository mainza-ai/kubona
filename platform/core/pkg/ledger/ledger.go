package ledger

import (
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	_ "github.com/mattn/go-sqlite3"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/money"

	"github.com/mainza-ai/kubona/core/pkg/secret"
)

// ErrAnchorMissing marks an acceptance attempt on a verified claim whose
// provenance has no measured or explicit general-knowledge anchor.
var ErrAnchorMissing = errors.New("verified claim has no measured or explicit general-knowledge anchor")

type EventRecord struct {
	ID           int64           `json:"id"`
	Timestamp    string          `json:"timestamp"`
	SessionID    string          `json:"session_id"`
	TenantID     string          `json:"tenant_id"`
	ConfLabel    string          `json:"conf_label"`
	EventType    string          `json:"event_type"`
	Payload      json.RawMessage `json:"payload"`
	PrevHash     string          `json:"prev_hash,omitempty"`
	EntryHash    string          `json:"entry_hash,omitempty"`
	SignerPubkey string          `json:"signer_pubkey_hex,omitempty"`
	Signature    string          `json:"signature_hex,omitempty"`
	// HashVersion: 1 = legacy (prev|session|type|payload), 2 = metadata-
	// committed digest (tenant/label/timestamp) with canonical payload.
	HashVersion int `json:"hash_version,omitempty"`
	// SignatureDomain: "chain" (server signs the chain digest),
	// "mandate-v1" (external admin mandate over the canonical mandate
	// message), or "external-opaque" (a proof we cannot reconstruct).
	SignatureDomain string              `json:"signature_domain,omitempty"`
	DualSignature   *EventDualSignature `json:"dual_signature,omitempty"`
}

type Ledger struct {
	db     *sql.DB
	lock   sync.RWMutex
	dbPath string
	// preMigrationBackup is the verified snapshot taken before a schema
	// upgrade. Empty when no upgrade backup was needed.
	preMigrationBackup string
	// lockFile holds an exclusive flock on <dbPath>.lock for the ledger's
	// lifetime: exactly one read-write daemon per state directory. A second
	// OpenLedger on the same path refuses instead of split-braining the
	// in-memory planes (job queue, sessions, hindsight) that SQLite alone
	// cannot reconcile. The lock releases on process exit — no stale
	// cleanup, no pidfiles. Read-only handles never take it.
	lockFile *os.File
	// artifactRecipient optionally seals manuscript artifact blobs at rest
	// with a hybrid X25519+ML-KEM-768 envelope (schema 34). Nil keeps the
	// legacy plaintext write path for callers/tests that do not configure a
	// recipient; reads always accept legacy plaintext rows.
	artifactRecipient *kcrypto.RecipientKey
}

func OpenLedgerReadOnly(dbPath string) (*Ledger, error) {
	// Read-replica handle for scaled deployments: WAL allows concurrent
	// readers (even cross-process) while the single writer appends. Never
	// creates the file; writes through this handle fail at the driver.
	// Verify the file exists first so a typo fails here, not at first read.
	if _, err := os.Stat(dbPath); err != nil {
		return nil, fmt.Errorf("read-only open: %w", err)
	}
	// No _journal_mode pragma here: switching journal mode is a write, and a
	// read-only handle must be able to open a backup whose journal mode is not
	// WAL (VACUUM INTO produces one). mode=ro + query_only enforce the contract.
	dsn := fmt.Sprintf("file:%s?mode=ro&_query_only=1&_busy_timeout=5000", dbPath)
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open sqlite db read-only: %w", err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("read-only open ping failed: %w", err)
	}
	return &Ledger{db: db, dbPath: dbPath}, nil
}

// CurrentSchemaVersion is the newest schema this binary understands. The
// migration ledger records what has been applied; a database from a newer
// binary refuses to open rather than being silently downgraded.
//
// History: 1 = baseline; 2 = publication tables (manuscripts/sections/
// reviews/artifacts/signoffs/citations); 3 = annotation table + idempotent
// create column; 4 = citation claim/source binding; 5 = hypotheses;
// 6 = experiment plans; 7 = measured-novelty method; 8 = hypothesis spec
// patches and plan spec provenance; 12 = plan deferrals; 13 = tenant agentic
// defaults; 14 = plan review feedback/edits and the one-time tool approval
// queue; 15 = plan risk-category taxonomy; 16 = ordering indexes; 17 =
// durable QEC discovery_claims lifecycle table (P0-3); 18 = durable
// codesign_runs receipts (Phase 0) + unified discovery_claims.kind column
// (Phase 1 CircuitClaim); 19 = durable calibration_snapshots table (M0 / Gap #3);
// 20 = authoritative qec_runs attempt store, qec_search_checkpoints, and
// campaign_notebook (M1); 21 = bitemporal lab_claims + lab_disputes (M3);
// 22 = durable leased lab_tasks queue + typed blackboard envelopes (M4);
// 23 = server-owned missions, mission_steps, mission_events, mission_checkpoints
// (ESTRA), experiment_atoms, literature_cache, and alien_proposals (Waves 5-6);
// 24 = provenance_tier/job_id/baseline_run_id on qec_runs, provenance_tier/
// verified_run_ids_json on lab_claims, and spec_sha256/approval_consumed_at on
// experiment_plans (P0 trust gates);
// 25 = preregistrations and alpha_wealth tables for P2 statistical rigor;
// 26 = durable vault_leases registry (A-01: tenant-bound, restart-surviving).
// ... 32 = discovery_claims summary; 33 = dual signatures + transparency log;
// 34 = manuscript artifact at-rest envelope metadata (encoding/kid/plain_size);
// 35 = optional SLH-DSA archival co-signature on transparency checkpoints;
// 36 = qec_runs.logical_error_rate/ci_low/ci_high nullable (non-shot proofs
// store NULL, never a fabricated zero; pre-36 tables rebuilt in place);
// 37 = qec_runs kind/code_name/threshold normalization for QEC projections.
// Each bump makes an existing ledger take a verified pre-migration snapshot
// before the additive DDL, which is the production upgrade invariant.
const CurrentSchemaVersion = 37

const schemaMigrationsDDL = `CREATE TABLE IF NOT EXISTS schema_migrations (
	version INTEGER PRIMARY KEY,
	applied_at TEXT NOT NULL
)`

// Path returns the ledger file path (for adjacent state files such as the
// bridge RSS reporter). It is read-only metadata, never a handle.
func (l *Ledger) Path() string {
	if l == nil {
		return ""
	}
	return l.dbPath
}

// SchemaVersion reports the highest applied migration version.
func (l *Ledger) SchemaVersion() (int, error) {
	var version int
	if err := l.db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version); err != nil {
		return 0, err
	}
	return version, nil
}

// PreMigrationBackupPath reports the verified snapshot taken for this open,
// or empty when no upgrade backup was required.
func (l *Ledger) PreMigrationBackupPath() string { return l.preMigrationBackup }
func (l *Ledger) DBPath() string                 { return l.dbPath }

func peekSchemaVersion(db *sql.DB) (int, error) {
	var exists int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'`).Scan(&exists); err != nil {
		return 0, fmt.Errorf("inspect schema_migrations: %w", err)
	}
	if exists == 0 {
		return 0, nil
	}
	var version int
	if err := db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version); err != nil {
		return 0, fmt.Errorf("read schema version: %w", err)
	}
	return version, nil
}

// snapshotBeforeMigration writes a consistent VACUUM INTO copy and verifies
// it before the caller mutates the live schema. A failed verification removes
// the copy and refuses the upgrade.
func snapshotBeforeMigration(db *sql.DB, target string) error {
	if _, err := os.Stat(target); err == nil {
		return fmt.Errorf("refusing to overwrite existing migration backup %s", target)
	}
	quoted := "'" + strings.ReplaceAll(target, "'", "''") + "'"
	if _, err := db.Exec("VACUUM INTO " + quoted); err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}
	cleanup := func() { _ = os.Remove(target) }
	ro, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?mode=ro&_query_only=1", target))
	if err != nil {
		cleanup()
		return fmt.Errorf("open snapshot: %w", err)
	}
	var integrity string
	if err := ro.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil {
		ro.Close()
		cleanup()
		return fmt.Errorf("snapshot integrity check: %w", err)
	}
	if integrity != "ok" {
		ro.Close()
		cleanup()
		return fmt.Errorf("snapshot integrity_check: %s", integrity)
	}
	// Chain-verify only when the ledger table exists (legacy pre-ledger
	// schemas have no events to verify yet).
	var hasEvents int
	if err := ro.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='ledger_events'`).Scan(&hasEvents); err != nil {
		ro.Close()
		cleanup()
		return fmt.Errorf("snapshot schema inspect: %w", err)
	}
	ro.Close()
	if hasEvents > 0 {
		l, err := OpenLedgerReadOnly(target)
		if err != nil {
			cleanup()
			return fmt.Errorf("open snapshot for chain verify: %w", err)
		}
		faults, verr := l.VerifyChainWithConfiguredTrust("")
		l.Close()
		if verr != nil {
			cleanup()
			return fmt.Errorf("snapshot chain verify: %w", verr)
		}
		if len(faults) != 0 {
			cleanup()
			return fmt.Errorf("snapshot has %d chain fault(s)", len(faults))
		}
	}
	return nil
}

// prunePreMigrationSnapshots keeps at most keepCount (default 3, configurable via
// KUBONA_KEEP_PREMIGRATION_SNAPSHOTS) newest pre-migration backups so local-private
// volumes never silently accumulate gigabytes of historical snapshots (AUD-23).
func prunePreMigrationSnapshots(dbPath string) {
	keep := 3
	if raw := strings.TrimSpace(os.Getenv("KUBONA_KEEP_PREMIGRATION_SNAPSHOTS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 {
			keep = n
		}
	}
	matches, err := filepath.Glob(dbPath + ".pre-migration-*")
	if err != nil || len(matches) <= keep {
		return
	}
	sort.Strings(matches)
	for _, old := range matches[:len(matches)-keep] {
		_ = os.Remove(old)
	}
}

// checkSchemaVersion creates the migration ledger and refuses a newer
// schema before any migration or backfill runs.
func checkSchemaVersion(db *sql.DB) error {
	if _, err := db.Exec(schemaMigrationsDDL); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	var version int
	if err := db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if version > CurrentSchemaVersion {
		return fmt.Errorf("ledger schema version %d is newer than this binary supports (%d): refusing to open (downgrade protection)", version, CurrentSchemaVersion)
	}
	return nil
}

// recordSchemaVersion records the baseline after the legacy compatibility
// migrations have run. Future migrations append their version here; an
// INSERT OR IGNORE makes a restart idempotent.
func recordSchemaVersion(db *sql.DB) error {
	if _, err := db.Exec(`INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (?, ?)`, CurrentSchemaVersion, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return fmt.Errorf("record schema version %d: %w", CurrentSchemaVersion, err)
	}
	return nil
}

// Options controls optional production postures. The zero value preserves
// the development/test behavior used by the suite.
type Options struct {
	// EnforceForeignKeys turns on SQLite FK enforcement for every pooled
	// connection and refuses to open a ledger that already contains orphan
	// rows. Production enables this; the repair is `kubonad fk-quarantine`.
	EnforceForeignKeys bool
	// BackupBeforeMigration takes a verified SQLite snapshot before an
	// existing older schema is migrated. Failure refuses the open: an
	// upgrade without a rollback point is not production-safe. Fresh
	// databases and current schemas take no snapshot.
	BackupBeforeMigration bool
}

// OpenLedger opens with the development/test options.
func OpenLedger(dbPath string) (*Ledger, error) {
	return OpenLedgerWithOptions(dbPath, Options{})
}

func OpenLedgerWithOptions(dbPath string, opts Options) (*Ledger, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0755); err != nil {
		return nil, fmt.Errorf("failed to create db dir: %w", err)
	}
	existed := false
	if st, err := os.Stat(dbPath); err == nil && st.Size() > 0 {
		existed = true
	}
	// Single-writer guard: refuse a second read-write daemon on this state
	// directory instead of running split-brain. SQLite serializes writes,
	// but the job queue, session cache, and memory store live in-process —
	// two daemons would dispatch twice and remember separately.
	lockFile, err := os.OpenFile(dbPath+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("failed to open state lock: %w", err)
	}
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lockFile.Close()
		return nil, fmt.Errorf("state directory locked by another daemon (%s): stop it first — refusing second writer", dbPath)
	}
	// Open with SQLite WAL mode and a bounded pool. cache_size and
	// temp_store are per connection; -8000 is ~8 MiB per connection, and the
	// pool is deliberately small so eight connections cannot silently claim
	// 64 MiB of page cache in a 1 GiB daemon.
	dsn := fmt.Sprintf("%s?_busy_timeout=5000&_synchronous=NORMAL&_cache_size=-8000&_temp_store=2", dbPath)
	if opts.EnforceForeignKeys {
		dsn += "&_foreign_keys=on"
	}
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		releaseLock(lockFile)
		return nil, fmt.Errorf("failed to open sqlite db: %w", err)
	}
	maxConns := sqliteMaxOpenConns()
	db.SetMaxOpenConns(maxConns)
	db.SetMaxIdleConns(maxConns)
	if !existed {
		// auto_vacuum must be chosen before the database is initialized, and
		// switching to WAL initializes it. Set auto_vacuum first, then WAL.
		if _, err := db.Exec("PRAGMA auto_vacuum=INCREMENTAL"); err != nil {
			db.Close()
			releaseLock(lockFile)
			return nil, fmt.Errorf("enable incremental auto-vacuum: %w", err)
		}
	}
	// WAL is a persistent database property. Setting it once at open (rather
	// than on every pooled connection via the DSN) avoids a write-lock
	// transition each time database/sql grows the pool.
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		db.Close()
		releaseLock(lockFile)
		return nil, fmt.Errorf("enable WAL: %w", err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		releaseLock(lockFile)
		return nil, fmt.Errorf("sqlite ping: %w", err)
	}

	// Schema downgrade protection: create/read the migration ledger before
	// any legacy ALTER/UPDATE runs. A newer schema opened by an older
	// binary must refuse before it mutates a single row.
	if err := checkSchemaVersion(db); err != nil {
		db.Close()
		releaseLock(lockFile)
		return nil, err
	}
	backupPath := ""
	if opts.BackupBeforeMigration && existed {
		version, verr := peekSchemaVersion(db)
		if verr != nil {
			db.Close()
			releaseLock(lockFile)
			return nil, verr
		}
		if version < CurrentSchemaVersion {
			backupPath = fmt.Sprintf("%s.pre-migration-%s", dbPath, time.Now().UTC().Format("20060102T150405.000000000Z"))
			if err := snapshotBeforeMigration(db, backupPath); err != nil {
				db.Close()
				releaseLock(lockFile)
				return nil, fmt.Errorf("pre-migration backup required but failed: %w", err)
			}
			prunePreMigrationSnapshots(dbPath)
		}
	}

	initSchema := `
	CREATE TABLE IF NOT EXISTS tenants (
		id TEXT PRIMARY KEY,
		display_name TEXT,
		admin_pubkey_hex TEXT NOT NULL DEFAULT '',
		autonomy_level TEXT NOT NULL DEFAULT 'L1',
		spend_ceiling_micro_usd INTEGER NOT NULL DEFAULT 150000000,
		spent_micro_usd INTEGER NOT NULL DEFAULT 0,
		status TEXT NOT NULL DEFAULT 'active',
		created_at DATETIME
	);

	CREATE TABLE IF NOT EXISTS lens_operations (
		operation_id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL,
		task_type TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'dispatched',
		frames_json TEXT NOT NULL DEFAULT '[]',
		created_at DATETIME NOT NULL,
		updated_at DATETIME NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_lens_operations_session ON lens_operations(session_id, created_at DESC);

	CREATE TABLE IF NOT EXISTS tenant_members (
		tenant_id TEXT NOT NULL,
		member_id TEXT NOT NULL,
		pubkey_hex TEXT NOT NULL,
		role TEXT NOT NULL,
		status TEXT NOT NULL DEFAULT 'active',
		invited_by TEXT NOT NULL DEFAULT '',
		created_at DATETIME NOT NULL,
		revoked_at DATETIME,
		PRIMARY KEY (tenant_id, member_id)
	);
	CREATE UNIQUE INDEX IF NOT EXISTS idx_tenant_members_pubkey
		ON tenant_members(tenant_id, lower(pubkey_hex));

	CREATE TABLE IF NOT EXISTS sessions (
		id TEXT PRIMARY KEY,
		title TEXT,
		tenant_id TEXT NOT NULL DEFAULT 'default',
		created_at DATETIME,
		updated_at DATETIME,
		status TEXT,
		spend_limit_micro_usd INTEGER NOT NULL DEFAULT 0,
		current_spend_micro_usd INTEGER NOT NULL DEFAULT 0
	);

	CREATE TABLE IF NOT EXISTS chat_messages (
		id TEXT PRIMARY KEY,
		session_id TEXT,
		role TEXT,
		content TEXT,
		proposal_json TEXT,
		created_at DATETIME,
		FOREIGN KEY (session_id) REFERENCES sessions(id)
	);

	CREATE TABLE IF NOT EXISTS jobs (
		id TEXT PRIMARY KEY,
		session_id TEXT,
		status TEXT,
		job_type TEXT,
		params_json TEXT,
		result_json TEXT,
		created_at DATETIME,
		completed_at DATETIME,
		reserved_tenant TEXT NOT NULL DEFAULT '',
		reserved_amount_micro_usd INTEGER NOT NULL DEFAULT 0,
		compiler_used TEXT NOT NULL DEFAULT '',
		fallback_estimate INTEGER NOT NULL DEFAULT 0,
		mandate_ref TEXT NOT NULL DEFAULT '',
		owner_epoch INTEGER NOT NULL DEFAULT 0,
		attempt_id TEXT NOT NULL DEFAULT '',
		dispatched_at DATETIME,
		vendor_ref TEXT NOT NULL DEFAULT '',
		request_id TEXT NOT NULL DEFAULT '',
		FOREIGN KEY (session_id) REFERENCES sessions(id)
	);

	CREATE TABLE IF NOT EXISTS loops (
		id TEXT PRIMARY KEY,
		session_id TEXT,
		status TEXT,
		step_count INTEGER,
		max_steps INTEGER,
		diverged BOOLEAN,
		created_at DATETIME,
		updated_at DATETIME,
		FOREIGN KEY (session_id) REFERENCES sessions(id)
	);

	CREATE TABLE IF NOT EXISTS ledger_events (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		timestamp DATETIME DEFAULT CURRENT_TIMESTAMP,
		session_id TEXT,
		tenant_id TEXT NOT NULL DEFAULT 'default',
		conf_label TEXT NOT NULL DEFAULT '',
		event_type TEXT,
		payload TEXT,
		prev_hash TEXT NOT NULL DEFAULT '',
		entry_hash TEXT NOT NULL DEFAULT '',
		signer_pubkey_hex TEXT NOT NULL DEFAULT '',
		signature_hex TEXT NOT NULL DEFAULT '',
		hash_version INTEGER NOT NULL DEFAULT 1,
		signature_domain TEXT NOT NULL DEFAULT 'chain'
	);

	-- Schema 33: dual signature metadata (Ed25519 + ML-DSA-65) for new signed
	-- events; legacy events without a row remain Ed25519-only and verify through
	-- the legacy path. Each event also contributes one durable Merkle leaf.
	CREATE TABLE IF NOT EXISTS ledger_event_signatures (
		event_id INTEGER PRIMARY KEY,
		alg TEXT NOT NULL,
		kid TEXT NOT NULL,
		mldsa_pubkey_hex TEXT NOT NULL,
		mldsa_signature_hex TEXT NOT NULL,
		ed25519_dual_signature_hex TEXT NOT NULL,
		created_at TEXT NOT NULL,
		FOREIGN KEY (event_id) REFERENCES ledger_events(id)
	);
	CREATE TABLE IF NOT EXISTS transparency_leaves (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		event_id INTEGER NOT NULL UNIQUE,
		leaf_hash TEXT NOT NULL,
		data_hex TEXT NOT NULL,
		created_at TEXT NOT NULL,
		FOREIGN KEY (event_id) REFERENCES ledger_events(id)
	);
	CREATE TABLE IF NOT EXISTS transparency_checkpoints (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		size INTEGER NOT NULL,
		root TEXT NOT NULL,
		timestamp TEXT NOT NULL,
		signer_pubkey_hex TEXT NOT NULL,
		ml_dsa_pubkey_hex TEXT NOT NULL,
		alg TEXT NOT NULL,
		kid TEXT NOT NULL,
		sig_json TEXT NOT NULL,
		slhdsa_cosig_json TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL
	);

	-- C10: operator steering for a live run. A steer is an instruction record,
	-- not an immediate tool call: it is applied at the next step boundary and
	-- then sealed as a loop_steered event.
	CREATE TABLE IF NOT EXISTS loop_steers (
		id TEXT PRIMARY KEY,
		loop_id TEXT NOT NULL,
		session_id TEXT NOT NULL,
		text TEXT NOT NULL,
		status TEXT NOT NULL DEFAULT 'pending',
		created_at DATETIME NOT NULL,
		applied_at DATETIME
	);
	CREATE INDEX IF NOT EXISTS idx_loop_steers_loop ON loop_steers(loop_id, status);

	-- C11: run-scoped spend allowances. One signed envelope authorizes many
	-- hardware jobs inside explicit bounds; each admitted job draws atomically.
	CREATE TABLE IF NOT EXISTS run_allowances (
		id TEXT PRIMARY KEY,
		tenant_id TEXT NOT NULL,
		session_id TEXT NOT NULL,
		campaign_id TEXT NOT NULL DEFAULT '',
		scope_digest TEXT NOT NULL,
		backends_json TEXT NOT NULL,
		job_types_json TEXT NOT NULL,
		max_per_job_micro_usd INTEGER NOT NULL,
		max_total_micro_usd INTEGER NOT NULL,
		remaining_micro_usd INTEGER NOT NULL,
		max_jobs INTEGER NOT NULL,
		jobs_used INTEGER NOT NULL DEFAULT 0,
		shots_cap INTEGER NOT NULL,
		status TEXT NOT NULL,
		suspended_reason TEXT NOT NULL DEFAULT '',
		issued_at DATETIME NOT NULL,
		expires_at DATETIME NOT NULL,
		basis_rate_card TEXT NOT NULL DEFAULT '',
		basis_calibration_digest TEXT NOT NULL DEFAULT '',
		nonce TEXT NOT NULL UNIQUE,
		signer_pubkey_hex TEXT NOT NULL,
		signature_hex TEXT NOT NULL,
		kid TEXT NOT NULL DEFAULT '',
		mldsa_pubkey_hex TEXT NOT NULL DEFAULT '',
		dual_signature_json TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE IF NOT EXISTS run_allowance_draws (
		allowance_id TEXT NOT NULL,
		job_id TEXT NOT NULL,
		request_id TEXT NOT NULL DEFAULT '',
		amount_micro_usd INTEGER NOT NULL,
		created_at DATETIME NOT NULL,
		PRIMARY KEY (allowance_id, job_id),
		FOREIGN KEY (allowance_id) REFERENCES run_allowances(id)
	);
	CREATE INDEX IF NOT EXISTS idx_run_allowance_session ON run_allowances(session_id);

	CREATE TABLE IF NOT EXISTS proposals (
		id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL,
		message_id TEXT NOT NULL DEFAULT '',
		digest TEXT NOT NULL,
		body_json TEXT NOT NULL,
		basis_campaign_rev INTEGER NOT NULL DEFAULT 0,
		basis_calibration_digest TEXT NOT NULL DEFAULT '',
		basis_tainted INTEGER NOT NULL DEFAULT 0,
		status TEXT NOT NULL DEFAULT 'offered',
		launched_job_id TEXT NOT NULL DEFAULT '',
		created_at DATETIME NOT NULL,
		updated_at DATETIME NOT NULL,
		FOREIGN KEY (session_id) REFERENCES sessions(id)
	);

	CREATE TABLE IF NOT EXISTS campaign_states (
		session_id TEXT PRIMARY KEY,
		state_json TEXT NOT NULL,
		updated_at DATETIME NOT NULL,
		revision INTEGER NOT NULL DEFAULT 0,
		FOREIGN KEY (session_id) REFERENCES sessions(id)
	);

	CREATE TABLE IF NOT EXISTS campaign_versions (
		session_id TEXT NOT NULL,
		state_json TEXT NOT NULL,
		trigger TEXT NOT NULL DEFAULT '',
		created_at DATETIME NOT NULL,
		FOREIGN KEY (session_id) REFERENCES sessions(id)
	);
	CREATE INDEX IF NOT EXISTS idx_campaign_versions_session ON campaign_versions(session_id);

	-- Claim records: one immutable row per evaluated claim, giving every
	-- verdict a stable per-turn record ID that citations resolve. Amplitudes
	-- use -1 for "not evaluated" (tribunal consensus has no amplitudes);
	-- only claim_eval verdicts carry measured amplitudes.
	CREATE TABLE IF NOT EXISTS claim_records (
		id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL,
		turn_kind TEXT NOT NULL,
		statement TEXT NOT NULL,
		alpha REAL NOT NULL DEFAULT -1,
		beta REAL NOT NULL DEFAULT -1,
		gamma REAL NOT NULL DEFAULT -1,
		verdict TEXT NOT NULL,
		evidence_json TEXT NOT NULL DEFAULT '{}',
		created_at DATETIME NOT NULL,
		FOREIGN KEY (session_id) REFERENCES sessions(id)
	);
	CREATE INDEX IF NOT EXISTS idx_claims_session ON claim_records(session_id);

	-- Claim review history: decisions are append-only and separate from the
	-- immutable claim row. A claim's current review state is the newest row.
	-- B4: provenance joins as rows. A claim's evidence is a typed link to the
	-- measured record (job id + result digest), a tribunal turn, literature,
	-- or an explicit general-knowledge assertion — never a free JSON blob.
	CREATE TABLE IF NOT EXISTS claim_evidence (
		claim_id TEXT NOT NULL,
		kind TEXT NOT NULL,
		job_id TEXT NOT NULL DEFAULT '',
		result_sha256 TEXT NOT NULL DEFAULT '',
		receipt_entry_hash TEXT NOT NULL DEFAULT '',
		source_ref TEXT NOT NULL DEFAULT '',
		created_at DATETIME NOT NULL,
		PRIMARY KEY (claim_id, kind, job_id, source_ref),
		FOREIGN KEY (claim_id) REFERENCES claim_records(id)
	);
	CREATE INDEX IF NOT EXISTS idx_claim_evidence_claim ON claim_evidence(claim_id);

	CREATE TABLE IF NOT EXISTS claim_reviews (
		id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL,
		claim_id TEXT NOT NULL,
		decision TEXT NOT NULL,
		reason TEXT NOT NULL,
		reviewer TEXT NOT NULL,
		evidence_json TEXT NOT NULL DEFAULT '{}',
		created_at DATETIME NOT NULL,
		FOREIGN KEY (session_id) REFERENCES sessions(id),
		FOREIGN KEY (claim_id) REFERENCES claim_records(id)
	);
	CREATE INDEX IF NOT EXISTS idx_claim_reviews_claim ON claim_reviews(session_id, claim_id);

	CREATE TABLE IF NOT EXISTS canvas_layouts (
		session_id TEXT PRIMARY KEY,
		layout_json TEXT NOT NULL DEFAULT '{}',
		updated_at DATETIME NOT NULL
	);

	CREATE TABLE IF NOT EXISTS workbench_layouts (
		session_id TEXT PRIMARY KEY,
		revision INTEGER NOT NULL DEFAULT 0,
		document TEXT NOT NULL DEFAULT '{}',
		updated_at DATETIME NOT NULL,
		FOREIGN KEY (session_id) REFERENCES sessions(id)
	);

	CREATE TABLE IF NOT EXISTS workbench_views (
		session_id TEXT PRIMARY KEY,
		view_revision INTEGER NOT NULL DEFAULT 0,
		view_json TEXT NOT NULL DEFAULT '{}',
		view_digest TEXT NOT NULL DEFAULT '',
		updated_at DATETIME NOT NULL,
		FOREIGN KEY (session_id) REFERENCES sessions(id)
	);

	CREATE TABLE IF NOT EXISTS tasks (
		id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL,
		title TEXT NOT NULL,
		status TEXT NOT NULL DEFAULT 'open',
		source_domain TEXT NOT NULL DEFAULT '',
		source_id TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		FOREIGN KEY (session_id) REFERENCES sessions(id)
	);
	CREATE INDEX IF NOT EXISTS idx_tasks_session ON tasks(session_id);

	CREATE TABLE IF NOT EXISTS custom_agents (
		id TEXT PRIMARY KEY,
		manifest_json TEXT NOT NULL DEFAULT '{}',
		updated_at DATETIME NOT NULL
	);

	CREATE TABLE IF NOT EXISTS metasearch_proposals (
		id TEXT PRIMARY KEY,
		proposal_json TEXT NOT NULL DEFAULT '{}',
		updated_at DATETIME NOT NULL
	);

	-- E-12: job/result annotations (status lifecycle open|addressed|verified|dismissed).
	CREATE TABLE IF NOT EXISTS job_annotations (
		annotation_id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL,
		job_id TEXT NOT NULL,
		status TEXT NOT NULL DEFAULT 'open',
		body TEXT NOT NULL,
		author TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_job_annotations_job ON job_annotations(session_id, job_id, created_at DESC);

	-- C-12: durable closed-loop belief states and taste audits.
	CREATE TABLE IF NOT EXISTS belief_states (
		session_id TEXT PRIMARY KEY,
		state_json TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);
	CREATE TABLE IF NOT EXISTS tool_observations (
		observation_id TEXT NOT NULL,
		session_id TEXT NOT NULL,
		tool TEXT NOT NULL,
		data_json TEXT NOT NULL,
		created_at TEXT NOT NULL,
		PRIMARY KEY (session_id, observation_id)
	);

	CREATE TABLE IF NOT EXISTS taste_audits (
		audit_id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL,
		report_json TEXT NOT NULL,
		created_at TEXT NOT NULL
	);

	CREATE INDEX IF NOT EXISTS idx_chat_session ON chat_messages(session_id);
	CREATE INDEX IF NOT EXISTS idx_jobs_session ON jobs(session_id);
	CREATE INDEX IF NOT EXISTS idx_ledger_session ON ledger_events(session_id);
	CREATE INDEX IF NOT EXISTS idx_ledger_type ON ledger_events(event_type, id);
	-- E-11: indexed (session, event_type, prediction_hash) lookup. The vault
	-- used to replay up to 5000 events per seal/evaluation fetch.
	CREATE INDEX IF NOT EXISTS idx_ledger_prediction_hash ON ledger_events(session_id, event_type, json_extract(payload, '$.prediction_hash'));

	-- Idempotency receipts (S1): content-bound deduplication keys for spend
	-- mutations. One row per (session, request_id): the first execution
	-- claims IN_PROGRESS, then records its terminal outcome. Retries replay
	-- the stored receipt byte-identical; same-ID-different-content 409s.
	-- Spend receipts are audit: no TTL, never deleted.
	-- Workflow journal: created before dispatch, steps advanced only after
	-- their terminal result is persisted. status=running on boot means an
	-- interrupted run; it is surfaced as repair_required, never guessed.
	CREATE TABLE IF NOT EXISTS workflow_runs (
		id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL,
		external_id TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'running',
		workflow_json TEXT NOT NULL,
		budget_ceiling_micro_usd INTEGER NOT NULL DEFAULT 0,
		spent_micro_usd INTEGER NOT NULL DEFAULT 0,
		error TEXT NOT NULL DEFAULT '',
		created_at DATETIME NOT NULL,
		updated_at DATETIME NOT NULL,
		FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
	);
	CREATE INDEX IF NOT EXISTS idx_workflow_runs_session ON workflow_runs(session_id, created_at);
	CREATE TABLE IF NOT EXISTS workflow_steps (
		run_id TEXT NOT NULL,
		step_id TEXT NOT NULL,
		ordinal INTEGER NOT NULL DEFAULT 0,
		tool TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'pending',
		job_id TEXT NOT NULL DEFAULT '',
		result_json TEXT NOT NULL DEFAULT '',
		error TEXT NOT NULL DEFAULT '',
		updated_at DATETIME NOT NULL,
		PRIMARY KEY (run_id, step_id),
		FOREIGN KEY (run_id) REFERENCES workflow_runs(id) ON DELETE CASCADE
	);
	CREATE TABLE IF NOT EXISTS workflow_approvals (
		token_hash TEXT PRIMARY KEY,
		session_id TEXT NOT NULL,
		workflow_sha256 TEXT NOT NULL,
		approved_by TEXT NOT NULL DEFAULT '',
		expires_at DATETIME NOT NULL,
		created_at DATETIME NOT NULL,
		used_at DATETIME NOT NULL DEFAULT '',
		FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
	);

	CREATE TABLE IF NOT EXISTS chat_feedback (
		message_id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL,
		vote TEXT NOT NULL,
		reason TEXT NOT NULL DEFAULT '',
		actor TEXT NOT NULL DEFAULT '',
		created_at DATETIME NOT NULL,
		updated_at DATETIME NOT NULL,
		FOREIGN KEY (session_id) REFERENCES sessions(id)
	);
	CREATE INDEX IF NOT EXISTS idx_chat_feedback_session ON chat_feedback(session_id);

	-- Server-owned notification read/resolve state. Notifications themselves
	-- are derived from obligations + selected ledger events, so the audit
	-- chain stays the source and this table only records user disposition.
	CREATE TABLE IF NOT EXISTS skill_disabled (
		name TEXT PRIMARY KEY,
		disabled_at DATETIME NOT NULL
	);

	CREATE TABLE IF NOT EXISTS notification_prefs (
		session_id TEXT PRIMARY KEY,
		quiet INTEGER NOT NULL DEFAULT 0,
		muted_kinds_json TEXT NOT NULL DEFAULT '[]',
		updated_at DATETIME NOT NULL,
		FOREIGN KEY (session_id) REFERENCES sessions(id)
	);

	CREATE TABLE IF NOT EXISTS notification_states (
		session_id TEXT NOT NULL,
		notification_key TEXT NOT NULL,
		read_at DATETIME NOT NULL DEFAULT '',
		resolved_at DATETIME NOT NULL DEFAULT '',
		PRIMARY KEY (session_id, notification_key)
	);

	CREATE TABLE IF NOT EXISTS idempotency_keys (
		session_id TEXT NOT NULL,
		request_id TEXT NOT NULL,
		content_hash TEXT NOT NULL,
		rail TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'IN_PROGRESS',
		status_code INTEGER NOT NULL DEFAULT 0,
		receipt_kind TEXT NOT NULL DEFAULT '',
		receipt_body TEXT NOT NULL DEFAULT '',
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
		PRIMARY KEY (session_id, request_id)
	);

	-- M0 (Doc 2 Gap #3): durable frozen calibration snapshots queried by
	-- kubona/qec/circuits.py (load_heron_calibration_from_ledger) instead of
	-- scanning jobs.result_json with LIKE.
	CREATE TABLE IF NOT EXISTS calibration_snapshots (
		id TEXT PRIMARY KEY,
		backend TEXT NOT NULL DEFAULT '',
		payload_json TEXT NOT NULL,
		created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_calibration_snapshots_backend ON calibration_snapshots(backend, created_at DESC);
	` + obligationSchema + scoresSchema + manuscriptsSchema + hypothesesSchema + plansSchema + autonomySchema + knowledgeSchema + tenantAgenticSchema + toolApprovalsSchema + discoveryClaimsSchema + codesignRunsSchema + qecRunsSchema + labClaimsSchema + blackboardSchema + missionsSchema + preregSchema + vaultLeasesSchema

	if _, err := db.Exec(initSchema); err != nil {
		db.Close()
		releaseLock(lockFile)
		return nil, fmt.Errorf("failed to initialize ledger schema: %w", err)
	}

	if err := migrateLegacySchema(db); err != nil {
		db.Close()
		releaseLock(lockFile)
		return nil, err
	}
	if err := migrateQecRunNullableMetrics(db); err != nil {
		db.Close()
		releaseLock(lockFile)
		return nil, fmt.Errorf("qec_runs nullable metrics migration: %w", err)
	}
	if err := ensureTransparencyLeaves(db); err != nil {
		db.Close()
		releaseLock(lockFile)
		return nil, fmt.Errorf("transparency log backfill: %w", err)
	}
	if err := recordSchemaVersion(db); err != nil {
		db.Close()
		releaseLock(lockFile)
		return nil, err
	}

	// Production posture: refuse to serve a ledger whose FK graph is already
	// broken. Enabling enforcement without this check would only fail later,
	// on the first insert, with an opaque constraint error.
	if opts.EnforceForeignKeys {
		if err := verifyNoFKOrphans(db); err != nil {
			db.Close()
			releaseLock(lockFile)
			return nil, err
		}
	}

	l := &Ledger{db: db, lockFile: lockFile, dbPath: dbPath, preMigrationBackup: backupPath}
	l.replayProvenanceSpool()
	return l, nil
}

// verifyNoFKOrphans is the production startup gate. It reports a bounded
// sample so the operator can act without a wall of row ids.
func verifyNoFKOrphans(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		return fmt.Errorf("foreign-key audit: %w", err)
	}
	defer rows.Close()
	count := 0
	var sample []string
	for rows.Next() {
		var table, parent string
		var rowID, fkID int64
		if err := rows.Scan(&table, &rowID, &parent, &fkID); err != nil {
			return fmt.Errorf("foreign-key audit scan: %w", err)
		}
		count++
		if len(sample) < 5 {
			sample = append(sample, fmt.Sprintf("%s/%d->%s", table, rowID, parent))
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("foreign-key audit rows: %w", err)
	}
	if count != 0 {
		return fmt.Errorf("ledger has %d foreign-key orphan row(s) [%s]: repair with `kubonad fk-quarantine --apply` after a verified backup, then restart", count, strings.Join(sample, ", "))
	}
	return nil
}

// migrateLegacySchema is the compatibility path for databases created
// before the current schema. It is intentionally explicit rather than a
// generic migrator: every statement is idempotent on a fresh DB and every
// unexpected error is returned, not swallowed. "Duplicate column" is the
// only expected ADD error; "no such column"/"syntax error" are the only
// expected DROP errors (already absent, or SQLite < 3.35).
func migrateLegacySchema(db *sql.DB) error {
	addColumns := []string{
		`ALTER TABLE ledger_events ADD COLUMN prev_hash TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE ledger_events ADD COLUMN entry_hash TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE ledger_events ADD COLUMN signer_pubkey_hex TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE ledger_events ADD COLUMN signature_hex TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE ledger_events ADD COLUMN tenant_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE ledger_events ADD COLUMN conf_label TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE ledger_events ADD COLUMN hash_version INTEGER NOT NULL DEFAULT 1`,
		`ALTER TABLE ledger_events ADD COLUMN signature_domain TEXT NOT NULL DEFAULT 'chain'`,
		`ALTER TABLE sessions ADD COLUMN spend_limit_micro_usd INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE sessions ADD COLUMN current_spend_micro_usd INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE sessions ADD COLUMN tenant_id TEXT NOT NULL DEFAULT 'default'`,
		`ALTER TABLE sessions ADD COLUMN updated_at DATETIME`,
		`ALTER TABLE tenants ADD COLUMN spend_ceiling_micro_usd INTEGER NOT NULL DEFAULT 150000000`,
		`ALTER TABLE tenants ADD COLUMN spent_micro_usd INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE jobs ADD COLUMN reserved_tenant TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE jobs ADD COLUMN reserved_amount_micro_usd INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE jobs ADD COLUMN compiler_used TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE jobs ADD COLUMN fallback_estimate INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE jobs ADD COLUMN mandate_ref TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE jobs ADD COLUMN owner_epoch INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE jobs ADD COLUMN attempt_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE jobs ADD COLUMN dispatched_at DATETIME`,
		`ALTER TABLE jobs ADD COLUMN vendor_ref TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE jobs ADD COLUMN request_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE campaign_states ADD COLUMN revision INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE chat_messages ADD COLUMN duration_ms INTEGER`,
		`ALTER TABLE chat_messages ADD COLUMN usage_json TEXT`,
		`ALTER TABLE chat_messages ADD COLUMN proposal_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE chat_messages ADD COLUMN citations_json TEXT`,
		`ALTER TABLE proposals ADD COLUMN basis_tainted INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE chat_messages ADD COLUMN proposal_digest TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE chat_messages ADD COLUMN tool_calls_json TEXT`,
		`ALTER TABLE chat_messages ADD COLUMN agent_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE loops ADD COLUMN harness_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE loops ADD COLUMN last_activity DATETIME`,
		`ALTER TABLE loops ADD COLUMN drain INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE loops ADD COLUMN reserved_tenant TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE loops ADD COLUMN reserved_amount_micro_usd INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE loops ADD COLUMN consumed_amount_micro_usd INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE loops ADD COLUMN request_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE claim_records ADD COLUMN request_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE manuscripts ADD COLUMN request_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE manuscript_citations ADD COLUMN claim_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE manuscript_citations ADD COLUMN source_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE manuscript_citations ADD COLUMN verified INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE hypotheses ADD COLUMN novelty_method TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE hypotheses ADD COLUMN spec_patch_json TEXT NOT NULL DEFAULT '{}'`,
		`ALTER TABLE experiment_plans ADD COLUMN spec_basis_json TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE manuscripts ADD COLUMN verification_json TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE experiment_plans ADD COLUMN risk TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE experiment_plans ADD COLUMN risk_reasons_json TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE experiment_plans ADD COLUMN deferred_until TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE experiment_plans ADD COLUMN defer_reason TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE experiment_plans ADD COLUMN review_feedback TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE experiment_plans ADD COLUMN reviewed_at TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE experiment_plans ADD COLUMN risk_categories_json TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE discovery_claims ADD COLUMN kind TEXT NOT NULL DEFAULT 'qec_code'`,
		`ALTER TABLE discovery_claims ADD COLUMN summary TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE discovery_claims ADD COLUMN alg_csv TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE discovery_claims ADD COLUMN kid TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE discovery_claims ADD COLUMN mldsa_pubkey_hex TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE discovery_claims ADD COLUMN operator_dual_signature_json TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE qec_runs ADD COLUMN circuit_qubits INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE qec_runs ADD COLUMN d_circ INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE qec_runs ADD COLUMN provenance_tier TEXT NOT NULL DEFAULT 'server_measured'`,
		`ALTER TABLE qec_runs ADD COLUMN job_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE qec_runs ADD COLUMN baseline_run_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE qec_runs ADD COLUMN kind TEXT NOT NULL DEFAULT 'qec_run'`,
		`ALTER TABLE qec_runs ADD COLUMN code_name TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE qec_runs ADD COLUMN threshold REAL NOT NULL DEFAULT 0`,
		`ALTER TABLE qec_runs ADD COLUMN d_kind TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE lab_claims ADD COLUMN provenance_tier TEXT NOT NULL DEFAULT 'server_measured'`,
		`ALTER TABLE lab_claims ADD COLUMN verified_run_ids_json TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE experiment_plans ADD COLUMN spec_sha256 TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE experiment_plans ADD COLUMN approval_consumed_at TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE run_allowances ADD COLUMN kid TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE run_allowances ADD COLUMN mldsa_pubkey_hex TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE run_allowances ADD COLUMN dual_signature_json TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE manuscript_signoffs ADD COLUMN kid TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE manuscript_signoffs ADD COLUMN mldsa_pubkey_hex TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE manuscript_signoffs ADD COLUMN dual_signature_json TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE manuscript_artifacts ADD COLUMN encoding TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE manuscript_artifacts ADD COLUMN kid TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE manuscript_artifacts ADD COLUMN plain_size INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE transparency_checkpoints ADD COLUMN slhdsa_cosig_json TEXT NOT NULL DEFAULT ''`,
	}
	for _, stmt := range addColumns {
		if err := execMigration(db, stmt, "duplicate column name"); err != nil {
			return err
		}
	}
	// Idempotent create: one manuscript per (session, explicit request id).
	// Created after the ALTER so an existing ledger without the column is
	// migrated before the index is built.
	if err := execMigration(db, `CREATE UNIQUE INDEX IF NOT EXISTS idx_manuscripts_request
		ON manuscripts(session_id, request_id) WHERE request_id != ''`); err != nil {
		return err
	}
	// Ordering indexes are built after the legacy ALTERs: a pre-current
	// sessions table had no updated_at until the migration above, so
	// creating these in initSchema would fail on the very databases the
	// compatibility path exists for.
	for _, stmt := range []string{
		`CREATE INDEX IF NOT EXISTS idx_chat_session_created ON chat_messages(session_id, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_jobs_session_created ON jobs(session_id, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_updated ON sessions(updated_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_tenant_updated ON sessions(tenant_id, updated_at DESC)`,
	} {
		if err := execMigration(db, stmt); err != nil {
			return err
		}
	}

	// One-time backfills only when the legacy REAL column is present. On a
	// fresh DB the column never existed; the UPDATE would fail and must not
	// be treated as an ignorable error.
	backfills := []struct {
		table, column, stmt string
	}{
		{"sessions", "spend_limit_usd", `UPDATE sessions SET spend_limit_micro_usd = CAST(ROUND(spend_limit_usd * 1000000) AS INTEGER) WHERE spend_limit_micro_usd = 0 AND spend_limit_usd IS NOT NULL AND spend_limit_usd <> 0`},
		{"sessions", "current_spend_usd", `UPDATE sessions SET current_spend_micro_usd = CAST(ROUND(current_spend_usd * 1000000) AS INTEGER) WHERE current_spend_micro_usd = 0 AND current_spend_usd IS NOT NULL AND current_spend_usd <> 0`},
		{"tenants", "spend_ceiling_usd", `UPDATE tenants SET spend_ceiling_micro_usd = CAST(ROUND(spend_ceiling_usd * 1000000) AS INTEGER) WHERE spend_ceiling_micro_usd = 0 AND spend_ceiling_usd IS NOT NULL AND spend_ceiling_usd <> 0`},
		{"tenants", "spent_usd", `UPDATE tenants SET spent_micro_usd = CAST(ROUND(spent_usd * 1000000) AS INTEGER) WHERE spent_micro_usd = 0 AND spent_usd IS NOT NULL AND spent_usd <> 0`},
		{"jobs", "reserved_amount", `UPDATE jobs SET reserved_amount_micro_usd = CAST(ROUND(reserved_amount * 1000000) AS INTEGER) WHERE reserved_amount_micro_usd = 0 AND reserved_amount > 0`},
		{"loops", "reserved_amount", `UPDATE loops SET reserved_amount_micro_usd = CAST(ROUND(reserved_amount * 1000000) AS INTEGER) WHERE reserved_amount_micro_usd = 0 AND reserved_amount > 0`},
		{"loops", "consumed_amount", `UPDATE loops SET consumed_amount_micro_usd = CAST(ROUND(consumed_amount * 1000000) AS INTEGER) WHERE consumed_amount_micro_usd = 0 AND consumed_amount > 0`},
	}
	for _, b := range backfills {
		ok, err := columnExists(db, b.table, b.column)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if err := execMigration(db, b.stmt); err != nil {
			return err
		}
	}

	// Normalize pre-migration rows (ALTER ... DEFAULT '' backfills '').
	for _, stmt := range []string{
		`UPDATE ledger_events SET tenant_id = 'default' WHERE tenant_id = ''`,
		`UPDATE sessions SET tenant_id = 'default' WHERE tenant_id = ''`,
		`UPDATE ledger_events SET conf_label = 'tenant/' || tenant_id WHERE conf_label = ''`,
	} {
		if err := execMigration(db, stmt); err != nil {
			return err
		}
	}

	// Seed the default lab tenant (first-write admin key bootstrap happens
	// in the tenants package; the row must exist for FK-less joins).
	if err := execMigration(db, `INSERT OR IGNORE INTO tenants (id, display_name, admin_pubkey_hex, autonomy_level, spend_ceiling_micro_usd, status, created_at) VALUES ('default', 'Default lab', '', 'L1', 150000000, 'active', CURRENT_TIMESTAMP)`); err != nil {
		return err
	}

	// Drop the legacy REAL money projection only when present. SQLite <3.35
	// has no DROP COLUMN; ignore only that syntax error (the columns are
	// then dead but never read or written).
	drops := []struct {
		table, column, stmt string
	}{
		{"sessions", "spend_limit_usd", `ALTER TABLE sessions DROP COLUMN spend_limit_usd`},
		{"sessions", "current_spend_usd", `ALTER TABLE sessions DROP COLUMN current_spend_usd`},
		{"tenants", "spend_ceiling_usd", `ALTER TABLE tenants DROP COLUMN spend_ceiling_usd`},
		{"tenants", "spent_usd", `ALTER TABLE tenants DROP COLUMN spent_usd`},
		{"jobs", "reserved_amount", `ALTER TABLE jobs DROP COLUMN reserved_amount`},
		{"loops", "reserved_amount", `ALTER TABLE loops DROP COLUMN reserved_amount`},
		{"loops", "consumed_amount", `ALTER TABLE loops DROP COLUMN consumed_amount`},
	}
	for _, d := range drops {
		ok, err := columnExists(db, d.table, d.column)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if err := execMigration(db, d.stmt, "no such column", "syntax error"); err != nil {
			return err
		}
	}
	// One idempotency key per session. Empty request ids are the unkeyed
	// historical rows and are not unique.
	if err := execMigration(db, `CREATE UNIQUE INDEX IF NOT EXISTS idx_jobs_session_request ON jobs(session_id, request_id) WHERE request_id <> ''`); err != nil {
		return err
	}
	if err := execMigration(db, `CREATE UNIQUE INDEX IF NOT EXISTS idx_loops_session_request ON loops(session_id, request_id) WHERE request_id <> ''`); err != nil {
		return err
	}
	if err := execMigration(db, `CREATE UNIQUE INDEX IF NOT EXISTS idx_claims_session_request ON claim_records(session_id, request_id) WHERE request_id <> ''`); err != nil {
		return err
	}
	// Identity columns do not move after they are written, and an
	// outcome-unknown row cannot be deleted out from under its reservation.
	for _, stmt := range []string{
		`DROP TRIGGER IF EXISTS jobs_identity_immutable`,
		`CREATE TRIGGER jobs_identity_immutable BEFORE UPDATE ON jobs
		 WHEN (OLD.request_id <> '' AND NEW.request_id <> OLD.request_id)
		   OR (OLD.vendor_ref <> '' AND NEW.vendor_ref <> OLD.vendor_ref)
		   OR (OLD.owner_epoch <> 0 AND NEW.owner_epoch <> OLD.owner_epoch)
		   OR (OLD.attempt_id <> '' AND NEW.attempt_id <> OLD.attempt_id)
		 BEGIN
		   SELECT RAISE(ABORT, 'job identity is immutable');
		 END`,
		`DROP TRIGGER IF EXISTS jobs_outcome_unknown_nodelete`,
		`CREATE TRIGGER jobs_outcome_unknown_nodelete BEFORE DELETE ON jobs
		 WHEN OLD.status = 'JOB_STATUS_OUTCOME_UNKNOWN'
		 BEGIN
		   SELECT RAISE(ABORT, 'outcome-unknown job cannot be deleted');
		 END`,
	} {
		if err := execMigration(db, stmt); err != nil {
			return err
		}
	}
	return nil
}

// execMigration runs one compatibility statement. It ignores only the named
// expected errors and returns every other failure with the statement that
// caused it. A migration that fails silently is a schema that lies.
func execMigration(db *sql.DB, stmt string, ignore ...string) error {
	_, err := db.Exec(stmt)
	if err == nil {
		return nil
	}
	msg := strings.ToLower(err.Error())
	for _, s := range ignore {
		if strings.Contains(msg, strings.ToLower(s)) {
			return nil
		}
	}
	return fmt.Errorf("migration failed (%s): %w", stmt, err)
}

// columnExists reports whether a table currently has a column. Table names
// are compile-time constants, never caller input.
func columnExists(db *sql.DB, table, column string) (bool, error) {
	rows, err := db.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid       int
			name      string
			ctype     string
			notnull   int
			dfltValue sql.NullString
			pk        int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dfltValue, &pk); err != nil {
			return false, err
		}
		if strings.EqualFold(name, column) {
			return true, nil
		}
	}
	return false, rows.Err()
}

// releaseLock drops a state-dir flock best-effort (open-failure paths).
func releaseLock(f *os.File) {
	if f == nil {
		return
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	f.Close()
}

func (l *Ledger) DB() *sql.DB {
	return l.db
}

func (l *Ledger) getLatestEntryHashLocked(sessionID string) string {
	// W2.13 design (not a bug): chains are PER-SESSION — prev_hash links
	// the latest event of the same session_id, not the global tip. A
	// global chain would serialize every tenant's writes through one tip
	// and let one session's fork invalidate another's; per-session chains
	// keep each lab's audit trail independent (VerifyChain audits one
	// session or all sessions chain-by-chain). The empty-session ("")
	// branch covers pre-tenancy/global-plane rows only.
	var hash string
	var query string
	var row *sql.Row
	if sessionID != "" {
		query = `SELECT entry_hash FROM ledger_events WHERE session_id = ? AND entry_hash != '' ORDER BY id DESC LIMIT 1`
		row = l.db.QueryRow(query, sessionID)
	} else {
		query = `SELECT entry_hash FROM ledger_events WHERE session_id = '' AND entry_hash != '' ORDER BY id DESC LIMIT 1`
		row = l.db.QueryRow(query)
	}
	if err := row.Scan(&hash); err != nil || hash == "" {
		return "0000000000000000000000000000000000000000000000000000000000000000"
	}
	return hash
}

// ResolveSessionTenant returns the owning tenant ID for a session (or "default").
func (l *Ledger) ResolveSessionTenant(sessionID string) string {
	l.lock.RLock()
	defer l.lock.RUnlock()
	return l.resolveTenantLocked(sessionID)
}

// resolveTenantLocked maps a session to its owning lab tenant. Unknown or
// empty sessions resolve to 'default' so pre-tenancy rows stay readable.
// Callers must hold the ledger lock (appends already hold the write lock).
func (l *Ledger) resolveTenantLocked(sessionID string) string {
	if sessionID == "" {
		return "default"
	}
	var tenant string
	if err := l.db.QueryRow(`SELECT tenant_id FROM sessions WHERE id = ?`, sessionID).Scan(&tenant); err == nil && tenant != "" {
		return tenant
	}
	// Tenant-scoped events use the tenant id as the session_id. Without this
	// fallback they were attributed to "default", leaking lab events into the
	// wrong tenant's audit view (round-2 audit GOD-07).
	if err := l.db.QueryRow(`SELECT id FROM tenants WHERE id = ?`, sessionID).Scan(&tenant); err == nil && tenant != "" {
		return tenant
	}
	return "default"
}

// AppendSignedEvent writes a cryptographic, RFC 8032 Ed25519-signed event record into SQLite WAL
func (l *Ledger) AppendSignedEvent(sessionID string, eventType string, payload any, privKey kcrypto.Ed25519PrivateKey) (*EventRecord, error) {
	// S6 closed taxonomy: unregistered types refuse here, so a typo'd
	// type can never silently fork the audit trail. Register new types
	// in events.go (KnownEventTypes) with their payload contract.
	if !IsKnownEventType(eventType) {
		return nil, fmt.Errorf("unregistered event_type %q: add it to KnownEventTypes (pkg/ledger/events.go) with its payload contract", eventType)
	}
	l.lock.Lock()
	defer l.lock.Unlock()

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal event payload: %w", err)
	}
	data, err = screenPayload(data)
	if err != nil {
		return nil, err
	}

	ts := time.Now().UTC().Format(time.RFC3339)
	tenantID := l.resolveTenantLocked(sessionID)
	label := "tenant/" + tenantID
	prevHash := l.getLatestEntryHashLocked(sessionID)
	digest := chainDigestBytesV2(prevHash, sessionID, tenantID, label, ts, eventType, data)
	entryHashHex := hex.EncodeToString(digest[:])

	var signerPubHex, sigHex string
	var dual *EventDualSignature
	if len(privKey) == kcrypto.Ed25519PrivateKeySize {
		sig := kcrypto.Ed25519Sign(privKey, digest[:])
		sigHex = hex.EncodeToString(sig)
		pub := privKey.Public().(kcrypto.Ed25519PublicKey)
		signerPubHex = hex.EncodeToString(pub)
		dual, err = buildEventDualSignature(privKey, digest)
		if err != nil {
			return nil, fmt.Errorf("build dual signature: %w", err)
		}
	}
	ev := &EventRecord{
		Timestamp: ts, SessionID: sessionID, TenantID: tenantID, ConfLabel: label,
		EventType: eventType, Payload: json.RawMessage(data), PrevHash: prevHash,
		EntryHash: entryHashHex, SignerPubkey: signerPubHex, Signature: sigHex,
		HashVersion: 2, SignatureDomain: "chain", DualSignature: dual,
	}
	tx, err := l.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin signed event: %w", err)
	}
	id, err := insertLedgerEventLocked(tx, ev, dual)
	if err != nil {
		_ = tx.Rollback()
		return nil, fmt.Errorf("failed to insert signed event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit signed event: %w", err)
	}
	ev.ID = id
	if dual != nil {
		dual.EventID = id
	}
	return ev, nil
}

// AppendEventWithTenant writes an unsigned event with an explicit tenant
// scope. Used for receipts that must outlive the session row (session_deleted)
// so the event carries the lab attribution instead of resolving to default.
// screenPayload is the S9 ledger-write secret screen. Event payloads are
// audit evidence, never a credential store; a recognised secret shape is
// replaced before hashing/insertion. If redaction would break JSON, the append
// refuses rather than writing an unparseable payload.
func screenPayload(data []byte) ([]byte, error) {
	if !secret.ContainsSecret(string(data)) {
		return data, nil
	}
	clean, _ := secret.Redact(string(data))
	if !json.Valid([]byte(clean)) {
		return nil, fmt.Errorf("event payload contains a credential shape and redaction would corrupt JSON; refusing append")
	}
	return []byte(clean), nil
}

func (l *Ledger) AppendEventWithTenant(sessionID, tenantID, eventType string, payload any, privKey kcrypto.Ed25519PrivateKey) (*EventRecord, error) {
	if !IsKnownEventType(eventType) {
		return nil, fmt.Errorf("unregistered event_type %q: add it to KnownEventTypes (pkg/ledger/events.go) with its payload contract", eventType)
	}
	l.lock.Lock()
	defer l.lock.Unlock()
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal event payload: %w", err)
	}
	data, err = screenPayload(data)
	if err != nil {
		return nil, err
	}
	if tenantID == "" {
		tenantID = l.resolveTenantLocked(sessionID)
	}
	ts := time.Now().UTC().Format(time.RFC3339)
	label := "tenant/" + tenantID
	prevHash := l.getLatestEntryHashLocked(sessionID)
	digest := chainDigestBytesV2(prevHash, sessionID, tenantID, label, ts, eventType, data)
	entryHashHex := hex.EncodeToString(digest[:])
	var signerPubHex, sigHex string
	var dual *EventDualSignature
	if len(privKey) == kcrypto.Ed25519PrivateKeySize {
		sigHex = hex.EncodeToString(kcrypto.Ed25519Sign(privKey, digest[:]))
		signerPubHex = hex.EncodeToString(privKey.Public().(kcrypto.Ed25519PublicKey))
		dual, err = buildEventDualSignature(privKey, digest)
		if err != nil {
			return nil, fmt.Errorf("build dual signature: %w", err)
		}
	}
	ev := &EventRecord{
		Timestamp: ts, SessionID: sessionID, TenantID: tenantID,
		ConfLabel: label, EventType: eventType, Payload: json.RawMessage(data),
		PrevHash: prevHash, EntryHash: entryHashHex, SignerPubkey: signerPubHex,
		Signature: sigHex, HashVersion: 2, SignatureDomain: "chain", DualSignature: dual,
	}
	tx, err := l.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin tenant event: %w", err)
	}
	id, err := insertLedgerEventLocked(tx, ev, dual)
	if err != nil {
		_ = tx.Rollback()
		return nil, fmt.Errorf("failed to insert tenant-scoped event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit tenant event: %w", err)
	}
	ev.ID = id
	if dual != nil {
		dual.EventID = id
	}
	return ev, nil
}

// AppendEvent writes an unsigned event with cryptographic hash chaining
func (l *Ledger) AppendEvent(sessionID string, eventType string, payload any) error {
	_, err := l.AppendSignedEvent(sessionID, eventType, payload, nil)
	return err
}

// CanonicalHash (I1, single source) hashes a value over sorted-key JSON,
// so digests are stable across key order and process restarts. Used by the
// idempotency guard and the session-migration manifest — never a second
// copy elsewhere.
func CanonicalHash(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("content not hashable: %w", err)
	}
	sum := kcrypto.HashSHA256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// Idempotency rail statuses (S1). Keys move IN_PROGRESS -> COMPLETE exactly
// once; a COMPLETE row is terminal and replays forever.
const (
	IdemStatusInProgress = "IN_PROGRESS"
	IdemStatusComplete   = "COMPLETE"
)

// IdempotencyRecord is one claimed request key with its terminal receipt.
type IdempotencyRecord struct {
	SessionID   string
	RequestID   string
	ContentHash string
	Rail        string
	Status      string
	StatusCode  int
	ReceiptKind string // "json" (raw body bytes) or "text" (http.Error message)
	ReceiptBody string
	CreatedAt   string
	UpdatedAt   string
}

// IdemLookup returns the key row, or found=false when no execution has
// claimed this (session, request) pair yet.
func (l *Ledger) IdemLookup(sessionID, requestID string) (IdempotencyRecord, bool, error) {
	l.lock.RLock()
	defer l.lock.RUnlock()
	var rec IdempotencyRecord
	err := l.db.QueryRow(
		`SELECT session_id, request_id, content_hash, rail, status, status_code, receipt_kind, receipt_body, created_at, updated_at FROM idempotency_keys WHERE session_id = ? AND request_id = ?`,
		sessionID, requestID).Scan(
		&rec.SessionID, &rec.RequestID, &rec.ContentHash, &rec.Rail, &rec.Status,
		&rec.StatusCode, &rec.ReceiptKind, &rec.ReceiptBody, &rec.CreatedAt, &rec.UpdatedAt)
	if err == sql.ErrNoRows {
		return IdempotencyRecord{}, false, nil
	}
	if err != nil {
		return IdempotencyRecord{}, false, fmt.Errorf("idempotency lookup failed: %w", err)
	}
	return rec, true, nil
}

// IdemClaim inserts an IN_PROGRESS row. A primary-key conflict means a
// duplicate is already claimed (or completed): the caller must re-read via
// IdemLookup instead of executing.
//
// W2.11: only a PRIMARY-KEY conflict means "already claimed". Any other
// insert error (disk, schema, NOT NULL) used to fall into the re-read and
// come back as "already claimed" whenever a row happened to exist —
// masking the real failure. Non-PK errors now surface wrapped.
func (l *Ledger) IdemClaim(sessionID, requestID, contentHash, rail string) error {
	l.lock.Lock()
	defer l.lock.Unlock()
	_, err := l.db.Exec(
		`INSERT INTO idempotency_keys (session_id, request_id, content_hash, rail, status, updated_at) VALUES (?, ?, ?, ?, ?, CURRENT_TIMESTAMP)`,
		sessionID, requestID, contentHash, rail, IdemStatusInProgress)
	if err == nil {
		return nil
	}
	if !isPrimaryKeyConflict(err) {
		return fmt.Errorf("idempotency claim failed: %w", err)
	}
	var existing IdempotencyRecord
	qerr := l.db.QueryRow(
		`SELECT session_id, request_id, content_hash, rail, status, status_code, receipt_kind, receipt_body, created_at, updated_at FROM idempotency_keys WHERE session_id = ? AND request_id = ?`,
		sessionID, requestID).Scan(
		&existing.SessionID, &existing.RequestID, &existing.ContentHash, &existing.Rail, &existing.Status,
		&existing.StatusCode, &existing.ReceiptKind, &existing.ReceiptBody, &existing.CreatedAt, &existing.UpdatedAt)
	if qerr == sql.ErrNoRows {
		return fmt.Errorf("idempotency claim failed: %w", err)
	}
	if qerr != nil {
		return fmt.Errorf("idempotency claim failed: %w", err)
	}
	return fmt.Errorf("idempotency key already claimed")
}

// isPrimaryKeyConflict reports a SQLite PRIMARY KEY violation (W2.11).
// mattn exposes Code()/ExtendedCode() (19 = CONSTRAINT, 1555 = PRIMARYKEY);
// anything else — disk, schema, NOT NULL — is a real failure, never a race.
func isPrimaryKeyConflict(err error) bool {
	var ec interface{ ExtendedCode() int }
	if errors.As(err, &ec) {
		if code := ec.ExtendedCode(); code != 1555 && code != 19 {
			return false
		}
		return strings.Contains(err.Error(), "UNIQUE constraint failed")
	}
	return strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// IdemComplete records the terminal outcome. It only transitions
// IN_PROGRESS rows: completing an already-completed (or reclaimed) key is a
// no-op returning found=false, so a leader orphaned by a reclaim never
// overwrites the reclaimer's receipt.
func (l *Ledger) IdemComplete(sessionID, requestID string, statusCode int, receiptKind, receiptBody string) (bool, error) {
	l.lock.Lock()
	defer l.lock.Unlock()
	res, err := l.db.Exec(
		`UPDATE idempotency_keys SET status = ?, status_code = ?, receipt_kind = ?, receipt_body = ?, updated_at = CURRENT_TIMESTAMP WHERE session_id = ? AND request_id = ? AND status = ?`,
		IdemStatusComplete, statusCode, receiptKind, receiptBody, sessionID, requestID, IdemStatusInProgress)
	if err != nil {
		return false, fmt.Errorf("idempotency complete failed: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("idempotency complete failed: %w", err)
	}
	return n == 1, nil
}

// IdemDelete removes a key row (reclaim of a stale IN_PROGRESS claim, or
// unwinding a claim whose execution result could not be sealed).
func (l *Ledger) IdemDelete(sessionID, requestID string) error {
	l.lock.Lock()
	defer l.lock.Unlock()
	_, err := l.db.Exec(`DELETE FROM idempotency_keys WHERE session_id = ? AND request_id = ?`, sessionID, requestID)
	if err != nil {
		return fmt.Errorf("idempotency delete failed: %w", err)
	}
	return nil
}

// AppendExternalEvent writes an event signed by an external client/tenant with cryptographic hash chaining
func (l *Ledger) AppendExternalEvent(sessionID string, eventType string, payload any, pubKeyHex, sigHex string) (*EventRecord, error) {
	if !IsKnownEventType(eventType) {
		return nil, fmt.Errorf("unregistered event_type %q: add it to KnownEventTypes (pkg/ledger/events.go) with its payload contract", eventType)
	}
	l.lock.Lock()
	defer l.lock.Unlock()

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal event payload: %w", err)
	}
	data, err = screenPayload(data)
	if err != nil {
		return nil, err
	}

	ts := time.Now().UTC().Format(time.RFC3339)
	tenantID := l.resolveTenantLocked(sessionID)
	label := "tenant/" + tenantID
	prevHash := l.getLatestEntryHashLocked(sessionID)
	digest := chainDigestBytesV2(prevHash, sessionID, tenantID, label, ts, eventType, data)
	entryHashHex := hex.EncodeToString(digest[:])

	sigDomain := "external-opaque"
	if strings.HasPrefix(eventType, "mandate_verified") {
		sigDomain = "mandate-v1"
	}
	ev := &EventRecord{
		Timestamp: ts, SessionID: sessionID, TenantID: tenantID, ConfLabel: label,
		EventType: eventType, Payload: json.RawMessage(data), PrevHash: prevHash,
		EntryHash: entryHashHex, SignerPubkey: pubKeyHex, Signature: sigHex,
		HashVersion: 2, SignatureDomain: sigDomain,
	}
	tx, err := l.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin external event: %w", err)
	}
	id, err := insertLedgerEventLocked(tx, ev, nil)
	if err != nil {
		_ = tx.Rollback()
		return nil, fmt.Errorf("failed to insert external event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit external event: %w", err)
	}
	ev.ID = id
	return ev, nil
}

// AppendLabeledEvent writes a signed event with an explicit confidentiality
// label. Only "public" or the session tenant's own "tenant/<id>" label is
// accepted: cross-tenant labels are refused (no grant model to honor them
// yet), as are empty and deny-all labels. Derived records should compute
// their label with ifc.JoinLabels over their inputs.
func (l *Ledger) AppendLabeledEvent(sessionID string, eventType string, payload any, privKey kcrypto.Ed25519PrivateKey, label string) (*EventRecord, error) {
	if !IsKnownEventType(eventType) {
		return nil, fmt.Errorf("unregistered event_type %q: add it to KnownEventTypes (pkg/ledger/events.go) with its payload contract", eventType)
	}
	l.lock.Lock()
	defer l.lock.Unlock()

	if label != "public" {
		tenantID := l.resolveTenantLocked(sessionID)
		if label != "tenant/"+tenantID {
			return nil, fmt.Errorf("label %q not writable in this session (no cross-tenant grants): refused", label)
		}
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal event payload: %w", err)
	}
	data, err = screenPayload(data)
	if err != nil {
		return nil, err
	}

	tenantID := l.resolveTenantLocked(sessionID)
	ts := time.Now().UTC().Format(time.RFC3339)
	prevHash := l.getLatestEntryHashLocked(sessionID)
	digest := chainDigestBytesV2(prevHash, sessionID, tenantID, label, ts, eventType, data)
	entryHashHex := hex.EncodeToString(digest[:])

	var signerPubHex, sigHex string
	var dual *EventDualSignature
	if len(privKey) == kcrypto.Ed25519PrivateKeySize {
		sig := kcrypto.Ed25519Sign(privKey, digest[:])
		sigHex = hex.EncodeToString(sig)
		pub := privKey.Public().(kcrypto.Ed25519PublicKey)
		signerPubHex = hex.EncodeToString(pub)
		dual, err = buildEventDualSignature(privKey, digest)
		if err != nil {
			return nil, fmt.Errorf("build dual signature: %w", err)
		}
	}
	ev := &EventRecord{
		Timestamp: ts, SessionID: sessionID, TenantID: tenantID, ConfLabel: label,
		EventType: eventType, Payload: json.RawMessage(data), PrevHash: prevHash,
		EntryHash: entryHashHex, SignerPubkey: signerPubHex, Signature: sigHex,
		HashVersion: 2, SignatureDomain: "chain", DualSignature: dual,
	}
	tx, err := l.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin labeled event: %w", err)
	}
	id, err := insertLedgerEventLocked(tx, ev, dual)
	if err != nil {
		_ = tx.Rollback()
		return nil, fmt.Errorf("failed to insert labeled event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit labeled event: %w", err)
	}
	ev.ID = id
	if dual != nil {
		dual.EventID = id
	}
	return ev, nil
}

// VerifyEventSignature verifies the cryptographic integrity and RFC 8032 Ed25519 signature of an EventRecord
func (l *Ledger) VerifyEventSignature(event *EventRecord) (bool, error) {
	if event == nil {
		return false, fmt.Errorf("event is nil")
	}
	if event.SignerPubkey == "" || event.Signature == "" {
		return false, fmt.Errorf("event is unsigned")
	}

	pubBytes, err := hex.DecodeString(event.SignerPubkey)
	if err != nil {
		return false, fmt.Errorf("invalid public key: %w", err)
	}
	if len(pubBytes) != kcrypto.Ed25519PublicKeySize {
		return false, fmt.Errorf("invalid public key: %d bytes (want %d)", len(pubBytes), kcrypto.Ed25519PublicKeySize)
	}

	sigBytes, err := hex.DecodeString(event.Signature)
	if err != nil {
		return false, fmt.Errorf("invalid signature size: %w", err)
	}
	if len(sigBytes) != kcrypto.Ed25519SignatureSize {
		return false, fmt.Errorf("invalid signature size: %d bytes (want %d)", len(sigBytes), kcrypto.Ed25519SignatureSize)
	}

	var digest [32]byte
	if event.HashVersion >= 2 {
		digest = chainDigestBytesV2(event.PrevHash, event.SessionID, event.TenantID,
			event.ConfLabel, event.Timestamp, event.EventType, []byte(event.Payload))
	} else {
		digest = chainDigestBytes(event.PrevHash, event.SessionID, event.EventType, string(event.Payload))
	}

	if hex.EncodeToString(digest[:]) != event.EntryHash {
		return false, fmt.Errorf("entry hash mismatch: computed %s, recorded %s", hex.EncodeToString(digest[:]), event.EntryHash)
	}

	switch event.SignatureDomain {
	case "mandate-v1":
		msg, merr := mandateSignatureMessage([]byte(event.Payload))
		if merr != nil {
			return false, merr
		}
		return kcrypto.Ed25519Verify(pubBytes, msg, sigBytes), nil
	case "external-opaque":
		return false, fmt.Errorf("external-opaque proof is recorded but not verifiable")
	default:
		if !kcrypto.Ed25519Verify(pubBytes, digest[:], sigBytes) {
			return false, nil
		}
		dual := event.DualSignature
		if dual == nil && event.ID > 0 && l != nil {
			if loaded, lerr := l.dualSignatureForEvent(event.ID); lerr == nil {
				dual = loaded
			}
		}
		if dual != nil {
			if dverr := verifyEventDualSignature(pubBytes, digest[:], dual); dverr != nil {
				return false, dverr
			}
		}
		return true, nil
	}
}

// QueryEvents is the indexed, paginated read for the flight recorder: it
// filters by event_type in SQL and returns the exact total under the same
// filter, so a caller never pages a 5000-event cap or counts client-side.
func (l *Ledger) QueryEvents(sessionID, eventType string, limit, offset int) ([]EventRecord, int, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}
	if offset < 0 {
		offset = 0
	}
	l.lock.RLock()
	defer l.lock.RUnlock()
	where := `session_id = ?`
	args := []any{sessionID}
	if et := strings.TrimSpace(eventType); et != "" {
		where += ` AND event_type = ?`
		args = append(args, et)
	}
	var total int
	if err := l.db.QueryRow(`SELECT COUNT(*) FROM ledger_events WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	query := `SELECT id, timestamp, session_id, tenant_id, conf_label, event_type, payload, prev_hash, entry_hash, signer_pubkey_hex, signature_hex, hash_version, signature_domain
		FROM ledger_events WHERE ` + where + ` ORDER BY id DESC LIMIT ? OFFSET ?`
	rows, err := l.db.Query(query, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var events []EventRecord
	for rows.Next() {
		var e EventRecord
		var payloadStr string
		if err := rows.Scan(&e.ID, &e.Timestamp, &e.SessionID, &e.TenantID, &e.ConfLabel, &e.EventType, &payloadStr, &e.PrevHash, &e.EntryHash, &e.SignerPubkey, &e.Signature, &e.HashVersion, &e.SignatureDomain); err != nil {
			return nil, 0, err
		}
		e.Payload = json.RawMessage(payloadStr)
		events = append(events, e)
	}
	return events, total, rows.Err()
}

// CountStepEvents counts the exact number of step-bearing events in one
// session without loading the rows.
func (l *Ledger) CountStepEvents(sessionID string, eventTypes []string) (int, error) {
	if len(eventTypes) == 0 {
		return 0, nil
	}
	ph := make([]string, len(eventTypes))
	args := []any{sessionID}
	for i, et := range eventTypes {
		ph[i] = "?"
		args = append(args, et)
	}
	var total int
	err := l.db.QueryRow(`SELECT COUNT(*) FROM ledger_events WHERE session_id = ? AND event_type IN (`+strings.Join(ph, ",")+`)`, args...).Scan(&total)
	return total, err
}

// FindEventByPredictionHash reads the newest event of one type whose payload
// carries prediction_hash, using the expression index instead of replaying
// the session's event window.
func (l *Ledger) FindEventByPredictionHash(sessionID, eventType, hash string) (*EventRecord, error) {
	l.lock.RLock()
	defer l.lock.RUnlock()
	var e EventRecord
	var payloadStr string
	err := l.db.QueryRow(`SELECT id, timestamp, session_id, tenant_id, conf_label, event_type, payload, prev_hash, entry_hash, signer_pubkey_hex, signature_hex, hash_version, signature_domain
		FROM ledger_events
		WHERE session_id = ? AND event_type = ? AND json_extract(payload, '$.prediction_hash') = ?
		ORDER BY id DESC LIMIT 1`, sessionID, eventType, hash).Scan(
		&e.ID, &e.Timestamp, &e.SessionID, &e.TenantID, &e.ConfLabel, &e.EventType, &payloadStr, &e.PrevHash, &e.EntryHash, &e.SignerPubkey, &e.Signature, &e.HashVersion, &e.SignatureDomain,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	e.Payload = json.RawMessage(payloadStr)
	return &e, nil
}

func (l *Ledger) GetRecentEvents(sessionID string, limit int) ([]EventRecord, error) {
	l.lock.RLock()
	defer l.lock.RUnlock()

	query := `SELECT id, timestamp, session_id, tenant_id, conf_label, event_type, payload, prev_hash, entry_hash, signer_pubkey_hex, signature_hex, hash_version, signature_domain FROM ledger_events WHERE session_id = ? ORDER BY id DESC LIMIT ?`
	rows, err := l.db.Query(query, sessionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []EventRecord
	for rows.Next() {
		var e EventRecord
		var payloadStr string
		if err := rows.Scan(&e.ID, &e.Timestamp, &e.SessionID, &e.TenantID, &e.ConfLabel, &e.EventType, &payloadStr, &e.PrevHash, &e.EntryHash, &e.SignerPubkey, &e.Signature, &e.HashVersion, &e.SignatureDomain); err != nil {
			return nil, err
		}
		e.Payload = json.RawMessage(payloadStr)
		events = append(events, e)
	}
	return events, nil
}

// GetEventsByTypes returns newest-first events for sessionID restricted to
// eventTypes, avoiding silent truncation when a session exceeds hundreds of
// unrelated ledger events.
func (l *Ledger) GetEventsByTypes(sessionID string, eventTypes []string, limit int) ([]EventRecord, error) {
	if len(eventTypes) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 500
	}
	l.lock.RLock()
	defer l.lock.RUnlock()

	placeholders := make([]string, len(eventTypes))
	args := make([]any, 0, len(eventTypes)+2)
	args = append(args, sessionID)
	for i, t := range eventTypes {
		placeholders[i] = "?"
		args = append(args, t)
	}
	args = append(args, limit)
	query := fmt.Sprintf(
		`SELECT id, timestamp, session_id, tenant_id, conf_label, event_type, payload, prev_hash, entry_hash, signer_pubkey_hex, signature_hex, hash_version, signature_domain FROM ledger_events WHERE session_id = ? AND event_type IN (%s) ORDER BY id DESC LIMIT ?`,
		strings.Join(placeholders, ","),
	)
	rows, err := l.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []EventRecord
	for rows.Next() {
		var e EventRecord
		var payloadStr string
		if err := rows.Scan(&e.ID, &e.Timestamp, &e.SessionID, &e.TenantID, &e.ConfLabel, &e.EventType, &payloadStr, &e.PrevHash, &e.EntryHash, &e.SignerPubkey, &e.Signature, &e.HashVersion, &e.SignatureDomain); err != nil {
			return nil, err
		}
		e.Payload = json.RawMessage(payloadStr)
		events = append(events, e)
	}
	return events, nil
}

// FindSessionByLensOperationID resolves the owning session for an Atlas lens
// operation from persisted ledger annotations so webhook attribution survives
// daemon restarts.
func (l *Ledger) FindSessionByLensOperationID(opID string) (string, bool) {
	opID = strings.TrimSpace(opID)
	if opID == "" {
		return "", false
	}
	l.lock.RLock()
	var indexed string
	err := l.db.QueryRow(`SELECT session_id FROM lens_operations WHERE operation_id = ?`, opID).Scan(&indexed)
	l.lock.RUnlock()
	if err == nil && strings.TrimSpace(indexed) != "" {
		return indexed, true
	}
	l.lock.RLock()
	defer l.lock.RUnlock()
	rows, err := l.db.Query(
		`SELECT session_id, payload FROM ledger_events WHERE event_type = 'annotation' AND payload LIKE ? ORDER BY id DESC LIMIT 20`,
		"%"+opID+"%",
	)
	if err != nil {
		return "", false
	}
	defer rows.Close()
	for rows.Next() {
		var sessID, payloadStr string
		if err := rows.Scan(&sessID, &payloadStr); err != nil {
			continue
		}
		var p map[string]any
		if err := json.Unmarshal([]byte(payloadStr), &p); err != nil {
			continue
		}
		if id, _ := p["operation_id"].(string); id == opID && strings.TrimSpace(sessID) != "" {
			return sessID, true
		}
	}
	return "", false
}

// GetEventsBefore returns older events (< beforeID) in ascending order.
// Bounded history is queried, not streamed; the console pages backwards.
func (l *Ledger) GetEventsBefore(sessionID string, beforeID int64, limit int) ([]EventRecord, error) {
	l.lock.RLock()
	defer l.lock.RUnlock()
	query := `SELECT id, timestamp, session_id, tenant_id, conf_label, event_type, payload, prev_hash, entry_hash, signer_pubkey_hex, signature_hex, hash_version, signature_domain FROM ledger_events WHERE session_id = ? AND id < ? ORDER BY id DESC LIMIT ?`
	rows, err := l.db.Query(query, sessionID, beforeID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []EventRecord
	for rows.Next() {
		var e EventRecord
		var payloadStr string
		if err := rows.Scan(&e.ID, &e.Timestamp, &e.SessionID, &e.TenantID, &e.ConfLabel, &e.EventType, &payloadStr, &e.PrevHash, &e.EntryHash, &e.SignerPubkey, &e.Signature, &e.HashVersion, &e.SignatureDomain); err != nil {
			return nil, err
		}
		e.Payload = json.RawMessage(payloadStr)
		events = append(events, e)
	}
	for i, j := 0, len(events)-1; i < j; i, j = i+1, j-1 {
		events[i], events[j] = events[j], events[i]
	}
	return events, rows.Err()
}

// GetEventsSince returns events with id > afterID in ascending order. SSE
// reconnect replay uses this cursor; the limit bounds a single frame batch.
func (l *Ledger) GetEventsSince(sessionID string, afterID int64, limit int) ([]EventRecord, error) {
	return l.GetEventsSinceWithGlobalTypes(sessionID, nil, afterID, limit)
}

// GetEventsSinceWithGlobalTypes returns session events plus allowlisted
// instance-wide control-plane events stored under session_id = "global"
// (such as llm_settings_updated / llm_provider_verified) with id > afterID.
func (l *Ledger) GetEventsSinceWithGlobalTypes(sessionID string, globalTypes []string, afterID int64, limit int) ([]EventRecord, error) {
	l.lock.RLock()
	defer l.lock.RUnlock()

	var rows *sql.Rows
	var err error
	if sessionID != "global" && len(globalTypes) > 0 {
		placeholders := make([]string, len(globalTypes))
		args := make([]any, 0, 2+len(globalTypes)+2)
		args = append(args, sessionID, "global")
		for i, gt := range globalTypes {
			placeholders[i] = "?"
			args = append(args, gt)
		}
		args = append(args, afterID, limit)
		query := fmt.Sprintf(
			`SELECT id, timestamp, session_id, tenant_id, conf_label, event_type, payload, prev_hash, entry_hash, signer_pubkey_hex, signature_hex, hash_version, signature_domain FROM ledger_events WHERE (session_id = ? OR (session_id = ? AND event_type IN (%s))) AND id > ? ORDER BY id ASC LIMIT ?`,
			strings.Join(placeholders, ","),
		)
		rows, err = l.db.Query(query, args...)
	} else {
		query := `SELECT id, timestamp, session_id, tenant_id, conf_label, event_type, payload, prev_hash, entry_hash, signer_pubkey_hex, signature_hex, hash_version, signature_domain FROM ledger_events WHERE session_id = ? AND id > ? ORDER BY id ASC LIMIT ?`
		rows, err = l.db.Query(query, sessionID, afterID, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []EventRecord
	for rows.Next() {
		var e EventRecord
		var payloadStr string
		if err := rows.Scan(&e.ID, &e.Timestamp, &e.SessionID, &e.TenantID, &e.ConfLabel, &e.EventType, &payloadStr, &e.PrevHash, &e.EntryHash, &e.SignerPubkey, &e.Signature, &e.HashVersion, &e.SignatureDomain); err != nil {
			return nil, err
		}
		e.Payload = json.RawMessage(payloadStr)
		events = append(events, e)
	}
	return events, rows.Err()
}

// CheckBrierCalibration evaluates the session's historical prediction accuracy.
// If >= 5 predictions have been evaluated and mean Brier score > 0.25, epistemic
// calibration is degraded and hardware dispatch is refused (R-08).
func (l *Ledger) CheckBrierCalibration(sessionID string) error {
	events, err := l.GetRecentEvents(sessionID, 500)
	if err != nil {
		return fmt.Errorf("failed to read prediction events: %w", err)
	}
	var sumBrier float64
	var nEval int
	for _, e := range events {
		if e.EventType != "prediction_evaluated" {
			continue
		}
		var p struct {
			BrierScore *float64 `json:"brier_score"`
		}
		if err := json.Unmarshal(e.Payload, &p); err == nil && p.BrierScore != nil {
			sumBrier += *p.BrierScore
			nEval++
		}
	}
	if nEval >= 5 {
		meanBrier := sumBrier / float64(nEval)
		if meanBrier > 0.25 {
			return fmt.Errorf("epistemic calibration degraded (mean Brier %.3f > 0.25 across %d predictions): autonomous hardware dispatch suspended (R-08), calibrate via simulator before further QPU spend", meanBrier, nEval)
		}
	}
	return nil
}

func (l *Ledger) SaveCampaignState(sessionID string, stateJSON []byte) error {
	return l.SaveCampaignStateWithTrigger(sessionID, stateJSON, "")
}

// LoopPersist is the persisted projection of an autoresearch loop (S3).
// Engines live in memory; this row is the restart-surviving truth.
// ReservedAmount/ReservedTenant/ConsumedAmount are the I3 spend books:
// reserved_total upfront, consumed drawn per iteration, released back to
// reserved_tenant (reserved - consumed) at loop end.
type LoopPersist struct {
	ID             string
	SessionID      string
	HarnessID      string
	Status         string
	StepCount      int
	MaxSteps       int
	LastActivity   time.Time
	Drain          bool
	ReservedAmount float64
	ReservedTenant string
	ConsumedAmount float64
	UpdatedAt      time.Time
	// RequestID is the caller's idempotency key. Empty for loops that
	// were not started with one. Once set, a later save does not move it.
	RequestID string
}

// SaveLoopState upserts a loop row (I3 spend books included: reserved
// total, funding tenant, consumed drawdown).
func (l *Ledger) SaveLoopState(p LoopPersist) error {
	l.lock.Lock()
	defer l.lock.Unlock()
	drain := 0
	if p.Drain {
		drain = 1
	}
	reservedMicro, rerr := money.FromUSD(p.ReservedAmount)
	if rerr != nil {
		return fmt.Errorf("loop reservation amount: %w", rerr)
	}
	consumedMicro, cerr := money.FromUSD(p.ConsumedAmount)
	if cerr != nil {
		return fmt.Errorf("loop consumed amount: %w", cerr)
	}
	_, err := l.db.Exec(`INSERT INTO loops (id, session_id, harness_id, status, step_count, max_steps, diverged, created_at, updated_at, last_activity, drain, reserved_amount_micro_usd, reserved_tenant, consumed_amount_micro_usd, request_id)
		VALUES (?, ?, ?, ?, ?, ?, 0, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET status=excluded.status, step_count=excluded.step_count, max_steps=excluded.max_steps,
		updated_at=CURRENT_TIMESTAMP, last_activity=excluded.last_activity, drain=excluded.drain,
		reserved_amount_micro_usd=excluded.reserved_amount_micro_usd, reserved_tenant=excluded.reserved_tenant,
		consumed_amount_micro_usd=excluded.consumed_amount_micro_usd,
		request_id=CASE WHEN loops.request_id = '' THEN excluded.request_id ELSE loops.request_id END`,
		p.ID, p.SessionID, p.HarnessID, p.Status, p.StepCount, p.MaxSteps, p.LastActivity.UTC().Format(time.RFC3339), drain, int64(reservedMicro), p.ReservedTenant, int64(consumedMicro), p.RequestID)
	if err != nil {
		return fmt.Errorf("save loop state failed: %w", err)
	}
	return nil
}

// ListLoopStates returns all persisted loop rows (empty table = no error).
func (l *Ledger) ListLoopStates() ([]LoopPersist, error) {
	l.lock.RLock()
	defer l.lock.RUnlock()
	rows, err := l.db.Query(`SELECT id, session_id, harness_id, status, step_count, max_steps, last_activity, drain, reserved_amount_micro_usd, reserved_tenant, consumed_amount_micro_usd, updated_at FROM loops ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LoopPersist
	for rows.Next() {
		var p LoopPersist
		var lastAct, updated sql.NullString
		var drain int
		var reservedMicro, consumedMicro int64
		if err := rows.Scan(&p.ID, &p.SessionID, &p.HarnessID, &p.Status, &p.StepCount, &p.MaxSteps, &lastAct, &drain, &reservedMicro, &p.ReservedTenant, &consumedMicro, &updated); err != nil {
			return nil, err
		}
		p.Drain = drain != 0
		p.ReservedAmount = money.MicroUSD(reservedMicro).USD()
		p.ConsumedAmount = money.MicroUSD(consumedMicro).USD()
		if lastAct.Valid {
			if t, err := time.Parse(time.RFC3339, lastAct.String); err == nil {
				p.LastActivity = t
			}
		}
		if updated.Valid {
			if t, err := time.Parse("2006-01-02 15:04:05", updated.String); err == nil {
				p.UpdatedAt = t
			} else if t, err := time.Parse(time.RFC3339, updated.String); err == nil {
				p.UpdatedAt = t
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// ReconcileLoopsOnBoot marks every non-terminal persisted loop sleeping:
// engines are in-memory, so nothing can be running after a restart.
// Terminal states are untouched — the loops table has two writers with
// two vocabularies (autoresearch engine + supervisor), so the skip set
// must cover both: completed/aborted (both writers) + killed
// (supervisor-only). Sleeping rows are already settled, never re-swept.
// Canonical single source: session.TerminalLoopStatuses
// (pkg/session/migrate.go) — parity enforced by
// TestReconcileSkipsAllTerminalLoopStatuses in the session package
// (ledger cannot import session/supervisor: both import ledger).
func (l *Ledger) ReconcileLoopsOnBoot() (int, error) {
	rows, err := l.ListLoopStates()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range rows {
		if p.Status == "completed" || p.Status == "aborted" || p.Status == "killed" || p.Status == "sleeping" {
			continue
		}
		p.Status = "sleeping"
		if err := l.SaveLoopState(p); err != nil {
			return n, err
		}
		_ = l.AppendEvent(p.SessionID, "autoresearch_loop_reconciled", map[string]any{
			"loop_id": p.ID, "status": "sleeping", "reason": "daemon restart: in-memory engine gone",
		})
		n++
	}
	return n, nil
}

// maxCampaignVersions bounds per-session history. Versions are small JSON
// snapshots; the cap prevents unbounded growth while keeping a useful
// audit trail of how the campaign evolved.
const maxCampaignVersions = 50

// SaveCampaignStateWithTrigger upserts the live row and appends an
// immutable version row recording what triggered the write (e.g. the chat
// prompt, "tribunal", "launch"). The live row stays the fast path;
// the versions table is the audit trail — state evolution, not just state.
func (l *Ledger) SaveCampaignStateWithTrigger(sessionID string, stateJSON []byte, trigger string) error {
	l.lock.Lock()
	defer l.lock.Unlock()

	now := time.Now().UTC().Format(time.RFC3339)
	query := `INSERT INTO campaign_states (session_id, state_json, updated_at, revision) VALUES (?, ?, ?, 1)
		ON CONFLICT(session_id) DO UPDATE SET state_json = excluded.state_json, updated_at = excluded.updated_at, revision = campaign_states.revision + 1`
	if _, err := l.db.Exec(query, sessionID, string(stateJSON), now); err != nil {
		return err
	}
	if _, err := l.db.Exec(
		`INSERT INTO campaign_versions (session_id, state_json, trigger, created_at) VALUES (?, ?, ?, ?)`,
		sessionID, string(stateJSON), trigger, now); err != nil {
		return err
	}
	// Bound history: drop oldest beyond the cap (by rowid, never by time).
	_, _ = l.db.Exec(
		`DELETE FROM campaign_versions WHERE session_id = ? AND rowid NOT IN (
			SELECT rowid FROM campaign_versions WHERE session_id = ? ORDER BY rowid DESC LIMIT ?)`,
		sessionID, sessionID, maxCampaignVersions)
	return nil
}

// CampaignVersion is one immutable snapshot of a session's campaign.
type CampaignVersion struct {
	Version   int64  `json:"version"`
	StateJSON string `json:"state_json"`
	Trigger   string `json:"trigger"`
	CreatedAt string `json:"created_at"`
}

// GetCampaignVersions returns the session's campaign history, oldest first.
func (l *Ledger) GetCampaignVersions(sessionID string, limit int) ([]CampaignVersion, error) {
	if limit <= 0 || limit > maxCampaignVersions {
		limit = maxCampaignVersions
	}
	l.lock.RLock()
	defer l.lock.RUnlock()

	rows, err := l.db.Query(
		`SELECT rowid, state_json, trigger, created_at FROM campaign_versions WHERE session_id = ? ORDER BY rowid ASC LIMIT ?`,
		sessionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CampaignVersion
	for rows.Next() {
		var v CampaignVersion
		if err := rows.Scan(&v.Version, &v.StateJSON, &v.Trigger, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ClaimRecord is one immutable evaluated-claim row. Amplitudes of -1 mean
// "not evaluated" — only claim_eval verdicts carry measured amplitudes;
// tribunal consensus records carry the verdict alone.
type ClaimRecord struct {
	ID        string  `json:"id"`
	SessionID string  `json:"session_id"`
	TurnKind  string  `json:"turn_kind"`
	Statement string  `json:"statement"`
	Alpha     float64 `json:"alpha"`
	Beta      float64 `json:"beta"`
	Gamma     float64 `json:"gamma"`
	Verdict   string  `json:"verdict"`
	Evidence  string  `json:"evidence_json"`
	CreatedAt string  `json:"created_at"`
}

// MintClaimRecord stores one evaluated claim and returns its stable record
// ID: clm-<session8>-<seq04>, ordered per session. The sequence counts under
// the write lock so concurrent turns cannot mint the same ID twice.
// LoopByRequest returns the loop admitted under a caller idempotency key.
func (l *Ledger) LoopByRequest(sessionID, requestID string) (id, status, harnessID string, err error) {
	if sessionID == "" || requestID == "" {
		return "", "", "", sql.ErrNoRows
	}
	l.lock.RLock()
	defer l.lock.RUnlock()
	err = l.db.QueryRow(
		`SELECT id, status, harness_id FROM loops WHERE session_id = ? AND request_id = ?`,
		sessionID, requestID).Scan(&id, &status, &harnessID)
	return id, status, harnessID, err
}

// ClaimByRequest returns the claim minted under a caller idempotency key.
func (l *Ledger) ClaimByRequest(sessionID, requestID string) (id, verdict string, err error) {
	if sessionID == "" || requestID == "" {
		return "", "", sql.ErrNoRows
	}
	l.lock.RLock()
	defer l.lock.RUnlock()
	err = l.db.QueryRow(
		`SELECT id, verdict FROM claim_records WHERE session_id = ? AND request_id = ?`,
		sessionID, requestID).Scan(&id, &verdict)
	return id, verdict, err
}

func (l *Ledger) MintClaimRecord(sessionID, turnKind, statement string, alpha, beta, gamma float64, verdict, evidenceJSON string) (*ClaimRecord, error) {
	return l.mintClaimRecord(sessionID, turnKind, statement, alpha, beta, gamma, verdict, evidenceJSON, "")
}

// MintClaimRecordForRequest is MintClaimRecord with the caller's idempotency
// key stored on the row, in the same insert as the claim.
func (l *Ledger) MintClaimRecordForRequest(sessionID, turnKind, statement string, alpha, beta, gamma float64, verdict, evidenceJSON, requestID string) (*ClaimRecord, error) {
	return l.mintClaimRecord(sessionID, turnKind, statement, alpha, beta, gamma, verdict, evidenceJSON, requestID)
}

func (l *Ledger) mintClaimRecord(sessionID, turnKind, statement string, alpha, beta, gamma float64, verdict, evidenceJSON, requestID string) (*ClaimRecord, error) {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(statement) == "" || strings.TrimSpace(verdict) == "" {
		return nil, fmt.Errorf("claim record needs session, statement, and verdict")
	}
	if evidenceJSON == "" {
		evidenceJSON = "{}"
	}
	l.lock.Lock()
	defer l.lock.Unlock()

	var seq int
	if err := l.db.QueryRow(`SELECT COUNT(*) FROM claim_records WHERE session_id = ?`, sessionID).Scan(&seq); err != nil {
		return nil, err
	}
	seq++
	sum := kcrypto.HashSHA256([]byte(sessionID))
	id := fmt.Sprintf("clm-%s-%04d", hex.EncodeToString(sum[:4]), seq)
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := l.db.Exec(
		`INSERT INTO claim_records (id, session_id, turn_kind, statement, alpha, beta, gamma, verdict, evidence_json, created_at, request_id)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, sessionID, turnKind, statement, alpha, beta, gamma, verdict, evidenceJSON, now, requestID); err != nil {
		return nil, err
	}
	return &ClaimRecord{ID: id, SessionID: sessionID, TurnKind: turnKind, Statement: statement,
		Alpha: alpha, Beta: beta, Gamma: gamma, Verdict: verdict, Evidence: evidenceJSON, CreatedAt: now}, nil
}

// ClaimReview is one append-only human/operator decision about a claim.
// The claim row itself stays immutable; the newest review is the current
// decision projection.
type ClaimReview struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	ClaimID   string `json:"claim_id"`
	Decision  string `json:"decision"`
	Reason    string `json:"reason"`
	Reviewer  string `json:"reviewer"`
	Evidence  string `json:"evidence_json"`
	CreatedAt string `json:"created_at"`
}

// MintClaimReview records a review decision and appends the corresponding
// peer_review event. Prefer MintClaimReviewSigned in served paths so the
// commit-class peer_review event carries an Ed25519 signature for VerifyChain.
func (l *Ledger) MintClaimReview(sessionID, claimID, decision, reason, reviewer, evidenceJSON string) (*ClaimReview, error) {
	return l.MintClaimReviewSigned(sessionID, claimID, decision, reason, reviewer, evidenceJSON, nil)
}

// MintClaimReviewSigned records a review decision and seals the commit-class
// peer_review event with privKey when provided.
func (l *Ledger) MintClaimReviewSigned(sessionID, claimID, decision, reason, reviewer, evidenceJSON string, privKey kcrypto.Ed25519PrivateKey) (*ClaimReview, error) {
	decision = strings.ToLower(strings.TrimSpace(decision))
	switch decision {
	case "accepted", "contested", "reopened":
	default:
		return nil, fmt.Errorf("claim review decision %q is not accepted|contested|reopened", decision)
	}
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(claimID) == "" || strings.TrimSpace(reviewer) == "" {
		return nil, fmt.Errorf("claim review needs session, claim, and reviewer")
	}
	if strings.TrimSpace(reason) == "" {
		return nil, fmt.Errorf("claim review needs a reason")
	}
	// B4 gate: accepting a verified claim requires measured provenance or an
	// explicit general-knowledge assertion. The decision cannot outrank its
	// evidence.
	if decision == "accepted" {
		claim, _, summary, perr := l.ClaimProvenance(sessionID, claimID)
		if perr != nil {
			return nil, perr
		}
		if claim == nil {
			return nil, fmt.Errorf("claim %s not found in session %s", claimID, shortID(sessionID))
		}
		if claim.Verdict == "verified" && !summary.Complete {
			return nil, fmt.Errorf("%w: claim %s is verified but carries no measured job evidence or explicit general_knowledge; record evidence before accepting", ErrAnchorMissing, claimID)
		}
	}
	if evidenceJSON == "" {
		evidenceJSON = "{}"
	}
	l.lock.Lock()
	var exists int
	if err := l.db.QueryRow(`SELECT COUNT(*) FROM claim_records WHERE id = ? AND session_id = ?`, claimID, sessionID).Scan(&exists); err != nil || exists == 0 {
		l.lock.Unlock()
		return nil, fmt.Errorf("claim %s not found in session %s", claimID, sessionID)
	}
	var seq int
	if err := l.db.QueryRow(`SELECT COUNT(*) FROM claim_reviews WHERE session_id = ?`, sessionID).Scan(&seq); err != nil {
		l.lock.Unlock()
		return nil, err
	}
	seq++
	sum := kcrypto.HashSHA256([]byte(sessionID))
	id := fmt.Sprintf("rev-%s-%04d", hex.EncodeToString(sum[:4]), seq)
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := l.db.Exec(`INSERT INTO claim_reviews (id, session_id, claim_id, decision, reason, reviewer, evidence_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, sessionID, claimID, decision, reason, reviewer, evidenceJSON, now)
	l.lock.Unlock()
	if err != nil {
		return nil, err
	}
	rec := &ClaimReview{ID: id, SessionID: sessionID, ClaimID: claimID, Decision: decision, Reason: reason, Reviewer: reviewer, Evidence: evidenceJSON, CreatedAt: now}
	payload := map[string]any{
		"review_id": id, "claim_id": claimID, "decision": decision,
		"reason": reason, "reviewer": reviewer,
	}
	if len(privKey) == kcrypto.Ed25519PrivateKeySize {
		_, _ = l.AppendSignedEvent(sessionID, "peer_review", payload, privKey)
	} else {
		_, _ = l.AppendEventWithSpool(sessionID, "peer_review", payload)
	}
	return rec, nil
}

// ListClaimReviews returns append-only review decisions for one claim,
// newest first. Unknown claims simply return an empty list.
func (l *Ledger) ListClaimReviews(sessionID, claimID string, limit int) ([]ClaimReview, error) {
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	l.lock.RLock()
	defer l.lock.RUnlock()
	rows, err := l.db.Query(`SELECT id, session_id, claim_id, decision, reason, reviewer, evidence_json, created_at FROM claim_reviews WHERE session_id = ? AND claim_id = ? ORDER BY created_at DESC, rowid DESC LIMIT ?`, sessionID, claimID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ClaimReview
	for rows.Next() {
		var r ClaimReview
		if err := rows.Scan(&r.ID, &r.SessionID, &r.ClaimID, &r.Decision, &r.Reason, &r.Reviewer, &r.Evidence, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListClaimRecords returns a session's claim history, newest first.
func (l *Ledger) ListClaimRecords(sessionID string, limit int) ([]ClaimRecord, error) {
	records, _, err := l.ListClaimRecordsPage(sessionID, limit, 0)
	return records, err
}

// ListClaimRecordsPage returns one page of a session's claim history,
// newest first, plus whether another page exists. Offset 0 is the newest
// page. The extra row read is only used for hasMore and is never returned.
func (l *Ledger) ListClaimRecordsPage(sessionID string, limit, offset int) ([]ClaimRecord, bool, error) {
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	l.lock.RLock()
	defer l.lock.RUnlock()

	rows, err := l.db.Query(
		`SELECT id, session_id, turn_kind, statement, alpha, beta, gamma, verdict, evidence_json, created_at
		 FROM claim_records WHERE session_id = ? ORDER BY created_at DESC, rowid DESC LIMIT ? OFFSET ?`,
		sessionID, limit+1, offset)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []ClaimRecord
	for rows.Next() {
		var c ClaimRecord
		if err := rows.Scan(&c.ID, &c.SessionID, &c.TurnKind, &c.Statement, &c.Alpha, &c.Beta, &c.Gamma, &c.Verdict, &c.Evidence, &c.CreatedAt); err != nil {
			return nil, false, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	return out, hasMore, nil
}

// VerifyCampaignHistory asserts the live row equals the newest version.
// Every writer funnels through SaveCampaignStateWithTrigger, so divergence
// means a bypass (or a partial failure between the two writes) — fail
// loudly here instead of drifting silently. Sessions with no campaign at
// all verify cleanly (nothing to diverge).
func (l *Ledger) VerifyCampaignHistory(sessionID string) error {
	l.lock.RLock()
	defer l.lock.RUnlock()

	var live []byte
	err := l.db.QueryRow(`SELECT state_json FROM campaign_states WHERE session_id = ?`, sessionID).Scan(&live)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	var newest []byte
	var trigger string
	err = l.db.QueryRow(
		`SELECT state_json, trigger FROM campaign_versions WHERE session_id = ? ORDER BY rowid DESC LIMIT 1`,
		sessionID).Scan(&newest, &trigger)
	if err == sql.ErrNoRows {
		return fmt.Errorf("campaign drift: live row exists with no versions for session %s", shortID(sessionID))
	}
	if err != nil {
		return err
	}
	if string(live) != string(newest) {
		return fmt.Errorf("campaign drift: live row != newest version (trigger %q) for session %s", trigger, shortID(sessionID))
	}
	return nil
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func (l *Ledger) GetCampaignState(sessionID string) ([]byte, error) {
	state, _, err := l.GetCampaignStateWithRevision(sessionID)
	return state, err
}

// CampaignRevisionConflict is a stale campaign write. Current is the
// revision that won. Callers re-read and re-fold; they do not overwrite.
type CampaignRevisionConflict struct {
	Current int64
}

func (e *CampaignRevisionConflict) Error() string {
	return fmt.Sprintf("campaign revision conflict: current %d", e.Current)
}

// GetCampaignStateWithRevision returns the live campaign and the revision
// a later compare-and-swap must echo.
func (l *Ledger) GetCampaignStateWithRevision(sessionID string) ([]byte, int64, error) {
	l.lock.RLock()
	defer l.lock.RUnlock()

	var stateStr string
	var revision int64
	err := l.db.QueryRow(`SELECT state_json, revision FROM campaign_states WHERE session_id = ?`, sessionID).Scan(&stateStr, &revision)
	if err != nil {
		return nil, 0, err
	}
	return []byte(stateStr), revision, nil
}

// SaveCampaignStateAtRevision writes only when expected is still current.
// A missing row accepts expected 0 and becomes revision 1. A stale expected
// returns *CampaignRevisionConflict and writes nothing.
func (l *Ledger) SaveCampaignStateAtRevision(sessionID string, stateJSON []byte, trigger string, expected int64) error {
	l.lock.Lock()
	defer l.lock.Unlock()
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UTC().Format(time.RFC3339)
	var res sql.Result
	if expected == 0 {
		res, err = tx.Exec(
			`INSERT INTO campaign_states (session_id, state_json, updated_at, revision) VALUES (?, ?, ?, 1)`,
			sessionID, string(stateJSON), now)
	} else {
		res, err = tx.Exec(
			`UPDATE campaign_states SET state_json = ?, updated_at = ?, revision = revision + 1 WHERE session_id = ? AND revision = ?`,
			string(stateJSON), now, sessionID, expected)
	}
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			var current int64
			_ = tx.QueryRow(`SELECT revision FROM campaign_states WHERE session_id = ?`, sessionID).Scan(&current)
			return &CampaignRevisionConflict{Current: current}
		}
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		var current int64
		qerr := tx.QueryRow(`SELECT revision FROM campaign_states WHERE session_id = ?`, sessionID).Scan(&current)
		if qerr != nil {
			current = 0
		}
		return &CampaignRevisionConflict{Current: current}
	}
	if _, err := tx.Exec(
		`INSERT INTO campaign_versions (session_id, state_json, trigger, created_at) VALUES (?, ?, ?, ?)`,
		sessionID, string(stateJSON), trigger, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (l *Ledger) Close() error {
	l.lock.Lock()
	defer l.lock.Unlock()
	err := l.db.Close()
	releaseLock(l.lockFile)
	l.lockFile = nil
	return err
}

// UpsertLensOperation indexes one Atlas lens operation so owner lookups and
// local frame serving never scan the event log (E-05).
func (l *Ledger) UpsertLensOperation(operationID, sessionID, taskType, status string, frames []string) error {
	operationID = strings.TrimSpace(operationID)
	sessionID = strings.TrimSpace(sessionID)
	if operationID == "" || sessionID == "" {
		return errors.New("lens operation needs operation_id and session_id")
	}
	if frames == nil {
		frames = []string{}
	}
	raw, err := json.Marshal(frames)
	if err != nil {
		return err
	}
	now := nowUTC()
	_, err = l.db.Exec(`INSERT INTO lens_operations
		(operation_id, session_id, task_type, status, frames_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(operation_id) DO UPDATE SET
			status = excluded.status, frames_json = excluded.frames_json, updated_at = excluded.updated_at`,
		operationID, sessionID, taskType, status, string(raw), now, now)
	return err
}

// GetLensOperation returns the indexed row for one operation.
func (l *Ledger) GetLensOperation(operationID string) (sessionID, status, framesJSON string, ok bool) {
	err := l.db.QueryRow(`SELECT session_id, status, frames_json FROM lens_operations WHERE operation_id = ?`,
		strings.TrimSpace(operationID)).Scan(&sessionID, &status, &framesJSON)
	return sessionID, status, framesJSON, err == nil
}

// buildEventDualSignature derives an independent ML-DSA-65 signing key from
// the Ed25519 seed (domain-separated) and signs the dual ledger message with
// both algorithms. The binding message includes the ML-DSA public key so an
// attacker cannot swap the PQ component while reusing the Ed25519 signature.
func buildEventDualSignature(priv kcrypto.Ed25519PrivateKey, digest [32]byte) (*EventDualSignature, error) {
	if len(priv) != kcrypto.Ed25519PrivateKeySize {
		return nil, fmt.Errorf("dual signature requires an Ed25519 private key")
	}
	edPub := priv.Public().(kcrypto.Ed25519PublicKey)
	mlPriv, err := kcrypto.DeriveMLDSA65FromEd25519Seed(priv.Seed())
	if err != nil {
		return nil, err
	}
	mlPub := mlPriv.PublicKey().Bytes()
	msg := dualLedgerMessage(digest, mlPub)
	edDual, err := kcrypto.SignEd25519(priv, msg)
	if err != nil {
		return nil, err
	}
	mlSig, err := kcrypto.SignMLDSA65Deterministic(mlPriv, msg)
	if err != nil {
		return nil, err
	}
	pubHex := hex.EncodeToString(edPub)
	kid := "ed25519:" + pubHex[:16]
	return &EventDualSignature{
		Alg: "Ed25519+ML-DSA-65", Kid: kid,
		MLDSAPubkeyHex:    hex.EncodeToString(mlPub),
		MLDSASignatureHex: hex.EncodeToString(mlSig),
		Ed25519DualSigHex: hex.EncodeToString(edDual),
	}, nil
}

func dualLedgerMessage(digest [32]byte, mldsaPub []byte) []byte {
	msg := make([]byte, 0, len("kubona-ledger-dual-v1")+1+32+1+len(mldsaPub))
	msg = append(msg, []byte("kubona-ledger-dual-v1")...)
	msg = append(msg, 0)
	msg = append(msg, digest[:]...)
	msg = append(msg, 0)
	msg = append(msg, mldsaPub...)
	return msg
}

// insertLedgerEventLocked writes one ledger event plus its optional dual
// signature and durable Merkle leaf inside a transaction.
func insertLedgerEventLocked(tx *sql.Tx, ev *EventRecord, dual *EventDualSignature) (int64, error) {
	res, err := tx.Exec(
		`INSERT INTO ledger_events (timestamp, session_id, tenant_id, conf_label, event_type, payload, prev_hash, entry_hash, signer_pubkey_hex, signature_hex, hash_version, signature_domain) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.Timestamp, ev.SessionID, ev.TenantID, ev.ConfLabel, ev.EventType, string(ev.Payload),
		ev.PrevHash, ev.EntryHash, ev.SignerPubkey, ev.Signature, ev.HashVersion, ev.SignatureDomain)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if dual != nil {
		if _, err := tx.Exec(
			`INSERT INTO ledger_event_signatures (event_id, alg, kid, mldsa_pubkey_hex, mldsa_signature_hex, ed25519_dual_signature_hex, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id, dual.Alg, dual.Kid, dual.MLDSAPubkeyHex, dual.MLDSASignatureHex, dual.Ed25519DualSigHex, ev.Timestamp); err != nil {
			return 0, fmt.Errorf("insert dual signature: %w", err)
		}
	}
	leafHash := kcrypto.MerkleLeaf([]byte(ev.EntryHash))
	if _, err := tx.Exec(
		`INSERT OR IGNORE INTO transparency_leaves (event_id, leaf_hash, data_hex, created_at) VALUES (?, ?, ?, ?)`,
		id, leafHash, ev.EntryHash, ev.Timestamp); err != nil {
		return 0, fmt.Errorf("insert transparency leaf: %w", err)
	}
	return id, nil
}

// ensureTransparencyLeaves backfills Merkle leaves for pre-schema-33 events
// exactly once (new events insert leaves atomically with the event).
func ensureTransparencyLeaves(db *sql.DB) error {
	var missing int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ledger_events e LEFT JOIN transparency_leaves t ON t.event_id = e.id WHERE t.event_id IS NULL`).Scan(&missing); err != nil {
		return err
	}
	if missing == 0 {
		return nil
	}
	rows, err := db.Query(`SELECT e.id, e.entry_hash, COALESCE(e.timestamp, '') FROM ledger_events e LEFT JOIN transparency_leaves t ON t.event_id = e.id WHERE t.event_id IS NULL ORDER BY e.id`)
	if err != nil {
		return err
	}
	type row struct {
		id      int64
		hash    string
		created string
	}
	var pending []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.hash, &r.created); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	for _, r := range pending {
		leaf := kcrypto.MerkleLeaf([]byte(r.hash))
		if _, err := tx.Exec(`INSERT OR IGNORE INTO transparency_leaves (event_id, leaf_hash, data_hex, created_at) VALUES (?, ?, ?, ?)`, r.id, leaf, r.hash, r.created); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// SignTransparencyCheckpoint creates and stores a dual-signed checkpoint over
// the durable transparency log using the supplied Ed25519 authority.
func (l *Ledger) SignTransparencyCheckpoint(privKey kcrypto.Ed25519PrivateKey) (*TransparencyCheckpoint, error) {
	if len(privKey) != kcrypto.Ed25519PrivateKeySize {
		return nil, fmt.Errorf("transparency checkpoint signer requires an Ed25519 private key")
	}
	log, leaves, err := l.transparencyTree("")
	if err != nil {
		return nil, err
	}
	edPub := privKey.Public().(kcrypto.Ed25519PublicKey)
	mlPriv, err := kcrypto.DeriveMLDSA65FromEd25519Seed(privKey.Seed())
	if err != nil {
		return nil, err
	}
	mlPubHex := hex.EncodeToString(mlPriv.PublicKey().Bytes())
	cp := &TransparencyCheckpoint{
		Size: int64(len(leaves)), Root: log.Root(),
		Timestamp:       time.Now().UTC().Format(time.RFC3339),
		SignerPubkeyHex: hex.EncodeToString(edPub), MLDSAPubkeyHex: mlPubHex,
		Alg: "Ed25519+ML-DSA-65", Kid: "ed25519:" + hex.EncodeToString(edPub)[:16],
	}
	msg, err := checkpointPayloadBytes(cp)
	if err != nil {
		return nil, err
	}
	sig, err := kcrypto.SignDual("kubona.checkpoint.v1", msg, cp.Kid, privKey, mlPriv)
	if err != nil {
		return nil, err
	}
	cp.Sig = sig
	rawSig, err := json.Marshal(sig)
	if err != nil {
		return nil, err
	}
	if _, err := l.db.Exec(`INSERT INTO transparency_checkpoints (size, root, timestamp, signer_pubkey_hex, ml_dsa_pubkey_hex, alg, kid, sig_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		cp.Size, cp.Root, cp.Timestamp, cp.SignerPubkeyHex, cp.MLDSAPubkeyHex, cp.Alg, cp.Kid, string(rawSig), cp.Timestamp); err != nil {
		return nil, err
	}
	return cp, nil
}
