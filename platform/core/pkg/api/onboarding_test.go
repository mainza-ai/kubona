package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOnboardingChecklistReflectsRealConfiguration(t *testing.T) {
	srv, _, cleanup := replanHookTestServer(t, filepath.Join(t.TempDir(), "onboarding.db"))
	defer cleanup()
	h := srv.Handler()

	t.Setenv("KUBONA_ENV", "production")
	t.Setenv("KUBONA_SINGLE_LAB", "1")
	t.Setenv("KUBONA_API_TOKEN", "")
	t.Setenv("KUBONA_SECRET_KEY", "")
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "")
	t.Setenv("KUBONA_BACKUP_AGE_RECIPIENT", "")
	t.Setenv("KUBONA_BACKUP_HYBRID_RECIPIENTS", "")
	t.Setenv("KUBONA_BACKUP_PLAINTEXT_ACK", "")
	t.Setenv("KUBONA_OPENBAO_ADDR", "")
	t.Setenv("KUBONA_BACKUP_DIR", t.TempDir())

	read := func() map[string]any {
		req := httptest.NewRequest(http.MethodGet, "/api/onboarding/checklist", nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("checklist GET = %d: %s", w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	statusOf := func(out map[string]any, id string) string {
		items, _ := out["items"].([]any)
		for _, raw := range items {
			item, _ := raw.(map[string]any)
			if item["id"] == id {
				s, _ := item["status"].(string)
				return s
			}
		}
		return ""
	}

	out := read()
	if out["launch_ready"] != false {
		t.Fatalf("missing required config must not be launch_ready: %v", out)
	}
	if statusOf(out, "api_token") != "action_required" || statusOf(out, "secret_key") != "action_required" {
		t.Fatalf("missing token/secret must be action_required: %v", out["items"])
	}
	if statusOf(out, "backup") != "action_required" {
		t.Fatalf("missing backup recipient must be action_required: %v", out["items"])
	}
	if statusOf(out, "rate_card") != "ok" {
		t.Fatalf("embedded card should validate: %v", out["items"])
	}

	t.Setenv("KUBONA_API_TOKEN", "tok")
	t.Setenv("KUBONA_SECRET_KEY", "ab")
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "1")
	t.Setenv("KUBONA_BACKUP_AGE_RECIPIENT", "age1test")
	out = read()
	if statusOf(out, "api_token") != "ok" || statusOf(out, "backup") != "ok" {
		t.Fatalf("configured items should be ok: %v", out["items"])
	}
	if statusOf(out, "reviewer_key") != "warn" {
		t.Fatalf("ephemeral signer should warn: %v", out["items"])
	}
	if out["launch_ready"] != true {
		t.Fatalf("warnings only should be launch_ready: %v", out)
	}
}

func TestOnboardingChecklistRecognizesObservedEncryptedBackupArtifact(t *testing.T) {
	srv, _, cleanup := replanHookTestServer(t, filepath.Join(t.TempDir(), "onboarding-artifact.db"))
	defer cleanup()
	backupDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(backupDir, "kubona.db.backup-20261216T000000Z.kbenv"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBONA_ENV", "production")
	t.Setenv("KUBONA_SINGLE_LAB", "1")
	t.Setenv("KUBONA_API_TOKEN", "tok")
	t.Setenv("KUBONA_SECRET_KEY", "ab")
	t.Setenv("KUBONA_ALLOW_EPHEMERAL_SIGNER", "1")
	t.Setenv("KUBONA_BACKUP_AGE_RECIPIENT", "")
	t.Setenv("KUBONA_BACKUP_HYBRID_RECIPIENTS", "")
	t.Setenv("KUBONA_BACKUP_DIR", backupDir)
	req := httptest.NewRequest(http.MethodGet, "/api/onboarding/checklist", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("checklist = %d: %s", w.Code, w.Body.String())
	}
	var out struct {
		LaunchReady bool `json:"launch_ready"`
		Items       []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
			Detail string `json:"detail"`
		} `json:"items"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if !out.LaunchReady {
		t.Fatalf("observed encrypted backup + configured keys must be launch_ready: %s", w.Body.String())
	}
	for _, item := range out.Items {
		if item.ID == "backup" && (item.Status != "ok" || !strings.Contains(item.Detail, ".kbenv")) {
			t.Fatalf("backup item should recognize observed .kbenv: %+v", item)
		}
	}
}
