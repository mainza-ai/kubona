package main

import (
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/keysource"
	"github.com/mainza-ai/kubona/core/pkg/witness"
)

// kubonad witness serve --state /abs/witness-state.json [--listen 127.0.0.1:8099]
//
// Runs an external transparency-checkpoint witness on a separate trust domain:
// verifies signed checkpoints, enforces append-only consistency against its
// persistent latest anchor, and returns dual Ed25519+ML-DSA-65 receipts.
func runWitness(args []string) int {
	if len(args) == 0 || args[0] != "serve" {
		fmt.Fprintln(os.Stderr, "usage: kubonad witness serve --state /abs/state.json [--listen 127.0.0.1:8099] [--keyring FILE]")
		return 2
	}
	fs := flag.NewFlagSet("witness serve", flag.ContinueOnError)
	statePath := fs.String("state", "", "witness state JSON path (absolute, required)")
	listen := fs.String("listen", "127.0.0.1:8099", "listen address")
	keyringPath := fs.String("keyring", "", "keyring JSON path (default KUBONA_KEYRING_PATH); purpose=witness active Ed25519 key")
	keyEnv := fs.String("key-env", "KUBONA_WITNESS_PRIVKEY_HEX", "env var holding hex Ed25519 seed when no keyring is configured")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if strings.TrimSpace(*statePath) == "" || !filepath.IsAbs(*statePath) {
		fmt.Fprintln(os.Stderr, "error: --state must be an absolute path")
		return 1
	}
	if strings.TrimSpace(*listen) == "" {
		fmt.Fprintln(os.Stderr, "error: --listen is required")
		return 1
	}
	keyProvider := func() (string, kcrypto.Ed25519PublicKey, kcrypto.Ed25519PrivateKey, error) {
		path := strings.TrimSpace(*keyringPath)
		if path == "" {
			path = strings.TrimSpace(os.Getenv("KUBONA_KEYRING_PATH"))
		}
		if path != "" {
			return keysource.ActiveEd25519(path, keysource.PurposeWitness, keysource.Options{})
		}
		raw := strings.TrimSpace(os.Getenv(*keyEnv))
		if raw == "" {
			return "", nil, nil, fmt.Errorf("witness key unavailable: configure keyring purpose=witness or %s", *keyEnv)
		}
		b, err := hex.DecodeString(raw)
		if err != nil {
			return "", nil, nil, fmt.Errorf("%s is not hex", *keyEnv)
		}
		priv, err := kcrypto.Ed25519PrivateKeyFromBytes(b)
		if err != nil {
			return "", nil, nil, err
		}
		pub, err := kcrypto.Ed25519PublicKeyFromPrivate(priv)
		if err != nil {
			return "", nil, nil, err
		}
		return "env-witness:" + hex.EncodeToString(pub)[:16], pub, priv, nil
	}
	srv := &witness.Server{StatePath: *statePath, Keys: keyProvider}
	httpSrv := &http.Server{
		Addr:              strings.TrimSpace(*listen),
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	log.Printf("kubona witness listening on %s (state=%s)", httpSrv.Addr, *statePath)
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintln(os.Stderr, "witness server error:", err)
		return 1
	}
	return 0
}
