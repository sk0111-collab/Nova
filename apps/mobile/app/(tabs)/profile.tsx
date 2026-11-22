import { useRouter } from 'expo-router';
import { Pressable, StyleSheet, Text } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { useTheme } from '@/theme';

export default function ProfileScreen(): React.JSX.Element {
  const theme = useTheme();
  const router = useRouter();

  return (
    <SafeAreaView style={[styles.safeArea, { backgroundColor: theme.bg }]}>
      <Text style={[styles.title, { color: theme.ink }]}>Profile</Text>
      <Text style={{ color: theme.muted, marginBottom: 20 }}>
        Account, device, security, and privacy controls.
      </Text>
      <Pressable
        accessibilityRole="button"
        onPress={() => router.push('/settings')}
        style={[styles.row, { borderBottomColor: theme.line }]}
      >
        <Text style={[styles.rowLabel, { color: theme.ink }]}>Settings</Text>
        <Text style={{ color: theme.muted }}>›</Text>
      </Pressable>
    </SafeAreaView>
  );
}

const styles = StyleSheet.create({
  safeArea: { flex: 1, padding: 24 },
  title: { fontSize: 28, fontWeight: '700', marginBottom: 8 },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    paddingVertical: 16,
    borderBottomWidth: StyleSheet.hairlineWidth,
  },
  rowLabel: { fontSize: 16, fontWeight: '600' },
});
