# Decisions

Architecture decision records for Nova. The locked baseline decisions live in
`NOVA_BUILD_SPEC.md` Section 2 (D1–D12). Entries here record decisions taken during the build,
including any spec clarification approved by the human.

<!-- New entries: ## ADR-00N — Title (P<phase>-T<task>) -->

## ADR-001 — MinIO images come from quay.io (P0-T2, approved by human)

**Context.** Section 4.3 names the image `minio/minio`. In November 2026 the official
`minio/minio` and `minio/mc` repositories no longer exist on Docker Hub (HTTP 404).

**Decision.** Use `quay.io/minio/minio` and `quay.io/minio/mc` — the same official MinIO
software, published from MinIO's own registry. Image tags are pinned in
`deploy/docker-compose.yml`.

## ADR-002 — BOLA / T-014 suite lives with the endpoint phases (approved by human)

**Context.** Section 9.3 says the object-authorization matrix is "tested in P15", but Section
14 ends at P13 and defines no P15.

**Decision.** Write the BOLA tests (test ID `T-014`) alongside the endpoints as each phase
builds them: P2 (users/sessions), P4 (conversations/messages/receipts), P8 (social),
P9 (groups), P11 (admin/reports). No new phase is added.

## ADR-003 — MinIO images come from the pgsty mirror (P0-T2, approved by human)

**Context.** ADR-001 selected `quay.io/minio/minio` and `quay.io/minio/mc`. On
2026-11-13 the Quay registry denied anonymous pulls for both repositories
(`401 Requires authentication`), and the Docker Hub `minio/*` repositories remain
deleted (`404`). A replacement was therefore required for the dev stack.

**Decision.** Use the pgsty mirror of the upstream MinIO release, which serves
anonymous, digest-addressable manifests for both the server and the client:

- server: `pgsty/minio:RELEASE.2026-08-04T00-00-00Z`
- client (bucket init only): `pgsty/mc:RELEASE.2026-11-12T00-00-00Z`

Both tags are pinned in `deploy/docker-compose.yml`, and ADR-001 is superseded.
The pgsty registry is a third-party mirror; its contents have not been
independently verified against upstream signed artifacts, so no claim is made
about the images being unmodified upstream binaries. This substitution is
development-only; production object storage is revisited in P13.

## ADR-004 — iOS simulator verification deferred on Windows (P6-T1, approved by human)

**Context.** Section 14 / P6-T1 verifies with "app boots on iOS sim and Android emu".
This build environment is Windows: `xcrun`/Xcode and the iOS Simulator are unavailable,
so the iOS half of that command cannot be executed here. Android tooling was installed
and the Android emulator boot was verified instead.

**Decision.** Record the iOS-simulator boot as a documented verification gap and accept
Android emulator boot plus the shared mobile Jest/typecheck/lint gates as sufficient
to complete P6-T1 in this environment. The iOS boot check must be run on a macOS host
with Xcode before the P6 DoD (web ↔ iOS ↔ Android messaging) can be claimed complete.

## ADR-005 — Durable `security_events` table (P11-T5, approved by human)

**Context.** Section 8.11 requires `GET /admin/security/events` to report failed
logins, rate-limit hits, and device-registration spikes "from Redis counters +
DB", but defines no durable security-event schema. Section 9.4 already requires
fixed-window Redis counters for the underlying limits.

**Decision.** Keep the existing rate-limit buckets and add a `security_events`
table (migration `0007`) for non-secret durable rows: event kind, IP, hashed
identifier, optional user ID, scope, small JSON detail, and timestamp. Redis
adds parallel fixed one-hour counters for global and scoped failed logins,
rate-limit hits, and device registrations. Raw identifiers, passwords, tokens,
private message content, and device IDs are never stored or returned. The admin
endpoint returns durable rows plus live counters and is guarded by the
`security` role set.

## ADR-006 — Admin console session and role mapping (P11-T6)

**Context.** Section 12.4 requires `apps/admin` to run on its own origin, use its own
`/login` → TOTP flow, share no cookies with `apps/web`, and show only role-appropriate
navigation while the backend remains the authority. Section 8.11 defines explicit,
non-hierarchical role sets rather than a single permission ladder.

**Decision.** The admin console keeps its 10-minute admin bearer token in React
memory and sends it only as an `Authorization` header with `credentials: 'omit'`;
it sets no cookies. Client-side navigation is filtered with the same explicit
role sets as the API (`support/operations`, `moderator/trust_safety`, `security`,
`admin`, `super_admin`), and each role lands on its first authorized screen.
The UI gate is only a convenience: every admin route still passes through
`RequireAdmin` → audit → `RequireRole` on the server. Report-detail message
evidence is rendered exactly as reporter-submitted text, with the mandated
privacy note and no server-side message lookup.

## ADR-007 — Admin privacy proof is a route-table and schema allowlist (P11-T7)

**Context.** Section 14 requires a test proving no admin endpoint exposes
envelopes or ciphertext. A string search alone cannot prove the absence of an
unregistered route, and an OpenAPI-only scan cannot catch a handler that was
mounted but undocumented. Section 12.4 intentionally displays TOTP setup
secrets, reporter-submitted message evidence, and public post/comment bodies, so
a blanket ban on words like `secret`, `conversation_id`, `excerpt`, or `body`
would reject required behavior.

**Decision.** `TestAdminRoutesAndSchemasNeverExposePrivateMessageData` compares
the live `chi.Walk` route table with an exact 17-route/method allowlist and with
the `/v1/admin/**` OpenAPI operations. Every 2xx admin JSON response schema is
walked recursively: concrete objects must set `additionalProperties: false`,
free-form objects must document that they are non-secret, and property names
must not contain E2EE-only fields (`ciphertext`, `envelope`, `plaintext`,
`private_key`, `body_json`, `recipient_device_id`, `sender_device_id`). The
intentional TOTP setup `secret`, reporter evidence fields, and public `body`
remain explicit exceptions. This proves both that no hidden admin route exists
and that no documented response can return private message content.

## ADR-008 — Production Signal engine is blocked on platform support and AGPL acceptance (P12-T1, human decision recorded)

**Context.** NOVA_BUILD_SPEC.md Section 11.4 requires an audited Signal-protocol
implementation with PQXDH, Double Ratchet, and Sesame-style multi-device
handling. Before selecting it, the agent must verify current maintenance status,
license compatibility, and React Native and browser/WASM support from the
library's official repository, write this ADR, and stop for human approval if no
audited implementation supports a target platform. Nova targets a browser web
app and an Expo/React Native mobile app.

**Findings (verified 2026-11-28).**

- **Maintenance.** The official `signalapp/libsignal` README says the library is
  used by Signal's Android, iOS, and Desktop clients and server. The npm package
  `@signalapp/libsignal-client` is at `0.108.7` with Signal maintainers and
  GitHub Actions publishing builds; the repository `LICENSE` carries copyright
  `2020-2026 Signal Messenger, LLC`. The README also says use outside Signal is
  unsupported and the Java, Swift, TypeScript, and bridge APIs may change
  without notice.
- **License.** `LICENSE` and npm metadata both state AGPL-3.0-only. This is
  strong network copyleft and requires explicit human legal/product acceptance;
  compatibility with Nova's intended distribution cannot be assumed.
- **Platform support.** Official artifacts are Java/Android (`libsignal-android`
  AAR plus `libsignal-client`), Swift/iOS, and Node TypeScript. The Node package
  ships native binaries only for Windows, macOS, and Debian-flavored Linux. The
  official README documents no browser or WASM build. In official issue #598 a
  Signal maintainer states that modern libsignal-client "does not support" web
  applications and that Signal does not currently support any library for web
  use; the old `libsignal-protocol-javascript` is unmaintained. Official issues
  #350 (WASM bridge) and #500 (React Native) are closed without an official
  browser/WASM or React Native target. Using the official Java/Swift bindings
  from React Native would require a custom native bridge; community wrappers
  and TypeScript ports are outside official support and were not shown to be
  audited or PQXDH-capable.
- **Audit evidence.** Signal's official specifications document formal analysis
  of PQXDH and Sesame. The reviewed official repository and package metadata do
  not publish a third-party implementation audit report, so upstream usage and
  protocol analysis alone are not treated as an implementation audit.

**Human decision (2026-11-28).** Keep P12 blocked. Adopt no production
implementation; keep `DevStaticEcdhEngine` development-only and do not migrate
clients, add PQ prekey columns, or create a production crypto CI guard. This is
an explicitly accepted gap for the Section 17 launch checklist. P12-T1 remains
unchecked because no audited implementation was selected or adopted. The
alternative path considered was official libsignal native bindings for mobile
with a custom React Native bridge and web explicitly marked "limited trust, no
E2EE guarantees", but the human did not approve that trade-off.

**Addendum (2026-12-23, P12-T3 guard only / Option B).** Human decision selected Option B: implement a CI/guardrail (P12-T3) that fails when production config/manifest/build paths select `NOVA_CRYPTO_ENGINE=dev-static-ecdh` or when the dev engine is referenced as production-safe outside allowed dev/test paths. This is defense-in-depth alongside the existing runtime rejection in `apps/api/internal/config/config.go`. It does **not** approve or adopt a production Signal/PQ engine, does **not** add migrations/client protocol changes, and does **not** make v1 production E2EE claims. P12-T1/T2/T4/T5 remain deferred/blocked pending explicit human selection/approval of an audited engine.

**Sources.** `https://github.com/signalapp/libsignal` (README and LICENSE),
`https://registry.npmjs.org/@signalapp/libsignal-client/latest`,
`https://github.com/signalapp/libsignal/issues/598`,
`https://github.com/signalapp/libsignal/issues/350`,
`https://github.com/signalapp/libsignal/issues/500`,
`https://signal.org/docs/specifications/pqxdh/`, and
`https://signal.org/docs/specifications/sesame/`.
