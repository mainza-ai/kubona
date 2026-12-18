package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

// kubonad qec-repair-outcomes --db /abs/ledger.db [--apply] [--json]
//
// Dry-run by default. Finds qec_runs rows whose scientific_outcome claims
// support/contradiction against a missing, non-measured (shots=0 / NULL
// LER/CI), invalid, or condition-incompatible baseline; clears the invalid
// baseline link and resets outcome to not-assessed. --apply opens the ledger
// through the maintenance path (verified pre-migration backup) and appends a
// qec_outcome_repaired event per repaired row.
func runQecRepairOutcomes(args []string) int {
	fs := flag.NewFlagSet("qec-repair-outcomes", flag.ContinueOnError)
	dbPath := fs.String("db", "", "path to SQLite WAL ledger (must be absolute)")
	apply := fs.Bool("apply", false, "apply repairs (default: dry run)")
	asJSON := fs.Bool("json", false, "emit machine-readable JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *dbPath == "" || !filepath.IsAbs(*dbPath) {
		fmt.Fprintln(os.Stderr, "error: --db must be an absolute path")
		return 1
	}
	if _, err := os.Stat(*dbPath); err != nil {
		fmt.Fprintln(os.Stderr, "error: ledger not readable:", err)
		return 1
	}
	var (
		l   *ledger.Ledger
		err error
	)
	if *apply {
		l, err = openLedgerForMaintenance(*dbPath)
	} else {
		l, err = ledger.OpenLedgerReadOnly(*dbPath)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	defer l.Close()
	repairs, err := l.RepairIncomparableQecOutcomes(*apply)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	if *asJSON {
		out, _ := json.MarshalIndent(map[string]any{
			"ok":       true,
			"applied":  *apply,
			"repaired": len(repairs),
			"repairs":  repairs,
		}, "", "  ")
		fmt.Println(string(out))
		return 0
	}
	mode := "dry run"
	if *apply {
		mode = "applied"
	}
	fmt.Printf("qec-repair-outcomes: %s; %d row(s)\n", mode, len(repairs))
	for _, r := range repairs {
		fmt.Printf("  run_id=%s session=%s %s->%s baseline=%s reason=%s\n",
			r.RunID, r.SessionID, r.PreviousOutcome, r.NewOutcome, r.BaselineRunID, r.Reason)
	}
	return 0
}
