import { useState } from 'react';
import { Alert, Pressable, ScrollView, StyleSheet, Text, TextInput, View } from 'react-native';
import type { Conversation, GroupRole, SearchUser } from '@nova/api-client';
import { mobileSessionApi } from '@/api/client';
import { emitChatEvent } from '@/chat/events';
import { useTheme } from '@/theme';
import { groupEventText } from './event-text';

interface GroupManagementProps {
  initialConversation: Conversation;
  currentUserId: string;
  onChanged?(conversation: Conversation): void;
}

/** Mobile owner/admin controls for the P9 group lifecycle. */
export function GroupManagement({
  initialConversation,
  currentUserId,
  onChanged,
}: GroupManagementProps): React.JSX.Element {
  const theme = useTheme();
  const [conversation, setConversation] = useState(initialConversation);
  const [name, setName] = useState(initialConversation.name ?? '');
  const [query, setQuery] = useState('');
  const [results, setResults] = useState<SearchUser[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const canManage = conversation.role === 'owner' || conversation.role === 'admin';
  const canSetRole = conversation.role === 'owner';
  const existing = new Set([
    ...conversation.members.map((member) => member.user_id),
    currentUserId,
  ]);

  async function refresh(): Promise<void> {
    const updated = await mobileSessionApi.api.conversation(conversation.id);
    setConversation(updated);
    setName(updated.name ?? '');
    onChanged?.(updated);
    emitChatEvent({ kind: 'group-changed', conversationId: updated.id });
  }

  async function run(action: () => Promise<void>): Promise<void> {
    setBusy(true);
    setError(null);
    try {
      await action();
      await refresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Unable to update the group.');
    } finally {
      setBusy(false);
    }
  }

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
      setResults(response.items.filter((user) => !existing.has(user.id)));
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Unable to search users.');
    } finally {
      setBusy(false);
    }
  }

  function confirmLeave(): void {
    Alert.alert('Leave this group?', 'You will stop receiving new encrypted messages.', [
      { text: 'Cancel', style: 'cancel' },
      {
        text: 'Leave group',
        style: 'destructive',
        onPress: () => {
          void run(async () => {
            await mobileSessionApi.api.removeGroupMember(conversation.id, currentUserId);
            emitChatEvent({ kind: 'group-changed', conversationId: conversation.id });
          });
        },
      },
    ]);
  }

  function confirmRemove(userId: string, label: string): void {
    Alert.alert(`Remove ${label}?`, 'They will stop receiving new encrypted messages.', [
      { text: 'Cancel', style: 'cancel' },
      {
        text: 'Remove member',
        style: 'destructive',
        onPress: () => {
          void run(() => mobileSessionApi.api.removeGroupMember(conversation.id, userId));
        },
      },
    ]);
  }

  return (
    <ScrollView contentContainerStyle={styles.content}>
      <Text style={[styles.heading, { color: theme.ink }]}>Group settings</Text>
      {error !== null ? <Text style={{ color: theme.danger }}>{error}</Text> : null}

      {canManage ? (
        <View style={styles.row}>
          <TextInput
            accessibilityLabel="Group name"
            style={[styles.input, { borderColor: theme.line, color: theme.ink }]}
            value={name}
            maxLength={100}
            onChangeText={setName}
          />
          <Pressable
            accessibilityRole="button"
            accessibilityLabel="Rename group"
            disabled={busy || name.trim() === '' || name === conversation.name}
            onPress={() =>
              void run(async () => {
                await mobileSessionApi.api.renameGroup(conversation.id, { name: name.trim() });
              })
            }
            style={[styles.button, { backgroundColor: theme.accent }]}
          >
            <Text style={styles.buttonText}>Rename</Text>
          </Pressable>
        </View>
      ) : null}

      <Text style={[styles.section, { color: theme.ink }]}>
        Members ({conversation.members.length})
      </Text>
      {conversation.members.map((member) => {
        const label = member.display_name || member.username;
        const removable =
          canManage &&
          member.user_id !== currentUserId &&
          (conversation.role === 'owner' || (member.role !== 'owner' && member.role !== 'admin'));
        return (
          <View
            key={member.user_id}
            style={[styles.member, { borderColor: theme.line, backgroundColor: theme.surface }]}
          >
            <Text style={{ color: theme.ink, flexShrink: 1 }}>{label}</Text>
            <Text style={{ color: theme.muted }}>{member.role ?? 'member'}</Text>
            {canSetRole ? (
              <View style={styles.roles}>
                {(['owner', 'admin', 'member'] as GroupRole[]).map((role) => (
                  <Pressable
                    key={role}
                    accessibilityRole="button"
                    accessibilityLabel={`Set ${label} to ${role}`}
                    disabled={busy || (member.role ?? 'member') === role}
                    onPress={() =>
                      void run(async () => {
                        await mobileSessionApi.api.setGroupRole(conversation.id, member.user_id, {
                          role,
                        });
                      })
                    }
                    style={[
                      styles.roleButton,
                      { borderColor: theme.line },
                      (member.role ?? 'member') === role
                        ? { backgroundColor: theme.accent }
                        : undefined,
                    ]}
                  >
                    <Text style={{ color: theme.ink, fontSize: 11 }}>{role}</Text>
                  </Pressable>
                ))}
              </View>
            ) : null}
            {removable ? (
              <Pressable
                accessibilityRole="button"
                accessibilityLabel={`Remove ${label}`}
                onPress={() => confirmRemove(member.user_id, label)}
                style={[styles.button, { backgroundColor: theme.danger }]}
              >
                <Text style={styles.buttonText}>Remove</Text>
              </Pressable>
            ) : null}
          </View>
        );
      })}

      {canManage ? (
        <View>
          <Text style={[styles.section, { color: theme.ink }]}>Add a member</Text>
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
            <View key={user.id} style={[styles.member, { borderColor: theme.line }]}>
              <Text style={{ color: theme.ink, flexShrink: 1 }}>
                {user.display_name || user.username}
              </Text>
              <Pressable
                accessibilityRole="button"
                accessibilityLabel={`Add ${user.username}`}
                disabled={busy}
                onPress={() =>
                  void run(async () => {
                    await mobileSessionApi.api.addGroupMembers(conversation.id, {
                      user_ids: [user.id],
                    });
                    setResults((current) => current.filter((item) => item.id !== user.id));
                    setQuery('');
                  })
                }
                style={[styles.button, { backgroundColor: theme.accent }]}
              >
                <Text style={styles.buttonText}>Add</Text>
              </Pressable>
            </View>
          ))}
        </View>
      ) : null}

      <Pressable
        accessibilityRole="button"
        accessibilityLabel="Leave group"
        onPress={confirmLeave}
        style={[styles.leave, { borderColor: theme.danger }]}
      >
        <Text style={{ color: theme.danger, fontWeight: '600' }}>Leave group</Text>
      </Pressable>

      <Text style={[styles.section, { color: theme.ink }]}>System messages</Text>
      {(conversation.events ?? []).map((event) => (
        <Text key={event.id} style={{ color: theme.muted, paddingVertical: 4 }}>
          {groupEventText(event, currentUserId)}
        </Text>
      ))}
    </ScrollView>
  );
}

const styles = StyleSheet.create({
  content: { padding: 16, gap: 10 },
  heading: { fontSize: 22, fontWeight: '700' },
  section: { fontSize: 16, fontWeight: '600', marginTop: 12 },
  row: { flexDirection: 'row', gap: 8, alignItems: 'center' },
  input: { flex: 1, borderWidth: 1, borderRadius: 10, paddingHorizontal: 12, paddingVertical: 8 },
  button: { borderRadius: 10, paddingHorizontal: 12, paddingVertical: 9 },
  buttonText: { color: '#FFFFFF', fontWeight: '600' },
  member: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    padding: 10,
    borderWidth: 1,
    borderRadius: 10,
  },
  roles: { flexDirection: 'row', gap: 4 },
  roleButton: { borderWidth: 1, borderRadius: 8, paddingHorizontal: 6, paddingVertical: 4 },
  leave: {
    marginTop: 16,
    padding: 12,
    borderWidth: 1,
    borderRadius: 10,
    alignItems: 'center',
  },
});
