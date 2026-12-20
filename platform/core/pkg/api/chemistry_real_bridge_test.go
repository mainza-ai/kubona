package api_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/api"
	"github.com/mainza-ai/kubona/core/pkg/jobs"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
	"github.com/mainza-ai/kubona/core/pkg/session"
	"github.com/mainza-ai/kubona/core/pkg/supervisor"
	"github.com/mainza-ai/kubona/core/pkg/watchdog"
	pb "github.com/mainza-ai/kubona/core/proto"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// bridgeTokenAuth mirrors cmd/kubonad's outbound bridge token credential for
// the real-process integration test (unary authorization metadata only).
type bridgeTokenAuth string

func (c bridgeTokenAuth) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return map[string]string{"authorization": "Bearer " + string(c)}, nil
}

func (bridgeTokenAuth) RequireTransportSecurity() bool { return false }

func realBridgePython(t *testing.T) (string, string) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	// platform/.venv/bin/python (uv sync in CI and local dev); fall back to
	// PATH python3 so the test fails clearly rather than silently skipping.
	candidates := []string{
		filepath.Join(root, ".venv", "bin", "python"),
	}
	for _, cand := range candidates {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand, filepath.Join(root, "bridge")
		}
	}
	if py, err := exec.LookPath("python3"); err == nil {
		return py, filepath.Join(root, "bridge")
	}
	t.Fatal("real bridge test requires platform/.venv/bin/python or python3 on PATH")
	return "", ""
}

func startRealBridgeProcess(t *testing.T) (addr, token string) {
	t.Helper()
	py, bridgeDir := realBridgePython(t)
	root := filepath.Dir(bridgeDir)
	// Reserve one loopback port, then hand it to the real bridge process.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	tokenBytes := make([]byte, 8)
	if _, err := rand.Read(tokenBytes); err != nil {
		t.Fatal(err)
	}
	token = "real-bridge-" + hex.EncodeToString(tokenBytes)
	stateDir := t.TempDir()
	script := fmt.Sprintf(
		"import server, sys\n"+
			"s = server.serve(port=%d, bind='127.0.0.1', token=%q)\n"+
			"s.wait_for_termination()\n", port, token)
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, py, "-u", "-c", script)
	cmd.Dir = bridgeDir
	env := append([]string{}, os.Environ()...)
	env = append(env,
		"KUBONA_ENV=development",
		"KUBONA_STATE_DIR="+stateDir,
		"PYTHONPATH="+root+string(os.PathListSeparator)+bridgeDir,
		"KUBONA_BRIDGE_TOKEN="+token,
		"PYTHONUNBUFFERED=1",
	)
	cmd.Env = env
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start real python bridge: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			_ = cmd.Process.Signal(syscall.SIGKILL)
			<-done
		}
	})
	deadline := time.Now().Add(25 * time.Second)
	for {
		conn, derr := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 200*time.Millisecond)
		if derr == nil {
			_ = conn.Close()
			break
		}
		select {
		case werr := <-done:
			t.Fatalf("real bridge exited before listening (%v): %s", werr, out.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("real bridge did not listen on 127.0.0.1:%d: %s", port, out.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Sprintf("127.0.0.1:%d", port), token
}

// TestChemistryProtocolCheckAndMLIPThroughRealBridgeProcess is the L-03
// integration gate: a real Python gRPC bridge process (token-authenticated),
// dialed over TCP by the Go jobs runner, through the real Go HTTP mux and
// bearer-gated chemistry routes. No fake bridge handler is involved.
func TestChemistryProtocolCheckAndMLIPThroughRealBridgeProcess(t *testing.T) {
	addr, bridgeToken := startRealBridgeProcess(t)

	conn, err := grpc.NewClient(addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithPerRPCCredentials(bridgeTokenAuth(bridgeToken)),
	)
	if err != nil {
		t.Fatalf("dial real bridge: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	client := pb.NewQuantumBridgeServiceClient(conn)

	// Probe that the real bridge is authenticated and serving RunExperiment.
	probeCtx, probeCancel := context.WithTimeout(context.Background(), 10*time.Second)
	_, probeErr := client.RunExperiment(probeCtx, &pb.ExperimentRequest{
		SpecJson:  `{"kind":"chemistry_protocol_check","points":[{"active_space_policy_hash":"` + strings.Repeat("a", 64) + `"}]}`,
		SessionId: "real-bridge-probe",
	})
	probeCancel()
	if probeErr != nil {
		t.Fatalf("real bridge RunExperiment probe failed: %v", probeErr)
	}

	apiToken := "real-bridge-http-token"
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBONA_ENV", "production")
	t.Setenv("KUBONA_ALLOW_STATIC_API_TOKEN", "1")
	t.Setenv("KUBONA_API_TOKEN", apiToken)
	t.Setenv("KUBONA_SECRET_KEY", strings.Repeat("ab", 32))
	t.Setenv("KUBONA_REVIEWER_PRIVKEY_HEX", hex.EncodeToString(seed))
	t.Setenv("KUBONA_STATE_DIR", t.TempDir())

	l, err := ledger.OpenLedger(filepath.Join(t.TempDir(), "real-bridge.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	sm := session.NewManager(l)
	jr := jobs.NewRunner(l, client, 1)
	sup := supervisor.NewSupervisor(l)
	wd := watchdog.NewTaskWatchdog(l, sup)
	srv := api.NewServer(l, sm, jr, sup, wd)
	h := srv.Handler()

	post := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+apiToken)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}

	policyHash := strings.Repeat("a", 64)
	// Consistent points -> 200 envelope with success/ok/consistent/allowed.
	w := post("/api/chemistry/protocol-check",
		`{"points":[{"active_space_policy_hash":"`+policyHash+`"},{"active_space_policy_hash":"`+policyHash+`"}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("protocol-check consistent status=%d body=%s", w.Code, w.Body.String())
	}
	var consistent map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &consistent); err != nil {
		t.Fatal(err)
	}
	if consistent["success"] != true || consistent["ok"] != true || consistent["consistent"] != true || consistent["allowed"] != true {
		t.Fatalf("protocol-check consistent envelope=%v", consistent)
	}

	// Inconsistent policy -> still a 200 check envelope, ok=false with
	// protocol_diff requiring approval (not a 5xx/transport failure).
	w = post("/api/chemistry/protocol-check",
		`{"points":[{"active_space_policy_hash":"`+policyHash+`"},{"active_space_policy_hash":"`+strings.Repeat("b", 64)+`"}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("protocol-check mismatch status=%d body=%s", w.Code, w.Body.String())
	}
	var mismatch map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &mismatch); err != nil {
		t.Fatal(err)
	}
	if mismatch["success"] != true || mismatch["ok"] != false || mismatch["error_code"] != "protocol_diff_unapproved" {
		t.Fatalf("protocol-check mismatch envelope=%v", mismatch)
	}
	diff, _ := mismatch["protocol_diff"].(map[string]any)
	if diff["requires_approval"] != true {
		t.Fatalf("protocol-check mismatch must require approval: %v", mismatch)
	}

	// Malformed check input remains a typed 4xx refusal from the real bridge.
	w = post("/api/chemistry/protocol-check", `{"points":[{"energy":-1}]}`)
	if w.Code < 400 || w.Code >= 500 {
		t.Fatalf("malformed protocol-check must be 4xx, got %d body=%s", w.Code, w.Body.String())
	}

	graphs := make([]map[string]any, 0, 4)
	for i, r := range []float64{0.6, 0.8, 1.0, 1.2} {
		graphs = append(graphs, map[string]any{
			"id": fmt.Sprintf("g%d", i), "coords": [][]float64{{0, 0, 0}, {0, 0, r}}, "charges": []int{1, 1},
		})
	}
	mlipBody, _ := json.Marshal(map[string]any{
		"train_graphs":     graphs,
		"train_energies":   []float64{-0.98, -1.10, -1.12, -1.07},
		"candidate_graphs": []map[string]any{{"id": "c", "coords": [][]float64{{0, 0, 0}, {0, 0, 0.9}}, "charges": []int{1, 1}}},
	})
	w = post("/api/chemistry/mlip-screen", string(mlipBody))
	if w.Code != http.StatusOK {
		body, _ := io.ReadAll(w.Body)
		t.Fatalf("mlip-screen status=%d body=%s", w.Code, body)
	}
	var mlip map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &mlip); err != nil {
		t.Fatal(err)
	}
	if mlip["success"] != true || mlip["ok"] != true || mlip["kind"] != "chemistry_mlip_screening" {
		t.Fatalf("mlip-screen envelope=%v", mlip)
	}
	if mlip["advisory_only"] != true || mlip["claimable"] != false {
		t.Fatalf("mlip-screen must stay advisory/non-claimable: %v", mlip)
	}
	preds, _ := mlip["predictions"].([]any)
	if len(preds) != 1 {
		t.Fatalf("mlip-screen expected 1 prediction, got %v", mlip["predictions"])
	}
}
