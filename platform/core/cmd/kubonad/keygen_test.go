package main

import (
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"testing"
)

func TestGenerateKeySeedIsUsable(t *testing.T) {
	seed, err := generateKeySeed()
	if err != nil {
		t.Fatal(err)
	}
	if len(seed) != kcrypto.Ed25519SeedSize {
		t.Fatalf("seed must be %d bytes, got %d", kcrypto.Ed25519SeedSize, len(seed))
	}
	priv := kcrypto.NewEd25519PrivateKeyFromSeed(seed)
	if len(priv) != kcrypto.Ed25519PrivateKeySize {
		t.Fatalf("private key must be %d bytes, got %d", kcrypto.Ed25519PrivateKeySize, len(priv))
	}
	pub, ok := priv.Public().(kcrypto.Ed25519PublicKey)
	if !ok || len(pub) != kcrypto.Ed25519PublicKeySize {
		t.Fatal("public key derivation failed")
	}
}

func TestRunKeygenRejectsUnknownKind(t *testing.T) {
	if code := runKeygen([]string{"--kind", "nope"}); code != 2 {
		t.Fatalf("unknown kind must be a usage error, got %d", code)
	}
}
