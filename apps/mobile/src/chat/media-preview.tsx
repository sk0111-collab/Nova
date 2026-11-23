import { useEffect, useState } from 'react';
import { Image, Pressable, StyleSheet, Text, View } from 'react-native';
import { useAudioPlayer } from 'expo-audio';
import { File, Paths } from 'expo-file-system';
import { mobileSessionApi } from '@/api/client';
import { useTheme } from '@/theme';

import { downloadAndDecryptMedia } from './media';
import type { MediaMetadata } from './message-body';

type PreviewState =
  { kind: 'loading' } | { kind: 'ready'; uri: string } | { kind: 'error'; message: string };

function extensionFor(metadata: MediaMetadata): string {
  const fromName = metadata.file_name.includes('.') ? metadata.file_name.split('.').pop() : '';
  if (fromName && /^[a-z0-9]{1,5}$/i.test(fromName)) {
    return `.${fromName.toLowerCase()}`;
  }
  if (metadata.mime.startsWith('image/png')) return '.png';
  if (metadata.mime.startsWith('image/')) return '.jpg';
  if (metadata.mime.includes('ogg')) return '.ogg';
  if (metadata.mime.startsWith('audio/')) return '.m4a';
  return '.bin';
}

/** Verify and decrypt on receipt, then render a local-only preview. */
export function MediaPreview({ metadata }: { metadata: MediaMetadata }) {
  const theme = useTheme();
  const [state, setState] = useState<PreviewState>({ kind: 'loading' });
  const player = useAudioPlayer(
    state.kind === 'ready' && metadata.mime.startsWith('audio/') ? state.uri : null,
  );

  useEffect(() => {
    let active = true;
    setState({ kind: 'loading' });

    void (async () => {
      try {
        const bytes = await downloadAndDecryptMedia(mobileSessionApi.api, metadata);
        if (!active) {
          return;
        }
        const file = new File(
          Paths.cache,
          `nova-attachment-${metadata.attachment_id}${extensionFor(metadata)}`,
        );
        await file.write(bytes);
        if (active) {
          setState({ kind: 'ready', uri: file.uri });
        }
      } catch (error) {
        if (active) {
          setState({
            kind: 'error',
            message: error instanceof Error ? error.message : 'Attachment could not be opened.',
          });
        }
      }
    })();

    return () => {
      active = false;
    };
  }, [metadata.attachment_id, metadata.key, metadata.sha256, metadata.mime, metadata.file_name]);

  if (state.kind === 'loading') {
    return <Text style={{ color: theme.muted, fontSize: 12 }}>Loading attachment…</Text>;
  }
  if (state.kind === 'error') {
    return <Text style={{ color: theme.danger, fontSize: 12 }}>{state.message}</Text>;
  }

  if (metadata.mime.startsWith('image/')) {
    return <Image source={{ uri: state.uri }} style={styles.image} resizeMode="cover" />;
  }
  if (metadata.mime.startsWith('audio/')) {
    return (
      <View style={styles.audioRow}>
        <Pressable
          accessibilityRole="button"
          onPress={() => player.play()}
          style={[styles.playButton, { backgroundColor: theme.accent }]}
        >
          <Text style={{ color: '#FFFFFF', fontWeight: '700' }}>▶</Text>
        </Pressable>
        <Text style={{ color: theme.ink, flexShrink: 1 }}>{metadata.file_name}</Text>
      </View>
    );
  }
  return <Text style={{ color: theme.ink }}>📎 {metadata.file_name}</Text>;
}

const styles = StyleSheet.create({
  image: { width: 220, height: 160, borderRadius: 8, marginBottom: 6 },
  audioRow: { flexDirection: 'row', alignItems: 'center', gap: 8, marginBottom: 6 },
  playButton: {
    width: 32,
    height: 32,
    borderRadius: 16,
    alignItems: 'center',
    justifyContent: 'center',
  },
});
