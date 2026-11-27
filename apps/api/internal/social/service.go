// Package social implements public posts, comments, likes and their
// notifications (Sections 8.7, 8.8 and 9.3).
package social

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/httpx"
	"github.com/nova/nova/apps/api/internal/notifications"
)

// Sentinel errors are mapped to public HTTP responses by the handlers.
var (
	ErrNotFound            = errors.New("social object not found")
	ErrInvalidRequest      = errors.New("invalid social request")
	ErrPublicMediaInvalid  = errors.New("invalid public media")
	ErrPublicMediaNotFound = errors.New("public media object not found")
)

// MediaInput is one media item supplied when a post is created.
type MediaInput struct {
	StorageKey string `json:"storage_key" validate:"required"`
	Kind       string `json:"kind" validate:"required,oneof=image video"`
	Width      *int   `json:"width,omitempty" validate:"omitempty,gt=0"`
	Height     *int   `json:"height,omitempty" validate:"omitempty,gt=0"`
}

// Media is the stored form of a post media item.
type Media struct {
	StorageKey string `json:"storage_key"`
	Kind       string `json:"kind"`
	Width      *int   `json:"width,omitempty"`
	Height     *int   `json:"height,omitempty"`
	Position   int    `json:"position"`
}

// Post is the exact public wire shape for a social post.
type Post struct {
	ID           string    `json:"id"`
	AuthorID     string    `json:"author_id"`
	Body         string    `json:"body"`
	Visibility   string    `json:"visibility"`
	Media        []Media   `json:"media"`
	Hashtags     []string  `json:"hashtags"`
	LikeCount    int       `json:"like_count"`
	CommentCount int       `json:"comment_count"`
	CreatedAt    time.Time `json:"created_at"`
}

// Comment is the exact public wire shape for a post comment.
type Comment struct {
	ID        string    `json:"id"`
	PostID    string    `json:"post_id"`
	AuthorID  string    `json:"author_id"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

// PublicObjectStore is the metadata-only boundary for verified public uploads.
type PublicObjectStore interface {
	PublicObject(ctx context.Context, key string) (contentType string, size int64, err error)
}

// NotificationSender sends the generic Section 8.8 push signal.
type NotificationSender interface {
	NotifyNotification(ctx context.Context, userID string) error
}

// Service owns social rows and enforces the Section 9.3 visibility matrix.
type Service struct {
	DB       *db.DB
	objects  PublicObjectStore
	notifier NotificationSender
}

// NewService builds the social service.
func NewService(database *db.DB, objects PublicObjectStore, notifier NotificationSender) *Service {
	return &Service{DB: database, objects: objects, notifier: notifier}
}

const (
	maxPostBodyLength    = 2000
	maxCommentBodyLength = 1000
	maxPostMedia         = 10
)

var hashtagPattern = regexp.MustCompile(`#([A-Za-z0-9_]{1,50})`)
var decimalSizePattern = regexp.MustCompile(`^[1-9][0-9]*$`)

var mediaContentTypes = map[string]string{
	"jpg":  "image/jpeg",
	"png":  "image/png",
	"webp": "image/webp",
	"mp4":  "video/mp4",
}

// readablePostSQL is appended to queries that alias the post as p and the
// author as u, with the caller's UUID bound to $2. A block in either direction
// hides the post; the author always sees their own rows.
const readablePostSQL = `
	AND (
		p.author_id = $2
		OR (
			NOT EXISTS (
				SELECT 1 FROM blocks b
				WHERE (b.blocker_id = $2 AND b.blocked_id = p.author_id)
				   OR (b.blocker_id = p.author_id AND b.blocked_id = $2)
			)
			AND (
				(p.visibility = 'public' AND (
					u.visibility = 'public'
					OR EXISTS (
						SELECT 1 FROM follows f
						WHERE f.follower_id = $2 AND f.followee_id = p.author_id
						  AND f.status = 'accepted'
					)
				))
				OR (p.visibility = 'followers' AND EXISTS (
					SELECT 1 FROM follows f
					WHERE f.follower_id = $2 AND f.followee_id = p.author_id
					  AND f.status = 'accepted'
				))
			)
		)
	)`

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// CreatePost validates the body and media, then writes the post, its ordered
// media, and its hashtags atomically.
func (s *Service) CreatePost(ctx context.Context, callerID, body, visibility string, media []MediaInput) (*Post, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, ErrInvalidRequest
	}
	if utf8.RuneCountInString(body) > maxPostBodyLength {
		return nil, ErrInvalidRequest
	}
	if visibility != "public" && visibility != "followers" {
		return nil, ErrInvalidRequest
	}
	if len(media) > maxPostMedia {
		return nil, ErrInvalidRequest
	}
	if strings.TrimSpace(body) == "" && len(media) == 0 {
		return nil, ErrInvalidRequest
	}

	for _, item := range media {
		if err := validateMediaInput(item); err != nil {
			return nil, err
		}
		if err := s.verifyMediaObject(ctx, caller, item); err != nil {
			return nil, err
		}
	}

	var postID uuid.UUID
	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			INSERT INTO posts (author_id, body, visibility)
			VALUES ($1, $2, $3)
			RETURNING id`, caller, body, visibility).Scan(&postID); err != nil {
			return fmt.Errorf("insert post: %w", err)
		}
		for position, item := range media {
			if _, err := tx.Exec(ctx, `
				INSERT INTO post_media (post_id, storage_key, kind, width, height, position)
				VALUES ($1, $2, $3, $4, $5, $6)`,
				postID, item.StorageKey, item.Kind, nullableInt(item.Width), nullableInt(item.Height), position,
			); err != nil {
				return fmt.Errorf("insert post media: %w", err)
			}
		}
		for _, tag := range extractHashtags(body) {
			if _, err := tx.Exec(ctx, `
				INSERT INTO post_hashtags (post_id, tag) VALUES ($1, $2)
				ON CONFLICT (post_id, tag) DO NOTHING`, postID, tag,
			); err != nil {
				return fmt.Errorf("insert hashtag: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.GetPost(ctx, callerID, postID.String())
}

// GetPost loads a post the caller may read.
func (s *Service) GetPost(ctx context.Context, callerID, id string) (*Post, error) {
	post, err := s.loadReadablePost(ctx, callerID, id)
	if err != nil {
		return nil, err
	}
	if err := loadPostExtras(ctx, s.DB.Pool, []*Post{post}); err != nil {
		return nil, err
	}
	return post, nil
}

// DeletePost soft-deletes a post owned by the caller.
func (s *Service) DeletePost(ctx context.Context, callerID, id string) error {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return ErrInvalidRequest
	}
	postID, err := uuid.Parse(id)
	if err != nil {
		return ErrNotFound
	}
	tag, err := s.DB.Pool.Exec(ctx, `
		UPDATE posts SET deleted_at = now()
		WHERE id = $1 AND author_id = $2 AND deleted_at IS NULL`, postID, caller)
	if err != nil {
		return fmt.Errorf("delete post: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListUserPosts returns a visibility-filtered page of one user's posts.
func (s *Service) ListUserPosts(ctx context.Context, callerID, targetID string, page httpx.PageParams) (*httpx.Page, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, ErrInvalidRequest
	}
	target, err := uuid.Parse(targetID)
	if err != nil {
		return nil, ErrNotFound
	}
	readable, err := s.profileReadable(ctx, target, caller)
	if err != nil {
		return nil, err
	}
	if !readable {
		return nil, ErrNotFound
	}

	limit := page.Limit
	if limit < 1 {
		limit = httpx.DefaultLimit
	}
	if limit > httpx.MaxLimit {
		limit = httpx.MaxLimit
	}

	args := []any{target, caller}
	const orderBy = ` ORDER BY p.created_at DESC, p.id DESC`
	query := `
		SELECT p.id, p.author_id, p.body, p.visibility, p.like_count, p.comment_count, p.created_at
		FROM posts p JOIN users u ON u.id = p.author_id
		WHERE p.author_id = $1 AND p.deleted_at IS NULL AND u.status <> 'deleted'
	` + readablePostSQL
	if page.Cursor != nil {
		cursorID, err := uuid.Parse(page.Cursor.ID)
		if err != nil {
			return nil, ErrInvalidRequest
		}
		query += ` AND (p.created_at, p.id) < ($3, $4)` + orderBy + ` LIMIT $5`
		args = append(args, page.Cursor.Time, cursorID, limit+1)
	} else {
		query += orderBy + ` LIMIT $3`
		args = append(args, limit+1)
	}

	rows, err := s.DB.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list user posts: %w", err)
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
		return nil, fmt.Errorf("iterate user posts: %w", err)
	}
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

// SetLike adds or removes a like. Both directions are idempotent.
func (s *Service) SetLike(ctx context.Context, callerID, id string, liked bool) error {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return ErrInvalidRequest
	}
	post, err := s.loadReadablePost(ctx, callerID, id)
	if err != nil {
		return err
	}
	postID, err := uuid.Parse(post.ID)
	if err != nil {
		return ErrNotFound
	}
	authorID, err := uuid.Parse(post.AuthorID)
	if err != nil {
		return fmt.Errorf("parse post author id: %w", err)
	}

	notify := false
	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if liked {
			tag, err := tx.Exec(ctx, `
				INSERT INTO likes (post_id, user_id) VALUES ($1, $2)
				ON CONFLICT (post_id, user_id) DO NOTHING`, postID, caller)
			if err != nil {
				return fmt.Errorf("insert like: %w", err)
			}
			if tag.RowsAffected() == 0 {
				return nil
			}
			if _, err := tx.Exec(ctx, `UPDATE posts SET like_count = like_count + 1 WHERE id = $1`, postID); err != nil {
				return fmt.Errorf("increment like count: %w", err)
			}
			if caller != authorID {
				actor := caller
				if _, err := notifications.InsertCreated(ctx, tx, notifications.InsertParams{
					UserID: authorID, Type: "like", ActorID: &actor,
					EntityType: "post", EntityID: &postID,
				}); err != nil {
					return fmt.Errorf("insert like notification: %w", err)
				}
				notify = true
			}
			return nil
		}

		tag, err := tx.Exec(ctx, `DELETE FROM likes WHERE post_id = $1 AND user_id = $2`, postID, caller)
		if err != nil {
			return fmt.Errorf("delete like: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		if _, err := tx.Exec(ctx, `
			UPDATE posts SET like_count = GREATEST(0, like_count - 1) WHERE id = $1`, postID); err != nil {
			return fmt.Errorf("decrement like count: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if notify && s.notifier != nil {
		if err := s.notifier.NotifyNotification(ctx, authorID.String()); err != nil {
			return fmt.Errorf("send like notification: %w", err)
		}
	}
	return nil
}

// ListComments returns a newest-first page of comments on a readable post.
func (s *Service) ListComments(ctx context.Context, callerID, postID string, page httpx.PageParams) (*httpx.Page, error) {
	post, err := s.loadReadablePost(ctx, callerID, postID)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(post.ID)
	if err != nil {
		return nil, ErrNotFound
	}

	limit := page.Limit
	if limit < 1 {
		limit = httpx.DefaultLimit
	}
	if limit > httpx.MaxLimit {
		limit = httpx.MaxLimit
	}

	query := `
		SELECT id, post_id, author_id, body, created_at
		FROM comments
		WHERE post_id = $1 AND deleted_at IS NULL`
	args := []any{id}
	const orderBy = ` ORDER BY created_at DESC, id DESC`
	if page.Cursor != nil {
		cursorID, err := uuid.Parse(page.Cursor.ID)
		if err != nil {
			return nil, ErrInvalidRequest
		}
		query += ` AND (created_at, id) < ($2, $3)` + orderBy + ` LIMIT $4`
		args = append(args, page.Cursor.Time, cursorID, limit+1)
	} else {
		query += orderBy + ` LIMIT $2`
		args = append(args, limit+1)
	}

	rows, err := s.DB.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list comments: %w", err)
	}
	defer rows.Close()

	comments := make([]Comment, 0, limit+1)
	for rows.Next() {
		var comment Comment
		var commentID, authorID uuid.UUID
		if err := rows.Scan(&commentID, &id, &authorID, &comment.Body, &comment.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan comment: %w", err)
		}
		comment.ID = commentID.String()
		comment.PostID = id.String()
		comment.AuthorID = authorID.String()
		comments = append(comments, comment)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate comments: %w", err)
	}

	var next *string
	if len(comments) > limit {
		last := comments[limit-1]
		encoded := httpx.EncodeCursor(last.CreatedAt, last.ID)
		next = &encoded
		comments = comments[:limit]
	}
	return &httpx.Page{Items: comments, NextCursor: next}, nil
}

// CreateComment adds a comment, updates the counter, and notifies the author.
func (s *Service) CreateComment(ctx context.Context, callerID, postID, body string) (*Comment, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, ErrInvalidRequest
	}
	length := utf8.RuneCountInString(body)
	if length < 1 || length > maxCommentBodyLength {
		return nil, ErrInvalidRequest
	}
	post, err := s.loadReadablePost(ctx, callerID, postID)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(post.ID)
	if err != nil {
		return nil, ErrNotFound
	}
	authorID, err := uuid.Parse(post.AuthorID)
	if err != nil {
		return nil, fmt.Errorf("parse post author id: %w", err)
	}

	comment := &Comment{PostID: post.ID, AuthorID: caller.String(), Body: body}
	notify := false
	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		var commentID uuid.UUID
		if err := tx.QueryRow(ctx, `
			INSERT INTO comments (post_id, author_id, body)
			VALUES ($1, $2, $3)
			RETURNING id, created_at`, id, caller, body).Scan(&commentID, &comment.CreatedAt); err != nil {
			return fmt.Errorf("insert comment: %w", err)
		}
		comment.ID = commentID.String()
		if _, err := tx.Exec(ctx, `
			UPDATE posts SET comment_count = comment_count + 1 WHERE id = $1`, id); err != nil {
			return fmt.Errorf("increment comment count: %w", err)
		}
		if caller != authorID {
			actor := caller
			if _, err := notifications.InsertCreated(ctx, tx, notifications.InsertParams{
				UserID: authorID, Type: "comment", ActorID: &actor,
				EntityType: "comment", EntityID: &commentID,
			}); err != nil {
				return fmt.Errorf("insert comment notification: %w", err)
			}
			notify = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if notify && s.notifier != nil {
		if err := s.notifier.NotifyNotification(ctx, authorID.String()); err != nil {
			return nil, fmt.Errorf("send comment notification: %w", err)
		}
	}
	return comment, nil
}

// DeleteComment soft-deletes a comment owned by the commenter or post author.
func (s *Service) DeleteComment(ctx context.Context, callerID, commentID string) error {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return ErrInvalidRequest
	}
	id, err := uuid.Parse(commentID)
	if err != nil {
		return ErrNotFound
	}

	var commentAuthor, postAuthor uuid.UUID
	var postID uuid.UUID
	err = s.DB.Pool.QueryRow(ctx, `
		SELECT c.author_id, p.author_id, p.id
		FROM comments c
		JOIN posts p ON p.id = c.post_id
		JOIN users u ON u.id = p.author_id
		WHERE c.id = $1 AND c.deleted_at IS NULL AND p.deleted_at IS NULL AND u.status <> 'deleted'
	`+readablePostSQL, id, caller).Scan(&commentAuthor, &postAuthor, &postID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("load comment: %w", err)
	}
	if caller != commentAuthor && caller != postAuthor {
		return ErrNotFound
	}

	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE comments SET deleted_at = now()
			WHERE id = $1 AND deleted_at IS NULL`, id)
		if err != nil {
			return fmt.Errorf("delete comment: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if _, err := tx.Exec(ctx, `
			UPDATE posts SET comment_count = GREATEST(0, comment_count - 1) WHERE id = $1`, postID); err != nil {
			return fmt.Errorf("decrement comment count: %w", err)
		}
		return nil
	})
	return err
}

// loadReadablePost returns the post row only when Section 9.3 permits the read.
func (s *Service) loadReadablePost(ctx context.Context, callerID, id string) (*Post, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, ErrInvalidRequest
	}
	postUUID, err := uuid.Parse(id)
	if err != nil {
		return nil, ErrNotFound
	}
	post, err := scanPost(s.DB.Pool.QueryRow(ctx, `
		SELECT p.id, p.author_id, p.body, p.visibility, p.like_count, p.comment_count, p.created_at
		FROM posts p JOIN users u ON u.id = p.author_id
		WHERE p.id = $1 AND p.deleted_at IS NULL AND u.status <> 'deleted'
	`+readablePostSQL, postUUID, caller))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return post, nil
}

// profileReadable applies the profile half of the Section 9.3 matrix.
func (s *Service) profileReadable(ctx context.Context, target, caller uuid.UUID) (bool, error) {
	var readable bool
	err := s.DB.Pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM users u
			WHERE u.id = $1 AND u.status <> 'deleted'
			  AND (
				u.id = $2
				OR (
					NOT EXISTS (
						SELECT 1 FROM blocks b
						WHERE (b.blocker_id = $1 AND b.blocked_id = $2)
						   OR (b.blocker_id = $2 AND b.blocked_id = $1)
					)
					AND (
						u.visibility = 'public'
						OR EXISTS (
							SELECT 1 FROM follows f
							WHERE f.follower_id = $2 AND f.followee_id = $1
							  AND f.status = 'accepted'
						)
					)
				)
			  )
		)`, target, caller).Scan(&readable)
	if err != nil {
		return false, fmt.Errorf("check profile visibility: %w", err)
	}
	return readable, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanPost(row rowScanner) (*Post, error) {
	post := &Post{Media: []Media{}, Hashtags: []string{}}
	var id, authorID uuid.UUID
	err := row.Scan(&id, &authorID, &post.Body, &post.Visibility,
		&post.LikeCount, &post.CommentCount, &post.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("scan post: %w", err)
	}
	post.ID = id.String()
	post.AuthorID = authorID.String()
	return post, nil
}

// loadPostExtras batches media and hashtag reads for a set of posts.
func loadPostExtras(ctx context.Context, q querier, posts []*Post) error {
	if len(posts) == 0 {
		return nil
	}
	byID := make(map[uuid.UUID]*Post, len(posts))
	ids := make([]uuid.UUID, 0, len(posts))
	for _, post := range posts {
		id, err := uuid.Parse(post.ID)
		if err != nil {
			return ErrNotFound
		}
		byID[id] = post
		ids = append(ids, id)
	}

	mediaRows, err := q.Query(ctx, `
		SELECT post_id, storage_key, kind, width, height, position
		FROM post_media WHERE post_id = ANY($1)
		ORDER BY post_id, position`, ids)
	if err != nil {
		return fmt.Errorf("load post media: %w", err)
	}
	for mediaRows.Next() {
		var postID uuid.UUID
		var item Media
		var width, height pgtype.Int4
		if err := mediaRows.Scan(&postID, &item.StorageKey, &item.Kind, &width, &height, &item.Position); err != nil {
			mediaRows.Close()
			return fmt.Errorf("scan post media: %w", err)
		}
		if width.Valid {
			value := int(width.Int32)
			item.Width = &value
		}
		if height.Valid {
			value := int(height.Int32)
			item.Height = &value
		}
		if post := byID[postID]; post != nil {
			post.Media = append(post.Media, item)
		}
	}
	if err := mediaRows.Err(); err != nil {
		mediaRows.Close()
		return fmt.Errorf("iterate post media: %w", err)
	}
	mediaRows.Close()

	tagRows, err := q.Query(ctx, `
		SELECT post_id, tag FROM post_hashtags WHERE post_id = ANY($1)
		ORDER BY post_id, tag`, ids)
	if err != nil {
		return fmt.Errorf("load hashtags: %w", err)
	}
	for tagRows.Next() {
		var postID uuid.UUID
		var tag string
		if err := tagRows.Scan(&postID, &tag); err != nil {
			tagRows.Close()
			return fmt.Errorf("scan hashtag: %w", err)
		}
		if post := byID[postID]; post != nil {
			post.Hashtags = append(post.Hashtags, tag)
		}
	}
	if err := tagRows.Err(); err != nil {
		tagRows.Close()
		return fmt.Errorf("iterate hashtags: %w", err)
	}
	tagRows.Close()

	for _, post := range posts {
		sort.Slice(post.Hashtags, func(i, j int) bool {
			return strings.ToLower(post.Hashtags[i]) < strings.ToLower(post.Hashtags[j])
		})
	}
	return nil
}

// extractHashtags deduplicates case-insensitively; the citext column on
// post_hashtags enforces the same rule inside the database.
func extractHashtags(body string) []string {
	seen := make(map[string]struct{})
	tags := make([]string, 0)
	for _, match := range hashtagPattern.FindAllStringSubmatch(body, -1) {
		tag := match[1]
		key := strings.ToLower(tag)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		tags = append(tags, tag)
	}
	sort.Slice(tags, func(i, j int) bool { return strings.ToLower(tags[i]) < strings.ToLower(tags[j]) })
	return tags
}

func nullableInt(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}

func validateMediaInput(item MediaInput) error {
	if item.Kind != "image" && item.Kind != "video" {
		return ErrPublicMediaInvalid
	}
	for _, dimension := range []*int{item.Width, item.Height} {
		if dimension != nil && (*dimension <= 0 || *dimension > math.MaxInt32) {
			return ErrPublicMediaInvalid
		}
	}
	return nil
}

// verifyMediaObject accepts only keys minted by the public upload flow for
// this caller and the "post" purpose. Story creation calls the same verifier
// with purpose "story" so both flows enforce identical rules.
func (s *Service) verifyMediaObject(ctx context.Context, caller uuid.UUID, item MediaInput) error {
	return s.verifyPublicMediaObject(ctx, caller, item.StorageKey, item.Kind, "post")
}

// verifyPublicMediaObject validates a caller-owned public-bucket key for one
// purpose, then checks the stored object's content type and size. Malformed,
// foreign, or wrong-purpose keys are validation failures; a missing object is
// reported separately so the handler can return 404.
func (s *Service) verifyPublicMediaObject(ctx context.Context, caller uuid.UUID, storageKey, kind, purpose string) error {
	if s.objects == nil {
		return fmt.Errorf("public object store is not configured")
	}
	parts := strings.Split(storageKey, "/")
	if len(parts) != 5 || parts[0] != "media" {
		return ErrPublicMediaInvalid
	}
	owner, err := uuid.Parse(parts[1])
	if err != nil || owner != caller || owner.String() != parts[1] {
		return ErrPublicMediaInvalid
	}
	if parts[2] != purpose {
		return ErrPublicMediaInvalid
	}
	if !decimalSizePattern.MatchString(parts[3]) {
		return ErrPublicMediaInvalid
	}
	declaredSize, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil || declaredSize <= 0 {
		return ErrPublicMediaInvalid
	}
	fileName, ext, ok := strings.Cut(parts[4], ".")
	if !ok {
		return ErrPublicMediaInvalid
	}
	fileUUID, err := uuid.Parse(fileName)
	if err != nil || fileUUID.String() != fileName {
		return ErrPublicMediaInvalid
	}
	contentType, ok := mediaContentTypes[ext]
	if !ok {
		return ErrPublicMediaInvalid
	}
	expectedKind := "image"
	if ext == "mp4" {
		expectedKind = "video"
	}
	if kind != expectedKind {
		return ErrPublicMediaInvalid
	}

	actualType, actualSize, err := s.objects.PublicObject(ctx, storageKey)
	if err != nil {
		return ErrPublicMediaNotFound
	}
	if actualType != contentType || actualSize != declaredSize {
		return ErrPublicMediaInvalid
	}
	return nil
}

// publicURL resolves a stable bucket URL for a verified storage key. The
// in-memory stores used by tests may expose only metadata, in which case the
// key itself is returned so no caller-specific URL is invented.
func (s *Service) publicURL(key string) string {
	if resolver, ok := s.objects.(interface{ PublicURL(string) string }); ok && resolver != nil {
		return resolver.PublicURL(key)
	}
	return key
}
