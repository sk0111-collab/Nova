// Package media implements the encrypted-attachment endpoints from Section 8.6.
// The service stores only ciphertext locations and sizes; media keys and
// plaintext never reach the API.
package media

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/platform"
)

// Section 8.6 caps ciphertext at 100 MiB; the database enforces the same bound.
const (
	MaxAttachmentBytes = 100 << 20
	UploadURLTTL       = 15 * time.Minute
	DownloadURLTTL     = 5 * time.Minute
)

// Sentinel errors are mapped to public HTTP responses by the handler.
var (
	ErrInvalidRequest = errors.New("invalid attachment request")
	ErrNotFound       = errors.New("attachment not found")
	ErrTooLarge       = errors.New("attachment is too large")
	ErrUploadSize     = errors.New("stored object size does not match the declared size")
)

// Attachment is the metadata the API is allowed to know about a blob.
type Attachment struct {
	ID             uuid.UUID
	UploaderUserID uuid.UUID
	ConversationID uuid.UUID
	StorageKey     string
	SizeBytes      int64
	Status         string
	CreatedAt      time.Time
	ExpiresAt      time.Time
}

// Service owns attachment metadata and delegates blob operations to platform.Blob.
type Service struct {
	DB   *db.DB
	Blob platform.Blob
}

// NewService builds the attachment service.
func NewService(database *db.DB, blob platform.Blob) *Service {
	return &Service{DB: database, Blob: blob}
}

// Create records a pending attachment and returns a presigned PUT URL. The
// caller must be an active member of the conversation (Section 9.3).
func (s *Service) Create(ctx context.Context, callerID, conversationID string, size int64) (*Attachment, string, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, "", ErrInvalidRequest
	}
	conversation, err := uuid.Parse(conversationID)
	if err != nil {
		return nil, "", ErrNotFound
	}
	if size <= 0 {
		return nil, "", ErrInvalidRequest
	}
	if size > MaxAttachmentBytes {
		return nil, "", ErrTooLarge
	}

	var member bool
	if err := s.DB.Pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM conversation_members
			WHERE conversation_id = $1 AND user_id = $2 AND left_at IS NULL
		)`, conversation, caller).Scan(&member); err != nil {
		return nil, "", fmt.Errorf("check conversation membership: %w", err)
	}
	if !member {
		return nil, "", ErrNotFound
	}

	id := uuid.NewString()
	attachment := &Attachment{
		ID:             uuid.MustParse(id),
		UploaderUserID: caller,
		ConversationID: conversation,
		StorageKey:     "att/" + id,
		SizeBytes:      size,
		Status:         "pending",
	}
	if err := s.DB.Pool.QueryRow(ctx, `
		INSERT INTO attachments (id, uploader_user_id, conversation_id, storage_key, size_bytes)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING created_at, expires_at`,
		id, caller, conversation, attachment.StorageKey, size,
	).Scan(&attachment.CreatedAt, &attachment.ExpiresAt); err != nil {
		return nil, "", fmt.Errorf("insert attachment: %w", err)
	}

	url, err := s.Blob.PresignPut(ctx, attachment.StorageKey, UploadURLTTL)
	if err != nil {
		return nil, "", err
	}
	return attachment, url, nil
}

// Complete verifies the uploaded object's size and marks the row uploaded.
// Only the uploader may complete an attachment (Section 9.3).
func (s *Service) Complete(ctx context.Context, callerID, id string) error {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return ErrInvalidRequest
	}
	attachmentID, err := uuid.Parse(id)
	if err != nil {
		return ErrNotFound
	}

	var storageKey string
	var size int64
	var status string
	if err := s.DB.Pool.QueryRow(ctx, `
		SELECT storage_key, size_bytes, status FROM attachments
		WHERE id = $1 AND uploader_user_id = $2`,
		attachmentID, caller,
	).Scan(&storageKey, &size, &status); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("load attachment: %w", err)
	}
	if status == "uploaded" {
		return nil
	}

	actual, err := s.Blob.Size(ctx, storageKey)
	if err != nil {
		return ErrUploadSize
	}
	if actual != size {
		return ErrUploadSize
	}

	if _, err := s.DB.Pool.Exec(ctx, `
		UPDATE attachments SET status = 'uploaded'
		WHERE id = $1 AND uploader_user_id = $2 AND status = 'pending'`,
		attachmentID, caller,
	); err != nil {
		return fmt.Errorf("complete attachment: %w", err)
	}
	return nil
}

// Get returns attachment metadata and a presigned GET URL for any active
// member of the conversation. Non-members get the same 404 as missing rows.
func (s *Service) Get(ctx context.Context, callerID, id string) (*Attachment, string, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, "", ErrInvalidRequest
	}
	attachmentID, err := uuid.Parse(id)
	if err != nil {
		return nil, "", ErrNotFound
	}

	attachment := &Attachment{}
	if err := s.DB.Pool.QueryRow(ctx, `
		SELECT a.id, a.uploader_user_id, a.conversation_id, a.storage_key,
		       a.size_bytes, a.status, a.created_at, a.expires_at
		FROM attachments a
		WHERE a.id = $1
		  AND EXISTS(
		      SELECT 1 FROM conversation_members cm
		      WHERE cm.conversation_id = a.conversation_id
		        AND cm.user_id = $2 AND cm.left_at IS NULL
		  )`,
		attachmentID, caller,
	).Scan(
		&attachment.ID, &attachment.UploaderUserID, &attachment.ConversationID,
		&attachment.StorageKey, &attachment.SizeBytes, &attachment.Status,
		&attachment.CreatedAt, &attachment.ExpiresAt,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, "", ErrNotFound
		}
		return nil, "", fmt.Errorf("load attachment: %w", err)
	}

	url, err := s.Blob.PresignGet(ctx, attachment.StorageKey, DownloadURLTTL)
	if err != nil {
		return nil, "", err
	}
	return attachment, url, nil
}
