# Manual verification — P9 groups

Prerequisites: API, Postgres, Redis, MinIO, and Mailpit running; Metro running for
the debug build. Use two verified test accounts (owner and member). Never paste
access tokens or plaintext message content into notes or logs.

## Automated server-side checks

From the repo root:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File apps/mobile/scripts/verify-groups.ps1 `
  -AccessToken '<owner bearer token>' `
  -MemberAccessToken '<member bearer token>' `
  -MemberUserId '<member user id>'
```

The script uses distinct `X-Nova-Client: android` headers, verifies group create,
rename, role changes, admin owner-removal denial, member removal, and the
removed member's 404/BOLA read. It prints only status codes and identifiers.

## On-device checklist

1. **Create.** Owner: Chats → New group. Search for the member, add them, and
   create the group. The new chat opens automatically.
2. **System messages.** Both owner and member see content-free “created the
   group” / “added …” system messages, visually distinct from encrypted bubbles.
3. **Group send.** Member sends a text message; owner decrypts it. No plaintext
   appears in server responses.
4. **Info and roles.** Owner: open the chat’s ⓘ button. Rename the group, promote
   the member to admin, add a third user, then demote the member back to member.
   Each change appears as a system message on both devices after refresh.
5. **Remove.** Owner removes the member. The removed member's app refreshes to a
   chat list without the group; their device receives no new envelopes for it.
6. **Leave.** While sole owner, “Leave group” is rejected. Promote another owner,
   then leave successfully; the remaining owner still sees the group.
7. **Fresh install.** Sign in as the removed member on a cleared device; the
   group still cannot be read, confirming server-side authorization rather than
   cached UI state.

Web coverage is enforced by `apps/web/e2e/group.spec.ts` against a detached
`next dev` server with `E2E_NO_WEBSERVER=1`.

Android on-device verification remains blocked by the host/AVD constraints
recorded for P8-T9; do not mark P8-T9 complete based on this document.
