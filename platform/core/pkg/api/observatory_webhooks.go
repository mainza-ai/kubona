package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"github.com/mainza-ai/kubona/core/pkg/egress"
)

// Atlas webhook receiver (P6): Standard Webhooks Ed25519 (v1a) verification.
// Signature headers (NOT HMAC, no WLT-Signature — the live contract uses
// Ed25519 `v1a` over "{webhook-id}.{timestamp}.{raw body}").
//
// Threat model: the route is PUBLIC (Atlas cannot present our bearer), so the
// signature IS the authentication. Unverified payloads are refused before any
// state changes. Delivery is best-effort on both sides (24h retries); the
// poll+resolve rail stays the correctness path — webhooks only shorten the
// wait. Delivery never mints spend and never dispatches tasks.

// atlasWebhookSeen dedups Standard Webhooks webhook-id values for the
// replay window (10 min). Entries expire so a long-lived daemon never grows
// without bound; duplicate deliveries are acknowledged without re-mutating.
type webhookReplayStore struct {
	sync.Mutex
	ids map[string]time.Time
}

var atlasWebhookReplay webhookReplayStore

func (w *webhookReplayStore) claim(id string) bool {
	now := time.Now()
	w.Lock()
	defer w.Unlock()
	if w.ids == nil {
		w.ids = map[string]time.Time{}
	}
	for k, exp := range w.ids {
		if now.After(exp) {
			delete(w.ids, k)
		}
	}
	if _, dup := w.ids[id]; dup {
		return false
	}
	w.ids[id] = now.Add(10 * time.Minute)
	return true
}

// lensOpSessions maps Atlas operation IDs to Kubona sessions for deliveries
// that arrive before any poll. Best-effort (process lifetime); correctness
// never depends on it.
var lensOpSessions sync.Map // opID string -> sessionID string

// atlasJWKS is the cached JWKS document with its expiry.
var atlasJWKS struct {
	sync.RWMutex
	doc     map[string]any
	expires time.Time
}

// atlasJWKSURL resolves the JWKS endpoint (WLT_JWKS_URL wins in tests).
func atlasJWKSURL() string {
	if u := os.Getenv("WLT_JWKS_URL"); u != "" {
		return u
	}
	return "https://api.atlas-beta.worldlabs.ai/.well-known/webhooks/jwks.json"
}

// fetchAtlasJWKS returns the cached JWKS document, refreshing past expiry.
func fetchAtlasJWKS() (map[string]any, error) {
	// Read the cache under RLock, but never hold a lock over network I/O:
	// a slow/hung JWKS endpoint must not serialize every webhook request.
	atlasJWKS.RLock()
	if atlasJWKS.doc != nil && time.Now().Before(atlasJWKS.expires) {
		doc := atlasJWKS.doc
		atlasJWKS.RUnlock()
		return doc, nil
	}
	atlasJWKS.RUnlock()
	jwksURL, uerr := egress.ValidateURL(atlasJWKSURL())
	if uerr != nil {
		return nil, fmt.Errorf("WLT_JWKS_URL rejected: %w", uerr)
	}
	client := egress.NewHTTPClient(15*time.Second, "atlas")
	resp, err := client.Get(jwksURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("jwks rejected (%d)", resp.StatusCode)
	}
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	atlasJWKS.Lock()
	atlasJWKS.doc = doc
	atlasJWKS.expires = time.Now().Add(24 * time.Hour)
	atlasJWKS.Unlock()
	return doc, nil
}

// verifyAtlasWebhookSignature checks Ed25519 `v1a` signatures from the
// Standard Webhooks headers against every listed JWKS key (rotation-safe:
// any valid signature wins; callers refetch once on total failure).
func verifyAtlasWebhookSignature(jwksDoc map[string]any, headers http.Header, rawBody []byte) error {
	id := headers.Get("webhook-id")
	ts := headers.Get("webhook-timestamp")
	sigs := headers.Get("webhook-signature")
	if id == "" || ts == "" || sigs == "" {
		return fmt.Errorf("missing webhook signature headers")
	}
	sentAt, err := strconv.ParseInt(strings.TrimSpace(ts), 10, 64)
	if err != nil {
		return fmt.Errorf("bad webhook timestamp")
	}
	if abs64(time.Now().Unix()-sentAt) > 300 {
		return fmt.Errorf("webhook timestamp outside 300s tolerance (replay risk)")
	}
	signed := fmt.Sprintf("%s.%s.", id, strings.TrimSpace(ts))
	signedBytes := append([]byte(signed), rawBody...)

	keys, _ := jwksDoc["keys"].([]any)
	wantKid := strings.TrimSpace(headers.Get("webhook-key-id"))
	if wantKid == "" {
		wantKid = strings.TrimSpace(headers.Get("X-Kubona-Key-Id"))
	}
	for _, part := range strings.Fields(sigs) {
		if !strings.HasPrefix(part, "v1a,") {
			continue
		}
		sig, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(part, "v1a,"))
		if err != nil {
			continue
		}
		for _, k := range keys {
			km, _ := k.(map[string]any)
			if km["kty"] != "OKP" || km["crv"] != "Ed25519" {
				continue
			}
			// B-10: pin JWKS entry metadata — rotation-safe verification
			// must never accept an encryption-only key or a foreign alg.
			if use, _ := km["use"].(string); use != "" && use != "sig" {
				continue
			}
			if alg, _ := km["alg"].(string); alg != "" && alg != "EdDSA" {
				continue
			}
			if kid, _ := km["kid"].(string); wantKid != "" && kid != wantKid {
				continue
			}
			xStr, _ := km["x"].(string)
			pub, err := base64.RawURLEncoding.DecodeString(xStr)
			if err != nil || len(pub) != kcrypto.Ed25519PublicKeySize {
				continue
			}
			if kcrypto.Ed25519Verify(kcrypto.Ed25519PublicKey(pub), signedBytes, sig) {
				return nil
			}
		}
	}
	return fmt.Errorf("no listed key verifies this delivery")
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// atlasWebhookEvent is the thin delivery envelope (no inputs, no results).
type atlasWebhookEvent struct {
	ID            string `json:"id"`
	Type          string `json:"type"`
	SchemaVersion string `json:"schemaVersion"`
	CreatedAt     string `json:"createdAt"`
	Data          struct {
		AccountID   string `json:"accountId"`
		ProjectID   string `json:"projectId"`
		OperationID string `json:"operationId"`
		Operation   string `json:"operation"`
		TaskName    string `json:"taskName"`
		State       string `json:"state"`
	} `json:"data"`
}

func (s *Server) handleObservatoryWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		WriteAPIError(w, "method_not_allowed", "POST required for Atlas webhook delivery", nil)
		return
	}
	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64*1024))
	if err != nil {
		WriteAPIError(w, "bad_request", "unreadable delivery body", nil)
		return
	}
	jwks, err := fetchAtlasJWKS()
	if err != nil {
		WriteAPIError(w, "bridge_unavailable", fmt.Sprintf("cannot fetch webhook keys: %v", err), nil)
		return
	}
	if err := verifyAtlasWebhookSignature(jwks, r.Header, rawBody); err != nil {
		// One refetch before refusing: the key may have rotated.
		atlasJWKS.Lock()
		atlasJWKS.doc = nil
		atlasJWKS.expires = time.Time{}
		atlasJWKS.Unlock()
		if jwks2, err2 := fetchAtlasJWKS(); err2 == nil {
			if err = verifyAtlasWebhookSignature(jwks2, r.Header, rawBody); err == nil {
				jwks = jwks2
			}
		}
		if err != nil {
			WriteAPIError(w, "unauthorized", fmt.Sprintf("invalid webhook signature: %v", err), nil)
			return
		}
		_ = jwks
	}
	// Replay protection: a valid signature is necessary but a replayed
	// webhook-id is a duplicate delivery, not a second state transition.
	if !atlasWebhookReplay.claim(strings.TrimSpace(r.Header.Get("webhook-id"))) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "duplicate": true})
		return
	}

	var evt atlasWebhookEvent
	if err := json.Unmarshal(rawBody, &evt); err != nil || evt.Data.OperationID == "" {
		WriteAPIError(w, "bad_request", "malformed webhook delivery", nil)
		return
	}
	if evt.Type != "task.succeeded" && evt.Type != "task.failed" {
		WriteAPIError(w, "bad_request", fmt.Sprintf("unknown webhook event %q", evt.Type), nil)
		return
	}

	// Attribute via the dispatch registry, falling back to persisted ledger
	// annotations so webhook attribution survives daemon restarts. Unattributed
	// deliveries are accepted (2xx stops the retry clock) without mutating state.
	sessionID := s.lensOwnerSession(evt.Data.OperationID)
	if sessionID == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "attributed": false})
		return
	}
	if evt.Type == "task.failed" {
		// The signed delivery is authoritative: settle the failure even when
		// the operation fetch still reports no error (A-03). Idempotent on
		// the operation id, so Atlas retries refund exactly once.
		writeJSON(w, http.StatusOK, s.settleLensFailure(sessionID, evt.Data.OperationID, nil))
		return
	}
	record, err := s.resolveLensOperation(sessionID, evt.Data.OperationID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "attributed": true, "resolved": false, "error": err.Error()})
		return
	}
	record["attributed"] = true
	writeJSON(w, http.StatusOK, record)
}

// lensOwnerSession resolves the Kubona session that owns an Atlas operation:
// the process registry first, then persisted dispatch annotations. Empty means
// unattributable (never treated as "everyone's").
func (s *Server) lensOwnerSession(opID string) string {
	if v, ok := lensOpSessions.Load(opID); ok {
		if sid, _ := v.(string); sid != "" {
			return sid
		}
	}
	if s.ledger != nil {
		if sid, ok := s.ledger.FindSessionByLensOperationID(opID); ok {
			lensOpSessions.Store(opID, sid)
			return sid
		}
	}
	return ""
}

// lensTerminalMu serializes failure settlement: the check-then-refund must
// happen exactly once even when Atlas retries a delivery concurrently.
var lensTerminalMu sync.Mutex

// settleLensFailure records a terminal lens failure and releases the reserved
// spend exactly once per operation. The ledger row is the idempotency key,
// and the returned record is reconstructible from it (byte-identical on
// retry).
func (s *Server) settleLensFailure(sessionID, opID string, cause any) map[string]any {
	lensTerminalMu.Lock()
	defer lensTerminalMu.Unlock()
	if existing := s.findLensFailure(sessionID, opID); existing != nil {
		return existing
	}
	cost := 0.0
	if disp := findLensAnnotation(s.ledger, sessionID, opID, false); disp != nil {
		if c, ok := disp["cost_usd"].(float64); ok {
			cost = c
		}
	}
	refunded := false
	refundErr := ""
	if cost > 0 && s.sessionMgr != nil {
		if err := s.sessionMgr.ReleaseSpend(sessionID, cost); err != nil {
			refundErr = err.Error()
		} else {
			refunded = true
		}
	}
	errText := ""
	if cause != nil {
		errText = fmt.Sprint(cause)
	}
	record := map[string]any{
		"ok": true, "done": true, "failed": true,
		"session_id": sessionID, "operation_id": opID,
		"refunded": refunded, "refunded_usd": cost,
	}
	if errText != "" {
		record["error"] = errText
	}
	if refundErr != "" {
		record["refund_error"] = refundErr
	}
	payload := map[string]any{
		"session_id": sessionID, "operation_id": opID,
		"text":     fmt.Sprintf("World Labs Atlas lens failed: operation %s ($%.2f released)", opID, cost),
		"cost_usd": cost, "refunded": refunded,
	}
	if errText != "" {
		payload["error"] = errText
	}
	if refundErr != "" {
		payload["refund_error"] = refundErr
	}
	if err := s.ledger.AppendEvent(sessionID, "observatory_lens_failed", payload); err != nil {
		record["ledger_error"] = err.Error()
	}
	return record
}

// findLensFailure reconstructs the recorded terminal failure for an
// operation. Filtered in SQL by event type, so a busy session cannot push the
// row out of a fixed recency window and double-refund.
func (s *Server) findLensFailure(sessionID, opID string) map[string]any {
	if s.ledger == nil {
		return nil
	}
	rows, err := s.ledger.DB().Query(
		`SELECT payload FROM ledger_events WHERE session_id = ? AND event_type = 'observatory_lens_failed' ORDER BY id DESC LIMIT 50`,
		sessionID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) != nil {
			continue
		}
		var p map[string]any
		if json.Unmarshal([]byte(raw), &p) != nil {
			continue
		}
		if id, _ := p["operation_id"].(string); id == opID {
			rec := map[string]any{
				"ok": true, "done": true, "failed": true,
				"session_id": sessionID, "operation_id": opID,
				"refunded": p["refunded"], "refunded_usd": p["cost_usd"],
			}
			if e, ok := p["error"]; ok {
				rec["error"] = e
			}
			if e, ok := p["refund_error"]; ok {
				rec["refund_error"] = e
			}
			return rec
		}
	}
	return nil
}

// resolveLensOperation is the shared resolve path (handler + webhook).
func (s *Server) resolveLensOperation(sessionID, opID string) (map[string]any, error) {
	if !validAtlasOperationID(opID) {
		return nil, fmt.Errorf("invalid Atlas operation id %q", opID)
	}
	apiKey := os.Getenv("WLT_API_KEY")
	apiBase := os.Getenv("WLT_API_BASE_URL")
	if apiKey == "" {
		return nil, fmt.Errorf("World Labs Atlas API key (WLT_API_KEY) unconfigured on server")
	}
	if apiBase != "" {
		validated, verr := egress.ValidateURL(apiBase)
		if verr != nil {
			return nil, fmt.Errorf("WLT_API_BASE_URL rejected: %w", verr)
		}
		apiBase = validated
	}
	resp, bodyBytes, err := fetchAtlasOperation(apiBase, apiKey, opID)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		code, msg := mapAtlasUpstreamError(resp, bodyBytes)
		return nil, fmt.Errorf("%s: %s", code, msg)
	}
	var op struct {
		Done     bool `json:"done"`
		Error    any  `json:"error"`
		Response *struct {
			PromptUsed string `json:"promptUsed"`
			Frames     []struct {
				ImageAsset *struct {
					AssetID string `json:"assetId"`
					URL     string `json:"url"`
				} `json:"imageAsset"`
			} `json:"frames"`
		} `json:"response"`
	}
	if err := json.Unmarshal(bodyBytes, &op); err != nil {
		return nil, fmt.Errorf("failed to decode Atlas operation response")
	}
	if !op.Done {
		return map[string]any{"ok": true, "done": false}, nil
	}
	if op.Error != nil {
		return s.settleLensFailure(sessionID, opID, op.Error), nil
	}
	promptUsed := ""
	var imageURLs []string
	var assetIDs []string
	if op.Response != nil {
		promptUsed = op.Response.PromptUsed
		for _, f := range op.Response.Frames {
			if f.ImageAsset != nil && f.ImageAsset.URL != "" {
				imageURLs = append(imageURLs, f.ImageAsset.URL)
				assetIDs = append(assetIDs, f.ImageAsset.AssetID)
			}
		}
	}
	dispatch := findLensAnnotation(s.ledger, sessionID, opID, false)
	if promptUsed == "" && dispatch != nil {
		if p, _ := dispatch["prompt_used"].(string); p != "" {
			promptUsed = p
		}
	}
	if existing := findLensAnnotation(s.ledger, sessionID, opID, true); existing != nil {
		existing["cached"] = true
		// Older resolve rows did not persist asset URLs; enrich them from the
		// live Atlas operation instead of returning an asset-less terminal.
		if _, ok := existing["asset_urls"]; !ok && len(imageURLs) > 0 {
			existing["asset_urls"] = imageURLs
		}
		if pu, _ := existing["prompt_used"].(string); pu == "" && promptUsed != "" {
			existing["prompt_used"] = promptUsed
		}
		return existing, nil
	}

	// Ephemeral purge: the dispatch annotation carries the flag. Download
	// outputs locally first (cloud copies purge ~1h after completion), then
	// explicitly DELETE the cloud output assets: the per-request purge flag
	// is the platform mechanism, the DELETE is defense in depth. Source
	// depth assets (user library inputs) are never touched — only the
	// frames this operation generated.
	var localPaths []string
	var purged []string
	if disp := findLensAnnotation(s.ledger, sessionID, opID, false); disp != nil {
		if purge, _ := disp["ephemeral_purge"].(bool); purge && len(imageURLs) > 0 {
			if dir, err := artifactsDir(); err == nil {
				opDir := filepath.Join(dir, opID)
				if err := os.MkdirAll(opDir, 0o700); err == nil {
					for i, u := range imageURLs {
						dst := filepath.Join(opDir, fmt.Sprintf("frame-%d.png", i))
						if dlErr := downloadFile(u, dst, 60*time.Second); dlErr == nil {
							localPaths = append(localPaths, dst)
						}
					}
				}
			}
			if len(localPaths) == len(imageURLs) {
				for _, aid := range assetIDs {
					if aid == "" {
						continue
					}
					if derr := deleteAtlasAsset(apiBase, apiKey, aid); derr == nil {
						purged = append(purged, aid)
					}
				}
			}
		}
	}
	record := map[string]any{
		"ok": true, "done": true,
		"session_id":   sessionID,
		"operation_id": opID,
		"prompt_used":  promptUsed,
		"asset_urls":   imageURLs,
		"resolved":     true,
	}
	if len(localPaths) > 0 {
		record["local_paths"] = localPaths
		record["ephemeral_purged"] = true
	}
	if len(purged) > 0 {
		record["purged_assets"] = purged
	}
	_ = s.ledger.UpsertLensOperation(opID, sessionID, "lens", "resolved", imageURLs)
	_ = s.ledger.AppendEvent(sessionID, "annotation", map[string]any{
		"session_id":   sessionID,
		"text":         fmt.Sprintf("World Labs Atlas lens resolved: operation %s (%d frames)", opID, len(imageURLs)),
		"operation_id": opID,
		"prompt_used":  promptUsed,
		"asset_urls":   imageURLs,
		"local_paths":  localPaths,
		"resolved":     true,
	})
	return record, nil
}

// deleteAtlasAsset removes one project asset (ephemeral-purge defense in
// depth). A refusal is returned as error; callers keep the local copy and
// leave the cloud asset for the platform-side purge window.
func deleteAtlasAsset(apiBase, apiKey, assetID string) error {
	req, err := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/assets/%s", atlasBaseURL(apiBase), assetID), nil)
	if err != nil {
		return err
	}
	req.Header.Set("WLT-Api-Key", apiKey)
	client := egress.NewHTTPClient(15*time.Second, "atlas")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("asset delete rejected (%d)", resp.StatusCode)
	}
	return nil
}
