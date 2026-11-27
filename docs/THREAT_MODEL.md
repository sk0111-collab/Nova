# Threat model

Living document. Group-encryption limits are documented in P9-T4; production crypto review in P12.

## Assets

- Private message plaintext and attachment plaintext (client-only).
- Long-term identity private keys and session state (client-only).
- Passwords, TOTP secrets, refresh tokens, and session identifiers (server, protected at rest
  or hashed).
- Social content according to the author's visibility setting.

## Trust boundaries

- Clients are trusted with plaintext; the server is not. The server stores public keys and
  opaque ciphertext envelopes only.
- Admin users are trusted for moderation of public content and user metadata only. No admin
  endpoint returns private message content or ciphertext.
- The development crypto engine (`DevStaticEcdhEngine`, P3–P11) is **not** production safe: it
  has no forward secrecy and no post-compromise security.

## Group security limits (P9)

- **Membership and fan-out.** Version 1 groups are limited to 256 active members
  (decision D10). Sending reuses `POST /v1/messages` and produces one opaque
  envelope per active device of every active member except the sender's current
  device. The server checks active membership and active device ownership before
  inserting envelopes, outbox rows, and receipts in the same transaction.
- **Removal.** A removed member's user id and devices are no longer part of the
  expected recipient set. Their send attempts receive 404, and no future envelope,
  outbox event, or receipt is created for them. Previously delivered ciphertext
  and any local plaintext already decrypted on their device cannot be revoked;
  there is no remote wipe.
- **Stale device lists.** Clients that do not rebuild on `device_mismatch` (HTTP
  409 with sorted `missing_devices` / `extra_devices`) cannot send. The mismatch
  is deliberately content-free and exists to prevent silent delivery to a device
  that is no longer in the group.
- **Metadata visibility.** Group names, member lists, roles, and system-event
  history are server-visible metadata, not E2EE payloads. `group_events` entries
  contain actor/target ids and display names only, never message content.
  `group_added` notifications use the generic notification shape (Section 8.8).
- **Authority.** The creator is the owner. Owners and admins may add/remove
  members and rename; only owners may change roles; admins cannot remove owners or
  admins; the last active owner cannot leave, be removed, or be demoted. These
  checks run server-side inside the membership transaction. Non-members receive
  404 rather than a role hint.
- **Cryptographic horizon.** With `DevStaticEcdhEngine` there is no forward
  secrecy or post-compromise security: compromise of long-term identity keys can
  decrypt captured group history. P12 must replace it with an audited
  Signal-protocol engine before production; group MLS evaluation (P12-T5) is
  still pending and must not be represented as implemented.
