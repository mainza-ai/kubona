package grants

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func TestGrantDualEnvelopeMintVerifyAndAttenuate(t *testing.T) {
	privA, _, didA := testKeys(t)
	privB, _, didB := testKeys(t)
	_, _, didAgent := testKeys(t)
	rootWrapped, rootCID, err := MintGrant(privA, didB, "lab-a", "lab-b", "qpu/submit",
		[]string{ScopeQPUSubmit, ScopeRead}, 100.0, time.Hour)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if rootWrapped[0] != '{' {
		t.Fatalf("minted grant is not a dual envelope: %s", rootWrapped[:40])
	}
	var env GrantEnvelope
	if err := json.Unmarshal(rootWrapped, &env); err != nil {
		t.Fatalf("envelope JSON: %v", err)
	}
	if env.V != 1 || env.Type != GrantEnvelopeType || len(env.Alg) != 2 || env.Kid == "" ||
		env.Ed25519PubkeyHex == "" || env.MLDSAPubkeyHex == "" || env.DualSignature == nil {
		t.Fatalf("incomplete envelope: %+v", env)
	}
	roots := map[string]string{didA: "lab-a"}
	vg, err := VerifyChain([][]byte{rootWrapped}, VerifyOptions{TrustedRoots: roots, RequireDual: true})
	if err != nil || vg.RootCID != rootCID || vg.TargetTenant != "lab-b" {
		t.Fatalf("dual root verify: %+v (%v)", vg, err)
	}
	// Attenuation from a wrapped parent produces a wrapped child and verifies.
	childWrapped, leafCID, err := AttenuateGrant(rootWrapped, privB, didAgent,
		"qpu/submit", []string{ScopeQPUSubmit}, 25.0, 10*time.Minute)
	if err != nil {
		t.Fatalf("attenuate wrapped parent: %v", err)
	}
	vg, err = VerifyChain([][]byte{rootWrapped, childWrapped}, VerifyOptions{
		TrustedRoots: roots, RequiredScope: ScopeQPUSubmit, RequireDual: true,
	})
	if err != nil || vg.LeafCID != leafCID || vg.MaxBudgetUSD != 25.0 {
		t.Fatalf("dual chain verify: %+v (%v)", vg, err)
	}

	// Legacy raw UCAN envelopes remain readable by default but fail strict mode.
	rootRaw, _, err := unwrapGrantEnvelope(rootWrapped)
	if err != nil {
		t.Fatal(err)
	}
	childRaw, _, err := unwrapGrantEnvelope(childWrapped)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyChain([][]byte{rootRaw, childRaw}, VerifyOptions{TrustedRoots: roots}); err != nil {
		t.Fatalf("legacy raw chain must verify: %v", err)
	}
	if _, err := VerifyChain([][]byte{rootRaw}, VerifyOptions{TrustedRoots: roots, RequireDual: true}); err == nil ||
		!strings.Contains(err.Error(), "legacy Ed25519-only") {
		t.Fatalf("strict chain must refuse raw legacy grant: %v", err)
	}
}

func TestGrantDualEnvelopeTamperAndIncompleteRefuse(t *testing.T) {
	privA, _, didA := testKeys(t)
	_, _, didB := testKeys(t)
	roots := map[string]string{didA: "lab-a"}
	raw, _, err := MintGrant(privA, didB, "lab-a", "lab-b", "qpu/submit",
		[]string{ScopeQPUSubmit}, 100.0, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	mutate := func(fn func(*GrantEnvelope)) []byte {
		var env GrantEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatal(err)
		}
		fn(&env)
		out, err := json.Marshal(env)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	// Tampered ML-DSA signature bytes.
	badSig := mutate(func(e *GrantEnvelope) {
		s := map[string]string{}
		for k, v := range e.DualSignature.Sigs {
			s[k] = v
		}
		s[kcrypto.AlgMLDSA65] = "AAAA" + s[kcrypto.AlgMLDSA65]
		e.DualSignature.Sigs = s
	})
	if _, err := VerifyChain([][]byte{badSig}, VerifyOptions{TrustedRoots: roots}); err == nil {
		t.Fatal("tampered dual signature must refuse")
	}
	// Tampered Ed25519 pubkey no longer matches issuer DID.
	_, otherPubHex, _ := testKeys(t)
	badEdPub := mutate(func(e *GrantEnvelope) { e.Ed25519PubkeyHex = otherPubHex })
	if _, err := VerifyChain([][]byte{badEdPub}, VerifyOptions{TrustedRoots: roots}); err == nil ||
		!strings.Contains(err.Error(), "issuer DID") {
		t.Fatalf("swapped Ed25519 key must refuse: %v", err)
	}
	// Tampered ML-DSA pubkey breaks domain binding/signature.
	badMLPub := mutate(func(e *GrantEnvelope) { e.MLDSAPubkeyHex = strings.Repeat("a", 64) })
	if _, err := VerifyChain([][]byte{badMLPub}, VerifyOptions{TrustedRoots: roots}); err == nil {
		t.Fatal("swapped ML-DSA key must refuse")
	}
	// Tampered sealed UCAN bytes fail dual signature even if envelope JSON valid.
	badSealed := mutate(func(e *GrantEnvelope) {
		rawSealed, _ := base64.StdEncoding.DecodeString(e.Sealed)
		rawSealed[len(rawSealed)-1] ^= 0xff
		e.Sealed = base64.StdEncoding.EncodeToString(rawSealed)
	})
	if _, err := VerifyChain([][]byte{badSealed}, VerifyOptions{TrustedRoots: roots}); err == nil {
		t.Fatal("tampered sealed UCAN must refuse")
	}
	// Missing dual fields refuse.
	for _, fn := range []func(*GrantEnvelope){
		func(e *GrantEnvelope) { e.DualSignature = nil },
		func(e *GrantEnvelope) { e.Kid = "" },
		func(e *GrantEnvelope) { e.Alg = []string{kcrypto.AlgEd25519} },
		func(e *GrantEnvelope) { e.Sealed = "" },
	} {
		bad := mutate(fn)
		if _, err := VerifyChain([][]byte{bad}, VerifyOptions{TrustedRoots: roots}); err == nil {
			t.Fatalf("incomplete envelope must refuse: %s", bad)
		}
	}
	// Malformed wrapper JSON refuses explicitly (never falls back to raw).
	if _, err := VerifyChain([][]byte{[]byte(`{"v":1,"type":"kubona.ucan-grant"`)}, VerifyOptions{TrustedRoots: roots}); err == nil {
		t.Fatal("malformed envelope JSON must refuse")
	}
}
