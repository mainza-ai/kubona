package vault

// E-13: OpenBao KV-v2 secret broker. The durable registry stores lease
// metadata only; when a broker is configured the secret value lives in Bao and
// ConsumeLease performs a single-use read+delete. No broker means refusal,
// never an empty credential.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/egress"
)

type openBaoBroker struct {
	mu     sync.Mutex
	addr   string
	token  string
	prefix string // e.g. secret/data/kubona/leases (KV v2)
	client *http.Client

	// AppRole credentials (preferred in production): a short-lived token is
	// obtained by login and refreshed when Bao rejects it.
	roleID   string
	secretID string
}

func newOpenBaoBrokerFromEnv() *openBaoBroker {
	addr := strings.TrimSpace(os.Getenv("KUBONA_OPENBAO_ADDR"))
	if addr == "" {
		addr = strings.TrimSpace(os.Getenv("BAO_ADDR"))
	}
	token := strings.TrimSpace(os.Getenv("KUBONA_OPENBAO_TOKEN"))
	if token == "" {
		token = strings.TrimSpace(os.Getenv("BAO_TOKEN"))
	}
	roleID := strings.TrimSpace(os.Getenv("KUBONA_OPENBAO_ROLE_ID"))
	secretID := strings.TrimSpace(os.Getenv("KUBONA_OPENBAO_SECRET_ID"))
	if addr == "" || (token == "" && (roleID == "" || secretID == "")) {
		return nil
	}
	prefix := strings.TrimSpace(os.Getenv("KUBONA_OPENBAO_SECRET_PREFIX"))
	if prefix == "" {
		prefix = "secret/data/kubona/leases"
	}
	return &openBaoBroker{
		addr:     strings.TrimRight(addr, "/"),
		token:    token,
		prefix:   strings.Trim(prefix, "/"),
		client:   egress.NewHTTPClient(5*time.Second, "openbao"),
		roleID:   roleID,
		secretID: secretID,
	}
}

func (b *openBaoBroker) login() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.token != "" || b.roleID == "" || b.secretID == "" {
		return nil
	}
	raw, err := json.Marshal(map[string]any{"role_id": b.roleID, "secret_id": b.secretID})
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, b.addr+"/v1/auth/approle/login", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		return fmt.Errorf("openbao approle login failed: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("openbao approle login returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var payload struct {
		Auth struct {
			ClientToken string `json:"client_token"`
		} `json:"auth"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Auth.ClientToken == "" {
		return fmt.Errorf("openbao approle login returned no token")
	}
	b.token = payload.Auth.ClientToken
	return nil
}

func (b *openBaoBroker) path(leaseID string) string {
	return fmt.Sprintf("%s/v1/%s/%s", b.addr, b.prefix, url.PathEscape(leaseID))
}

func (b *openBaoBroker) do(method, leaseID string, body any) (int, []byte, error) {
	if err := b.login(); err != nil {
		return 0, nil, err
	}
	b.mu.Lock()
	token := b.token
	b.mu.Unlock()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, b.path(leaseID), reader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-Vault-Token", token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("openbao %s failed: %w", method, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, raw, nil
}

func (b *openBaoBroker) put(leaseID, secret string) error {
	code, raw, err := b.do(http.MethodPost, leaseID, map[string]any{
		"data": map[string]any{"secret": secret},
	})
	if err != nil {
		return err
	}
	if code < 200 || code >= 300 {
		return fmt.Errorf("openbao write returned %d: %s", code, strings.TrimSpace(string(raw)))
	}
	return nil
}

func (b *openBaoBroker) consume(leaseID string) (string, error) {
	code, raw, err := b.do(http.MethodGet, leaseID, nil)
	if err != nil {
		return "", err
	}
	if code == http.StatusNotFound {
		return "", ErrLeaseNotFound
	}
	if code < 200 || code >= 300 {
		return "", fmt.Errorf("openbao read returned %d: %s", code, strings.TrimSpace(string(raw)))
	}
	var payload struct {
		Data struct {
			Data map[string]any `json:"data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", fmt.Errorf("openbao read returned invalid JSON: %w", err)
	}
	secret, _ := payload.Data.Data["secret"].(string)
	if secret == "" {
		return "", fmt.Errorf("openbao lease %q carries no secret", leaseID)
	}
	if code, _, derr := b.do(http.MethodDelete, leaseID, nil); derr != nil {
		return "", derr
	} else if code >= 300 && code != http.StatusNotFound {
		return "", fmt.Errorf("openbao delete returned %d after read", code)
	}
	return secret, nil
}

func (b *openBaoBroker) delete(leaseID string) {
	_, _, _ = b.do(http.MethodDelete, leaseID, nil)
}
