// keygen prints operator-owned Ed25519 keys for a local private install.
//
// The reviewer key signs human mandate approvals; production refuses an
// ephemeral signer. The operator key is used by the bridge-side spend
// approval rail. Both are 32-byte seeds (64 hex chars), the same shape
// KUBONA_REVIEWER_PRIVKEY_HEX / KUBONA_OPERATOR_PRIVKEY_HEX accept.
//
//   kubonad keygen                 # reviewer key
//   kubonad keygen --kind operator # operator key
//   kubonad keygen --kind both     # both, labelled
//
// Secrets are printed to stdout by design. Write them to .env (gitignored)
// or a secret manager; never commit them.

package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"os"
	"path/filepath"
	"strings"
)

func generateKeySeed() ([]byte, error) {
	seed := make([]byte, kcrypto.Ed25519SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return nil, err
	}
	return seed, nil
}

func runKeygen(args []string) int {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	kind := fs.String("kind", "reviewer", "key kind: reviewer, operator, or both")
	sealedOut := fs.String("sealed-out", "", "write the generated seed as a 0600 enc:v2 sealed keyring key file (requires KUBONA_SECRET_KEY)")
	kid := fs.String("kid", "", "key id for --sealed-out (required with --sealed-out)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "keygen takes no positional arguments")
		return 2
	}
	var kinds []string
	switch *kind {
	case "reviewer", "operator":
		kinds = []string{*kind}
	case "both":
		kinds = []string{"reviewer", "operator"}
	default:
		fmt.Fprintf(os.Stderr, "unknown --kind %q: use reviewer, operator, or both\n", *kind)
		return 2
	}
	if *sealedOut != "" {
		if len(kinds) != 1 {
			fmt.Fprintln(os.Stderr, "keygen: --sealed-out requires --kind reviewer or --kind operator (not both)")
			return 2
		}
		if strings.TrimSpace(*kid) == "" {
			fmt.Fprintln(os.Stderr, "keygen: --sealed-out requires --kid")
			return 2
		}
		if !filepath.IsAbs(*sealedOut) {
			fmt.Fprintln(os.Stderr, "keygen: --sealed-out must be an absolute path")
			return 2
		}
		seed, err := generateKeySeed()
		if err != nil {
			fmt.Fprintf(os.Stderr, "key generation failed: %v\n", err)
			return 1
		}
		priv := kcrypto.NewEd25519PrivateKeyFromSeed(seed)
		pub := priv.Public().(kcrypto.Ed25519PublicKey)
		if err := sealEd25519KeyFile(*sealedOut, strings.TrimSpace(*kid), seed); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 1
		}
		purpose := *kind
		fmt.Printf("# %s key written sealed (enc:v2) at %s\n", purpose, *sealedOut)
		fmt.Printf("kid: %s\npurpose: %s\npublic_key: %s\nprivate_ref: file:%s\n", strings.TrimSpace(*kid), purpose, hex.EncodeToString(pub), *sealedOut)
		fmt.Printf("# register: kubonad keyring register --path KEYRING --kid %s --purpose %s --alg Ed25519 --private-ref file:%s --public Ed25519=%s\n",
			strings.TrimSpace(*kid), purpose, *sealedOut, hex.EncodeToString(pub))
		return 0
	}
	for _, k := range kinds {
		seed, err := generateKeySeed()
		if err != nil {
			fmt.Fprintf(os.Stderr, "key generation failed: %v\n", err)
			return 1
		}
		priv := kcrypto.NewEd25519PrivateKeyFromSeed(seed)
		pub := priv.Public().(kcrypto.Ed25519PublicKey)
		env := "KUBONA_REVIEWER_PRIVKEY_HEX"
		if k == "operator" {
			env = "KUBONA_OPERATOR_PRIVKEY_HEX"
		}
		fmt.Printf("# %s key (secret; store in .env or a secret manager)\n", k)
		fmt.Printf("%s=%s\n", env, hex.EncodeToString(seed))
		fmt.Printf("# public key: %s\n", hex.EncodeToString(pub))
	}
	return 0
}
