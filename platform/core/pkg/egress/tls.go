package egress

import (
	"crypto/tls"
	"log/slog"
	"net/http"
	"sort"
	"sync"
	"time"
)

// TLSProbe records the negotiated TLS parameters for one outbound label.
type TLSProbe struct {
	Label     string `json:"label"`
	Version   string `json:"version"`
	Group     string `json:"group"`
	Cipher    string `json:"cipher"`
	Hybrid    bool   `json:"hybrid"`
	Downgrade bool   `json:"downgrade"`
	Count     int    `json:"count"`
}

var tlsTelemetry struct {
	sync.Mutex
	records map[string]TLSProbe
}

func tlsVersionName(v uint16) string {
	switch v {
	case tls.VersionTLS13:
		return "TLS1.3"
	case tls.VersionTLS12:
		return "TLS1.2"
	case tls.VersionTLS11:
		return "TLS1.1"
	case tls.VersionTLS10:
		return "TLS1.0"
	default:
		return "unknown"
	}
}

func curveGroupName(id tls.CurveID) string {
	switch id {
	case tls.X25519MLKEM768:
		return "X25519MLKEM768"
	case tls.SecP256r1MLKEM768:
		return "SecP256r1MLKEM768"
	case tls.SecP384r1MLKEM1024:
		return "SecP384r1MLKEM1024"
	case tls.X25519:
		return "X25519"
	case tls.CurveP256:
		return "P-256"
	case tls.CurveP384:
		return "P-384"
	case tls.CurveP521:
		return "P-521"
	default:
		return "unknown"
	}
}

// RecordTLSConnection records the negotiated group/version for a labeled
// outbound client and logs a structured warning when the connection falls
// back to classical key exchange or pre-TLS1.3.
func RecordTLSConnection(label string, cs tls.ConnectionState) {
	if label == "" {
		label = "outbound"
	}
	group := curveGroupName(cs.CurveID)
	version := tlsVersionName(cs.Version)
	hybrid := cs.CurveID == tls.X25519MLKEM768 || cs.CurveID == tls.SecP256r1MLKEM768 || cs.CurveID == tls.SecP384r1MLKEM1024
	downgrade := !hybrid || cs.Version != tls.VersionTLS13
	probe := TLSProbe{
		Label: label, Version: version, Group: group,
		Cipher: tls.CipherSuiteName(cs.CipherSuite), Hybrid: hybrid, Downgrade: downgrade, Count: 1,
	}
	tlsTelemetry.Lock()
	if tlsTelemetry.records == nil {
		tlsTelemetry.records = map[string]TLSProbe{}
	}
	if prev, ok := tlsTelemetry.records[label]; ok && prev.Group == group && prev.Version == version {
		probe.Count += prev.Count
	}
	tlsTelemetry.records[label] = probe
	tlsTelemetry.Unlock()
	if downgrade {
		slog.Warn("[egress] TLS downgrade: classical key exchange or pre-TLS1.3 negotiated",
			"label", label, "version", version, "group", group, "cipher", probe.Cipher)
	}
}

// TLSTelemetry returns a stable snapshot of negotiated parameters per label.
func TLSTelemetry() []TLSProbe {
	tlsTelemetry.Lock()
	defer tlsTelemetry.Unlock()
	out := make([]TLSProbe, 0, len(tlsTelemetry.records))
	for _, r := range tlsTelemetry.records {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out
}

// ResetTLSTelemetry clears recorded probes (tests only).
func ResetTLSTelemetry() {
	tlsTelemetry.Lock()
	tlsTelemetry.records = nil
	tlsTelemetry.Unlock()
}

// TLSClientConfig builds the outbound TLS config: TLS 1.2 floor for legacy
// provider compatibility, Go's hybrid-capable default groups, and telemetry
// that logs/records any classical or pre-TLS1.3 downgrade.
func TLSClientConfig(label string) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		VerifyConnection: func(cs tls.ConnectionState) error {
			RecordTLSConnection(label, cs)
			return nil
		},
	}
}

// NewHTTPClient returns an outbound HTTP client with bounded timeouts and
// TLS downgrade telemetry. Callers remain responsible for URL egress policy
// (ValidateURL / air-gap guards).
func NewHTTPClient(timeout time.Duration, label string) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          32,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   15 * time.Second,
			ExpectContinueTimeout: time.Second,
			TLSClientConfig:       TLSClientConfig(label),
		},
	}
}
