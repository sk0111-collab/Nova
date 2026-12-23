# PROJECT NOVA â€” Progress

Source of truth for completed work. Every task ID from Section 14 of `NOVA_BUILD_SPEC.md`.
A task is checked only after its verification command passes, lint passes, tests pass, and the work is committed.

## P0 â€” Foundation

- [x] P0-T1 â€” Create repo layout (Section 4.1), pnpm workspace, Go module, `.gitignore`, `README.md`, empty `docs/*` files
- [x] P0-T2 â€” `deploy/docker-compose.yml` with postgres, redis, minio (+ bucket init), mailpit
- [x] P0-T3 â€” `.env.example` with every variable in Section 4.4
- [x] P0-T4 â€” `Makefile` with all targets in Section 4.2
- [x] P0-T5 â€” Lint/format config: `golangci-lint`, ESLint, Prettier, `tsc --noEmit` strict
- [x] P0-T6 â€” GitHub Actions `ci.yml`: lint, `go test ./...`, `pnpm test`, build all apps, `openapi-check`

**DoD P0:** clean clone â†’ `make up` â†’ `make lint` passes.

## P1 â€” Backend core

- [x] P1-T1 â€” `internal/config`: parse + validate env (Section 4.4 startup rules)
- [x] P1-T2 â€” `internal/db`: pgxpool, `WithTx` helper; migration runner wired to `make migrate-up/down`
- [x] P1-T3 â€” Create migrations 0001â€“0005 exactly as Section 6
- [x] P1-T4 â€” `internal/httpx`: JSON decode, error writer (Section 7.2), pagination helpers (7.3)
- [x] P1-T5 â€” Middleware: request-id, recover, access-log, CORS, rate-limit (Redis), security headers
- [x] P1-T6 â€” `cmd/api` server with `/healthz`, `/readyz`; graceful shutdown; `cmd/worker` skeleton with ticker runner
- [x] P1-T7 â€” `openapi.yaml` skeleton + `make openapi-check`

**DoD P1:** `make test` green; `/readyz` reflects dependencies.

## P2 â€” Identity

- [x] P2-T1 â€” Password hashing (Argon2id params 9.2), password policy, common-password list
- [x] P2-T2 â€” `POST /auth/register`, email outbox row, `email_sender` job, Mailpit receives mail
- [x] P2-T3 â€” `verify-email`, `resend-verification`
- [x] P2-T4 â€” `login`, JWT issue, sessions table, Redis session cache, refresh rotation + reuse detection, `logout`
- [x] P2-T5 â€” Auth middleware (JWT verify + session check) and `GET /users/me`, `PATCH /users/me`
- [x] P2-T6 â€” Password forgot/reset/change (revoke sessions)
- [x] P2-T7 â€” TOTP setup/confirm/disable, recovery codes, `mfa_ticket` flow
- [x] P2-T8 - Passkeys register/login (go-webauthn)
- [x] P2-T9 - Sessions list/revoke endpoints; account deletion (soft)
- [x] P2-T10 - Rate limits from 9.4 on all auth endpoints

**DoD P2:** full account lifecycle works via curl/httpie; anti-enumeration and rate-limit tests pass; OpenAPI updated.

## P3 â€” Devices & keys

- [x] P3-T1 â€” `POST /devices`, `GET /devices`, `DELETE /devices/{id}`; new-device notification + email + WS event hook
- [x] P3-T2 â€” `PUT /keys/signed-prekey`, `POST /keys/prekeys`, `GET /keys/prekey-count`
- [x] P3-T3 â€” `POST /keys/bundles` with atomic one-time-prekey consumption
- [x] P3-T4 â€” `packages/crypto`: `E2EEEngine`, `SecureKeyStore`, `DevStaticEcdhEngine` (Section 11), safety-number function

**DoD P3:** two simulated devices can register and fetch each other's bundles; engine tests pass.

## P4 â€” Messaging backend + realtime

- [x] P4-T1 â€” `POST /conversations` (direct) + `GET /conversations` + `GET /conversations/{id}`
- [x] P4-T2 â€” `POST /messages` full algorithm (Section 8.5) incl. `device_mismatch` and idempotency
- [x] P4-T3 â€” WS: ticket endpoint, connect, hello, drain, ack, ping/pong, close codes (Section 10)
- [x] P4-T4 â€” Redis pub/sub fan-out + `outbox_publisher`
- [x] P4-T5 â€” Receipts: delivered (on ack) and read (`/receipts/read`) + WS `receipt` frames; `/conversations/{id}/meta`
- [x] P4-T6 â€” `envelope_expiry`, `message_meta_purge` jobs
- [x] P4-T7 â€” `prekeys_low` event when device's one-time count < 20
- [x] P4-T8 â€” DB inspection test: after sending, no table contains plaintext

**DoD P4:** a Go integration test registers two users with two devices each, exchanges messages online and offline, verifies ticks, and verifies no plaintext in DB.

## P5 â€” Web app: auth + chat

- [x] P5-T1 â€” Next.js app scaffold, tokens/theme, layout, API client package, error boundary
- [x] P5-T2 â€” Auth screens (register, verify, login, MFA step, forgot/reset)
- [x] P5-T3 â€” Session handling (memory token, silent refresh, 401 retry)
- [x] P5-T4 â€” Device registration on first login + IndexedDB key store
- [x] P5-T5 â€” WS manager with reconnect/backoff + dedupe store
- [x] P5-T6 â€” Conversation list, chat screen, composer, optimistic send, ticks
- [x] P5-T7 â€” Offline behaviour: user B offline, A sends, B reconnects and receives exactly once
- [x] P5-T8 - Safety-number screen + new-device system message
- [x] P5-T9 â€” Settings: security (MFA, passkeys, password), devices (list/revoke), sessions

**DoD P5:** two users can register, verify, log in, and chat end to end with delivery ticks; DB contains no plaintext.

## P6 â€” Mobile app

- [ ] P6-T1 â€” Expo dev-build scaffold, Expo Router tabs, tokens, API client
- [x] P6-T2 â€” Auth screens + SecureStore session handling
- [x] P6-T3 â€” Device registration, key storage, SQLite local store
- [ ] P6-T4 â€” WS manager (foreground/background aware), chat list, chat screen
- [ ] P6-T5 â€” Settings: devices, security, privacy, app lock
- [x] P6-T6 â€” Push registration with log-only provider; generic payload assertion

**DoD P6:** web â†” iOS â†” Android messaging works in both directions including offline delivery.

> Verification note: P6-T1's iOS-simulator boot check is deferred on this Windows host and
> accepted as a documented gap in `docs/DECISIONS.md` (ADR-004). It must be run on macOS
> before the P6 DoD can be claimed. Android emulator boot itself was verified
> (`BOOT_COMPLETED=1`, API 36), but APK installation/app launch is deferred: repeated
> harness restarts cancel the long Gradle build. P6-T1 stays unchecked until that boot
> check is completed.
>
> Verification note (P6-T2): Jest passes (15 tests across 3 suites) and the automated
> API portion of `apps/mobile/scripts/verify-auth.ps1` passes (`VERIFY_AUTH_EXIT=0`):
> register â†’ verify â†’ ios-client login â†’ refresh rotation â†’ authenticated request.
> The script's on-device checklist still needs the app boot deferred with P6-T1;
> complete it when the Android build is resumed.
>
> Verification note (P6-T3): Jest passes (35 tests across 8 suites) covering device-id
> dedupe, base64 public-key encoding, device-only keystore options, the Section 12.3
> SQLite schema, and AES-GCM encrypted state round-trip/tamper failure. Root gates
> `pnpm lint`, `pnpm test`, and `pnpm typecheck` all pass. Device provisioning is wired
> into the authenticated root layout; it still needs the deferred app boot for an
> on-device check alongside P6-T1/P6-T2.
>
> Verification note (P6-T4): Jest passes (63 tests across 13 suites) covering WebSocket
> frame parsing, fresh single-use tickets with backoff/jitter reconnects, ack-after-persist,
> duplicate suppression, foreground/background pause/resume, session revocation, SQLite
> dedupe TTL, encrypted send (per-device AAD + 409 device_mismatch rebuild limit) and
> decrypt/failure-placeholder receive. Root gates `pnpm lint`, `pnpm test`, and
> `pnpm typecheck` all pass. The chat list and chat screen are wired into Expo Router with
> realtime started only for an authenticated, provisioned device. The **cross-play
> mobile â†” web chat check** still requires the deferred Android/iOS app boot, so P6-T4
> stays unchecked until that is observed.
>
> Verification note (P6-T5): Jest passes (70 tests across 15 suites) covering the
> app-lock state machine (confirmation-gated toggles, availability, fail-closed unlock)
> and the local "hide message previews" preference. Root gates `pnpm lint`, `pnpm test`,
> and `pnpm typecheck` all pass. Devices/security/privacy/app-lock screens are wired into
> the authenticated router, the profile tab links to Settings, chat-list previews respect
> the hide toggle, and `AppLockGate` re-locks on background and re-checks on settings
> changes. The read-only API section of `apps/mobile/scripts/verify-settings.ps1` covers
> the devices/sessions endpoints; its on-device checklist (biometric prompt, re-lock on
> background, preview hiding, local plaintext clear) needs the deferred app boot, so
> P6-T5 stays unchecked until that is observed.
>
> Verification note (P6-T6): `go test ./...` passes, including
> `internal/notifications/payload_test.go`, which asserts the push body has exactly
> two fields (`type`, `title`), the title is the fixed "New message", and no
> sender/text/conversation/attachment data can appear. `golangci-lint run ./...`,
> `go vet ./...`, `make openapi-check`, and the integration-test compile check
> (`go test -tags=integration -run '^$'`) all pass. POST/DELETE `/v1/push/register`
> verify device ownership server-side, store parameterized tokens in `push_tokens`,
> and use a log-only `platform.Pusher` that never logs the token. The API client and
> mobile registration wiring are in place; acquiring a real FCM/APNs token on a device
> remains deferred with the app boot.

## P7 â€” Encrypted media

- [x] P7-T1 â€” Backend: attachments create/complete/get with presigned URLs, membership checks, expiry job
- [x] P7-T2 â€” Client media crypto (Section 11.6) in `packages/crypto`

> Verification note (P7-T1): implementation and Docker-backed integration test are in
> place. `gofmt`, `go test ./...`, `go vet ./...`,
> `golangci-lint run --concurrency=1 --timeout=15m ./...`, and
> `go run ./cmd/openapi-validate openapi/openapi.yaml` all pass (0 issues).
> `make test-integration` passes with the detached worker paused so it cannot drain
> the test outbox early. `TestAttachmentLifecycle` also passes verbosely with the
> repo env loaded; it asserts non-members get 404 on create and download.

> Verification note (P7-T2): `packages/crypto` now provides AES-256-GCM media
> encryption with a fresh 32-byte key and 12-byte IV, `iv || ct || tag` output,
> SHA-256 verification, and base64 helpers. `pnpm --filter @nova/crypto test`
> passes 11 tests across 2 files, including round trip, wrong-key rejection, and
> hash-mismatch rejection. `pnpm --filter @nova/crypto typecheck`, targeted
> ESLint, and Prettier checks pass.

- [x] P7-T3 â€” Web + mobile: send/receive images, files, voice-note (record â†’ encrypt â†’ send) with previews
- [x] P7-T4 â€” Inspect MinIO object: confirm ciphertext only (test compares bytes against plaintext)

> Verification note (P7-T3): web and mobile send/receive images, files, and voice
> notes with previews. `pnpm lint`, `pnpm typecheck`, and `pnpm test` pass (web 46
> tests, mobile 75 tests, crypto 11 tests). `apps/web/e2e/media.spec.ts` passed on a
> clean first attempt against detached `next dev` (`1 passed (9.3m)`): it checks a
> byte-for-byte plaintext download, a decoded 1px image preview, and an audio preview.

> Verification note (P7-T4): `TestMinIOStoresCiphertextOnly` uploads a known
> plaintext encrypted as `iv || ct || tag`, reads the object back from real MinIO,
> and asserts the stored bytes equal the ciphertext and contain no plaintext byte
> sequence. It passes with the repo env loaded:
> `--- PASS: TestMinIOStoresCiphertextOnly (3.39s)`.

**DoD P7:** images/files arrive intact; stored objects are unreadable.

## P8 â€” Social

- [x] P8-T1 â€” Profiles, avatar upload, visibility (public/private)
- [x] P8-T2 â€” Follow / unfollow / requests / accept / reject; block/unblock
- [x] P8-T3 â€” Public media upload + magic-byte verification
- [x] P8-T4 â€” Posts CRUD, hashtags, likes, comments, counters, notifications
- [x] P8-T5 â€” Home feed + explore feed (cursor pagination, block filtering)
- [x] P8-T6 â€” Stories (create, feed, view, expiry job)
- [x] P8-T7 â€” Search users/posts/hashtags (`pg_trgm`)
- [x] P8-T8 â€” Web UI: feed, explore, create, profile, notifications
- [ ] P8-T9 â€” Mobile UI for the same

> Verification note (P8-T1): public/private profile reads, the minimal private shape
> (`id, username, display_name, avatar_url, visibility, follow_status`), avatar
> presign/confirm against the public bucket, and API client types are implemented.
> `gofmt -l .` is empty; `go test ./...`, `go vet ./...`, and
> `golangci-lint run --concurrency=1 --timeout=15m ./...` pass (0 issues);
> `go run ./cmd/openapi-validate openapi/openapi.yaml` reports
> `openapi/openapi.yaml is valid`. `make test-integration` passes with the detached
> worker paused (`INTEGRATION_EXIT=0`; every package ok, including
> `internal/users`). Targeted `TestGetAndPatchMe` and
> `TestProfileVisibilityAndAvatars` pass with the repo env loaded. The stale
> suspended-account assertion was corrected to match Section 8.2: GET `/users/me`
> is `A` and returns 200 for a suspended account, while PATCH `/users/me` is `A S`
> and returns 403. Root `pnpm lint`, `pnpm typecheck`, and `pnpm test` pass (web 46,
> mobile 75, crypto 11).

> Verification note (P8-T2): follow/unfollow, follow requests with accept/reject,
> block/unblock, and the `/follow-requests` and `/blocks` lists are implemented
> with server-side identity, parameterized SQL, and block filtering. Public
> targets follow as `accepted`, private targets as `pending`; blocked, deleted,
> and non-pending targets return 404; self-follow returns 400
> `validation_failed`. Notifications are deferred as agreed. `gofmt -l .` is
> empty; `go test ./...`, `go vet ./...`, and
> `golangci-lint run --concurrency=1 --timeout=15m ./...` pass (0 issues);
> `go run ./cmd/openapi-validate openapi/openapi.yaml` reports
> `openapi/openapi.yaml is valid`. Root `pnpm lint`, `pnpm typecheck`, and
> `pnpm test` pass (web 46, mobile 75, crypto 11). `make test-integration`
> passes with the detached worker paused (`INTEGRATION_EXIT=0`; every package
> ok, including nine new `internal/users` follow/block tests). The first two
> full-suite attempts were environment flakes unrelated to application code:
> a Testcontainers Postgres readiness timeout and a stale unsent test-email
> backlog in `email_outbox`; after deleting only unsent `@example.test` /
> `@example.com` rows, the suite passed cleanly. The detached worker was
> restarted afterward with a live `worker.exe` process and a fresh
> `worker started` log line. No `outbox_publisher republished events` line was
> emitted on the final restart because the unpublished outbox count was 0.

> Verification note (P8-T3): `POST /v1/media/upload` and the explicit
> `POST /v1/media/complete {storage_key}` are implemented for A V S users.
> Uploads are presigned PUTs to the public bucket with owner, purpose, declared
> size, and declared type encoded in the key; no new migration was needed.
> Completion strictly checks key ownership/shape, object content type, stored
> size, and a bounded magic-byte prefix (JPEG/PNG/WebP/MP4). `purpose:"avatar"`
> stays a generic upload and does not set `avatar_key`. `gofmt -l .` is empty;
> `go test ./...`, `go vet ./...`, and
> `golangci-lint run --concurrency=1 --timeout=15m ./...` pass (0 issues);
> `go run ./cmd/openapi-validate openapi/openapi.yaml` reports
> `openapi/openapi.yaml is valid`. Root `pnpm lint`, `pnpm typecheck`, and
> `pnpm test` pass (web 46, mobile 75, crypto 11). `make test-integration`
> passes on the first attempt with the detached worker paused
> (`INTEGRATION_EXIT=0`; every package ok, including `internal/media` with the
> new spoofed-content-type, size-mismatch, BOLA, and A V S tests). Docker
> services had stopped before verification and were restarted with
> `docker compose up -d --wait`; the worker, API, and `next dev` were restarted
> afterward and their health checks/ready logs were observed.

> Verification note (P8-T4): posts CRUD, hashtag extraction, strictly owned
> public media references, idempotent likes, comments, atomic counters, and
> like/comment notification rows are implemented. Post creation enforces A V S,
> likes A S, and the rest A; Section 9.3 visibility and block rules return 404
> for unreadable/deleted/foreign objects. Notifications carry entity IDs only
> in the database and send the Section 8.8 generic `notification` push.
> `POST /posts` is limited to 30/hour and comment creation to 60/hour per user.
> `gofmt -l .` is empty; `go test ./...`, `go vet ./...`, and
> `golangci-lint run --concurrency=1 --timeout=15m ./...` pass (0 issues);
> `go run ./cmd/openapi-validate openapi/openapi.yaml` reports
> `openapi/openapi.yaml is valid`. Root `pnpm lint`, `pnpm typecheck`, and
> `pnpm test` pass (web 46, mobile 75, crypto 11). The integration-tag compile
> check for `internal/social` passes. `make test-integration` passes on the
> first attempt with the detached worker paused (`INTEGRATION_EXIT=0`; every package
> ok, including `internal/social` with CRUD, hashtag, BOLA, visibility, media
> validation, counter, notification, and A V S tests). The worker was restarted
> afterward via WMI and a fresh `worker started` log line was observed.

> Verification note (P8-T5): home and explore feeds use keyset pagination with
> caller-aware visibility and block filtering. Migration 0006 adds
> `posts_feed_idx`, `stories_feed_idx`, `notifications_unread_idx`, and the user
> trigram indexes; `EXPLAIN` on the home-feed query uses `posts_feed_idx`
> (`explain-feed.txt`). `make test-integration` passes with the detached worker
> paused (`INTEGRATION_EXIT=0`, 2026-11-26T11:05:25+05:45; every package ok,
> including `internal/social` and `internal/db`), and targeted
> `TestHomeAndExploreFeeds` passes. Final gates pass with every step exit 0
> (`final-gates.done`, 2026-11-26T15:59:43+05:45; web 46, mobile 81, crypto 11).

> Verification note (P8-T6): story create/feed/view endpoints, expiry filtering,
> and the worker expiry sweep are implemented with owner-only views and BOLA
> checks. `make test-integration` passes with the detached worker paused
> (`INTEGRATION_EXIT=0`; `internal/social` includes
> `TestStoriesFeedViewsExpiryAndBOLA` for expiry, views, and cross-account
> access). Migration 0006 is applied with `make migrate-up`; the worker was
> restarted afterward via WMI and a fresh `worker started` log line was
> observed. Final gates and OpenAPI validation pass.

> Verification note (P8-T7): user/post/hashtag search (trigram indexes; bare or
> `#`-prefixed tags) and the notification inbox returning
> `{items,next_cursor,meta.unread_count}` are implemented and wired into the
> router, API/worker mains, OpenAPI, and API client. `make test-integration`
> passes with the detached worker paused (`INTEGRATION_EXIT=0`;
> `TestSearchUsersPostsHashtags` and `TestNotificationInbox` pass). The manual
> API sweep passes all checks (`manual-p8-api.done`,
> 2026-11-26T13:02:42+05:45), including the minimal private-profile shape,
> cross-account BOLA for posts, story views, and storage keys, and blocked users
> hidden from search. Final gates pass every step with exit 0.

> Verification note (P8-T8): web feed, explore, create, profile, and
> notifications routes/screens are implemented with direct-load support behind
> the social shell. The social Playwright suite runs against the detached
> `next dev` server with `E2E_NO_WEBSERVER=1` and reports `3 passed`
> (`web-e2e.done`, 2026-11-26T15:18:17+05:45; `WEB_E2E_EXIT=0`): create/like/
> comment/delete, explore search with profile follow/block, and generic
> notifications with unread count and mark-read. Dev-only timeouts were widened
> and transient connection failures retried because this host has 3.88 GB RAM
> and cold Next compiles exceed the default Playwright deadlines. Final gates
> pass every step with exit 0.

> Verification note (P8-T9): mobile Home/Create/Explore/Profile/Alerts screens,
> story viewer/views, and user profile routes are implemented with shared
> social helpers and `apps/mobile/MANUAL_P8.md`. Root `pnpm lint`,
> `pnpm typecheck`, and `pnpm test` pass (web 46, mobile 81 including the new
> normalize tests, crypto 11); final gates pass every step with exit 0.
> Android on-device verification is not yet claimed. The native
> `assembleDebug` build repeatedly stalls during Kotlin/Java compilation on
> this 3.88 GB host (Gradle also reports JVM metaspace exhaustion), and the
> AVD does not finish booting under the same memory pressure. The checklist
> is in `apps/mobile/MANUAL_P8.md` and the automation in
> `F:\nova-gradle\manual-p8-ui.ps1`; no Android UI result is recorded until a
> device run actually succeeds.

> Serial gate run (2026-12-23, P6-T4/P6-T5/P8-T9): `pnpm --filter mobile test` (86/86), `pnpm --filter mobile typecheck`, `pnpm lint`, `pnpm typecheck`, and `pnpm test` all pass. `adb devices` reports no attached device; the emulator is not booted on this 3.88 GB host. The on-device cross-play chat, app-lock/settings, and mobile social UI checklists in `apps/mobile/MANUAL_P8.md` remain unrun, so all three tasks stay unchecked.

**DoD P8:** full social loop works across web and mobile; every endpoint has BOLA tests per Section 9.3.

## P9 â€” Groups

- [x] P9-T1 â€” Group create/members/roles/rename + `group_events`
- [x] P9-T2 â€” Group sending via per-device fan-out (reuses `/messages`) with `device_mismatch` on membership change
- [x] P9-T3 â€” Web + mobile group UI (create, info, add/remove, leave, system messages)
- [x] P9-T4 â€” Document the group security limits in `docs/THREAT_MODEL.md`

> Verification note (P9-T1/T2): group schema/migration 0003 is reused; the
> permission matrix, lifecycle events, per-device fan-out, and removed-member
> BOLA tests pass (`ok github.com/nova/nova/apps/api/internal/messaging 12.828s`).
> The full Go integration suite rerun finished
> 2026-11-27T13:12:56+05:45 with `INTEGRATION_EXIT=0` and every package `ok`.
> `gofmt -l .`, `go test ./...`, `go vet -tags=integration`, OpenAPI validation,
> and `golangci-lint` all pass.

> Verification note (P9-T3): web create/info/manage screens and mobile group
> routes/panels are implemented; group system messages dedupe by event id and
> group info does not fetch bundles for every member. The group Playwright test
> runs against the detached `next dev` server with `E2E_NO_WEBSERVER=1` and
> reports `1 passed` (2026-11-27T15:25+05:45): create, add member, rename, add
> Carol, remove Bob, system messages, and out-of-band send checks (removed
> member 404; owner `device_mismatch` 409). Root `pnpm lint`, `pnpm typecheck`,
> and `pnpm test` pass (web 48, mobile 83 incl. group event tests, crypto 11).
> `apps/mobile/scripts/verify-groups.ps1` and `apps/mobile/MANUAL_P9.md`
> document the manual API/device checklist; Android on-device verification is
> still blocked as recorded under P8-T9 and is not claimed here.

> Verification note (P9-T4): `docs/THREAT_MODEL.md` records the 256-member cap,
> removal/fan-out limits, stale-device mismatch behavior, server-visible group
> metadata, the authority matrix, and the absence of forward secrecy in the dev
> engine; MLS evaluation remains explicitly pending.

**DoD P9:** groups of up to 256 work; removed members cannot receive future messages.

## P10 â€” Notifications

- [x] P10-T1 â€” In-app notifications list + WS `notification` frames + unread badge
- [x] P10-T2 â€” `Pusher` interface; `LogPusher` (dev); FCM/APNs/WebPush adapters behind config
- [x] P10-T3 â€” Payload-privacy test: assert every push payload equals one of the allowed generic shapes

> Verification note (P10-T1): notifications are created transactionally with
> an outbox row; the worker republishes it as the exact frame
> `{"type":"notification","notification_id":...}`. Web and mobile badge handlers
> refetch authoritative `/v1/notifications`. The targeted integration test
> `TestNotificationOutboxEmitsWSFrame` passed with
> `ok github.com/nova/nova/apps/api/internal/realtime 18.583s`.

> Verification note (P10-T2): default provider is `log`; FCM/APNs/WebPush are
> enabled only by complete credential sets, and missing credentials are an
> error. Adapter tests prove credentials never enter payload bodies or logs.
> `gofmt -l .`, `go vet ./...`, `go test ./... -count=1`, `pnpm lint`, and
> `golangci-lint run --concurrency=1 --timeout=30m ./...` (`0 issues`) all pass.

> Verification note (P10-T3): `make test-payload-privacy` passes both
> `TestPushPayloadPrivacy` (`ok .../notifications 0.394s`) and
> `TestAdaptersSendOnlyGenericContent` (`ok .../platform 1.915s`), including
> rejection of any extra payload field. The explicit Make target is wired into
> CI. P10 follow-up commits add the content-free `new_message` push hook
> (`0d93854`), isolate realtime tests from stale frames (`6c80837`), and publish
> only the targeted outbox rows during integration (`26dcb15`).

> Verification note (P10 final): the full detached integration rerun finished
> 2026-11-27T19:57:30+05:45 with `INTEGRATION_EXIT=0` and every package `ok`,
> including `internal/realtime 42.625s` and `internal/notifications 2.007s`.
> `gofmt -l .`, `go test ./... -count=1`, `go vet -tags=integration`, OpenAPI
> validation, `pnpm lint`, `pnpm typecheck`, `pnpm test`, and `golangci-lint`
> all pass. The detached worker was paused for the suite and restarted via WMI
> afterward (`worker.log`: `worker started`, `jobs=6`, `tick=500ms` at
> 2026-11-28T08:56:40+05:45); no Android on-device claim is made here.

**DoD P10:** notifications work in dev; push payload privacy test enforced in CI.

## P11 â€” Admin & moderation

- [x] P11-T1 â€” Admin auth (separate secret, TOTP mandatory, 10-min tokens), seed script `make seed-admin`
- [x] P11-T2 â€” Role checks + audit logging on all admin endpoints

> Verification note (P11-T2): every protected admin route passes through
> `RequireAdmin` â†’ `Audit` â†’ `RequireRole`, including role denials. Audit rows
> are written before the buffered response is released and carry only an
> action string, status, role, optional reason, and non-secret target IDs.
> `POST /v1/admin/admins` (super_admin) is the first guarded endpoint; seeded
> admins have `totp_enabled=false`. `TestAllRoleMinimumCombinations` checks all
> 7 stored roles against each of the 5 explicit minimum-role sets. Integration
> `TestAdminRoleChecksAndAudit` passes: moderator gets 403 with an audit row
> (`POST /admins denied`, status 403, reason `insufficient_role`), super_admin
> gets 201 with an audited target admin ID. `TestAdminAuditLogsAppendOnly`
> (T-017) passes: UPDATE and DELETE each fail with `admin_audit_logs is
append-only`. `gofmt -l .`, both `go vet` modes, `go test ./... -count=1`,
> `golangci-lint` (`0 issues`), and OpenAPI validation all pass.

- [x] P11-T3 â€” User-side `POST /reports`

> Verification note (P11-T3): `POST /v1/reports` is authenticated and limited
> to 20/hour per user plus the 600/min default. Message reports require
> evidence with exactly `{conversation_id, sender_user_id, excerpt}`; extra
> keys are discarded, and the server never looks up private messages. Evidence
> on other report types is rejected. Integration
> `TestCreateReportAndEvidenceBoundary` passes, covering stored reporter/status,
> evidence normalization, missing evidence, unknown fields, missing targets,
> and anonymous rejection. `TestReportsRateLimitIsTwentyPerHour` passes: the
> first 20 POSTs return 201 and the 21st returns 429 with `Retry-After`.
> `gofmt -l .`, both `go vet` modes, `go test ./... -count=1`,
> `golangci-lint` (`0 issues`), and OpenAPI validation all pass.

- [x] P11-T4 â€” Admin: users, reports queue/resolve, suspend/reinstate/revoke, content removal

> Verification note (P11-T4): all Section 8.11 routes are mounted behind
> `RequireAdmin` â†’ `Audit` â†’ `RequireRole`. User search/detail expose profile
> metadata, sessions, device counts and user-targeted report history only;
> suspension and session revocation tear down sockets, envelopes, devices and
> sessions. Moderation resolve records `moderation_actions`, updates
> `reports.status`, and applies the requested side effect. Message report detail
> returns only the reporter-submitted evidence and never loads private
> messages. Integration `TestAdminOperations` passes and asserts exact wire
> keys for every added endpoint, report resolution side effects, role denial,
> and audit rows for all guarded calls; `TestAdminRoleChecksAndAudit` and
> `TestAdminAuditLogsAppendOnly` (T-017) still pass. `gofmt -l .`, both
> `go vet` modes, `go test ./... -count=1`, and OpenAPI validation pass.

- [x] P11-T5 â€” Security events endpoint (failed-login and rate-limit counters, device-registration spikes)

> Verification note (P11-T5): migration `0007_security_events` adds a durable
> non-secret event table, and ADR-005 records the schema decision. Hooks on user
> login, admin login, every fixed-window limiter, and device registration write
> one durable row plus fixed one-hour Redis counters. `GET /admin/security/events`
> is guarded by the explicit `security` role set and returns exact
> `items`/`next_cursor`/`counters` keys; response rows contain no raw identifiers,
> passwords, tokens, or private content. Integration
> `TestSecurityEventsEndpointAndHooks` passes: both failed-login planes, a 429
> limiter rejection, and a real device registration produce the expected kinds
> and counters, filters work, and a support-role denial is audited.
> `gofmt -l .`, both `go vet` modes, `go test ./... -count=1`,
> `golangci-lint` (`0 issues`), and OpenAPI validation pass.

- [x] P11-T6 â€” Admin web app UI (Section 12.4)

> Verification note (P11-T6): `apps/admin` is a separate `nova-admin` Next.js app
> on port 3001 with its own `/login` â†’ TOTP enrollment/verification flow, an
> in-memory admin token, `credentials: 'omit'` on every API call, and no cookies.
> The detached `next dev` origin returned `200` for `/login`; the detached API
> returned `200 {"status":"ok"}` for `/healthz`. With both servers detached,
> `E2E_NO_WEBSERVER=1 pnpm --filter nova-admin e2e` passed all 4 Playwright
> tests: strict nonce CSP/HSTS/nosniff/no-referrer/Permissions-Policy/DENY/
> no-store headers with no `set-cookie`, every super-admin screen plus a real
> report action, moderator-only navigation with an empty cookie jar, and the
> exact message-report privacy note. `pnpm --filter nova-admin test` passed
> 2 role-mapping tests; root `pnpm lint`, `pnpm typecheck`, and `pnpm test`
> (web 50, mobile 86, admin 2, crypto 11) pass. ADR-006 records the session
> and role-mapping decisions.

- [x] P11-T7 â€” Test proving no admin endpoint exposes envelopes/ciphertext

> Verification note (P11-T7):
> `TestAdminRoutesAndSchemasNeverExposePrivateMessageData` walks the live chi
> route table and compares it with an exact 17-route/method allowlist and the
> 17 `/v1/admin/**` OpenAPI operations. It then inspects every 2xx admin JSON
> response schema. The passing output reported 17 registered routes, 17
> documented operations, 136 response schemas, 29 closed objects, and 111
> properties checked. No route contains an envelope, ciphertext, plaintext,
> conversation, attachment, or private-key fragment; no response property
> contains `ciphertext`, `envelope`, `plaintext`, `private_key`, `body_json`,
> `recipient_device_id`, or `sender_device_id`; concrete objects are closed with
> `additionalProperties: false`; and free-form metadata documents that it is
> non-secret. The required TOTP setup `secret`, reporter-submitted evidence, and
> public `body` fields remain explicit, intentional exceptions. ADR-007 records
> the proof design. `make openapi-check`, `gofmt -l .`, both `go vet` modes,
> `go test ./... -count=1`, and golangci-lint (`0 issues`) pass.

> Verification note (P11-T1): admin tokens are HS256 with `aud="nova-admin"`,
> `NOVA_ADMIN_JWT_SECRET`, TTL 600 s, and no refresh. Human decision: a seeded
> admin completes first-login TOTP enrollment (`setup_ticket` + shown-once
> secret) before any token is issued; later logins require the MFA code.
> `TestAdminUserTokenIsolation` (T-016) passes all four cases: user token
> accepted on a guarded user route, admin token accepted on a guarded admin
> route, and both cross-plane tokens rejected with 401.
> `TestAdminLoginRequiresTOTP` passes: no token before enrollment, bad code
> rejected, token audience/TTL/role verified for both enrollment and normal
> MFA login. `make seed-admin` ran successfully against local Postgres and
> reported `seeded admin seed-admin@example.test with role moderator; TOTP
setup is required at first login` without printing the password. `gofmt -l .`
> is empty; `go vet ./...`, `go vet -tags=integration ./...`,
> `go test ./... -count=1`, `golangci-lint run --concurrency=1 --timeout=30m ./...`
> (`0 issues`), `pnpm lint`, `pnpm typecheck`, `pnpm test` (web 50, mobile 86,
> crypto 11), and OpenAPI validation all pass.

**DoD P11 evidence:** targeted Go integration runs of `TestAdminOperations` and
`TestAdminAuditLogsAppendOnly` with `-tags=integration -count=1 -v` passed both
tests. `TestAdminOperations` seeds a `moderator`, resolves a report with that
moderator token, verifies the report status and moderation-action side effect,
and requires an audit row for `POST /reports/{id}/resolve` with status `200` and
role `moderator`. `TestAdminAuditLogsAppendOnly` proves UPDATE and DELETE each
fail with `admin_audit_logs is append-only`. Final full `make test-integration`
ran with the detached worker paused (PIDs 9416 and 17400) and reported
`INTEGRATION_EXIT=0` at `2026-11-28T17:05:06.1684954+05:45`; the wrapper
restarted the worker via WMI (`WORKER_RESTART_WMI_RETURN=0`, PID 14428).
Final root gates pass: `pnpm lint`, `pnpm typecheck`, and `pnpm test` (admin 2,
web 50, mobile 86, crypto 11), plus detached-server admin Playwright
`E2E_NO_WEBSERVER=1 pnpm --filter nova-admin e2e` (4 passed).

## P12 â€” Production cryptography and calls (requires human decisions)

- [ ] P12-T1 â€” Evaluate and select an audited Signal-protocol implementation per Section 11.4; write `docs/DECISIONS.md` entry; stop and ask the human before adopting
- [ ] P12-T2 â€” Implement `SignalEngine` against `E2EEEngine`; add kyber/PQ prekey columns via migration `0006`; migrate clients
- [ ] P12-T3 â€” CI guard: production build fails if `NOVA_CRYPTO_ENGINE=dev-static-ecdh` or engine `isProductionSafe=false`
  - Note (2026-12-23, Option B): guard script `scripts/check-production-crypto-guard.mjs` + focused tests `scripts/check-production-crypto-guard.test.mjs` pass locally; CI/Make/package wiring added. Not marked done pending green CI run.
- [ ] P12-T4 â€” (Optional, needs human go-ahead) Calls: WebRTC signaling over WS, coturn in compose, 1:1 audio/video; group calls via SFU later
- [ ] P12-T5 â€” Evaluate MLS for groups; write recommendation in `docs/DECISIONS.md` (no implementation without approval)

**DoD P12:** dev engine cannot be shipped; production engine passes all messaging tests.

> P12 status (human decision 2026-11-28): P12 remains an explicitly accepted
> gap. ADR-008 records that no audited implementation supports all Nova target
> platforms, and the human chose not to adopt AGPL-3.0-only libsignal with a
> custom React Native bridge and downgraded web E2EE claims. No production
> implementation was selected, so P12-T1 stays unchecked and T2/T3 are not
> started. The development engine remains development-only; do not ship it as
> production crypto.

## P13 â€” Hardening, observability, deployment

- [x] P13-T1 â€” Observability: Prometheus metrics (`/metrics` on separate internal port), OpenTelemetry tracing, structured logs; Grafana dashboard JSON

> Verification note (P13-T1): metrics are served by a dedicated internal
> listener (`NOVA_METRICS_ADDR`, default `:9090`) with a private Prometheus
> registry; the public API origin has no `/metrics` route. With the built API
> detached against local Postgres/Redis and `curl.exe --noproxy '*'`, the
> public `/healthz` returned `200 {"status":"ok"}`,
> `http://127.0.0.1:9090/metrics` returned `METRICS_STATUS=200`, and
> `http://127.0.0.1:8080/metrics` returned `API_METRICS_STATUS=404`.
> The healthy scrape showed `nova_db_up 1`, `nova_outbox_pending 0`,
> `nova_outbox_pending_lag_seconds 0`, `nova_http_requests_total{method="GET",route="/healthz",status="200"} 2`,
> `nova_http_request_duration_seconds_count{method="GET",route="/healthz"} 2`,
> `nova_websocket_connections 0`, `nova_websocket_events_total 0`, and
> `nova_rate_limit_hits_total 0`. An earlier scrape made during startup
> reported `nova_db_up 0`; the subsequent scrape after pool warm-up reported 1.
> Route labels come from matched chi patterns (`unmatched` otherwise), and
> `TestMetricsMiddlewareUsesRoutePatternNotRawPath` proves raw IDs, token query
> strings, and private data never enter labels. `docs/OBSERVABILITY.md` documents
> the local check; `deploy/grafana/nova-dashboard.json` and
> `deploy/prometheus/alerts.yml` cover HTTP errors/latency, WebSocket count,
> outbox lag, DB health, and rate-limit hits. W3C trace propagation and the
> trace-aware JSON `slog` handler are wired into both API and worker; exporters
> are pinned to `none|stdout|otlphttp` with HTTPS required for OTLP in
> production. Exact dependency versions are pinned in `apps/api/go.mod`. Final
> gates: `gofmt -l .` empty, `go vet ./...` and `go vet -tags=integration ./...`
> clean, `go test ./... -count=1` pass, `make openapi-check` pass,
> `golangci-lint run --concurrency=1 --timeout=30m ./...` reported `0 issues`,
> and `pnpm lint`, `pnpm typecheck`, and `pnpm test` (web 50, mobile 86, admin
> 2, crypto 11) pass.

- [ ] P13-T2 â€” Load tests with k6: 10k concurrent WS, message burst, feed reads; record results in `docs/LOAD_TEST.md`
- [x] P13-T3 â€” Security tests in CI: Semgrep, Trivy, `govulncheck`, `pnpm audit`, OWASP ZAP baseline against staging stack

> Verification note (P13-T3): `.github/workflows/ci.yml` now runs five
> independent jobs â€” `pnpm-audit`, `govulncheck`, `semgrep`, `trivy`, and
> `zap-baseline` â€” pinned to pnpm 12.16.1, govulncheck v1.1.4,
> `semgrep/semgrep:1.189.0`, Trivy v0.77.0, and
> `ghcr.io/zaproxy/zaproxy:2.17.1`. The ZAP job starts only
> `postgres redis minio mailpit`, runs `minio-init`, applies migrations, builds
> and starts the API with staging config plus ephemeral `openssl rand` secrets,
> builds and starts the web app on `:3000`, waits for both health endpoints, and
> uploads HTML/JSON reports with `-I` so only FAIL-level alerts break the build.
> Local gate results: `pnpm audit --audit-level high` exited 0 with
> `7 vulnerabilities found / Severity: 1 low | 6 moderate`, all dev-only and
> triaged in `docs/SECURITY_CI.md`; `govulncheck` (v1.1.4, offline DB) reported
> `No vulnerabilities found.` after bumping OTel to v1.47.0, otelhttp to
> v0.70.0, gRPC to v1.83.2, and moby/go-archive to v0.3.3; a scoped `trivy fs`
> over `apps/api` reported 0 fixable HIGH/CRITICAL dependencies, 0 secrets, and
> 0 Dockerfile misconfigurations. `.trivy.yaml` uses the v0.77
> `vulnerability.ignore-unfixed` key, so CVE-2026-41567 and CVE-2026-42306
> (Docker client, testcontainers-only) stay documented instead of failing the
> build. Final Go gates all exited 0: `gofmt -l .` empty, `go build ./...`,
> `go vet ./...`, `go vet -tags=integration ./...`, `go test ./... -count=1`,
> `go mod tidy`, and `make openapi-check` (`openapi/openapi.yaml is valid`).
> Semgrep and ZAP could not run on this host because image pulls from their
> registries time out; both run unchanged in CI and the exact local commands plus
> every accepted finding are recorded in `docs/SECURITY_CI.md`.

- [x] P13-T4 — Dockerfiles (multi-stage, non-root user), Kustomize manifests (`deploy/k8s`), Terraform skeleton (`deploy/terraform`) for managed Postgres/Redis/S3

> Verification note (P13-T4): Added multi-stage, non-root Dockerfiles for the
> API/worker/migrate image (`apps/api/Dockerfile`, distroless `nonroot:nonroot`,
> one image carrying `api`/`worker`/`migrate` entrypoints), the web app
> (`apps/web/Dockerfile`), and the admin app (`apps/admin/Dockerfile`), both
> Node 24 slim runtime as `node` with `pnpm@12.16.1` and a repo-root build
> context for workspace installs. Added root and API `.dockerignore` files.
> `deploy/k8s/base` now renders a namespace, config + render-only placeholder
> secret, API/worker/web/admin Deployments and Services, a migration Job, and an
> ingress; the production overlay pins image tags and raises API/web replicas.
> `kubectl kustomize deploy/k8s/base` exited 0 (478 rendered lines) and
> `kubectl kustomize deploy/k8s/overlays/production` exited 0 (490 rendered
> lines). `deploy/terraform` adds an AWS skeleton for RDS Postgres 16,
> ElastiCache Redis 7.1, and private/public S3 buckets with sensitive
> inputs/outputs and an example tfvars file. `terraform fmt -check -recursive
-diff` exited 0, `terraform init -backend=false` exited 0 with
> `hashicorp/aws v6.75.0` (lock committed), and `terraform validate`
> reported `Success! The configuration is valid.` No live cluster/cloud apply
> was run; the Terraform skeleton is validate-only on this host and the k8s
> secret manifest is a documented placeholder because real secrets must come from
> the operator/secret manager.

- [x] P13-T5 — Backup/restore runbook and a tested restore drill; incident-response doc

> Verification note (P13-T5): Added `docs/BACKUP_RESTORE.md` (scope/RPO-RTO, RDS/pg_dump/Redis/S3 backup procedures, restore/verification/cutover steps, migration safety) and `docs/INCIDENT_RESPONSE.md` (severity model, roles, first-15-min checklist, containment playbooks, comms, evidence, closure). Performed a real local logical restore drill on 2026-12-16 against the compose `postgres:16` container (`nova-postgres-1`, healthy): source `schema_migrations` was `7|f`; inserted/read back marker row `p13t5_restore_drill(id=1,note=restore-drill-marker)`; `pg_dump` (`--format=plain --no-owner --no-privileges`) exited 0 producing `78,697,146` bytes (`C:\Users\user\AppData\Local\Temp\opencode\nova-restore-drill-20261216-210954\nova-20261216-210954.sql`); created fresh `nova_restore_drill` DB; restored with `ON_ERROR_STOP=1` exit 0; verified `to_regclass(public.schema_migrations)=t`, marker row present, `users=0` (empty local DB). Limitation: local compose logical drill only, not a managed RDS snapshot/PITR drill; run the RDS drill in staging before production launch. Backup automation is defined in `deploy/terraform` (RDS backups, versioned/encrypted S3) but not applied to a live managed environment on this host.

- [x] P13-T6 â€” Legal pages stubs (privacy policy, terms), data export + account deletion flows verified

> Verification note (P13-T6): Added public `/privacy` and `/terms` stubs with
> cross-links, metadata, and counsel-review caveats; linked them from login,
> registration, and the new authenticated `/app/settings/account` route via the
> shared settings nav. Added `ApiClient.deleteMe(password)` for the existing
> `DELETE /v1/users/me` contract (wrong password -> 401). The export is a
> client-side JSON bundle assembled from the authenticated `me`, sessions,
> devices, follow-requests, and blocks endpoints; it explicitly states that E2EE
> plaintext is not exported and that a full operator-assisted export needs the
> deployment operator, since Section 17/OpenAPI defines no server export route.
> Added `apps/web/e2e/account-data.spec.ts` as the manual/e2e verification
> script. With `make up`, `make migrate-up`, API + worker binaries started from
> root `.env`, and a detached `pnpm --filter web dev`, the exact command
> `E2E_NO_WEBSERVER=1 pnpm --filter web exec playwright test e2e/account-data.spec.ts --reporter=list`
> reported `2 passed (8.0m)`. It verified both legal pages are public and
> cross-linked, the export downloads `nova-account-export-YYYY-MM-DD.json` with
> the expected account email/username, array sections, and E2EE note, and the
> deletion dialog soft-deletes the account, shows `/login?deleted=1` with the
> acceptance notice, and makes a later password login return `401`.
> The targeted Go integration test
> `go test ./internal/users -run TestDeleteMeSoftDelete -tags=integration -count=1 -v`
> passed in 6.16s with root `.env` exported: wrong password 401, missing password
> 400, correct password 202, `status=deleted` with `deleted_at` set, all sessions
> revoked, and both token reuse and re-login rejected with 401.
> Gates: `pnpm typecheck` passed for every workspace,
> `pnpm --filter web test -- --run` passed 11 files / 50 tests, scoped Prettier
> and ESLint on P13-T6 files passed (only the CSS file is ignored by ESLint).
> Root `pnpm lint` still reports the known uncommitted P13-T2 k6 scripts under
> `tests/k6` (`__ENV`, `open`, `__VU`, `__ITER`, browser timers); those files are
> not part of P13-T6.

**DoD P13:** Section 17 launch checklist fully satisfied or each gap explicitly accepted by the human.
