CREATE TABLE security_events (
  id              bigserial PRIMARY KEY,
  kind            text NOT NULL CHECK (kind IN ('failed_login','rate_limit_hit','device_registration')),
  ip              inet,
  identifier_hash bytea,
  user_id         uuid,
  scope           text NOT NULL,
  detail          jsonb NOT NULL DEFAULT '{}',
  created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON security_events(kind, created_at DESC);
CREATE INDEX ON security_events(ip, created_at DESC);
CREATE INDEX ON security_events(user_id, created_at DESC);
