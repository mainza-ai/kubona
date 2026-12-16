package crypto

import (
	"crypto/ed25519"
	"crypto/mldsa"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// TransparencyLog is an append-only Merkle log with signed checkpoints.
// Leaves are SHA-256("kubona-merkle-leaf-v1" || data).
type TransparencyLog struct {
	Leaves [][32]byte `json:"-"`
	Hex    []string   `json:"leaves"`
}

// Checkpoint is a signed tree head.
type Checkpoint struct {
	Size      int64              `json:"size"`
	Root      string             `json:"root"`
	Timestamp string             `json:"timestamp"`
	Sig       *SignatureEnvelope `json:"sig,omitempty"`
}

func merkleLeaf(data []byte) [32]byte {
	h := HashSHA256([]byte("kubona-merkle-leaf-v1"))
	h2 := HashSHA256(append(h[:], data...))
	return h2
}

func merkleNode(left, right [32]byte) [32]byte {
	buf := make([]byte, 0, 1+64)
	buf = append(buf, 1)
	buf = append(buf, left[:]...)
	buf = append(buf, right[:]...)
	return HashSHA256(buf)
}

func largestPow2LessThan(n int) int {
	k := 1
	for k*2 < n {
		k *= 2
	}
	return k
}

func treeHash(nodes [][32]byte) [32]byte {
	switch len(nodes) {
	case 0:
		return HashSHA256(nil)
	case 1:
		return nodes[0]
	default:
		k := largestPow2LessThan(len(nodes))
		return merkleNode(treeHash(nodes[:k]), treeHash(nodes[k:]))
	}
}

// Append adds data and returns its leaf index.
func (t *TransparencyLog) Append(data []byte) int {
	leaf := merkleLeaf(data)
	t.Leaves = append(t.Leaves, leaf)
	t.Hex = append(t.Hex, hex.EncodeToString(leaf[:]))
	return len(t.Leaves) - 1
}

// Root returns the current Merkle root hex.
func (t *TransparencyLog) Root() string {
	r := treeHash(t.Leaves)
	return hex.EncodeToString(r[:])
}

// InclusionProof returns sibling hashes from leaf to root (bottom-up).
func (t *TransparencyLog) InclusionProof(index int) ([][32]byte, error) {
	if index < 0 || index >= len(t.Leaves) {
		return nil, fmt.Errorf("crypto: leaf index out of range")
	}
	return inclusionPath(t.Leaves, index), nil
}

func inclusionPath(nodes [][32]byte, index int) [][32]byte {
	if len(nodes) <= 1 {
		return nil
	}
	k := largestPow2LessThan(len(nodes))
	if index < k {
		p := inclusionPath(nodes[:k], index)
		return append(p, treeHash(nodes[k:]))
	}
	p := inclusionPath(nodes[k:], index-k)
	return append(p, treeHash(nodes[:k]))
}

// VerifyInclusion verifies a leaf inclusion proof against a root for a tree
// of treeSize leaves (RFC 6962 split semantics).
func VerifyInclusion(leafHex string, index, treeSize int, proof [][32]byte, rootHex string) error {
	leafBytes, err := hex.DecodeString(leafHex)
	if err != nil || len(leafBytes) != 32 || index < 0 || treeSize <= 0 || index >= treeSize {
		return fmt.Errorf("crypto: invalid leaf/index/size")
	}
	var leaf [32]byte
	copy(leaf[:], leafBytes)
	cursor := 0
	h, err := inclusionHash(index, treeSize, leaf, proof, &cursor)
	if err != nil {
		return err
	}
	if cursor != len(proof) {
		return fmt.Errorf("crypto: inclusion proof has excess entries")
	}
	if !strings.EqualFold(hex.EncodeToString(h[:]), rootHex) {
		return fmt.Errorf("crypto: inclusion proof does not match root")
	}
	return nil
}

func inclusionHash(index, n int, leaf [32]byte, proof [][32]byte, cursor *int) ([32]byte, error) {
	if n == 1 {
		return leaf, nil
	}
	k := largestPow2LessThan(n)
	if index < k {
		child, err := inclusionHash(index, k, leaf, proof, cursor)
		if err != nil {
			return [32]byte{}, err
		}
		if *cursor >= len(proof) {
			return [32]byte{}, fmt.Errorf("crypto: inclusion proof too short")
		}
		sib := proof[*cursor]
		*cursor++
		return merkleNode(child, sib), nil
	}
	child, err := inclusionHash(index-k, n-k, leaf, proof, cursor)
	if err != nil {
		return [32]byte{}, err
	}
	if *cursor >= len(proof) {
		return [32]byte{}, fmt.Errorf("crypto: inclusion proof too short")
	}
	sib := proof[*cursor]
	*cursor++
	return merkleNode(sib, child), nil
}

// ConsistencyProof returns a proof that the tree of oldSize is a prefix of
// the current tree (RFC 6962 style).
func (t *TransparencyLog) ConsistencyProof(oldSize int) ([][32]byte, error) {
	n := len(t.Leaves)
	if oldSize <= 0 || oldSize > n {
		return nil, fmt.Errorf("crypto: invalid consistency size")
	}
	if oldSize == n {
		return nil, nil
	}
	return consistencySubproof(oldSize, t.Leaves, true), nil
}

func consistencySubproof(m int, nodes [][32]byte, complete bool) [][32]byte {
	n := len(nodes)
	if m == n {
		if complete {
			return nil
		}
		return [][32]byte{treeHash(nodes)}
	}
	k := largestPow2LessThan(n)
	if m <= k {
		p := consistencySubproof(m, nodes[:k], complete)
		return append(p, treeHash(nodes[k:]))
	}
	p := consistencySubproof(m-k, nodes[k:], false)
	return append(p, treeHash(nodes[:k]))
}

// VerifyConsistency verifies an old root is a prefix of the new root using
// the proof produced by ConsistencyProof (matching recursive tree split).
func VerifyConsistency(oldSize int, oldRootHex string, newSize int, newRootHex string, proof [][32]byte) error {
	if oldSize <= 0 || newSize < oldSize {
		return fmt.Errorf("crypto: invalid consistency sizes")
	}
	oldBytes, err := hex.DecodeString(oldRootHex)
	if err != nil || len(oldBytes) != 32 {
		return fmt.Errorf("crypto: invalid old root")
	}
	newBytes, err := hex.DecodeString(newRootHex)
	if err != nil || len(newBytes) != 32 {
		return fmt.Errorf("crypto: invalid new root")
	}
	if oldSize == newSize {
		if len(proof) != 0 || !strings.EqualFold(oldRootHex, newRootHex) {
			return fmt.Errorf("crypto: same-size consistency mismatch")
		}
		return nil
	}
	var oldRoot, newRoot [32]byte
	copy(oldRoot[:], oldBytes)
	copy(newRoot[:], newBytes)
	cursor := 0
	oldH, newH, err := verifyConsistencyRec(oldSize, newSize, true, oldRoot, proof, &cursor)
	if err != nil {
		return err
	}
	if cursor != len(proof) {
		return fmt.Errorf("crypto: consistency proof has excess entries")
	}
	if oldH != oldRoot || newH != newRoot {
		return fmt.Errorf("crypto: consistency proof does not match roots")
	}
	return nil
}

func verifyConsistencyRec(m, n int, complete bool, oldKnown [32]byte, proof [][32]byte, cur *int) ([32]byte, [32]byte, error) {
	if m == n {
		if complete {
			return oldKnown, oldKnown, nil
		}
		if *cur >= len(proof) {
			return [32]byte{}, [32]byte{}, fmt.Errorf("crypto: consistency proof too short")
		}
		h := proof[*cur]
		*cur++
		return h, h, nil
	}
	k := largestPow2LessThan(n)
	if m <= k {
		childOld, childNew, err := verifyConsistencyRec(m, k, complete, oldKnown, proof, cur)
		if err != nil {
			return [32]byte{}, [32]byte{}, err
		}
		if *cur >= len(proof) {
			return [32]byte{}, [32]byte{}, fmt.Errorf("crypto: consistency proof too short")
		}
		sib := proof[*cur]
		*cur++
		return childOld, merkleNode(childNew, sib), nil
	}
	childOld, childNew, err := verifyConsistencyRec(m-k, n-k, false, oldKnown, proof, cur)
	if err != nil {
		return [32]byte{}, [32]byte{}, err
	}
	if *cur >= len(proof) {
		return [32]byte{}, [32]byte{}, fmt.Errorf("crypto: consistency proof too short")
	}
	left := proof[*cur]
	*cur++
	return merkleNode(left, childOld), merkleNode(left, childNew), nil
}

// CheckpointSigningBytes returns canonical bytes over tree size/root/time.
func CheckpointSigningBytes(cp *Checkpoint) ([]byte, error) {
	return json.Marshal(map[string]any{"size": cp.Size, "root": cp.Root, "timestamp": cp.Timestamp})
}

// SignCheckpoint creates a dual-signed checkpoint for the current root.
func (t *TransparencyLog) SignCheckpoint(kid string, edPriv ed25519.PrivateKey, mlPriv *mldsa.PrivateKey) (*Checkpoint, error) {
	cp := &Checkpoint{Size: int64(len(t.Leaves)), Root: t.Root(), Timestamp: TimestampNow()}
	msg, err := CheckpointSigningBytes(cp)
	if err != nil {
		return nil, err
	}
	sig, err := SignDual("kubona.checkpoint.v1", msg, kid, edPriv, mlPriv)
	if err != nil {
		return nil, err
	}
	cp.Sig = sig
	return cp, nil
}

// VerifyCheckpoint verifies the dual signature over checkpoint fields.
func VerifyCheckpoint(cp *Checkpoint, edPub ed25519.PublicKey, mlPub *mldsa.PublicKey) error {
	if cp == nil || cp.Sig == nil {
		return fmt.Errorf("crypto: checkpoint unsigned")
	}
	if cp.Sig.Domain != "kubona.checkpoint.v1" {
		return fmt.Errorf("crypto: checkpoint signature domain mismatch")
	}
	msg, err := CheckpointSigningBytes(cp)
	if err != nil {
		return err
	}
	return VerifyDual(cp.Sig, msg, edPub, mlPub)
}

// TimestampNow returns the RFC3339 UTC timestamp used in checkpoints.
func TimestampNow() string { return time.Now().UTC().Format(time.RFC3339) }

// MerkleLeaf computes the hex leaf hash for data using the same domain
// separation as TransparencyLog.Append (shared with the durable ledger log).
func MerkleLeaf(data []byte) string {
	leaf := merkleLeaf(data)
	return hex.EncodeToString(leaf[:])
}

// MerkleLeafBytes returns the raw leaf hash bytes.
func MerkleLeafBytes(data []byte) [32]byte {
	return merkleLeaf(data)
}
