package literature

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSearchParsesMCPContent(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req["method"] == "initialize" {
			w.Header().Set("Mcp-Session-Id", "s1")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"{\"results\":[{\"title\":\"surface code\"}]}"}]}}`))
	}))
	defer srv.Close()
	c := NewClient(srv.URL)
	out, err := c.Search(context.Background(), "surface", "paper", 1)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	if calls != 2 || !strings.Contains(string(raw), "surface code") {
		t.Fatalf("calls=%d out=%s", calls, raw)
	}
}

func TestInitializeAndEmptyQuery(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	defer srv.Close()
	c := NewClient(srv.URL)
	if err := c.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := c.Initialize(context.Background()); err != nil || calls != 1 {
		t.Fatalf("initialize not idempotent: calls=%d err=%v", calls, err)
	}
	if _, err := c.Search(context.Background(), "  ", "", 0); err == nil {
		t.Fatal("empty query must refuse")
	}
}
