package mandates

import (
	"encoding/json"
	"errors"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDualSpendMandateSignVerifyAndTamper(t *testing.T) {
	pub, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	jobHash, _ := ComputeJobHash("vqe", map[string]any{"molecule": "H2"})
	dual, err := SignMandateDual(priv, "lab-dual", jobHash, 25.0, time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(dual.Alg) != 2 || dual.Kid == "" || dual.MLDSAPubkeyHex == "" || dual.DualSignature == nil {
		t.Fatalf("dual metadata incomplete: %+v", dual)
	}
	if err := dual.Verify("lab-dual", jobHash, 10.0); err != nil {
		t.Fatalf("valid dual mandate refused: %v", err)
	}
	if dual.Mandate.PublicKeyHex != hexBytes(pub) {
		t.Fatalf("public key mismatch")
	}
	// Tamper ML-DSA signature: refused.
	bad := *dual
	sigCopy := *dual.DualSignature
	sigs := map[string]string{}
	for k, v := range sigCopy.Sigs {
		sigs[k] = v
	}
	sigs["ML-DSA-65"] = "AAAA"
	sigCopy.Sigs = sigs
	bad.DualSignature = &sigCopy
	if err := bad.Verify("lab-dual", jobHash, 10.0); err == nil {
		t.Fatal("tampered dual signature must refuse")
	}
	// Swap in attacker ML-DSA public key: domain binding must reject.
	_, attackerPriv, _ := kcrypto.GenerateEd25519Key()
	attackerDual, _ := SignMandateDual(attackerPriv, "lab-dual", jobHash, 25.0, time.Now().UTC().Add(time.Hour))
	swap := *dual
	swap.MLDSAPubkeyHex = attackerDual.MLDSAPubkeyHex
	swap.DualSignature = attackerDual.DualSignature
	if err := swap.Verify("lab-dual", jobHash, 10.0); err == nil {
		t.Fatal("swapped ML-DSA component must be rejected by domain binding")
	}
}

func TestHybridSpendMandateV2RoundTripAndFailures(t *testing.T) {
	recipient, err := GenerateHybridRecipientKeypair()
	if err != nil {
		t.Fatal(err)
	}
	other, _ := GenerateHybridRecipientKeypair()
	_, priv, _ := kcrypto.GenerateEd25519Key()
	jobHash, _ := ComputeJobHash("qec", map[string]any{"code": "d5"})
	dual, err := SignMandateDual(priv, "lab-v2", jobHash, 12.5, time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := SealMandateV2(recipient.Public(), dual)
	if err != nil {
		t.Fatal(err)
	}
	if sealed.V != HybridSpendMandateV2 || sealed.Type != HybridSpendMandateType || sealed.Kid != recipient.Kid() || sealed.Envelope == nil {
		t.Fatalf("v2 envelope metadata incomplete: %+v", sealed)
	}
	if sealed.Envelope.Kid != recipient.Kid() || sealed.Envelope.KEM != "X25519+ML-KEM-768" || sealed.Envelope.KDF != "HKDF-SHA384" {
		t.Fatalf("v2 envelope algorithm metadata wrong: %+v", sealed.Envelope)
	}
	opened, err := recipient.OpenMandateV2(sealed, "lab-v2", jobHash, 5.0)
	if err != nil || opened.Mandate.MaxBudgetUSD != 12.5 {
		t.Fatalf("v2 open/verify failed: %+v err=%v", opened, err)
	}
	// Wrong recipient (kid/fingerprint) refuses.
	if _, err := other.OpenMandateV2(sealed, "lab-v2", jobHash, 5.0); err == nil {
		t.Fatal("wrong recipient must refuse")
	}
	// Tampered ciphertext refuses.
	tampered := *sealed
	envCopy := *sealed.Envelope
	envCopy.Ciphertext = "AAAA" + envCopy.Ciphertext[4:]
	tampered.Envelope = &envCopy
	if _, err := recipient.OpenMandateV2(&tampered, "lab-v2", jobHash, 5.0); err == nil {
		t.Fatal("tampered envelope ciphertext must refuse")
	}
	// Wrong expected job refuses.
	if _, err := recipient.OpenMandateV2(sealed, "lab-v2", "other-job", 5.0); !errors.Is(err, ErrJobHashMismatch) {
		t.Fatalf("expected ErrJobHashMismatch, got %v", err)
	}
	// Legacy v0 envelope is refused by v2 opener (caller uses legacy path).
	legacy := recipient.Legacy()
	v0, _ := EncapsulateMandate(legacy.EncapsulationKey, &dual.Mandate)
	if _, err := recipient.OpenMandateV2(v0, "lab-v2", jobHash, 5.0); err == nil {
		t.Fatal("v0 envelope must be refused by v2 opener")
	}
}

func TestLegacyMLKEMSeedMigratesToHybridPreservingV0Decrypt(t *testing.T) {
	legacyPair, err := GenerateRecipientKeypair()
	if err != nil {
		t.Fatal(err)
	}
	seed := legacyPair.MarshalSeed()
	hybrid, err := ParseHybridRecipientKeypair(seed)
	if err != nil {
		t.Fatal(err)
	}
	// Deterministic migration: same seed yields same hybrid kid/components.
	hybrid2, _ := ParseHybridRecipientKeypair(seed)
	if hybrid.Kid() != hybrid2.Kid() || hybrid.Fingerprint() != hybrid2.Fingerprint() {
		t.Fatal("legacy seed migration must be deterministic")
	}
	// Old v0 envelope encrypted to the legacy ML-KEM key still decrypts via Legacy().
	_, priv, _ := kcrypto.GenerateEd25519Key()
	jobHash, _ := ComputeJobHash("legacy", map[string]any{"v": 0})
	mandate, _ := SignMandate(priv, "lab-legacy", jobHash, 5.0, time.Now().UTC().Add(time.Hour))
	v0, err := EncapsulateMandate(legacyPair.EncapsulationKey, mandate)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := hybrid.Legacy().DecapsulateAndVerify(v0, "lab-legacy", jobHash, 1.0)
	if err != nil || verified.TenantID != "lab-legacy" {
		t.Fatalf("migrated hybrid key must retain v0 decryptability: %v", err)
	}
	// Round-trip hybrid seed serialization is stable.
	parsed, err := ParseHybridRecipientKeypair(hybrid.MarshalSeed())
	if err != nil || parsed.Kid() != hybrid.Kid() {
		t.Fatalf("hybrid seed roundtrip failed: %v", err)
	}
}

func hexBytes(b []byte) string {
	const hexdigits = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, x := range b {
		out[i*2] = hexdigits[x>>4]
		out[i*2+1] = hexdigits[x&0x0f]
	}
	return string(out)
}

func TestHybridSpendMandateV2VerifiesPythonCrossLanguageFixture(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "pqc_v2_python.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		Hybrid        HybridSpendMandate `json:"hybrid"`
		X25519SeedHex string             `json:"x25519_seed_hex"`
		MLKEMSeedHex  string             `json:"mlkem_seed_hex"`
		RecipientKid  string             `json:"recipient_kid"`
	}
	if err := json.Unmarshal(raw, &fx); err != nil {
		t.Fatal(err)
	}
	xseed, err := kcrypto.HexDecode(fx.X25519SeedHex)
	if err != nil {
		t.Fatal(err)
	}
	mlseed, err := kcrypto.HexDecode(fx.MLKEMSeedHex)
	if err != nil {
		t.Fatal(err)
	}
	key, err := kcrypto.ParseRecipientKey(fx.RecipientKid, xseed, mlseed)
	if err != nil {
		t.Fatal(err)
	}
	recipient, err := NewHybridRecipientFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dual, err := recipient.OpenMandateV2(&fx.Hybrid, "lab-py", "job-py-v2", 5.0)
	if err != nil {
		t.Fatalf("python-signed v2 hybrid mandate must verify in Go: %v", err)
	}
	if dual.Mandate.TenantID != "lab-py" || dual.Mandate.MaxBudgetUSD != 20.0 || dual.Kid == "" {
		t.Fatalf("unexpected verified mandate: %+v", dual)
	}
}
