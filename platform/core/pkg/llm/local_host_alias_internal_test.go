package llm

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLocalHostAliasHeaderOnlyForDockerHostAlias(t *testing.T) {
	cases := map[string]string{
		"http://host.docker.internal:47831/v1/models": "localhost:47831",
		"http://host.docker.internal/v1/models":       "localhost",
		"http://127.0.0.1:11434/v1/models":            "",
		"http://localhost:8787/v1/models":             "",
		"https://integrate.api.nvidia.com/v1/models":  "",
	}
	for raw, want := range cases {
		req, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		got := LocalAliasHostHeader(req.URL)
		if got != want {
			t.Fatalf("%s alias header=%q want %q", raw, got, want)
		}
		ApplyLocalAliasHost(req)
		if want != "" && req.Host != want {
			t.Fatalf("%s ApplyLocalAliasHost host=%q want %q", raw, req.Host, want)
		}
	}
}

func TestLocalHostAliasTransportRewritesHostButPreservesURL(t *testing.T) {
	var seenHost, seenURL string
	tr := &localHostAliasTransport{base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		seenHost, seenURL = r.Host, r.URL.String()
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}")), Header: make(http.Header)}, nil
	})}
	req, _ := http.NewRequest(http.MethodGet, "http://host.docker.internal:47831/v1/models", nil)
	if _, err := tr.RoundTrip(req); err != nil {
		t.Fatal(err)
	}
	if seenHost != "localhost:47831" {
		t.Fatalf("Host header=%q, want loopback alias", seenHost)
	}
	if seenURL != "http://host.docker.internal:47831/v1/models" {
		t.Fatalf("URL was changed: %q", seenURL)
	}

	cloudReq, _ := http.NewRequest(http.MethodGet, "https://integrate.api.nvidia.com/v1/models", nil)
	_, _ = tr.RoundTrip(cloudReq)
	if seenHost != "integrate.api.nvidia.com" {
		t.Fatalf("cloud request host header changed: %q", seenHost)
	}
}
