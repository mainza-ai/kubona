package ledger

import (
	"database/sql"
	"fmt"
	"os"
)

// OpenExternalAuditWriter opens a write-capable SQLite handle for a
// short-lived CLI subcommand that must record audit events (for example
// `kubonad eval-llm --live` recording metered LLM spend) while the daemon
// already owns the single-writer flock on <db>.lock.
//
// The daemon remains the authoritative single writer for its own session
// chains; callers of this handle MUST append only to a disjoint, per-invocation
// session scope (e.g. "eval-llm:<run-id>") so the per-session hash chain has a
// single writer. Schema migrations are never run here: the daemon owns DDL.
func OpenExternalAuditWriter(dbPath string) (*Ledger, error) {
	if st, err := os.Stat(dbPath); err != nil {
		return nil, fmt.Errorf("external audit writer open: %w", err)
	} else if st.IsDir() {
		return nil, fmt.Errorf("external audit writer open: %q is a directory", dbPath)
	}
	dsn := fmt.Sprintf("file:%s?mode=rw&_busy_timeout=5000&_synchronous=NORMAL", dbPath)
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("external audit writer open sqlite: %w", err)
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("external audit writer ping: %w", err)
	}
	return &Ledger{db: db, dbPath: dbPath}, nil
}
