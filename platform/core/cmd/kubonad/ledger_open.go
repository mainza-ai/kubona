package main

import "github.com/mainza-ai/kubona/core/pkg/ledger"

// openLedgerForMaintenance opens the ledger read-write for an operator
// maintenance command (vacuum, FK quarantine, memory ops).
//
// E-15: every read-write open can migrate the schema. A maintenance command
// must never be the thing that upgrades a production ledger without a
// verified pre-migration snapshot, so the backup option is mandatory here
// and lives in ONE place (a per-command copy would rot).
//
// Foreign-key enforcement stays off: fk-quarantine exists to repair the very
// orphan rows an enforcing open would refuse.
func openLedgerForMaintenance(dbPath string) (*ledger.Ledger, error) {
	return ledger.OpenLedgerWithOptions(dbPath, ledger.Options{BackupBeforeMigration: true})
}
