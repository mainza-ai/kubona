package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

// kubonad keyring <init|register|rotate|revoke|active|list> --path FILE ...
//
// Manages the versioned public key registry (kid/alg/purpose/status/public
// keys; never private material). Private material lives in a sealed store/KMS
// referenced by private_ref; rotation marks the old kid verify-only.
func runKeyring(args []string) int {
	return runKeyringTo(args, os.Stdout, os.Stderr)
}

func runKeyringTo(args []string, out, errOut io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(errOut, "usage: kubonad keyring <init|register|rotate|revoke|active|list> --path FILE ...")
		return 2
	}
	sub := args[0]
	fs := flag.NewFlagSet("keyring "+sub, flag.ContinueOnError)
	fs.SetOutput(errOut)
	path := fs.String("path", "", "keyring JSON path (required)")
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(errOut, "keyring: "+format+"\n", a...)
		return code
	}
	var kid, purpose, alg, owner, status, privateRef, oldKid, activePurpose, activeAlg string
	var publicKeys map[string]string
	load := func() (*kcrypto.Keyring, error) {
		if strings.TrimSpace(*path) == "" {
			return nil, fmt.Errorf("--path is required")
		}
		kr, err := kcrypto.LoadKeyring(*path)
		if os.IsNotExist(err) && sub != "init" {
			return nil, fmt.Errorf("keyring %s does not exist (run `keyring init` first)", *path)
		}
		return kr, err
	}
	parseRecord := func() (kcrypto.KeyRecord, error) {
		rec := kcrypto.KeyRecord{
			Kid:        strings.TrimSpace(kid),
			Purpose:    splitCSV(purpose),
			Alg:        splitCSV(alg),
			Owner:      strings.TrimSpace(owner),
			Status:     strings.TrimSpace(status),
			PublicKeys: map[string]string{},
			PrivateRef: strings.TrimSpace(privateRef),
		}
		for k, v := range publicKeys {
			if strings.TrimSpace(k) == "" || strings.TrimSpace(v) == "" {
				return rec, fmt.Errorf("--public requires alg=value")
			}
			rec.PublicKeys[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
		return rec, nil
	}
	switch sub {
	case "init":
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if strings.TrimSpace(*path) == "" {
			return fail(2, "--path is required")
		}
		if _, err := os.Stat(*path); err == nil {
			return fail(1, "refusing to overwrite existing keyring %s", *path)
		}
		kr := kcrypto.NewKeyring()
		if err := kr.Save(*path); err != nil {
			return fail(1, "write keyring: %v", err)
		}
		writeKeyringJSON(out, map[string]any{"ok": true, "path": *path, "version": kr.Version, "keys": 0})
		return 0
	case "register":
		fs.StringVar(&kid, "kid", "", "key id (required)")
		fs.StringVar(&purpose, "purpose", "", "comma-separated purposes (required)")
		fs.StringVar(&alg, "alg", "", "comma-separated algorithms (required)")
		fs.StringVar(&owner, "owner", "", "key owner")
		fs.StringVar(&status, "status", "", "status (default active)")
		fs.StringVar(&privateRef, "private-ref", "", "sealed private key reference")
		publicKeys = map[string]string{}
		fs.Func("public", "public key alg=value (repeatable)", func(v string) error {
			parts := strings.SplitN(v, "=", 2)
			if len(parts) != 2 {
				return fmt.Errorf("--public requires alg=value")
			}
			publicKeys[parts[0]] = parts[1]
			return nil
		})
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		kr, err := load()
		if err != nil {
			return fail(1, "%v", err)
		}
		rec, err := parseRecord()
		if err != nil {
			return fail(2, "%v", err)
		}
		if err := kr.Register(rec); err != nil {
			return fail(1, "%v", err)
		}
		if err := kr.Save(*path); err != nil {
			return fail(1, "write keyring: %v", err)
		}
		writeKeyringJSON(out, map[string]any{"ok": true, "kid": rec.Kid, "status": kr.Keys[rec.Kid].Status})
		return 0
	case "rotate":
		fs.StringVar(&oldKid, "old-kid", "", "existing kid to mark verify-only (required)")
		fs.StringVar(&kid, "kid", "", "new key id (required)")
		fs.StringVar(&purpose, "purpose", "", "comma-separated purposes (required)")
		fs.StringVar(&alg, "alg", "", "comma-separated algorithms (required)")
		fs.StringVar(&owner, "owner", "", "key owner")
		fs.StringVar(&status, "status", "", "status (default active)")
		fs.StringVar(&privateRef, "private-ref", "", "sealed private key reference")
		publicKeys = map[string]string{}
		fs.Func("public", "public key alg=value (repeatable)", func(v string) error {
			parts := strings.SplitN(v, "=", 2)
			if len(parts) != 2 {
				return fmt.Errorf("--public requires alg=value")
			}
			publicKeys[parts[0]] = parts[1]
			return nil
		})
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if strings.TrimSpace(oldKid) == "" {
			return fail(2, "--old-kid is required")
		}
		kr, err := load()
		if err != nil {
			return fail(1, "%v", err)
		}
		rec, err := parseRecord()
		if err != nil {
			return fail(2, "%v", err)
		}
		if err := kr.Rotate(strings.TrimSpace(oldKid), rec); err != nil {
			return fail(1, "%v", err)
		}
		if err := kr.Save(*path); err != nil {
			return fail(1, "write keyring: %v", err)
		}
		writeKeyringJSON(out, map[string]any{
			"ok": true, "rotated_from": strings.TrimSpace(oldKid), "kid": rec.Kid,
			"old_status": kr.Keys[strings.TrimSpace(oldKid)].Status, "new_status": kr.Keys[rec.Kid].Status,
		})
		return 0
	case "revoke":
		fs.StringVar(&kid, "kid", "", "key id to revoke (required)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if strings.TrimSpace(kid) == "" {
			return fail(2, "--kid is required")
		}
		kr, err := load()
		if err != nil {
			return fail(1, "%v", err)
		}
		if err := kr.Revoke(strings.TrimSpace(kid)); err != nil {
			return fail(1, "%v", err)
		}
		if err := kr.Save(*path); err != nil {
			return fail(1, "write keyring: %v", err)
		}
		writeKeyringJSON(out, map[string]any{"ok": true, "kid": strings.TrimSpace(kid), "status": "revoked"})
		return 0
	case "active":
		fs.StringVar(&activePurpose, "purpose", "", "purpose (required)")
		fs.StringVar(&activeAlg, "alg", "", "algorithm (required)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if strings.TrimSpace(activePurpose) == "" || strings.TrimSpace(activeAlg) == "" {
			return fail(2, "--purpose and --alg are required")
		}
		kr, err := load()
		if err != nil {
			return fail(1, "%v", err)
		}
		rec, err := kr.ActiveFor(strings.TrimSpace(activePurpose), strings.TrimSpace(activeAlg))
		if err != nil {
			return fail(1, "%v", err)
		}
		writeKeyringJSON(out, map[string]any{"ok": true, "record": rec})
		return 0
	case "list":
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		kr, err := load()
		if err != nil {
			return fail(1, "%v", err)
		}
		kids := make([]string, 0, len(kr.Keys))
		for k := range kr.Keys {
			kids = append(kids, k)
		}
		sort.Strings(kids)
		writeKeyringJSON(out, map[string]any{"ok": true, "version": kr.Version, "keys": kr.Keys, "kids": kids})
		return 0
	default:
		return fail(2, "unknown keyring subcommand %q", sub)
	}
}

func splitCSV(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func writeKeyringJSON(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}
