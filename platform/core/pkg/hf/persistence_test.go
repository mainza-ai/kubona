package hf_test

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/hf"
	"github.com/mainza-ai/kubona/core/pkg/ledger"
)

func TestDownloadsPersistAcrossClientRestart(t *testing.T) {
	resolve := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("weights"))
	}))
	defer resolve.Close()
	hf.HFResolveBase = resolve.URL
	l, err := ledger.OpenLedger(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatalf("ledger: %v", err)
	}
	defer l.Close()
	dir := t.TempDir()
	client := hf.NewHubClientWithDB(dir, l.DB())
	task, err := client.StartDownload("org/model", "model.gguf")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	var done *hf.HFDownloadTask
	for i := 0; i < 100; i++ {
		got, gerr := client.GetDownload(task.TaskID)
		if gerr == nil && got.Status == "completed" {
			done = got
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if done == nil {
		t.Fatalf("download never completed: %+v", task)
	}
	// Restart: a fresh client over the same DB/storage must keep id + sha256.
	restarted := hf.NewHubClientWithDB(dir, l.DB())
	got, err := restarted.GetDownload(task.TaskID)
	if err != nil {
		t.Fatalf("get after restart: %v", err)
	}
	if got.TaskID != task.TaskID || got.Status != "completed" || got.SHA256 != done.SHA256 || got.SHA256 == "" {
		t.Fatalf("restart lost task identity/hash: %+v vs %+v", got, done)
	}
}
