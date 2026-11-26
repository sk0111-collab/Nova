# Manual verification — P8 mobile social loop

Prerequisites: API, Postgres, MinIO, Redis, and Mailpit running; Metro running for
the debug APK. The seeded accounts from `F:\nova-gradle\seed-p8.ps1` are in
`F:\nova-gradle\p8-accounts.json`. One emulator is sufficient: switch accounts
with `adb shell pm clear com.nova.app`, then sign in again. Never paste access
tokens, refresh tokens, or presigned upload URLs into notes or logs.

The mobile Settings → Privacy screen controls local message previews, not account
visibility. Change account visibility with the API when the checklist needs a
private profile:

```sh
curl -X PATCH http://127.0.0.1:8080/v1/users/me \
  -H 'Authorization: Bearer <access token>' -H 'X-Nova-Client: android' \
  -H 'Content-Type: application/json' -d '{"visibility":"private"}'
```

Use `"public"` to restore it. `F:\nova-gradle\manual-p8-api.ps1` performs the
deterministic media/post/story setup and the server-side BOLA checks without
logging tokens.

1. **Auth + identity.** Sign in as A; confirm Home loads. Clear the app data and
   sign in as B. In Explore → Users, search A and open A's profile: the name and
   handle come from the server profile, not from a post body.
2. **Create + feed.** As A, Create → publish a public post with text and a
   `#nova` hashtag. Attach one image from the emulator gallery when available;
   the API setup script also creates a post with a real public-bucket image so
   image rendering can be checked even without a gallery fixture. Confirm the
   post appears in A's Home and Profile → Your posts. As B, Explore shows the
   same public post and image.
3. **Like + comment.** As B, tap Like, open Comments, add a comment, then tap
   Like again to unlike. As A, open the post's Comments and confirm B's comment;
   delete your own comment if needed. A has Delete only on A's own post; delete
   the test post and confirm it disappears from both apps.
4. **Follow + private profile.** Set A to private with the API call above, then
   B opens A's profile: only `This profile is private or unavailable` is shown,
   and tapping Follow shows `Request pending`. Sign in as A and accept the
   request on Profile → Follow requests. B's Home then shows A's followers-only
   post. Restore A to public with the API.
5. **BOLA checks.** While B is unauthorized: (a) B cannot open A's private post
   by guessing its id (404), (b) B has no Delete action on A's post/comment,
   (c) B cannot open `/stories/{id}/views` for A's story (404), (d) B cannot
   complete A's `storage_key` (404). The API setup script records each status.
6. **Block.** A blocks B from B's profile. B's Home, Explore, and user search no
   longer show A or A's content; A's follow request list is unchanged. A
   unblocks B and both feeds recover after refresh.
7. **Stories.** A: Create → New story → choose image → Public → Share story
   (or use the API-created story). Home ring shows A for B. B opens the ring,
   views the story, and the ring is marked seen. A opens the same story → Views
   and sees B listed. A deletes the story; B's ring no longer contains it.
8. **Search.** B searches users by username and posts by body text, scrolling to
   load more. B switches to Tags and searches `nova` with and without `#`: the
   results are matching public posts themselves, with cursor paging. Tapping
   `#nova` on any post opens a post search for that tag. Blocked, suspended,
   and deleted users never appear in user search; post and hashtag search only
   return public posts from public profiles.
9. **Notifications.** B's like/comment/follow generate notifications for A. The
   Alerts tab badge shows the unread count; tap Mark all read and the per-item
   Mark read, reload, and confirm the count stays cleared. Notification text is
   generic and never includes private post/comment bodies.
10. **Secrets + escaping.** Inspect Expo/logcat output during upload: no bearer
    token, refresh token, or presigned URL is printed. The text
    `<script>alert(1)</script>` renders as plain React Native `Text`, never as
    markup or a link.
