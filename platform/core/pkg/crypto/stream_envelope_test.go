package crypto

import (
	"bytes"
	"crypto/rand"
	"io"
	"testing"
)

func TestStreamEnvelopeRoundTripChunkedAndTamper(t *testing.T) {
	a, err := GenerateRecipientKey("backup-a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := GenerateRecipientKey("backup-b")
	if err != nil {
		t.Fatal(err)
	}
	plain := make([]byte, 2*1024*1024+123) // > default chunk size when overridden below? uses 4MiB default; set larger below
	// Use ~9 MiB to exercise 3 chunks at default 4 MiB chunk size.
	plain = make([]byte, 9*1024*1024+77)
	if _, err := rand.Read(plain); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := SealEnvelopeStream(bytes.NewReader(plain), int64(len(plain)), &buf, map[string]string{"purpose": "backup"}, []RecipientPublic{a.Public(), b.Public()}); err != nil {
		t.Fatal(err)
	}
	for _, rk := range []*RecipientKey{a, b} {
		var out bytes.Buffer
		if err := OpenEnvelopeStream(bytes.NewReader(buf.Bytes()), rk, &out); err != nil {
			t.Fatalf("open %s: %v", rk.Kid, err)
		}
		if !bytes.Equal(out.Bytes(), plain) {
			t.Fatalf("plaintext mismatch for %s: got %d want %d", rk.Kid, out.Len(), len(plain))
		}
	}
	// Empty payload roundtrip.
	var empty bytes.Buffer
	if err := SealEnvelopeStream(bytes.NewReader(nil), 0, &empty, nil, []RecipientPublic{a.Public()}); err != nil {
		t.Fatal(err)
	}
	var eout bytes.Buffer
	if err := OpenEnvelopeStream(&empty, a, &eout); err != nil || eout.Len() != 0 {
		t.Fatalf("empty stream: out=%d err=%v", eout.Len(), err)
	}
	// Wrong recipient key refuses.
	evil, _ := GenerateRecipientKey("backup-a")
	var sink bytes.Buffer
	if err := OpenEnvelopeStream(bytes.NewReader(buf.Bytes()), evil, &sink); err == nil {
		t.Fatal("wrong recipient key must refuse")
	}
	// Tampered header and ciphertext chunk refuse.
	raw := buf.Bytes()
	bad := append([]byte{}, raw...)
	bad[len(StreamMagic)+4+10] ^= 0xFF
	if err := OpenEnvelopeStream(bytes.NewReader(bad), a, io.Discard); err == nil {
		t.Fatal("tampered header must refuse")
	}
	// Truncate last byte(s) -> refuse.
	truncated := raw[:len(raw)-3]
	if err := OpenEnvelopeStream(bytes.NewReader(truncated), a, io.Discard); err == nil {
		t.Fatal("truncated stream must refuse")
	}
	// Trailing byte -> refuse.
	trailing := append(append([]byte{}, raw...), 0x00)
	if err := OpenEnvelopeStream(bytes.NewReader(trailing), a, io.Discard); err == nil {
		t.Fatal("trailing data must refuse")
	}
}
