package crypto

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestHybridEnvelopeRoundTripAndTamper(t *testing.T) {
	alice, err := GenerateRecipientKey("alice-1")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := GenerateRecipientKey("bob-1")
	if err != nil {
		t.Fatal(err)
	}
	aad := map[string]string{"tenant": "lab-a", "bundle_id": "exp_1", "purpose": "experiment-bundle"}
	env, err := SealEnvelope([]byte("secret payload"), aad, []RecipientPublic{alice.Public(), bob.Public()})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []*RecipientKey{alice, bob} {
		got, err := OpenEnvelope(env, r)
		if err != nil || string(got) != "secret payload" {
			t.Fatalf("open for %s: %q %v", r.Kid, got, err)
		}
	}
	// Wrong recipient kid refuses.
	if _, err := OpenEnvelope(env, &RecipientKey{Kid: "mallory", X25519: alice.X25519, MLKEM: alice.MLKEM}); err == nil {
		t.Fatal("wrong kid must refuse")
	}
	// Tamper ciphertext, AAD, and header.
	for name, mutate := range map[string]func(e *Envelope){
		"ciphertext": func(e *Envelope) {
			b, _ := B64Decode(e.Ciphertext)
			b[0] ^= 0x80
			e.Ciphertext = B64(b)
		},
		"aad":   func(e *Envelope) { e.AAD["tenant"] = "lab-b" },
		"suite": func(e *Envelope) { e.Suite = SuiteHybridV1 + "-downgrade" },
	} {
		cp := *env
		cp.AAD = map[string]string{}
		for k, v := range env.AAD {
			cp.AAD[k] = v
		}
		cp.Recipients = append([]EnvelopeRecipient{}, env.Recipients...)
		mutate(&cp)
		if _, err := OpenEnvelope(&cp, alice); err == nil {
			t.Fatalf("tampered %s must refuse", name)
		}
	}
	// Unknown version refuses.
	cp := *env
	cp.V = 2
	if _, err := OpenEnvelope(&cp, alice); err == nil {
		t.Fatal("unknown envelope version must refuse")
	}
}

func TestDualSignatureAndLegacy(t *testing.T) {
	edPub, edPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	mlPriv, mlPub, err := GenerateMLDSA65Key()
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"run_id":"run-1"}`)
	env, err := SignDual("kubona:run-manifest:v1", payload, "rev-1", edPriv, mlPriv)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyDual(env, payload, edPub, mlPub); err != nil {
		t.Fatalf("dual verify: %v", err)
	}
	// Both signatures are required.
	onlyEd := *env
	onlyEd.Alg = []string{AlgEd25519}
	onlyEd.Sigs = map[string]string{AlgEd25519: env.Sigs[AlgEd25519]}
	if err := VerifyDual(&onlyEd, payload, edPub, mlPub); err == nil {
		t.Fatal("Ed25519-only new envelope must refuse")
	}
	// Tampered payload refuses.
	if err := VerifyDual(env, []byte(`{"run_id":"run-2"}`), edPub, mlPub); err == nil {
		t.Fatal("tampered payload must refuse")
	}
	// Wrong ML-DSA key refuses.
	_, otherML, _ := GenerateMLDSA65Key()
	if err := VerifyDual(env, payload, edPub, otherML); err == nil {
		t.Fatal("wrong ML-DSA key must refuse")
	}
	// Legacy Ed25519 verification remains available with explicit caller check.
	legacySig := ed25519.Sign(edPriv, payload)
	if err := VerifyLegacyEd25519(edPub, payload, legacySig); err != nil {
		t.Fatalf("legacy verify: %v", err)
	}
}

func TestEnvelopeSigned(t *testing.T) {
	rcpt, err := GenerateRecipientKey("r1")
	if err != nil {
		t.Fatal(err)
	}
	edPub, edPriv, _ := ed25519.GenerateKey(rand.Reader)
	mlPriv, mlPub, _ := GenerateMLDSA65Key()
	env, err := SealEnvelopeWithSignature([]byte("hi"), map[string]string{"tenant": "lab"}, []RecipientPublic{rcpt.Public()}, "sender-1", edPriv, mlPriv)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyEnvelopeSignature(env, edPub, mlPub); err != nil {
		t.Fatalf("envelope sig: %v", err)
	}
	env.AAD["tenant"] = "lab-x"
	if err := VerifyEnvelopeSignature(env, edPub, mlPub); err == nil {
		t.Fatal("tampered envelope signature must refuse")
	}
}

func TestMerkleInclusionConsistencyAndCheckpoint(t *testing.T) {
	var log TransparencyLog
	for i := 0; i < 9; i++ {
		log.Append([]byte{byte(i)})
	}
	root := log.Root()
	for _, idx := range []int{0, 3, 8} {
		proof, err := log.InclusionProof(idx)
		if err != nil {
			t.Fatal(err)
		}
		if err := VerifyInclusion(log.Hex[idx], idx, len(log.Leaves), proof, root); err != nil {
			t.Fatalf("inclusion %d: %v", idx, err)
		}
		// Wrong leaf refuses.
		if err := VerifyInclusion(log.Hex[(idx+1)%len(log.Hex)], idx, len(log.Leaves), proof, root); err == nil {
			t.Fatalf("wrong leaf inclusion %d must refuse", idx)
		}
	}
	// Consistency across sizes.
	small := TransparencyLog{}
	for i := 0; i < 5; i++ {
		small.Append([]byte{byte(i)})
	}
	proof, err := log.ConsistencyProof(5)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyConsistency(5, small.Root(), 9, root, proof); err != nil {
		t.Fatalf("consistency: %v", err)
	}
	if err := VerifyConsistency(5, small.Root(), 9, root[:len(root)-1]+"0", proof); err == nil {
		if root[len(root)-1] != '0' {
			t.Fatal("tampered new root must refuse")
		}
	}
	// Signed checkpoint verifies and detects tamper.
	edPub, edPriv, _ := ed25519.GenerateKey(rand.Reader)
	mlPriv, mlPub, _ := GenerateMLDSA65Key()
	cp, err := log.SignCheckpoint("audit-1", edPriv, mlPriv)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyCheckpoint(cp, edPub, mlPub); err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	cp.Root = hex.EncodeToString(sha256.New().Sum(nil))
	if err := VerifyCheckpoint(cp, edPub, mlPub); err == nil {
		t.Fatal("tampered checkpoint must refuse")
	}
}

func TestKeyringRotationAndRevocation(t *testing.T) {
	kr := NewKeyring()
	if err := kr.Register(KeyRecord{Kid: "k1", Purpose: []string{"sign"}, Alg: []string{AlgEd25519, AlgMLDSA65}, Owner: "tenant:a", PublicKeys: map[string]string{"Ed25519": "aa"}}); err != nil {
		t.Fatal(err)
	}
	if err := kr.Register(KeyRecord{Kid: "k1", Purpose: []string{"sign"}, Alg: []string{AlgEd25519}}); err == nil {
		t.Fatal("duplicate kid must refuse")
	}
	if got, err := kr.ActiveFor("sign", AlgMLDSA65); err != nil || got.Kid != "k1" {
		t.Fatalf("active: %+v %v", got, err)
	}
	if err := kr.Rotate("k1", KeyRecord{Kid: "k2", Purpose: []string{"sign"}, Alg: []string{AlgEd25519, AlgMLDSA65}, Owner: "tenant:a", PublicKeys: map[string]string{"Ed25519": "bb"}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := kr.ActiveFor("sign", AlgMLDSA65); got.Kid != "k2" {
		t.Fatalf("rotated active kid = %q, want k2", got.Kid)
	}
	if kr.Keys["k1"].Status != "verify-only" {
		t.Fatalf("old key must be verify-only, got %q", kr.Keys["k1"].Status)
	}
	if err := kr.Revoke("k2"); err != nil {
		t.Fatal(err)
	}
	if _, err := kr.ActiveFor("sign", AlgMLDSA65); err == nil {
		t.Fatal("revoked key must not be active")
	}
}

func TestSealOpenAEADRoundTrip(t *testing.T) {
	key := RandomBytes(32)
	nonce, ct, err := SealAEAD(key, []byte("hello"), []byte("aad"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := OpenAEAD(key, nonce, ct, []byte("aad"))
	if err != nil || !bytes.Equal(got, []byte("hello")) {
		t.Fatalf("open: %q %v", got, err)
	}
	if _, err := OpenAEAD(key, nonce, ct, []byte("other")); err == nil {
		t.Fatal("AAD mismatch must refuse")
	}
}
