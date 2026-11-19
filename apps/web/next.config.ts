import type { NextConfig } from 'next';

// Security headers (including the nonce-based CSP) are applied per-request in
// proxy.ts so Next.js can inject the nonce into its inline bootstrap scripts.
const nextConfig: NextConfig = {
  reactStrictMode: true,
  poweredByHeader: false,
};

export default nextConfig;
