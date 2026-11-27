import { useRouter } from 'expo-router';
import { useState } from 'react';
import { Pressable, ScrollView, StyleSheet, Text, TextInput, View } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import type { SearchUser } from '@nova/api-client';
import { mobileSessionApi } from '@/api/client';
import { useSession } from '@/session/session';
import { useTheme } from '@/theme';

export default function NewGroupScreen(): React.JSX.Element {
  const theme = useTheme();
  const router = useRouter();
  const currentUserId = useSession((state) => state.user?.id ?? '');
  const [name, setName] = useState('');
  const [query, setQuery] = useState('');
  const [results, setResults] = useState<SearchUser[]>([]);
  const [selected, setSelected] = useState<SearchUser[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function search(): Promise<void> {
    const term = query.trim();
    if (term === '') {
      setResults([]);
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const response = await mobileSessionApi.api.searchUsers(term);
      const chosen = new Set(selected.map((user) => user.id));
      setResults(
        response.items.filter((user) => user.id !== currentUserId && !chosen.has(user.id)),
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Unable to search users.');
    } finally {
      setBusy(false);
    }
  }

  async function create(): Promise<void> {
    setBusy(true);
    setError(null);
    try {
      const group = await mobileSessionApi.api.createGroup({
        type: 'group',
        name: name.trim(),
        member_ids: selected.map((user) => user.id),
      });
      router.replace({ pathname: '/chat/[id]', params: { id: group.id } });
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Unable to create the group.');
      setBusy(false);
    }
  }

  return (
    <SafeAreaView style={[styles.safeArea, { backgroundColor: theme.bg }]}>
      <View style={[styles.header, { borderBottomColor: theme.line }]}>
        <Pressable
          accessibilityRole="button"
          accessibilityLabel="Back"
          onPress={() => router.back()}
        >
          <Text style={{ color: theme.accent, fontSize: 18 }}>‹ Back</Text>
        </Pressable>
        <Text style={[styles.title, { color: theme.ink }]}>New group</Text>
      </View>
      <ScrollView contentContainerStyle={styles.content}>
        <Text style={[styles.section, { color: theme.ink }]}>Group name</Text>
        <TextInput
          accessibilityLabel="Group name"
          style={[styles.input, { borderColor: theme.line, color: theme.ink }]}
          value={name}
          maxLength={100}
          placeholder="Group name"
          placeholderTextColor={theme.muted}
          onChangeText={setName}
        />

        <Text style={[styles.section, { color: theme.ink }]}>Add members</Text>
        <View style={styles.row}>
          <TextInput
            accessibilityLabel="Member search"
            style={[styles.input, { borderColor: theme.line, color: theme.ink }]}
            value={query}
            placeholder="Search by username"
            placeholderTextColor={theme.muted}
            onChangeText={setQuery}
          />
          <Pressable
            accessibilityRole="button"
            accessibilityLabel="Search users"
            disabled={busy}
            onPress={() => void search()}
            style={[styles.button, { backgroundColor: theme.accent }]}
          >
            <Text style={styles.buttonText}>Search</Text>
          </Pressable>
        </View>

        {results.map((user) => (
          <View key={user.id} style={[styles.row, styles.listItem, { borderColor: theme.line }]}>
            <Text style={{ color: theme.ink, flexShrink: 1 }}>
              {user.display_name || user.username}
            </Text>
            <Pressable
              accessibilityRole="button"
              accessibilityLabel={`Add ${user.username}`}
              disabled={busy}
              onPress={() => {
                setSelected((current) => [...current, user]);
                setResults((current) => current.filter((item) => item.id !== user.id));
              }}
              style={[styles.button, { backgroundColor: theme.accent }]}
            >
              <Text style={styles.buttonText}>Add</Text>
            </Pressable>
          </View>
        ))}

        {selected.map((user) => (
          <View key={user.id} style={[styles.row, styles.listItem, { borderColor: theme.line }]}>
            <Text style={{ color: theme.ink, flexShrink: 1 }}>
              {user.display_name || user.username}
            </Text>
            <Pressable
              accessibilityRole="button"
              accessibilityLabel={`Remove ${user.username}`}
              disabled={busy}
              onPress={() =>
                setSelected((current) => current.filter((item) => item.id !== user.id))
              }
              style={[styles.button, { backgroundColor: theme.danger }]}
            >
              <Text style={styles.buttonText}>Remove</Text>
            </Pressable>
          </View>
        ))}

        {error !== null ? <Text style={{ color: theme.danger }}>{error}</Text> : null}
        <Pressable
          accessibilityRole="button"
          accessibilityLabel="Create group"
          disabled={busy || name.trim() === '' || selected.length === 0}
          onPress={() => void create()}
          style={[styles.create, { backgroundColor: theme.accent }]}
        >
          <Text style={[styles.buttonText, { fontSize: 16 }]}>Create group</Text>
        </Pressable>
      </ScrollView>
    </SafeAreaView>
  );
}

const styles = StyleSheet.create({
  safeArea: { flex: 1 },
  header: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    padding: 12,
    borderBottomWidth: StyleSheet.hairlineWidth,
  },
  title: { fontSize: 17, fontWeight: '600' },
  content: { padding: 16, gap: 8 },
  section: { fontSize: 16, fontWeight: '600', marginTop: 8 },
  row: { flexDirection: 'row', alignItems: 'center', gap: 8 },
  input: { flex: 1, borderWidth: 1, borderRadius: 10, paddingHorizontal: 12, paddingVertical: 8 },
  listItem: { borderWidth: 1, borderRadius: 10, padding: 10 },
  button: { borderRadius: 10, paddingHorizontal: 12, paddingVertical: 9 },
  buttonText: { color: '#FFFFFF', fontWeight: '600' },
  create: { borderRadius: 10, padding: 14, alignItems: 'center', marginTop: 16 },
});
