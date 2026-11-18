CREATE TABLE reports (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  reporter_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  target_type text NOT NULL CHECK (target_type IN ('user','post','comment','story','message')),
  target_id   uuid NOT NULL,
  reason      text NOT NULL CHECK (reason IN ('spam','harassment','impersonation','violence','sexual_content','other')),
  details     text CHECK (char_length(details) <= 1000),
  evidence    jsonb,                              -- for 'message' reports: user-submitted decrypted excerpt ONLY
  status      text NOT NULL DEFAULT 'open' CHECK (status IN ('open','actioned','dismissed')),
  created_at  timestamptz NOT NULL DEFAULT now(),
  resolved_at timestamptz,
  resolved_by uuid
);
CREATE INDEX ON reports(status, created_at);

CREATE TABLE admin_users (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  email           citext NOT NULL UNIQUE,
  password_hash   text NOT NULL,
  totp_secret_enc bytea,
  totp_enabled    boolean NOT NULL DEFAULT false,   -- login is REFUSED until true
  role            text NOT NULL CHECK (role IN ('support','moderator','trust_safety','security','operations','admin','super_admin')),
  status          text NOT NULL DEFAULT 'active' CHECK (status IN ('active','disabled')),
  created_at      timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE moderation_actions (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  report_id  uuid REFERENCES reports(id),
  admin_id   uuid NOT NULL REFERENCES admin_users(id),
  action     text NOT NULL CHECK (action IN ('dismiss','remove_content','warn_user','suspend_user','reinstate_user','revoke_sessions')),
  target_type text, target_id uuid,
  note       text,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE admin_audit_logs (
  id          bigserial PRIMARY KEY,
  admin_id    uuid NOT NULL,
  action      text NOT NULL,
  target_type text, target_id text,
  metadata    jsonb NOT NULL DEFAULT '{}',
  ip          inet,
  created_at  timestamptz NOT NULL DEFAULT now()
);

-- Append-only: block UPDATE and DELETE
CREATE FUNCTION admin_audit_logs_immutable() RETURNS trigger AS $$
BEGIN RAISE EXCEPTION 'admin_audit_logs is append-only'; END;
$$ LANGUAGE plpgsql;
CREATE TRIGGER admin_audit_logs_no_change
  BEFORE UPDATE OR DELETE ON admin_audit_logs
  FOR EACH ROW EXECUTE FUNCTION admin_audit_logs_immutable();
