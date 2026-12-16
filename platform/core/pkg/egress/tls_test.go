package egress

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTLSClientNegotiatesHybridAndLogsDowngrade(t *testing.T) {
	ResetTLSTelemetry()
	defer ResetTLSTelemetry()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	}))
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS13, CurvePreferences: []tls.CurveID{tls.X25519MLKEM768}}
	srv.StartTLS()
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	client := NewHTTPClient(5*time.Second, "hybrid-test")
	client.Transport.(*http.Transport).TLSClientConfig.RootCAs = pool
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("hybrid GET: %v", err)
	}
	resp.Body.Close()
	var probe *TLSProbe
	for _, p := range TLSTelemetry() {
		if p.Label == "hybrid-test" {
			pc := p
			probe = &pc
		}
	}
	if probe == nil || !probe.Hybrid || probe.Downgrade || probe.Version != "TLS1.3" || probe.Group != "X25519MLKEM768" {
		t.Fatalf("hybrid telemetry wrong: %+v", probe)
	}

	// TLS1.2-only classical server must record a downgrade.
	srv12 := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv12.TLS = &tls.Config{MaxVersion: tls.VersionTLS12, MinVersion: tls.VersionTLS12, CurvePreferences: []tls.CurveID{tls.X25519}}
	srv12.StartTLS()
	defer srv12.Close()
	pool12 := x509.NewCertPool()
	pool12.AddCert(srv12.Certificate())
	client12 := NewHTTPClient(5*time.Second, "legacy-test")
	client12.Transport.(*http.Transport).TLSClientConfig.RootCAs = pool12
	resp, err = client12.Get(srv12.URL)
	if err != nil {
		t.Fatalf("legacy GET: %v", err)
	}
	resp.Body.Close()
	for _, p := range TLSTelemetry() {
		if p.Label == "legacy-test" {
			if !p.Downgrade || p.Hybrid || p.Version != "TLS1.2" {
				t.Fatalf("downgrade telemetry wrong: %+v", p)
			}
			return
		}
	}
	t.Fatal("legacy TLS probe not recorded")
}
