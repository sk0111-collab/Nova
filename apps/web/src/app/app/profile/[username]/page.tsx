import { ProfileScreen } from '@/features/social/profile-screen';

export default async function ProfilePage({ params }: { params: Promise<{ username: string }> }) {
  const { username } = await params;
  return <ProfileScreen username={username} />;
}
