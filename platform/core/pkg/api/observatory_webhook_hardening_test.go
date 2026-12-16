package api

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func TestAtlasWebhookJWKSPinning(t *testing.T) {
	pub, priv, err := kcrypto.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"id":"evt-1","type":"task.succeeded"}`)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	id := "wh-pin-test"
	msg := append([]byte(fmt.Sprintf("%s.%s.", id, ts)), body...)
	sigBytes, _ := kcrypto.SignEd25519(priv, msg)
	sig := base64.StdEncoding.EncodeToString(sigBytes)
	headers := http.Header{}
	headers.Set("webhook-id", id)
	headers.Set("webhook-timestamp", ts)
	headers.Set("webhook-signature", "v1a,"+sig)
	headers.Set("webhook-key-id", "k1")
	key := map[string]any{
		"kty": "OKP", "crv": "Ed25519", "use": "sig", "alg": "EdDSA", "kid": "k1",
		"x": base64.RawURLEncoding.EncodeToString(pub),
	}
	doc := map[string]any{"keys": []any{key}}
	if err := verifyAtlasWebhookSignature(doc, headers, body); err != nil {
		t.Fatalf("pinned valid webhook refused: %v", err)
	}
	// Encryption-use key must never verify a signature delivery.
	badUse := map[string]any{"keys": []any{map[string]any{
		"kty": "OKP", "crv": "Ed25519", "use": "enc", "alg": "EdDSA", "kid": "k1",
		"x": base64.RawURLEncoding.EncodeToString(pub),
	}}}
	if err := verifyAtlasWebhookSignature(badUse, headers, body); err == nil {
		t.Fatal("non-signature JWKS key must refuse")
	}
	// Kid mismatch refuses.
	badKid := map[string]any{"keys": []any{map[string]any{
		"kty": "OKP", "crv": "Ed25519", "use": "sig", "alg": "EdDSA", "kid": "k2",
		"x": base64.RawURLEncoding.EncodeToString(pub),
	}}}
	if err := verifyAtlasWebhookSignature(badKid, headers, body); err == nil {
		t.Fatal("JWKS kid mismatch must refuse")
	}
	// Replay dedup registry accepts first id once and rejects the duplicate.
	if !atlasWebhookReplay.claim("wh-dedup-1") || atlasWebhookReplay.claim("wh-dedup-1") {
		t.Fatal("webhook-id replay must be deduplicated")
	}
}
