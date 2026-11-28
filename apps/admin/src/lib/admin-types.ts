export interface Page<T> {
  items: T[];
  next_cursor: string | null;
}

export interface DashboardCounts {
  open_reports: number;
  suspended_users: number;
  active_sessions: number;
}

export interface AdminUser {
  id: string;
  username: string;
  email: string;
  status: 'active' | 'suspended' | 'deleted';
  visibility: 'public' | 'private';
  created_at: string;
}

export interface AdminSession {
  id: string;
  client: string;
  created_at: string;
  expires_at: string;
  last_used_at: string;
}

export interface ReportHistory {
  id: string;
  reason: string;
  status: string;
  created_at: string;
}

export interface AdminUserDetail extends AdminUser {
  display_name: string;
  bio: string;
  sessions: AdminSession[];
  device_count: number;
  reports: ReportHistory[];
}

export interface ReportItem {
  id: string;
  target_type: string;
  target_id: string;
  reason: string;
  status: 'open' | 'actioned' | 'dismissed';
  created_at: string;
}

export interface ReportTargetContent {
  username?: string;
  display_name?: string;
  bio?: string;
  visibility?: string;
  body?: string;
  post_id?: string;
  author_id?: string;
  storage_key?: string;
  audience?: string;
  created_at?: string;
}

export interface SubmittedEvidence {
  conversation_id: string;
  sender_user_id: string;
  excerpt: string;
}

export interface ReportDetail {
  id: string;
  target_type: string;
  target_id: string;
  reporter_id: string;
  reason: string;
  details: string | null;
  status: 'open' | 'actioned' | 'dismissed';
  created_at: string;
  resolved_at: string | null;
  target: ReportTargetContent | null;
  evidence?: SubmittedEvidence;
}

export type ReportAction =
  | 'dismiss'
  | 'remove_content'
  | 'warn_user'
  | 'suspend_user'
  | 'reinstate_user'
  | 'revoke_sessions';

export interface ResolveResult {
  id: string;
  status: 'actioned' | 'dismissed';
  action: ReportAction;
}

export interface SecurityEvent {
  id: number;
  kind: 'failed_login' | 'rate_limit_hit' | 'device_registration';
  ip: string | null;
  user_id: string | null;
  scope: string;
  detail: Record<string, unknown>;
  created_at: string;
}

export interface SecurityCounters {
  failed_logins_1h: number;
  failed_logins_ip_1h: number;
  rate_limit_hits_1h: number;
  device_registrations_1h: number;
}

export interface SecurityPage extends Page<SecurityEvent> {
  counters: SecurityCounters;
}

export interface AuditMetadata {
  status?: number;
  role?: string;
  reason?: string;
}

export interface AuditLogItem {
  id: number;
  admin_id: string;
  action: string;
  target_type: string | null;
  target_id: string | null;
  metadata: AuditMetadata;
  ip: string | null;
  created_at: string;
}

export interface CreatedAdmin {
  id: string;
  email: string;
  role: string;
  totp_required: boolean;
}

export interface StatusResult {
  deleted?: boolean;
  revoked?: boolean;
  status?: string;
}
