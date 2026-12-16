package api

import (
	"encoding/hex"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func TestObligationCloseDualVerification(t *testing.T) {
	edPub, edPriv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	mlPriv, err := kcrypto.DeriveMLDSA65FromEd25519Seed(edPriv.Seed())
	if err != nil {
		t.Fatal(err)
	}
	mlPubHex := hex.EncodeToString(mlPriv.PublicKey().Bytes())
	const id = "ob_dual"
	canonical := obligationCloseCanonical(id)
	sig, _ := kcrypto.SignEd25519(edPriv, canonical)
	kid := "ed25519:" + hex.EncodeToString(edPub)[:16]
	env, err := kcrypto.SignDual(obligationCloseDualDomain(mlPubHex), canonical, kid, edPriv, mlPriv)
	if err != nil {
		t.Fatal(err)
	}
	alg := []string{kcrypto.AlgEd25519, kcrypto.AlgMLDSA65}
	ownerHex := hex.EncodeToString(edPub)
	sigHex := hex.EncodeToString(sig)
	if !verifyObligationCloseProof(ownerHex, id, sigHex, alg, kid, mlPubHex, env) {
		t.Fatal("valid dual obligation close must verify")
	}
	if !verifyObligationCloseProof(ownerHex, id, sigHex, nil, "", "", nil) {
		t.Fatal("legacy Ed25519 obligation close must verify")
	}
	// Tampered dual signature/kid and incomplete metadata refuse.
	badEnv := *env
	badEnv.Kid = "other"
	if verifyObligationCloseProof(ownerHex, id, sigHex, alg, kid, mlPubHex, &badEnv) {
		t.Fatal("tampered dual obligation close must refuse")
	}
	if verifyObligationCloseProof(ownerHex, id, sigHex, alg, kid, "", env) {
		t.Fatal("incomplete dual obligation close metadata must refuse")
	}
	if verifyObligationCloseProof(ownerHex, id+"x", sigHex, nil, "", "", nil) {
		t.Fatal("wrong obligation id must refuse")
	}
}
