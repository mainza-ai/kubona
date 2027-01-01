import { describe, it, expect } from 'vitest';
import { buildCsp, hstsHeaderForApiUrl, isLoopbackApiUrl, HSTS_HEADER_VALUE } from './securityHeaders';

describe('HSTS predicate (non-local deployments only)', () => {
  it('omits HSTS for localhost (local dev exemption)', () => {
    expect(hstsHeaderForApiUrl('http://localhost:8080')).toBeNull();
  });

  it('omits HSTS for 127.0.0.1 and ::1', () => {
    expect(hstsHeaderForApiUrl('http://127.0.0.1:8080')).toBeNull();
    expect(hstsHeaderForApiUrl('http://[::1]:8080')).toBeNull();
    expect(isLoopbackApiUrl('http://127.0.0.1:9')).toBe(true);
  });

  it('omits HSTS when unset (localhost default)', () => {
    expect(hstsHeaderForApiUrl(undefined)).toBeNull();
    expect(hstsHeaderForApiUrl('')).toBeNull();
  });

  it('omits HSTS for unparseable URLs (fail toward dev, never pin)', () => {
    expect(hstsHeaderForApiUrl('not a url')).toBeNull();
  });

  it('sends the one-year HSTS value for non-local deployments', () => {
    expect(hstsHeaderForApiUrl('https://console.example.com')).toBe(HSTS_HEADER_VALUE);
    expect(HSTS_HEADER_VALUE).toContain('max-age=31536000');
    expect(HSTS_HEADER_VALUE).toContain('includeSubDomains');
  });
});

describe('CSP nonce policy', () => {
  it('allows scripts by per-request nonce without script unsafe-inline', () => {
    const csp = buildCsp('abc123+/=');
    expect(csp).toContain("script-src 'self' 'nonce-abc123+/=' 'strict-dynamic' 'wasm-unsafe-eval'");
    expect(csp).not.toContain("'unsafe-eval'");
    expect(csp).not.toContain("script-src 'self' 'unsafe-inline'");
    expect(csp).not.toContain('ws:');
    expect(csp).not.toContain('wss:');
    expect(csp).toContain("connect-src 'self' http: https:");
    expect(csp).toContain("object-src 'none'");
    expect(csp).toContain(
      "style-src 'self' 'sha256-Os/plNdRwt5fPSMjT/VyFe4/HN6MbcmljepObqr28V0=';",
    );
    expect(csp).not.toContain("style-src 'self' 'unsafe-inline'");
    expect(csp).toContain("style-src-attr 'unsafe-inline'");
  });

  it('refuses an empty or unsafe nonce', () => {
    expect(() => buildCsp('')).toThrow();
    const csp = buildCsp("bad'; script-src *; //");
    expect(csp).toContain("nonce-badscript-src");
    expect(csp).not.toContain('script-src *');
  });
});
