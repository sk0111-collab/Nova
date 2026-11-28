'use client';

import { createContext, useContext, useState, type ReactNode } from 'react';
import { ADMIN_ROLES, type AdminRole } from '@/lib/roles';

const API_URL = process.env.NEXT_PUBLIC_API_URL ?? 'http://localhost:8080';

export interface AdminSession {
  token: string;
  role: AdminRole;
  email: string;
  expiresAt: number;
}

type Pending =
  | {
      kind: 'setup';
      email: string;
      ticket: string;
      secret: string;
      otpauthUri: string;
      expiresIn: number;
    }
  | { kind: 'mfa'; email: string; ticket: string };

interface LoginPayload {
  setup_required?: boolean;
  setup_ticket?: string;
  otpauth_uri?: string;
  secret?: string;
  expires_in?: number;
  mfa_ticket?: string;
  access_token?: string;
  role?: string;
}

interface AdminSessionContextValue {
  session: AdminSession | null;
  pending: Pending | null;
  error: string | null;
  signIn: (email: string, password: string) => Promise<void>;
  complete: (code: string) => Promise<boolean>;
  signOut: () => void;
  clearError: () => void;
}

const AdminSessionContext = createContext<AdminSessionContextValue | null>(null);

async function postAuth(path: string, body: Record<string, string>): Promise<LoginPayload> {
  const response = await fetch(`${API_URL}${path}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
    body: JSON.stringify(body),
    cache: 'no-store',
    // The admin app never uses the user app's cookie jar.
    credentials: 'omit',
  });
  const payload = (await response.json().catch(() => null)) as
    (LoginPayload & { error?: { message?: string } }) | null;
  if (!response.ok) {
    throw new Error(payload?.error?.message ?? `Admin sign-in failed (${response.status})`);
  }
  if (payload === null) {
    throw new Error('Admin sign-in returned an empty response');
  }
  return payload;
}

function parseRole(value: string | undefined): AdminRole {
  if (value !== undefined && ADMIN_ROLES.includes(value as AdminRole)) {
    return value as AdminRole;
  }
  throw new Error('Admin sign-in returned an unknown role');
}

export function AdminSessionProvider({ children }: { children: ReactNode }) {
  const [session, setSession] = useState<AdminSession | null>(null);
  const [pending, setPending] = useState<Pending | null>(null);
  const [error, setError] = useState<string | null>(null);

  const value: AdminSessionContextValue = {
    session,
    pending,
    error,
    clearError: () => setError(null),
    signOut: () => {
      setSession(null);
      setPending(null);
      setError(null);
    },
    signIn: async (email, password) => {
      setError(null);
      try {
        const result = await postAuth('/v1/admin/auth/login', { email, password });
        if (result.setup_required === true) {
          if (
            typeof result.setup_ticket !== 'string' ||
            typeof result.secret !== 'string' ||
            typeof result.otpauth_uri !== 'string'
          ) {
            throw new Error('Admin setup response is incomplete');
          }
          setPending({
            kind: 'setup',
            email,
            ticket: result.setup_ticket,
            secret: result.secret,
            otpauthUri: result.otpauth_uri,
            expiresIn: result.expires_in ?? 600,
          });
          return;
        }
        if (typeof result.mfa_ticket !== 'string') {
          throw new Error('Admin sign-in did not return a TOTP ticket');
        }
        setPending({ kind: 'mfa', email, ticket: result.mfa_ticket });
      } catch (cause) {
        setError(cause instanceof Error ? cause.message : 'Admin sign-in failed');
      }
    },
    complete: async (code) => {
      if (pending === null) {
        return false;
      }
      setError(null);
      try {
        const result =
          pending.kind === 'setup'
            ? await postAuth('/v1/admin/auth/totp/confirm', {
                setup_ticket: pending.ticket,
                code,
              })
            : await postAuth('/v1/admin/auth/mfa/verify', {
                mfa_ticket: pending.ticket,
                code,
              });
        if (typeof result.access_token !== 'string') {
          throw new Error('Admin TOTP verification did not return a token');
        }
        setSession({
          token: result.access_token,
          role: parseRole(result.role),
          email: pending.email,
          expiresAt: Date.now() + (result.expires_in ?? 600) * 1000,
        });
        setPending(null);
        return true;
      } catch (cause) {
        setError(cause instanceof Error ? cause.message : 'TOTP verification failed');
        return false;
      }
    },
  };

  return <AdminSessionContext.Provider value={value}>{children}</AdminSessionContext.Provider>;
}

export function useAdminSession(): AdminSessionContextValue {
  const context = useContext(AdminSessionContext);
  if (context === null) {
    throw new Error('useAdminSession must be used inside AdminSessionProvider');
  }
  return context;
}
