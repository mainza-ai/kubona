package ledger

import (
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mainza-ai/kubona/core/pkg/archivalsign"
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

// SLHDSACosignature is an optional long-term archival SLH-DSA-SHA2-128s
// co-signature over the canonical checkpoint payload (in addition to the
// Ed25519+ML-DSA-65 dual envelope). Legacy checkpoints without it remain valid.
type SLHDSACosignature struct {
	Alg          string `json:"alg"`
	Kid          string `json:"kid"`
	SignatureB64 string `json:"signature_b64"`
	PublicKeyPEM string `json:"public_key_pem"`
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
	SLHDSACosig     *SLHDSACosignature         `json:"slhdsa_cosignature,omitempty"`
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

// TransparencyInclusionProof is a Merkle inclusion proof for one durable leaf.
type TransparencyInclusionProof struct {
	EventID   int64    `json:"event_id"`
	LeafHash  string   `json:"leaf_hash"`
	LeafIndex int      `json:"leaf_index"`
	TreeSize  int      `json:"tree_size"`
	Root      string   `json:"root"`
	Proof     []string `json:"proof"`
}

// TransparencyConsistencyProof proves the old tree is a prefix of the new tree.
type TransparencyConsistencyProof struct {
	OldSize int      `json:"old_size"`
	NewSize int      `json:"new_size"`
	OldRoot string   `json:"old_root"`
	NewRoot string   `json:"new_root"`
	Proof   []string `json:"proof"`
}

// TransparencyInclusionProofForEvent builds and verifies the RFC 6962-style
// inclusion proof for one event's durable transparency leaf.
func (l *Ledger) TransparencyInclusionProofForEvent(eventID int64, sessionID string) (*TransparencyInclusionProof, error) {
	if eventID <= 0 {
		return nil, fmt.Errorf("event_id must be positive")
	}
	log, leaves, err := l.transparencyTree(sessionID)
	if err != nil {
		return nil, err
	}
	index := -1
	for i, leaf := range leaves {
		if leaf.EventID == eventID {
			index = i
			break
		}
	}
	if index < 0 {
		return nil, fmt.Errorf("event %d not found in transparency log scope", eventID)
	}
	rawProof, err := log.InclusionProof(index)
	if err != nil {
		return nil, err
	}
	proof := make([]string, 0, len(rawProof))
	for _, h := range rawProof {
		proof = append(proof, hex.EncodeToString(h[:]))
	}
	root := log.Root()
	if err := kcrypto.VerifyInclusion(leaves[index].LeafHash, index, len(leaves), rawProof, root); err != nil {
		return nil, fmt.Errorf("integrity check of built inclusion proof failed: %w", err)
	}
	return &TransparencyInclusionProof{
		EventID: eventID, LeafHash: leaves[index].LeafHash, LeafIndex: index,
		TreeSize: len(leaves), Root: root, Proof: proof,
	}, nil
}

// TransparencyConsistencyProofFromSize builds and verifies the consistency
// proof that the first oldSize durable leaves are a prefix of the current log.
func (l *Ledger) TransparencyConsistencyProofFromSize(oldSize int, sessionID string) (*TransparencyConsistencyProof, error) {
	log, leaves, err := l.transparencyTree(sessionID)
	if err != nil {
		return nil, err
	}
	n := len(leaves)
	if oldSize <= 0 || oldSize > n {
		return nil, fmt.Errorf("consistency old_size must be between 1 and %d", n)
	}
	var oldLog kcrypto.TransparencyLog
	for _, leaf := range leaves[:oldSize] {
		oldLog.Append([]byte(leaf.DataHex))
	}
	rawProof, err := log.ConsistencyProof(oldSize)
	if err != nil {
		return nil, err
	}
	oldRoot, newRoot := oldLog.Root(), log.Root()
	if err := kcrypto.VerifyConsistency(oldSize, oldRoot, n, newRoot, rawProof); err != nil {
		return nil, fmt.Errorf("integrity check of built consistency proof failed: %w", err)
	}
	proof := make([]string, 0, len(rawProof))
	for _, h := range rawProof {
		proof = append(proof, hex.EncodeToString(h[:]))
	}
	return &TransparencyConsistencyProof{
		OldSize: oldSize, NewSize: n, OldRoot: oldRoot, NewRoot: newRoot, Proof: proof,
	}, nil
}

// AttachSLHDSACosignature signs the canonical checkpoint payload with the
// supplied OpenSSL SLH-DSA-SHA2-128s private key, verifies the signature, and
// persists it on the checkpoint row. The checkpoint must already be signed and
// stored by SignTransparencyCheckpoint.
func (l *Ledger) AttachSLHDSACosignature(cp *TransparencyCheckpoint, slhdsaKeyPath string) error {
	if cp == nil || cp.Sig == nil {
		return fmt.Errorf("checkpoint must be dual-signed before attaching SLH-DSA co-signature")
	}
	payload, err := checkpointPayloadBytes(cp)
	if err != nil {
		return err
	}
	sigB64, pubPEM, err := archivalsign.SignSLHDSA(payload, slhdsaKeyPath)
	if err != nil {
		return err
	}
	cosig := &SLHDSACosignature{
		Alg: archivalsign.AlgSLHDSA128s, Kid: cp.Kid,
		SignatureB64: sigB64, PublicKeyPEM: string(pubPEM),
	}
	if err := verifySLHDSACosig(payload, cp.Kid, cosig); err != nil {
		return err
	}
	raw, err := json.Marshal(cosig)
	if err != nil {
		return err
	}
	res, err := l.db.Exec(`UPDATE transparency_checkpoints SET slhdsa_cosig_json = ?
		WHERE id = (SELECT id FROM transparency_checkpoints
			WHERE size = ? AND root = ? AND timestamp = ? AND kid = ?
			ORDER BY id DESC LIMIT 1)`,
		string(raw), cp.Size, cp.Root, cp.Timestamp, cp.Kid)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("checkpoint row not found for SLH-DSA attachment")
	}
	cp.SLHDSACosig = cosig
	return nil
}

func verifySLHDSACosig(payload []byte, checkpointKid string, cosig *SLHDSACosignature) error {
	if cosig == nil {
		return nil
	}
	if cosig.Alg != archivalsign.AlgSLHDSA128s {
		return fmt.Errorf("unsupported SLH-DSA co-signature algorithm %q", cosig.Alg)
	}
	if strings.TrimSpace(cosig.Kid) == "" || cosig.Kid != checkpointKid {
		return fmt.Errorf("SLH-DSA co-signature kid mismatch")
	}
	if err := archivalsign.VerifySLHDSA(payload, cosig.SignatureB64, []byte(cosig.PublicKeyPEM)); err != nil {
		return fmt.Errorf("SLH-DSA checkpoint co-signature invalid: %w", err)
	}
	return nil
}

// VerifyTransparencyAnchor checks a previously pinned checkpoint against the
// current durable log: its dual signature must verify and the current leaves
// must still hash to the anchored root for the anchored prefix size. A
// rollback below the anchored size or any rewritten history fails closed.
func (l *Ledger) VerifyTransparencyAnchor(cp *TransparencyCheckpoint) error {
	if cp == nil || cp.Sig == nil {
		return fmt.Errorf("transparency anchor missing signed checkpoint")
	}
	if cp.Size <= 0 || cp.Root == "" {
		return fmt.Errorf("transparency anchor has invalid size/root")
	}
	edPub, err := kcrypto.HexDecode(cp.SignerPubkeyHex)
	if err != nil || len(edPub) != 32 {
		return fmt.Errorf("invalid anchor Ed25519 signer key")
	}
	mlPub, err := kcrypto.HexDecode(cp.MLDSAPubkeyHex)
	if err != nil || len(mlPub) == 0 {
		return fmt.Errorf("invalid anchor ML-DSA-65 key")
	}
	msg, err := checkpointPayloadBytes(cp)
	if err != nil {
		return err
	}
	if err := kcrypto.VerifyDualEnvelopeRaw(cp.Sig, msg, edPub, mlPub); err != nil {
		return fmt.Errorf("anchor checkpoint signature invalid: %w", err)
	}
	if err := verifySLHDSACosig(msg, cp.Kid, cp.SLHDSACosig); err != nil {
		return err
	}
	leaves, err := l.TransparencyLeaves("")
	if err != nil {
		return err
	}
	if int64(len(leaves)) < cp.Size {
		return fmt.Errorf("transparency log rolled back below anchored size: current=%d anchor=%d", len(leaves), cp.Size)
	}
	var prefix kcrypto.TransparencyLog
	for _, leaf := range leaves[:int(cp.Size)] {
		prefix.Append([]byte(leaf.DataHex))
	}
	if prefix.Root() != cp.Root {
		return fmt.Errorf("transparency log diverged from anchored root at size %d", cp.Size)
	}
	return nil
}

func checkpointPayloadBytes(cp *TransparencyCheckpoint) ([]byte, error) {
	return json.Marshal(map[string]any{
		"size": cp.Size, "root": cp.Root, "timestamp": cp.Timestamp,
		"signer_pubkey_hex": cp.SignerPubkeyHex, "mldsa_pubkey_hex": cp.MLDSAPubkeyHex,
		"alg": cp.Alg, "kid": cp.Kid,
	})
}

// VerifyStandaloneTransparencyCheckpoint verifies a checkpoint's own dual
// Ed25519+ML-DSA-65 signature and optional SLH-DSA co-signature without
// consulting the durable log (witness servers / offline verifiers).
func VerifyStandaloneTransparencyCheckpoint(cp *TransparencyCheckpoint) error {
	if cp == nil || cp.Sig == nil {
		return fmt.Errorf("checkpoint missing signature")
	}
	if cp.Size <= 0 || cp.Root == "" {
		return fmt.Errorf("checkpoint has invalid size/root")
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
	if err := verifySLHDSACosig(msg, cp.Kid, cp.SLHDSACosig); err != nil {
		return err
	}
	return nil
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
	if err := verifySLHDSACosig(msg, cp.Kid, cp.SLHDSACosig); err != nil {
		return err
	}
	return nil
}
