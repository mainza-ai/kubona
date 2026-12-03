// Package literature is Kubona's read-only Lacuna sidecar client. It speaks
// MCP Streamable HTTP directly, keeps one session per process, and never
// writes to Lacuna.
package literature

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/secret"
)

// DefaultEndpoint is Lacuna's public MCP endpoint.
const DefaultEndpoint = "https://lacuna.tiptreesystems.com/api/mcp"

// Client is a minimal MCP JSON-RPC client.
type Client struct {
	Endpoint string
	HTTP     *http.Client
	mu       sync.Mutex
	session  string
	ready    bool
}

// NewClient builds a client with a bounded timeout.
func NewClient(endpoint string) *Client {
	if strings.TrimSpace(endpoint) == "" {
		endpoint = DefaultEndpoint
	}
	return &Client{Endpoint: endpoint, HTTP: &http.Client{Timeout: 30 * time.Second}}
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

type toolResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

// Initialize performs the MCP handshake once.
func (c *Client) Initialize(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.initializeLocked(ctx)
}

func (c *Client) initializeLocked(ctx context.Context) error {
	if c.ready {
		return nil
	}
	_, err := c.rpcLocked(ctx, "initialize", map[string]any{
		"protocolVersion": "2025-06-18",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "kubona-literature-sidecar", "version": "0.1.0"},
	})
	if err != nil {
		return err
	}
	c.ready = true
	return nil
}

func redactArgsValue(v any) any {
	switch x := v.(type) {
	case string:
		clean, _ := secret.RedactOutboundQuery(x)
		return clean
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = redactArgsValue(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = redactArgsValue(item)
		}
		return out
	default:
		return v
	}
}

// Call invokes one read-only tool and decodes the text content as JSON when
// possible. All string arguments are redacted before leaving the host.
func (c *Client) Call(ctx context.Context, tool string, args map[string]any) (any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.initializeLocked(ctx); err != nil {
		return nil, err
	}
	safeArgs, _ := redactArgsValue(args).(map[string]any)
	raw, err := c.rpcLocked(ctx, "tools/call", map[string]any{"name": tool, "arguments": safeArgs})
	if err != nil {
		return nil, err
	}
	var tr toolResult
	if err := json.Unmarshal(raw, &tr); err == nil && len(tr.Content) > 0 {
		var parts []string
		for _, p := range tr.Content {
			if p.Type == "text" {
				parts = append(parts, p.Text)
			}
		}
		if len(parts) > 0 {
			var out any
			if json.Unmarshal([]byte(strings.Join(parts, "\n")), &out) == nil {
				return out, nil
			}
			return strings.Join(parts, "\n"), nil
		}
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Search calls Lacuna's search_lacuna tool.
func (c *Client) Search(ctx context.Context, query, searchType string, limit int) (any, error) {
	if strings.TrimSpace(query) == "" {
		return nil, errors.New("lacuna: query is required")
	}
	if searchType == "" {
		searchType = "paper"
	}
	if limit <= 0 {
		limit = 5
	}
	return c.Call(ctx, "search_lacuna", map[string]any{
		"query": query, "search_type": searchType, "limit": limit,
	})
}

func (c *Client) rpcLocked(ctx context.Context, method string, params map[string]any) (json.RawMessage, error) {
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.session != "" {
		req.Header.Set("Mcp-Session-Id", c.session)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		c.session = sid
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("lacuna: HTTP %d: %s", resp.StatusCode, string(raw[:min(len(raw), 300)]))
	}
	text := strings.TrimSpace(string(raw))
	if strings.HasPrefix(text, "data:") || strings.Contains(text, "\ndata:") {
		var chunks []string
		for _, line := range strings.Split(text, "\n") {
			if strings.HasPrefix(line, "data:") {
				chunks = append(chunks, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			}
		}
		text = strings.Join(chunks, "\n")
	}
	var rpc rpcResponse
	if err := json.Unmarshal([]byte(text), &rpc); err != nil {
		return nil, fmt.Errorf("lacuna: unreadable response: %w", err)
	}
	if rpc.Error != nil {
		return nil, fmt.Errorf("lacuna: %s", rpc.Error.Message)
	}
	return rpc.Result, nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
