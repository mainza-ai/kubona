package crypto

import (
	"bytes"
	"testing"
)

func benchRecipient(b *testing.B) (RecipientKey, RecipientPublic) {
	b.Helper()
	key, err := GenerateRecipientKey("bench-recipient")
	if err != nil {
		b.Fatal(err)
	}
	return *key, key.Public()
}

func BenchmarkSealOpenEnvelope(b *testing.B) {
	recipient, pub := benchRecipient(b)
	payload := bytes.Repeat([]byte("kubona-benchmark-payload-"), 256)
	aad := map[string]string{"purpose": "benchmark", "kid": pub.Kid}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		env, err := SealEnvelope(payload, aad, []RecipientPublic{pub})
		if err != nil {
			b.Fatal(err)
		}
		plain, err := OpenEnvelope(env, &recipient)
		if err != nil || !bytes.Equal(plain, payload) {
			b.Fatalf("open failed: %v", err)
		}
	}
}

func BenchmarkStreamEnvelopeSealOpen(b *testing.B) {
	recipient, pub := benchRecipient(b)
	payload := bytes.Repeat([]byte("kubona-stream-benchmark-payload-"), 256*1024) // ~9 MiB
	aad := map[string]string{"purpose": "benchmark"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var sealed bytes.Buffer
		if err := SealEnvelopeStream(bytes.NewReader(payload), int64(len(payload)), &sealed, aad, []RecipientPublic{pub}); err != nil {
			b.Fatal(err)
		}
		var plain bytes.Buffer
		if err := OpenEnvelopeStream(bytes.NewReader(sealed.Bytes()), &recipient, &plain); err != nil {
			b.Fatal(err)
		}
		if plain.Len() != len(payload) {
			b.Fatalf("size mismatch %d != %d", plain.Len(), len(payload))
		}
	}
}

func BenchmarkSignVerifyDual(b *testing.B) {
	edPub, edPriv, err := GenerateEd25519Key()
	if err != nil {
		b.Fatal(err)
	}
	mlPriv, mlPub, err := GenerateMLDSA65Key()
	if err != nil {
		b.Fatal(err)
	}
	mlPubRaw := mlPub.Bytes()
	payload := bytes.Repeat([]byte("kubona-dual-sign-benchmark-"), 64)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		env, err := SignDual("kubona:benchmark:v1", payload, "bench", edPriv, mlPriv)
		if err != nil {
			b.Fatal(err)
		}
		if err := VerifyDualEnvelopeRaw(env, payload, edPub, mlPubRaw); err != nil {
			b.Fatal(err)
		}
	}
}
