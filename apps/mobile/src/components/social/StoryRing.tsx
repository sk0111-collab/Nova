import { useRouter } from 'expo-router';
import { Image, Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import { useAuthorIdentity } from '@/social/identity';
import type { StoryGroup } from '@/social/normalize';
import { useTheme } from '@/theme';

function initials(name: string): string {
  return name
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((part) => part.charAt(0).toUpperCase())
    .join('');
}

function StoryChip({ group }: { group: StoryGroup }): React.JSX.Element | null {
  const theme = useTheme();
  const router = useRouter();
  const identity = useAuthorIdentity(group.authorId);
  const story = group.stories.find((entry) => !entry.viewed) ?? group.stories[0];
  if (!story) {
    return null;
  }
  const label = identity?.displayName || group.displayName || group.username || 'Nova user';
  const avatarUrl = identity?.avatarUrl ?? group.avatarUrl;

  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={`View story from ${label}`}
      onPress={() => router.push({ pathname: '/story/[id]', params: { id: story.id } })}
      style={styles.item}
    >
      <View style={[styles.ring, { borderColor: group.viewed ? theme.line : theme.accent }]}>
        {avatarUrl ? (
          <Image source={{ uri: avatarUrl }} style={styles.avatar} />
        ) : (
          <View style={[styles.fallback, { backgroundColor: theme.bubbleTheirs }]}>
            <Text style={{ color: theme.ink }}>{initials(label)}</Text>
          </View>
        )}
      </View>
      <Text numberOfLines={1} style={[styles.label, { color: theme.ink }]}>
        {label}
      </Text>
    </Pressable>
  );
}

export function StoryRing({ groups }: { groups: StoryGroup[] }): React.JSX.Element {
  const theme = useTheme();
  if (groups.length === 0) {
    return <Text style={{ color: theme.muted, marginBottom: 12 }}>No stories yet.</Text>;
  }
  return (
    <ScrollView horizontal showsHorizontalScrollIndicator={false} style={styles.strip}>
      {groups.map((group) => (
        <StoryChip key={group.authorId || group.stories[0]?.id} group={group} />
      ))}
    </ScrollView>
  );
}

const styles = StyleSheet.create({
  strip: { marginBottom: 16 },
  item: { alignItems: 'center', width: 78, marginRight: 12 },
  ring: { borderWidth: 2, borderRadius: 99, padding: 2 },
  avatar: { width: 56, height: 56, borderRadius: 28 },
  fallback: {
    width: 56,
    height: 56,
    borderRadius: 28,
    alignItems: 'center',
    justifyContent: 'center',
  },
  label: { fontSize: 12, marginTop: 6 },
});
