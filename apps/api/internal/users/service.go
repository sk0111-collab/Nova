// Package users implements profile read/update endpoints from Section 8.2.
package users

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/db"
)

var (
	// ErrUserNotFound is returned when the authenticated account no longer exists.
	ErrUserNotFound = errors.New("user not found")
	// ErrInvalidPassword is returned when the deletion confirmation password
	// does not match the stored hash.
	ErrInvalidPassword = auth.ErrInvalidCredentials
)

// Identity is the subset of the auth service needed for account deletion.
type Identity interface {
	VerifyUserPassword(ctx context.Context, userID, password string) error
	RevokeAllUserSessions(ctx context.Context, userID string) error
}

// Patch is the set of allowed profile updates. Nil fields are left unchanged.
type Patch struct {
	DisplayName *string
	Bio         *string
	Visibility  *string
	Settings    *map[string]bool
}

// Profile is the response shape for GET/PATCH /users/me.
type Profile struct {
	ID            string          `json:"id"`
	Username      string          `json:"username"`
	Email         string          `json:"email"`
	EmailVerified bool            `json:"email_verified"`
	DisplayName   string          `json:"display_name"`
	Bio           string          `json:"bio"`
	AvatarKey     *string         `json:"avatar_key"`
	Visibility    string          `json:"visibility"`
	Settings      map[string]bool `json:"settings"`
	Counts        ProfileCounts   `json:"counts"`
	CreatedAt     time.Time       `json:"created_at"`
}

// ProfileCounts are the counters shown on the profile page.
type ProfileCounts struct {
	Followers int `json:"followers"`
	Following int `json:"following"`
	Posts     int `json:"posts"`
}

// Service owns profile reads and updates.
type Service struct {
	DB       *db.DB
	identity Identity
}

// NewService constructs a users service.
func NewService(database *db.DB, identity Identity) *Service {
	return &Service{DB: database, identity: identity}
}

// Active reports whether the user may use endpoints marked "S" in Section 8.
func (s *Service) Active(ctx context.Context, userID string) (bool, error) {
	id, ok := parseUserID(userID)
	if !ok {
		return false, nil
	}
	var active bool
	err := s.DB.Pool.QueryRow(ctx, `SELECT status = 'active' FROM users WHERE id = $1`, id).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check user status: %w", err)
	}
	return active, nil
}

// DeleteMe verifies the confirmation password, marks the account deleted, and
// revokes every session. The account_purge worker hard-deletes the row (and its
// cascaded data) after 30 days (Sections 8.2 and 13).
func (s *Service) DeleteMe(ctx context.Context, userID, password string) error {
	id, ok := parseUserID(userID)
	if !ok {
		return ErrUserNotFound
	}
	if err := s.identity.VerifyUserPassword(ctx, id.String(), password); err != nil {
		return err
	}
	if err := s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE users
			SET status = 'deleted', deleted_at = now(), updated_at = now()
			WHERE id = $1 AND status <> 'deleted'`, id)
		if err != nil {
			return fmt.Errorf("soft delete user: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrUserNotFound
		}
		return nil
	}); err != nil {
		return err
	}
	// Session revocation evicts the Redis cache and publishes session_revoked,
	// so existing access tokens are rejected immediately. Device teardown is
	// added with the devices package in P3.
	return s.identity.RevokeAllUserSessions(ctx, id.String())
}

// GetMe loads the caller's own profile, settings, and counters.
func (s *Service) GetMe(ctx context.Context, userID string) (*Profile, error) {
	id, err := uuid.Parse(userID)
	if err != nil {
		return nil, ErrUserNotFound
	}
	profile, err := s.load(ctx, s.DB.Pool, id)
	if err != nil {
		return nil, err
	}
	return profile, nil
}

// UpdateMe applies a profile patch and returns the updated profile.
func (s *Service) UpdateMe(ctx context.Context, userID string, patch Patch) (*Profile, error) {
	id, err := uuid.Parse(userID)
	if err != nil {
		return nil, ErrUserNotFound
	}
	if patch.DisplayName == nil && patch.Bio == nil && patch.Visibility == nil && patch.Settings == nil {
		return s.load(ctx, s.DB.Pool, id)
	}

	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if patch.Visibility != nil {
			if _, err := tx.Exec(ctx, `UPDATE users SET visibility = $1, updated_at = now() WHERE id = $2`, *patch.Visibility, id); err != nil {
				return fmt.Errorf("update visibility: %w", err)
			}
		}

		sets := []string{}
		args := []any{id}
		add := func(column string, value any) {
			args = append(args, value)
			sets = append(sets, fmt.Sprintf("%s = $%d", column, len(args)))
		}
		if patch.DisplayName != nil {
			add("display_name", *patch.DisplayName)
		}
		if patch.Bio != nil {
			add("bio", *patch.Bio)
		}
		if patch.Settings != nil {
			current, err := loadSettings(ctx, tx, id)
			if err != nil {
				return err
			}
			for key, value := range *patch.Settings {
				current[key] = value
			}
			encoded, err := json.Marshal(current)
			if err != nil {
				return fmt.Errorf("encode settings: %w", err)
			}
			add("settings", string(encoded))
		}
		if len(sets) > 0 {
			query := fmt.Sprintf(`UPDATE user_profiles SET %s WHERE user_id = $1`, joinSets(sets))
			if _, err := tx.Exec(ctx, query, args...); err != nil {
				return fmt.Errorf("update profile: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.load(ctx, s.DB.Pool, id)
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func loadSettings(ctx context.Context, q querier, id uuid.UUID) (map[string]bool, error) {
	var raw []byte
	if err := q.QueryRow(ctx, `SELECT settings FROM user_profiles WHERE user_id = $1`, id).Scan(&raw); err != nil {
		return nil, fmt.Errorf("load settings: %w", err)
	}
	settings := make(map[string]bool)
	if err := json.Unmarshal(raw, &settings); err != nil {
		return nil, fmt.Errorf("decode settings: %w", err)
	}
	return settings, nil
}

func joinSets(sets []string) string {
	result := sets[0]
	for _, set := range sets[1:] {
		result += ", " + set
	}
	return result
}

func parseUserID(raw string) (uuid.UUID, bool) {
	id, err := uuid.Parse(raw)
	return id, err == nil
}

func (s *Service) load(ctx context.Context, q querier, id uuid.UUID) (*Profile, error) {
	var (
		profile              Profile
		userID               uuid.UUID
		rawSettings          []byte
		createdAt            time.Time
		followers, following int
		posts                int
	)
	err := q.QueryRow(ctx, `
		SELECT u.id, u.username, u.email, u.email_verified_at IS NOT NULL,
		       u.visibility, u.created_at, p.display_name, p.bio, p.avatar_key, p.settings
		FROM users u JOIN user_profiles p ON p.user_id = u.id
		WHERE u.id = $1 AND u.status <> 'deleted'`, id).
		Scan(&userID, &profile.Username, &profile.Email, &profile.EmailVerified,
			&profile.Visibility, &createdAt, &profile.DisplayName, &profile.Bio,
			&profile.AvatarKey, &rawSettings)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load profile: %w", err)
	}
	if err := json.Unmarshal(rawSettings, &profile.Settings); err != nil {
		return nil, fmt.Errorf("decode profile settings: %w", err)
	}
	if err := q.QueryRow(ctx, `
		SELECT
		  (SELECT count(*) FROM follows WHERE followee_id = $1 AND status = 'accepted'),
		  (SELECT count(*) FROM follows WHERE follower_id = $1 AND status = 'accepted'),
		  (SELECT count(*) FROM posts WHERE author_id = $1 AND deleted_at IS NULL)`, id).
		Scan(&followers, &following, &posts); err != nil {
		return nil, fmt.Errorf("load profile counts: %w", err)
	}
	profile.ID = userID.String()
	profile.CreatedAt = createdAt
	profile.Counts = ProfileCounts{Followers: followers, Following: following, Posts: posts}
	return &profile, nil
}
