package witness

import (
	"context"
	"encoding/hex"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func openWitnessLedger(t *testing.T, key kcrypto.Ed25519PrivateKey, payloads ...map[string]any) *ledger.Ledger {
	t.Helper()
	l, err := ledger.OpenLedger(filepath.Join(t.TempDir(), "witness-ledger.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	for _, p := range payloads {
		if _, err := l.AppendSignedEvent("sess-w", "chat_cleared", p, key); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

func proofReq(l *ledger.Ledger, old int) *ConsistencyProof {
	p, err := l.TransparencyConsistencyProofFromSize(old, "")
	if err != nil {
		panic(err)
	}
	return &ConsistencyProof{
		OldSize: p.OldSize, OldRoot: p.OldRoot, NewSize: p.NewSize, NewRoot: p.NewRoot, Proof: p.Proof,
	}
}

func TestWitnessAppendOnlyReceiptsAndEquivocationRefusals(t *testing.T) {
	_, logPriv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	_, witPriv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	witPub, _ := kcrypto.Ed25519PublicKeyFromPrivate(witPriv)
	witPubHex := hex.EncodeToString(witPub)
	dir := t.TempDir()
	statePath := filepath.Join(dir, "witness-state.json")
	keys := func() (string, kcrypto.Ed25519PublicKey, kcrypto.Ed25519PrivateKey, error) {
		return "witness-test", witPub, witPriv, nil
	}
	l1 := openWitnessLedger(t, logPriv, map[string]any{"n": 1})
	cp1, err := l1.SignTransparencyCheckpoint(logPriv)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer((&Server{StatePath: statePath, Keys: keys}).Handler())
	defer ts.Close()
	client, err := NewClient(ts.URL, witPubHex)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// First checkpoint accepted without consistency proof, receipt verifies.
	receipt1, err := client.SubmitCheckpoint(ctx, cp1, nil)
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	if err := VerifyReceipt(receipt1, cp1, witPubHex); err != nil || receipt1.Size != 1 {
		t.Fatalf("receipt1 verify: %v", err)
	}
	st, err := client.WitnessState(ctx)
	if err != nil || st == nil || st.Size != 1 || st.Root != cp1.Root {
		t.Fatalf("witness state = %+v (%v)", st, err)
	}
	if fi, err := os.Stat(statePath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("state perms: %v %v", fi, err)
	}
	// Grow log to size 2 + consistency proof.
	if _, err := l1.AppendSignedEvent("sess-w", "chat_cleared", map[string]any{"n": 2}, logPriv); err != nil {
		t.Fatal(err)
	}
	cp2, err := l1.SignTransparencyCheckpoint(logPriv)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.SubmitCheckpoint(ctx, cp2, nil); err == nil || !strings.Contains(err.Error(), "consistency proof required") {
		t.Fatalf("growth without proof must refuse: %v", err)
	}
	badProof := proofReq(l1, 1)
	if strings.HasPrefix(badProof.Proof[0], "00") {
		badProof.Proof[0] = "ff" + badProof.Proof[0][2:]
	} else {
		badProof.Proof[0] = "00" + badProof.Proof[0][2:]
	}
	if _, err := client.SubmitCheckpoint(ctx, cp2, badProof); err == nil || !strings.Contains(err.Error(), "consistency proof invalid") {
		t.Fatalf("tampered proof must refuse: %v", err)
	}
	receipt2, err := client.SubmitCheckpoint(ctx, cp2, proofReq(l1, 1))
	if err != nil || receipt2.Size != 2 {
		t.Fatalf("second submit: %+v (%v)", receipt2, err)
	}
	// Rollback to earlier checkpoint refuses.
	if _, err := client.SubmitCheckpoint(ctx, cp1, nil); err == nil || !strings.Contains(err.Error(), "rollback refused") {
		t.Fatalf("rollback must refuse: %v", err)
	}
	// Same size/root remains idempotent and issues a fresh verifiable receipt.
	if r, err := client.SubmitCheckpoint(ctx, cp2, nil); err != nil || r.Root != cp2.Root {
		t.Fatalf("idempotent submit failed: %v", err)
	}
	// Equivocation: another valid checkpoint from a forked log with same key and size 2 but different root.
	lFork := openWitnessLedger(t, logPriv, map[string]any{"n": 1}, map[string]any{"n": 999})
	cpFork, err := lFork.SignTransparencyCheckpoint(logPriv)
	if err != nil {
		t.Fatal(err)
	}
	if cpFork.Size == cp2.Size && cpFork.Root == cp2.Root {
		t.Fatal("test fork must differ in root")
	}
	if _, err := client.SubmitCheckpoint(ctx, cpFork, nil); err == nil || !strings.Contains(err.Error(), "equivocation refused") {
		t.Fatalf("equivocation must refuse: %v", err)
	}
	// Tampered checkpoint signature is refused before state logic.
	if _, err := l1.AppendSignedEvent("sess-w", "chat_cleared", map[string]any{"n": 3}, logPriv); err != nil {
		t.Fatal(err)
	}
	cp3, err := l1.SignTransparencyCheckpoint(logPriv)
	if err != nil {
		t.Fatal(err)
	}
	badCP := *cp3
	badSigs := map[string]string{}
	for k, v := range cp3.Sig.Sigs {
		badSigs[k] = v
	}
	badSigs[kcrypto.AlgMLDSA65] = "AAAA" + badSigs[kcrypto.AlgMLDSA65]
	badSig := *cp3.Sig
	badSig.Sigs = badSigs
	badCP.Sig = &badSig
	if _, err := client.SubmitCheckpoint(ctx, &badCP, proofReq(l1, 2)); err == nil || !strings.Contains(err.Error(), "checkpoint refused") {
		t.Fatalf("tampered checkpoint must refuse: %v", err)
	}
	// Wrong pinned witness key refuses client-side even if receipt is valid.
	_, otherPriv, _ := kcrypto.GenerateEd25519Key()
	otherPub, _ := kcrypto.Ed25519PublicKeyFromPrivate(otherPriv)
	wrongPin, err := NewClient(ts.URL, hex.EncodeToString(otherPub))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wrongPin.SubmitCheckpoint(ctx, cp3, proofReq(l1, 2)); err == nil || !strings.Contains(err.Error(), "pinned witness key") {
		t.Fatalf("wrong pinned witness key must refuse: %v", err)
	}
	// Restart with same state file accepts the next consistent checkpoint.
	ts2 := httptest.NewServer((&Server{StatePath: statePath, Keys: keys}).Handler())
	defer ts2.Close()
	client2, _ := NewClient(ts2.URL, witPubHex)
	if r, err := client2.SubmitCheckpoint(ctx, cp3, proofReq(l1, 2)); err != nil || r.Size != 3 {
		t.Fatalf("persisted witness state restart failed: %v", err)
	}
}
