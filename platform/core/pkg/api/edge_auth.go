package api

import (
	"context"
	"crypto/subtle"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mainza-ai/kubona/core/pkg/alerts"
	"github.com/mainza-ai/kubona/core/pkg/tenants"
)

// Edge auth (B0-2): the trust boundary in front of spend-authority
// endpoints. Three independent rails, all fail-closed:
//
//  1. Bearer token (requireBearer): Authorization: Bearer <token> checked
//     against KUBONA_API_TOKEN with constant-time compare. The token is
//     operator-configured on both sides; when unset the endpoint refuses
//     with 503 instead of silently serving. NOTE: the console's
//     NEXT_PUBLIC_* token is client-visible and is NOT accepted here —
//     public values are not secrets.
//  2. Tenant-admin envelope: spend mandates bind a tenant admin's Ed25519
//     signature over the exact parameters (same bindAdminAction envelope
//     as the tenant mutating routes). Stolen bearer tokens alone cannot
//     mint spend for a tenant whose admin key they lack.
//  3. Rate limits: per-IP token buckets on sign/verify so stolen
//     credentials cannot be sprayed at machine pace.

// staticAPITokenAllowed gates the shared operator token behind an explicit
// production break-glass flag. Sessions and opaque kbt_ tokens remain the
// normal production credential rails.
func staticAPITokenAllowed() bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("KUBONA_ENV")), "production") {
		return strings.TrimSpace(os.Getenv("KUBONA_ALLOW_STATIC_API_TOKEN")) == "1"
	}
	return true
}

// requireBearer gates one handler on operator authority: a valid session
// cookie first, else the shared KUBONA_API_TOKEN bearer (machines/CI).
// Response codes preserve the bearer contract exactly (503 unconfigured,
// 401 mismatch); session failures surface as 401/403 with reasons.
func (s *Server) writeBearerGateError(w http.ResponseWriter, r *http.Request, code int) {
	switch code {
	case http.StatusServiceUnavailable:
		WriteAPIError(w, "server_misconfigured", "API token not configured: set KUBONA_API_TOKEN or log in", nil)
	case http.StatusForbidden:
		if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer kbt_") {
			WriteAPIError(w, "forbidden", "opaque agent token lacks the required scope for this route", nil)
		} else if !staticAPITokenAllowed() {
			WriteAPIError(w, "forbidden", "static KUBONA_API_TOKEN is disabled in production; use a session or opaque token, or set KUBONA_ALLOW_STATIC_API_TOKEN=1 as explicit break-glass", nil)
		} else {
			WriteAPIError(w, "forbidden", "cross-site session use refused: retry same-origin", nil)
		}
	default:
		WriteAPIError(w, "unauthorized", "missing or invalid bearer token or session: log in or pass a bearer token", nil)
	}
}

func (s *Server) requireBearer(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, _, code := s.checkAuth(r)
		if code != http.StatusOK {
			s.writeBearerGateError(w, r, code)
			return
		}
		next(w, r)
	}
}

// requireOperatorBearer gates global control-plane routes on operator
// authority: the shared KUBONA_API_TOKEN bearer (`tenant == ""`), or in a
// declared single-lab local-private deployment the default lab's admin session
// cookie. In multi-lab mode, a lab session cookie is refused with 403 so Lab B
// cannot mutate global LLM/skills/HF/metrics/ledger operator controls.
func (s *Server) requireOperatorBearer(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// An explicit Authorization bearer is evaluated on its own merits even
		// when a session cookie is also present. checkAuth() intentionally
		// consumes a valid session cookie before bearer headers on general
		// routes; for operator-only writes that ordering would silently turn a
		// valid operator bearer into a lab session refusal when the tab is also
		// signed in. Invalid explicit bearers still fail closed (never fall
		// back to a cookie).
		if strings.TrimSpace(r.Header.Get("Authorization")) != "" {
			ok, code := s.explicitOperatorBearer(r)
			if !ok {
				s.writeOperatorGateError(w, r, code)
				return
			}
			next(w, r)
			return
		}
		tenant, _, code := s.checkAuth(r)
		switch code {
		case http.StatusOK:
			if rec, isToken := s.opaqueTokenFromRequest(r); isToken {
				if !hasTokenScope(rec.Scopes, "operator:admin") {
					WriteAPIError(w, "forbidden", "operator:admin scope required for global control-plane routes", nil)
					return
				}
				next(w, r)
				return
			}
			if tenant != "" && !(tenant == tenants.DefaultTenantID && s.singleTenantStore()) {
				WriteAPIError(w, "forbidden", "operator authority required: lab session cannot access global control-plane route", nil)
				return
			}
			next(w, r)
		default:
			s.writeOperatorGateError(w, r, code)
		}
	}
}

// explicitOperatorBearer validates only the Authorization header for
// operator-gated routes. code == 0 means no header was present.
func (s *Server) explicitOperatorBearer(r *http.Request) (bool, int) {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if auth == "" {
		return false, 0
	}
	const prefix = "Bearer "
	if !strings.HasPrefix(auth, prefix) {
		return false, http.StatusUnauthorized
	}
	if strings.HasPrefix(auth, "Bearer kbt_") {
		rec, ok := s.opaqueTokenFromRequest(r)
		if !ok {
			return false, http.StatusUnauthorized
		}
		if !hasTokenScope(rec.Scopes, "operator:admin") {
			return false, http.StatusForbidden
		}
		return true, http.StatusOK
	}
	want := strings.TrimSpace(os.Getenv("KUBONA_API_TOKEN"))
	if want == "" {
		return false, http.StatusServiceUnavailable
	}
	if !staticAPITokenAllowed() {
		return false, http.StatusForbidden
	}
	token := strings.TrimSpace(strings.TrimPrefix(auth, prefix))
	if subtle.ConstantTimeCompare([]byte(token), []byte(want)) != 1 {
		return false, http.StatusUnauthorized
	}
	return true, http.StatusOK
}

// operatorAuthorityAllowed reports whether this request may mutate global
// operator control-plane settings. It mirrors requireOperatorBearer exactly
// so /api/access can advertise the UI capability without a second policy.
func (s *Server) operatorAuthorityAllowed(r *http.Request) bool {
	if strings.TrimSpace(r.Header.Get("Authorization")) != "" {
		ok, _ := s.explicitOperatorBearer(r)
		return ok
	}
	tenant, _, code := s.checkAuth(r)
	if code != http.StatusOK {
		return false
	}
	if rec, isToken := s.opaqueTokenFromRequest(r); isToken {
		return hasTokenScope(rec.Scopes, "operator:admin")
	}
	return tenant == "" || (tenant == tenants.DefaultTenantID && s.singleTenantStore())
}

func (s *Server) writeOperatorGateError(w http.ResponseWriter, r *http.Request, code int) {
	switch code {
	case http.StatusServiceUnavailable:
		WriteAPIError(w, "server_misconfigured", "API token not configured: set KUBONA_API_TOKEN or log in", nil)
	case http.StatusForbidden:
		switch {
		case strings.HasPrefix(r.Header.Get("Authorization"), "Bearer kbt_"):
			WriteAPIError(w, "forbidden", "operator:admin scope required for global control-plane routes", nil)
		case !staticAPITokenAllowed():
			WriteAPIError(w, "forbidden", "static KUBONA_API_TOKEN is disabled in production; use a session or opaque token, or set KUBONA_ALLOW_STATIC_API_TOKEN=1 as explicit break-glass", nil)
		default:
			WriteAPIError(w, "forbidden", "cross-site session use refused: retry same-origin", nil)
		}
	default:
		WriteAPIError(w, "unauthorized", "missing or invalid bearer token or session: log in or pass a bearer token", nil)
	}
}

func (s *Server) requireOperatorBearerForWrites(next http.HandlerFunc) http.HandlerFunc {
	gated := s.requireOperatorBearer(next)
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch:
			gated(w, r)
		default:
			next(w, r)
		}
	}
}

// requireBearerForWrites gates only state-changing methods (POST/PUT/DELETE)
// on mixed routes whose reads stay public (settings snapshots, agent
// listings). It is a REGISTRATION-time wrapper so the auth posture is
// visible in registerRoutes and pinned by the route policy table — inner
// handler checkAuth switches for the same job are the class this kills
// (a re-registration that drops the wrapper fails the policy test, while
// a deleted inner check compiled silently). Reads pass through untouched;
// CSRF 403s keep their status exactly like requireBearer.
func (s *Server) requireBearerForWrites(next http.HandlerFunc) http.HandlerFunc {
	gated := s.requireBearer(next)
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch:
			gated(w, r)
		default:
			next(w, r)
		}
	}
}

// requireA2AAuth gates A2A with the operator token without stealing the
// `Authorization` header: x402 payments use that header for the signed
// challenge. Non-payment methods may send `Authorization: Bearer …`;
// payment methods send `X-Kubona-A2A-Token: …` alongside the x402 header.
func (s *Server) requireA2AAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			s.requireBearer(next)(w, r)
			return
		}
		tok := strings.TrimSpace(r.Header.Get("X-Kubona-A2A-Token"))
		want := strings.TrimSpace(os.Getenv("KUBONA_API_TOKEN"))
		if want == "" {
			WriteAPIError(w, "server_misconfigured", "API token not configured: A2A is closed", nil)
			return
		}
		if !staticAPITokenAllowed() {
			WriteAPIError(w, "forbidden", "static KUBONA_API_TOKEN is disabled in production; use an opaque token or set KUBONA_ALLOW_STATIC_API_TOKEN=1 as explicit break-glass", nil)
			return
		}
		if tok == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(want)) != 1 {
			WriteAPIError(w, "unauthorized", "missing or invalid X-Kubona-A2A-Token", nil)
			return
		}
		next(w, r)
	}
}

// corsAllowOrigin resolves the Access-Control-Allow-Origin value for a
// request. Default is an explicit allowlist (local console origins plus
// KUBONA_CORS_ORIGINS extras); "*" requires the KUBONA_CORS_ANY=1 dev
// escape hatch (explicit "1" only, never "true"/empty), never the default.
// Non-matching origins get no header, so browsers block them. Threat model:
// reads stay public behind limiters (CORS is a browser-only control, not
// auth); writes get edge auth regardless of origin. An empty Origin carries
// no allowlist proof, so it gets no header either (no allow[0] fallback —
// that minted a trusted origin for non-browser clients).
func corsAllowOrigin(r *http.Request) string {
	if os.Getenv("KUBONA_CORS_ANY") == "1" {
		slog.Warn("[Kubona Core] KUBONA_CORS_ANY=1: CORS is wide open (*); dev only, never production")
		return "*"
	}
	allow := []string{"http://localhost:3000", "http://127.0.0.1:3000"}
	if extra := os.Getenv("KUBONA_CORS_ORIGINS"); extra != "" {
		for _, o := range strings.Split(extra, ",") {
			if o = strings.TrimSpace(o); o != "" {
				allow = append(allow, o)
			}
		}
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return ""
	}
	for _, o := range allow {
		if subtle.ConstantTimeCompare([]byte(origin), []byte(o)) == 1 {
			return origin
		}
	}
	return ""
}

// requestHostName strips the port from a Host header. A bare IPv6 address
// has no port delimiter the splitter can trust, so it is returned whole.
func requestHostName(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	if name, _, err := net.SplitHostPort(host); err == nil {
		return strings.Trim(name, "[]")
	}
	return strings.Trim(host, "[]")
}

// hostAllowed is the DNS-rebinding gate. A page can resolve an attacker
// name onto the loopback API; the browser then sends that name as Host.
// Loopback names and literal IPs stay allowed (curl to 127.0.0.1 or a LAN
// address). Any other name must be configured. example.com is the
// httptest default and is allowed only inside `go test`, never in kubonad.
func hostAllowed(host string) bool {
	name := requestHostName(host)
	if name == "" {
		return false
	}
	switch strings.ToLower(name) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	if testing.Testing() && strings.EqualFold(name, "example.com") {
		return true
	}
	if ip := net.ParseIP(name); ip != nil {
		return true
	}
	for _, allowed := range configuredHostNames() {
		if strings.EqualFold(name, allowed) {
			return true
		}
	}
	return false
}

// configuredHostNames is KUBONA_ALLOWED_HOSTS plus the host of each
// KUBONA_CORS_ORIGINS entry, so one extra console origin does not leave
// its API name refused.
func configuredHostNames() []string {
	var out []string
	for _, raw := range strings.Split(os.Getenv("KUBONA_ALLOWED_HOSTS"), ",") {
		if name := requestHostName(raw); name != "" {
			out = append(out, name)
		}
	}
	for _, raw := range strings.Split(os.Getenv("KUBONA_CORS_ORIGINS"), ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Hostname() == "" {
			continue
		}
		out = append(out, parsed.Hostname())
	}
	return out
}

// browserMediated is true when the caller is a browser fetch or form.
// curl sends neither Origin nor Sec-Fetch-Site, so it is not in this class.
func browserMediated(r *http.Request) bool {
	return strings.TrimSpace(r.Header.Get("Origin")) != "" ||
		strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")) != ""
}

func unsafeMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func jsonMediaType(header string) bool {
	media, _, err := mime.ParseMediaType(header)
	return err == nil && strings.EqualFold(media, "application/json")
}

func requestCarriesBody(r *http.Request) bool {
	if r.Body == nil || r.Body == http.NoBody {
		return false
	}
	return r.ContentLength != 0
}

// browserWriteRefusal blocks cross-site writers. Threat: in local
// single-lab mode an open write can be reached with no cookie, and a
// simple text/plain POST does not preflight. A browser write must come
// from an allowlisted Origin, must not declare Sec-Fetch-Site: cross-site,
// and must use application/json when it carries a body. Same-site console
// calls (localhost:3000 → localhost:8080) and curl are not in this class.
// Returns the operator-facing reason, or empty when the write may proceed.
func browserWriteRefusal(r *http.Request) string {
	if r == nil || !unsafeMethod(r.Method) || !browserMediated(r) {
		return ""
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && corsAllowOrigin(r) == "" {
		return "cross-site write refused: origin is not allowlisted"
	}
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))) {
	case "", "same-origin", "same-site", "none":
	default:
		return "cross-site write refused"
	}
	if requestCarriesBody(r) && !jsonMediaType(r.Header.Get("Content-Type")) {
		return "browser writes must send application/json"
	}
	return ""
}

// rateLimiter is a per-key token bucket. v1 constants are deliberately
// tight on sign (human-paced approvals) and looser on verify (called per
// submit by admission paths); tune with production traffic, not theory.
// Defaults are documented here and overridable via environment (no behavior
// change when unset):
//
//	KUBONA_RATE_SIGN   "2,5"    (2 tokens/sec, burst 5)
//	KUBONA_RATE_VERIFY "20,50"  (20/sec, burst 50)
//	KUBONA_RATE_TENANT "5,15"
//	KUBONA_RATE_GRANT  "5,15"
//	KUBONA_RATE_LEDGER "5,15"   (ledger append / abort kill-switch)
//	KUBONA_RATE_CODESIGN "1,3"  (Go-owned LLM rerun; spend + egress)
//
// Format is "rate,burst" (float,int); malformed values fall back to the
// compiled default.
// The bucket map is bounded: past maxBuckets the longest-idle entry is
// evicted to make room, so spoofed-key floods cannot grow memory without
// bound. Eviction is fail-closed: when no idle entry exists to evict
// (same-instant flood), the new key is refused (429) instead of deleting an
// arbitrary live budget and sharing it (the old fail-open direction).
func rateFromEnv(key string, defRate float64, defBurst int) (float64, int) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return defRate, defBurst
	}
	parts := strings.Split(raw, ",")
	if len(parts) != 2 {
		return defRate, defBurst
	}
	rate, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	burst, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || rate <= 0 || burst <= 0 {
		return defRate, defBurst
	}
	return rate, burst
}

type rateLimiter struct {
	mu        sync.Mutex
	rate      float64 // tokens per second
	burst     int
	name      string
	buckets   map[string]*tokenBucket
	alertMu   sync.Mutex
	lastAlert time.Time
}

// maxRateBuckets caps per-limiter memory.
const maxRateBuckets = 10000

type tokenBucket struct {
	tokens float64
	last   time.Time
}

func newRateLimiter(rate float64, burst int) *rateLimiter {
	return &rateLimiter{rate: rate, burst: burst, buckets: map[string]*tokenBucket{}}
}

func newNamedRateLimiter(name string, rate float64, burst int) *rateLimiter {
	l := newRateLimiter(rate, burst)
	l.name = name
	return l
}

func namedRateFromEnv(name, key string, defRate float64, defBurst int) *rateLimiter {
	rate, burst := rateFromEnv(key, defRate, defBurst)
	return newNamedRateLimiter(name, rate, burst)
}

// allow reports whether key may proceed, consuming one token. A refusal
// emits one operator alert per minute per limiter; the alert is best-effort
// and never changes the admission decision.
func (l *rateLimiter) allow(key string) bool {
	allowed := l.allowLocked(key)
	if !allowed {
		l.notifyLimit(key)
	}
	return allowed
}

func (l *rateLimiter) notifyLimit(key string) {
	l.alertMu.Lock()
	if time.Since(l.lastAlert) < time.Minute {
		l.alertMu.Unlock()
		return
	}
	l.lastAlert = time.Now()
	l.alertMu.Unlock()
	name := l.name
	if name == "" {
		name = "edge"
	}
	go alerts.Notify(context.Background(), "rate_limit", "warning", fmt.Sprintf("limiter=%s key=%s", name, key))
}

func (l *rateLimiter) allowLocked(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= maxRateBuckets {
			// Evict the longest-idle entry to bound memory. One linear
			// scan, only on overflow — steady state never pays it.
			// Fail-closed: when every entry is fresh (same-instant
			// flood, no idle candidate), refuse the newcomer (429)
			// instead of deleting an arbitrary live budget and
			// sharing it.
			oldest, oldestAt := "", now
			for k, v := range l.buckets {
				if v.last.Before(oldestAt) {
					oldest, oldestAt = k, v.last
				}
			}
			if oldest == "" {
				return false
			}
			delete(l.buckets, oldest)
		}
		b = &tokenBucket{tokens: float64(l.burst), last: now}
		l.buckets[key] = b
	}
	b.tokens += now.Sub(b.last).Seconds() * l.rate
	if b.tokens > float64(l.burst) {
		b.tokens = float64(l.burst)
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// trustedProxy reports whether the direct peer is allowed to assert
// X-Forwarded-For. Loopback is always trusted (tests + local reverse
// proxies); anything else must appear in the KUBONA_TRUSTED_PROXIES
// allowlist (comma-separated IPs or CIDRs, e.g.
// "10.0.0.0/8,192.168.1.10"). Unlisted peers have their XFF ignored and
// share one bucket on their direct IP (stated, fail-closed: spoofing XFF
// from an untrusted peer buys nothing).
func trustedProxy(host string) bool {
	if host == "127.0.0.1" || host == "::1" {
		return true
	}
	raw := strings.TrimSpace(os.Getenv("KUBONA_TRUSTED_PROXIES"))
	if raw == "" {
		return false
	}
	ip := net.ParseIP(strings.TrimSpace(host))
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.Contains(part, "/") {
			_, cidr, err := net.ParseCIDR(part)
			if err != nil || ip == nil {
				continue
			}
			if cidr.Contains(ip) {
				return true
			}
			continue
		}
		if part == host {
			return true
		}
		if pip := net.ParseIP(part); pip != nil && ip != nil && pip.Equal(ip) {
			return true
		}
	}
	return false
}

// clientKey attributes a request for rate limiting. X-Forwarded-For is
// honored only from loopback or KUBONA_TRUSTED_PROXIES peers (no allowlist
// = loopback only); direct connections key on the remote IP WITHOUT the
// port — keying on RemoteAddr verbatim mints one bucket per TCP connection
// and the limiter never trips (caught live in F-4: 25 rapid curls, 25×201).
// Spoofing XFF from non-trusted peers buys nothing (shared direct-IP bucket).
func clientKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if trustedProxy(host) {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			return "xff:" + strings.TrimSpace(strings.Split(xff, ",")[0])
		}
	}
	return "addr:" + host
}
