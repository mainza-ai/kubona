// Security-header predicates (Phase-2 console credibility).
//
// HSTS is a production-only header: sending it on a localhost dev server is
// harmless in most browsers but can pin a throwaway port in hosted dev
// proxies, so the console omits it for loopback API targets and sends it
// everywhere else. No invented numbers: max-age 31536000 is the documented
// one-year value; includeSubDomains matches the single-origin console.
export const HSTS_HEADER_VALUE = 'max-age=31536000; includeSubDomains';

// Exact CSP hash for the static <style> block emitted by the bridge's
// self-contained HTML5 manuscript reader (platform/bridge/manuscript_sections.py).
// The reader is rendered in a srcDoc iframe that inherits this console CSP, so
// style-src must allow this one immutable stylesheet by hash (never
// 'unsafe-inline'). The hash is pinned cross-language by
// platform/tests/test_manuscript_html_cosmetics.py.
export const MANUSCRIPT_READER_STYLE_HASH = 'sha256-Os/plNdRwt5fPSMjT/VyFe4/HN6MbcmljepObqr28V0=';

/**
 * Content-Security-Policy with a per-request script nonce.
 *
 * script-src no longer allows 'unsafe-inline': Next injects the nonce from
 * the request CSP header into its own boot scripts, and the one custom inline
 * script in layout.tsx reads the same `x-nonce` request header. style-src is
 * self-only (no unsafe-inline): React style={{...}} attributes are allowed
 * only through the narrower style-src-attr directive, so inline <style>
 * elements/strings cannot inject CSS. Migrating remaining React style attrs
 * to utility classes is a visual-maintenance follow-up, not a CSP hole.
 */
export function buildCsp(nonce: string): string {
  const cleanNonce = (nonce || '').replace(/[^A-Za-z0-9+/=_-]/g, '');
  if (!cleanNonce) throw new Error('CSP nonce is required');
  return [
    "default-src 'self'",
    `script-src 'self' 'nonce-${cleanNonce}' 'strict-dynamic' 'wasm-unsafe-eval'`,
    "worker-src 'self'",
    `style-src 'self' '${MANUSCRIPT_READER_STYLE_HASH}'`,
    "style-src-attr 'unsafe-inline'",
    "img-src 'self' data: blob:",
    "font-src 'self' data:",
    "frame-src 'self' blob:",
    "connect-src 'self' http: https:",
    "object-src 'none'",
    "base-uri 'self'",
    "form-action 'self'",
    "frame-ancestors 'none'",
  ].join('; ');
}

/** Loopback hosts are local dev — HSTS stays off so it can never pin them. */
export function isLoopbackApiUrl(apiUrl: string): boolean {
  try {
    const host = new URL(apiUrl).hostname.toLowerCase().replace(/^\[|\]$/g, '');
    return host === 'localhost' || host === '127.0.0.1' || host === '::1';
  } catch {
    // Unparseable URL: the startup default is http://localhost:8080, so
    // treat it as local (omit HSTS) rather than risk pinning a dev box.
    return true;
  }
}

/**
 * HSTS value for a deployment, or null when the header must be omitted
 * (loopback/local dev). Blank input falls back to the localhost default,
 * mirroring the /api/config route.
 */
export function hstsHeaderForApiUrl(apiUrl: string | undefined): string | null {
  const url = (apiUrl ?? '').trim() || 'http://localhost:8080';
  return isLoopbackApiUrl(url) ? null : HSTS_HEADER_VALUE;
}
