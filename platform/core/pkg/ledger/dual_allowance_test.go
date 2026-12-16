package ledger

import (
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func TestRunAllowanceDualSignatureVerification(t *testing.T) {
	edPub, edPriv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	mlPriv, err := kcrypto.DeriveMLDSA65FromEd25519Seed(edPriv.Seed())
	if err != nil {
		t.Fatal(err)
	}
	mlPubHex := hex.EncodeToString(mlPriv.PublicKey().Bytes())
	expires := time.Now().Add(time.Hour).UTC()
	scope := AllowanceScope{
		TenantID: "lab-a", SessionID: "sess-a", Backend: "ibm_fez",
		JobTypes: []string{"circuit_run"}, MaxPerJobMicroUSD: 1_000_000,
		MaxTotalMicroUSD: 2_000_000, MaxJobs: 2, ShotsCap: 100,
		ExpiresAt: expires.Format(time.RFC3339), Nonce: "dual-nonce",
	}
	canonical, err := scope.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	env, err := kcrypto.SignDual(RunAllowanceDualDomain(mlPubHex), canonical, "kid-1", edPriv, mlPriv)
	if err != nil {
		t.Fatal(err)
	}
	rawEnv, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	a := &RunAllowance{
		Kid: "kid-1", MLDSAPubkeyHex: mlPubHex, DualSignatureJSON: string(rawEnv),
	}
	if err := a.VerifyDual(canonical, edPub); err != nil {
		t.Fatalf("valid dual allowance must verify: %v", err)
	}
	// Legacy allowance with no dual fields remains valid.
	legacy := &RunAllowance{}
	if err := legacy.VerifyDual(canonical, edPub); err != nil {
		t.Fatalf("legacy allowance without dual fields must pass: %v", err)
	}
	// Wrong domain and tampered envelope refuse.
	badDomain := env
	badDomain.Domain = RunAllowanceDualDomain("00" + mlPubHex[2:])
	rawBad, _ := json.Marshal(badDomain)
	aBad := &RunAllowance{Kid: "kid-1", MLDSAPubkeyHex: mlPubHex, DualSignatureJSON: string(rawBad)}
	if err := aBad.VerifyDual(canonical, edPub); err == nil {
		t.Fatal("wrong dual domain must refuse")
	}
	tampered := *env
	tampered.Kid = "other-kid"
	rawTampered, _ := json.Marshal(tampered)
	aTampered := &RunAllowance{Kid: "kid-1", MLDSAPubkeyHex: mlPubHex, DualSignatureJSON: string(rawTampered)}
	if err := aTampered.VerifyDual(canonical, edPub); err == nil {
		t.Fatal("kid mismatch/tampered dual envelope must refuse")
	}
	// Incomplete dual metadata refuses.
	incomplete := &RunAllowance{Kid: "kid-1"}
	if err := incomplete.VerifyDual(canonical, edPub); err == nil {
		t.Fatal("incomplete dual metadata must refuse")
	}
	// Roundtrip through the database keeps the dual fields.
	l := mustOpenObligationLedger(t)
	stored, err := l.MintRunAllowance(RunAllowance{
		ID: "ra-dual-1", TenantID: "lab-a", SessionID: "sess-a", Nonce: "dual-nonce",
		SignerPubkeyHex: hex.EncodeToString(edPub), SignatureHex: "00",
		ScopeDigest: "sha256:test", Backends: []string{"ibm_fez"}, JobTypes: []string{"circuit_run"},
		MaxPerJobMicroUSD: 1_000_000, MaxTotalMicroUSD: 2_000_000, MaxJobs: 2, ShotsCap: 100,
		ExpiresAt: expires, Kid: a.Kid, MLDSAPubkeyHex: a.MLDSAPubkeyHex, DualSignatureJSON: a.DualSignatureJSON,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := l.GetRunAllowance(stored.ID)
	if err != nil || got == nil || got.Kid != "kid-1" || got.MLDSAPubkeyHex != mlPubHex || got.DualSignatureJSON == "" {
		t.Fatalf("dual fields did not persist: %+v err=%v", got, err)
	}
}
