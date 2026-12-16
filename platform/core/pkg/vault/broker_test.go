package vault

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOpenBaoBrokerSingleUseLease(t *testing.T) {
	var mu sync.Mutex
	store := map[string]string{}
	auth := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("X-Vault-Token")
		id := strings.TrimPrefix(r.URL.Path, "/v1/secret/data/kubona/leases/")
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPost:
			var body struct {
				Data struct {
					Secret string `json:"secret"`
				} `json:"data"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			store[id] = body.Data.Secret
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			secret, ok := store[id]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{"data": map[string]any{"secret": secret}},
			})
		case http.MethodDelete:
			delete(store, id)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()

	v := NewVaultClient()
	v.SetOpenBao(server.URL, "bao-token", "secret/data/kubona/leases")
	lease, err := v.IssueLease("ibm_quantum", "tenant-a", "s3cret-value", time.Minute)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if auth != "bao-token" {
		t.Fatalf("token header = %q", auth)
	}
	secret, err := v.ConsumeLease(lease.LeaseID)
	if err != nil || secret != "s3cret-value" {
		t.Fatalf("consume = %q err=%v", secret, err)
	}
	// Single use: the secret is deleted after the read.
	if _, err := v.ConsumeLease(lease.LeaseID); err == nil {
		t.Fatal("second consume must refuse")
	}
}

func TestOpenBaoRevokeDeletesSecret(t *testing.T) {
	var mu sync.Mutex
	store := map[string]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/v1/secret/data/kubona/leases/")
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPost:
			var body struct {
				Data struct {
					Secret string `json:"secret"`
				} `json:"data"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			store[id] = body.Data.Secret
		case http.MethodDelete:
			delete(store, id)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	v := NewVaultClient()
	v.SetOpenBao(server.URL, "t", "")
	lease, err := v.IssueLease("scope", "tenant", "value", time.Minute)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if err := v.RevokeLease(lease.LeaseID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if _, ok := store[lease.LeaseID]; ok {
		t.Fatal("revocation must delete the broker secret")
	}
}

func TestNoBrokerStillRefusesDurableConsumption(t *testing.T) {
	v := NewVaultClient()
	v.SetOpenBao("", "", "")
	// Memory path still works without a broker.
	lease, err := v.IssueLease("scope", "tenant", "mem", time.Minute)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if secret, err := v.ConsumeLease(lease.LeaseID); err != nil || secret != "mem" {
		t.Fatalf("memory consume = %q err=%v", secret, err)
	}
}

func TestConcurrentConsumeHasSingleWinner(t *testing.T) {
	var mu sync.Mutex
	store := map[string]string{}
	gets := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/v1/secret/data/kubona/leases/")
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPost:
			var body struct {
				Data struct {
					Secret string `json:"secret"`
				} `json:"data"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			store[id] = body.Data.Secret
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			gets++
			secret, ok := store[id]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			time.Sleep(30 * time.Millisecond) // widen the historic race window
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"data": map[string]any{"secret": secret}}})
		case http.MethodDelete:
			delete(store, id)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer server.Close()
	v := NewVaultClient()
	v.SetOpenBao(server.URL, "bao-token", "secret/data/kubona/leases")
	lease, err := v.IssueLease("scope", "tenant-a", "only-once", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan string, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if secret, err := v.ConsumeLease(lease.LeaseID); err == nil {
				results <- secret
			}
		}()
	}
	wg.Wait()
	close(results)
	var winners []string
	for s := range results {
		winners = append(winners, s)
	}
	if len(winners) != 1 || winners[0] != "only-once" {
		t.Fatalf("concurrent consume winners = %v, want exactly one", winners)
	}
	mu.Lock()
	defer mu.Unlock()
	if gets != 1 {
		t.Fatalf("broker GET count = %d, want 1 (claim before read)", gets)
	}
}
