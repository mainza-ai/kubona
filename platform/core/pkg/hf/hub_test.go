package hf

import (
	"context"
	"encoding/hex"
	"fmt"
	kcrypto "github.com/mainza-ai/kubona/core/pkg/crypto"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestHubClientSearch(t *testing.T) {
	client := NewHubClient(t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	models, err := client.SearchModels(ctx, "qwen", "gguf", 5)
	if err != nil {
		t.Fatalf("search failed: %v", err)
	}
	if len(models) == 0 {
		t.Fatalf("expected at least 1 model in search results")
	}

	foundQwen := false
	for _, m := range models {
		if m.ID != "" && m.Author != "" {
			foundQwen = true
		}
		if m.Source == "fallback" && !m.Estimated {
			t.Fatalf("fallback model %q must be marked estimated", m.ID)
		}
		if m.Source != "live" && m.Source != "fallback" {
			t.Fatalf("model %q has no provenance source", m.ID)
		}
	}
	if !foundQwen {
		t.Errorf("expected valid model metadata")
	}
}

func TestHubClientModelDetails(t *testing.T) {
	client := NewHubClient(t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	detail, err := client.GetModelDetails(ctx, "Qwen/Qwen2.5-Coder-32B-Instruct-GGUF")
	if err != nil {
		t.Fatalf("failed to get model details: %v", err)
	}
	if detail.ID == "" || len(detail.Quantizations) == 0 {
		t.Fatalf("expected model details with quantizations: %+v", detail)
	}
	if detail.Source == "fallback" && !detail.Estimated {
		t.Fatalf("fallback details must be marked estimated: %+v", detail)
	}
}

func TestHubClientDownloads(t *testing.T) {
	// Keep the worker blocked in a local handler until CancelDownload fires.
	// The old test raced a real HuggingFace request: a fast network failure
	// could settle "failed" before the cancel, making the assertion flaky.
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)

	oldBase := HFResolveBase
	HFResolveBase = srv.URL
	defer func() { HFResolveBase = oldBase }()

	client := NewHubClient(t.TempDir())
	task, err := client.StartDownload("Qwen/test-tiny", "model.gguf")
	if err != nil {
		t.Fatalf("failed to start download: %v", err)
	}
	if task.TaskID == "" || task.Status != "downloading" {
		t.Fatalf("unexpected task state: %+v", task)
	}

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("download worker did not start")
	}

	downloads := client.ListDownloads()
	if len(downloads) != 1 {
		t.Fatalf("expected 1 task in list, got %d", len(downloads))
	}

	err = client.CancelDownload(task.TaskID)
	if err != nil {
		t.Fatalf("failed to cancel download: %v", err)
	}
	// Re-fetch: the StartDownload snapshot predates cancellation.
	current, err := client.GetDownload(task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Status != "cancelled" {
		t.Fatalf("expected cancelled status, got %s", current.Status)
	}
}

func TestHubClientRealDownloadBytes(t *testing.T) {
	payload := make([]byte, 256*1024)
	for i := range payload {
		payload[i] = byte(i * 31 % 251)
	}
	wantSHA := sha256Hex(payload)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/Qwen/test-tiny/resolve/main/tiny.gguf" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	oldBase := HFResolveBase
	HFResolveBase = srv.URL
	defer func() { HFResolveBase = oldBase }()

	client := NewHubClient(t.TempDir())
	task, err := client.StartDownload("Qwen/test-tiny", "tiny.gguf")
	if err != nil {
		t.Fatalf("StartDownload failed: %v", err)
	}
	// Poll snapshots: the StartDownload return predates worker writes.
	var settled *HFDownloadTask
	deadline := time.Now().Add(15 * time.Second)
	for {
		var err error
		settled, err = client.GetDownload(task.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if settled.Status != "downloading" && settled.Status != "pending" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("download never settled: %+v", settled)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if settled.Status != "completed" {
		t.Fatalf("expected completed, got %+v", settled)
	}
	if settled.SHA256 != wantSHA {
		t.Fatalf("SHA mismatch: got %s want %s", settled.SHA256, wantSHA)
	}
	if settled.BytesDownloaded != int64(len(payload)) {
		t.Fatalf("byte count mismatch: got %d want %d", settled.BytesDownloaded, len(payload))
	}
	if got, err := os.ReadFile(settled.LocalPath); err != nil || len(got) != len(payload) {
		t.Fatalf("local file missing or truncated: %v", err)
	}
}

func TestHubClientDownload404FailsHonestly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	oldBase := HFResolveBase
	HFResolveBase = srv.URL
	defer func() { HFResolveBase = oldBase }()

	client := NewHubClient(t.TempDir())
	task, err := client.StartDownload("Qwen/test-tiny", "missing.gguf")
	if err != nil {
		t.Fatalf("StartDownload failed: %v", err)
	}
	var settled *HFDownloadTask
	deadline := time.Now().Add(15 * time.Second)
	for {
		var err error
		settled, err = client.GetDownload(task.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if settled.Status != "downloading" && settled.Status != "pending" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("download never settled: %+v", settled)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if settled.Status != "failed" || settled.Error == "" {
		t.Fatalf("404 must fail honestly with an error: %+v", settled)
	}
	if _, statErr := os.Stat(settled.LocalPath); !os.IsNotExist(statErr) {
		t.Fatalf("failed download must not leave a weight file behind")
	}
}

func TestHubClientRejectsTraversal(t *testing.T) {
	client := NewHubClient(t.TempDir())
	for _, tc := range [][2]string{
		{"Qwen/x", "../../evil.gguf"},
		{"../x", "f.gguf"},
		{"", "f.gguf"},
		{"Qwen/x", ""},
		{"Qwen/x", "sub/dir.gguf"},
	} {
		if _, err := client.StartDownload(tc[0], tc[1]); err == nil {
			t.Fatalf("expected rejection for %q / %q", tc[0], tc[1])
		}
	}
}

func sha256Hex(b []byte) string {
	sum := kcrypto.HashSHA256(b)
	return hex.EncodeToString(sum[:])
}

func TestHubClientResumesRetainedPartWithRange(t *testing.T) {
	storage := t.TempDir()
	body := []byte("0123456789abcdef")
	partPath := filepath.Join(storage, "Qwen", "test-tiny", "model.gguf") + ".part"
	if err := os.MkdirAll(filepath.Dir(partPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(partPath, body[:6], 0o644); err != nil {
		t.Fatalf("seed part: %v", err)
	}
	var sawRange string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawRange = r.Header.Get("Range")
		if sawRange != "bytes=6-" {
			t.Errorf("Range = %q, want bytes=6-", sawRange)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes 6-%d/%d", len(body)-1, len(body)))
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(body)-6))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(body[6:])
	}))
	defer srv.Close()
	oldBase := HFResolveBase
	HFResolveBase = srv.URL
	defer func() { HFResolveBase = oldBase }()

	client := NewHubClient(storage)
	task, err := client.StartDownload("Qwen/test-tiny", "model.gguf")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		cur, gerr := client.GetDownload(task.TaskID)
		if gerr == nil && cur != nil && (cur.Status == "completed" || cur.Status == "failed" || cur.Status == "cancelled") {
			if cur.Status != "completed" {
				t.Fatalf("download settled %s: %s", cur.Status, cur.Error)
			}
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	got, err := os.ReadFile(filepath.Join(storage, "Qwen", "test-tiny", "model.gguf"))
	if err != nil || string(got) != string(body) {
		t.Fatalf("resumed file = %q (err %v), want full body", got, err)
	}
	if sawRange == "" {
		t.Fatal("no Range header reached the hub")
	}
}

func TestHubClientExpectedSHA256VerifiedAndMismatchRefused(t *testing.T) {
	payload := []byte("verified model weight bytes")
	wantSHA := sha256Hex(payload)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	oldBase := HFResolveBase
	HFResolveBase = srv.URL
	defer func() { HFResolveBase = oldBase }()
	wait := func(client *HubClient, task *HFDownloadTask) *HFDownloadTask {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			cur, err := client.GetDownload(task.TaskID)
			if err == nil && cur != nil && cur.Status != "downloading" && cur.Status != "pending" {
				return cur
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("download did not settle: %+v", task)
		return nil
	}
	// Matching pin completes and records the digest.
	c1 := NewHubClient(t.TempDir())
	if _, err := c1.StartDownloadWithExpectedSHA256("Qwen/test-tiny", "model.gguf", "not-hex"); err == nil {
		t.Fatal("malformed expected_sha256 must refuse synchronously")
	}
	task, err := c1.StartDownloadWithExpectedSHA256("Qwen/test-tiny", "model.gguf", wantSHA)
	if err != nil {
		t.Fatal(err)
	}
	settled := wait(c1, task)
	if settled.Status != "completed" || settled.SHA256 != wantSHA || settled.ExpectedSHA256 != wantSHA {
		t.Fatalf("pinned download should complete with digest: %+v", settled)
	}
	// Mismatched pin fails and leaves no weight file/partial.
	c2 := NewHubClient(t.TempDir())
	badTask, err := c2.StartDownloadWithExpectedSHA256("Qwen/test-tiny", "model.gguf", strings.Repeat("0", 64))
	if err != nil {
		t.Fatal(err)
	}
	badSettled := wait(c2, badTask)
	if badSettled.Status != "failed" || !strings.Contains(badSettled.Error, "sha256 mismatch") {
		t.Fatalf("mismatch must fail: %+v", badSettled)
	}
	if _, err := os.Stat(badSettled.LocalPath); !os.IsNotExist(err) {
		t.Fatalf("mismatch must not leave weight file behind: %v", err)
	}
	if _, err := os.Stat(badSettled.LocalPath + ".part"); !os.IsNotExist(err) {
		t.Fatalf("mismatch must remove tampered partial bytes: %v", err)
	}
}
