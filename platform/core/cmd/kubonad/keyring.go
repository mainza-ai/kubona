package main

import (
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

func sealKeyFile(path, kid, plain string) error {
	if strings.TrimSpace(kid) == "" {
		return fmt.Errorf("key file sealing requires kid")
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("sealed key path must be absolute")
	}
	if st, err := os.Stat(path); err == nil {
		return fmt.Errorf("refusing to overwrite existing key file %s (mode %o)", path, st.Mode().Perm())
	} else if !os.IsNotExist(err) {
		return err
	}
	sealed, err := kcrypto.SealSecretString(plain, "keyring:"+kid)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(sealed, "enc:v2:") {
		return fmt.Errorf("KUBONA_SECRET_KEY is required to write a sealed key file (got unsealed output)")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(sealed), 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// kubonad keyring <init|register|rotate|revoke|active|list> --path FILE ...
//
// Manages the versioned public key registry (kid/alg/purpose/status/public
// keys; never private material). Private material lives in a sealed store/KMS
// referenced by private_ref; rotation marks the old kid verify-only.
func sealEd25519KeyFile(path, kid string, seed []byte) error {
	return sealKeyFile(path, kid, hex.EncodeToString(seed))
}

func runKeyring(args []string) int {
	return runKeyringTo(args, os.Stdout, os.Stderr)
}

func runKeyringTo(args []string, out, errOut io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(errOut, "usage: kubonad keyring <init|register|rotate|revoke|active|list|add-ed25519|add-hmac|add-mldsa65> --path FILE ...")
		return 2
	}
	sub := args[0]
	fs := flag.NewFlagSet("keyring "+sub, flag.ContinueOnError)
	fs.SetOutput(errOut)
	path := fs.String("path", "", "keyring JSON path (required)")
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(errOut, "keyring: "+format+"\n", a...)
		return code
	}
	var kid, purpose, alg, owner, status, privateRef, oldKid, activePurpose, activeAlg string
	var publicKeys map[string]string
	load := func() (*kcrypto.Keyring, error) {
		if strings.TrimSpace(*path) == "" {
			return nil, fmt.Errorf("--path is required")
		}
		kr, err := kcrypto.LoadKeyring(*path)
		if os.IsNotExist(err) && sub != "init" {
			return nil, fmt.Errorf("keyring %s does not exist (run `keyring init` first)", *path)
		}
		return kr, err
	}
	parseRecord := func() (kcrypto.KeyRecord, error) {
		rec := kcrypto.KeyRecord{
			Kid:        strings.TrimSpace(kid),
			Purpose:    splitCSV(purpose),
			Alg:        splitCSV(alg),
			Owner:      strings.TrimSpace(owner),
			Status:     strings.TrimSpace(status),
			PublicKeys: map[string]string{},
			PrivateRef: strings.TrimSpace(privateRef),
		}
		for k, v := range publicKeys {
			if strings.TrimSpace(k) == "" || strings.TrimSpace(v) == "" {
				return rec, fmt.Errorf("--public requires alg=value")
			}
			rec.PublicKeys[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
		return rec, nil
	}
	switch sub {
	case "init":
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if strings.TrimSpace(*path) == "" {
			return fail(2, "--path is required")
		}
		if _, err := os.Stat(*path); err == nil {
			return fail(1, "refusing to overwrite existing keyring %s", *path)
		}
		kr := kcrypto.NewKeyring()
		if err := kr.Save(*path); err != nil {
			return fail(1, "write keyring: %v", err)
		}
		writeKeyringJSON(out, map[string]any{"ok": true, "path": *path, "version": kr.Version, "keys": 0})
		return 0
	case "register":
		fs.StringVar(&kid, "kid", "", "key id (required)")
		fs.StringVar(&purpose, "purpose", "", "comma-separated purposes (required)")
		fs.StringVar(&alg, "alg", "", "comma-separated algorithms (required)")
		fs.StringVar(&owner, "owner", "", "key owner")
		fs.StringVar(&status, "status", "", "status (default active)")
		fs.StringVar(&privateRef, "private-ref", "", "sealed private key reference")
		publicKeys = map[string]string{}
		fs.Func("public", "public key alg=value (repeatable)", func(v string) error {
			parts := strings.SplitN(v, "=", 2)
			if len(parts) != 2 {
				return fmt.Errorf("--public requires alg=value")
			}
			publicKeys[parts[0]] = parts[1]
			return nil
		})
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		kr, err := load()
		if err != nil {
			return fail(1, "%v", err)
		}
		rec, err := parseRecord()
		if err != nil {
			return fail(2, "%v", err)
		}
		if err := kr.Register(rec); err != nil {
			return fail(1, "%v", err)
		}
		if err := kr.Save(*path); err != nil {
			return fail(1, "write keyring: %v", err)
		}
		writeKeyringJSON(out, map[string]any{"ok": true, "kid": rec.Kid, "status": kr.Keys[rec.Kid].Status})
		return 0
	case "rotate":
		fs.StringVar(&oldKid, "old-kid", "", "existing kid to mark verify-only (required)")
		fs.StringVar(&kid, "kid", "", "new key id (required)")
		fs.StringVar(&purpose, "purpose", "", "comma-separated purposes (required)")
		fs.StringVar(&alg, "alg", "", "comma-separated algorithms (required)")
		fs.StringVar(&owner, "owner", "", "key owner")
		fs.StringVar(&status, "status", "", "status (default active)")
		fs.StringVar(&privateRef, "private-ref", "", "sealed private key reference")
		publicKeys = map[string]string{}
		fs.Func("public", "public key alg=value (repeatable)", func(v string) error {
			parts := strings.SplitN(v, "=", 2)
			if len(parts) != 2 {
				return fmt.Errorf("--public requires alg=value")
			}
			publicKeys[parts[0]] = parts[1]
			return nil
		})
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if strings.TrimSpace(oldKid) == "" {
			return fail(2, "--old-kid is required")
		}
		kr, err := load()
		if err != nil {
			return fail(1, "%v", err)
		}
		rec, err := parseRecord()
		if err != nil {
			return fail(2, "%v", err)
		}
		if err := kr.Rotate(strings.TrimSpace(oldKid), rec); err != nil {
			return fail(1, "%v", err)
		}
		if err := kr.Save(*path); err != nil {
			return fail(1, "write keyring: %v", err)
		}
		writeKeyringJSON(out, map[string]any{
			"ok": true, "rotated_from": strings.TrimSpace(oldKid), "kid": rec.Kid,
			"old_status": kr.Keys[strings.TrimSpace(oldKid)].Status, "new_status": kr.Keys[rec.Kid].Status,
		})
		return 0
	case "revoke":
		fs.StringVar(&kid, "kid", "", "key id to revoke (required)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if strings.TrimSpace(kid) == "" {
			return fail(2, "--kid is required")
		}
		kr, err := load()
		if err != nil {
			return fail(1, "%v", err)
		}
		if err := kr.Revoke(strings.TrimSpace(kid)); err != nil {
			return fail(1, "%v", err)
		}
		if err := kr.Save(*path); err != nil {
			return fail(1, "write keyring: %v", err)
		}
		writeKeyringJSON(out, map[string]any{"ok": true, "kid": strings.TrimSpace(kid), "status": "revoked"})
		return 0
	case "active":
		fs.StringVar(&activePurpose, "purpose", "", "purpose (required)")
		fs.StringVar(&activeAlg, "alg", "", "algorithm (required)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if strings.TrimSpace(activePurpose) == "" || strings.TrimSpace(activeAlg) == "" {
			return fail(2, "--purpose and --alg are required")
		}
		kr, err := load()
		if err != nil {
			return fail(1, "%v", err)
		}
		rec, err := kr.ActiveFor(strings.TrimSpace(activePurpose), strings.TrimSpace(activeAlg))
		if err != nil {
			return fail(1, "%v", err)
		}
		writeKeyringJSON(out, map[string]any{"ok": true, "record": rec})
		return 0
	case "list":
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		kr, err := load()
		if err != nil {
			return fail(1, "%v", err)
		}
		kids := make([]string, 0, len(kr.Keys))
		for k := range kr.Keys {
			kids = append(kids, k)
		}
		sort.Strings(kids)
		writeKeyringJSON(out, map[string]any{"ok": true, "version": kr.Version, "keys": kr.Keys, "kids": kids})
		return 0
	case "add-hmac":
		var hKid, hPurpose, hOwner, hKeyFile, hRotateOld, hFromEnv string
		fs.StringVar(&hKid, "kid", "", "new key id (required)")
		fs.StringVar(&hPurpose, "purpose", "", "comma-separated purposes (required)")
		fs.StringVar(&hOwner, "owner", "", "key owner")
		fs.StringVar(&hKeyFile, "key-file", "", "sealed secret file path (default <keyring dir>/<kid>.key)")
		fs.StringVar(&hRotateOld, "rotate-old", "", "existing kid to mark verify-only and replace with new kid")
		fs.StringVar(&hFromEnv, "from-env", "", "seal an existing HMAC secret from this env var instead of generating random bytes")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		hKid = strings.TrimSpace(hKid)
		hPurpose = strings.TrimSpace(hPurpose)
		if strings.TrimSpace(*path) == "" || hKid == "" || hPurpose == "" {
			return fail(2, "--path, --kid and --purpose are required")
		}
		kr, err := load()
		if err != nil {
			return fail(1, "%v", err)
		}
		if hRotateOld = strings.TrimSpace(hRotateOld); hRotateOld != "" {
			if _, ok := kr.Keys[hRotateOld]; !ok {
				return fail(1, "unknown old kid %q", hRotateOld)
			}
		}
		if _, exists := kr.Keys[hKid]; exists {
			return fail(1, "kid %q already registered", hKid)
		}
		keyPath := strings.TrimSpace(hKeyFile)
		if keyPath == "" {
			keyPath = filepath.Join(filepath.Dir(*path), hKid+".key")
		}
		if !filepath.IsAbs(keyPath) {
			return fail(2, "--key-file must be an absolute path")
		}
		secret := ""
		if name := strings.TrimSpace(hFromEnv); name != "" {
			secret = strings.TrimSpace(os.Getenv(name))
			if secret == "" {
				return fail(1, "env %s is unset: cannot import HMAC secret", name)
			}
		} else {
			secret = hex.EncodeToString(kcrypto.RandomBytes(32))
		}
		if len(secret) < 32 {
			return fail(1, "HMAC secret must be at least 32 characters")
		}
		if serr := sealKeyFile(keyPath, hKid, secret); serr != nil {
			return fail(1, "%v", serr)
		}
		rec := kcrypto.KeyRecord{
			Kid: hKid, Purpose: splitCSV(hPurpose), Alg: []string{kcrypto.AlgHMACSHA256},
			Owner: strings.TrimSpace(hOwner), PrivateRef: "file:" + keyPath,
			PublicKeys: map[string]string{},
		}
		var regErr error
		if hRotateOld != "" {
			regErr = kr.Rotate(hRotateOld, rec)
		} else {
			regErr = kr.Register(rec)
		}
		if regErr != nil {
			_ = os.Remove(keyPath)
			return fail(1, "%v", regErr)
		}
		if serr := kr.Save(*path); serr != nil {
			_ = os.Remove(keyPath)
			return fail(1, "write keyring: %v", serr)
		}
		writeKeyringJSON(out, map[string]any{
			"ok": true, "kid": hKid, "status": kr.Keys[hKid].Status,
			"private_ref": rec.PrivateRef, "alg": kcrypto.AlgHMACSHA256,
			"rotated_from": hRotateOld,
		})
		return 0
	case "add-ed25519":
		var addKid, addPurpose, addOwner, addKeyFile, rotateOld, fromEnv string
		fs.StringVar(&addKid, "kid", "", "new key id (required)")
		fs.StringVar(&addPurpose, "purpose", "", "comma-separated purposes (required)")
		fs.StringVar(&addOwner, "owner", "", "key owner")
		fs.StringVar(&addKeyFile, "key-file", "", "sealed private key file path (default <keyring dir>/<kid>.key)")
		fs.StringVar(&rotateOld, "rotate-old", "", "existing kid to mark verify-only and replace with new kid")
		fs.StringVar(&fromEnv, "from-env", "", "seal an existing hex Ed25519 seed from this env var instead of generating a new key")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		addKid = strings.TrimSpace(addKid)
		addPurpose = strings.TrimSpace(addPurpose)
		if strings.TrimSpace(*path) == "" || addKid == "" || addPurpose == "" {
			return fail(2, "--path, --kid and --purpose are required")
		}
		kr, err := load()
		if err != nil {
			return fail(1, "%v", err)
		}
		if rotateOld = strings.TrimSpace(rotateOld); rotateOld != "" {
			if _, ok := kr.Keys[rotateOld]; !ok {
				return fail(1, "unknown old kid %q", rotateOld)
			}
		}
		if _, exists := kr.Keys[addKid]; exists {
			return fail(1, "kid %q already registered", addKid)
		}
		keyPath := strings.TrimSpace(addKeyFile)
		if keyPath == "" {
			keyPath = filepath.Join(filepath.Dir(*path), addKid+".key")
		}
		if !filepath.IsAbs(keyPath) {
			return fail(2, "--key-file must be an absolute path")
		}
		var pub kcrypto.Ed25519PublicKey
		var seed []byte
		if name := strings.TrimSpace(fromEnv); name != "" {
			rawHex := strings.TrimSpace(os.Getenv(name))
			if rawHex == "" {
				return fail(1, "env %s is unset: cannot import signing seed", name)
			}
			raw, derr := hex.DecodeString(rawHex)
			if derr != nil {
				return fail(1, "env %s is not hex: %v", name, derr)
			}
			priv, perr := kcrypto.Ed25519PrivateKeyFromBytes(raw)
			if perr != nil {
				return fail(1, "env %s: %v", name, perr)
			}
			derivedPub, perr := kcrypto.Ed25519PublicKeyFromPrivate(priv)
			if perr != nil {
				return fail(1, "derive public key: %v", perr)
			}
			pub, seed = derivedPub, priv.Seed()
		} else {
			genPub, priv, gerr := kcrypto.GenerateEd25519Key()
			if gerr != nil {
				return fail(1, "generate key: %v", gerr)
			}
			pub, seed = genPub, priv.Seed()
		}
		if serr := sealEd25519KeyFile(keyPath, addKid, seed); serr != nil {
			return fail(1, "%v", serr)
		}
		rec := kcrypto.KeyRecord{
			Kid: addKid, Purpose: splitCSV(addPurpose), Alg: []string{kcrypto.AlgEd25519},
			Owner: strings.TrimSpace(addOwner), PrivateRef: "file:" + keyPath,
			PublicKeys: map[string]string{kcrypto.AlgEd25519: hex.EncodeToString(pub)},
		}
		var regErr error
		if rotateOld != "" {
			regErr = kr.Rotate(rotateOld, rec)
		} else {
			regErr = kr.Register(rec)
		}
		if regErr != nil {
			_ = os.Remove(keyPath)
			return fail(1, "%v", regErr)
		}
		if serr := kr.Save(*path); serr != nil {
			_ = os.Remove(keyPath)
			return fail(1, "write keyring: %v", serr)
		}
		writeKeyringJSON(out, map[string]any{
			"ok": true, "kid": addKid, "status": kr.Keys[addKid].Status,
			"private_ref": rec.PrivateRef, "public_key": hex.EncodeToString(pub),
			"rotated_from": rotateOld,
		})
		return 0
	case "add-mldsa65":
		var addKid, addPurpose, addOwner, addKeyFile, rotateOld, fromEnv string
		fs.StringVar(&addKid, "kid", "", "new key id (required)")
		fs.StringVar(&addPurpose, "purpose", "", "comma-separated purposes (required)")
		fs.StringVar(&addOwner, "owner", "", "key owner")
		fs.StringVar(&addKeyFile, "key-file", "", "sealed private key file path (default <keyring dir>/<kid>.key)")
		fs.StringVar(&rotateOld, "rotate-old", "", "existing kid to mark verify-only and replace with new kid")
		fs.StringVar(&fromEnv, "from-env", "", "seal an existing hex ML-DSA-65 32-byte seed from this env var instead of generating a new key")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		addKid = strings.TrimSpace(addKid)
		addPurpose = strings.TrimSpace(addPurpose)
		if strings.TrimSpace(*path) == "" || addKid == "" || addPurpose == "" {
			return fail(2, "--path, --kid and --purpose are required")
		}
		kr, err := load()
		if err != nil {
			return fail(1, "%v", err)
		}
		if rotateOld = strings.TrimSpace(rotateOld); rotateOld != "" {
			if _, ok := kr.Keys[rotateOld]; !ok {
				return fail(1, "unknown old kid %q", rotateOld)
			}
		}
		if _, exists := kr.Keys[addKid]; exists {
			return fail(1, "kid %q already registered", addKid)
		}
		keyPath := strings.TrimSpace(addKeyFile)
		if keyPath == "" {
			keyPath = filepath.Join(filepath.Dir(*path), addKid+".key")
		}
		if !filepath.IsAbs(keyPath) {
			return fail(2, "--key-file must be an absolute path")
		}
		var seed []byte
		if name := strings.TrimSpace(fromEnv); name != "" {
			rawHex := strings.TrimSpace(os.Getenv(name))
			if rawHex == "" {
				return fail(1, "env %s is unset: cannot import ML-DSA-65 seed", name)
			}
			raw, derr := hex.DecodeString(rawHex)
			if derr != nil {
				return fail(1, "env %s is not hex: %v", name, derr)
			}
			if len(raw) != 32 {
				return fail(1, "env %s must be a 32-byte ML-DSA-65 seed hex: refusing", name)
			}
			if _, perr := kcrypto.MLDSA65FromSeed(raw); perr != nil {
				return fail(1, "env %s: %v", name, perr)
			}
			seed = raw
		} else {
			seed = kcrypto.RandomBytes(32)
		}
		priv, err := kcrypto.MLDSA65FromSeed(seed)
		if err != nil {
			return fail(1, "derive ML-DSA-65 key: %v", err)
		}
		pub := priv.PublicKey().Bytes()
		if serr := sealKeyFile(keyPath, addKid, hex.EncodeToString(seed)); serr != nil {
			return fail(1, "%v", serr)
		}
		rec := kcrypto.KeyRecord{
			Kid: addKid, Purpose: splitCSV(addPurpose), Alg: []string{kcrypto.AlgMLDSA65},
			Owner: strings.TrimSpace(addOwner), PrivateRef: "file:" + keyPath,
			PublicKeys: map[string]string{kcrypto.AlgMLDSA65: hex.EncodeToString(pub)},
		}
		var regErr error
		if rotateOld != "" {
			regErr = kr.Rotate(rotateOld, rec)
		} else {
			regErr = kr.Register(rec)
		}
		if regErr != nil {
			_ = os.Remove(keyPath)
			return fail(1, "%v", regErr)
		}
		if serr := kr.Save(*path); serr != nil {
			_ = os.Remove(keyPath)
			return fail(1, "write keyring: %v", serr)
		}
		writeKeyringJSON(out, map[string]any{
			"ok": true, "kid": addKid, "status": kr.Keys[addKid].Status,
			"private_ref": rec.PrivateRef, "alg": kcrypto.AlgMLDSA65,
			"public_key": hex.EncodeToString(pub), "rotated_from": rotateOld,
		})
		return 0
	default:
		return fail(2, "unknown keyring subcommand %q", sub)
	}
}

func splitCSV(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func writeKeyringJSON(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}
