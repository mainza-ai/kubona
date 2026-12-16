import { NextResponse, type NextRequest } from 'next/server';
import { buildCsp } from './lib/securityHeaders';

/**
 * Per-request nonce CSP (Next 16 proxy convention).
 *
 * The nonce is placed on the forwarded request headers so Next can stamp its
 * own boot scripts and layout.tsx can stamp the appearance prepaint script.
 */
export function proxy(request: NextRequest): NextResponse {
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  const nonce = btoa(Array.from(bytes, (b) => String.fromCharCode(b)).join(''));
  const csp = buildCsp(nonce);
  const requestHeaders = new Headers(request.headers);
  requestHeaders.set('x-nonce', nonce);
  requestHeaders.set('Content-Security-Policy', csp);
  const response = NextResponse.next({ request: { headers: requestHeaders } });
  response.headers.set('Content-Security-Policy', csp);
  return response;
}

export const config = {
  matcher: ['/((?!_next/static|_next/image|favicon.ico|assets/).*)'],
};
