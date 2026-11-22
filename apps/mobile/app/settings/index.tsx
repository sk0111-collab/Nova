import { useRouter } from 'expo-router';
import { Pressable, StyleSheet, Text, View } from 'react-native';
import { AuthCard } from '@/components/AuthUI';
import { useTheme } from '@/theme';

export default function SettingsScreen(): React.JSX.Element {
  const theme = useTheme();
  const router = useRouter();

  const items = [
    { label: 'Devices and sessions', route: '/settings/devices' },
    { label: 'Security', route: '/settings/security' },
    { label: 'Privacy', route: '/settings/privacy' },
    { label: 'App lock', route: '/settings/app-lock' },
  ] as const;

  return (
    <AuthCard title="Settings" subtitle="Manage this account and this device.">
      <View style={styles.list}>
        {items.map((item) => (
          <Pressable
            key={item.route}
            accessibilityRole="button"
            onPress={() => router.push(item.route)}
            style={[styles.row, { borderBottomColor: theme.line }]}
          >
            <Text style={[styles.rowLabel, { color: theme.ink }]}>{item.label}</Text>
            <Text style={{ color: theme.muted }}>›</Text>
          </Pressable>
        ))}
      </View>
    </AuthCard>
  );
}

const styles = StyleSheet.create({
  list: { marginTop: 8 },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    paddingVertical: 16,
    borderBottomWidth: StyleSheet.hairlineWidth,
  },
  rowLabel: { fontSize: 16, fontWeight: '600' },
});
