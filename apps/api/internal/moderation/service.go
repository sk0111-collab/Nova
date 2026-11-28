// Package moderation implements user reports and admin report handling from
// NOVA_BUILD_SPEC.md Sections 8.10 and 8.11. Private message content is never
// fetched or verified by the server: message evidence is only what the
// reporting user chose to submit.
package moderation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/nova/nova/apps/api/internal/db"
)

// ErrTargetNotFound is returned when a non-message report target does not
// exist. Message targets are opaque to the server and are never looked up.
var ErrTargetNotFound = errors.New("report target not found")

// ReportInput is the validated, user-submitted report payload. Evidence is
// stored verbatim and never enriched from private conversation data.
type ReportInput struct {
	ReporterID uuid.UUID
	TargetType string
	TargetID   uuid.UUID
	Reason     string
	Details    string
	Evidence   []byte // JSON object from the reporting client, or nil
}

// Report is the response shape for a created report.
type Report struct {
	ID        uuid.UUID `json:"id"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

// Service owns the reports table.
type Service struct {
	DB *db.DB
}

// NewService constructs the moderation service.
func NewService(database *db.DB) *Service {
	return &Service{DB: database}
}

// Create stores a report. Public social targets are checked for existence
// without loading their content; message targets intentionally skip that
// check so the server never touches private messages.
func (s *Service) Create(ctx context.Context, input ReportInput) (*Report, error) {
	if input.TargetType != "message" {
		exists, err := s.targetExists(ctx, input.TargetType, input.TargetID)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, ErrTargetNotFound
		}
	}
	var (
		id        uuid.UUID
		status    string
		createdAt time.Time
	)
	err := s.DB.Pool.QueryRow(ctx, `
		INSERT INTO reports (reporter_id, target_type, target_id, reason, details, evidence)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb)
		RETURNING id, status, created_at`,
		input.ReporterID, input.TargetType, input.TargetID, input.Reason,
		nullableDetails(input.Details), nullableJSON(input.Evidence)).
		Scan(&id, &status, &createdAt)
	if err != nil {
		return nil, fmt.Errorf("insert report: %w", err)
	}
	return &Report{ID: id, Status: status, CreatedAt: createdAt}, nil
}

func (s *Service) targetExists(ctx context.Context, targetType string, id uuid.UUID) (bool, error) {
	queries := map[string]string{
		"user":    `SELECT EXISTS(SELECT 1 FROM users WHERE id = $1)`,
		"post":    `SELECT EXISTS(SELECT 1 FROM posts WHERE id = $1 AND deleted_at IS NULL)`,
		"comment": `SELECT EXISTS(SELECT 1 FROM comments WHERE id = $1 AND deleted_at IS NULL)`,
		"story":   `SELECT EXISTS(SELECT 1 FROM stories WHERE id = $1 AND expires_at > now())`,
	}
	query, ok := queries[targetType]
	if !ok {
		return false, fmt.Errorf("unsupported report target type %q", targetType)
	}
	var exists bool
	if err := s.DB.Pool.QueryRow(ctx, query, id).Scan(&exists); err != nil {
		return false, fmt.Errorf("check report target: %w", err)
	}
	return exists, nil
}

func nullableDetails(details string) any {
	if details == "" {
		return nil
	}
	return details
}

func nullableJSON(value []byte) any {
	if len(value) == 0 {
		return nil
	}
	return string(value)
}
