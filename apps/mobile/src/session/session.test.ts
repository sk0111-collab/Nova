const mockSetTokens = jest.fn<Promise<void>, [unknown]>(async () => {});
const mockRestoreSession = jest.fn(async () => false);
const mockLogout = jest.fn(async () => {});
const mockLogin = jest.fn();
const mockMe = jest.fn();
const mockMfaVerify = jest.fn();

jest.mock('@/api/client', () => ({
  mobileSessionApi: {
    setTokens: (tokens: unknown) => mockSetTokens(tokens),
    restoreSession: () => mockRestoreSession(),
    logout: () => mockLogout(),
    api: {
      login: (...args: unknown[]) => mockLogin(...args),
      me: () => mockMe(),
      mfaVerify: (...args: unknown[]) => mockMfaVerify(...args),
    },
  },
}));

import { useSession } from './session';

const sessionUser = {
  id: 'u1',
  username: 'alice',
  email: 'alice@example.com',
  display_name: 'Alice',
  email_verified: true,
};

function reset(): void {
  useSession.setState({
    user: null,
    status: 'loading',
    mfaTicket: null,
    error: null,
  });
  jest.clearAllMocks();
}

describe('useSession', () => {
  beforeEach(reset);

  it('bootstrap authenticates a restored session', async () => {
    mockRestoreSession.mockResolvedValueOnce(true);
    mockMe.mockResolvedValueOnce({ ...sessionUser, id: 'me' });

    await useSession.getState().bootstrap();

    expect(useSession.getState().status).toBe('authenticated');
    expect(useSession.getState().user).toEqual({ ...sessionUser, id: 'me' });
  });

  it('bootstrap leaves the user anonymous when there is no stored session', async () => {
    mockRestoreSession.mockResolvedValueOnce(false);

    await useSession.getState().bootstrap();

    expect(useSession.getState().status).toBe('anonymous');
    expect(mockMe).not.toHaveBeenCalled();
  });

  it('login persists the token pair for a direct login', async () => {
    const result = { access_token: 'a', refresh_token: 'r', expires_in: 900, user: sessionUser };
    mockLogin.mockResolvedValueOnce(result);

    await expect(useSession.getState().login('alice', 'password')).resolves.toBe(result);

    expect(mockSetTokens).toHaveBeenCalledWith(result);
    expect(useSession.getState().status).toBe('authenticated');
    expect(useSession.getState().mfaTicket).toBeNull();
  });

  it('login keeps the MFA ticket and does not persist tokens until verification', async () => {
    mockLogin.mockResolvedValueOnce({ mfa_required: true, mfa_ticket: 'ticket-1' });

    await useSession.getState().login('alice', 'password');

    expect(useSession.getState().mfaTicket).toBe('ticket-1');
    expect(useSession.getState().status).toBe('loading');
    expect(mockSetTokens).not.toHaveBeenCalled();
  });

  it('mfaVerify completes login with the returned token pair', async () => {
    useSession.setState({ mfaTicket: 'ticket-1' });
    const result = { access_token: 'a2', refresh_token: 'r2', expires_in: 900, user: sessionUser };
    mockMfaVerify.mockResolvedValueOnce(result);

    await expect(useSession.getState().mfaVerify('123456')).resolves.toBe(true);

    expect(mockMfaVerify).toHaveBeenCalledWith('ticket-1', '123456');
    expect(mockSetTokens).toHaveBeenCalledWith(result);
    expect(useSession.getState().status).toBe('authenticated');
    expect(useSession.getState().mfaTicket).toBeNull();
  });

  it('logout clears the store and returns to anonymous', async () => {
    useSession.setState({ status: 'authenticated', user: sessionUser });

    await useSession.getState().logout();

    expect(mockLogout).toHaveBeenCalledTimes(1);
    expect(useSession.getState().status).toBe('anonymous');
    expect(useSession.getState().user).toBeNull();
  });
});
