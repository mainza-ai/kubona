package crypto

import (
	"crypto/ed25519"
	"crypto/mldsa"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestCrossLanguageVectors(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "contracts", "crypto-vectors.json"))
	if err != nil {
		t.Fatalf("read vectors: %v", err)
	}
	var vec struct {
		Keys struct {
			EdSeed string `json:"ed25519_seed"`
			EdPub  string `json:"ed25519_public"`
			MlSeed string `json:"mldsa_seed"`
			MlPub  string `json:"mldsa_public"`
		} `json:"keys"`
		Recipient struct {
			Kid    string `json:"kid"`
			XSeed  string `json:"x25519_seed"`
			MlSeed string `json:"mlkem_seed"`
		} `json:"recipient"`
		Signature struct {
			Domain         string             `json:"domain"`
			Kid            string             `json:"kid"`
			Payload        string             `json:"payload"`
			Envelope       *SignatureEnvelope `json:"envelope"`
			LegacySig      string             `json:"legacy_sig"`
			PythonEnvelope *SignatureEnvelope `json:"python_envelope"`
		} `json:"signature"`
		Envelope struct {
			Go     *Envelope `json:"go"`
			Python *Envelope `json:"python"`
		} `json:"envelope"`
		Checkpoint struct {
			Checkpoint *Checkpoint `json:"checkpoint"`
		} `json:"checkpoint"`
	}
	if err := json.Unmarshal(raw, &vec); err != nil {
		t.Fatal(err)
	}
	edPubBytes, err := B64Decode(vec.Keys.EdPub)
	if err != nil {
		t.Fatal(err)
	}
	edPub := ed25519.PublicKey(edPubBytes)
	mlPubBytes, err := B64Decode(vec.Keys.MlPub)
	if err != nil {
		t.Fatal(err)
	}
	mlPub, err := mldsa.NewPublicKey(mldsa.MLDSA65(), mlPubBytes)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte(vec.Signature.Payload)
	if err := VerifyDual(vec.Signature.Envelope, payload, edPub, mlPub); err != nil {
		t.Fatalf("Go signature in vector: %v", err)
	}
	if vec.Signature.PythonEnvelope != nil {
		if err := VerifyDual(vec.Signature.PythonEnvelope, payload, edPub, mlPub); err != nil {
			t.Fatalf("Python signature in vector: %v", err)
		}
	}
	legacy, _ := B64Decode(vec.Signature.LegacySig)
	if err := VerifyLegacyEd25519(edPub, []byte("legacy-payload"), legacy); err != nil {
		t.Fatalf("legacy vector: %v", err)
	}
	xSeed, _ := B64Decode(vec.Recipient.XSeed)
	mlSeed, _ := B64Decode(vec.Recipient.MlSeed)
	rk, err := ParseRecipientKey(vec.Recipient.Kid, xSeed, mlSeed)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := OpenEnvelope(vec.Envelope.Go, rk); err != nil || string(got) != "cross-language secret" {
		t.Fatalf("open Go envelope: %q %v", got, err)
	}
	if vec.Envelope.Python != nil {
		if got, err := OpenEnvelope(vec.Envelope.Python, rk); err != nil || string(got) != "python secret" {
			t.Fatalf("open Python envelope: %q %v", got, err)
		}
	}
	if err := VerifyCheckpoint(vec.Checkpoint.Checkpoint, edPub, mlPub); err != nil {
		t.Fatalf("checkpoint vector: %v", err)
	}
}
