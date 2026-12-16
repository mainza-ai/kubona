// Package egress centralizes outbound URL validation and air-gap/TLS policy.
//
// Every operator-supplied URL override (Atlas, webhooks, A2A, Zenodo, local
// runtime, OpenBao) must pass ValidateURL: https for non-loopback hosts,
// credential-free authority, no fragment/query on base endpoints. Loopback
// http is allowed for local test doubles and local runtimes.
package egress

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
)

// IsLoopbackHost reports whether host is strictly loopback (localhost or a
// loopback IP). LAN/private addresses are NOT loopback: they must use HTTPS.
func IsLoopbackHost(hostport string) bool {
	host := strings.TrimSpace(hostport)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return addr.Unmap().IsLoopback()
}

// ValidateURL validates an outbound base URL. It refuses empty, malformed,
// userinfo-bearing, fragment/query-bearing URLs, non-https remote hosts, and
// any scheme other than http/https.
func ValidateURL(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return "", fmt.Errorf("egress: URL is empty")
	}
	parsed, err := url.Parse(u)
	if err != nil || parsed.Host == "" {
		return "", fmt.Errorf("egress: unparseable URL")
	}
	if parsed.User != nil {
		return "", fmt.Errorf("egress: URL must not embed credentials")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" || parsed.RawFragment != "" {
		return "", fmt.Errorf("egress: base URL must not include query or fragment")
	}
	scheme := strings.ToLower(parsed.Scheme)
	switch scheme {
	case "https":
	case "http":
		if !IsLoopbackHost(parsed.Host) {
			return "", fmt.Errorf("egress: plaintext http is allowed only for loopback hosts")
		}
	default:
		return "", fmt.Errorf("egress: scheme %q refused (https or loopback http only)", parsed.Scheme)
	}
	parsed.Scheme = scheme
	return strings.TrimRight(parsed.String(), "/"), nil
}
