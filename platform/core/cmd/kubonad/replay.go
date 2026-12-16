package main

import (
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/verify"
)

type runManifestFile struct {
	Files map[string]string `json:"files"`
}

// verifyArtifactManifest checks the content-addressed artifact manifest on disk
// (and every declared artifact file's SHA-256) whenever a qec_run records an
// ArtifactManifestHash (AUD-05). Fails closed on missing or tampered files.
func verifyArtifactManifest(artifactsDir, runID, wantManifestHash string) (bool, string) {
	want := strings.ToLower(strings.TrimSpace(wantManifestHash))
	if want == "" {
		return true, "none_recorded"
	}
	if strings.TrimSpace(artifactsDir) == "" {
		return false, "artifacts_dir_unconfigured"
	}
	candidates := []string{
		filepath.Join(artifactsDir, runID, "manifest.json"),
		filepath.Join(artifactsDir, want+".manifest.json"),
		filepath.Join(artifactsDir, want+".json"),
	}
	var manifestPath string
	var raw []byte
	for _, c := range candidates {
		if b, err := os.ReadFile(c); err == nil {
			manifestPath = c
			raw = b
			break
		}
	}
	if len(raw) == 0 {
		return false, "manifest_not_found"
	}
	sum := kcrypto.HashSHA256(raw)
	if hex.EncodeToString(sum[:]) != want {
		return false, "manifest_hash_mismatch"
	}
	var mf runManifestFile
	if err := json.Unmarshal(raw, &mf); err != nil {
		return false, "manifest_invalid_json"
	}
	baseDir := filepath.Dir(manifestPath)
	for rel, expectedHash := range mf.Files {
		cleanRel := filepath.Clean(rel)
		if filepath.IsAbs(cleanRel) || strings.HasPrefix(cleanRel, "..") {
			return false, "manifest_path_traversal:" + rel
		}
		target := filepath.Join(baseDir, cleanRel)
		b, err := os.ReadFile(target)
		if err != nil {
			return false, "artifact_missing:" + rel
		}
		fsum := kcrypto.HashSHA256(b)
		if !strings.EqualFold(hex.EncodeToString(fsum[:]), strings.TrimSpace(expectedHash)) {
			return false, "artifact_hash_mismatch:" + rel
		}
	}
	return true, "verified"
}

// M4: `kubonad replay <run_id> [--db <path>] [--artifacts-dir <dir>]`
// Loads an authoritative qec_runs attempt from the SQLite ledger, verifies its
// deterministic experiment_key integrity, required seed provenance, hash chain,
// and on-disk artifact manifest SHA-256s when recorded (exit 0 = verified
// replayable, exit 1 = missing/corrupt, exit 2 = usage error).
func runReplay(args []string) int {
	fs := flag.NewFlagSet("replay", flag.ContinueOnError)
	dbFlag := fs.String("db", "", "Path to SQLite ledger")
	artifactsFlag := fs.String("artifacts-dir", "", "Path to content-addressed artifacts directory")
	bundleFlag := fs.String("bundle", "", "Path to an offline artifact bundle directory (manifest.json + files)")
	trustedFlag := fs.String("trusted-keys", "", "Comma-separated trusted Ed25519 signer public keys (hex)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if bundleDir := strings.TrimSpace(*bundleFlag); bundleDir != "" {
		raw, err := os.ReadFile(filepath.Join(bundleDir, "manifest.json"))
		if err != nil {
			fmt.Fprintf(os.Stderr, "kubonad replay: read bundle manifest: %v\n", err)
			return 1
		}
		var manifest verify.ReplayArtifactManifest
		if err := json.Unmarshal(raw, &manifest); err != nil {
			fmt.Fprintf(os.Stderr, "kubonad replay: decode bundle manifest: %v\n", err)
			return 1
		}
		trusted := []string{}
		for _, k := range strings.Split(*trustedFlag, ",") {
			if t := strings.TrimSpace(k); t != "" {
				trusted = append(trusted, t)
			}
		}
		if len(trusted) == 0 {
			for _, k := range strings.Split(os.Getenv("KUBONA_TRUSTED_PUBKEYS"), ",") {
				if t := strings.TrimSpace(k); t != "" {
					trusted = append(trusted, t)
				}
			}
		}
		report := verify.VerifyArtifactBundleOffline(bundleDir, manifest, trusted)
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{"ok": report.Passed, "bundle": bundleDir, "report": report})
		if !report.Passed {
			return 1
		}
		return 0
	}
	if fs.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "usage: kubonad replay [--db <path>] [--artifacts-dir <dir>] [--bundle <dir> --trusted-keys <hex,...>] <run_id>")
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
	artifactsDir := strings.TrimSpace(*artifactsFlag)
	if artifactsDir == "" {
		if sd := strings.TrimSpace(os.Getenv("KUBONA_STATE_DIR")); sd != "" {
			artifactsDir = filepath.Join(sd, "artifacts")
		} else {
			artifactsDir = filepath.Join(filepath.Dir(dbPath), "artifacts")
		}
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
	faults, chainErr := l.VerifyChainWithConfiguredTrust(rec.SessionID)
	chainValid := chainErr == nil && len(faults) == 0
	manifestValid, manifestDetail := verifyArtifactManifest(artifactsDir, rec.RunID, rec.ArtifactManifestHash)

	out := map[string]any{
		"ok":                       keyValid && seedsValid && chainValid && manifestValid,
		"run_id":                   rec.RunID,
		"session_id":               rec.SessionID,
		"campaign_id":              rec.CampaignID,
		"experiment_key":           rec.ExperimentKey,
		"experiment_key_valid":     keyValid,
		"ledger_chain_valid":       chainValid,
		"ledger_chain_faults":      len(faults),
		"seeds_present":            seedsValid,
		"seeds":                    rec.Seeds,
		"code_canonical_hash":      rec.CodeCanonicalHash,
		"code_family":              rec.CodeFamily,
		"n":                        rec.N,
		"k":                        rec.K,
		"d_proved":                 rec.DProved,
		"schedule_id":              rec.ScheduleID,
		"noise_model":              rec.NoiseModel,
		"decoder":                  rec.Decoder,
		"p_physical":               rec.PPhysical,
		"rounds":                   rec.Rounds,
		"basis":                    rec.Basis,
		"shots":                    rec.Shots,
		"errors":                   rec.Errors,
		"logical_error_rate":       rec.LogicalErrorRate,
		"artifact_manifest_hash":   rec.ArtifactManifestHash,
		"artifact_manifest_valid":  manifestValid,
		"artifact_manifest_status": manifestDetail,
		"execution_status":         rec.ExecutionStatus,
		"measurement_status":       rec.MeasurementStatus,
		"scientific_outcome":       rec.ScientificOutcome,
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(out)
	if !keyValid || !seedsValid || !chainValid || !manifestValid {
		return 1
	}
	return 0
}
