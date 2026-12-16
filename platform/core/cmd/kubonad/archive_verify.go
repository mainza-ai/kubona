package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/archivalsign"
)

// kubonad archive-verify --dir DIR [--manifest FILE] [--bundle FILE] \
//
//	[--mldsa-pub FILE] [--slhdsa-pub FILE]
//
// Offline verifier for manuscript/RO-Crate archival exports: checks the
// deterministic manifest against the files on disk and verifies the dual
// ML-DSA-65 + SLH-DSA-SHA2-128s bundle over the exact manifest bytes. Pinned
// public keys are optional; when supplied they are authoritative and must
// match any embedded key in the bundle.
func runArchiveVerify(args []string) int {
	fs := flag.NewFlagSet("archive-verify", flag.ContinueOnError)
	dir := fs.String("dir", "", "archive directory (required)")
	manifestPath := fs.String("manifest", "", "manifest JSON path (default <dir>/archive-manifest.json)")
	bundlePath := fs.String("bundle", "", "signature bundle JSON path (default <dir>/archive-signatures.json)")
	mldsaPub := fs.String("mldsa-pub", "", "pinned ML-DSA-65 public key PEM")
	slhdsaPub := fs.String("slhdsa-pub", "", "pinned SLH-DSA-SHA2-128s public key PEM")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*dir) == "" {
		fmt.Fprintln(os.Stderr, "error: --dir is required")
		return 2
	}
	absDir, err := filepath.Abs(*dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: resolve dir:", err)
		return 1
	}
	manifestFile := strings.TrimSpace(*manifestPath)
	if manifestFile == "" {
		manifestFile = filepath.Join(absDir, "archive-manifest.json")
	}
	bundleFile := strings.TrimSpace(*bundlePath)
	if bundleFile == "" {
		bundleFile = filepath.Join(absDir, "archive-signatures.json")
	}
	manifestBytes, err := os.ReadFile(manifestFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: read manifest:", err)
		return 1
	}
	manifest, err := archivalsign.VerifyManifest(absDir, manifestBytes)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: manifest verification failed:", err)
		return 1
	}
	rawBundle, err := os.ReadFile(bundleFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: read signature bundle:", err)
		return 1
	}
	var bundle archivalsign.Bundle
	if err := json.Unmarshal(rawBundle, &bundle); err != nil {
		fmt.Fprintln(os.Stderr, "error: signature bundle JSON invalid:", err)
		return 1
	}
	pinned := map[string][]byte{}
	if p := strings.TrimSpace(*mldsaPub); p != "" {
		raw, rerr := os.ReadFile(p)
		if rerr != nil {
			fmt.Fprintln(os.Stderr, "error: read pinned ML-DSA public key:", rerr)
			return 1
		}
		pinned[archivalsign.AlgMLDSA65] = raw
	}
	if p := strings.TrimSpace(*slhdsaPub); p != "" {
		raw, rerr := os.ReadFile(p)
		if rerr != nil {
			fmt.Fprintln(os.Stderr, "error: read pinned SLH-DSA public key:", rerr)
			return 1
		}
		pinned[archivalsign.AlgSLHDSA128s] = raw
	}
	if err := archivalsign.VerifyBundle(&bundle, manifestBytes, pinned); err != nil {
		fmt.Fprintln(os.Stderr, "error: signature verification failed:", err)
		return 1
	}
	out := map[string]any{
		"ok": true, "dir": absDir, "files": len(manifest.Files),
		"kid": bundle.Kid, "digest": bundle.Digest, "alg": bundle.Alg,
		"pinned_algs": len(pinned),
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		return 1
	}
	return 0
}
