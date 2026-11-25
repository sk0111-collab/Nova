// Package media implements encrypted attachments (Section 8.6) and public
// social media uploads (Section 8.7). The attachment half stores only
// ciphertext locations and sizes; media keys and plaintext never reach the API.
package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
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

	// Public media limits from Section 8.7; the key carries the declared size.
	MaxPublicImageBytes = 10 << 20
	MaxPublicVideoBytes = 100 << 20
	publicReadPrefix    = 32
)

// Sentinel errors are mapped to public HTTP responses by the handler.
var (
	ErrInvalidRequest = errors.New("invalid attachment request")
	ErrNotFound       = errors.New("attachment not found")
	ErrTooLarge       = errors.New("attachment is too large")
	ErrUploadSize     = errors.New("stored object size does not match the declared size")

	ErrPublicMediaInvalid      = errors.New("invalid public media request")
	ErrPublicMediaNotFound     = errors.New("public media object not found")
	ErrPublicMediaTypeMismatch = errors.New("public media type mismatch")
	ErrPublicMediaSizeMismatch = errors.New("public media size mismatch")
)

// PublicBlob is the public-bucket boundary for social media uploads. The
// service sees presigned PUT URLs, metadata, and a bounded header read only.
type PublicBlob interface {
	PresignPublicPut(ctx context.Context, key, contentType string, ttl time.Duration) (string, error)
	PublicObject(ctx context.Context, key string) (contentType string, size int64, err error)
	PublicReadPrefix(ctx context.Context, key string, limit int64) ([]byte, error)
}

// PublicUpload is the exact response shape for POST /v1/media/upload.
type PublicUpload struct {
	UploadURL  string `json:"upload_url"`
	StorageKey string `json:"storage_key"`
}

// publicMediaType maps the four allowed declared types to their key extension,
// maximum size, and magic-byte signature.
type publicMediaType struct {
	ext      string
	maxBytes int64
}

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
	DB         *db.DB
	Blob       platform.Blob
	PublicBlob PublicBlob
}

// NewService builds the attachment service. It is unchanged so encrypted
// attachment callers keep their existing constructor.
func NewService(database *db.DB, blob platform.Blob) *Service {
	return &Service{DB: database, Blob: blob}
}

// NewPublicService builds the social media service backed by the public bucket.
func NewPublicService(database *db.DB, blob PublicBlob) *Service {
	return &Service{DB: database, PublicBlob: blob}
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

var publicMediaTypes = map[string]publicMediaType{
	"image/jpeg": {ext: "jpg", maxBytes: MaxPublicImageBytes},
	"image/png":  {ext: "png", maxBytes: MaxPublicImageBytes},
	"image/webp": {ext: "webp", maxBytes: MaxPublicImageBytes},
	"video/mp4":  {ext: "mp4", maxBytes: MaxPublicVideoBytes},
}

var publicMediaExtensions = map[string]string{
	"jpg":  "image/jpeg",
	"png":  "image/png",
	"webp": "image/webp",
	"mp4":  "video/mp4",
}

var publicPurposes = map[string]struct{}{
	"post":   {},
	"story":  {},
	"avatar": {},
}

// CreatePublicUpload returns a presigned PUT for a public-bucket object whose
// key encodes the owner, purpose, declared size, and declared type. No database
// row is needed: completion validates the declaration from the key alone.
// "avatar" here is an ordinary public upload; it never changes avatar_key.
func (s *Service) CreatePublicUpload(ctx context.Context, callerID, contentType string, size int64, purpose string) (*PublicUpload, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, ErrPublicMediaInvalid
	}
	mediaType, ok := publicMediaTypes[contentType]
	if !ok {
		return nil, ErrPublicMediaInvalid
	}
	if _, ok := publicPurposes[purpose]; !ok {
		return nil, ErrPublicMediaInvalid
	}
	if size <= 0 || size > mediaType.maxBytes {
		return nil, ErrPublicMediaInvalid
	}
	if s.PublicBlob == nil {
		return nil, fmt.Errorf("public blob is not configured")
	}

	key := fmt.Sprintf("media/%s/%s/%d/%s.%s", caller.String(), purpose, size, uuid.NewString(), mediaType.ext)
	url, err := s.PublicBlob.PresignPublicPut(ctx, key, contentType, UploadURLTTL)
	if err != nil {
		return nil, fmt.Errorf("presign public media upload: %w", err)
	}
	return &PublicUpload{UploadURL: url, StorageKey: key}, nil
}

// publicMediaDeclaration is the parsed, authenticated content of a public key.
type publicMediaDeclaration struct {
	owner       uuid.UUID
	purpose     string
	size        int64
	contentType string
}

// parsePublicMediaKey accepts only media/{userID}/{purpose}/{size}/{uuid}.{ext}.
// A foreign or malformed key is indistinguishable from a missing object.
func parsePublicMediaKey(callerID, storageKey string) (publicMediaDeclaration, error) {
	var declaration publicMediaDeclaration
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return declaration, ErrPublicMediaNotFound
	}
	parts := strings.Split(storageKey, "/")
	if len(parts) != 5 || parts[0] != "media" {
		return declaration, ErrPublicMediaNotFound
	}
	owner, err := uuid.Parse(parts[1])
	if err != nil || owner != caller {
		return declaration, ErrPublicMediaNotFound
	}
	if _, ok := publicPurposes[parts[2]]; !ok {
		return declaration, ErrPublicMediaNotFound
	}
	if parts[3] == "" || parts[3][0] == '0' {
		return declaration, ErrPublicMediaNotFound
	}
	for _, c := range parts[3] {
		if c < '0' || c > '9' {
			return declaration, ErrPublicMediaNotFound
		}
	}
	size, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil || size <= 0 {
		return declaration, ErrPublicMediaNotFound
	}
	fileName, ext, ok := strings.Cut(parts[4], ".")
	if !ok {
		return declaration, ErrPublicMediaNotFound
	}
	if _, err := uuid.Parse(fileName); err != nil {
		return declaration, ErrPublicMediaNotFound
	}
	contentType, ok := publicMediaExtensions[ext]
	if !ok {
		return declaration, ErrPublicMediaNotFound
	}
	if mediaType, ok := publicMediaTypes[contentType]; !ok || size > mediaType.maxBytes {
		return declaration, ErrPublicMediaInvalid
	}
	return publicMediaDeclaration{
		owner:       owner,
		purpose:     parts[2],
		size:        size,
		contentType: contentType,
	}, nil
}

// CompletePublicUpload checks the stored object's metadata and a bounded
// header against the declaration encoded in its key. The caller must own the
// key; another user's key returns the same 404 as a missing object.
func (s *Service) CompletePublicUpload(ctx context.Context, callerID, storageKey string) error {
	declaration, err := parsePublicMediaKey(callerID, storageKey)
	if err != nil {
		return err
	}
	if s.PublicBlob == nil {
		return fmt.Errorf("public blob is not configured")
	}

	contentType, size, err := s.PublicBlob.PublicObject(ctx, storageKey)
	if err != nil {
		return ErrPublicMediaNotFound
	}
	if contentType != declaration.contentType {
		return ErrPublicMediaTypeMismatch
	}
	if size != declaration.size {
		return ErrPublicMediaSizeMismatch
	}

	prefix, err := s.PublicBlob.PublicReadPrefix(ctx, storageKey, publicReadPrefix)
	if err != nil {
		return ErrPublicMediaNotFound
	}
	if !publicMagicMatches(declaration.contentType, prefix) {
		return ErrPublicMediaInvalid
	}
	return nil
}

func publicMagicMatches(contentType string, prefix []byte) bool {
	switch contentType {
	case "image/jpeg":
		return len(prefix) >= 3 && bytes.Equal(prefix[:3], []byte{0xff, 0xd8, 0xff})
	case "image/png":
		return len(prefix) >= 8 && bytes.Equal(prefix[:8], []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})
	case "image/webp":
		return len(prefix) >= 12 && string(prefix[:4]) == "RIFF" && string(prefix[8:12]) == "WEBP"
	case "video/mp4":
		return len(prefix) >= 8 && string(prefix[4:8]) == "ftyp"
	default:
		return false
	}
}
