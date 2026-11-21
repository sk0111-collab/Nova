import {
  ApiError,
  isLoginSuccess,
  type LoginResult,
  type LoginSuccess,
  type SessionUser,
  type User,
} from '@nova/api-client';
import { create } from 'zustand';
import { mobileSessionApi } from '@/api/client';

export type SessionStatus = 'loading' | 'authenticated' | 'anonymous';
export type CurrentUser = SessionUser | User;

interface SessionState {
  user: CurrentUser | null;
  status: SessionStatus;
  mfaTicket: string | null;
  error: string | null;
  bootstrap(): Promise<void>;
  login(identifier: string, password: string): Promise<LoginResult>;
  completeLogin(result: LoginSuccess): Promise<void>;
  mfaVerify(code: string): Promise<boolean>;
  logout(): Promise<void>;
  clearError(): void;
}

function messageOf(err: unknown, fallback: string): string {
  return err instanceof ApiError ? err.message : fallback;
}

export const useSession = create<SessionState>((set) => ({
  user: null,
  status: 'loading',
  mfaTicket: null,
  error: null,

  bootstrap: async () => {
    const restored = await mobileSessionApi.restoreSession();
    if (!restored) {
      set({ status: 'anonymous', user: null });
      return;
    }
    try {
      const user = await mobileSessionApi.api.me();
      set({ user, status: 'authenticated' });
    } catch {
      await mobileSessionApi.setTokens(null);
      set({ user: null, status: 'anonymous' });
    }
  },

  login: async (identifier, password) => {
    set({ error: null });
    try {
      const result = await mobileSessionApi.api.login(identifier, password);
      if (isLoginSuccess(result)) {
        await mobileSessionApi.setTokens(result);
        set({ user: result.user, status: 'authenticated', mfaTicket: null });
      } else {
        set({ mfaTicket: result.mfa_ticket });
      }
      return result;
    } catch (err) {
      set({ error: messageOf(err, 'Unable to sign in. Please try again.') });
      throw err;
    }
  },

  completeLogin: async (result) => {
    await mobileSessionApi.setTokens(result);
    set({ user: result.user, status: 'authenticated', mfaTicket: null, error: null });
  },

  mfaVerify: async (code) => {
    set({ error: null });
    const ticket = useSession.getState().mfaTicket;
    if (!ticket) {
      set({ error: 'Your sign-in session expired. Please sign in again.' });
      return false;
    }
    try {
      const result = await mobileSessionApi.api.mfaVerify(ticket, code);
      await mobileSessionApi.setTokens(result);
      set({ user: result.user, status: 'authenticated', mfaTicket: null });
      return true;
    } catch (err) {
      set({ error: messageOf(err, 'Invalid verification code.') });
      return false;
    }
  },

  logout: async () => {
    await mobileSessionApi.logout();
    set({ user: null, status: 'anonymous', mfaTicket: null, error: null });
  },

  clearError: () => set({ error: null }),
}));
