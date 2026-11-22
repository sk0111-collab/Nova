import { mapPushProvider } from './provider';

describe('mapPushProvider', () => {
  it('maps native token platforms to backend providers', () => {
    expect(mapPushProvider('ios')).toBe('apns');
    expect(mapPushProvider('android')).toBe('fcm');
  });

  it('rejects web and unknown platforms', () => {
    expect(mapPushProvider('web')).toBeNull();
    expect(mapPushProvider('expo')).toBeNull();
    expect(mapPushProvider('')).toBeNull();
  });
});
