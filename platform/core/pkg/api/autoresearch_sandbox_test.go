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

func TestHarnessesReportsLiveSandboxd(t *testing.T) {
	sock := fmt.Sprintf("/tmp/kubona-sbx-%d.sock", time.Now().UnixNano())
	t.Cleanup(func() { _ = os.Remove(sock) })
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"available": true, "runtime": "runsc", "image": "kubona-quantum-runner:1.2.0",
		})
	})
	mux.HandleFunc("/livez", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	server := httptest.NewUnstartedServer(mux)
	server.Listener.Close()
	server.Listener = listener
	server.Start()
	defer server.Close()

	t.Setenv("KUBONA_SANDBOX_SOCKET", sock)
	t.Setenv("KUBONA_SANDBOX_RUNTIME", "runsc")
	srv, cleanup := setupTestRoutesServer(t)
	defer cleanup()
	req := httptest.NewRequest(http.MethodGet, "/api/autoresearch/harnesses", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("harnesses = %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		DockerRunner struct {
			Available bool   `json:"available"`
			Mode      string `json:"mode"`
			Runtime   string `json:"runtime"`
		} `json:"docker_runner"`
	}
	if err := json.NewDecoder(w.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !resp.DockerRunner.Available || resp.DockerRunner.Mode != "sandboxd" || resp.DockerRunner.Runtime != "runsc" {
		t.Fatalf("sandbox diagnostics = %+v", resp.DockerRunner)
	}
}
