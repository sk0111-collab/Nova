import { NextResponse, type NextRequest } from 'next/server';

const apiOrigin = process.env.NEXT_PUBLIC_API_URL ?? 'http://localhost:8080';
const wsOrigin = apiOrigin.replace(/^http/, 'ws');
const mediaOrigin = process.env.NEXT_PUBLIC_MEDIA_ORIGIN ?? 'http://localhost:9000';
const isDev = process.env.NODE_ENV === 'development';

/**
 * Generates a per-request nonce so Next.js's own inline bootstrap scripts can
 * run under a strict CSP (Section 9.5 / 12.2). Next.js reads the nonce from the
 * Content-Security-Policy request header and applies it to all framework and
 * page scripts automatically.
 */
export function proxy(request: NextRequest) {
  const nonce = Buffer.from(crypto.randomUUID()).toString('base64');
  const csp = [
    "default-src 'self'",
    `script-src 'self' 'nonce-${nonce}' 'strict-dynamic'${isDev ? " 'unsafe-eval'" : ''}`,
    `connect-src 'self' ${apiOrigin} ${wsOrigin}`,
    `img-src 'self' data: blob: ${mediaOrigin}`,
    "style-src 'self' 'unsafe-inline'",
    "font-src 'self' data:",
    "object-src 'none'",
    "base-uri 'self'",
    "form-action 'self'",
    "frame-ancestors 'none'",
  ].join('; ');

  const requestHeaders = new Headers(request.headers);
  requestHeaders.set('x-nonce', nonce);
  requestHeaders.set('Content-Security-Policy', csp);

  const response = NextResponse.next({ request: { headers: requestHeaders } });
  response.headers.set('Content-Security-Policy', csp);
  response.headers.set('Strict-Transport-Security', 'max-age=31536000; includeSubDomains');
  response.headers.set('X-Content-Type-Options', 'nosniff');
  response.headers.set('Referrer-Policy', 'no-referrer');
  response.headers.set('Permissions-Policy', 'camera=(), microphone=(), geolocation=()');
  response.headers.set('X-Frame-Options', 'DENY');
  return response;
}

export const config = {
  matcher: ['/((?!_next/static|_next/image|favicon.ico).*)'],
};
