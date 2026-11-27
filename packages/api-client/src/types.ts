/** Wire types mirroring apps/api/openapi/openapi.yaml (snake_case JSON). */

export type ClientKind = 'web' | 'ios' | 'android';

/** Push providers accepted by POST /push/register (Section 8.8). */
export type PushProvider = 'fcm' | 'apns' | 'webpush';

export interface RegisterPushTokenRequest {
  device_id: string;
  provider: PushProvider;
  token: string;
}

export interface ErrorBody {
  error: { code: string; message: string; details?: Record<string, unknown> };
}

export interface Page<T> {
  items: T[];
  next_cursor: string | null;
}

export interface UserSettings {
  read_receipts?: boolean;
  show_presence?: boolean;
  show_typing?: boolean;
  theme?: 'system' | 'light' | 'dark';
  [key: string]: unknown;
}

export interface PublicUser {
  id: string;
  username: string;
  display_name: string;
  avatar_url: string | null;
}

/** Compact user summary embedded in login/MFA responses (Section 8.1). */
export interface SessionUser {
  id: string;
  username: string;
  email: string;
  display_name: string;
  email_verified: boolean;
}

export interface User extends PublicUser {
  email: string;
  email_verified_at: string | null;
  visibility: 'public' | 'private';
  bio: string | null;
  settings: UserSettings;
  counts?: { followers?: number; following?: number; posts?: number };
}

/** Follow state returned on P8 profile reads. */
export type FollowStatus = 'self' | 'none' | 'pending' | 'accepted';

export interface FollowStatusResponse {
  follow_status: FollowStatus;
}

export interface FollowRequest {
  follower_id: string;
  username: string;
  display_name: string;
  avatar_url: string;
  created_at: string;
}

export interface FollowRequestList {
  items: FollowRequest[];
}

export interface BlockEntry {
  blocked_id: string;
  created_at: string;
}

export interface BlockList {
  items: BlockEntry[];
}

export interface AvatarUploadRequest {
  content_type: 'image/jpeg' | 'image/png' | 'image/webp';
  size: number;
}

export interface AvatarUploadResponse {
  upload_url: string;
  storage_key: string;
}

/** Public social media uploads (Section 8.7). */
export type MediaPurpose = 'post' | 'story' | 'avatar';

export type PublicMediaContentType = 'image/jpeg' | 'image/png' | 'image/webp' | 'video/mp4';

export interface PublicMediaUploadRequest {
  content_type: PublicMediaContentType;
  size: number;
  purpose: MediaPurpose;
}

export interface PublicMediaUploadResponse {
  upload_url: string;
  storage_key: string;
}

export interface PublicMediaCompleteRequest {
  storage_key: string;
}

/** Public posts and comments (Section 8.7). */
export type PostVisibility = 'public' | 'followers';

export type PostMediaKind = 'image' | 'video';

export interface PostMediaInput {
  storage_key: string;
  kind: PostMediaKind;
  width?: number;
  height?: number;
}

export interface PostMedia {
  storage_key: string;
  kind: PostMediaKind;
  width?: number;
  height?: number;
  position: number;
}

export interface Post {
  id: string;
  author_id: string;
  body: string;
  visibility: PostVisibility;
  media: PostMedia[];
  hashtags: string[];
  like_count: number;
  comment_count: number;
  created_at: string;
}

export interface Comment {
  id: string;
  post_id: string;
  author_id: string;
  body: string;
  created_at: string;
}

export interface CreatePostRequest {
  body: string;
  visibility: PostVisibility;
  media?: PostMediaInput[];
}

export interface CreateCommentRequest {
  body: string;
}

/** Stories (Section 8.7). */
export interface Story {
  id: string;
  author_id: string;
  storage_key: string;
  kind: 'image' | 'video';
  audience: 'public' | 'followers';
  created_at: string;
  expires_at: string;
  viewed: boolean;
  url: string;
}

export interface CreateStoryRequest {
  storage_key: string;
  kind: 'image' | 'video';
  audience: 'public' | 'followers';
}

export interface StoryGroup {
  author_id: string;
  stories: Story[];
}

export interface StoryFeed {
  items: StoryGroup[];
}

export interface StoryView {
  viewer_id: string;
  viewed_at: string;
}

export interface StoryViewList {
  items: StoryView[];
}

/** Public search results (Section 8.9). */
export interface SearchUser {
  id: string;
  username: string;
  display_name: string;
  avatar_url: string | null;
}

export interface SearchUserList {
  items: SearchUser[];
}

/** Notification inbox (Section 8.8). */
export type NotificationType =
  'follow' | 'follow_request' | 'like' | 'comment' | 'new_device' | 'group_added';

export interface NotificationItem {
  id: string;
  type: NotificationType;
  actor_id: string | null;
  entity_type: string | null;
  entity_id: string | null;
  created_at: string;
  read_at: string | null;
}

export interface NotificationList {
  items: NotificationItem[];
  next_cursor: string | null;
  meta: { unread_count: number };
}

/** Exact minimal shape returned for an unreadable private profile. */
export interface PublicProfile {
  id: string;
  username: string;
  display_name: string;
  avatar_url: string;
  visibility: 'public' | 'private';
  follow_status: FollowStatus;
}

/** Full shape returned for public profiles and readable private profiles. */
export interface FullPublicProfile extends PublicProfile {
  bio: string;
  counts: { followers: number; following: number; posts: number };
  created_at: string;
}

/** Owner-facing profile returned by GET/PATCH /users/me (Section 8.2). */
export interface Profile {
  id: string;
  username: string;
  email: string;
  email_verified: boolean;
  display_name: string;
  bio: string;
  avatar_key: string | null;
  avatar_url: string;
  visibility: 'public' | 'private';
  settings: UserSettings;
  counts: { followers: number; following: number; posts: number };
  created_at: string;
}

export interface TokenPair {
  access_token: string;
  expires_in: number;
  refresh_token?: string;
}

export interface LoginSuccess extends TokenPair {
  user: SessionUser;
}

export interface MfaRequired {
  mfa_required: true;
  mfa_ticket: string;
}

export type LoginResult = LoginSuccess | MfaRequired;

export interface Device {
  id: string;
  name: string;
  platform: string;
  created_at: string;
  last_seen_at: string | null;
  status: 'active' | 'revoked';
  current: boolean;
}

export interface Session {
  id: string;
  client: string;
  user_agent: string;
  ip_masked: string;
  created_at: string;
  last_used_at: string;
  current: boolean;
}

export interface PreKeyInput {
  id: number;
  public_key: string;
}

export interface SignedPreKey {
  id: number;
  public_key: string;
  signature: string;
}

export interface RegisterDeviceRequest {
  name: string;
  platform: string;
  registration_id: number;
  identity_key: string;
  signed_prekey: SignedPreKey;
  one_time_prekeys: PreKeyInput[];
}

export interface DeviceBundle {
  device_id: string;
  registration_id: number;
  identity_key: string;
  signed_prekey: SignedPreKey;
  one_time_prekey: PreKeyInput | null;
}

export interface BundlesResponse {
  user_id: string;
  devices: DeviceBundle[];
}

/** Wire shape returned by the API (Section 8.6 / OpenAPI ConversationMember). */
export interface ConversationMember {
  user_id: string;
  username: string;
  display_name: string;
  avatar_url: string | null;
  role?: GroupRole;
}

export type GroupRole = 'owner' | 'admin' | 'member';

export type GroupEventType =
  'created' | 'member_added' | 'member_removed' | 'member_left' | 'renamed' | 'role_changed';

export interface GroupEvent {
  id: string;
  type: GroupEventType;
  actor_user_id: string;
  actor_username: string;
  actor_display_name: string;
  target_user_id?: string;
  target_username?: string;
  target_display_name?: string;
  created_at: string;
}

export interface Conversation {
  id: string;
  type: 'direct' | 'group';
  name: string | null;
  role?: GroupRole;
  members: ConversationMember[];
  events?: GroupEvent[];
  last_message_at: string | null;
  unread_count: number;
}

export interface CreateGroupRequest {
  type: 'group';
  name: string;
  member_ids: string[];
}

export interface AddGroupMembersRequest {
  user_ids: string[];
}

export interface UpdateGroupNameRequest {
  name: string;
}

export interface UpdateGroupRoleRequest {
  role: GroupRole;
}

export interface MessageMeta {
  id: string;
  sender_user_id: string;
  created_at: string;
  delivered_at: string | null;
  read_at: string | null;
}

export interface EnvelopeInput {
  recipient_device_id: string;
  envelope_type: number;
  ciphertext: string;
}

export interface SendMessageRequest {
  conversation_id: string;
  sender_device_id: string;
  client_message_id: string;
  envelopes: EnvelopeInput[];
}

export interface SendMessageResult {
  message_id: string;
  created_at: string;
}

/** Section 8.6: ciphertext-only attachment metadata. */
export interface CreateAttachmentRequest {
  conversation_id: string;
  /** Ciphertext byte length (`iv || ct || tag`), at most 100 MiB. */
  size: number;
}

export interface CreateAttachmentResponse {
  attachment_id: string;
  upload_url: string;
  expires_in: number;
}

export interface AttachmentDownloadResponse {
  download_url: string;
  expires_in: number;
}

export interface RealtimeTicket {
  ticket: string;
  expires_in: number;
}

/** JSON-shaped WebAuthn options returned by the API (Section 8.1). */
export interface WebAuthnCreationOptionsJSON {
  challenge: string;
  rp: { name: string; id?: string };
  user: { id: string; name: string; displayName: string };
  pubKeyCredParams: { type: 'public-key'; alg: number }[];
  timeout?: number;
  attestation?: string;
  authenticatorSelection?: Record<string, unknown>;
  excludeCredentials?: { type: 'public-key'; id: string; transports?: string[] }[];
  extensions?: Record<string, unknown>;
}

export interface WebAuthnRequestOptionsJSON {
  challenge: string;
  rpId?: string;
  timeout?: number;
  userVerification?: string;
  allowCredentials?: { type: 'public-key'; id: string; transports?: string[] }[];
  extensions?: Record<string, unknown>;
}

/** go-webauthn may return options bare or under a `publicKey` wrapper. */
export type WebAuthnRegisterOptions =
  WebAuthnCreationOptionsJSON | { publicKey: WebAuthnCreationOptionsJSON };

export type WebAuthnLoginOptions =
  WebAuthnRequestOptionsJSON | { publicKey: WebAuthnRequestOptionsJSON };

/** Base64url-encoded credential produced by `navigator.credentials`. */
export interface WebAuthnCredentialJSON {
  id: string;
  rawId: string;
  type: 'public-key';
  response: {
    clientDataJSON: string;
    attestationObject?: string;
    authenticatorData?: string;
    signature?: string;
    userHandle?: string | null;
    transports?: string[];
  };
  authenticatorAttachment?: string | null;
  clientExtensionResults?: Record<string, unknown>;
}

export interface WebAuthnLoginBeginResult {
  options: WebAuthnLoginOptions;
  session_ref: string;
}

export interface TotpSetup {
  otpauth_uri: string;
  secret: string;
}

export interface TotpConfirmResult {
  recovery_codes: string[];
}
