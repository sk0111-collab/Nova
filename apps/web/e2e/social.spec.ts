import {
  expect,
  request,
  test,
  type APIRequestContext,
  type BrowserContext,
  type Page,
} from '@playwright/test';

import { apiLogin, apiRegisterAndVerify, retryTransient } from './helpers/api';
import { gotoAndHydrate, uniqueAccount, type TestAccount } from './helpers/auth';
import { clearRateLimits } from './helpers/reset-rate-limits';

const baseURL = process.env.E2E_BASE_URL ?? 'http://localhost:3000';
const apiURL = process.env.E2E_API_URL ?? 'http://localhost:8080';
// The local Docker stack can stall for minutes per request on this Windows host.
const apiTimeoutMs = 300_000;

interface PostWire {
  id: string;
  body: string;
}

interface PageWire<T> {
  items: T[];
  next_cursor?: string | null;
}

/** Logs in through the browser context's own request client so the refresh cookie lands there. */
async function authenticateContext(context: BrowserContext, account: TestAccount): Promise<void> {
  const response = await retryTransient(() =>
    context.request.post(`${apiURL}/v1/auth/login`, {
      data: { identifier: account.email, password: account.password },
      headers: { 'X-Nova-Client': 'web' },
      timeout: apiTimeoutMs,
    }),
  );
  if (!response.ok()) {
    throw new Error(`context login failed (${response.status()}): ${await response.text()}`);
  }
}

async function withApi<T>(
  token: string | undefined,
  run: (context: APIRequestContext) => Promise<T>,
): Promise<T> {
  const headers: Record<string, string> = { 'X-Nova-Client': 'web' };
  if (token !== undefined) {
    headers.Authorization = `Bearer ${token}`;
  }
  const context = await request.newContext({
    baseURL: apiURL,
    extraHTTPHeaders: headers,
    timeout: apiTimeoutMs,
  });
  try {
    return await retryTransient(() => run(context), 5);
  } finally {
    await context.dispose();
  }
}

async function apiCreatePost(token: string, body: string): Promise<PostWire> {
  return withApi(token, async (context) => {
    const response = await context.post('/v1/posts', { data: { body, visibility: 'public' } });
    if (!response.ok()) {
      throw new Error(`create post failed (${response.status()}): ${await response.text()}`);
    }
    return (await response.json()) as PostWire;
  });
}

async function apiUserPosts(token: string, userId: string): Promise<PostWire[]> {
  return withApi(token, async (context) => {
    const response = await context.get(`/v1/users/${encodeURIComponent(userId)}/posts`);
    if (!response.ok()) {
      throw new Error(`list posts failed (${response.status()}): ${await response.text()}`);
    }
    return ((await response.json()) as PageWire<PostWire>).items ?? [];
  });
}

async function apiLikePost(token: string, postId: string): Promise<void> {
  await withApi(token, async (context) => {
    const response = await context.post(`/v1/posts/${encodeURIComponent(postId)}/like`);
    if (!response.ok()) {
      throw new Error(`like failed (${response.status()}): ${await response.text()}`);
    }
  });
}

async function apiCommentPost(token: string, postId: string, body: string): Promise<void> {
  await withApi(token, async (context) => {
    const response = await context.post(`/v1/posts/${encodeURIComponent(postId)}/comments`, {
      data: { body },
    });
    if (!response.ok()) {
      throw new Error(`comment failed (${response.status()}): ${await response.text()}`);
    }
  });
}

async function attachCreateMedia(
  page: Page,
  file: { name: string; mimeType: string; buffer: Buffer },
): Promise<void> {
  await page.waitForFunction(() => {
    const input = document.querySelector<HTMLInputElement>('input[type="file"]');
    if (input === null) {
      return false;
    }
    return Object.keys(input).some((key) => {
      if (!key.startsWith('__reactProps$')) {
        return false;
      }
      const props = input[key as keyof HTMLInputElement] as unknown as Record<string, unknown>;
      return typeof props.onChange === 'function';
    });
  });
  await page.locator('input[type="file"]').setInputFiles(file);
}

function uniqueTag(prefix: string): string {
  return `${prefix}${Date.now().toString(36)}${Math.floor(Math.random() * 1000)}`.slice(0, 50);
}

test('create, like, comment, and delete a post from the web UI', async ({ browser }) => {
  test.setTimeout(900_000);
  clearRateLimits();
  const author = uniqueAccount('sociala');
  const other = uniqueAccount('socialb');
  const context = await browser.newContext({ baseURL });
  context.setDefaultTimeout(apiTimeoutMs);
  const page = await context.newPage();

  try {
    await apiRegisterAndVerify(author);
    await apiRegisterAndVerify(other);
    await authenticateContext(context, author);

    await gotoAndHydrate(page, '/app/create');
    await expect(page.getByTestId('create-page')).toBeVisible();
    const tag = uniqueTag('create');
    const body = `Created from the web UI #${tag}`;
    await page.getByLabel('Post body').fill(body);
    await expect(page.getByTestId('hashtag-preview')).toContainText(`#${tag}`);
    await page.getByLabel('Visibility').selectOption('public');
    await attachCreateMedia(page, {
      name: 'social-pixel.png',
      mimeType: 'image/png',
      buffer: Buffer.from(
        'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAusB9Y9Y2WkAAAAASUVORK5CYII=',
        'base64',
      ),
    });
    await expect(page.getByText('1 file selected.')).toBeVisible();
    await page.getByTestId('submit-post').click();

    await expect(page).toHaveURL(/\/app\/feed/, { timeout: 300_000 });
    // On this Windows dev server a client-side route push can leave the new
    // route mounted without running its data effect. Reload the feed directly,
    // as the other social tests do, before asserting server-backed content.
    await gotoAndHydrate(page, '/app/feed');
    await expect(page.getByTestId('feed-page')).toBeVisible();
    const created = page.getByTestId('post-card').filter({ hasText: body });
    await expect(created).toBeVisible();
    await expect(created.getByTestId('hashtag-link')).toContainText(`#${tag}`);
    await expect(created.locator('img.post-media')).toBeVisible();

    const authorSession = await apiLogin(author);
    const otherSession = await apiLogin(other);
    const posts = await apiUserPosts(authorSession.accessToken, authorSession.userId);
    const post = posts.find((entry) => entry.body === body);
    expect(post).toBeDefined();
    await apiLikePost(otherSession.accessToken, post!.id);
    await apiCommentPost(otherSession.accessToken, post!.id, 'Nice post from E2E');

    await gotoAndHydrate(page, '/app/feed');
    const refreshed = page.getByTestId('post-card').filter({ hasText: body });
    await expect(refreshed).toBeVisible();
    await expect(refreshed.getByTestId('like-count')).toHaveText('1');
    await expect(refreshed.getByTestId('comment-count')).toHaveText('1');
    await refreshed.getByRole('button', { name: /Comments/ }).click();
    await expect(refreshed.getByTestId('comment-item')).toContainText('Nice post from E2E');
    await refreshed.getByRole('button', { name: /Like/ }).click();
    await expect(refreshed.getByTestId('like-count')).toHaveText('2');

    await refreshed.getByRole('button', { name: 'Delete post' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Delete post' }).click();
    await expect(refreshed).toHaveCount(0);
  } finally {
    await context.close();
  }
});

test('explore search and profile follow/block flows work on direct loads', async ({ browser }) => {
  test.setTimeout(900_000);
  clearRateLimits();
  const author = uniqueAccount('socialc');
  const viewer = uniqueAccount('sociald');
  const context = await browser.newContext({ baseURL });
  context.setDefaultTimeout(apiTimeoutMs);
  const page = await context.newPage();

  try {
    await apiRegisterAndVerify(author);
    await apiRegisterAndVerify(viewer);
    const authorSession = await apiLogin(author);
    const tag = uniqueTag('explore');
    const body = `Public explore post #${tag}`;
    await apiCreatePost(authorSession.accessToken, body);
    await authenticateContext(context, viewer);

    await gotoAndHydrate(page, `/app/explore?tab=hashtags&q=${tag}`);
    await expect(page.getByTestId('explore-page')).toBeVisible();
    const hashtagResult = page.getByTestId('hashtag-result').filter({ hasText: `#${tag}` });
    await expect(hashtagResult.first().or(page.getByTestId('post-card').first())).toBeVisible();
    if ((await hashtagResult.count()) > 0) {
      await hashtagResult.first().click();
      await expect(page).toHaveURL(/tab=posts/);
    }
    const found = page.getByTestId('post-card').filter({ hasText: body });
    await expect(found).toBeVisible();
    await expect(found.getByTestId('hashtag-link')).toContainText(`#${tag}`);

    await gotoAndHydrate(page, `/app/explore?tab=users&q=${author.username}`);
    await expect(
      page
        .getByTestId('user-result')
        .filter({ hasText: `@${author.username}` })
        .first(),
    ).toContainText(`@${author.username}`);

    await gotoAndHydrate(page, `/app/profile/${author.username}`);
    await expect(page.getByTestId('profile-display-name')).toBeVisible();
    await expect(page.getByTestId('profile-username')).toContainText(`@${author.username}`);
    await expect(page.getByTestId('profile-counts')).toContainText('Posts');
    await expect(page.getByTestId('profile-posts').getByTestId('post-card')).toContainText(body);

    await page.getByTestId('follow-button').click();
    await expect(page.getByTestId('follow-button')).toHaveText('Following');
    await page.getByTestId('block-button').click();
    await expect(page.getByTestId('block-button')).toHaveText('Unblock');
    await page.getByTestId('block-button').click();
    await expect(page.getByTestId('block-button')).toHaveText('Block');
  } finally {
    await context.close();
  }
});

test('notifications show generic text, an unread count, and mark-read', async ({ browser }) => {
  test.setTimeout(900_000);
  clearRateLimits();
  const author = uniqueAccount('sociale');
  const actor = uniqueAccount('socialf');
  const context = await browser.newContext({ baseURL });
  context.setDefaultTimeout(apiTimeoutMs);
  const page = await context.newPage();

  try {
    await apiRegisterAndVerify(author);
    await apiRegisterAndVerify(actor);
    const authorSession = await apiLogin(author);
    const actorSession = await apiLogin(actor);
    const secretBody = `private notification body ${uniqueTag('notify')}`;
    const post = await apiCreatePost(authorSession.accessToken, secretBody);
    await apiLikePost(actorSession.accessToken, post.id);
    await authenticateContext(context, author);

    await gotoAndHydrate(page, '/app/notifications');
    await expect(page.getByTestId('notifications-page')).toBeVisible();
    await expect(
      page.getByTestId('notification-item').filter({ hasText: 'Liked your post' }),
    ).toBeVisible();
    const unreadText = await page.getByTestId('notification-unread-count').innerText();
    expect(Number.parseInt(unreadText, 10)).toBeGreaterThan(0);
    await expect(page.getByTestId('notifications-page')).not.toContainText(secretBody);

    await page.getByTestId('mark-read').click();
    await expect(page.getByTestId('notification-unread-count')).toHaveText('0 unread');
  } finally {
    await context.close();
  }
});
