package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

// E-15: a read-write maintenance open that upgrades the schema must leave a
// verified pre-migration snapshot. Before the shared helper, `kubonad
// vacuum` / `fk-quarantine` / `memory-*` migrated a production ledger with no
// rollback point.
func TestMaintenanceOpenTakesPreMigrationSnapshot(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "kubona.db")

	l, err := ledger.OpenLedger(path)
	if err != nil {
		t.Fatalf("open ledger: %v", err)
	}
	// Simulate a database written by an older binary: the migration ledger
	// records the previous schema version.
	if _, err := l.DB().Exec(`DELETE FROM schema_migrations`); err != nil {
		t.Fatalf("reset migration ledger: %v", err)
	}
	if _, err := l.DB().Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
		ledger.CurrentSchemaVersion-1, "2026-12-12T00:00:00Z"); err != nil {
		t.Fatalf("seed old schema version: %v", err)
	}
	l.Close()

	l2, err := openLedgerForMaintenance(path)
	if err != nil {
		t.Fatalf("maintenance open: %v", err)
	}
	v, verr := l2.SchemaVersion()
	if verr != nil || v != ledger.CurrentSchemaVersion {
		t.Fatalf("maintenance open must record schema %d, got %d (%v)", ledger.CurrentSchemaVersion, v, verr)
	}
	l2.Close()

	matches, _ := filepath.Glob(filepath.Join(dir, "kubona.db.pre-migration-*"))
	if len(matches) == 0 {
		t.Fatal("maintenance open upgraded the schema without a pre-migration snapshot")
	}
	if st, err := os.Stat(matches[0]); err != nil || st.Size() == 0 {
		t.Fatalf("pre-migration snapshot missing or empty: %v", err)
	}
}
