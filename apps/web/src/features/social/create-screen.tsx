'use client';

import { useRouter } from 'next/navigation';
import { useState, type ChangeEvent } from 'react';
import type { PostMediaInput, PostVisibility } from '@nova/api-client';
import { api } from '@/lib/api/client';
import { extractHashtags } from './hashtags';
import { uploadPublicMedia } from './media';
import { errorMessage } from './shape';
import { SocialShell } from './social-shell';

const MAX_MEDIA = 10;

/** Create a public or followers-only post with up to ten public-bucket files. */
export function CreateScreen() {
  const router = useRouter();
  const [body, setBody] = useState('');
  const [visibility, setVisibility] = useState<PostVisibility>('public');
  const [files, setFiles] = useState<File[]>([]);
  const [uploadedCount, setUploadedCount] = useState(0);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const hashtags = extractHashtags(body);

  function onFilesChange(event: ChangeEvent<HTMLInputElement>): void {
    const picked = Array.from(event.target.files ?? []);
    if (picked.length > MAX_MEDIA) {
      setError(`You can attach up to ${MAX_MEDIA} files.`);
      setFiles(picked.slice(0, MAX_MEDIA));
      return;
    }
    setError(null);
    setFiles(picked);
  }

  async function submit(): Promise<void> {
    const trimmed = body.trim();
    if (trimmed === '' && files.length === 0) {
      setError('Write something or attach media to create a post.');
      return;
    }
    setBusy(true);
    setError(null);
    setUploadedCount(0);
    try {
      const media: PostMediaInput[] = [];
      for (const [index, file] of files.entries()) {
        const uploaded = await uploadPublicMedia(file, 'post');
        media.push({ storage_key: uploaded.storageKey, kind: uploaded.kind });
        setUploadedCount(index + 1);
      }
      await api.createPost({ body: trimmed, visibility, media });
      setBody('');
      setFiles([]);
      setUploadedCount(0);
      router.push('/app/feed');
    } catch (err) {
      setError(errorMessage(err, 'Unable to create the post.'));
    } finally {
      setBusy(false);
    }
  }

  return (
    <SocialShell title="Create post" lede="Share an update with your followers or everyone.">
      <div className="card" data-testid="create-page">
        <form
          onSubmit={(event) => {
            event.preventDefault();
            void submit();
          }}
        >
          <div className="field">
            <label htmlFor="post-body">Post body</label>
            <textarea
              id="post-body"
              data-testid="post-body"
              value={body}
              maxLength={2000}
              rows={6}
              placeholder="What’s new? Use #hashtags to categorize your post."
              onChange={(event) => setBody(event.target.value)}
            />
          </div>

          <div className="field">
            <label htmlFor="post-visibility">Visibility</label>
            <select
              id="post-visibility"
              data-testid="visibility"
              value={visibility}
              onChange={(event) => setVisibility(event.target.value as PostVisibility)}
            >
              <option value="public">Public</option>
              <option value="followers">Followers</option>
            </select>
          </div>

          <div className="field">
            <label htmlFor="post-media">Media (up to 10)</label>
            <input
              id="post-media"
              data-testid="media-input"
              type="file"
              accept="image/jpeg,image/png,image/webp,video/mp4"
              multiple
              disabled={busy}
              onChange={onFilesChange}
            />
            <p className="social-hint">
              Images up to 10 MiB and videos up to 100 MiB are uploaded to Nova’s public media
              bucket.
            </p>
            {files.length > 0 ? (
              <p className="social-hint" aria-live="polite">
                {busy && uploadedCount > 0
                  ? `Uploaded ${uploadedCount} of ${files.length}…`
                  : `${files.length} file${files.length === 1 ? '' : 's'} selected.`}
              </p>
            ) : null}
          </div>

          <div className="hashtag-preview" data-testid="hashtag-preview">
            <span className="social-hint">Hashtags</span>
            {hashtags.length === 0 ? (
              <span className="social-hint">None yet</span>
            ) : (
              hashtags.map((tag) => (
                <span key={tag} className="hashtag-chip">
                  #{tag}
                </span>
              ))
            )}
          </div>

          {error !== null ? (
            <p className="form-error" role="alert">
              {error}
            </p>
          ) : null}

          <button className="btn" type="submit" data-testid="submit-post" disabled={busy}>
            {busy ? 'Publishing…' : 'Create post'}
          </button>
        </form>
      </div>
    </SocialShell>
  );
}
