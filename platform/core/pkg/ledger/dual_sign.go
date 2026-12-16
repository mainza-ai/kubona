package ledger

import (
	"database/sql"
	"encoding/json"
	"fmt"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

// EventDualSignature is the stored dual-signature metadata for one event.
type EventDualSignature struct {
	EventID           int64  `json:"event_id,omitempty"`
	Alg               string `json:"alg"`
	Kid               string `json:"kid"`
	MLDSAPubkeyHex    string `json:"mldsa_pubkey_hex"`
	MLDSASignatureHex string `json:"mldsa_signature_hex"`
	Ed25519DualSigHex string `json:"ed25519_dual_signature_hex"`
}

func (l *Ledger) loadDualSignatures() (map[int64]*EventDualSignature, error) {
	// Legacy schema (<=32) databases predate the dual-signature table; they
	// carry Ed25519-only events and must stay verifiable read-only (e.g. the
	// preflight gate runs before the daemon migrates the ledger).
	var tableName string
	if err := l.db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='ledger_event_signatures'`).Scan(&tableName); err != nil {
		if err == sql.ErrNoRows {
			return map[int64]*EventDualSignature{}, nil
		}
		return nil, err
	}
	rows, err := l.db.Query(`SELECT event_id, alg, kid, mldsa_pubkey_hex, mldsa_signature_hex, ed25519_dual_signature_hex FROM ledger_event_signatures`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]*EventDualSignature{}
	for rows.Next() {
		var d EventDualSignature
		if err := rows.Scan(&d.EventID, &d.Alg, &d.Kid, &d.MLDSAPubkeyHex, &d.MLDSASignatureHex, &d.Ed25519DualSigHex); err != nil {
			return nil, err
		}
		out[d.EventID] = &d
	}
	return out, rows.Err()
}

func (l *Ledger) dualSignatureForEvent(eventID int64) (*EventDualSignature, error) {
	if eventID <= 0 || l == nil || l.db == nil {
		return nil, nil
	}
	var d EventDualSignature
	err := l.db.QueryRow(`SELECT event_id, alg, kid, mldsa_pubkey_hex, mldsa_signature_hex, ed25519_dual_signature_hex FROM ledger_event_signatures WHERE event_id = ?`, eventID).
		Scan(&d.EventID, &d.Alg, &d.Kid, &d.MLDSAPubkeyHex, &d.MLDSASignatureHex, &d.Ed25519DualSigHex)
	if err != nil {
		return nil, nil
	}
	return &d, nil
}

// verifyEventDualSignature verifies the Ed25519 dual and ML-DSA-65
// signatures binding the chain digest and PQ public key.
func verifyEventDualSignature(signerPub, digest []byte, d *EventDualSignature) error {
	if d == nil {
		return nil
	}
	if d.Alg != "Ed25519+ML-DSA-65" || d.Kid == "" {
		return fmt.Errorf("unsupported dual signature algorithm %q", d.Alg)
	}
	if len(signerPub) != 32 {
		return fmt.Errorf("invalid Ed25519 signer key for dual signature")
	}
	mlPub, err := kcrypto.HexDecode(d.MLDSAPubkeyHex)
	if err != nil || len(mlPub) == 0 {
		return fmt.Errorf("invalid ML-DSA-65 public key")
	}
	edDual, err := kcrypto.HexDecode(d.Ed25519DualSigHex)
	if err != nil {
		return fmt.Errorf("invalid Ed25519 dual signature encoding")
	}
	mlSig, err := kcrypto.HexDecode(d.MLDSASignatureHex)
	if err != nil {
		return fmt.Errorf("invalid ML-DSA-65 signature encoding")
	}
	var dg [32]byte
	copy(dg[:], digest)
	msg := dualLedgerMessage(dg, mlPub)
	if err := kcrypto.VerifyLegacyEd25519(signerPub, msg, edDual); err != nil {
		return fmt.Errorf("Ed25519 dual signature does not verify")
	}
	if err := kcrypto.VerifyMLDSA65(mlPub, msg, mlSig); err != nil {
		return err
	}
	return nil
}

// TransparencyLeaf is one durable Merkle log leaf bound to a ledger event.
type TransparencyLeaf struct {
	EventID   int64  `json:"event_id"`
	LeafHash  string `json:"leaf_hash"`
	DataHex   string `json:"data_hex"`
	CreatedAt string `json:"created_at"`
}

// TransparencyCheckpoint is a signed tree head over the durable leaf log.
type TransparencyCheckpoint struct {
	Size            int64                      `json:"size"`
	Root            string                     `json:"root"`
	Timestamp       string                     `json:"timestamp"`
	SignerPubkeyHex string                     `json:"signer_pubkey_hex"`
	MLDSAPubkeyHex  string                     `json:"mldsa_pubkey_hex"`
	Alg             string                     `json:"alg"`
	Kid             string                     `json:"kid"`
	Sig             *kcrypto.SignatureEnvelope `json:"sig,omitempty"`
}

// TransparencyLeaves returns the durable leaf rows (optionally one session).
func (l *Ledger) TransparencyLeaves(sessionID string) ([]TransparencyLeaf, error) {
	q := `SELECT t.event_id, t.leaf_hash, t.data_hex, t.created_at FROM transparency_leaves t JOIN ledger_events e ON e.id = t.event_id`
	args := []any{}
	if sessionID != "" {
		q += ` WHERE e.session_id = ?`
		args = append(args, sessionID)
	}
	q += ` ORDER BY t.id`
	rows, err := l.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TransparencyLeaf
	for rows.Next() {
		var row TransparencyLeaf
		if err := rows.Scan(&row.EventID, &row.LeafHash, &row.DataHex, &row.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (l *Ledger) transparencyTree(sessionID string) (*kcrypto.TransparencyLog, []TransparencyLeaf, error) {
	leaves, err := l.TransparencyLeaves(sessionID)
	if err != nil {
		return nil, nil, err
	}
	var log kcrypto.TransparencyLog
	for _, leaf := range leaves {
		log.Append([]byte(leaf.DataHex))
	}
	return &log, leaves, nil
}

// TransparencyRoot returns the current Merkle root hex over durable leaves.
func (l *Ledger) TransparencyRoot(sessionID string) (string, int, error) {
	log, leaves, err := l.transparencyTree(sessionID)
	if err != nil {
		return "", 0, err
	}
	return log.Root(), len(leaves), nil
}

// VerifyTransparencyLog recomputes every leaf hash, binds leaf data to the
// originating event entry hash, and checks the rebuilt root is well-formed.
func (l *Ledger) VerifyTransparencyLog(sessionID string) (string, int, error) {
	leaves, err := l.TransparencyLeaves(sessionID)
	if err != nil {
		return "", 0, err
	}
	for _, leaf := range leaves {
		want := kcrypto.MerkleLeaf([]byte(leaf.DataHex))
		if want != leaf.LeafHash {
			return "", 0, fmt.Errorf("transparency leaf event=%d hash mismatch", leaf.EventID)
		}
		var eventHash string
		if err := l.db.QueryRow(`SELECT entry_hash FROM ledger_events WHERE id = ?`, leaf.EventID).Scan(&eventHash); err != nil {
			return "", 0, fmt.Errorf("transparency leaf event=%d missing event: %w", leaf.EventID, err)
		}
		if eventHash != leaf.DataHex {
			return "", 0, fmt.Errorf("transparency leaf event=%d does not match event entry_hash", leaf.EventID)
		}
	}
	log, _, err := l.transparencyTree(sessionID)
	if err != nil {
		return "", 0, err
	}
	return log.Root(), len(leaves), nil
}

func checkpointPayloadBytes(cp *TransparencyCheckpoint) ([]byte, error) {
	return json.Marshal(map[string]any{
		"size": cp.Size, "root": cp.Root, "timestamp": cp.Timestamp,
		"signer_pubkey_hex": cp.SignerPubkeyHex, "mldsa_pubkey_hex": cp.MLDSAPubkeyHex,
		"alg": cp.Alg, "kid": cp.Kid,
	})
}

// VerifyTransparencyCheckpoint verifies the checkpoint root against the
// durable leaves and verifies both signatures using the checkpoint's bound keys.
func (l *Ledger) VerifyTransparencyCheckpoint(cp *TransparencyCheckpoint) error {
	if cp == nil || cp.Sig == nil {
		return fmt.Errorf("checkpoint missing signature")
	}
	root, count, err := l.VerifyTransparencyLog("")
	if err != nil {
		return err
	}
	if int64(count) != cp.Size || root != cp.Root {
		return fmt.Errorf("checkpoint root/size does not match durable transparency log")
	}
	edPub, err := kcrypto.HexDecode(cp.SignerPubkeyHex)
	if err != nil || len(edPub) != 32 {
		return fmt.Errorf("invalid checkpoint Ed25519 signer key")
	}
	mlPub, err := kcrypto.HexDecode(cp.MLDSAPubkeyHex)
	if err != nil || len(mlPub) == 0 {
		return fmt.Errorf("invalid checkpoint ML-DSA-65 key")
	}
	msg, err := checkpointPayloadBytes(cp)
	if err != nil {
		return err
	}
	if err := kcrypto.VerifyDualEnvelopeRaw(cp.Sig, msg, edPub, mlPub); err != nil {
		return fmt.Errorf("checkpoint signature invalid: %w", err)
	}
	return nil
}
