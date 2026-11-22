import { createAppLock, type AppLockStore, type LocalAuth } from './appLock';

function setup(hardware = true, enrolled = true) {
  let enabled = false;
  const authenticateAsync = jest.fn<Promise<{ success: boolean; error?: string }>, [object?]>(
    async () => ({ success: true }),
  );
  const auth: LocalAuth = {
    hasHardwareAsync: async () => hardware,
    isEnrolledAsync: async () => enrolled,
    authenticateAsync,
  };
  const store: AppLockStore = {
    read: async () => enabled,
    write: async (value) => {
      enabled = value;
    },
  };
  return { lock: createAppLock(auth, store), authenticateAsync, isEnabled: () => enabled };
}

describe('appLock', () => {
  it('reports availability only when hardware exists and a method is enrolled', async () => {
    await expect(setup(true, true).lock.isAvailable()).resolves.toBe(true);
    await expect(setup(true, false).lock.isAvailable()).resolves.toBe(false);
    await expect(setup(false, true).lock.isAvailable()).resolves.toBe(false);
  });

  it('does not enable the lock without a successful authentication', async () => {
    const fake = setup();
    fake.authenticateAsync.mockResolvedValueOnce({ success: false, error: 'user_cancel' });

    await expect(fake.lock.enable()).rejects.toThrow(/not completed/);
    expect(fake.isEnabled()).toBe(false);
  });

  it('persists the toggle only after a successful confirmation', async () => {
    const fake = setup();
    await expect(fake.lock.isEnabled()).resolves.toBe(false);

    await fake.lock.enable();
    expect(fake.isEnabled()).toBe(true);
    expect(fake.authenticateAsync).toHaveBeenCalledWith(
      expect.objectContaining({ promptMessage: 'Confirm to enable app lock' }),
    );

    await expect(fake.lock.unlock()).resolves.toBe(true);
    await fake.lock.disable();
    expect(fake.isEnabled()).toBe(false);
  });

  it('does not disable the lock when the confirmation is cancelled', async () => {
    const fake = setup();
    await fake.lock.enable();
    fake.authenticateAsync.mockResolvedValueOnce({ success: false, error: 'user_cancel' });

    await expect(fake.lock.disable()).rejects.toThrow(/not completed/);
    expect(fake.isEnabled()).toBe(true);
  });

  it('refuses to enable on a device with no enrolled authentication', async () => {
    const fake = setup(true, false);
    await expect(fake.lock.enable()).rejects.toThrow(/no enrolled/);
    expect(fake.authenticateAsync).not.toHaveBeenCalled();
  });

  it('returns false from unlock when authentication fails', async () => {
    const fake = setup();
    fake.authenticateAsync.mockResolvedValueOnce({
      success: false,
      error: 'authentication_failed',
    });
    await expect(fake.lock.unlock()).resolves.toBe(false);
  });
});
