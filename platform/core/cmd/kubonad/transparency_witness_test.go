package main

import (
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/witness"
)

func TestTransparencyWitnessSubmissionGrowthAndPinnedReceipt(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "witness-cli.db")
	resPub, resPriv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	_ = resPub
	witPub, witPriv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	witPubHex := hex.EncodeToString(witPub)
	statePath := filepath.Join(dir, "witness-state.json")
	ts := httptest.NewServer((&witness.Server{
		StatePath: statePath,
		Keys: func() (string, kcrypto.Ed25519PublicKey, kcrypto.Ed25519PrivateKey, error) {
			return "cli-witness", witPub, witPriv, nil
		},
	}).Handler())
	defer ts.Close()
	l, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.AppendSignedEvent("s1", "chat_cleared", map[string]any{"n": 1}, resPriv); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBONA_RESULT_SIGNING_KEY_HEX", hex.EncodeToString(resPriv.Seed()))
	t.Setenv("KUBONA_REVIEWER_PRIVKEY_HEX", "")
	t.Setenv("KUBONA_REVIEWER_PUBKEY_HEX", hex.EncodeToString(resPub))
	receiptPath := filepath.Join(dir, "witness-receipt.json")
	run := func() (int, string) {
		return captureRunStdout(t, func() int {
			return runTransparency([]string{
				"--db", dbPath, "--checkpoint", "--witness-url", ts.URL,
				"--witness-pub", witPubHex, "--witness-receipt-out", receiptPath,
			})
		})
	}
	code, out := run()
	if code != 0 {
		t.Fatalf("first witness checkpoint exit %d: %s", code, out)
	}
	var first struct {
		Checkpoint     ledger.TransparencyCheckpoint `json:"checkpoint"`
		WitnessReceipt witness.Receipt               `json:"witness_receipt"`
	}
	if err := json.Unmarshal([]byte(out), &first); err != nil {
		t.Fatalf("decode output: %v: %s", err, out)
	}
	if first.WitnessReceipt.Size != 1 || first.WitnessReceipt.Root != first.Checkpoint.Root {
		t.Fatalf("receipt mismatch: %+v", first.WitnessReceipt)
	}
	if err := witness.VerifyReceipt(&first.WitnessReceipt, &first.Checkpoint, witPubHex); err != nil {
		t.Fatalf("receipt verify: %v", err)
	}
	rawReceipt, err := os.ReadFile(receiptPath)
	if err != nil || !strings.Contains(string(rawReceipt), "kubona.witness-receipt") {
		t.Fatalf("receipt file: %v", err)
	}
	if st, _ := os.Stat(receiptPath); st.Mode().Perm() != 0o600 {
		t.Fatalf("receipt perms = %o", st.Mode().Perm())
	}
	// Append another event; second run must fetch witness state, attach a
	// consistency proof, and produce a verified size-2 receipt.
	l2, err := ledger.OpenLedger(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l2.AppendSignedEvent("s1", "chat_cleared", map[string]any{"n": 2}, resPriv); err != nil {
		t.Fatal(err)
	}
	if err := l2.Close(); err != nil {
		t.Fatal(err)
	}
	code, out = run()
	if code != 0 {
		t.Fatalf("second witness checkpoint exit %d: %s", code, out)
	}
	var second struct {
		Checkpoint     ledger.TransparencyCheckpoint `json:"checkpoint"`
		WitnessReceipt witness.Receipt               `json:"witness_receipt"`
	}
	if err := json.Unmarshal([]byte(out), &second); err != nil {
		t.Fatal(err)
	}
	if second.WitnessReceipt.Size != 2 || second.WitnessReceipt.Root != second.Checkpoint.Root {
		t.Fatalf("second receipt mismatch: %+v", second.WitnessReceipt)
	}
	if err := witness.VerifyReceipt(&second.WitnessReceipt, &second.Checkpoint, witPubHex); err != nil {
		t.Fatalf("second receipt verify: %v", err)
	}
	// Missing pinned witness key refuses before network submission.
	if code, _ := captureRunStdout(t, func() int {
		return runTransparency([]string{"--db", dbPath, "--checkpoint", "--witness-url", ts.URL})
	}); code == 0 {
		t.Fatal("witness submit without --witness-pub must refuse")
	}
}
