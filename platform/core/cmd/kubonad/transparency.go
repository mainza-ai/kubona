package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

// kubonad transparency --db PATH [--session ID] [--root] [--checkpoint]
//
// Verifies the durable Merkle transparency leaves against the ledger events
// and prints the root. --checkpoint signs and stores a dual-signed checkpoint
// using the configured reviewer/result signing key.
func runTransparency(args []string) int {
	fs := flag.NewFlagSet("transparency", flag.ContinueOnError)
	dbPath := fs.String("db", "", "ledger path (absolute, required)")
	session := fs.String("session", "", "scope to one session (default all)")
	rootOnly := fs.Bool("root", false, "print root hex only")
	checkpoint := fs.Bool("checkpoint", false, "sign and store a dual-signed checkpoint")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *dbPath == "" || !filepath.IsAbs(*dbPath) {
		fmt.Fprintln(os.Stderr, "error: --db must be an absolute path")
		return 1
	}
	var l *ledger.Ledger
	var err error
	if *checkpoint {
		l, err = ledger.OpenLedger(*dbPath)
	} else {
		l, err = ledger.OpenLedgerReadOnly(*dbPath)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	defer l.Close()
	root, count, err := l.VerifyTransparencyLog(*session)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: transparency log invalid:", err)
		return 1
	}
	if *rootOnly && !*checkpoint {
		fmt.Println(root)
		return 0
	}
	out := map[string]any{"ok": true, "leaves": count, "root": root, "session_id": *session}
	if *checkpoint {
		key, ok := jobs.LoadResultSigningKey()
		if !ok {
			fmt.Fprintln(os.Stderr, "error: checkpoint requires KUBONA_RESULT_SIGNING_KEY_HEX or KUBONA_REVIEWER_PRIVKEY_HEX")
			return 1
		}
		cp, cerr := l.SignTransparencyCheckpoint(key)
		if cerr != nil {
			fmt.Fprintln(os.Stderr, "error: sign checkpoint:", cerr)
			return 1
		}
		if verr := l.VerifyTransparencyCheckpoint(cp); verr != nil {
			fmt.Fprintln(os.Stderr, "error: checkpoint verification failed:", verr)
			return 1
		}
		out["checkpoint"] = cp
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		return 1
	}
	return 0
}
