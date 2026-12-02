package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

// M4: `kubonad replay <run_id> [--db <path>]`
// Loads an authoritative qec_runs attempt from the SQLite ledger, verifies its
// deterministic experiment_key integrity and required seed provenance, and
// emits the reproducible replay manifest JSON (exit 0 = verified replayable,
// exit 1 = missing/corrupt, exit 2 = usage error).
func runReplay(args []string) int {
	fs := flag.NewFlagSet("replay", flag.ContinueOnError)
	dbFlag := fs.String("db", "", "Path to SQLite ledger")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "usage: kubonad replay [--db <path>] <run_id>")
		return 2
	}
	runID := strings.TrimSpace(fs.Arg(0))
	dbPath := strings.TrimSpace(*dbFlag)
	if dbPath == "" {
		dbPath = strings.TrimSpace(os.Getenv("KUBONA_DB_PATH"))
	}
	if dbPath == "" {
		if home, err := os.UserHomeDir(); err == nil {
			dbPath = filepath.Join(home, ".kubona", "kubona.db")
		}
	}
	if !filepath.IsAbs(dbPath) {
		fmt.Fprintln(os.Stderr, "kubonad replay: --db must be an absolute path")
		return 1
	}
	l, err := ledger.OpenLedgerReadOnly(dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "kubonad replay: open ledger %q: %v\n", dbPath, err)
		return 1
	}
	defer l.Close()

	rec, err := l.GetQecRun(runID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "kubonad replay: %v\n", err)
		return 1
	}
	expectedKey := ledger.ComputeExperimentKey(
		rec.CodeCanonicalHash, rec.ScheduleID, rec.NoiseModel, rec.NoiseParamsJSON,
		rec.Decoder, rec.DecoderParamsJSON, rec.PPhysical, rec.Rounds, rec.Basis,
	)
	keyValid := rec.ExperimentKey == expectedKey
	seedsValid := len(rec.Seeds) > 0
	faults, chainErr := l.VerifyChain(rec.SessionID)
	chainValid := chainErr == nil && len(faults) == 0

	out := map[string]any{
		"ok":                   keyValid && seedsValid && chainValid,
		"run_id":               rec.RunID,
		"session_id":           rec.SessionID,
		"campaign_id":          rec.CampaignID,
		"experiment_key":       rec.ExperimentKey,
		"experiment_key_valid": keyValid,
		"ledger_chain_valid":   chainValid,
		"ledger_chain_faults":  len(faults),
		"seeds_present":        seedsValid,
		"seeds":                  rec.Seeds,
		"code_canonical_hash":    rec.CodeCanonicalHash,
		"code_family":            rec.CodeFamily,
		"n":                      rec.N,
		"k":                      rec.K,
		"d_proved":               rec.DProved,
		"schedule_id":            rec.ScheduleID,
		"noise_model":            rec.NoiseModel,
		"decoder":                rec.Decoder,
		"p_physical":             rec.PPhysical,
		"rounds":                 rec.Rounds,
		"basis":                  rec.Basis,
		"shots":                  rec.Shots,
		"errors":                 rec.Errors,
		"logical_error_rate":     rec.LogicalErrorRate,
		"artifact_manifest_hash": rec.ArtifactManifestHash,
		"execution_status":       rec.ExecutionStatus,
		"measurement_status":     rec.MeasurementStatus,
		"scientific_outcome":     rec.ScientificOutcome,
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(out)
	if !keyValid || !seedsValid || !chainValid {
		return 1
	}
	return 0
}
