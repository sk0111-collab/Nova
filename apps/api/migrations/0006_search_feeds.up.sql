-- Trigram indexes for Section 8.9 user search. usernames are citext, so the
-- expression index supplies the text shape pg_trgm expects.
CREATE INDEX users_username_trgm_idx ON users USING gin ((username::text) gin_trgm_ops);
CREATE INDEX users_display_name_trgm_idx ON user_profiles USING gin (display_name gin_trgm_ops);

-- Feed and story scans order by (created_at, id) after filtering deletions.
CREATE INDEX posts_feed_idx ON posts (created_at DESC, id DESC) WHERE deleted_at IS NULL;
CREATE INDEX stories_feed_idx ON stories (expires_at DESC, created_at DESC, id DESC);

-- Total unread count for GET /notifications.
CREATE INDEX notifications_unread_idx ON notifications (user_id) WHERE read_at IS NULL;
