package ledger

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestNonShotQecRunStoresNullMetricsAndMarshalsNull(t *testing.T) {
	l, err := OpenLedger(filepath.Join(t.TempDir(), "nullmetrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	rec, err := l.RecordQecRun(QecRunRecord{
		RunID: "qec_dist_1", CodeCanonicalHash: "hash-bb72", CodeFamily: "bb",
		N: 72, K: 12, DProved: 6, Seeds: []int{7}, Shots: 0,
		ExecutionStatus: "completed", MeasurementStatus: "valid", ProvenanceTier: "server_measured",
	})
	if err != nil {
		t.Fatalf("record non-shot run: %v", err)
	}
	var ler, lo, hi sql.NullFloat64
	if err := l.DB().QueryRow(`SELECT logical_error_rate, ci_low, ci_high FROM qec_runs WHERE run_id = ?`, rec.RunID).Scan(&ler, &lo, &hi); err != nil {
		t.Fatal(err)
	}
	if ler.Valid || lo.Valid || hi.Valid {
		t.Fatalf("non-shot qec_runs must store SQL NULL metrics, got %+v %+v %+v", ler, lo, hi)
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"logical_error_rate", "ci_low", "ci_high"} {
		v, present := wire[key]
		if !present || v != nil {
			t.Errorf("%s must marshal as explicit null for a non-shot run, got present=%v value=%#v", key, present, v)
		}
	}
	loaded, err := l.GetQecRun(rec.RunID)
	if err != nil {
		t.Fatal(err)
	}
	raw2, _ := json.Marshal(loaded)
	var wire2 map[string]any
	_ = json.Unmarshal(raw2, &wire2)
	if wire2["logical_error_rate"] != nil {
		t.Fatalf("loaded non-shot run must also marshal null: %s", raw2)
	}
}

func TestMigrationRebuildsLegacyNotNullQecRunsToNullable(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "legacy-qec.db")
	l, err := OpenLedger(dbPath)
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
	oldDDL := qecRunsTableDDL("qec_runs")
	oldDDL = strings.ReplaceAll(oldDDL, "logical_error_rate REAL,", "logical_error_rate REAL NOT NULL DEFAULT 0,")
	oldDDL = strings.ReplaceAll(oldDDL, "ci_low REAL,", "ci_low REAL NOT NULL DEFAULT 0,")
	oldDDL = strings.ReplaceAll(oldDDL, "ci_high REAL,", "ci_high REAL NOT NULL DEFAULT 0,")
	if _, err := raw.Exec(`DROP TABLE qec_runs`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(oldDDL); err != nil {
		t.Fatalf("create legacy qec_runs: %v", err)
	}
	if _, err := raw.Exec(`INSERT INTO qec_runs (run_id, seeds_json, shots, logical_error_rate, ci_low, ci_high) VALUES ('legacy_dist', '[7]', 0, 0, 0, 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO qec_runs (run_id, seeds_json, shots, logical_error_rate, ci_low, ci_high) VALUES ('legacy_mem', '[7]', 200, 0.025, 0.01, 0.05)`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`DELETE FROM schema_migrations WHERE version = ?`, CurrentSchemaVersion); err != nil {
		t.Fatal(err)
	}
	raw.Close()

	l2, err := OpenLedgerWithOptions(dbPath, Options{BackupBeforeMigration: true})
	if err != nil {
		t.Fatalf("open legacy ledger: %v", err)
	}
	defer l2.Close()
	if l2.PreMigrationBackupPath() == "" {
		t.Fatal("expected verified pre-migration snapshot")
	}
	var notnull int
	rows, err := l2.DB().Query(`PRAGMA table_info(qec_runs)`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var cid int
		var name, ctype string
		var nn int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &nn, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		if name == "logical_error_rate" {
			notnull = nn
		}
	}
	rows.Close()
	if notnull != 0 {
		t.Fatalf("logical_error_rate still NOT NULL after migration (notnull=%d)", notnull)
	}
	var legacyNull sql.NullFloat64
	if err := l2.DB().QueryRow(`SELECT logical_error_rate FROM qec_runs WHERE run_id = 'legacy_dist'`).Scan(&legacyNull); err != nil {
		t.Fatal(err)
	}
	if legacyNull.Valid {
		t.Fatalf("legacy shots=0 row must become NULL, got %v", legacyNull.Float64)
	}
	var mem float64
	if err := l2.DB().QueryRow(`SELECT logical_error_rate FROM qec_runs WHERE run_id = 'legacy_mem'`).Scan(&mem); err != nil {
		t.Fatal(err)
	}
	if mem != 0.025 {
		t.Fatalf("measured row LER lost in migration: %v", mem)
	}
	version, err := l2.SchemaVersion()
	if err != nil || version != CurrentSchemaVersion {
		t.Fatalf("schema version after migration = %d (%v), want %d", version, err, CurrentSchemaVersion)
	}
}
