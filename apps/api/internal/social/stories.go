package social

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Story is the exact public wire shape for a story item.
type Story struct {
	ID         string    `json:"id"`
	AuthorID   string    `json:"author_id"`
	StorageKey string    `json:"storage_key"`
	Kind       string    `json:"kind"`
	Audience   string    `json:"audience"`
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	Viewed     bool      `json:"viewed"`
	URL        string    `json:"url"`
}

// CreateStoryRequest is the body of POST /v1/stories.
type CreateStoryRequest struct {
	StorageKey string `json:"storage_key" validate:"required"`
	Kind       string `json:"kind" validate:"required,oneof=image video"`
	Audience   string `json:"audience" validate:"required,oneof=public followers"`
}

// StoryGroup groups one author's non-expired stories, newest first.
type StoryGroup struct {
	AuthorID string  `json:"author_id"`
	Stories  []Story `json:"stories"`
}

// StoryFeed is the exact response shape for GET /v1/stories/feed.
type StoryFeed struct {
	Items []StoryGroup `json:"items"`
}

// StoryView is one viewer's receipt for a story.
type StoryView struct {
	ViewerID string    `json:"viewer_id"`
	ViewedAt time.Time `json:"viewed_at"`
}

// StoryViewList is the exact response shape for GET /v1/stories/{id}/views.
type StoryViewList struct {
	Items []StoryView `json:"items"`
}

// CreateStory verifies a caller-owned "story" upload and stores it for 24 hours.
func (s *Service) CreateStory(ctx context.Context, callerID string, input CreateStoryRequest) (*Story, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, ErrInvalidRequest
	}
	if input.Kind != "image" && input.Kind != "video" {
		return nil, ErrInvalidRequest
	}
	if input.Audience != "public" && input.Audience != "followers" {
		return nil, ErrInvalidRequest
	}
	if input.StorageKey == "" {
		return nil, ErrInvalidRequest
	}
	if err := s.verifyPublicMediaObject(ctx, caller, input.StorageKey, input.Kind, "story"); err != nil {
		return nil, err
	}

	story := &Story{
		AuthorID:   caller.String(),
		StorageKey: input.StorageKey,
		Kind:       input.Kind,
		Audience:   input.Audience,
		Viewed:     false,
		URL:        s.publicURL(input.StorageKey),
	}
	var id uuid.UUID
	err = s.DB.Pool.QueryRow(ctx, `
		INSERT INTO stories (author_id, storage_key, kind, audience, expires_at)
		VALUES ($1, $2, $3, $4, now() + interval '24 hours')
		RETURNING id, created_at, expires_at`,
		caller, input.StorageKey, input.Kind, input.Audience,
	).Scan(&id, &story.CreatedAt, &story.ExpiresAt)
	if err != nil {
		return nil, fmt.Errorf("insert story: %w", err)
	}
	story.ID = id.String()
	return story, nil
}

// StoriesFeed returns non-expired stories from the caller and accepted
// followees, grouped by author. Blocks hide stories in both directions.
func (s *Service) StoriesFeed(ctx context.Context, callerID string) (*StoryFeed, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, ErrInvalidRequest
	}

	rows, err := s.DB.Pool.Query(ctx, `
		SELECT s.id, s.author_id, s.storage_key, s.kind, s.audience,
		       s.created_at, s.expires_at,
		       EXISTS (
		           SELECT 1 FROM story_views v
		           WHERE v.story_id = s.id AND v.viewer_id = $1)
		FROM stories s
		JOIN users u ON u.id = s.author_id
		JOIN (
		    SELECT author_id, max(created_at) AS latest
		    FROM stories WHERE expires_at > now() GROUP BY author_id
		) g ON g.author_id = s.author_id
		WHERE s.expires_at > now()
		  AND u.status <> 'deleted'
		  AND (
		      s.author_id = $1
		      OR s.audience = 'public'
		      OR EXISTS (
		          SELECT 1 FROM follows f
		          WHERE f.follower_id = $1 AND f.followee_id = s.author_id
		            AND f.status = 'accepted'))
		  AND NOT EXISTS (
		      SELECT 1 FROM blocks b
		      WHERE (b.blocker_id = $1 AND b.blocked_id = s.author_id)
		         OR (b.blocker_id = s.author_id AND b.blocked_id = $1))
		ORDER BY g.latest DESC, s.author_id, s.created_at DESC, s.id DESC`, caller)
	if err != nil {
		return nil, fmt.Errorf("list stories: %w", err)
	}
	defer rows.Close()

	feed := &StoryFeed{Items: []StoryGroup{}}
	indexByAuthor := make(map[uuid.UUID]int)
	for rows.Next() {
		story, err := scanStory(rows)
		if err != nil {
			return nil, err
		}
		author, err := uuid.Parse(story.AuthorID)
		if err != nil {
			return nil, ErrNotFound
		}
		index, ok := indexByAuthor[author]
		if !ok {
			index = len(feed.Items)
			indexByAuthor[author] = index
			feed.Items = append(feed.Items, StoryGroup{AuthorID: story.AuthorID, Stories: []Story{}})
		}
		story.URL = s.publicURL(story.StorageKey)
		feed.Items[index].Stories = append(feed.Items[index].Stories, *story)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate stories: %w", err)
	}
	return feed, nil
}

// ViewStory records an idempotent view when Section 9.3 permits the read.
func (s *Service) ViewStory(ctx context.Context, callerID, id string) error {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return ErrInvalidRequest
	}
	storyID, err := uuid.Parse(id)
	if err != nil {
		return ErrNotFound
	}
	story, err := s.loadReadableStory(ctx, caller, storyID)
	if err != nil {
		return err
	}
	if _, err := s.DB.Pool.Exec(ctx, `
		INSERT INTO story_views (story_id, viewer_id) VALUES ($1, $2)
		ON CONFLICT (story_id, viewer_id) DO NOTHING`, story.ID, caller); err != nil {
		return fmt.Errorf("record story view: %w", err)
	}
	return nil
}

// StoryViews lists viewers of one of the caller's stories.
func (s *Service) StoryViews(ctx context.Context, callerID, id string) (*StoryViewList, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, ErrInvalidRequest
	}
	storyID, err := uuid.Parse(id)
	if err != nil {
		return nil, ErrNotFound
	}

	var owned bool
	err = s.DB.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM stories WHERE id = $1 AND author_id = $2)`,
		storyID, caller).Scan(&owned)
	if err != nil {
		return nil, fmt.Errorf("check story ownership: %w", err)
	}
	if !owned {
		return nil, ErrNotFound
	}

	rows, err := s.DB.Pool.Query(ctx, `
		SELECT viewer_id, viewed_at FROM story_views
		WHERE story_id = $1 ORDER BY viewed_at DESC, viewer_id`, storyID)
	if err != nil {
		return nil, fmt.Errorf("list story views: %w", err)
	}
	defer rows.Close()

	result := &StoryViewList{Items: []StoryView{}}
	for rows.Next() {
		var viewerID uuid.UUID
		var view StoryView
		if err := rows.Scan(&viewerID, &view.ViewedAt); err != nil {
			return nil, fmt.Errorf("scan story view: %w", err)
		}
		view.ViewerID = viewerID.String()
		result.Items = append(result.Items, view)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate story views: %w", err)
	}
	return result, nil
}

// DeleteStory removes a story owned by the caller. Views cascade with it.
func (s *Service) DeleteStory(ctx context.Context, callerID, id string) error {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return ErrInvalidRequest
	}
	storyID, err := uuid.Parse(id)
	if err != nil {
		return ErrNotFound
	}
	tag, err := s.DB.Pool.Exec(ctx, `DELETE FROM stories WHERE id = $1 AND author_id = $2`, storyID, caller)
	if err != nil {
		return fmt.Errorf("delete story: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// loadReadableStory applies the Section 9.3 story matrix: non-expired, public
// or accepted follower or self, and not blocked in either direction.
func (s *Service) loadReadableStory(ctx context.Context, caller, storyID uuid.UUID) (*Story, error) {
	story, err := scanStory(s.DB.Pool.QueryRow(ctx, `
		SELECT s.id, s.author_id, s.storage_key, s.kind, s.audience,
		       s.created_at, s.expires_at,
		       EXISTS (
		           SELECT 1 FROM story_views v
		           WHERE v.story_id = s.id AND v.viewer_id = $1)
		FROM stories s JOIN users u ON u.id = s.author_id
		WHERE s.id = $2 AND s.expires_at > now() AND u.status <> 'deleted'
		  AND (
		      s.author_id = $1
		      OR s.audience = 'public'
		      OR EXISTS (
		          SELECT 1 FROM follows f
		          WHERE f.follower_id = $1 AND f.followee_id = s.author_id
		            AND f.status = 'accepted'))
		  AND NOT EXISTS (
		      SELECT 1 FROM blocks b
		      WHERE (b.blocker_id = $1 AND b.blocked_id = s.author_id)
		         OR (b.blocker_id = s.author_id AND b.blocked_id = $1))`, caller, storyID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return story, nil
}

func scanStory(row rowScanner) (*Story, error) {
	story := &Story{}
	var id, authorID uuid.UUID
	err := row.Scan(&id, &authorID, &story.StorageKey, &story.Kind, &story.Audience,
		&story.CreatedAt, &story.ExpiresAt, &story.Viewed)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("scan story: %w", err)
	}
	story.ID = id.String()
	story.AuthorID = authorID.String()
	return story, nil
}
