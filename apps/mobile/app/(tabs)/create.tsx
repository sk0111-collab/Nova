import type { CreatePostRequest, PostMediaInput, PostVisibility } from '@nova/api-client';
import { useState } from 'react';
import { Image, Pressable, ScrollView, StyleSheet, Text, TextInput, View } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { mobileSessionApi } from '@/api/client';
import { pickSocialMedia, uploadSocialMedia, type PickedSocialMedia } from '@/social/media';
import { errorMessage } from '@/social/normalize';
import { useTheme } from '@/theme';

type StoryAudience = 'public' | 'followers';

export default function CreateScreen(): React.JSX.Element {
  const theme = useTheme();
  const [body, setBody] = useState('');
  const [visibility, setVisibility] = useState<PostVisibility>('public');
  const [media, setMedia] = useState<PickedSocialMedia[]>([]);
  const [storyFile, setStoryFile] = useState<PickedSocialMedia | null>(null);
  const [storyAudience, setStoryAudience] = useState<StoryAudience>('followers');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [success, setSuccess] = useState<string | null>(null);

  const choosePostMedia = async (): Promise<void> => {
    setError(null);
    try {
      const picked = await pickSocialMedia('post', 10 - media.length);
      if (picked.length > 0) {
        setMedia((current) => [...current, ...picked].slice(0, 10));
      }
    } catch (err) {
      setError(errorMessage(err, 'Unable to add media.'));
    }
  };

  const chooseStoryMedia = async (): Promise<void> => {
    setError(null);
    try {
      const picked = await pickSocialMedia('story', 1);
      setStoryFile(picked[0] ?? null);
    } catch (err) {
      setError(errorMessage(err, 'Unable to add story media.'));
    }
  };

  const publishPost = async (): Promise<void> => {
    const text = body.trim();
    if (text.length > 2000 || (text.length === 0 && media.length === 0)) {
      setError('Write up to 2000 characters or attach media.');
      return;
    }
    setBusy(true);
    setError(null);
    setSuccess(null);
    try {
      const uploaded: PostMediaInput[] = [];
      for (const file of media) {
        uploaded.push(await uploadSocialMedia(mobileSessionApi.api, file, 'post'));
      }
      const input: CreatePostRequest = { body: text, visibility, media: uploaded };
      await mobileSessionApi.api.createPost(input);
      setBody('');
      setMedia([]);
      setSuccess('Post published.');
    } catch (err) {
      setError(errorMessage(err, 'Unable to publish this post.'));
    } finally {
      setBusy(false);
    }
  };

  const publishStory = async (): Promise<void> => {
    if (!storyFile) {
      setError('Choose an image or video for your story first.');
      return;
    }
    setBusy(true);
    setError(null);
    setSuccess(null);
    try {
      const uploaded = await uploadSocialMedia(mobileSessionApi.api, storyFile, 'story');
      await mobileSessionApi.api.createStory({
        storage_key: uploaded.storage_key,
        kind: uploaded.kind,
        audience: storyAudience,
      });
      setStoryFile(null);
      setSuccess('Story shared for 24 hours.');
    } catch (err) {
      setError(errorMessage(err, 'Unable to share this story.'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <SafeAreaView style={[styles.safeArea, { backgroundColor: theme.bg }]}>
      <ScrollView contentContainerStyle={styles.content}>
        <Text style={[styles.title, { color: theme.ink }]}>Create</Text>

        <Text style={[styles.section, { color: theme.ink }]}>New post</Text>
        <TextInput
          value={body}
          onChangeText={setBody}
          placeholder="What is happening?"
          placeholderTextColor={theme.muted}
          multiline
          maxLength={2000}
          accessibilityLabel="Post body"
          style={[
            styles.input,
            { color: theme.ink, borderColor: theme.line, backgroundColor: theme.surface },
          ]}
        />
        <View style={styles.row}>
          {(['public', 'followers'] as PostVisibility[]).map((value) => (
            <Pressable
              key={value}
              accessibilityRole="button"
              onPress={() => setVisibility(value)}
              style={[
                styles.choice,
                {
                  backgroundColor: visibility === value ? theme.accent : theme.surface,
                  borderColor: theme.line,
                },
              ]}
            >
              <Text style={{ color: visibility === value ? '#FFFFFF' : theme.ink }}>
                {value === 'public' ? 'Public' : 'Followers'}
              </Text>
            </Pressable>
          ))}
        </View>
        <Pressable
          accessibilityRole="button"
          disabled={busy || media.length >= 10}
          onPress={() => void choosePostMedia()}
        >
          <Text style={{ color: theme.accent, fontWeight: '600' }}>
            {media.length >= 10 ? '10 media attached' : 'Add photo or video'}
          </Text>
        </Pressable>
        <View style={styles.row}>
          {media.map((file, index) =>
            file.kind === 'image' ? (
              <Image key={`${file.uri}-${index}`} source={{ uri: file.uri }} style={styles.thumb} />
            ) : (
              <View
                key={`${file.uri}-${index}`}
                style={[styles.thumb, styles.thumbLabel, { backgroundColor: theme.surface }]}
              >
                <Text style={{ color: theme.ink }}>Video</Text>
              </View>
            ),
          )}
        </View>
        <Pressable
          accessibilityRole="button"
          disabled={busy}
          onPress={() => void publishPost()}
          style={[styles.primary, { backgroundColor: theme.accent }]}
        >
          <Text style={styles.buttonLabel}>{busy ? 'Publishing…' : 'Publish post'}</Text>
        </Pressable>

        <Text style={[styles.section, { color: theme.ink }]}>New story</Text>
        <Pressable
          accessibilityRole="button"
          disabled={busy}
          onPress={() => void chooseStoryMedia()}
        >
          <Text style={{ color: theme.accent, fontWeight: '600' }}>
            {storyFile ? 'Change story media' : 'Choose story media'}
          </Text>
        </Pressable>
        <View style={styles.row}>
          {(['followers', 'public'] as StoryAudience[]).map((value) => (
            <Pressable
              key={value}
              accessibilityRole="button"
              onPress={() => setStoryAudience(value)}
              style={[
                styles.choice,
                {
                  backgroundColor: storyAudience === value ? theme.accent : theme.surface,
                  borderColor: theme.line,
                },
              ]}
            >
              <Text style={{ color: storyAudience === value ? '#FFFFFF' : theme.ink }}>
                {value === 'public' ? 'Public' : 'Followers'}
              </Text>
            </Pressable>
          ))}
        </View>
        <Pressable
          accessibilityRole="button"
          disabled={busy}
          onPress={() => void publishStory()}
          style={[styles.primary, { backgroundColor: theme.accent }]}
        >
          <Text style={styles.buttonLabel}>{busy ? 'Sharing…' : 'Share story'}</Text>
        </Pressable>

        {error !== null ? <Text style={{ color: theme.danger }}>{error}</Text> : null}
        {success !== null ? <Text style={{ color: theme.success }}>{success}</Text> : null}
      </ScrollView>
    </SafeAreaView>
  );
}

const styles = StyleSheet.create({
  safeArea: { flex: 1 },
  content: { padding: 16, paddingBottom: 32 },
  title: { fontSize: 28, fontWeight: '700', marginBottom: 16 },
  section: { fontSize: 18, fontWeight: '700', marginTop: 20, marginBottom: 8 },
  input: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 10,
    padding: 12,
    minHeight: 96,
    marginBottom: 12,
  },
  row: { flexDirection: 'row', flexWrap: 'wrap', gap: 8, marginBottom: 12 },
  choice: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 99,
    paddingVertical: 6,
    paddingHorizontal: 14,
  },
  primary: { borderRadius: 10, paddingVertical: 12, alignItems: 'center', marginTop: 8 },
  buttonLabel: { color: '#FFFFFF', fontWeight: '700' },
  thumb: { width: 64, height: 64, borderRadius: 8 },
  thumbLabel: { alignItems: 'center', justifyContent: 'center' },
});
