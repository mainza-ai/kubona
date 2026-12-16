package api

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// providerCredentialEnv maps a QPU provider id to the environment variable
// holding its server-side credential. Only hardware providers with a known
// credential variable participate in short-lived lease issuance.
var providerCredentialEnv = map[string]string{
	"ibm-qiskit":      "KUBONA_IBM_QISKIT_TOKEN",
	"quantinuum":      "KUBONA_QUANTINUUM_API_KEY",
	"rigetti":         "KUBONA_RIGETTI_QCS_TOKEN",
	"ionq":            "KUBONA_IONQ_API_KEY",
	"dwave-annealing": "KUBONA_DWAVE_ANNEALING_LEAP_TOKEN",
}

func providerLeaseTTL() time.Duration {
	raw := strings.TrimSpace(os.Getenv("KUBONA_PROVIDER_LEASE_TTL_SECONDS"))
	if raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			secs := time.Duration(n) * time.Second
			if secs >= 10*time.Second && secs <= 10*time.Minute {
				return secs
			}
		}
	}
	return 120 * time.Second
}

func envFlagEnabled(name string) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	return v == "1" || v == "true" || v == "yes"
}

// issueProviderLease mints a single-use short-lived credential lease bound to
// the job's tenant/session/provider when Go Core has the provider credential
// and the OpenBao lease broker is configured. Returns "" when no lease is
// warranted (simulator, no credential configured, or broker unconfigured
// without KUBONA_REQUIRE_PROVIDER_LEASES=1); errors fail closed when leases
// are explicitly required or a configured broker write fails.
func (s *Server) issueProviderLease(provider, tenantID, sessionID string) (string, error) {
	if !isHardwareQuantumProvider(provider) || s == nil || s.vaultLeases == nil {
		return "", nil
	}
	envVar, ok := providerCredentialEnv[provider]
	if !ok {
		return "", nil
	}
	secret := strings.TrimSpace(os.Getenv(envVar))
	if secret == "" {
		return "", nil
	}
	required := envFlagEnabled("KUBONA_REQUIRE_PROVIDER_LEASES")
	if !s.vaultLeases.BrokerConfigured() {
		if required {
			return "", fmt.Errorf("provider credential lease broker not configured (set KUBONA_OPENBAO_* or unset KUBONA_REQUIRE_PROVIDER_LEASES)")
		}
		return "", nil
	}
	lease, err := s.vaultLeases.IssueLeaseForWithSecret("provider:"+provider, tenantID, sessionID, secret, providerLeaseTTL())
	if err != nil {
		return "", fmt.Errorf("issue provider lease: %w", err)
	}
	return lease.LeaseID, nil
}

// releaseProviderLease revokes a lease that will not be consumed (refusal,
// replay, dry-run, or a synchronous poll that finished). Best-effort: the
// lease still expires at its TTL, so a revoke error is not allowed to fail
// the already-completed caller response.
func (s *Server) releaseProviderLease(leaseID string) {
	if s == nil || s.vaultLeases == nil || strings.TrimSpace(leaseID) == "" {
		return
	}
	_ = s.vaultLeases.RevokeLease(leaseID)
}

// jobProvider derives the provider id from a persisted Go job's params.
func jobProvider(paramsJSON json.RawMessage) string {
	var p struct {
		RequestedBackend string `json:"requested_backend"`
		Provider         string `json:"provider"`
	}
	if len(paramsJSON) == 0 || json.Unmarshal(paramsJSON, &p) != nil {
		return ""
	}
	if strings.TrimSpace(p.RequestedBackend) != "" {
		return strings.TrimSpace(p.RequestedBackend)
	}
	return strings.TrimSpace(p.Provider)
}
