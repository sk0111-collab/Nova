import type { PushProvider } from '@nova/api-client';

/** Maps a device push token platform to the backend provider name (Section 8.8). */
export function mapPushProvider(platform: string): PushProvider | null {
  switch (platform) {
    case 'ios':
      return 'apns';
    case 'android':
      return 'fcm';
    default:
      return null;
  }
}
