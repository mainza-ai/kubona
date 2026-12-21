package ledger

// Provenance records written through the MCP/Go authoritative plane. They live
// in the same hash-chained ledger_events table (one tenant stream) under the
// closed `provenance_recorded` event type so /api/ledger/verify covers them.

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
)

// ProvenanceEventType is the registered ledger event type for MCP provenance.
const ProvenanceEventType = "provenance_recorded"

type ProvenanceRecord struct {
	EventID     int64           `json:"event_id,omitempty"`
	RecordID    string          `json:"record_id"`
	PrevHash    string          `json:"prev_hash"`
	ContentHash string          `json:"content_hash"`
	RecordHash  string          `json:"record_hash"`
	Timestamp   string          `json:"timestamp"`
	Kind        string          `json:"kind"`
	Payload     json.RawMessage `json:"payload"`
	Label       string          `json:"label"`
	TenantID    string          `json:"tenant_id,omitempty"`
}

// AppendProvenanceRecord appends one hash-chained provenance record to the
// tenant's `provenance:<tenant>` stream. Public records are stored on the
// shared stream label so ambient readers can see them.
func (l *Ledger) AppendProvenanceRecord(tenantID, kind string, payload map[string]any, label string, privKey kcrypto.Ed25519PrivateKey) (*ProvenanceRecord, error) {
	if !IsKnownEventType(ProvenanceEventType) {
		return nil, fmt.Errorf("event type %q not registered", ProvenanceEventType)
	}
	if tenantID == "" {
		tenantID = "default"
	}
	kind = strings.TrimSpace(kind)
	if kind == "" || len(kind) > 128 {
		return nil, fmt.Errorf("kind must be 1..128 characters")
	}
	if payload == nil {
		payload = map[string]any{}
	}
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("payload not marshalable: %w", err)
	}
	sum := kcrypto.HashSHA256(rawPayload)
	contentHash := hex.EncodeToString(sum[:])
	confLabel := label
	if confLabel == "" {
		if tenantID == "public" {
			confLabel = "public"
			tenantID = "default"
		} else {
			confLabel = "tenant/" + tenantID
		}
	} else if confLabel != "public" {
		if !strings.HasPrefix(confLabel, "tenant/") {
			return nil, fmt.Errorf("label must be public or tenant/<id>")
		}
		lab := strings.TrimPrefix(confLabel, "tenant/")
		if lab != tenantID {
			return nil, fmt.Errorf("cross-tenant provenance label refused")
		}
	}
	eventPayload := map[string]any{
		"kind": kind, "payload": json.RawMessage(rawPayload),
		"label": confLabel, "content_hash": contentHash,
	}
	data, err := json.Marshal(eventPayload)
	if err != nil {
		return nil, err
	}
	data, err = screenPayload(data)
	if err != nil {
		return nil, err
	}
	streamSession := "provenance:" + tenantID
	if confLabel == "public" {
		streamSession = "provenance:public"
	}
	ts := time.Now().UTC().Format(time.RFC3339Nano)
	l.lock.Lock()
	defer l.lock.Unlock()
	prevHash := l.getLatestEntryHashLocked(streamSession)
	digest := chainDigestBytesV2(prevHash, streamSession, tenantID, confLabel, ts, ProvenanceEventType, data)
	entryHash := hex.EncodeToString(digest[:])
	var signerPub, sigHex string
	var dual *EventDualSignature
	if len(privKey) == kcrypto.Ed25519PrivateKeySize {
		sigHex = hex.EncodeToString(kcrypto.Ed25519Sign(privKey, digest[:]))
		signerPub = hex.EncodeToString(privKey.Public().(kcrypto.Ed25519PublicKey))
		dual, err = buildEventDualSignature(privKey, digest)
		if err != nil {
			return nil, fmt.Errorf("build dual signature: %w", err)
		}
	}
	ev := &EventRecord{
		Timestamp: ts, SessionID: streamSession, TenantID: tenantID, ConfLabel: confLabel,
		EventType: ProvenanceEventType, Payload: json.RawMessage(data), PrevHash: prevHash,
		EntryHash: entryHash, SignerPubkey: signerPub, Signature: sigHex,
		HashVersion: 2, SignatureDomain: "chain", DualSignature: dual,
	}
	tx, err := l.db.Begin()
	if err != nil {
		return nil, err
	}
	id, err := insertLedgerEventLocked(tx, ev, dual)
	if err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &ProvenanceRecord{
		EventID: id, RecordID: fmt.Sprintf("prov-%d", id), PrevHash: prevHash,
		ContentHash: contentHash, RecordHash: entryHash, Timestamp: ts,
		Kind: kind, Payload: json.RawMessage(rawPayload), Label: confLabel, TenantID: tenantID,
	}, nil
}

// QueryProvenanceRecords returns records for one tenant (plus public rows if
// includePublic) in append order, bounded by limit/offset.
func (l *Ledger) QueryProvenanceRecords(tenantID, kind string, includePublic bool, limit, offset int) ([]ProvenanceRecord, int, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	label := "tenant/" + tenantID
	var rows, err = l.db.Query(`
		SELECT id, timestamp, tenant_id, conf_label, payload FROM ledger_events
		WHERE event_type = ? AND (conf_label = ? OR (conf_label = 'public' AND ?))
		ORDER BY id ASC`, ProvenanceEventType, label, includePublic)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	all := make([]ProvenanceRecord, 0)
	for rows.Next() {
		var id int64
		var ts, tid, conf, raw string
		if err := rows.Scan(&id, &ts, &tid, &conf, &raw); err != nil {
			return nil, 0, err
		}
		var body struct {
			Kind        string          `json:"kind"`
			Payload     json.RawMessage `json:"payload"`
			Label       string          `json:"label"`
			ContentHash string          `json:"content_hash"`
		}
		if json.Unmarshal([]byte(raw), &body) != nil {
			continue
		}
		if kind != "" && body.Kind != kind {
			continue
		}
		all = append(all, ProvenanceRecord{
			EventID: id, RecordID: fmt.Sprintf("prov-%d", id),
			ContentHash: body.ContentHash, Timestamp: ts, Kind: body.Kind,
			Payload: body.Payload, Label: body.Label, TenantID: tid,
		})
	}
	total := len(all)
	if offset >= total {
		return []ProvenanceRecord{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return all[offset:end], total, nil
}
