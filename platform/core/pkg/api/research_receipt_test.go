package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResearchReceiptSealsReplayVerifiedIdempotentReceipt(t *testing.T) {
	s, cleanup := setupTestServer(t)
	defer cleanup()
	h := s.Handler()

	create := httptest.NewRequest(http.MethodPost, "/api/sessions", strings.NewReader(`{"title":"pra receipt","target_molecule":"H2","fresh":true}`))
	create.Header.Set("Authorization", "Bearer test-token")
	createW := httptest.NewRecorder()
	h.ServeHTTP(createW, create)
	if createW.Code != http.StatusCreated {
		t.Fatalf("create session: %d %s", createW.Code, createW.Body.String())
	}
	var sess struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(createW.Body.Bytes(), &sess); err != nil || sess.ID == "" {
		t.Fatalf("parse session: %v %s", err, createW.Body.String())
	}

	body := `{"kind":"conformal","payload":{"residuals":[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20],"alpha":0.1,"predictions":[10]},"session_id":"` + sess.ID + `","request_id":"ui-pra-receipt-1","seal_receipt":true}`
	post := func(reqBody string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/research/run", strings.NewReader(reqBody))
		req.Header.Set("Authorization", "Bearer test-token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	first := post(body)
	if first.Code != http.StatusOK {
		t.Fatalf("seal receipt: %d %s", first.Code, first.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(first.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	receipt, ok := out["pra_receipt"].(map[string]any)
	if !ok {
		t.Fatalf("missing pra_receipt: %v", out)
	}
	if receipt["schema"] != "kubona.pra.receipt/v1" || receipt["replay_verified"] != true {
		t.Fatalf("receipt schema/replay wrong: %v", receipt)
	}
	for _, field := range []string{"receipt_id", "input_sha256", "result_sha256", "replay_sha256", "ledger_entry_hash", "receipt_url"} {
		if v, _ := receipt[field].(string); len(v) < 16 {
			t.Fatalf("receipt %s missing/short: %v", field, receipt[field])
		}
	}
	if receipt["result_sha256"] != receipt["replay_sha256"] {
		t.Fatalf("replay hash differs: %v", receipt)
	}
	if receipt["authority"] != "computation_only" {
		t.Fatalf("authority = %v", receipt["authority"])
	}
	ledgerEventID, ok := receipt["ledger_event_id"].(float64)
	if !ok || ledgerEventID <= 0 {
		t.Fatalf("ledger_event_id missing: %v", receipt["ledger_event_id"])
	}

	// The idempotency receipt is readable through the existing operations link.
	opReq := httptest.NewRequest(http.MethodGet, "/api/operations/ui-pra-receipt-1?session_id="+sess.ID, nil)
	opReq.Header.Set("Authorization", "Bearer test-token")
	opW := httptest.NewRecorder()
	h.ServeHTTP(opW, opReq)
	if opW.Code != http.StatusOK {
		t.Fatalf("operation receipt lookup: %d %s", opW.Code, opW.Body.String())
	}
	var opBody map[string]any
	if err := json.Unmarshal(opW.Body.Bytes(), &opBody); err != nil {
		t.Fatal(err)
	}
	if opBody["status"] != "complete" || opBody["disposition"] != "applied" {
		t.Fatalf("operation receipt state wrong: %v", opBody)
	}
	stored, _ := opBody["receipt"].(map[string]any)
	storedReceipt, _ := stored["pra_receipt"].(map[string]any)
	if storedReceipt["receipt_id"] != receipt["receipt_id"] {
		t.Fatalf("operation receipt did not retain pra_receipt: %v", opBody)
	}

	// Same request_id + same content replays the sealed response byte-identically.
	replay := post(body)
	if replay.Code != http.StatusOK || replay.Header().Get("X-Idempotent-Replay") != "true" {
		t.Fatalf("idempotent replay: %d replay=%q body=%s", replay.Code, replay.Header().Get("X-Idempotent-Replay"), replay.Body.String())
	}
	if replay.Body.String() != first.Body.String() {
		t.Fatalf("replayed receipt changed\nfirst=%s\nreplay=%s", first.Body.String(), replay.Body.String())
	}

	// Same request_id with different content is refused, never silently re-sealed.
	conflictBody := `{"kind":"conformal","payload":{"residuals":[2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21],"alpha":0.1,"predictions":[10]},"session_id":"` + sess.ID + `","request_id":"ui-pra-receipt-1","seal_receipt":true}`
	if conflict := post(conflictBody); conflict.Code != http.StatusConflict {
		t.Fatalf("different content same request_id: %d %s", conflict.Code, conflict.Body.String())
	}

	// The sealed event is in the session ledger with the expected payload contract.
	evReq := httptest.NewRequest(http.MethodGet, "/api/events?session_id="+sess.ID+"&limit=200", nil)
	evReq.Header.Set("Authorization", "Bearer test-token")
	evW := httptest.NewRecorder()
	h.ServeHTTP(evW, evReq)
	if evW.Code != http.StatusOK {
		t.Fatalf("events: %d %s", evW.Code, evW.Body.String())
	}
	var events struct {
		Events []struct {
			EventType string         `json:"event_type"`
			Payload   map[string]any `json:"payload"`
		} `json:"events"`
	}
	if err := json.Unmarshal(evW.Body.Bytes(), &events); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range events.Events {
		if ev.EventType == "pra_run_sealed" && ev.Payload["receipt_id"] == receipt["receipt_id"] {
			found = ev.Payload["replay_verified"] == true && ev.Payload["kind"] == "conformal"
		}
	}
	if !found {
		t.Fatalf("pra_run_sealed event missing/wrong: %+v", events.Events)
	}

	// Non-pure operations are refused before any receipt claim or compute.
	bad := post(`{"kind":"negatives_add","payload":{"item":{"cause":"other","summary":"x"}},"session_id":"` + sess.ID + `","request_id":"ui-pra-receipt-2","seal_receipt":true}`)
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "receipt_unsupported_kind") {
		t.Fatalf("non-pure receipt must refuse: %d %s", bad.Code, bad.Body.String())
	}
	// Wall-clock-dependent workers cannot be deterministic replay-sealed.
	for _, kind := range []string{"qec_lab", "coset_ensemble", "benchmark"} {
		nondet := post(`{"kind":"` + kind + `","payload":{},"session_id":"` + sess.ID + `","request_id":"ui-pra-receipt-nd-` + kind + `","seal_receipt":true}`)
		if nondet.Code != http.StatusBadRequest || !strings.Contains(nondet.Body.String(), "receipt_unsupported_kind") {
			t.Fatalf("nondeterministic %s receipt must refuse: %d %s", kind, nondet.Code, nondet.Body.String())
		}
	}
}
