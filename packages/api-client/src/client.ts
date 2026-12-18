import { ApiError } from './errors';
import type {
  AttachmentDownloadResponse,
  AvatarUploadRequest,
  AvatarUploadResponse,
  BundlesResponse,
  ClientKind,
  Comment,
  CreateAttachmentRequest,
  CreateAttachmentResponse,
  CreateCommentRequest,
  CreatePostRequest,
  CreateStoryRequest,
  Conversation,
  BlockList,
  AddGroupMembersRequest,
  CreateGroupRequest,
  Device,
  DeviceBundle,
  FollowRequestList,
  FollowStatusResponse,
  FullPublicProfile,
  LoginResult,
  LoginSuccess,
  MfaRequired,
  MessageMeta,
  NotificationList,
  Page,
  Post,
  PublicMediaUploadRequest,
  PublicMediaUploadResponse,
  PreKeyInput,
  Profile,
  PublicProfile,
  RegisterDeviceRequest,
  RegisterPushTokenRequest,
  RealtimeTicket,
  SendMessageRequest,
  SearchUserList,
  SendMessageResult,
  Session,
  SignedPreKey,
  Story,
  StoryFeed,
  StoryViewList,
  TokenPair,
  TotpConfirmResult,
  TotpSetup,
  UpdateGroupNameRequest,
  UpdateGroupRoleRequest,
  User,
  WebAuthnCredentialJSON,
  WebAuthnLoginBeginResult,
  WebAuthnRegisterOptions,
} from './types';

/** Supplies the in-memory access token and performs silent refresh (Section 12.2). */
export interface TokenProvider {
  getAccessToken(): string | null;
  refresh(): Promise<string | null>;
}

export interface ApiClientOptions {
  baseUrl: string;
  client: ClientKind;
  tokenProvider?: TokenProvider;
  fetchImpl?: typeof fetch;
}

interface RequestOptions {
  method?: string;
  body?: unknown;
  auth?: boolean;
  retry?: boolean;
  signal?: AbortSignal;
}

/**
 * Typed client for the `/v1` API. Every authenticated request retries once
 * after a silent refresh on 401; the refresh itself is de-duplicated by the
 * TokenProvider so concurrent 401s share one in-flight refresh.
 */
export class ApiClient {
  readonly baseUrl: string;
  readonly client: ClientKind;
  private readonly tokenProvider: TokenProvider | undefined;
  private readonly fetchImpl: typeof fetch;

  constructor(options: ApiClientOptions) {
    this.baseUrl = options.baseUrl.replace(/\/$/, '');
    this.client = options.client;
    this.tokenProvider = options.tokenProvider;
    this.fetchImpl = options.fetchImpl ?? globalThis.fetch.bind(globalThis);
  }

  async request<T>(path: string, options: RequestOptions = {}): Promise<T> {
    const { method = 'GET', auth = false, retry = true, signal, body } = options;
    const init: RequestInit = {
      method,
      credentials: 'include',
      headers: this.buildHeaders(auth, body),
    };
    if (signal !== undefined) {
      init.signal = signal;
    }
    if (body !== undefined) {
      init.body = JSON.stringify(body);
    }
    const response = await this.fetchImpl(`${this.baseUrl}/v1${path}`, init);

    if (response.status === 401 && auth && retry && this.tokenProvider) {
      const refreshed = await this.tokenProvider.refresh();
      if (refreshed) {
        return this.request<T>(path, { ...options, retry: false });
      }
    }

    const payload = await this.readBody(response);
    if (!response.ok) {
      const envelope = (payload ?? {}) as {
        error?: { code?: string; message?: string; details?: Record<string, unknown> };
      };
      throw new ApiError(
        response.status,
        envelope.error?.code ?? 'internal',
        envelope.error?.message ?? `Request failed with status ${response.status}`,
        envelope.error?.details,
        parseRetryAfter(response.headers.get('Retry-After')),
      );
    }
    return payload as T;
  }

  private buildHeaders(auth: boolean, body: unknown): Record<string, string> {
    const headers: Record<string, string> = {
      'X-Nova-Client': this.client,
      Accept: 'application/json',
    };
    if (body !== undefined) {
      headers['Content-Type'] = 'application/json';
    }
    if (auth) {
      const token = this.tokenProvider?.getAccessToken();
      if (token) {
        headers.Authorization = `Bearer ${token}`;
      }
    }
    return headers;
  }

  private async readBody(response: Response): Promise<unknown> {
    if (response.status === 204) {
      return undefined;
    }
    const text = await response.text();
    if (!text) {
      return undefined;
    }
    try {
      return JSON.parse(text) as unknown;
    } catch {
      return undefined;
    }
  }

  // ---- Auth ----

  register(input: {
    email: string;
    username: string;
    password: string;
  }): Promise<{ user_id: string; verification_sent: boolean }> {
    return this.request('/auth/register', { method: 'POST', body: input });
  }

  verifyEmail(token: string): Promise<void> {
    return this.request('/auth/verify-email', { method: 'POST', body: { token } });
  }

  resendVerification(email: string): Promise<void> {
    return this.request('/auth/resend-verification', { method: 'POST', body: { email } });
  }

  login(identifier: string, password: string): Promise<LoginResult> {
    return this.request('/auth/login', { method: 'POST', body: { identifier, password } });
  }

  mfaVerify(mfaTicket: string, code: string): Promise<LoginSuccess> {
    return this.request('/auth/mfa/verify', {
      method: 'POST',
      body: { mfa_ticket: mfaTicket, code },
    });
  }

  refresh(): Promise<TokenPair> {
    return this.request('/auth/refresh', { method: 'POST', body: {} });
  }

  logout(): Promise<void> {
    return this.request('/auth/logout', { method: 'POST', auth: true, body: {} });
  }

  passwordForgot(email: string): Promise<void> {
    return this.request('/auth/password/forgot', { method: 'POST', body: { email } });
  }

  passwordReset(token: string, newPassword: string): Promise<void> {
    return this.request('/auth/password/reset', {
      method: 'POST',
      body: { token, new_password: newPassword },
    });
  }

  passwordChange(currentPassword: string, newPassword: string): Promise<void> {
    return this.request('/auth/password/change', {
      method: 'POST',
      auth: true,
      body: { current_password: currentPassword, new_password: newPassword },
    });
  }

  mfaTotpSetup(): Promise<TotpSetup> {
    return this.request('/auth/mfa/totp/setup', { method: 'POST', auth: true, body: {} });
  }

  mfaTotpConfirm(code: string): Promise<TotpConfirmResult> {
    return this.request('/auth/mfa/totp/confirm', { method: 'POST', auth: true, body: { code } });
  }

  mfaTotpDisable(password: string, code: string): Promise<void> {
    return this.request('/auth/mfa/totp/disable', {
      method: 'POST',
      auth: true,
      body: { password, code },
    });
  }

  passkeyRegisterBegin(): Promise<WebAuthnRegisterOptions> {
    return this.request('/auth/passkeys/register/begin', {
      method: 'POST',
      auth: true,
      body: {},
    });
  }

  /** `name` is a top-level ceremony field; the rest is the WebAuthn response. */
  passkeyRegisterFinish(input: {
    name: string;
    credential: WebAuthnCredentialJSON;
  }): Promise<{ id: string }> {
    const { name, credential } = input;
    return this.request('/auth/passkeys/register/finish', {
      method: 'POST',
      auth: true,
      body: { name, ...credential },
    });
  }

  passkeyLoginBegin(identifier?: string): Promise<WebAuthnLoginBeginResult> {
    return this.request('/auth/passkeys/login/begin', {
      method: 'POST',
      body: identifier === undefined ? {} : { identifier },
    });
  }

  passkeyLoginFinish(sessionRef: string, assertion: WebAuthnCredentialJSON): Promise<LoginSuccess> {
    return this.request('/auth/passkeys/login/finish', {
      method: 'POST',
      body: { session_ref: sessionRef, assertion },
    });
  }

  sessions(): Promise<{ items: Session[] }> {
    return this.request('/auth/sessions', { auth: true });
  }

  revokeSession(id: string): Promise<void> {
    return this.request(`/auth/sessions/${encodeURIComponent(id)}`, {
      method: 'DELETE',
      auth: true,
    });
  }

  // ---- Users ----

  me(): Promise<User> {
    return this.request('/users/me', { auth: true });
  }

  updateMe(
    patch: Partial<Pick<User, 'display_name' | 'bio' | 'visibility' | 'settings'>>,
  ): Promise<User> {
    return this.request('/users/me', { method: 'PATCH', auth: true, body: patch });
  }

  createAvatarUpload(input: AvatarUploadRequest): Promise<AvatarUploadResponse> {
    return this.request('/users/me/avatar', { method: 'POST', auth: true, body: input });
  }

  confirmAvatar(storageKey: string): Promise<Profile> {
    return this.request('/users/me/avatar/confirm', {
      method: 'POST',
      auth: true,
      body: { storage_key: storageKey },
    });
  }

  async deleteMe(password: string): Promise<void> {
    await this.request<undefined>('/users/me', {
      method: 'DELETE',
      auth: true,
      body: { password },
    });
  }

  profileByUsername(username: string): Promise<FullPublicProfile | PublicProfile> {
    return this.request(`/users/by-username/${encodeURIComponent(username)}`, { auth: true });
  }

  profileByID(id: string): Promise<FullPublicProfile | PublicProfile> {
    return this.request(`/users/${encodeURIComponent(id)}`, { auth: true });
  }

  followUser(id: string): Promise<FollowStatusResponse> {
    return this.request(`/users/${encodeURIComponent(id)}/follow`, { method: 'POST', auth: true });
  }

  unfollowUser(id: string): Promise<void> {
    return this.request(`/users/${encodeURIComponent(id)}/follow`, {
      method: 'DELETE',
      auth: true,
    });
  }

  followRequests(): Promise<FollowRequestList> {
    return this.request('/follow-requests', { auth: true });
  }

  acceptFollowRequest(followerID: string): Promise<FollowStatusResponse> {
    return this.request(`/follow-requests/${encodeURIComponent(followerID)}/accept`, {
      method: 'POST',
      auth: true,
    });
  }

  rejectFollowRequest(followerID: string): Promise<void> {
    return this.request(`/follow-requests/${encodeURIComponent(followerID)}/reject`, {
      method: 'POST',
      auth: true,
    });
  }

  blockUser(id: string): Promise<void> {
    return this.request(`/users/${encodeURIComponent(id)}/block`, { method: 'POST', auth: true });
  }

  unblockUser(id: string): Promise<void> {
    return this.request(`/users/${encodeURIComponent(id)}/block`, { method: 'DELETE', auth: true });
  }

  blocks(): Promise<BlockList> {
    return this.request('/blocks', { auth: true });
  }

  // ---- Devices & keys ----

  devices(): Promise<{ items: Device[] }> {
    return this.request('/devices', { auth: true });
  }

  registerDevice(input: RegisterDeviceRequest): Promise<{ device_id: string }> {
    return this.request('/devices', { method: 'POST', auth: true, body: input });
  }

  revokeDevice(id: string): Promise<void> {
    return this.request(`/devices/${encodeURIComponent(id)}`, { method: 'DELETE', auth: true });
  }

  updateSignedPreKey(deviceId: string, signedPrekey: SignedPreKey): Promise<void> {
    return this.request('/keys/signed-prekey', {
      method: 'PUT',
      auth: true,
      body: { device_id: deviceId, signed_prekey: signedPrekey },
    });
  }

  addPreKeys(deviceId: string, oneTimePrekeys: PreKeyInput[]): Promise<void> {
    return this.request('/keys/prekeys', {
      method: 'POST',
      auth: true,
      body: { device_id: deviceId, one_time_prekeys: oneTimePrekeys },
    });
  }

  preKeyCount(deviceId: string): Promise<{ count: number }> {
    return this.request(`/keys/prekey-count?device_id=${encodeURIComponent(deviceId)}`, {
      auth: true,
    });
  }

  bundles(userId: string): Promise<BundlesResponse> {
    return this.request('/keys/bundles', { method: 'POST', auth: true, body: { user_id: userId } });
  }

  // ---- Conversations & messages ----

  createDirect(userId: string): Promise<Conversation> {
    return this.request('/conversations', {
      method: 'POST',
      auth: true,
      body: { type: 'direct', user_id: userId },
    });
  }

  conversations(page?: { limit?: number; cursor?: string }): Promise<Page<Conversation>> {
    const params = new URLSearchParams();
    if (page?.limit !== undefined) params.set('limit', String(page.limit));
    if (page?.cursor !== undefined) params.set('cursor', page.cursor);
    const suffix = params.size > 0 ? `?${params.toString()}` : '';
    return this.request(`/conversations${suffix}`, { auth: true });
  }

  conversation(id: string): Promise<Conversation> {
    return this.request(`/conversations/${encodeURIComponent(id)}`, { auth: true });
  }

  createGroup(input: CreateGroupRequest): Promise<Conversation> {
    return this.request('/conversations', { method: 'POST', auth: true, body: input });
  }

  addGroupMembers(id: string, input: AddGroupMembersRequest): Promise<Conversation> {
    return this.request(`/conversations/${encodeURIComponent(id)}/members`, {
      method: 'POST',
      auth: true,
      body: input,
    });
  }

  removeGroupMember(id: string, userId: string): Promise<void> {
    return this.request(
      `/conversations/${encodeURIComponent(id)}/members/${encodeURIComponent(userId)}`,
      {
        method: 'DELETE',
        auth: true,
      },
    );
  }

  renameGroup(id: string, input: UpdateGroupNameRequest): Promise<Conversation> {
    return this.request(`/conversations/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      auth: true,
      body: input,
    });
  }

  setGroupRole(id: string, userId: string, input: UpdateGroupRoleRequest): Promise<Conversation> {
    return this.request(
      `/conversations/${encodeURIComponent(id)}/members/${encodeURIComponent(userId)}`,
      {
        method: 'PATCH',
        auth: true,
        body: input,
      },
    );
  }

  meta(id: string, page?: { limit?: number; cursor?: string }): Promise<Page<MessageMeta>> {
    const params = new URLSearchParams();
    if (page?.limit !== undefined) params.set('limit', String(page.limit));
    if (page?.cursor !== undefined) params.set('cursor', page.cursor);
    const suffix = params.size > 0 ? `?${params.toString()}` : '';
    return this.request(`/conversations/${encodeURIComponent(id)}/meta${suffix}`, { auth: true });
  }

  sendMessage(input: SendMessageRequest): Promise<SendMessageResult> {
    return this.request('/messages', { method: 'POST', auth: true, body: input });
  }

  markRead(conversationId: string, upToMessageId: string): Promise<void> {
    return this.request('/receipts/read', {
      method: 'POST',
      auth: true,
      body: { conversation_id: conversationId, up_to_message_id: upToMessageId },
    });
  }

  // ---- Encrypted attachments (Section 8.6) ----

  createAttachment(input: CreateAttachmentRequest): Promise<CreateAttachmentResponse> {
    return this.request('/attachments', { method: 'POST', auth: true, body: input });
  }

  completeAttachment(id: string): Promise<void> {
    return this.request(`/attachments/${encodeURIComponent(id)}/complete`, {
      method: 'POST',
      auth: true,
    });
  }

  getAttachment(id: string): Promise<AttachmentDownloadResponse> {
    return this.request(`/attachments/${encodeURIComponent(id)}`, { auth: true });
  }

  // ---- Public media (Section 8.7) ----

  uploadPublicMedia(body: PublicMediaUploadRequest): Promise<PublicMediaUploadResponse> {
    return this.request('/media/upload', { method: 'POST', auth: true, body });
  }

  completePublicMedia(storageKey: string): Promise<void> {
    return this.request('/media/complete', {
      method: 'POST',
      auth: true,
      body: { storage_key: storageKey },
    });
  }

  // ---- Posts, comments and likes (Section 8.7) ----

  createPost(input: CreatePostRequest): Promise<Post> {
    return this.request('/posts', { method: 'POST', auth: true, body: input });
  }

  getPost(id: string): Promise<Post> {
    return this.request(`/posts/${encodeURIComponent(id)}`, { auth: true });
  }

  deletePost(id: string): Promise<void> {
    return this.request(`/posts/${encodeURIComponent(id)}`, {
      method: 'DELETE',
      auth: true,
    });
  }

  listUserPosts(id: string, page?: { limit?: number; cursor?: string }): Promise<Page<Post>> {
    const params = new URLSearchParams();
    if (page?.limit !== undefined) params.set('limit', String(page.limit));
    if (page?.cursor !== undefined) params.set('cursor', page.cursor);
    const suffix = params.size > 0 ? `?${params.toString()}` : '';
    return this.request(`/users/${encodeURIComponent(id)}/posts${suffix}`, { auth: true });
  }

  likePost(id: string): Promise<void> {
    return this.request(`/posts/${encodeURIComponent(id)}/like`, {
      method: 'POST',
      auth: true,
    });
  }

  unlikePost(id: string): Promise<void> {
    return this.request(`/posts/${encodeURIComponent(id)}/like`, {
      method: 'DELETE',
      auth: true,
    });
  }

  listComments(id: string, page?: { limit?: number; cursor?: string }): Promise<Page<Comment>> {
    const params = new URLSearchParams();
    if (page?.limit !== undefined) params.set('limit', String(page.limit));
    if (page?.cursor !== undefined) params.set('cursor', page.cursor);
    const suffix = params.size > 0 ? `?${params.toString()}` : '';
    return this.request(`/posts/${encodeURIComponent(id)}/comments${suffix}`, { auth: true });
  }

  createComment(id: string, body: string): Promise<Comment> {
    return this.request(`/posts/${encodeURIComponent(id)}/comments`, {
      method: 'POST',
      auth: true,
      body: { body } satisfies CreateCommentRequest,
    });
  }

  deleteComment(id: string): Promise<void> {
    return this.request(`/comments/${encodeURIComponent(id)}`, {
      method: 'DELETE',
      auth: true,
    });
  }

  // ---- Feeds, stories, search and notifications (Sections 8.7-8.9) ----

  homeFeed(page?: { limit?: number; cursor?: string }): Promise<Page<Post>> {
    const params = new URLSearchParams();
    if (page?.limit !== undefined) params.set('limit', String(page.limit));
    if (page?.cursor !== undefined) params.set('cursor', page.cursor);
    const suffix = params.size > 0 ? `?${params.toString()}` : '';
    return this.request(`/feed/home${suffix}`, { auth: true });
  }

  exploreFeed(page?: { limit?: number; cursor?: string }): Promise<Page<Post>> {
    const params = new URLSearchParams();
    if (page?.limit !== undefined) params.set('limit', String(page.limit));
    if (page?.cursor !== undefined) params.set('cursor', page.cursor);
    const suffix = params.size > 0 ? `?${params.toString()}` : '';
    return this.request(`/feed/explore${suffix}`, { auth: true });
  }

  createStory(input: CreateStoryRequest): Promise<Story> {
    return this.request('/stories', { method: 'POST', auth: true, body: input });
  }

  storiesFeed(): Promise<StoryFeed> {
    return this.request('/stories/feed', { auth: true });
  }

  viewStory(id: string): Promise<void> {
    return this.request(`/stories/${encodeURIComponent(id)}/view`, {
      method: 'POST',
      auth: true,
    });
  }

  storyViews(id: string): Promise<StoryViewList> {
    return this.request(`/stories/${encodeURIComponent(id)}/views`, { auth: true });
  }

  deleteStory(id: string): Promise<void> {
    return this.request(`/stories/${encodeURIComponent(id)}`, {
      method: 'DELETE',
      auth: true,
    });
  }

  searchUsers(q: string): Promise<SearchUserList> {
    const params = new URLSearchParams();
    params.set('q', q);
    return this.request(`/search/users?${params.toString()}`, { auth: true });
  }

  searchPosts(q: string, page?: { limit?: number; cursor?: string }): Promise<Page<Post>> {
    const params = new URLSearchParams();
    params.set('q', q);
    if (page?.limit !== undefined) params.set('limit', String(page.limit));
    if (page?.cursor !== undefined) params.set('cursor', page.cursor);
    return this.request(`/search/posts?${params.toString()}`, { auth: true });
  }

  searchHashtags(tag: string, page?: { limit?: number; cursor?: string }): Promise<Page<Post>> {
    const params = new URLSearchParams();
    if (page?.limit !== undefined) params.set('limit', String(page.limit));
    if (page?.cursor !== undefined) params.set('cursor', page.cursor);
    const suffix = params.size > 0 ? `?${params.toString()}` : '';
    return this.request(`/search/hashtags/${encodeURIComponent(tag)}${suffix}`, { auth: true });
  }

  notifications(page?: { limit?: number; cursor?: string }): Promise<NotificationList> {
    const params = new URLSearchParams();
    if (page?.limit !== undefined) params.set('limit', String(page.limit));
    if (page?.cursor !== undefined) params.set('cursor', page.cursor);
    const suffix = params.size > 0 ? `?${params.toString()}` : '';
    return this.request(`/notifications${suffix}`, { auth: true });
  }

  markNotificationsRead(upToId?: string): Promise<void> {
    const body = upToId === undefined ? {} : { up_to_id: upToId };
    return this.request('/notifications/read', { method: 'POST', auth: true, body });
  }

  // ---- Realtime ----

  realtimeTicket(deviceId: string): Promise<RealtimeTicket> {
    return this.request('/realtime/ticket', {
      method: 'POST',
      auth: true,
      body: { device_id: deviceId },
    });
  }

  // ---- Push (Section 8.8) ----

  registerPushToken(input: RegisterPushTokenRequest): Promise<void> {
    return this.request('/push/register', { method: 'POST', auth: true, body: input });
  }

  unregisterPushToken(deviceId: string): Promise<void> {
    return this.request('/push/register', {
      method: 'DELETE',
      auth: true,
      body: { device_id: deviceId },
    });
  }
}

export function isLoginSuccess(result: LoginResult): result is LoginSuccess {
  return !('mfa_required' in result);
}

export function isMfaRequired(result: LoginResult): result is MfaRequired {
  return 'mfa_required' in result;
}

function parseRetryAfter(value: string | null): number | undefined {
  if (value === null) return undefined;
  const seconds = Number(value);
  return Number.isFinite(seconds) ? seconds : undefined;
}

export type { DeviceBundle };
