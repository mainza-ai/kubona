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

func TestTransparencyInclusionConsistencyAndAnchor(t *testing.T) {
	l, _ := openTestLedger(t)
	_, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	evs := make([]int64, 0, 5)
	for i := 0; i < 5; i++ {
		ev, err := l.AppendSignedEvent("proof-sess", "chat_cleared", map[string]any{"n": i}, priv)
		if err != nil {
			t.Fatal(err)
		}
		evs = append(evs, ev.ID)
	}
	for _, id := range evs {
		proof, err := l.TransparencyInclusionProofForEvent(id, "proof-sess")
		if err != nil {
			t.Fatalf("inclusion proof for %d: %v", id, err)
		}
		raw := make([][32]byte, 0, len(proof.Proof))
		for _, p := range proof.Proof {
			b, err := kcrypto.HexDecode(p)
			if err != nil || len(b) != 32 {
				t.Fatalf("bad proof hash: %v", err)
			}
			var h [32]byte
			copy(h[:], b)
			raw = append(raw, h)
		}
		if err := kcrypto.VerifyInclusion(proof.LeafHash, proof.LeafIndex, proof.TreeSize, raw, proof.Root); err != nil {
			t.Fatalf("verify inclusion for %d: %v", id, err)
		}
	}
	if _, err := l.TransparencyInclusionProofForEvent(999999, "proof-sess"); err == nil {
		t.Fatal("unknown event inclusion proof must fail")
	}

	// Consistency proof across a prefix of the durable log.
	cp, err := l.SignTransparencyCheckpoint(priv)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := l.AppendSignedEvent("proof-sess", "chat_cleared", map[string]any{"later": i}, priv); err != nil {
			t.Fatal(err)
		}
	}
	cons, err := l.TransparencyConsistencyProofFromSize(5, "")
	if err != nil {
		t.Fatalf("consistency proof: %v", err)
	}
	// Verify against the pre-extension checkpoint root and current root.
	if cons.OldSize != 5 || cons.NewSize != 8 || cons.OldRoot != cp.Root {
		t.Fatalf("unexpected consistency metadata: %+v (cp root %s)", cons, cp.Root)
	}
	if err := l.VerifyTransparencyAnchor(cp); err != nil {
		t.Fatalf("checkpoint anchor must verify after append-only growth: %v", err)
	}
	// A forged checkpoint claim over a different root/size must refuse.
	// Pick a replacement prefix that is guaranteed to differ (a random root
	// starts with "00" about 1/256 of the time, which previously made the
	// "forged" root identical and made this test flaky).
	forged := *cp
	repl := "00"
	if len(cp.Root) >= 2 && cp.Root[:2] == "00" {
		repl = "ff"
	}
	forged.Root = repl + cp.Root[2:]
	if forged.Root == cp.Root {
		t.Fatal("test setup failed to forge a different root")
	}
	if err := l.VerifyTransparencyAnchor(&forged); err == nil {
		t.Fatal("forged anchor root must refuse")
	}
	// Tampering a prefix leaf must break the anchored prefix.
	first := evs[0]
	if _, err := l.DB().Exec(`UPDATE transparency_leaves SET data_hex = 'tampered' WHERE event_id = ?`, first); err != nil {
		t.Fatal(err)
	}
	if err := l.VerifyTransparencyAnchor(cp); err == nil {
		t.Fatal("tampered prefix leaf must break anchor verification")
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
