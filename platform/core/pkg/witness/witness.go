// Package witness implements an external transparency-checkpoint witness:
// it verifies signed checkpoints, enforces append-only consistency against
// its persistent latest anchor, and returns a dual-signed receipt. It is
// deliberately independent of the ledger database so it can run on a
// separate host/trust domain.
package witness

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/egress"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

const (
	ReceiptV    = 1
	ReceiptType = "kubona.witness-receipt"
	StateV      = 1
	StateType   = "kubona.witness-state"
)

// Receipt is a dual-signed attestation that the witness observed a
// checkpoint at a given tree size/root.
type Receipt struct {
	V                   int                        `json:"v"`
	Type                string                     `json:"type"`
	Size                int64                      `json:"size"`
	Root                string                     `json:"root"`
	CheckpointTimestamp string                     `json:"checkpoint_timestamp"`
	SignedAt            string                     `json:"signed_at"`
	WitnessKid          string                     `json:"witness_kid"`
	WitnessPubkeyHex    string                     `json:"witness_pubkey_hex"`
	MLDSAPubkeyHex      string                     `json:"mldsa_pubkey_hex"`
	Alg                 []string                   `json:"alg"`
	DualSignature       *kcrypto.SignatureEnvelope `json:"dual_signature"`
}

type receiptPayload struct {
	V                   int    `json:"v"`
	Type                string `json:"type"`
	Size                int64  `json:"size"`
	Root                string `json:"root"`
	CheckpointTimestamp string `json:"checkpoint_timestamp"`
	SignedAt            string `json:"signed_at"`
	WitnessKid          string `json:"witness_kid"`
	WitnessPubkeyHex    string `json:"witness_pubkey_hex"`
	MLDSAPubkeyHex      string `json:"mldsa_pubkey_hex"`
}

func receiptDomain(mlPubHex string) string {
	return "kubona:witness-receipt-v1:" + strings.ToLower(strings.TrimSpace(mlPubHex))
}

func receiptPayloadBytes(r *Receipt) ([]byte, error) {
	return json.Marshal(receiptPayload{
		V: r.V, Type: r.Type, Size: r.Size, Root: r.Root,
		CheckpointTimestamp: r.CheckpointTimestamp, SignedAt: r.SignedAt,
		WitnessKid: r.WitnessKid, WitnessPubkeyHex: r.WitnessPubkeyHex,
		MLDSAPubkeyHex: r.MLDSAPubkeyHex,
	})
}

// SignReceipt produces a dual Ed25519+ML-DSA-65 witness receipt for cp.
func SignReceipt(priv kcrypto.Ed25519PrivateKey, kid string, cp *ledger.TransparencyCheckpoint) (*Receipt, error) {
	if len(priv) != kcrypto.Ed25519PrivateKeySize {
		return nil, fmt.Errorf("witness: Ed25519 private key required")
	}
	if cp == nil {
		return nil, fmt.Errorf("witness: checkpoint required")
	}
	pub, err := kcrypto.Ed25519PublicKeyFromPrivate(priv)
	if err != nil {
		return nil, err
	}
	mlPriv, err := kcrypto.DeriveMLDSA65FromEd25519Seed(priv.Seed())
	if err != nil {
		return nil, err
	}
	mlPubHex := strings.ToLower(hex.EncodeToString(mlPriv.PublicKey().Bytes()))
	kid = strings.TrimSpace(kid)
	if kid == "" {
		kid = "witness:" + hex.EncodeToString(pub)[:16]
	}
	r := &Receipt{
		V: ReceiptV, Type: ReceiptType, Size: cp.Size, Root: cp.Root,
		CheckpointTimestamp: cp.Timestamp,
		SignedAt:            time.Now().UTC().Format(time.RFC3339),
		WitnessKid:          kid, WitnessPubkeyHex: hex.EncodeToString(pub),
		MLDSAPubkeyHex: mlPubHex,
		Alg:            []string{kcrypto.AlgEd25519, kcrypto.AlgMLDSA65},
	}
	payload, err := receiptPayloadBytes(r)
	if err != nil {
		return nil, err
	}
	sig, err := kcrypto.SignDual(receiptDomain(mlPubHex), payload, kid, priv, mlPriv)
	if err != nil {
		return nil, err
	}
	r.DualSignature = sig
	return r, nil
}

// VerifyReceipt verifies receipt structure, checkpoint binding, dual
// signature, and optional pinned witness Ed25519 public key.
func VerifyReceipt(r *Receipt, cp *ledger.TransparencyCheckpoint, pinnedWitnessPubHex string) error {
	if r == nil || r.V != ReceiptV || r.Type != ReceiptType {
		return fmt.Errorf("witness: unsupported receipt version/type")
	}
	if cp == nil || r.Size != cp.Size || r.Root != cp.Root {
		return fmt.Errorf("witness: receipt does not match checkpoint size/root")
	}
	edPubRaw, err := hex.DecodeString(strings.TrimSpace(r.WitnessPubkeyHex))
	if err != nil || len(edPubRaw) != kcrypto.Ed25519PublicKeySize {
		return fmt.Errorf("witness: invalid witness Ed25519 public key")
	}
	if pin := strings.ToLower(strings.TrimSpace(pinnedWitnessPubHex)); pin != "" {
		if pin != strings.ToLower(strings.TrimSpace(r.WitnessPubkeyHex)) {
			return fmt.Errorf("witness: receipt signer does not match pinned witness key")
		}
	}
	if len(r.Alg) != 2 || r.Alg[0] != kcrypto.AlgEd25519 || r.Alg[1] != kcrypto.AlgMLDSA65 ||
		strings.TrimSpace(r.WitnessKid) == "" || strings.TrimSpace(r.MLDSAPubkeyHex) == "" || r.DualSignature == nil {
		return fmt.Errorf("witness: receipt missing dual-signature metadata")
	}
	mlPub, err := kcrypto.HexDecode(r.MLDSAPubkeyHex)
	if err != nil || len(mlPub) == 0 {
		return fmt.Errorf("witness: invalid receipt ML-DSA-65 key")
	}
	if r.DualSignature.Domain != receiptDomain(r.MLDSAPubkeyHex) || r.DualSignature.Kid != r.WitnessKid {
		return fmt.Errorf("witness: receipt dual signature domain/kid mismatch")
	}
	payload, err := receiptPayloadBytes(r)
	if err != nil {
		return err
	}
	if err := kcrypto.VerifyDualEnvelopeRaw(r.DualSignature, payload, edPubRaw, mlPub); err != nil {
		return fmt.Errorf("witness: receipt signature invalid: %w", err)
	}
	return nil
}

// State is the witness's persistent latest observed tree head.
type State struct {
	V         int    `json:"v"`
	Type      string `json:"type"`
	Size      int64  `json:"size"`
	Root      string `json:"root"`
	UpdatedAt string `json:"updated_at"`
}

type ConsistencyProof struct {
	OldSize int      `json:"old_size"`
	OldRoot string   `json:"old_root"`
	NewSize int      `json:"new_size"`
	NewRoot string   `json:"new_root"`
	Proof   []string `json:"proof"`
}

// SubmitRequest is the checkpoint submission payload.
type SubmitRequest struct {
	Checkpoint  *ledger.TransparencyCheckpoint `json:"checkpoint"`
	Consistency *ConsistencyProof              `json:"consistency,omitempty"`
}

// KeyProvider resolves the active witness signing key (kid, Ed25519 pub/priv).
type KeyProvider func() (kid string, pub kcrypto.Ed25519PublicKey, priv kcrypto.Ed25519PrivateKey, err error)

// Server is an HTTP witness with a persistent append-only state file.
type Server struct {
	StatePath string
	Keys      KeyProvider
	mu        sync.Mutex
}

func loadState(path string) (*State, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if st, serr := os.Stat(path); serr == nil && st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("witness state %s has unsafe permissions %o (want 0600)", path, st.Mode().Perm())
	}
	var s State
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("witness state corrupt: %w", err)
	}
	if s.V != StateV || s.Type != StateType || s.Size <= 0 || s.Root == "" {
		return nil, fmt.Errorf("witness state unsupported/incomplete")
	}
	return &s, nil
}

func saveState(path string, s *State) error {
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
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

func verifyConsistencyProof(p ConsistencyProof, oldSize int64, oldRoot string, newSize int64, newRoot string) error {
	if int64(p.OldSize) != oldSize || int64(p.NewSize) != newSize ||
		strings.ToLower(strings.TrimSpace(p.OldRoot)) != strings.ToLower(strings.TrimSpace(oldRoot)) ||
		strings.ToLower(strings.TrimSpace(p.NewRoot)) != strings.ToLower(strings.TrimSpace(newRoot)) {
		return fmt.Errorf("consistency proof metadata does not match witness state and checkpoint")
	}
	raw := make([][32]byte, 0, len(p.Proof))
	for i, h := range p.Proof {
		b, err := kcrypto.HexDecode(h)
		if err != nil || len(b) != 32 {
			return fmt.Errorf("consistency proof hash %d malformed", i)
		}
		var arr [32]byte
		copy(arr[:], b)
		raw = append(raw, arr)
	}
	if err := kcrypto.VerifyConsistency(int(oldSize), oldRoot, int(newSize), newRoot, raw); err != nil {
		return fmt.Errorf("consistency proof invalid: %w", err)
	}
	return nil
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": msg})
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "GET only")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "service": "kubona-witness"})
	})
	mux.HandleFunc("/checkpoint", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			s.mu.Lock()
			st, err := loadState(s.StatePath)
			s.mu.Unlock()
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			if st == nil {
				writeErr(w, http.StatusNotFound, "no checkpoint witnessed yet")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "size": st.Size, "root": st.Root, "updated_at": st.UpdatedAt})
		case http.MethodPost:
			s.handleSubmit(w, r)
		default:
			writeErr(w, http.StatusMethodNotAllowed, "GET or POST required")
		}
	})
	return mux
}

func (s *Server) handleSubmit(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 256*1024)
	var req SubmitRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid submit JSON: "+err.Error())
		return
	}
	cp := req.Checkpoint
	if err := ledger.VerifyStandaloneTransparencyCheckpoint(cp); err != nil {
		writeErr(w, http.StatusBadRequest, "checkpoint refused: "+err.Error())
		return
	}
	if s.Keys == nil {
		writeErr(w, http.StatusServiceUnavailable, "witness signing key unavailable")
		return
	}
	kid, _, priv, kerr := s.Keys()
	if kerr != nil {
		writeErr(w, http.StatusServiceUnavailable, "witness key resolution failed: "+kerr.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	prev, err := loadState(s.StatePath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if prev != nil {
		if cp.Size < prev.Size {
			writeErr(w, http.StatusConflict, fmt.Sprintf("rollback refused: checkpoint size %d < witnessed %d", cp.Size, prev.Size))
			return
		}
		if cp.Size == prev.Size {
			if !strings.EqualFold(cp.Root, prev.Root) {
				writeErr(w, http.StatusConflict, "equivocation refused: same size with different root")
				return
			}
		} else {
			if req.Consistency == nil {
				writeErr(w, http.StatusConflict, "consistency proof required for checkpoint growth")
				return
			}
			if cerr := verifyConsistencyProof(*req.Consistency, prev.Size, prev.Root, cp.Size, cp.Root); cerr != nil {
				writeErr(w, http.StatusConflict, cerr.Error())
				return
			}
		}
	}
	receipt, err := SignReceipt(priv, kid, cp)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	next := &State{
		V: StateV, Type: StateType, Size: cp.Size, Root: cp.Root,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err := saveState(s.StatePath, next); err != nil {
		writeErr(w, http.StatusInternalServerError, "persist witness state: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "receipt": receipt})
}

// Client talks to a remote witness with pinned-key receipt verification.
type Client struct {
	BaseURL      string
	PinnedPubHex string
	HTTP         *http.Client
}

func NewClient(baseURL, pinnedPubHex string) (*Client, error) {
	validated, err := egress.ValidateURL(baseURL)
	if err != nil {
		return nil, err
	}
	return &Client{
		BaseURL: validated, PinnedPubHex: strings.TrimSpace(pinnedPubHex),
		HTTP: egress.NewHTTPClient(10*time.Second, "witness"),
	}, nil
}

func (c *Client) WitnessState(ctx context.Context) (*State, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/checkpoint", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("witness state fetch failed: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("witness state returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		OK        bool   `json:"ok"`
		Size      int64  `json:"size"`
		Root      string `json:"root"`
		UpdatedAt string `json:"updated_at"`
	}
	if err := json.Unmarshal(body, &out); err != nil || !out.OK {
		return nil, fmt.Errorf("witness state response invalid")
	}
	return &State{V: StateV, Type: StateType, Size: out.Size, Root: out.Root, UpdatedAt: out.UpdatedAt}, nil
}

func (c *Client) SubmitCheckpoint(ctx context.Context, cp *ledger.TransparencyCheckpoint, consistency *ConsistencyProof) (*Receipt, error) {
	rawReq, err := json.Marshal(SubmitRequest{Checkpoint: cp, Consistency: consistency})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/checkpoint", bytes.NewReader(rawReq))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("witness submit failed: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("witness refused (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		OK      bool     `json:"ok"`
		Receipt *Receipt `json:"receipt"`
	}
	if err := json.Unmarshal(body, &out); err != nil || !out.OK || out.Receipt == nil {
		return nil, fmt.Errorf("witness response invalid")
	}
	if err := VerifyReceipt(out.Receipt, cp, c.PinnedPubHex); err != nil {
		return nil, err
	}
	return out.Receipt, nil
}
