// Package search implements the public search endpoints from Section 8.9.
// Message bodies are never searchable server-side.
package search

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/httpx"
	"github.com/nova/nova/apps/api/internal/social"
)

// searchUsersLimit is fixed by Section 8.9; user search ignores ?limit.
const searchUsersLimit = 20

var hashtagQueryPattern = regexp.MustCompile(`^[A-Za-z0-9_]{1,50}$`)

// SearchUser is the exact wire shape for one result from GET /search/users.
type SearchUser struct {
	ID          string  `json:"id"`
	Username    string  `json:"username"`
	DisplayName string  `json:"display_name"`
	AvatarURL   *string `json:"avatar_url"`
}

// SearchUserList is the exact response shape for GET /search/users.
type SearchUserList struct {
	Items []SearchUser `json:"items"`
}

// Service owns search reads against the shared database.
type Service struct {
	DB *db.DB
}

// NewService builds the search service.
func NewService(database *db.DB) *Service {
	return &Service{DB: database}
}

// SearchUsers finds users by username/display-name prefix and pg_trgm
// similarity. Blocked, suspended, and deleted users are never returned.
func (s *Service) SearchUsers(ctx context.Context, callerID, q string) (*SearchUserList, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, httpx.ValidationError("Invalid request", nil)
	}
	term := cleanTerm(q)
	if term == "" || len(term) > 100 {
		return nil, httpx.ValidationError("Invalid search query", nil)
	}

	rows, err := s.DB.Pool.Query(ctx, `
		SELECT u.id, u.username::text, coalesce(p.display_name, ''), p.avatar_key
		FROM users u LEFT JOIN user_profiles p ON p.user_id = u.id
		WHERE u.status = 'active' AND u.deleted_at IS NULL
		  AND NOT EXISTS (
		      SELECT 1 FROM blocks b
		      WHERE (b.blocker_id = $1 AND b.blocked_id = u.id)
		         OR (b.blocker_id = u.id AND b.blocked_id = $1))
		  AND (
		      left(u.username::text, length($2)) = $2
		      OR left(lower(coalesce(p.display_name, '')), length($2)) = $2
		      OR similarity(u.username::text, $2) > 0.15
		      OR similarity(coalesce(p.display_name, ''), $2) > 0.15)
		ORDER BY
		  CASE
		    WHEN u.username::text = $2 THEN 0
		    WHEN left(u.username::text, length($2)) = $2 THEN 1
		    WHEN left(lower(coalesce(p.display_name, '')), length($2)) = $2 THEN 2
		    ELSE 3
		  END,
		  greatest(similarity(u.username::text, $2),
		           similarity(coalesce(p.display_name, ''), $2)) DESC,
		  u.username::text
		LIMIT `+strconv.Itoa(searchUsersLimit), caller, term)
	if err != nil {
		return nil, fmt.Errorf("search users: %w", err)
	}
	defer rows.Close()

	result := &SearchUserList{Items: []SearchUser{}}
	for rows.Next() {
		var user SearchUser
		var id uuid.UUID
		var avatarKey pgtype.Text
		if err := rows.Scan(&id, &user.Username, &user.DisplayName, &avatarKey); err != nil {
			return nil, fmt.Errorf("scan search user: %w", err)
		}
		user.ID = id.String()
		if avatarKey.Valid && avatarKey.String != "" {
			url := publicURL(avatarKey.String)
			user.AvatarURL = &url
		}
		result.Items = append(result.Items, user)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate search users: %w", err)
	}
	return result, nil
}

// SearchPosts searches public post bodies with full-text search and trigram
// similarity. Private/followers-only posts are never searchable server-side.
func (s *Service) SearchPosts(ctx context.Context, callerID, q string, page httpx.PageParams) (*httpx.Page, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, httpx.ValidationError("Invalid request", nil)
	}
	term := cleanTerm(q)
	if term == "" || len(term) > 200 {
		return nil, httpx.ValidationError("Invalid search query", nil)
	}

	args := []any{caller, term}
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
		         OR (b.blocker_id = p.author_id AND b.blocked_id = $1))
		  AND (
		      to_tsvector('simple', p.body) @@ websearch_to_tsquery('simple', $2)
		      OR p.body ILIKE '%' || $2 || '%'
		      OR similarity(p.body, $2) > 0.15)`
	if page.Cursor != nil {
		cursorID, err := uuid.Parse(page.Cursor.ID)
		if err != nil {
			return nil, httpx.ValidationError("Invalid cursor", nil)
		}
		query += ` AND (p.created_at, p.id) < ($3, $4)`
		args = append(args, page.Cursor.Time, cursorID)
	}
	query += ` ORDER BY p.created_at DESC, p.id DESC LIMIT $` + strconv.Itoa(len(args)+1)
	args = append(args, pageLimit(page)+1)

	return s.postPage(ctx, query, args, pageLimit(page))
}

// SearchHashtags returns public posts carrying the requested tag in the same
// Page<Post> shape as post search. Tags may have a leading '#' or be bare.
func (s *Service) SearchHashtags(ctx context.Context, callerID, tag string, page httpx.PageParams) (*httpx.Page, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, httpx.ValidationError("Invalid request", nil)
	}
	decoded, err := url.PathUnescape(tag)
	if err != nil {
		return nil, httpx.ValidationError("Invalid hashtag", nil)
	}
	tag = strings.TrimPrefix(strings.TrimSpace(decoded), "#")
	if !hashtagQueryPattern.MatchString(tag) {
		return nil, httpx.ValidationError("Invalid hashtag", nil)
	}

	args := []any{caller, strings.ToLower(tag)}
	query := `
		SELECT p.id, p.author_id, p.body, p.visibility, p.like_count, p.comment_count, p.created_at
		FROM posts p
		JOIN post_hashtags h ON h.post_id = p.id
		JOIN users u ON u.id = p.author_id
		WHERE h.tag = $2::citext
		  AND p.deleted_at IS NULL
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
			return nil, httpx.ValidationError("Invalid cursor", nil)
		}
		query += ` AND (p.created_at, p.id) < ($3, $4)`
		args = append(args, page.Cursor.Time, cursorID)
	}
	query += ` ORDER BY p.created_at DESC, p.id DESC LIMIT $` + strconv.Itoa(len(args)+1)
	args = append(args, pageLimit(page)+1)

	return s.postPage(ctx, query, args, pageLimit(page))
}

func (s *Service) postPage(ctx context.Context, query string, args []any, limit int) (*httpx.Page, error) {
	rows, err := s.DB.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query search posts: %w", err)
	}
	defer rows.Close()

	posts := make([]*social.Post, 0, limit+1)
	for rows.Next() {
		post, err := social.ScanPost(rows)
		if err != nil {
			return nil, err
		}
		posts = append(posts, post)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate search posts: %w", err)
	}
	rows.Close()

	if err := social.LoadPostExtras(ctx, s.DB.Pool, posts); err != nil {
		return nil, err
	}
	var next *string
	if len(posts) > limit {
		last := posts[limit-1]
		encoded := httpx.EncodeCursor(last.CreatedAt, last.ID)
		next = &encoded
		posts = posts[:limit]
	}
	items := make([]social.Post, 0, len(posts))
	for _, post := range posts {
		items = append(items, *post)
	}
	return &httpx.Page{Items: items, NextCursor: next}, nil
}

func cleanTerm(q string) string {
	return strings.ToLower(strings.TrimSpace(q))
}

func pageLimit(page httpx.PageParams) int {
	if page.Limit < 1 {
		return httpx.DefaultLimit
	}
	if page.Limit > httpx.MaxLimit {
		return httpx.MaxLimit
	}
	return page.Limit
}

// publicURL mirrors the platform blob's path-style URL without requiring an
// S3 client in the search service.
func publicURL(key string) string {
	endpoint := strings.TrimSpace(os.Getenv("NOVA_S3_ENDPOINT"))
	bucket := strings.TrimSpace(os.Getenv("NOVA_S3_PUBLIC_BUCKET"))
	if endpoint == "" || bucket == "" {
		return key
	}
	return strings.TrimSuffix(endpoint, "/") + "/" + bucket + "/" + key
}
