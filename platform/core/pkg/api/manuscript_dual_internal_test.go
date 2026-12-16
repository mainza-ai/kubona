package api

import (
	"encoding/hex"
	"encoding/json"
	"testing"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func TestManuscriptSignoffDualVerification(t *testing.T) {
	edPub, edPriv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	mlPriv, err := kcrypto.DeriveMLDSA65FromEd25519Seed(edPriv.Seed())
	if err != nil {
		t.Fatal(err)
	}
	mlPubHex := hex.EncodeToString(mlPriv.PublicKey().Bytes())
	const sid, mid = "sess-dual-ms", "ms_dual"
	const hash, expiry = "content-hash-dual", "2030-01-01T00:00:00Z"
	canonical := canonicalManuscriptSignoffPayload(sid, mid, hash, expiry)
	kid := "ed25519:" + hex.EncodeToString(edPub)[:16]
	env, err := kcrypto.SignDual(manuscriptSignoffDualDomain(mlPubHex), canonical, kid, edPriv, mlPriv)
	if err != nil {
		t.Fatal(err)
	}
	rawEnv, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	edSig, _ := kcrypto.SignEd25519(edPriv, canonical)
	ms := &ledger.Manuscript{
		ID: mid,
		Signoff: &ledger.ManuscriptSignoff{
			SignerPubKey:      hex.EncodeToString(edPub),
			Signature:         hex.EncodeToString(edSig),
			ContentHash:       hash,
			Expiry:            expiry,
			Kid:               kid,
			MLDSAPubkeyHex:    mlPubHex,
			DualSignatureJSON: string(rawEnv),
		},
	}
	if !verifyManuscriptSignoffSignature(sid, ms) {
		t.Fatal("valid dual manuscript signoff must verify")
	}
	// Legacy Ed25519-only signoff remains valid.
	legacy := *ms
	legacy.Signoff = &ledger.ManuscriptSignoff{
		SignerPubKey: hex.EncodeToString(edPub), Signature: hex.EncodeToString(edSig),
		ContentHash: hash, Expiry: expiry,
	}
	if !verifyManuscriptSignoffSignature(sid, &legacy) {
		t.Fatal("legacy Ed25519 manuscript signoff must verify")
	}
	// Tampered dual envelope and incomplete metadata refuse.
	tampered := *ms
	badEnv := *env
	badEnv.Kid = "other-kid"
	rawBad, _ := json.Marshal(badEnv)
	tampered.Signoff = &ledger.ManuscriptSignoff{
		SignerPubKey: ms.Signoff.SignerPubKey, Signature: ms.Signoff.Signature,
		ContentHash: hash, Expiry: expiry,
		Kid: kid, MLDSAPubkeyHex: mlPubHex, DualSignatureJSON: string(rawBad),
	}
	if verifyManuscriptSignoffSignature(sid, &tampered) {
		t.Fatal("tampered dual manuscript signoff must refuse")
	}
	incomplete := *ms
	incomplete.Signoff = &ledger.ManuscriptSignoff{
		SignerPubKey: ms.Signoff.SignerPubKey, Signature: ms.Signoff.Signature,
		ContentHash: hash, Expiry: expiry, Kid: kid,
	}
	if verifyManuscriptSignoffSignature(sid, &incomplete) {
		t.Fatal("incomplete dual metadata must refuse")
	}
}
