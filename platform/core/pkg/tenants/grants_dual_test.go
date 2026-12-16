package tenants

import (
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func TestGrantDualSignatureIssueCheckAndRevoke(t *testing.T) {
	m, cleanup, ownerPriv, ownerPubHex := setupGrantLabs(t)
	defer cleanup()
	expiry := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	scopes := []string{ReadScope}
	canonical := GrantCanonicalPayload("lab-owner", "lab-guest", scopes, expiry)
	edSig, err := kcrypto.SignEd25519(ownerPriv, canonical)
	if err != nil {
		t.Fatal(err)
	}
	mlPriv, err := kcrypto.DeriveMLDSA65FromEd25519Seed(ownerPriv.Seed())
	if err != nil {
		t.Fatal(err)
	}
	mlPubHex := hex.EncodeToString(mlPriv.PublicKey().Bytes())
	kid := "ed25519:" + ownerPubHex[:16]
	env, err := kcrypto.SignDual(grantDualDomain(mlPubHex), canonical, kid, ownerPriv, mlPriv)
	if err != nil {
		t.Fatal(err)
	}
	dual := GrantDual{
		Alg: []string{kcrypto.AlgEd25519, kcrypto.AlgMLDSA65},
		Kid: kid, MLDSAPubkeyHex: mlPubHex, DualSignature: env,
	}
	g, err := m.IssueGrant("lab-owner", "lab-guest", scopes, expiry, ownerPubHex, hex.EncodeToString(edSig), dual)
	if err != nil {
		t.Fatalf("issue dual grant: %v", err)
	}
	got, err := m.GetGrant(g.GrantID)
	if err != nil || got.MLDSAPubkeyHex != mlPubHex || got.DualSignature == nil {
		t.Fatalf("dual grant fields missing: %+v err=%v", got, err)
	}
	if err := m.CheckGrant("lab-owner", "lab-guest", "", ReadScope); err != nil {
		t.Fatalf("dual grant must authorize: %v", err)
	}
	// Tampering stored dual proof must fail live check (fail closed).
	var orig string
	if err := m.ledger.DB().QueryRow(`SELECT dual_signature_json FROM tenant_grants WHERE grant_id = ?`, g.GrantID).Scan(&orig); err != nil {
		t.Fatal(err)
	}
	var envMap map[string]any
	_ = json.Unmarshal([]byte(orig), &envMap)
	envMap["kid"] = "tampered"
	badRaw, _ := json.Marshal(envMap)
	if _, err := m.ledger.DB().Exec(`UPDATE tenant_grants SET dual_signature_json = ? WHERE grant_id = ?`, string(badRaw), g.GrantID); err != nil {
		t.Fatal(err)
	}
	if err := m.CheckGrant("lab-owner", "lab-guest", "", ReadScope); err == nil {
		t.Fatal("tampered stored dual grant must refuse")
	}
	// Restore and revoke with dual signature.
	if _, err := m.ledger.DB().Exec(`UPDATE tenant_grants SET dual_signature_json = ? WHERE grant_id = ?`, orig, g.GrantID); err != nil {
		t.Fatal(err)
	}
	revokeCanonical := RevokeCanonicalPayload(g.GrantID, "drill")
	revSig, _ := kcrypto.SignEd25519(ownerPriv, revokeCanonical)
	revEnv, err := kcrypto.SignDual(grantDualDomain(mlPubHex), revokeCanonical, kid, ownerPriv, mlPriv)
	if err != nil {
		t.Fatal(err)
	}
	revDual := GrantDual{Alg: dual.Alg, Kid: kid, MLDSAPubkeyHex: mlPubHex, DualSignature: revEnv}
	if err := m.RevokeGrant("lab-owner", g.GrantID, "drill", ownerPubHex, hex.EncodeToString(revSig), revDual); err != nil {
		t.Fatalf("revoke dual grant: %v", err)
	}
	if err := m.CheckGrant("lab-owner", "lab-guest", "", ReadScope); err == nil {
		t.Fatal("revoked grant must refuse")
	}
	// Incomplete dual metadata refuses at issue.
	inc := GrantDual{Kid: kid}
	if _, err := m.IssueGrant("lab-owner", "lab-guest", scopes, expiry, ownerPubHex, hex.EncodeToString(edSig), inc); err == nil {
		t.Fatal("incomplete dual grant metadata must refuse")
	}
}
