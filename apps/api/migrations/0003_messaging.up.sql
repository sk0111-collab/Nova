CREATE TABLE conversations (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  type        text NOT NULL CHECK (type IN ('direct','group')),
  direct_key  text UNIQUE,                       -- for 'direct': lower(uuidA)||':'||lower(uuidB) with A<B; NULL for groups
  name        text,                              -- groups only
  avatar_key  text,
  created_by  uuid NOT NULL REFERENCES users(id),
  created_at  timestamptz NOT NULL DEFAULT now(),
  CHECK ((type = 'direct' AND direct_key IS NOT NULL) OR (type = 'group' AND direct_key IS NULL))
);

CREATE TABLE conversation_members (
  conversation_id uuid NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  user_id         uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  role            text NOT NULL DEFAULT 'member' CHECK (role IN ('owner','admin','member')),
  joined_at       timestamptz NOT NULL DEFAULT now(),
  left_at         timestamptz,                   -- NULL = active member
  PRIMARY KEY (conversation_id, user_id)
);
CREATE INDEX ON conversation_members(user_id) WHERE left_at IS NULL;

CREATE TABLE group_events (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  conversation_id uuid NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  actor_user_id   uuid NOT NULL REFERENCES users(id),
  type            text NOT NULL CHECK (type IN ('created','member_added','member_removed','member_left','renamed','role_changed')),
  target_user_id  uuid REFERENCES users(id),
  created_at      timestamptz NOT NULL DEFAULT now()
);

-- Message metadata (no content)
CREATE TABLE messages (
  id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  conversation_id   uuid NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  sender_user_id    uuid NOT NULL REFERENCES users(id),
  sender_device_id  uuid NOT NULL REFERENCES devices(id),
  client_message_id uuid NOT NULL,               -- idempotency key from client
  created_at        timestamptz NOT NULL DEFAULT now(),
  UNIQUE (sender_device_id, client_message_id)
);
CREATE INDEX ON messages(conversation_id, created_at DESC);

-- One row per recipient DEVICE. Ciphertext is opaque to the server. Deleted on ack.
CREATE TABLE message_envelopes (
  id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  message_id          uuid NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
  conversation_id     uuid NOT NULL,
  recipient_user_id   uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  recipient_device_id uuid NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  envelope_type       smallint NOT NULL,         -- 1 prekey, 2 regular, 3 dev-static
  ciphertext          bytea NOT NULL CHECK (octet_length(ciphertext) <= 65536),
  created_at          timestamptz NOT NULL DEFAULT now(),
  expires_at          timestamptz NOT NULL DEFAULT (now() + interval '30 days')
);
CREATE INDEX ON message_envelopes(recipient_device_id, created_at);
CREATE INDEX ON message_envelopes(expires_at);

CREATE TABLE message_receipts (
  message_id        uuid NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
  recipient_user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  delivered_at      timestamptz,
  read_at           timestamptz,
  PRIMARY KEY (message_id, recipient_user_id)
);

CREATE TABLE attachments (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  uploader_user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  conversation_id uuid NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  storage_key     text NOT NULL UNIQUE,
  size_bytes      bigint NOT NULL CHECK (size_bytes > 0 AND size_bytes <= 104857600),
  status          text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','uploaded')),
  created_at      timestamptz NOT NULL DEFAULT now(),
  expires_at      timestamptz NOT NULL DEFAULT (now() + interval '30 days')
);

-- Outbox for domain events (realtime fan-out, notifications)
CREATE TABLE outbox (
  id         bigserial PRIMARY KEY,
  topic      text NOT NULL,
  payload    jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  published_at timestamptz
);
CREATE INDEX ON outbox(id) WHERE published_at IS NULL;
