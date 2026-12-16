package ledger_test

import (
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func TestDualSignedEventsAndDurableTransparencyLog(t *testing.T) {
	l, _ := openTestLedger(t)
	_, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	ev1, err := l.AppendSignedEvent("dual-sess", "chat_cleared", map[string]any{"n": 1}, priv)
	if err != nil {
		t.Fatal(err)
	}
	if ev1.DualSignature == nil || ev1.DualSignature.Alg != "Ed25519+ML-DSA-65" {
		t.Fatalf("new signed event must carry dual signature metadata: %+v", ev1.DualSignature)
	}
	if len(ev1.DualSignature.MLDSASignatureHex) == 0 || len(ev1.DualSignature.MLDSAPubkeyHex) == 0 || len(ev1.DualSignature.Ed25519DualSigHex) == 0 {
		t.Fatalf("incomplete dual signature: %+v", ev1.DualSignature)
	}
	for i := 0; i < 3; i++ {
		if _, err := l.AppendEventWithTenant("dual-sess", "default", "chat_cleared", map[string]any{"n": i + 2}, priv); err != nil {
			t.Fatal(err)
		}
	}
	if faults, err := l.VerifyChainWithTrust("dual-sess", []string{legPrivPub(priv)}); err != nil || len(faults) != 0 {
		t.Fatalf("dual-signed chain must verify: %+v %v", faults, err)
	}
	ok, err := l.VerifyEventSignature(ev1)
	if err != nil || !ok {
		t.Fatalf("VerifyEventSignature dual: %v %v", ok, err)
	}
	root, count, err := l.VerifyTransparencyLog("dual-sess")
	if err != nil || count != 4 || root == "" {
		t.Fatalf("transparency verify: root=%q count=%d err=%v", root, count, err)
	}
	cp, err := l.SignTransparencyCheckpoint(priv)
	if err != nil {
		t.Fatalf("checkpoint sign: %v", err)
	}
	if err := l.VerifyTransparencyCheckpoint(cp); err != nil {
		t.Fatalf("checkpoint verify: %v", err)
	}

	// Tamper the ML-DSA signature row: verification must fail.
	if _, err := l.DB().Exec(`UPDATE ledger_event_signatures SET mldsa_signature_hex = '00' WHERE event_id = ?`, ev1.ID); err != nil {
		t.Fatal(err)
	}
	faults, err := l.VerifyChainWithTrust("dual-sess", []string{legPrivPub(priv)})
	if err != nil || len(faults) == 0 {
		t.Fatalf("tampered dual signature must fault: %+v %v", faults, err)
	}
	foundDual := false
	for _, f := range faults {
		if f.EventID == ev1.ID && f.Kind == "signature" {
			foundDual = true
		}
	}
	if !foundDual {
		t.Fatalf("expected dual signature fault for event %d, got %+v", ev1.ID, faults)
	}
	// Restore the signature row, then tamper a leaf data/hash -> log faults.
	if _, err := l.DB().Exec(`UPDATE ledger_event_signatures SET mldsa_signature_hex = ? WHERE event_id = ?`, ev1.DualSignature.MLDSASignatureHex, ev1.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := l.DB().Exec(`UPDATE transparency_leaves SET leaf_hash = 'deadbeef' WHERE event_id = ?`, ev1.ID); err != nil {
		t.Fatal(err)
	}
	if _, count, err := l.VerifyTransparencyLog("dual-sess"); err == nil {
		t.Fatalf("tampered transparency leaf must fail (count=%d)", count)
	}
	if err := l.VerifyTransparencyCheckpoint(cp); err == nil {
		t.Fatal("checkpoint must fail after leaf tamper")
	}
}

func TestLegacySchema32ChainVerifiesBeforeDualSignatureTableExists(t *testing.T) {
	l, _ := openTestLedger(t)
	_, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.AppendSignedEvent("legacy-sess", "chat_cleared", map[string]any{"v": 1}, priv); err != nil {
		t.Fatal(err)
	}
	// Simulate a schema-32 ledger: no dual-signature table, no durable leaves.
	if _, err := l.DB().Exec(`DROP TABLE ledger_event_signatures`); err != nil {
		t.Fatal(err)
	}
	if _, err := l.DB().Exec(`DROP TABLE transparency_leaves`); err != nil {
		t.Fatal(err)
	}
	faults, err := l.VerifyChainWithTrust("legacy-sess", []string{legPrivPub(priv)})
	if err != nil || len(faults) != 0 {
		t.Fatalf("legacy schema 32 chain must verify: faults=%+v err=%v", faults, err)
	}
}
