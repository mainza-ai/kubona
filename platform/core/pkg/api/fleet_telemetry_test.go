package api_test

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestFleetUDSLivenessRequiresADial(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()

	// macOS caps unix socket paths near 104 bytes; the test temp dir is longer.
	sock := fmt.Sprintf("/tmp/kubona-fleet-%d.sock", time.Now().UnixNano())
	t.Cleanup(func() { _ = os.Remove(sock) })
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	_ = l.Close() // leaves a stale socket file behind
	t.Setenv("KUBONA_BRIDGE_SOCKET", "unix://"+sock)

	req := httptest.NewRequest(http.MethodGet, "/api/fleet", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("fleet = %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Backends []map[string]any `json:"backends"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var status string
	for _, row := range resp.Backends {
		if row["name"] == "local_simulator" {
			status, _ = row["status"].(string)
		}
	}
	if status != "DEGRADED" {
		t.Fatalf("stale socket must read DEGRADED, got %q", status)
	}
}

func TestFleetReportsProfileCoherenceAndRateCard(t *testing.T) {
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	h := srv.Handler()
	req := httptest.NewRequest(http.MethodGet, "/api/fleet", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("fleet = %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Backends []map[string]any `json:"backends"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var ibm map[string]any
	for _, row := range resp.Backends {
		if row["provider"] == "ibm-qiskit" {
			ibm = row
		}
	}
	if ibm == nil {
		t.Fatal("ibm-qiskit row missing")
	}
	t1, ok := ibm["avg_t1_us"].(float64)
	if !ok || t1 <= 0 {
		t.Fatalf("profiled device must report numeric T1, got %#v", ibm["avg_t1_us"])
	}
	t2, ok := ibm["avg_t2_us"].(float64)
	if !ok || t2 <= 0 {
		t.Fatalf("profiled device must report numeric T2, got %#v", ibm["avg_t2_us"])
	}
	// A reviewed rate-card row must surface a price field, not null.
	if _, has := ibm["cost_per_second"]; !has {
		if _, hasShot := ibm["cost_per_shot"]; !hasShot {
			t.Fatalf("rate card yields neither cost_per_second nor cost_per_shot: %#v", ibm)
		}
	}
}
