# PROJECT NOVA — COMPLETE BUILD SPECIFICATION

> **Audience:** an AI coding agent (Google Antigravity or similar) that will build this application end to end.
> **Product:** an end-to-end encrypted (E2EE) messaging platform combined with a social network (profiles, feed, stories). Web + iOS + Android + Admin panel.
> **How to read this file:** it is ordered so you can execute it top to bottom. Every phase has numbered tasks and an objective "Definition of Done" (DoD). Do not skip ahead.

---

## 0. AGENT OPERATING RULES (READ FIRST, OBEY ALWAYS)

**0.1 Kickoff prompt (the human pastes this once):**

```
Read NOVA_BUILD_SPEC.md completely before writing any code. Create docs/PROGRESS.md
with every task ID from Section 14 as an unchecked checkbox. Then execute the phases
in order starting at P0. After each task run its verification command. Do not start
the next phase until every task in the current phase is checked and `make test` passes.
Follow the spec literally. If something is ambiguous or contradicts itself, stop and
ask me instead of guessing.
```

**0.2 Hard rules**

1. **Follow this spec literally.** Names of tables, endpoints, fields, env vars, and files are exact. Do not rename them.
2. **Work in phases.** Finish and verify one phase before starting the next. Commit after every task with message `P<phase>-T<task>: <summary>`.
3. **Never invent cryptography.** Use only the primitives named in Section 11 from the libraries named there. Never write your own cipher, KDF, hash, ratchet, or random number generator.
4. **Never log secrets or message data.** Do not log passwords, tokens, refresh tokens, TOTP secrets, private keys, ciphertext, or decrypted content. Log IDs only.
5. **The server never has plaintext of private messages or private keys.** If any design choice would require it, stop and ask.
6. **Every SQL statement uses parameters.** No string-built SQL. Ever.
7. **Authorization is enforced on the backend for every object**, not just hidden in the UI (see Section 9.3).
8. **Verify library versions before installing.** Today's date context is late 2026; use the latest stable major version of each library named, pin exact versions in lockfiles, and check the library docs for current API shapes rather than relying on memory. If a named library is deprecated or unavailable, stop and report it.
9. **Keep `docs/PROGRESS.md` current.** It is the only source of truth for what is done.
10. **Tests are required.** A task is not done until its tests exist and pass.
11. **Stop and ask the human** when: a library cannot be installed, a DoD cannot be met, a legal/compliance decision is needed, you need credentials/API keys you don't have, or the spec is ambiguous.
12. **Do not add features not in this spec.** Do not add analytics/tracking SDKs. Do not add third-party scripts to clients.
13. **Use stubs for external services in development** (Section 4.3): Mailpit for email, MinIO for S3, a log-only push provider. Real providers are configured only in P13.

**0.3 Definition of "done" for any task:** code written → lint passes → unit tests pass → verification command in the task passes → checkbox ticked → committed.

---

## 1. PRODUCT SCOPE

### 1.1 Modules
| Module | Summary | Phase |
|---|---|---|
| Identity | Register, login, MFA (TOTP), passkeys, sessions, recovery | P2 |
| Devices & keys | Per-device cryptographic identity, prekeys | P3 |
| Messaging | 1:1 E2EE chat, offline mailbox, receipts | P4–P6 |
| Encrypted media | Client-side encrypted attachments | P7 |
| Social | Profiles, follow, posts, comments, likes, stories, feed, search | P8 |
| Groups | Encrypted groups (pairwise fan-out) | P9 |
| Notifications | In-app + generic push | P10 |
| Admin | Moderation, user ops, security monitoring | P11 |
| Production crypto | Audited Signal-protocol engine, calls | P12 |
| Hardening & launch | Load/security tests, deploy | P13 |

### 1.2 Two security models (never mix them)
- **Private content** (DMs, group chats, attachments): E2EE. Server stores ciphertext only.
- **Social content** (profiles, public posts, comments, public stories): stored in plaintext on the server according to visibility settings.

### 1.3 Non-goals for the first release
Payments/subscriptions, ads, AI features, desktop apps, cloud message history sync to new devices, voice/video calls (planned in P12 as optional), server-side search of private messages (never).

---

## 2. LOCKED DECISIONS (ADR)

| # | Decision | Value |
|---|---|---|
| D1 | Registration | Email + username + password first; passkey and TOTP can be added after. Phone number is NOT used in v1. |
| D2 | Accounts & devices | One account, many linked devices. Every client install registers its own device with its own keys. |
| D3 | Encrypted scope | 1:1 chats, group chats, and attachments. Calls later (P12). |
| D4 | Social profiles | Both public and private profiles (`users.visibility`). |
| D5 | Message backup | None in v1. History lives on devices only. |
| D6 | Launch target | Built for 10,000 users first; architecture must allow growth without a rewrite. |
| D7 | Backend shape | **Modular monolith** in Go with a separate `worker` process. No microservices. No Kafka in v1. |
| D8 | Event delivery | Postgres transactional outbox + Redis pub/sub. Kafka is a future option, not v1. |
| D9 | Crypto engine | Pluggable `E2EEEngine` interface. Phases P3–P11 use `DevStaticEcdhEngine` (**development only**). P12 replaces it with an audited Signal-protocol engine. **Production builds must refuse to start with the dev engine.** |
| D10 | Group encryption | v1 = pairwise per-device fan-out (max 256 members). MLS evaluated in P12. |
| D11 | Read receipts | Server-visible metadata, user-configurable, can be disabled. |
| D12 | Search | Postgres `pg_trgm` + full-text for usernames and public posts. OpenSearch is a future option. |

---

## 3. TECH STACK (exact)

### 3.1 Backend (`apps/api`)
| Concern | Choice |
|---|---|
| Language | Go (latest stable) |
| HTTP router | `github.com/go-chi/chi/v5` |
| Postgres driver | `github.com/jackc/pgx/v5` (pgxpool) |
| Migrations | `github.com/golang-migrate/migrate/v4` (SQL files) |
| Redis | `github.com/redis/go-redis/v9` |
| WebSocket | `github.com/coder/websocket` |
| JWT | `github.com/golang-jwt/jwt/v5` |
| Password hashing | `golang.org/x/crypto/argon2` (Argon2id) |
| Passkeys | `github.com/go-webauthn/webauthn` |
| TOTP | `github.com/pquerna/otp` |
| Validation | `github.com/go-playground/validator/v10` |
| Config | environment variables only, parsed in `internal/config` |
| Logging | stdlib `log/slog`, JSON output |
| S3 | `github.com/aws/aws-sdk-go-v2` (works with MinIO) |
| Email | stdlib `net/smtp` or `github.com/wneessen/go-mail` |
| Tests | stdlib `testing`, `github.com/stretchr/testify`, `github.com/testcontainers/testcontainers-go` |

### 3.2 Web (`apps/web`) and Admin (`apps/admin`)
Next.js (App Router) + TypeScript (strict) + Tailwind CSS + TanStack Query + Zustand + Zod + `idb` (IndexedDB) + Vitest + Playwright. Package manager: **pnpm** workspaces.

### 3.3 Mobile (`apps/mobile`)
Expo (React Native) with **development builds** (not Expo Go) + Expo Router + TypeScript (strict) + `expo-secure-store` + `expo-sqlite` + TanStack Query + Zustand + Zod + Jest.

### 3.4 Shared packages (`packages/*`)
- `packages/crypto` — `E2EEEngine` interface, `DevStaticEcdhEngine`, encoding helpers, safety-number function. Used by web and mobile.
- `packages/api-client` — typed API client generated/maintained from `apps/api/openapi/openapi.yaml`.
- `packages/ui-tokens` — design tokens (Section 12.1).

### 3.5 Infra
Docker + docker-compose (dev), PostgreSQL 16, Redis 7, MinIO, Mailpit, GitHub Actions, Kubernetes (Kustomize) and Terraform skeletons (P13 only).

---

## 4. REPOSITORY & ENVIRONMENT

### 4.1 Repository layout (create exactly this)

```
nova/
├── NOVA_BUILD_SPEC.md
├── README.md
├── Makefile
├── pnpm-workspace.yaml
├── package.json
├── .env.example
├── .github/workflows/ci.yml
├── docs/
│   ├── PROGRESS.md
│   ├── DECISIONS.md
│   └── THREAT_MODEL.md
├── deploy/
│   ├── docker-compose.yml
│   ├── k8s/            # P13
│   └── terraform/      # P13
├── packages/
│   ├── crypto/
│   ├── api-client/
│   └── ui-tokens/
└── apps/
    ├── api/
    │   ├── go.mod
    │   ├── Dockerfile
    │   ├── openapi/openapi.yaml
    │   ├── migrations/            # NNNN_name.up.sql / .down.sql
    │   ├── cmd/api/main.go
    │   ├── cmd/worker/main.go
    │   └── internal/
    │       ├── config/
    │       ├── db/                # pool, tx helper
    │       ├── httpx/             # JSON helpers, error format, pagination
    │       ├── middleware/        # requestid, recover, cors, ratelimit, auth
    │       ├── auth/              # register, login, sessions, mfa, passkeys, reset
    │       ├── users/             # profiles, settings, deletion
    │       ├── devices/           # device registration
    │       ├── keys/              # prekeys, bundles
    │       ├── messaging/         # conversations, messages, receipts
    │       ├── realtime/          # websocket hub, tickets
    │       ├── media/             # attachments, public media
    │       ├── social/            # follows, posts, comments, likes, stories, feed
    │       ├── notifications/     # in-app + push
    │       ├── search/
    │       ├── moderation/        # reports
    │       ├── admin/             # admin auth + endpoints
    │       ├── jobs/              # worker jobs
    │       └── platform/          # redis, s3, mail, push adapters
    ├── web/                       # Next.js
    ├── admin/                     # Next.js (separate app, separate auth)
    └── mobile/                    # Expo
```

### 4.2 Makefile targets (create all)
`make up` (docker compose up -d), `make down`, `make migrate-up`, `make migrate-down`, `make seed`, `make dev-api`, `make dev-worker`, `make dev-web`, `make dev-admin`, `make dev-mobile`, `make lint`, `make test` (all unit+integration), `make e2e` (Playwright), `make openapi-check`.

### 4.3 Local services (`deploy/docker-compose.yml`)
| Service | Image | Ports | Purpose |
|---|---|---|---|
| postgres | `postgres:16` | 5432 | DB (`nova` / user `nova` / password `nova_dev`) |
| redis | `redis:7` | 6379 | cache, rate limits, pub/sub, WS tickets |
| minio | `minio/minio` | 9000 (S3), 9001 (console) | object storage; create buckets `nova-private` and `nova-public` on startup |
| mailpit | `axllent/mailpit` | 1025 (SMTP), 8025 (UI) | catch dev emails |

### 4.4 Environment variables (`.env.example`; all required unless a default is shown)
| Var | Example / default | Notes |
|---|---|---|
| `NOVA_ENV` | `development` | `development` \| `staging` \| `production` |
| `NOVA_HTTP_ADDR` | `:8080` | |
| `NOVA_PUBLIC_API_URL` | `http://localhost:8080` | |
| `NOVA_WEB_ORIGIN` | `http://localhost:3000` | CORS + WebAuthn origin |
| `NOVA_ADMIN_ORIGIN` | `http://localhost:3001` | |
| `NOVA_DB_URL` | `postgres://nova:nova_dev@localhost:5432/nova?sslmode=disable` | |
| `NOVA_REDIS_URL` | `redis://localhost:6379/0` | |
| `NOVA_JWT_SECRET` | 32+ random bytes, base64 | access tokens (`aud=nova-api`) |
| `NOVA_ADMIN_JWT_SECRET` | 32+ random bytes, base64 | **different** from above (`aud=nova-admin`) |
| `NOVA_DATA_KEY` | 32 random bytes, base64 | AES-256-GCM key for encrypting TOTP secrets at rest |
| `NOVA_S3_ENDPOINT` | `http://localhost:9000` | |
| `NOVA_S3_ACCESS_KEY` / `NOVA_S3_SECRET_KEY` | `minioadmin` | dev only |
| `NOVA_S3_PRIVATE_BUCKET` / `NOVA_S3_PUBLIC_BUCKET` | `nova-private` / `nova-public` | |
| `NOVA_SMTP_ADDR` | `localhost:1025` | |
| `NOVA_MAIL_FROM` | `Nova <no-reply@nova.local>` | |
| `NOVA_WEBAUTHN_RP_ID` | `localhost` | |
| `NOVA_WEBAUTHN_RP_NAME` | `Nova` | |
| `NOVA_CRYPTO_ENGINE` | `dev-static-ecdh` | **must not** be `dev-static-ecdh` when `NOVA_ENV=production` (API refuses to start; clients' production builds fail CI check) |

**Startup validation:** the API must fail fast with a clear message if any required variable is missing, if either JWT secret is shorter than 32 bytes, or if `NOVA_JWT_SECRET == NOVA_ADMIN_JWT_SECRET`.

---
## 5. ARCHITECTURE — LAYER BY LAYER

```
L1  Clients        Web (Next.js) · iOS/Android (Expo) · Admin (Next.js)
        │  HTTPS (REST/JSON)  ·  WSS (realtime)  ·  S3 presigned URLs
L2  Edge           TLS · CORS · (prod: CDN/WAF)
        │
L3  API process    chi router → middleware chain → module handlers
        │            requestid → recover → logging → cors → ratelimit → auth
L4  Modules        auth · users · devices · keys · messaging · realtime
        │            media · social · notifications · search · moderation · admin
L5  Platform       db(pgx) · redis · s3 · mail · push adapters
        │
L6  Data           PostgreSQL (source of truth) · Redis (ephemeral) · S3 (blobs)
        │
L7  Worker process outbox publisher · email sender · expirations · purges
```

### 5.1 Layer responsibilities and rules
| Layer | Does | Must NOT |
|---|---|---|
| L1 Clients | Generate/store private keys, encrypt/decrypt, render UI | Send plaintext private content to the server; store private keys in `localStorage`/`AsyncStorage` |
| L2 Edge | TLS, CORS allow-list (`NOVA_WEB_ORIGIN`, `NOVA_ADMIN_ORIGIN`) | Use wildcard CORS with credentials |
| L3 API | Parse, authenticate, rate-limit, route | Contain business logic (put it in modules) |
| L4 Modules | Business logic. Each module exposes a `Service` struct and an `http.go` that registers routes. Modules call each other only through Go interfaces defined in the consumer | Import another module's DB code directly |
| L5 Platform | Thin adapters behind interfaces (`Mailer`, `Blob`, `Pusher`, `Cache`) so tests can fake them | Leak SDK types into modules |
| L6 Data | Postgres is authoritative. Redis data may be lost at any time without data loss | Store anything only in Redis that must survive a restart |
| L7 Worker | Runs jobs on tickers; idempotent | Share in-memory state with the API process |

### 5.2 Request flow (every authenticated REST call)
`request-id → panic-recover → access-log (no bodies) → CORS → rate-limit (Redis) → JWT verify → load session (Redis cache, fallback DB; reject if revoked) → handler → service → db`.

---

## 6. DATABASE

Use PostgreSQL 16. All IDs are `uuid` generated by `gen_random_uuid()`. All timestamps are `timestamptz` in UTC. Create these migrations as separate files in `apps/api/migrations/` with matching `.down.sql` files that reverse them.

### 6.1 Migration `0001_identity.up.sql`

```sql
CREATE EXTENSION IF NOT EXISTS citext;
CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE users (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  username      citext NOT NULL UNIQUE CHECK (username ~ '^[a-z0-9_]{3,30}$'),
  email         citext NOT NULL UNIQUE,
  email_verified_at timestamptz,
  status        text NOT NULL DEFAULT 'active' CHECK (status IN ('active','suspended','deleted')),
  visibility    text NOT NULL DEFAULT 'public' CHECK (visibility IN ('public','private')),
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now(),
  deleted_at    timestamptz
);

CREATE TABLE user_profiles (
  user_id      uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  display_name text NOT NULL DEFAULT '',
  bio          text NOT NULL DEFAULT '' CHECK (char_length(bio) <= 300),
  avatar_key   text,
  settings     jsonb NOT NULL DEFAULT '{"read_receipts":true,"show_presence":true,"show_typing":true}'
);

CREATE TABLE user_credentials (
  user_id        uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  password_hash  text NOT NULL,                 -- Argon2id PHC string
  totp_secret_enc bytea,                        -- AES-256-GCM(nonce||ct) using NOVA_DATA_KEY
  totp_enabled   boolean NOT NULL DEFAULT false,
  updated_at     timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE mfa_recovery_codes (
  id        uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id   uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  code_hash bytea NOT NULL,                     -- sha256 of code
  used_at   timestamptz
);
CREATE INDEX ON mfa_recovery_codes(user_id);

CREATE TABLE passkeys (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  credential_id bytea NOT NULL UNIQUE,
  credential    jsonb NOT NULL,                 -- serialized webauthn.Credential
  name          text NOT NULL DEFAULT 'Passkey',
  created_at    timestamptz NOT NULL DEFAULT now(),
  last_used_at  timestamptz
);
CREATE INDEX ON passkeys(user_id);

CREATE TABLE email_tokens (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  purpose    text NOT NULL CHECK (purpose IN ('verify_email','reset_password')),
  token_hash bytea NOT NULL UNIQUE,             -- sha256(token)
  expires_at timestamptz NOT NULL,
  used_at    timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE sessions (
  id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id            uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  family_id          uuid NOT NULL,             -- refresh rotation family
  refresh_token_hash bytea NOT NULL UNIQUE,     -- sha256(opaque token)
  client             text NOT NULL CHECK (client IN ('web','ios','android')),
  user_agent         text,
  ip                 inet,
  created_at         timestamptz NOT NULL DEFAULT now(),
  last_used_at       timestamptz NOT NULL DEFAULT now(),
  expires_at         timestamptz NOT NULL,
  revoked_at         timestamptz
);
CREATE INDEX ON sessions(user_id) WHERE revoked_at IS NULL;
CREATE INDEX ON sessions(family_id);

CREATE TABLE email_outbox (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  to_email   citext NOT NULL,
  template   text NOT NULL,                     -- verify_email | reset_password | new_device | security_alert
  data       jsonb NOT NULL,
  attempts   int NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now(),
  sent_at    timestamptz
);
CREATE INDEX ON email_outbox(created_at) WHERE sent_at IS NULL;
```

### 6.2 Migration `0002_devices_keys.up.sql`

```sql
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
```

### 6.3 Migration `0003_messaging.up.sql`

```sql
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
```

### 6.4 Migration `0004_social.up.sql`

```sql
CREATE TABLE follows (
  follower_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  followee_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  status      text NOT NULL DEFAULT 'accepted' CHECK (status IN ('pending','accepted')),
  created_at  timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (follower_id, followee_id),
  CHECK (follower_id <> followee_id)
);
CREATE INDEX ON follows(followee_id, status);

CREATE TABLE blocks (
  blocker_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  blocked_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (blocker_id, blocked_id),
  CHECK (blocker_id <> blocked_id)
);

CREATE TABLE posts (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  author_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  body          text NOT NULL DEFAULT '' CHECK (char_length(body) <= 2000),
  visibility    text NOT NULL DEFAULT 'public' CHECK (visibility IN ('public','followers')),
  like_count    integer NOT NULL DEFAULT 0,
  comment_count integer NOT NULL DEFAULT 0,
  created_at    timestamptz NOT NULL DEFAULT now(),
  deleted_at    timestamptz
);
CREATE INDEX ON posts(author_id, created_at DESC, id DESC) WHERE deleted_at IS NULL;
CREATE INDEX ON posts(created_at DESC, id DESC) WHERE deleted_at IS NULL AND visibility = 'public';
CREATE INDEX posts_body_trgm ON posts USING gin (body gin_trgm_ops);

CREATE TABLE post_media (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  post_id     uuid NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  storage_key text NOT NULL,                     -- in public bucket
  kind        text NOT NULL CHECK (kind IN ('image','video')),
  width       integer, height integer,
  position    smallint NOT NULL DEFAULT 0
);

CREATE TABLE post_hashtags (
  post_id uuid NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  tag     citext NOT NULL,
  PRIMARY KEY (post_id, tag)
);
CREATE INDEX ON post_hashtags(tag);

CREATE TABLE comments (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  post_id    uuid NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  author_id  uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  body       text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 1000),
  created_at timestamptz NOT NULL DEFAULT now(),
  deleted_at timestamptz
);
CREATE INDEX ON comments(post_id, created_at, id) WHERE deleted_at IS NULL;

CREATE TABLE likes (
  post_id    uuid NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
  user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (post_id, user_id)
);

CREATE TABLE stories (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  author_id   uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  storage_key text NOT NULL,                     -- public bucket
  kind        text NOT NULL CHECK (kind IN ('image','video')),
  audience    text NOT NULL DEFAULT 'followers' CHECK (audience IN ('public','followers')),
  created_at  timestamptz NOT NULL DEFAULT now(),
  expires_at  timestamptz NOT NULL DEFAULT (now() + interval '24 hours')
);
CREATE INDEX ON stories(author_id, expires_at DESC);

CREATE TABLE story_views (
  story_id  uuid NOT NULL REFERENCES stories(id) ON DELETE CASCADE,
  viewer_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  viewed_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (story_id, viewer_id)
);

CREATE TABLE notifications (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  type        text NOT NULL CHECK (type IN ('follow','follow_request','like','comment','new_device','group_added')),
  actor_id    uuid REFERENCES users(id) ON DELETE CASCADE,
  entity_type text, entity_id uuid,
  created_at  timestamptz NOT NULL DEFAULT now(),
  read_at     timestamptz
);
CREATE INDEX ON notifications(user_id, created_at DESC);

CREATE TABLE push_tokens (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  device_id  uuid NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
  provider   text NOT NULL CHECK (provider IN ('fcm','apns','webpush')),
  token      text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (provider, token)
);
```

### 6.5 Migration `0005_admin_moderation.up.sql`

```sql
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
```

### 6.6 Database rules
- Soft-delete users (`status='deleted'`, `deleted_at`), then a worker job hard-deletes their data after 30 days (Section 13).
- Never store private keys, plaintext message content, or plaintext TOTP secrets in the database.
- `message_envelopes` rows are **deleted when the recipient device acks** them (and by the expiry job). Device history lives on devices.
- Every migration must have a working `.down.sql`. `make migrate-up && make migrate-down && make migrate-up` must succeed on an empty DB.

---

## 7. CROSS-CUTTING CONVENTIONS

### 7.1 JSON & naming
snake_case JSON keys. Timestamps RFC 3339 UTC strings. Binary data base64 (standard, with padding) in JSON. UUIDs lowercase.

### 7.2 Error format (all non-2xx responses)
```json
{ "error": { "code": "validation_failed", "message": "Human readable", "details": { "field": "reason" } } }
```
| HTTP | `code` | When |
|---|---|---|
| 400 | `validation_failed` | bad input |
| 401 | `unauthorized` | missing/invalid/expired token, revoked session |
| 403 | `forbidden` | authenticated but not allowed |
| 404 | `not_found` | missing OR not visible to caller (never reveal existence of forbidden objects) |
| 409 | `conflict` | duplicate (username/email, idempotency replay mismatch) |
| 409 | `device_mismatch` | message envelope set doesn't match current device set (Section 8.5) |
| 413 | `too_large` | body or file too large |
| 429 | `rate_limited` | include `Retry-After` header |
| 500 | `internal` | never include internals in message |

Limit JSON request bodies to 1 MiB (messages endpoint: 4 MiB).

### 7.3 Pagination (cursor only; never offset)
Query: `?limit=20&cursor=<opaque>`. `limit` default 20, max 50. Response: `{ "items": [...], "next_cursor": "<opaque>|null" }`. Cursor = base64url of `{"t":"<created_at>","id":"<uuid>"}`; order by `(created_at DESC, id DESC)`.

### 7.4 Idempotency
`POST /v1/messages` is idempotent by `(sender_device_id, client_message_id)`: a replay with identical content returns the original 201 body; a replay with different content returns `409 conflict`.

### 7.5 Versioning
All routes under `/v1`. Maintain `apps/api/openapi/openapi.yaml` for every endpoint; `make openapi-check` validates it and that the clients' generated types are current.

---
## 8. API CONTRACT (base path `/v1`)

Auth column: `—` public, `A` access token required, `V` also requires verified email, `S` requires active (not suspended) user.

### 8.0 Health
| Method | Path | Auth | Response |
|---|---|---|---|
| GET | `/healthz` | — | `200 {"status":"ok"}` (process alive) |
| GET | `/readyz` | — | `200` only if Postgres and Redis ping succeed, else `503` |

### 8.1 Auth
Clients send header `X-Nova-Client: web|ios|android` on every auth call. **Web** receives the refresh token only in an `HttpOnly; Secure; SameSite=Strict; Path=/v1/auth` cookie named `nova_rt` (never in JSON). **Mobile** receives `refresh_token` in JSON and stores it in `expo-secure-store`.

| Method | Path | Auth | Request → Response |
|---|---|---|---|
| POST | `/auth/register` | — | `{email, username, password}` → `201 {user_id, verification_sent:true}`. Sends verify email via outbox. Does NOT log in. Always respond identically whether or not the email exists (anti-enumeration), except username conflicts return `409`. |
| POST | `/auth/verify-email` | — | `{token}` → `204`. Token single-use, expires 24h. |
| POST | `/auth/resend-verification` | — | `{email}` → `202` always. |
| POST | `/auth/login` | — | `{identifier, password}` (identifier = email or username) → `200 {access_token, expires_in:900, refresh_token?, user}` OR `200 {mfa_required:true, mfa_ticket}` if TOTP enabled. Requires verified email (`403 forbidden` with `details.reason="email_unverified"`). Generic `401` for any bad credential. |
| POST | `/auth/mfa/verify` | — | `{mfa_ticket, code}` (6-digit TOTP or recovery code) → same shape as login success. `mfa_ticket` lives 5 min in Redis, single-use, max 5 attempts. |
| POST | `/auth/refresh` | — | web: cookie; mobile: `{refresh_token}` → new `{access_token, expires_in, refresh_token?}`. **Rotates** refresh token. Reuse of an already-rotated token revokes the entire `family_id` and returns `401`. |
| POST | `/auth/logout` | A | → `204`; revokes current session and its device. |
| POST | `/auth/password/forgot` | — | `{email}` → `202` always. Token expires in 1h. |
| POST | `/auth/password/reset` | — | `{token, new_password}` → `204`; revokes ALL sessions. |
| POST | `/auth/password/change` | A | `{current_password, new_password}` → `204`; revokes all other sessions. |
| POST | `/auth/mfa/totp/setup` | A | → `200 {otpauth_uri, secret}` (secret shown once; stored encrypted, `totp_enabled=false` until confirmed) |
| POST | `/auth/mfa/totp/confirm` | A | `{code}` → `200 {recovery_codes:[10 strings]}` (shown once; stored as sha256) |
| POST | `/auth/mfa/totp/disable` | A | `{password, code}` → `204` |
| POST | `/auth/passkeys/register/begin` | A | → WebAuthn creation options |
| POST | `/auth/passkeys/register/finish` | A | WebAuthn attestation + `{name}` → `201 {id}` |
| POST | `/auth/passkeys/login/begin` | — | `{identifier?}` → WebAuthn request options (+ Redis session id in `session_ref`) |
| POST | `/auth/passkeys/login/finish` | — | `{session_ref, assertion}` → login success shape |
| GET | `/auth/sessions` | A | → `{items:[{id,client,user_agent,ip_masked,created_at,last_used_at,current}]}` |
| DELETE | `/auth/sessions/{id}` | A | → `204`; revokes that session and its device (must belong to caller) |

**Session cache:** on access-token verify, check Redis key `sess:{session_id}` (TTL 60s, value `1`); on miss check DB `revoked_at IS NULL AND expires_at > now()`. On revoke, delete the Redis key AND publish `session_revoked` to the device channel (Section 10).

### 8.2 Users & profiles
| Method | Path | Auth | Notes |
|---|---|---|---|
| GET | `/users/me` | A | profile + settings + counts |
| PATCH | `/users/me` | A S | `{display_name?, bio?, visibility?, settings?}` |
| POST | `/users/me/avatar` | A S | `{content_type, size}` → `{upload_url, storage_key}` (public bucket, ≤ 5 MiB, `image/jpeg|png|webp`). After uploading, the client calls `POST /users/me/avatar/confirm {storage_key}` and the server sets `avatar_key` |
| DELETE | `/users/me` | A | `{password}` → `202`; soft-delete, revoke sessions/devices, worker hard-deletes after 30 days |
| GET | `/users/by-username/{username}` | A | public profile; if target is private and caller isn't an accepted follower, return only `{id,username,display_name,avatar_url,visibility,follow_status}` |
| GET | `/users/{id}` | A | same visibility rules |
| GET | `/users/{id}/followers` · `/following` | A | paginated; hidden (empty + 403) for private profiles unless accepted follower |
| POST | `/users/{id}/follow` | A S | creates `accepted` (public target) or `pending` (private target) |
| DELETE | `/users/{id}/follow` | A | unfollow / cancel request |
| GET | `/follow-requests` | A | incoming pending requests |
| POST | `/follow-requests/{follower_id}/accept` · `/reject` | A | |
| POST | `/users/{id}/block` · DELETE | A | block removes follows both ways, prevents DMs, hides content both ways |
| GET | `/blocks` | A | list |

### 8.3 Devices & keys
`bytea` fields travel as base64.

| Method | Path | Auth | Request → Response |
|---|---|---|---|
| POST | `/devices` | A V S | `{name, platform, registration_id, identity_key, signed_prekey:{id, public_key, signature}, one_time_prekeys:[{id, public_key}] (1–100)}` → `201 {device_id}`. Binds device to current session (`sessions.id`). Max 10 active devices per user (`409 conflict` beyond). Creates a `new_device` notification + email to the user and emits WS `device_added` to their other devices. |
| GET | `/devices` | A | list own devices `{id,name,platform,created_at,last_seen_at,status,current}` |
| DELETE | `/devices/{id}` | A | revoke device (own only) → `204`; also revokes its session; WS `device_revoked` to others; deletes its pending envelopes |
| PUT | `/keys/signed-prekey` | A | `{device_id, signed_prekey:{id,public_key,signature}}` → `204` |
| POST | `/keys/prekeys` | A | `{device_id, one_time_prekeys:[...]}` (max 100 per call, 500 stored per device) → `204` |
| GET | `/keys/prekey-count?device_id=` | A | `{count}` |
| POST | `/keys/bundles` | A V S | `{user_id}` → `200 {user_id, devices:[{device_id, registration_id, identity_key, signed_prekey:{id,public_key,signature}, one_time_prekey:{id,public_key}|null}]}`. Atomically **consumes** one one-time prekey per device (`DELETE … WHERE ctid = (SELECT ctid … FOR UPDATE SKIP LOCKED LIMIT 1) RETURNING`). Rate limit 60/min/user. Must not be allowed if either user blocked the other. Returns active devices only. |

### 8.4 Conversations
| Method | Path | Auth | Notes |
|---|---|---|---|
| POST | `/conversations` | A V S | `{type:"direct", user_id}` → returns existing or creates (using `direct_key`). Group creation: see the rows marked (P9) below. Cannot DM yourself, a blocked/blocking user, a suspended or deleted user. |
| GET | `/conversations` | A | paginated list of caller's active conversations `{id,type,name,members:[{user_id,username,display_name,avatar_url}],last_message_at,unread_count}` ordered by `last_message_at DESC`. (`last_message_at` from `messages`; unread derived from receipts.) |
| GET | `/conversations/{id}` | A | members must include caller (else `404`) |
| POST (P9) | `/conversations` | A V S | `{type:"group", name, member_ids:[1..255]}` creator = owner |
| (P9) POST | `/conversations/{id}/members` | A | `{user_ids}` owner/admin only; writes `group_events` |
| (P9) DELETE | `/conversations/{id}/members/{user_id}` | A | owner/admin removes, or user leaves self |
| (P9) PATCH | `/conversations/{id}` | A | `{name?}` owner/admin |
| (P9) PATCH | `/conversations/{id}/members/{user_id}` | A | `{role}` owner only |

### 8.5 Messages
**Send:** `POST /messages` (A V S)
```json
{
  "conversation_id": "uuid",
  "sender_device_id": "uuid",
  "client_message_id": "uuid",
  "envelopes": [
    { "recipient_device_id": "uuid", "envelope_type": 3, "ciphertext": "base64" }
  ]
}
```
Server algorithm (single DB transaction):
1. Verify `sender_device_id` belongs to caller, is `active`, and is bound to the current session.
2. Verify caller is an active member of the conversation (else `404`).
3. For direct chats, verify neither user blocks the other.
4. Compute `expected` = set of all **active devices of all active members**, **excluding** `sender_device_id`.
5. If `set(envelopes.recipient_device_id) != expected` → `409 device_mismatch` with body `{"error":{"code":"device_mismatch","message":"...","details":{"missing_devices":["uuid"],"extra_devices":["uuid"]}}}`. The client must fetch bundles for the missing devices (`POST /keys/bundles`), re-encrypt, and retry.
6. Idempotency check on `(sender_device_id, client_message_id)` (Section 7.4).
7. Insert `messages` row, `message_envelopes` rows (reject any ciphertext > 65,536 bytes or empty), `message_receipts` rows (one per other member, nulls), and `outbox` rows (`topic='envelope.created'`, payload `{envelope_id, recipient_device_id}`) — all in the same transaction.
8. After commit, try immediate realtime delivery (Section 10); the outbox publisher is the guaranteed fallback.

Response `201`: `{"message_id":"uuid","created_at":"..."}`

| Method | Path | Auth | Notes |
|---|---|---|---|
| POST | `/receipts/read` | A | `{conversation_id, up_to_message_id}` → `204`. Sets `read_at` for caller; if caller's `settings.read_receipts=false`, store nothing and return `204` without notifying others. Emits WS `receipt` kind `read` to the sender's devices. |
| GET | `/conversations/{id}/meta` | A | message ids + timestamps + sender ids + delivery state (NO content) for last N messages — used only to rebuild "sent/delivered/read" ticks. |

There is intentionally **no endpoint to fetch message content** after ack. Pending envelopes are delivered only over the WebSocket (Section 10).

### 8.6 Attachments (encrypted)
| Method | Path | Auth | Notes |
|---|---|---|---|
| POST | `/attachments` | A V S | `{conversation_id, size}` (size = ciphertext bytes, ≤ 100 MiB) → `201 {attachment_id, upload_url, expires_in:900}`; presigned **PUT** to private bucket key `att/{attachment_id}`; caller must be member of conversation |
| POST | `/attachments/{id}/complete` | A | verifies object exists with expected size → `status='uploaded'` → `204` |
| GET | `/attachments/{id}` | A | caller must be an active member of the attachment's conversation → `200 {download_url, expires_in:300}` presigned GET |

Server never sees media keys. The client puts `{attachment_id, key, sha256, mime, size, file_name}` inside the **encrypted message payload** (Section 11.5).

### 8.7 Social
| Method | Path | Auth | Notes |
|---|---|---|---|
| POST | `/media/upload` | A V S | `{content_type, size, purpose:"post"|"story"|"avatar"}` → `{upload_url, storage_key}` presigned PUT to **public** bucket. Allowed: `image/jpeg|png|webp`, `video/mp4`; images ≤ 10 MiB, video ≤ 100 MiB. Server verifies magic bytes on `complete`. |
| POST | `/posts` | A V S | `{body, visibility, media:[{storage_key,kind,width,height}] (≤10), }` → `201 post`. Extract `#tags` (regex `#([A-Za-z0-9_]{1,50})`) into `post_hashtags`. |
| GET | `/posts/{id}` | A | visibility enforced (Section 9.3) |
| DELETE | `/posts/{id}` | A | author only (soft delete) |
| GET | `/users/{id}/posts` | A | paginated, visibility enforced |
| POST/DELETE | `/posts/{id}/like` | A S | idempotent; adjust `like_count` in same tx |
| GET/POST | `/posts/{id}/comments` | A | POST: `{body}`; adjust `comment_count`; notify author |
| DELETE | `/comments/{id}` | A | comment author or post author |
| GET | `/feed/home` | A | posts by accepted followees + self, newest first, cursor paginated, excludes blocked users |
| GET | `/feed/explore` | A | recent **public** posts from public profiles, excluding blocked, cursor paginated |
| POST | `/stories` | A V S | `{storage_key, kind, audience}` |
| GET | `/stories/feed` | A | non-expired stories grouped by author (followees + self), with `viewed` flag |
| POST | `/stories/{id}/view` | A | records view |
| GET | `/stories/{id}/views` | A | author only |
| DELETE | `/stories/{id}` | A | author only |

**Home feed SQL shape** (parameterized; implement in `social/feed.go`):
```sql
SELECT p.* FROM posts p
WHERE p.deleted_at IS NULL
  AND (p.author_id = $1 OR p.author_id IN
        (SELECT followee_id FROM follows WHERE follower_id = $1 AND status = 'accepted'))
  AND NOT EXISTS (SELECT 1 FROM blocks b WHERE (b.blocker_id=$1 AND b.blocked_id=p.author_id)
                                              OR (b.blocker_id=p.author_id AND b.blocked_id=$1))
  AND (p.created_at, p.id) < ($2, $3)      -- cursor
ORDER BY p.created_at DESC, p.id DESC
LIMIT $4;
```

### 8.8 Notifications & push
| Method | Path | Auth | Notes |
|---|---|---|---|
| GET | `/notifications` | A | paginated; includes unread count in `meta` |
| POST | `/notifications/read` | A | `{up_to_id?}` marks read |
| POST | `/push/register` | A | `{device_id, provider, token}` → `204` |
| DELETE | `/push/register` | A | `{device_id}` |

**Push payload rule (CRITICAL):** pushes contain only `{"type":"new_message"}` or `{"type":"notification"}` and a generic title ("New message"). **Never** include sender name, message text, conversation id, or attachment info in a push payload.

### 8.9 Search
| Method | Path | Auth | Notes |
|---|---|---|---|
| GET | `/search/users?q=` | A | prefix + `pg_trgm` similarity on `username` and `display_name`; excludes blocked/suspended/deleted; limit 20 |
| GET | `/search/posts?q=` | A | public posts only, `pg_trgm`/FTS on `body`; cursor paginated |
| GET | `/search/hashtags/{tag}` | A | public posts with tag |

Private messages are **never** searchable server-side. Chat search is client-local only.

### 8.10 User-side reports
| Method | Path | Auth | Notes |
|---|---|---|---|
| POST | `/reports` | A | `{target_type, target_id, reason, details?, evidence?}`. For `target_type="message"`, `evidence` is `{conversation_id, sender_user_id, excerpt}` that the **reporting user chose to submit**; the UI must clearly warn "This will share the selected message(s) with Nova moderators." |

### 8.11 Admin API (separate auth; mounted under `/v1/admin`)
Admin login: `POST /v1/admin/auth/login {email, password}` → requires `totp_enabled=true` → `{mfa_ticket}` → `POST /v1/admin/auth/mfa/verify {mfa_ticket, code}` → `{access_token}` (aud `nova-admin`, TTL **10 min**, no refresh; re-auth required). Admin tokens are rejected by user routes and vice versa.

| Method | Path | Min role | Notes |
|---|---|---|---|
| GET | `/admin/users?q=&status=` | support | search; shows profile metadata, NEVER message data |
| GET | `/admin/users/{id}` | support | profile, status, sessions, device count, report history |
| POST | `/admin/users/{id}/suspend` · `/reinstate` | moderator | `{reason}`; suspend revokes sessions + devices' sockets |
| POST | `/admin/users/{id}/revoke-sessions` | security | |
| GET | `/admin/reports?status=` | moderator | |
| GET | `/admin/reports/{id}` | moderator | shows target content (public content) or submitted evidence |
| POST | `/admin/reports/{id}/resolve` | moderator | `{action, note}` |
| DELETE | `/admin/posts/{id}` · `/admin/comments/{id}` | moderator | |
| GET | `/admin/security/events` | security | failed logins, rate-limit hits, device-registration spikes (from Redis counters + DB) |
| GET | `/admin/audit-logs` | admin | |
| POST | `/admin/admins` | super_admin | create admin (must set up TOTP at first login) |

**Every** admin endpoint writes an `admin_audit_logs` row (including reads of `/admin/users/{id}` and `/admin/reports/{id}`). There is **no** admin endpoint that returns message ciphertext, envelopes, or private conversation contents. Do not add one.

---

## 9. SECURITY & AUTHORIZATION RULES

### 9.1 Tokens
- **Access token:** JWT HS256, claims `{sub:user_id, sid:session_id, aud:"nova-api", iat, exp}`, TTL 15 minutes. Held in memory on clients (never `localStorage`).
- **Refresh token:** 32 random bytes (crypto/rand), base64url. Stored as `sha256` in `sessions.refresh_token_hash`. TTL 30 days sliding. Rotate on every use; keep `family_id`; reuse detection revokes family.
- **Admin token:** `aud:"nova-admin"`, signed with `NOVA_ADMIN_JWT_SECRET`, TTL 10 minutes.
- **WS ticket:** 32 random bytes, Redis key `wsticket:{sha256}` → `{user_id, device_id, session_id}`, TTL 30 s, deleted on first use.

### 9.2 Passwords & MFA
- Argon2id parameters: memory 64 MiB, iterations 3, parallelism 2, salt 16 bytes, key 32 bytes. Store as PHC string. Verify with constant-time compare.
- Password policy: 10–128 chars; reject if equal to username/email local part; reject the 1,000 most common passwords (bundle a list file).
- TOTP: 6 digits, 30 s period, SHA1 (authenticator-app compatible), ±1 step skew. Secret encrypted with AES-256-GCM (`NOVA_DATA_KEY`, random 12-byte nonce prepended).
- Login must run a dummy Argon2id verify when the user doesn't exist (timing equalization).

### 9.3 Object authorization matrix (enforced in services, tested in P15)
| Object | Read allowed if | Write allowed if |
|---|---|---|
| Profile | public profile OR caller is accepted follower OR caller is self (private profiles expose only minimal fields otherwise); not blocked either way | self |
| Post | `visibility='public'` AND author profile public (or caller follows), OR author is self, OR (`visibility='followers'` AND accepted follower); not blocked; not deleted | author (delete) |
| Comment | can read the post | author or post author (delete) |
| Story | non-expired AND (public OR accepted follower OR self); not blocked | author |
| Conversation | caller is **active** member | owner/admin per role rules |
| Message envelope | `recipient_device_id` = caller's authenticated WS device | server only |
| Attachment | caller is active member of its conversation | uploader |
| Device | `devices.user_id = caller` | same |
| Session | `sessions.user_id = caller` | same |
Anything the caller cannot read returns `404` (not `403`) so existence isn't leaked. Tests must cover "change the ID in the URL to another user's object" for **every** endpoint taking an ID (this is OWASP API1: Broken Object Level Authorization).

### 9.4 Rate limits (Redis, fixed-window or token bucket)
| Scope | Limit |
|---|---|
| `/auth/login` | 5 / min per (IP + identifier); 20 / min per IP |
| `/auth/register` | 3 / hour per IP |
| `/auth/password/forgot`, `/auth/resend-verification` | 3 / hour per email, 10 / hour per IP |
| `/auth/mfa/verify` | 5 attempts per ticket |
| `POST /messages` | 120 / min per user |
| `POST /keys/bundles` | 60 / min per user |
| `POST /devices` | 5 / hour per user |
| `POST /posts`, `/comments` | 30 / hour, 60 / hour per user |
| `POST /reports` | 20 / hour per user |
| default authenticated | 600 / min per user |
| default anonymous | 120 / min per IP |

### 9.5 HTTP security headers (web and admin apps, via `next.config.js` headers)
`Content-Security-Policy` (default-src 'self'; script-src 'self' (+ nonce); connect-src 'self' API origin and WS origin; img-src 'self' data: blob: + public bucket origin; frame-ancestors 'none'), `Strict-Transport-Security`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, `Permissions-Policy` (camera/mic only if calls enabled). The API sets `Cache-Control: no-store` on all JSON responses.

### 9.6 Input handling
Validate every request with `validator/v10` tags; reject unknown JSON fields; trim and NFC-normalize usernames; lower-case usernames and emails; escape on output in clients (React escapes by default — never use `dangerouslySetInnerHTML`). Uploads: enforce size and content type, verify magic bytes for public media, never serve user uploads from the API origin (use the bucket origin/CDN with `Content-Disposition` and `X-Content-Type-Options: nosniff`).

---

## 10. REALTIME PROTOCOL (WebSocket)

### 10.1 Connect
1. Client: `POST /v1/realtime/ticket` (A) body `{device_id}` → `200 {ticket, expires_in:30}`.
2. Client opens `wss://<host>/v1/realtime?ticket=<ticket>`.
3. Server consumes ticket (single use). If invalid → close code `4401`. One active socket per device: a new connection closes the older one with code `4001`.
4. Server sends `{"type":"hello","device_id":"uuid","server_time":"RFC3339"}` then **drains pending envelopes** for that device ordered by `created_at ASC`.

All frames are JSON text. Set the server's socket read limit to 128 KiB (client→server frames are small; server→client envelope frames carry up to 64 KiB of ciphertext, about 88 KiB after base64).

### 10.2 Server → client frames
```json
{"type":"envelope","envelope_id":"uuid","message_id":"uuid","conversation_id":"uuid",
 "sender_user_id":"uuid","sender_device_id":"uuid","envelope_type":3,
 "ciphertext":"base64","created_at":"RFC3339"}

{"type":"receipt","message_id":"uuid","conversation_id":"uuid","user_id":"uuid","kind":"delivered|read","at":"RFC3339"}
{"type":"prekeys_low","count":12}
{"type":"device_added","device":{"id":"uuid","name":"...","platform":"web"}}
{"type":"device_revoked","device_id":"uuid"}
{"type":"session_revoked"}                      // client must clear local session and close
{"type":"notification","notification_id":"uuid"}
{"type":"pong"}
{"type":"error","code":"string","message":"string"}
```

### 10.3 Client → server frames
```json
{"type":"ack","envelope_ids":["uuid"]}          // after the client has DECRYPTED AND PERSISTED locally
{"type":"ping"}                                  // every 25 s
{"type":"typing","conversation_id":"uuid","state":"start|stop"}   // relayed only if both users allow typing indicators
```
On `ack`, server (in one transaction): deletes those `message_envelopes` rows **belonging to the socket's device**, sets `message_receipts.delivered_at = now()` for `(message, device's user)` if null, then emits `receipt` kind `delivered` to the sender's devices.

### 10.4 Delivery guarantees
- **At-least-once** delivery; clients **must** dedupe by `envelope_id` (persist processed ids for 30 days) and by `message_id`.
- Client must persist the decrypted message **before** sending `ack`.
- The server holds an envelope until acked or expired (30 days).
- Cross-node fan-out: each API node subscribes to Redis channel `dev:{device_id}` for sockets it holds; publisher sends `{envelope_id}` and the node loads the envelope from Postgres. The `outbox` publisher (worker, polling every 500 ms with `FOR UPDATE SKIP LOCKED`) republishes any `envelope.created` event not published, so a crash never loses a delivery trigger.
- Heartbeat: if the server hasn't received any frame for 60 s, close with `4408`. Clients reconnect with exponential backoff (1 s, 2 s, 4 s … max 30 s, ± jitter) and always request a fresh ticket.
- Backpressure: per-socket send buffer 256 frames; if exceeded, close with `4429` (client reconnects and drains from DB).
- Presence: Redis `presence:{user_id}` with TTL 60 s refreshed by pings; exposed only if the user has `show_presence=true` and viewer is not blocked.

---

## 11. END-TO-END ENCRYPTION SPEC

### 11.1 Principles
1. All private-message encryption and decryption happens on the client device.
2. The server stores only: public keys, signed-prekey signatures, and opaque ciphertext envelopes.
3. Never use `Math.random` for anything security-related; use `crypto.getRandomValues` (web) / `expo-crypto` (mobile) / `crypto/rand` (Go).
4. Phases P3–P11 use the **development engine** below so the full product can be built and tested. **P12 replaces it** with an audited Signal-protocol implementation. The dev engine **must not** ship to production users.

### 11.2 `E2EEEngine` interface (in `packages/crypto/src/engine.ts`)
```ts
export interface DeviceKeyMaterial {          // returned by generateDeviceKeys(); public parts go to server
  registrationId: number;
  identityKey: Uint8Array;                    // public
  signedPreKey: { id: number; publicKey: Uint8Array; signature: Uint8Array };
  oneTimePreKeys: { id: number; publicKey: Uint8Array }[];
}
export interface PreKeyBundle {
  deviceId: string; registrationId: number; identityKey: Uint8Array;
  signedPreKey: { id: number; publicKey: Uint8Array; signature: Uint8Array };
  oneTimePreKey: { id: number; publicKey: Uint8Array } | null;
}
export interface EncryptedEnvelope { envelopeType: number; ciphertext: Uint8Array }

export interface E2EEEngine {
  readonly name: string;                      // 'dev-static-ecdh' | 'signal'
  readonly isProductionSafe: boolean;         // false for dev engine
  init(store: SecureKeyStore): Promise<void>;
  generateDeviceKeys(oneTimeCount: number): Promise<DeviceKeyMaterial>;
  replenishOneTimePreKeys(count: number): Promise<{ id: number; publicKey: Uint8Array }[]>;
  rotateSignedPreKey(): Promise<DeviceKeyMaterial['signedPreKey']>;
  hasSession(remoteDeviceId: string): Promise<boolean>;
  establishSession(bundle: PreKeyBundle): Promise<void>;
  encrypt(remoteDeviceId: string, plaintext: Uint8Array, aad: Uint8Array): Promise<EncryptedEnvelope>;
  decrypt(remoteDeviceId: string, envelope: EncryptedEnvelope, aad: Uint8Array): Promise<Uint8Array>;
  safetyNumber(localIdentity: Uint8Array, remoteIdentity: Uint8Array): string;
}
export interface SecureKeyStore {              // platform-specific persistence
  get(key: string): Promise<Uint8Array | null>;
  put(key: string, value: Uint8Array): Promise<void>;
  delete(key: string): Promise<void>;
}
```
`SecureKeyStore` implementations: web = IndexedDB database `nova-keys` (via `idb`), store non-extractable `CryptoKey` objects directly where the algorithm allows it; mobile = `expo-secure-store` for secrets plus encrypted local SQLite for larger session state. **Forbidden:** `localStorage`, `sessionStorage`, `AsyncStorage` for any key material.

On production builds, app startup must `throw` if `engine.isProductionSafe === false`.

### 11.3 `DevStaticEcdhEngine` (development only — implement exactly)
- Identity key: ECDH P-256 key pair (WebCrypto on web; `expo-crypto`/`@noble/curves` P-256 on mobile — use `@noble/curves` on both to keep one implementation in `packages/crypto`).
- `signedPreKey` and `oneTimePreKeys`: generated as P-256 pairs but **unused for key agreement** in dev mode; the signature is an ECDSA-P256 signature by a separate identity signing key over the signed prekey public bytes (so the data shape matches production).
- Shared key for a pair of devices: `HKDF-SHA256(ikm = ECDH(localIdentityPriv, remoteIdentityPub), salt = 32 zero bytes, info = "nova-dev-v1|" + min(deviceIdA, deviceIdB) + "|" + max(deviceIdA, deviceIdB), length = 32)`.
- Message encryption: **AES-256-GCM**, random 12-byte IV, output `ciphertext = iv || ct || tag`. `envelopeType = 3`.
- AAD (additional authenticated data) is supplied by the caller: `utf8(senderDeviceId + ">" + recipientDeviceId)`.
- This engine has **no forward secrecy and no post-compromise security**. Print a console warning on init: `NOVA DEV CRYPTO ACTIVE — NOT FOR PRODUCTION`.
- Safety number: `SHA-256( sort([identityKeyA, identityKeyB]) concatenated )` → take first 24 bytes → 12 big-endian 16-bit integers → each zero-padded to 5 digits → 12 groups of 5 digits separated by spaces.

### 11.4 Production engine (P12)
Replace with an audited Signal-protocol implementation (PQXDH + Double Ratchet + Sesame-style multi-device handling). Before selecting the library the agent **must**: verify current maintenance status, license compatibility, and platform support (React Native and browser/WASM) from the library's official repository; document the decision in `docs/DECISIONS.md`; and **stop and ask the human** if no audited implementation supports a target platform. Do not fake it, wrap the dev engine, or reimplement the protocol. If web support is unavailable, ship web as "limited trust, no E2EE guarantees" per the human's decision — do not silently weaken the claim.

### 11.5 Plaintext payload (what gets encrypted; UTF-8 JSON, then padded to the next multiple of 160 bytes with PKCS#7-style padding inside the engine layer)
```json
{ "v": 1,
  "type": "text | media | system",
  "body": "string (≤ 4000 chars)",
  "sent_at": "RFC3339 (sender's clock)",
  "reply_to": "message_id | null",
  "media": { "attachment_id": "uuid", "key": "base64 (32 bytes)", "sha256": "base64",
             "mime": "image/jpeg", "size": 12345, "file_name": "x.jpg" } | null }
```

### 11.6 Encrypted media flow (client-side)
1. Generate random 32-byte key `K` and 12-byte IV (`crypto.getRandomValues`).
2. Encrypt file with AES-256-GCM → `blob = iv || ct || tag`; compute `sha256(blob)`.
3. `POST /v1/attachments` → upload `blob` to `upload_url` → `POST /attachments/{id}/complete`.
4. Send a message with `type:"media"` and the `media` object above (includes `K`).
5. Recipient: `GET /attachments/{id}` → download → verify `sha256` → decrypt with `K`.

### 11.7 Send/receive client algorithm
**Send:**
1. Resolve conversation members' active devices from local cache of last `device_mismatch`/bundles; if unknown, `POST /keys/bundles` for each member.
2. For each target device (all other members' devices + own other devices): ensure session (`establishSession` if `!hasSession`); `encrypt(plaintext, aad)`.
3. `POST /messages` with all envelopes. On `409 device_mismatch`: fetch bundles for `missing_devices`, drop `extra_devices`, rebuild, retry (max 3 times).
4. Show local message immediately with a clock icon; on `201` show one check; on WS `receipt delivered` show two checks; on `receipt read` show blue checks.

**Receive (on each WS `envelope` frame):**
1. Dedupe by `envelope_id`.
2. `decrypt` with the sender device's session. AAD is rebuilt as `utf8(sender_device_id + ">" + recipient_device_id)` from the frame fields (the recipient device id is the receiving device's own id).
3. Persist decrypted message locally (web: IndexedDB `nova-messages`; mobile: SQLite).
4. Send `ack`.
5. On decrypt failure: persist a placeholder "Couldn't decrypt this message" (do not retry forever), still `ack`, and surface a "Reset secure session" action.

### 11.8 Identity & device change UX (required)
- Pin each remote device's `identity_key` on first sight (TOFU).
- When a **new device** appears for a contact, insert a system message "<name> added a new device. Verify the safety number." and show the safety number screen.
- Safety-number screen: shows the number and a QR code encoding it; "Mark as verified" stores a flag locally.
- Account recovery on a new device creates a **new** device and new keys; old conversations' history on lost devices is not recoverable. Show this warning at login on a new device.

### 11.9 Key storage rules
Private keys never leave the device, are never sent to the server, are never logged, and are deleted on logout **only if** the user chooses "Remove this device" (logout alone keeps the device keys so history stays readable; "Sign out and remove device" calls `DELETE /devices/{id}` and wipes local keys and history).

---
## 12. CLIENT SPECIFICATIONS

### 12.1 Design tokens (`packages/ui-tokens`; export as CSS variables for web and a TS object for mobile)
| Token | Light | Dark |
|---|---|---|
| `--bg` | `#F6F7FB` | `#0E1017` |
| `--surface` | `#FFFFFF` | `#171A24` |
| `--ink` | `#14161F` | `#EEF0F7` |
| `--muted` | `#667085` | `#98A2B3` |
| `--line` | `#E3E6EF` | `#2A2F3D` |
| `--accent` | `#5B5BF0` | `#8083FF` |
| `--bubble-mine` | `#5B5BF0` | `#4A4DE0` |
| `--bubble-theirs` | `#ECEEFA` | `#232838` |
| `--success` | `#12A150` | `#32D583` |
| `--danger` | `#D92D20` | `#F97066` |
Spacing scale 4/8/12/16/24/32. Radius 10 (inputs/buttons), 14 (cards), 99 (pills). Font: system UI stack. Body 15px/1.5. Respect `prefers-color-scheme` with a manual override stored in a non-sensitive preference. Minimum contrast WCAG AA. All interactive elements ≥ 44×44 px touch target on mobile; visible focus ring on web.

### 12.2 Web app (`apps/web`)
**Routes (Next.js App Router)**
| Route | Screen | Auth |
|---|---|---|
| `/` | Landing + login/register CTAs | public |
| `/login`, `/register`, `/verify-email`, `/forgot-password`, `/reset-password` | Auth screens | public |
| `/app` | Redirect → `/app/chats` | auth |
| `/app/chats` | Conversation list (left) + empty state | auth |
| `/app/chats/[id]` | Chat screen: header (name, safety-number lock icon), message list, composer, attachment button, delivery ticks | auth |
| `/app/chats/[id]/info` | Members, safety numbers, (groups) manage | auth |
| `/app/feed` | Stories bar + home feed | auth |
| `/app/explore` | Search (users/posts/hashtags) + public feed | auth |
| `/app/create` | Create post (text, up to 10 images/video, audience) | auth |
| `/app/u/[username]` | Profile: avatar, bio, counts, follow/message buttons, posts grid | auth |
| `/app/notifications` | Notifications list | auth |
| `/app/settings/profile` · `privacy` · `security` · `devices` · `notifications` | Settings | auth |

**Structure:** `src/app` (routes), `src/features/{auth,chat,feed,profile,settings}`, `src/lib/{api,ws,crypto,db}`, `src/components/ui`. Server state via TanStack Query; local UI state via Zustand; schemas via Zod.

**Behavior requirements**
- Access token in memory only; silent refresh via cookie-backed `/auth/refresh` before expiry and on `401` (single in-flight refresh promise, queue other requests).
- On first login in a browser: generate device keys → `POST /devices` → store `device_id` + keys in IndexedDB → open WS. Show a one-time notice: "This browser is a new device. Your old messages are not available here."
- Local message store (IndexedDB `nova-messages`, indexed by `conversation_id, sent_at`) is the only source of message content. Chat list preview text comes from local store.
- WS manager (`lib/ws`): ticket → connect → handle frames (Section 10) → reconnect with backoff; surface connection state in UI ("Connecting…").
- Optimistic send with states: `sending` (clock) → `sent` (✓) → `delivered` (✓✓) → `read` (blue ✓✓) → `failed` (retry button).
- Every list has loading, empty, and error states. Every mutation shows feedback (toast). Destructive actions need confirm dialogs.
- Accessibility: semantic HTML, labelled inputs, keyboard navigation (Enter to send, Shift+Enter newline, Esc closes dialogs), `aria-live="polite"` for new incoming messages, alt text required on image posts.
- Security: strict CSP (Section 9.5); no inline scripts; no third-party scripts; never render user content as HTML.

### 12.3 Mobile app (`apps/mobile`, Expo Router)
**Bottom tabs:** Home (feed+stories) · Chats · Create · Explore · Profile. Stack screens: Chat, Chat Info, Safety Number, Notifications, Settings (profile/privacy/security/devices/notifications), Auth (login/register/verify/forgot).
**Behavior = web behavior**, with these differences:
- Tokens: access token in memory; refresh token in `expo-secure-store` (`keychainAccessible: WHEN_UNLOCKED_THIS_DEVICE_ONLY`).
- Key material in `expo-secure-store` / encrypted SQLite (Section 11.2). No `AsyncStorage` for secrets.
- Local messages in `expo-sqlite` tables `messages(id, conversation_id, sender_user_id, sender_device_id, body_json, sent_at, state)` and `processed_envelopes(envelope_id, processed_at)`.
- Push: register FCM/APNs token via `/push/register`; on push, app wakes only to fetch via WS; notification text is always generic.
- Biometric/app-lock toggle in settings (use `expo-local-authentication`) that gates opening the app.
- Handle app background/foreground: reconnect WS on foreground; drain mailbox.

### 12.4 Admin app (`apps/admin`)
Separate Next.js app on its own origin (`NOVA_ADMIN_ORIGIN`), own login (`/login` → TOTP step), no shared cookies with the user web app. Screens: Dashboard (counts: open reports, suspended users, active sessions), Users (search/detail/suspend/reinstate/revoke sessions), Reports queue + detail + resolve, Security events, Audit logs, Admin management (super_admin). Show role-appropriate navigation only, but **the backend is the authority** on permissions. Display a persistent banner: "Admin actions are audited." Include a prominent note on report detail pages for message reports: "Evidence was submitted by a user. Nova cannot read private messages."

---

## 13. BACKGROUND JOBS (`apps/api/cmd/worker`)
All jobs idempotent, use `FOR UPDATE SKIP LOCKED` where they claim rows, and log counts only.
| Job | Interval | Action |
|---|---|---|
| `outbox_publisher` | 500 ms | publish unpublished `outbox` rows to Redis channels; mark `published_at` |
| `email_sender` | 2 s | send `email_outbox` rows via SMTP; retry up to 5 attempts with backoff; mark `sent_at` |
| `envelope_expiry` | 10 min | delete `message_envelopes` where `expires_at < now()` |
| `message_meta_purge` | 1 h | delete `messages` older than 30 days that have no envelopes |
| `story_expiry` | 5 min | delete expired `stories` rows and their S3 objects |
| `attachment_expiry` | 1 h | delete expired/never-completed `attachments` and S3 objects |
| `token_cleanup` | 1 h | delete used/expired `email_tokens`, expired/revoked old `sessions` (> 90 days) |
| `account_purge` | 1 h | hard-delete users soft-deleted > 30 days ago (cascade; delete S3 objects) |
| `signed_prekey_check` | 6 h | flag devices whose signed prekey is > 30 days old (client rotates every 7 days) |

---

## 14. ROADMAP — PHASES AND TASKS

Mark each task in `docs/PROGRESS.md`. **Do not start a phase until the previous phase's DoD is satisfied.**

### P0 — Foundation
| ID | Task | Verify |
|---|---|---|
| P0-T1 | Create repo layout (Section 4.1), pnpm workspace, Go module, `.gitignore`, `README.md`, empty `docs/*` files | tree matches spec |
| P0-T2 | `deploy/docker-compose.yml` with postgres, redis, minio (+ bucket init), mailpit | `make up` → all healthy; `localhost:8025` and `:9001` load |
| P0-T3 | `.env.example` with every variable in Section 4.4 | file exists, no real secrets |
| P0-T4 | `Makefile` with all targets in Section 4.2 (targets may no-op until their phase) | `make help` lists them |
| P0-T5 | Lint/format config: `golangci-lint`, ESLint, Prettier, `tsc --noEmit` strict | `make lint` passes |
| P0-T6 | GitHub Actions `ci.yml`: lint, `go test ./...`, `pnpm test`, build all apps, `openapi-check` | workflow file valid |
**DoD P0:** clean clone → `make up` → `make lint` passes.

### P1 — Backend core
| ID | Task | Verify |
|---|---|---|
| P1-T1 | `internal/config`: parse + validate env (Section 4.4 startup rules) | unit tests for each failure case |
| P1-T2 | `internal/db`: pgxpool, `WithTx` helper; migration runner wired to `make migrate-up/down` | up/down/up on empty DB works |
| P1-T3 | Create migrations 0001–0005 exactly as Section 6 | migrations apply; all tables exist |
| P1-T4 | `internal/httpx`: JSON decode (disallow unknown fields, size limits), error writer (Section 7.2), pagination helpers (7.3) | unit tests |
| P1-T5 | Middleware: request-id, recover, access-log, CORS, rate-limit (Redis), security headers | unit tests; rate limit test with miniredis or testcontainers |
| P1-T6 | `cmd/api` server with `/healthz`, `/readyz`; graceful shutdown; `cmd/worker` skeleton with ticker runner | `curl /readyz` → 200; stopping Redis → 503 |
| P1-T7 | `openapi.yaml` skeleton + `make openapi-check` | passes |
**DoD P1:** `make test` green; `/readyz` reflects dependencies.

### P2 — Identity
| ID | Task | Verify |
|---|---|---|
| P2-T1 | Password hashing (Argon2id params 9.2), password policy, common-password list | unit tests incl. timing-equalization path |
| P2-T2 | `POST /auth/register`, email outbox row, `email_sender` job, Mailpit receives mail | integration test reads Mailpit API |
| P2-T3 | `verify-email`, `resend-verification` | integration tests |
| P2-T4 | `login`, JWT issue, sessions table, Redis session cache, refresh rotation + reuse detection, `logout` | tests: rotation, reuse revokes family, revoked session rejected on next call |
| P2-T5 | Auth middleware (JWT verify + session check) and `GET /users/me`, `PATCH /users/me` | tests |
| P2-T6 | Password forgot/reset/change (revoke sessions) | tests |
| P2-T7 | TOTP setup/confirm/disable, recovery codes, `mfa_ticket` flow | tests with generated TOTP codes |
| P2-T8 | Passkeys register/login (go-webauthn) | tests with virtual authenticator flow or library test vectors |
| P2-T9 | Sessions list/revoke endpoints; account deletion (soft) | tests |
| P2-T10 | Rate limits from 9.4 on all auth endpoints | tests prove 429 + `Retry-After` |
**DoD P2:** full account lifecycle works via curl/httpie; anti-enumeration and rate-limit tests pass; OpenAPI updated.

### P3 — Devices & keys
| ID | Task | Verify |
|---|---|---|
| P3-T1 | `POST /devices`, `GET /devices`, `DELETE /devices/{id}`; new-device notification + email + WS event hook | tests incl. 10-device cap, session binding |
| P3-T2 | `PUT /keys/signed-prekey`, `POST /keys/prekeys`, `GET /keys/prekey-count` | tests |
| P3-T3 | `POST /keys/bundles` with atomic one-time-prekey consumption | concurrency test: 50 parallel claims never return the same one-time prekey |
| P3-T4 | `packages/crypto`: `E2EEEngine`, `SecureKeyStore`, `DevStaticEcdhEngine` (Section 11), safety-number function | Vitest: two engines exchange messages; tampered ciphertext fails; AAD mismatch fails; known-answer test for safety number |
**DoD P3:** two simulated devices can register and fetch each other's bundles; engine tests pass.

### P4 — Messaging backend + realtime
| ID | Task | Verify |
|---|---|---|
| P4-T1 | `POST /conversations` (direct) + `GET /conversations` + `GET /conversations/{id}` | tests incl. block rules, self-DM rejected, idempotent direct creation |
| P4-T2 | `POST /messages` full algorithm (Section 8.5) incl. `device_mismatch` and idempotency | tests: mismatch details exact; replay returns same body; non-member gets 404 |
| P4-T3 | WS: ticket endpoint, connect, hello, drain, ack, ping/pong, close codes (Section 10) | integration tests with a Go WS client |
| P4-T4 | Redis pub/sub fan-out + `outbox_publisher` | test: kill publish path, worker still delivers |
| P4-T5 | Receipts: delivered (on ack) and read (`/receipts/read`) + WS `receipt` frames; `/conversations/{id}/meta` | tests |
| P4-T6 | `envelope_expiry`, `message_meta_purge` jobs | tests with backdated rows |
| P4-T7 | `prekeys_low` event when device's one-time count < 20 | test |
| P4-T8 | DB inspection test: after sending, **no table contains plaintext** (search all text/bytea columns for the test string) | test passes |
**DoD P4:** a Go integration test registers two users with two devices each, exchanges messages online and offline, verifies ticks, and verifies no plaintext in DB.

### P5 — Web app: auth + chat
| ID | Task | Verify |
|---|---|---|
| P5-T1 | Next.js app scaffold, tokens/theme, layout, API client package, error boundary | `pnpm --filter web build` |
| P5-T2 | Auth screens (register, verify, login, MFA step, forgot/reset) | Playwright flows against local stack + Mailpit |
| P5-T3 | Session handling (memory token, silent refresh, 401 retry) | Vitest + Playwright |
| P5-T4 | Device registration on first login + IndexedDB key store | test: reload keeps device |
| P5-T5 | WS manager with reconnect/backoff + dedupe store | Vitest with mock WS |
| P5-T6 | Conversation list, chat screen, composer, optimistic send, ticks | Playwright: two browser contexts chat in real time |
| P5-T7 | Offline behaviour: user B offline, A sends, B reconnects and receives exactly once | Playwright |
| P5-T8 | Safety-number screen + new-device system message | Playwright |
| P5-T9 | Settings: security (MFA, passkeys, password), devices (list/revoke), sessions | Playwright |
**DoD P5:** two users can register, verify, log in, and chat end to end with delivery ticks; DB contains no plaintext.

### P6 — Mobile app
| ID | Task | Verify |
|---|---|---|
| P6-T1 | Expo dev-build scaffold, Expo Router tabs, tokens, API client | app boots on iOS sim and Android emu |
| P6-T2 | Auth screens + SecureStore session handling | manual script + Jest |
| P6-T3 | Device registration, key storage, SQLite local store | Jest |
| P6-T4 | WS manager (foreground/background aware), chat list, chat screen | cross-play: mobile ↔ web chat works |
| P6-T5 | Settings: devices, security, privacy, app lock | manual script |
| P6-T6 | Push registration with log-only provider; generic payload assertion | test on backend payload builder |
**DoD P6:** web ↔ iOS ↔ Android messaging works in both directions including offline delivery.

### P7 — Encrypted media
| ID | Task | Verify |
|---|---|---|
| P7-T1 | Backend: attachments create/complete/get with presigned URLs, membership checks, expiry job | tests; non-member → 404 |
| P7-T2 | Client media crypto (Section 11.6) in `packages/crypto` | Vitest: round trip; wrong key fails; hash mismatch fails |
| P7-T3 | Web + mobile: send/receive images, files, voice-note (record → encrypt → send) with previews | Playwright / manual script |
| P7-T4 | Inspect MinIO object: confirm ciphertext only (test compares bytes against plaintext) | test passes |
**DoD P7:** images/files arrive intact; stored objects are unreadable.

### P8 — Social
| ID | Task | Verify |
|---|---|---|
| P8-T1 | Profiles, avatar upload, visibility (public/private) | tests incl. private-profile minimal view |
| P8-T2 | Follow / unfollow / requests / accept / reject; block/unblock | tests incl. block effects |
| P8-T3 | Public media upload + magic-byte verification | tests with spoofed content-type |
| P8-T4 | Posts CRUD, hashtags, likes, comments, counters, notifications | tests |
| P8-T5 | Home feed + explore feed (cursor pagination, block filtering) | tests; `EXPLAIN` shows index use |
| P8-T6 | Stories (create, feed, view, expiry job) | tests with backdated expiry |
| P8-T7 | Search users/posts/hashtags (`pg_trgm`) | tests |
| P8-T8 | Web UI: feed, explore, create, profile, notifications | Playwright |
| P8-T9 | Mobile UI for the same | manual script |
**DoD P8:** full social loop works across web and mobile; every endpoint has BOLA tests per Section 9.3.

### P9 — Groups
| ID | Task | Verify |
|---|---|---|
| P9-T1 | Group create/members/roles/rename + `group_events` | tests for permission matrix |
| P9-T2 | Group sending via per-device fan-out (reuses `/messages`) with `device_mismatch` on membership change | test: removed member's devices get no new envelopes |
| P9-T3 | Web + mobile group UI (create, info, add/remove, leave, system messages) | Playwright |
| P9-T4 | Document the group security limits in `docs/THREAT_MODEL.md` (no forward secrecy in dev engine; MLS evaluation pending) | file updated |
**DoD P9:** groups of up to 256 work; removed members cannot receive future messages.

### P10 — Notifications
| ID | Task | Verify |
|---|---|---|
| P10-T1 | In-app notifications list + WS `notification` frames + unread badge | tests |
| P10-T2 | `Pusher` interface; `LogPusher` (dev); FCM/APNs/WebPush adapters behind config (disabled unless creds provided) | unit tests |
| P10-T3 | Payload-privacy test: assert every push payload equals one of the allowed generic shapes (Section 8.8) | test fails if any extra field is present |
**DoD P10:** notifications work in dev; push payload privacy test enforced in CI.

### P11 — Admin & moderation
| ID | Task | Verify |
|---|---|---|
| P11-T1 | Admin auth (separate secret, TOTP mandatory, 10-min tokens), seed script `make seed-admin` | tests: user token rejected on admin routes and vice versa |
| P11-T2 | Role checks + audit logging on all admin endpoints | tests per role; audit row exists for every call |
| P11-T3 | User-side `POST /reports` | tests |
| P11-T4 | Admin: users, reports queue/resolve, suspend/reinstate/revoke, content removal | tests |
| P11-T5 | Security events endpoint (failed-login and rate-limit counters, device-registration spikes) | tests |
| P11-T6 | Admin web app UI (Section 12.4) | Playwright |
| P11-T7 | Test proving no admin endpoint exposes envelopes/ciphertext (route table scan + response schema check) | test passes |
**DoD P11:** moderators can action reports; audit log is append-only (UPDATE/DELETE fail).

### P12 — Production cryptography and calls (requires human decisions)
| ID | Task | Verify |
|---|---|---|
| P12-T1 | Evaluate and select an audited Signal-protocol implementation per Section 11.4; write `docs/DECISIONS.md` entry; **stop and ask the human before adopting** | human approval recorded |
| P12-T2 | Implement `SignalEngine` against `E2EEEngine`; add kyber/PQ prekey columns via migration `0006`; migrate clients | all P3/P4/P5/P7 crypto tests pass against `SignalEngine`; cross-platform interop test |
| P12-T3 | CI guard: production build fails if `NOVA_CRYPTO_ENGINE=dev-static-ecdh` or engine `isProductionSafe=false` | CI job demonstrably fails when dev engine selected |
| P12-T4 | (Optional, needs human go-ahead) Calls: WebRTC signaling over WS, coturn in compose, 1:1 audio/video; group calls via SFU later | manual test script |
| P12-T5 | Evaluate MLS for groups; write recommendation in `docs/DECISIONS.md` (no implementation without approval) | doc exists |
**DoD P12:** dev engine cannot be shipped; production engine passes all messaging tests.

### P13 — Hardening, observability, deployment
| ID | Task | Verify |
|---|---|---|
| P13-T1 | Observability: Prometheus metrics (`/metrics` on separate internal port), OpenTelemetry tracing, structured logs; Grafana dashboard JSON | metrics visible locally |
| P13-T2 | Load tests with k6: 10k concurrent WS, message burst, feed reads; record results in `docs/LOAD_TEST.md` | results documented, no errors at target |
| P13-T3 | Security tests in CI: Semgrep, Trivy, `govulncheck`, `pnpm audit`, OWASP ZAP baseline against staging stack | CI green or findings triaged |
| P13-T4 | Dockerfiles (multi-stage, non-root user), Kustomize manifests (`deploy/k8s`), Terraform skeleton (`deploy/terraform`) for managed Postgres/Redis/S3 | `kubectl kustomize` renders |
| P13-T5 | Backup/restore runbook and a tested restore drill; incident-response doc | docs + drill log |
| P13-T6 | Legal pages stubs (privacy policy, terms), data export + account deletion flows verified | manual script |
**DoD P13:** Section 17 launch checklist fully satisfied or each gap explicitly accepted by the human.

---

## 15. TEST REQUIREMENTS

### 15.1 Commands
| Command | Runs |
|---|---|
| `make test` | `go test ./...` (with testcontainers), `pnpm -r test` |
| `make e2e` | Playwright against `make up` stack |
| `make lint` | golangci-lint, ESLint, `tsc --noEmit` |

### 15.2 Mandatory test cases (each must exist by ID in test names)
| ID | Case |
|---|---|
| T-001 | Alice→Bob message is decrypted to the exact plaintext by Bob |
| T-002 | After sending, no database column (text/bytea/jsonb) contains the plaintext |
| T-003 | Offline recipient receives message once after reconnect |
| T-004 | Duplicate envelope delivery is displayed once (client dedupe) |
| T-005 | Message ordering within a conversation matches server `created_at` order |
| T-006 | Revoked device cannot connect to WS, send, or fetch bundles; its pending envelopes are deleted |
| T-007 | New device for a contact triggers the new-device system message |
| T-008 | Removed group member's devices receive no envelopes for later messages |
| T-009 | MinIO object bytes for an attachment never contain the plaintext file bytes |
| T-010 | Account recovery/new device does not give access to old conversation history |
| T-011 | Push payloads match only the allowed generic shapes |
| T-012 | Refresh-token reuse revokes the entire family |
| T-013 | Login does not reveal whether an identifier exists (response + timing within tolerance) |
| T-014 | Every ID-taking endpoint returns 404 for another user's object (BOLA suite generated from the route table) |
| T-015 | Rate limits return 429 with `Retry-After` |
| T-016 | Admin token rejected on user routes; user token rejected on admin routes |
| T-017 | `admin_audit_logs` UPDATE/DELETE raises an error |
| T-018 | One-time prekeys are never issued twice under concurrency |
| T-019 | Production config refuses to start with the dev crypto engine |
| T-020 | Tampered ciphertext or wrong AAD fails decryption |
| T-021 | Blocked users cannot DM, see each other's content, or appear in each other's search |
| T-022 | Private-profile content is invisible to non-followers on every read endpoint |
| T-023 | `device_mismatch` response lists exactly the missing/extra device ids |
| T-024 | Idempotent resend of same `client_message_id` creates one message |

### 15.3 Other test layers
Unit (every service), integration (DB/Redis/S3 via testcontainers), E2E (Playwright two-browser chat), load (k6, P13), accessibility (axe in Playwright on main screens), chaos (restart API mid-conversation; no loss, no duplicates shown).

---

## 16. FORBIDDEN LIST (violating any of these is a defect)

1. Storing plaintext passwords, plaintext TOTP secrets, private keys, or message plaintext on the server.
2. Logging tokens, passwords, ciphertext, keys, or message content.
3. Writing your own encryption, hashing, key derivation, or ratchet.
4. Using `localStorage`/`sessionStorage`/`AsyncStorage` for keys or refresh tokens.
5. Putting message text, sender names, or conversation ids in push payloads.
6. Offset pagination on feeds or messages.
7. String-concatenated SQL.
8. Trusting client-sent user ids; always derive the user from the verified token.
9. Returning `403` for objects whose existence must stay hidden (use `404`).
10. Wildcard CORS with credentials; disabling TLS verification; `dangerouslySetInnerHTML`.
11. Any admin endpoint that returns private message ciphertext or content.
12. Shipping with `NOVA_CRYPTO_ENGINE=dev-static-ecdh` in production.
13. Silently resetting a device's cryptographic identity or hiding a key change from the user.
14. Adding analytics SDKs, ad SDKs, or third-party tracking.
15. Marking a task done without its verification passing.
16. Inventing endpoints, tables, or fields not in this spec (propose them in `docs/DECISIONS.md` and ask).

---

## 17. LAUNCH CHECKLIST (P13 exit criteria)

- [ ] `SignalEngine` (audited) in place; dev engine blocked in production by CI and runtime guard.
- [ ] Independent cryptographic review and penetration test completed; findings fixed or accepted by the human.
- [ ] All T-001…T-024 tests pass in CI.
- [ ] OWASP API Top 10 review done, with special attention to BOLA (T-014) and broken authentication.
- [ ] Rate limits, CSP, HSTS, and security headers verified in staging.
- [ ] Backups automated and a **restore drill** performed.
- [ ] Secrets in a secrets manager; no secrets in repo or images; dependency/image scans clean.
- [ ] Monitoring and alerts live (error rate, WS connection count, outbox lag, DB health).
- [ ] Privacy policy, terms, data export, and account deletion working.
- [ ] Web trust-model disclosure written (browser E2EE trust assumptions differ from native apps).
- [ ] Staged rollout plan (canary → gradual) and rollback procedure tested.

---

## 18. FINAL NOTES TO THE AGENT
- Build the **messaging core first**. Social features must never block or weaken it.
- When this document and a library's current docs disagree on an API detail, follow the library docs for syntax and this document for behavior.
- If you finish a phase early, do not start extra work. Update `docs/PROGRESS.md`, then continue with the next phase in order.
- End of specification.
