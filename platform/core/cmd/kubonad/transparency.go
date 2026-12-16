package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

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
	inclusionEvent := fs.Int64("inclusion", 0, "print a verified Merkle inclusion proof for this event id")
	consistencyOld := fs.Int("consistency-old", 0, "print a verified Merkle consistency proof from this old leaf count")
	anchorOut := fs.String("anchor-out", "", "write the signed checkpoint to this anchor JSON file")
	anchorCheck := fs.String("anchor-check", "", "verify the durable log against this pinned checkpoint anchor JSON file")
	slhdsaKey := fs.String("slhdsa-key", "", "SLH-DSA-SHA2-128s private key PEM to attach archival co-signature to a checkpoint")
	slhdsaPub := fs.String("slhdsa-pub", "", "pinned SLH-DSA-SHA2-128s public key PEM expected on the checkpoint co-signature")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *dbPath == "" || !filepath.IsAbs(*dbPath) {
		fmt.Fprintln(os.Stderr, "error: --db must be an absolute path")
		return 1
	}
	var l *ledger.Ledger
	var err error
	if *checkpoint || *anchorOut != "" {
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
	if *rootOnly && !*checkpoint && *inclusionEvent == 0 && *consistencyOld == 0 && *anchorOut == "" && *anchorCheck == "" {
		fmt.Println(root)
		return 0
	}
	out := map[string]any{"ok": true, "leaves": count, "root": root, "session_id": *session}
	if *anchorCheck != "" {
		raw, rerr := os.ReadFile(*anchorCheck)
		if rerr != nil {
			fmt.Fprintln(os.Stderr, "error: read anchor:", rerr)
			return 1
		}
		var anchored ledger.TransparencyCheckpoint
		if jerr := json.Unmarshal(raw, &anchored); jerr != nil {
			fmt.Fprintln(os.Stderr, "error: parse anchor:", jerr)
			return 1
		}
		if aerr := l.VerifyTransparencyAnchor(&anchored); aerr != nil {
			fmt.Fprintln(os.Stderr, "error: anchor verification failed:", aerr)
			return 1
		}
		if pinned := strings.TrimSpace(*slhdsaPub); pinned != "" {
			rawPub, perr := os.ReadFile(pinned)
			if perr != nil {
				fmt.Fprintln(os.Stderr, "error: read pinned SLH-DSA public key:", perr)
				return 1
			}
			if anchored.SLHDSACosig == nil {
				fmt.Fprintln(os.Stderr, "error: anchor has no SLH-DSA archival co-signature")
				return 1
			}
			if strings.TrimSpace(anchored.SLHDSACosig.PublicKeyPEM) != strings.TrimSpace(string(rawPub)) {
				fmt.Fprintln(os.Stderr, "error: anchor SLH-DSA public key differs from pinned key")
				return 1
			}
		}
		verified := map[string]any{
			"size": anchored.Size, "root": anchored.Root,
			"signer_pubkey_hex": anchored.SignerPubkeyHex,
			"slhdsa_cosigned":   anchored.SLHDSACosig != nil,
		}
		if anchored.SLHDSACosig != nil {
			verified["slhdsa_alg"] = anchored.SLHDSACosig.Alg
		}
		out["anchor_verified"] = verified
	}
	if *inclusionEvent > 0 {
		proof, perr := l.TransparencyInclusionProofForEvent(*inclusionEvent, *session)
		if perr != nil {
			fmt.Fprintln(os.Stderr, "error: inclusion proof:", perr)
			return 1
		}
		out["inclusion_proof"] = proof
	}
	if *consistencyOld > 0 {
		proof, perr := l.TransparencyConsistencyProofFromSize(*consistencyOld, *session)
		if perr != nil {
			fmt.Fprintln(os.Stderr, "error: consistency proof:", perr)
			return 1
		}
		out["consistency_proof"] = proof
	}
	var cp *ledger.TransparencyCheckpoint
	if *checkpoint || *anchorOut != "" {
		key, ok := jobs.LoadResultSigningKey()
		if !ok {
			fmt.Fprintln(os.Stderr, "error: checkpoint requires KUBONA_RESULT_SIGNING_KEY_HEX or KUBONA_REVIEWER_PRIVKEY_HEX")
			return 1
		}
		cp, err = l.SignTransparencyCheckpoint(key)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error: sign checkpoint:", err)
			return 1
		}
		if strings.TrimSpace(*slhdsaKey) != "" {
			if aerr := l.AttachSLHDSACosignature(cp, *slhdsaKey); aerr != nil {
				fmt.Fprintln(os.Stderr, "error: attach SLH-DSA co-signature:", aerr)
				return 1
			}
		}
		if pinned := strings.TrimSpace(*slhdsaPub); pinned != "" {
			rawPub, perr := os.ReadFile(pinned)
			if perr != nil {
				fmt.Fprintln(os.Stderr, "error: read pinned SLH-DSA public key:", perr)
				return 1
			}
			if cp.SLHDSACosig == nil {
				fmt.Fprintln(os.Stderr, "error: checkpoint has no SLH-DSA archival co-signature")
				return 1
			}
			if strings.TrimSpace(cp.SLHDSACosig.PublicKeyPEM) != strings.TrimSpace(string(rawPub)) {
				fmt.Fprintln(os.Stderr, "error: checkpoint SLH-DSA public key differs from pinned key")
				return 1
			}
		}
		if verr := l.VerifyTransparencyCheckpoint(cp); verr != nil {
			fmt.Fprintln(os.Stderr, "error: checkpoint verification failed:", verr)
			return 1
		}
		out["checkpoint"] = cp
	}
	if *anchorOut != "" {
		raw, merr := json.MarshalIndent(cp, "", "  ")
		if merr != nil {
			fmt.Fprintln(os.Stderr, "error: encode anchor:", merr)
			return 1
		}
		tmp := *anchorOut + ".tmp"
		if werr := os.WriteFile(tmp, append(raw, '\n'), 0o600); werr != nil {
			fmt.Fprintln(os.Stderr, "error: write anchor:", werr)
			return 1
		}
		if rerr := os.Rename(tmp, *anchorOut); rerr != nil {
			_ = os.Remove(tmp)
			fmt.Fprintln(os.Stderr, "error: install anchor:", rerr)
			return 1
		}
		out["anchor_written"] = *anchorOut
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		return 1
	}
	return 0
}
