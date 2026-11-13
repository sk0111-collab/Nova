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
