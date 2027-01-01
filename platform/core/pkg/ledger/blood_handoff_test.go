package ledger

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestGoBloodSchema37BidirectionalHandoff proves zero-loss bidirectional storage
// compatibility between Go kubonad (schema-37) and Blood kubonad-blood:
//  1. Go OpenLedger initializes a full 76-table schema-37 DB and appends an event.
//  2. Blood kubonad-blood opens that exact DB, verifies Go's event via /api/integrity,
//     appends a Blood event (/api/events), records a nullable non-shot QEC proof
//     (/api/qec/runs), serves SSE (/api/events/stream), and executes in-process BioAlign v2.
//  3. Go re-opens the exact DB and verifies PRAGMA integrity_check, PRAGMA foreign_key_check,
//     both ledger_events rows, transparency_leaves, and SQL NULL QEC metrics.
func TestGoBloodSchema37BidirectionalHandoff(t *testing.T) {
	bin := os.Getenv("KUBONAD_BLOOD_BIN")
	if bin == "" {
		t.Skip("KUBONAD_BLOOD_BIN not set; run via scripts/blood-parity-check.sh or set KUBONAD_BLOOD_BIN")
	}
	if _, err := os.Stat(bin); err != nil {
		t.Fatalf("KUBONAD_BLOOD_BIN %q not found: %v", bin, err)
	}

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "handoff-schema37.db")

	// Phase 1: Go creates genuine schema-37 database and appends an event.
	l1, err := OpenLedger(dbPath)
	if err != nil {
		t.Fatalf("Go OpenLedger phase 1 failed: %v", err)
	}
	if err := l1.AppendEvent("sess-handoff", "annotation", map[string]any{
		"source":   "go-kubonad",
		"molecule": "H2",
	}); err != nil {
		_ = l1.Close()
		t.Fatalf("Go AppendEvent failed: %v", err)
	}
	if err := l1.Close(); err != nil {
		t.Fatalf("Go Close phase 1 failed: %v", err)
	}

	// Pick a free ephemeral localhost port.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("pick ephemeral port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	tok := "kbt_go_blood_handoff_token_0123456789"
	contractsDir, _ := filepath.Abs(filepath.Join("..", "..", "..", "contracts"))
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(),
		fmt.Sprintf("KUBONA_BLOOD_DB=%s", dbPath),
		fmt.Sprintf("KUBONA_BLOOD_PORT=%d", port),
		fmt.Sprintf("KUBONA_API_TOKEN=%s", tok),
		fmt.Sprintf("KUBONA_CONTRACTS_DIR=%s", contractsDir),
	)
	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf
	if err := cmd.Start(); err != nil {
		t.Fatalf("start kubonad-blood: %v", err)
	}
	stopped := false
	stopBlood := func() {
		if stopped {
			return
		}
		stopped = true
		_ = cmd.Process.Signal(syscall.SIGTERM)
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	}
	defer stopBlood()

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	client := &http.Client{Timeout: 5 * time.Second}

	ready := false
	for i := 0; i < 50; i++ {
		resp, err := client.Get(baseURL + "/api/health")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("kubonad-blood did not become ready on %s; logs:\n%s", baseURL, outBuf.String())
	}

	doJSON := func(method, path string, payload any, auth bool) (int, map[string]any) {
		t.Helper()
		var body io.Reader
		if payload != nil {
			raw, err := json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal payload: %v", err)
			}
			body = bytes.NewReader(raw)
		}
		req, err := http.NewRequest(method, baseURL+path, body)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		if auth {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out
	}

	// Phase 2a: Blood /api/ready, /api/crypto/policy (real CycloneDX 1.7 CBOM), and /api/integrity.
	st, readyDoc := doJSON(http.MethodGet, "/api/ready", nil, false)
	if st != http.StatusOK || readyDoc["ready"] != true {
		t.Fatalf("unexpected /api/ready: status=%d body=%+v", st, readyDoc)
	}
	st, polDoc := doJSON(http.MethodGet, "/api/crypto/policy", nil, false)
	if st != http.StatusOK || polDoc["pqc_tls13_0x11ec"] != true {
		t.Fatalf("unexpected /api/crypto/policy: status=%d body=%+v", st, polDoc)
	}
	cbom, _ := polDoc["cbom"].(map[string]any)
	if cbom["available"] != true || cbom["bom_format"] != "CycloneDX" || cbom["spec_version"] != "1.7" {
		t.Fatalf("unexpected CBOM in /api/crypto/policy: %+v", cbom)
	}
	st, integ := doJSON(http.MethodGet, "/api/integrity", nil, false)
	if st != http.StatusOK || integ["sqlite_ok"] != true || integ["foreign_keys_ok"] != true {
		t.Fatalf("unexpected /api/integrity: status=%d body=%+v", st, integ)
	}
	if got := int(integ["event_count"].(float64)); got != 1 {
		t.Fatalf("expected Blood to see Go's 1 event, got %d", got)
	}

	// Phase 2a+: Blood enqueues a durable job in Go's schema-37 jobs table (FK-safe).
	st, jobResp := doJSON(http.MethodPost, "/api/jobs", map[string]any{
		"id":          "blood_job_handoff_1",
		"session_id":  "sess-handoff",
		"tenant_id":   "default",
		"job_type":    "classical_anchor",
		"params_json": `{"molecule":"H2","bond_distance":0.735}`,
		"request_id":  "req-handoff-1",
	}, true)
	if st != http.StatusCreated || jobResp["status"] != "JOB_STATUS_QUEUED" {
		t.Fatalf("Blood POST /api/jobs failed: status=%d body=%+v", st, jobResp)
	}
	st, jobsSum := doJSON(http.MethodGet, "/api/jobs", nil, false)
	if st != http.StatusOK || int(jobsSum["queued"].(float64)) != 1 {
		t.Fatalf("Blood GET /api/jobs unexpected: status=%d body=%+v", st, jobsSum)
	}

	// Phase 2b: Blood refuses unauthenticated event write, accepts authenticated write.
	st, _ = doJSON(http.MethodPost, "/api/events", map[string]any{
		"session_id": "sess-handoff", "tenant_id": "default", "event_type": "blood_unauth", "payload_json": "{}",
	}, false)
	if st != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthenticated POST /api/events, got %d", st)
	}
	st, evResp := doJSON(http.MethodPost, "/api/events", map[string]any{
		"session_id":   "sess-handoff",
		"tenant_id":    "default",
		"event_type":   "annotation",
		"payload_json": `{"source":"kubonad-blood","verified":true}`,
	}, true)
	if st != http.StatusCreated || evResp["ok"] != true {
		t.Fatalf("Blood POST /api/events failed: status=%d body=%+v", st, evResp)
	}

	// Phase 2c: Blood inserts a schema-36/37 nullable non-shot QEC proof.
	st, qecResp := doJSON(http.MethodPost, "/api/qec/runs", map[string]any{
		"run_id":             "blood_qec_proof_1",
		"session_id":         "sess-handoff",
		"kind":               "distance_proof",
		"code_name":          "rotated_surface_d3",
		"d_kind":             "exact",
		"has_shots":          false,
		"shots":              0,
		"logical_error_rate": 0.0,
		"ci_low":             0.0,
		"ci_high":            0.0,
	}, true)
	if st != http.StatusCreated || qecResp["metrics_null"] != true {
		t.Fatalf("Blood POST /api/qec/runs failed: status=%d body=%+v", st, qecResp)
	}

	// Phase 2d: Blood SSE stream reports event_count:2 with text/event-stream.
	sseResp, err := client.Get(baseURL + "/api/events/stream")
	if err != nil {
		t.Fatalf("GET /api/events/stream failed: %v", err)
	}
	sseBytes, _ := io.ReadAll(sseResp.Body)
	_ = sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK || !strings.Contains(sseResp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("unexpected SSE headers: status=%d ct=%q", sseResp.StatusCode, sseResp.Header.Get("Content-Type"))
	}
	if !strings.Contains(string(sseBytes), `"event_count":2`) {
		t.Fatalf("expected SSE body to contain event_count:2, got %q", string(sseBytes))
	}

	// Phase 2e: Blood in-process BioAlign v2 rigid alignment endpoint.
	helix := [][]float64{
		{0, 0, 0}, {3.8, 0, 0}, {5.2, 3.5, 0.4}, {2.0, 5.1, 1.8},
		{0.1, 2.3, 3.2}, {3.7, 1.1, 4.1}, {6.1, 4.0, 5.0}, {3.0, 6.2, 6.1},
	}
	st, bioResp := doJSON(http.MethodPost, "/api/bio/align", map[string]any{
		"query":          helix,
		"target":         helix,
		"alignment_mode": "rigid",
	}, true)
	if st != http.StatusOK || bioResp["ok"] != true {
		t.Fatalf("Blood POST /api/bio/align failed: status=%d body=%+v", st, bioResp)
	}
	if tm := bioResp["tm_score_query"].(float64); tm < 0.99 {
		t.Fatalf("expected rigid self-alignment tm_score_query >= 0.99, got %f", tm)
	}

	// Stop Blood cleanly so its flock is released before Go re-opens.
	stopBlood()

	// Phase 3: Go re-opens the exact schema-37 DB and verifies all rows & invariants.
	l2, err := OpenLedger(dbPath)
	if err != nil {
		t.Fatalf("Go OpenLedger phase 3 failed: %v", err)
	}
	defer l2.Close()

	var ic string
	if err := l2.DB().QueryRow(`PRAGMA integrity_check`).Scan(&ic); err != nil || ic != "ok" {
		t.Fatalf("PRAGMA integrity_check failed: err=%v ic=%q", err, ic)
	}
	fkRows, err := l2.DB().Query(`PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatalf("PRAGMA foreign_key_check query failed: %v", err)
	}
	defer fkRows.Close()
	if fkRows.Next() {
		t.Fatalf("PRAGMA foreign_key_check reported foreign key violation after Blood handoff")
	}

	var totalEvents int
	if err := l2.DB().QueryRow(`SELECT COUNT(*) FROM ledger_events`).Scan(&totalEvents); err != nil || totalEvents != 2 {
		t.Fatalf("expected 2 ledger_events after Go+Blood handoff, got %d (err=%v)", totalEvents, err)
	}
	var bloodLeaves int
	if err := l2.DB().QueryRow(`SELECT COUNT(*) FROM transparency_leaves`).Scan(&bloodLeaves); err != nil || bloodLeaves < 1 {
		t.Fatalf("expected transparency_leaves >= 1 after Blood append, got %d (err=%v)", bloodLeaves, err)
	}

	var (
		ler   sql.NullFloat64
		ciLow sql.NullFloat64
		ciHi  sql.NullFloat64
		shots int
		kind  string
	)
	if err := l2.DB().QueryRow(
		`SELECT logical_error_rate, ci_low, ci_high, shots, kind FROM qec_runs WHERE run_id = 'blood_qec_proof_1'`,
	).Scan(&ler, &ciLow, &ciHi, &shots, &kind); err != nil {
		t.Fatalf("Go failed to read Blood qec_runs row: %v", err)
	}
	if ler.Valid || ciLow.Valid || ciHi.Valid || shots != 0 || kind != "distance_proof" {
		t.Fatalf("schema-36/37 nullable invariant broken: ler=%+v ciLow=%+v ciHi=%+v shots=%d kind=%q", ler, ciLow, ciHi, shots, kind)
	}

	var jobStatus string
	if err := l2.DB().QueryRow(`SELECT status FROM jobs WHERE id = 'blood_job_handoff_1'`).Scan(&jobStatus); err != nil || jobStatus != "JOB_STATUS_QUEUED" {
		t.Fatalf("Go failed to read Blood jobs row: status=%q err=%v", jobStatus, err)
	}
}

// TestGoBloodSchema37CrossOpenSoak1000Plus1000 verifies the Phase 3 exit gate:
// 1,000 Go ledger writes + 1,000 Blood ledger writes across Go -> Blood -> Go
// handoffs on the exact same schema-37 SQLite DB with 0 integrity or FK failures.
func TestGoBloodSchema37CrossOpenSoak1000Plus1000(t *testing.T) {
	bin := os.Getenv("KUBONAD_BLOOD_BIN")
	if bin == "" {
		t.Skip("KUBONAD_BLOOD_BIN not set")
	}
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "soak-2000-schema37.db")

	// 1. Go writes 1,000 schema-37 events.
	l1, err := OpenLedger(dbPath)
	if err != nil {
		t.Fatalf("Go OpenLedger soak start: %v", err)
	}
	for i := 0; i < 1000; i++ {
		if err := l1.AppendEvent("sess-soak", "annotation", map[string]any{
			"source": "go-soak",
			"seq":    i,
		}); err != nil {
			_ = l1.Close()
			t.Fatalf("Go AppendEvent #%d failed: %v", i, err)
		}
	}
	if err := l1.Close(); err != nil {
		t.Fatalf("Go Close soak phase 1: %v", err)
	}

	// 2. Start kubonad-blood on that exact DB and write 1,000 events via POST /api/events.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("pick ephemeral port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	tok := "kbt_soak_2000_token_0123456789abcdef"
	contractsDir, _ := filepath.Abs(filepath.Join("..", "..", "..", "contracts"))
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(),
		fmt.Sprintf("KUBONA_BLOOD_DB=%s", dbPath),
		fmt.Sprintf("KUBONA_BLOOD_PORT=%d", port),
		fmt.Sprintf("KUBONA_API_TOKEN=%s", tok),
		fmt.Sprintf("KUBONA_CONTRACTS_DIR=%s", contractsDir),
	)
	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf
	if err := cmd.Start(); err != nil {
		t.Fatalf("start kubonad-blood soak: %v", err)
	}
	stopped := false
	stopBlood := func() {
		if stopped {
			return
		}
		stopped = true
		_ = cmd.Process.Signal(syscall.SIGTERM)
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	}
	defer stopBlood()

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	client := &http.Client{Timeout: 5 * time.Second}
	ready := false
	for i := 0; i < 50; i++ {
		if resp, err := client.Get(baseURL + "/api/health"); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("kubonad-blood soak not ready; logs:\n%s", outBuf.String())
	}

	for i := 0; i < 1000; i++ {
		body := fmt.Sprintf(`{"session_id":"sess-soak","tenant_id":"default","event_type":"annotation","payload_json":"{\"seq\":%d,\"source\":\"blood-soak\"}"}`, i)
		req, err := http.NewRequest(http.MethodPost, baseURL+"/api/events", strings.NewReader(body))
		if err != nil {
			t.Fatalf("new req #%d: %v", i, err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("Blood POST /api/events #%d failed: %v", i, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("Blood POST /api/events #%d status=%d", i, resp.StatusCode)
		}
	}
	stopBlood()

	// 3. Go re-opens and verifies all 2,000 events, integrity, and foreign keys.
	l2, err := OpenLedger(dbPath)
	if err != nil {
		t.Fatalf("Go OpenLedger soak verify: %v", err)
	}
	defer l2.Close()

	var ic string
	if err := l2.DB().QueryRow(`PRAGMA integrity_check`).Scan(&ic); err != nil || ic != "ok" {
		t.Fatalf("PRAGMA integrity_check after 2000-event soak failed: err=%v ic=%q", err, ic)
	}
	fkRows, err := l2.DB().Query(`PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatalf("PRAGMA foreign_key_check failed: %v", err)
	}
	defer fkRows.Close()
	if fkRows.Next() {
		t.Fatalf("PRAGMA foreign_key_check reported violation after 2000-event soak")
	}
	var total int
	if err := l2.DB().QueryRow(`SELECT COUNT(*) FROM ledger_events`).Scan(&total); err != nil || total != 2000 {
		t.Fatalf("expected 2000 ledger_events (1000 Go + 1000 Blood), got %d (err=%v)", total, err)
	}
}
