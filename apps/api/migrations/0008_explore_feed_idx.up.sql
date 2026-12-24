-- Explore feed orders public, non-deleted posts by (created_at, id) and joins
-- users on author_id. The broader posts_feed_idx only filters deleted_at, so
-- when nearly all rows are public the planner prefers a Seq Scan. This partial
-- covering index matches the explore predicate and sort order directly.
CREATE INDEX IF NOT EXISTS posts_explore_feed_idx
    ON posts (created_at DESC, id DESC) INCLUDE (author_id)
    WHERE deleted_at IS NULL AND visibility = 'public';
