import * as Notifications from 'expo-notifications';
import { mobileSessionApi } from '@/api/client';
import { mapPushProvider } from './provider';

/**
 * Registers the device's native push token with the API (Section 12.3). The
 * development provider is log-only; a failure here must never block chat, so
 * all native/API errors are contained and reported as a boolean.
 *
 * The token is passed straight to the API and is never logged or persisted by
 * the app itself.
 */
export async function registerPushToken(deviceId: string): Promise<boolean> {
  try {
    const permission = await Notifications.requestPermissionsAsync();
    if (!permission.granted) {
      return false;
    }
    const token = await Notifications.getDevicePushTokenAsync();
    const provider = mapPushProvider(token.type);
    if (provider === null || typeof token.data !== 'string' || token.data.length === 0) {
      return false;
    }
    await mobileSessionApi.api.registerPushToken({
      device_id: deviceId,
      provider,
      token: token.data,
    });
    return true;
  } catch {
    return false;
  }
}
