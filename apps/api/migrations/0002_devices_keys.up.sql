CREATE TABLE devices (
  id                   uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id              uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  session_id           uuid REFERENCES sessions(id) ON DELETE SET NULL,
  name                 text NOT NULL,
  platform             text NOT NULL CHECK (platform IN ('ios','android','web')),
  registration_id      integer NOT NULL,
  identity_key         bytea NOT NULL,
  signed_prekey_id     integer NOT NULL,
  signed_prekey        bytea NOT NULL,
  signed_prekey_sig    bytea NOT NULL,
  signed_prekey_at     timestamptz NOT NULL DEFAULT now(),
  status               text NOT NULL DEFAULT 'active' CHECK (status IN ('active','revoked')),
  created_at           timestamptz NOT NULL DEFAULT now(),
  last_seen_at         timestamptz,
  revoked_at           timestamptz
);
CREATE INDEX ON devices(user_id) WHERE status = 'active';

CREATE TABLE one_time_prekeys (
  device_id  uuid NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  key_id     integer NOT NULL,
  public_key bytea NOT NULL,
  PRIMARY KEY (device_id, key_id)
);
