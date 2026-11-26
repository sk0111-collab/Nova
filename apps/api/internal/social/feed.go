package social

import (
	"context"
	"fmt"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nova/nova/apps/api/internal/httpx"
)

// HomeFeed returns the newest posts by the caller and accepted followees.
// Blocks in either direction, deleted posts, and deleted authors are excluded.
// The query matches the Section 8.7 SQL shape and uses the feed indexes from
// migration 0006.
func (s *Service) HomeFeed(ctx context.Context, callerID string, page httpx.PageParams) (*httpx.Page, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, ErrInvalidRequest
	}

	args := []any{caller}
	query := `
		SELECT p.id, p.author_id, p.body, p.visibility, p.like_count, p.comment_count, p.created_at
		FROM posts p JOIN users u ON u.id = p.author_id
		WHERE p.deleted_at IS NULL
		  AND u.status <> 'deleted'
		  AND (p.author_id = $1 OR p.author_id IN (
		      SELECT followee_id FROM follows
		      WHERE follower_id = $1 AND status = 'accepted'))
		  AND NOT EXISTS (
		      SELECT 1 FROM blocks b
		      WHERE (b.blocker_id = $1 AND b.blocked_id = p.author_id)
		         OR (b.blocker_id = p.author_id AND b.blocked_id = $1))`

	args, cursorClause, err := cursorArgs(page, args)
	if err != nil {
		return nil, err
	}
	query += cursorClause
	query += ` ORDER BY p.created_at DESC, p.id DESC LIMIT $` + strconv.Itoa(len(args)+1)
	args = append(args, pageLimit(page)+1)

	return s.queryPostPage(ctx, query, args, pageLimit(page))
}

// ExploreFeed returns recent public posts from public profiles. Followers-only
// posts and posts by private profiles never appear, and blocks hide content in
// both directions.
func (s *Service) ExploreFeed(ctx context.Context, callerID string, page httpx.PageParams) (*httpx.Page, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, ErrInvalidRequest
	}

	args := []any{caller}
	query := `
		SELECT p.id, p.author_id, p.body, p.visibility, p.like_count, p.comment_count, p.created_at
		FROM posts p JOIN users u ON u.id = p.author_id
		WHERE p.deleted_at IS NULL
		  AND p.visibility = 'public'
		  AND u.status <> 'deleted'
		  AND u.visibility = 'public'
		  AND NOT EXISTS (
		      SELECT 1 FROM blocks b
		      WHERE (b.blocker_id = $1 AND b.blocked_id = p.author_id)
		         OR (b.blocker_id = p.author_id AND b.blocked_id = $1))`

	if page.Cursor != nil {
		cursorID, err := uuid.Parse(page.Cursor.ID)
		if err != nil {
			return nil, ErrInvalidRequest
		}
		query += ` AND (p.created_at, p.id) < ($2, $3)`
		args = append(args, page.Cursor.Time, cursorID)
	}
	query += ` ORDER BY p.created_at DESC, p.id DESC LIMIT $` + strconv.Itoa(len(args)+1)
	args = append(args, pageLimit(page)+1)

	return s.queryPostPage(ctx, query, args, pageLimit(page))
}

// queryPostPage scans one extra row to decide whether a next cursor is needed,
// then loads the exact Post wire extras in one batch.
func (s *Service) queryPostPage(ctx context.Context, query string, args []any, limit int) (*httpx.Page, error) {
	rows, err := s.DB.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query post page: %w", err)
	}
	defer rows.Close()

	posts := make([]*Post, 0, limit+1)
	for rows.Next() {
		post, err := scanPost(rows)
		if err != nil {
			return nil, err
		}
		posts = append(posts, post)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate post page: %w", err)
	}
	rows.Close()

	if err := loadPostExtras(ctx, s.DB.Pool, posts); err != nil {
		return nil, err
	}

	var next *string
	if len(posts) > limit {
		last := posts[limit-1]
		encoded := httpx.EncodeCursor(last.CreatedAt, last.ID)
		next = &encoded
		posts = posts[:limit]
	}

	items := make([]Post, 0, len(posts))
	for _, post := range posts {
		items = append(items, *post)
	}
	return &httpx.Page{Items: items, NextCursor: next}, nil
}

// pageLimit normalizes Section 7.3 pagination limits.
func pageLimit(page httpx.PageParams) int {
	if page.Limit < 1 {
		return httpx.DefaultLimit
	}
	if page.Limit > httpx.MaxLimit {
		return httpx.MaxLimit
	}
	return page.Limit
}

// cursorArgs appends a decoded (created_at, id) cursor to a query's arguments.
func cursorArgs(page httpx.PageParams, args []any) ([]any, string, error) {
	if page.Cursor == nil {
		return args, "", nil
	}
	id, err := uuid.Parse(page.Cursor.ID)
	if err != nil {
		return nil, "", ErrInvalidRequest
	}
	position := len(args) + 1
	args = append(args, page.Cursor.Time, id)
	return args, fmt.Sprintf(" AND (p.created_at, p.id) < ($%d, $%d)", position, position+1), nil
}

// RowScanner is the minimal row interface needed to decode a post. It lets
// other read-only packages reuse the exact Post wire shape.
type RowScanner interface {
	Scan(dest ...any) error
}

// ScanPost decodes one row selected by the canonical post column order.
func ScanPost(row RowScanner) (*Post, error) {
	return scanPost(row)
}

// PostQuerier is the batched-read interface used by LoadPostExtras.
type PostQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// LoadPostExtras attaches media and hashtags to already-scanned posts.
func LoadPostExtras(ctx context.Context, q PostQuerier, posts []*Post) error {
	return loadPostExtras(ctx, q, posts)
}
