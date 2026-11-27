package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// MaxCiphertextBytes is the database CHECK limit on message_envelopes.
const MaxCiphertextBytes = 65536

// Additional send errors.
var (
	ErrDeviceMismatch = errors.New("recipient devices do not match conversation membership")
	ErrConflict       = errors.New("message idempotency conflict")
	ErrMessageInvalid = errors.New("invalid message request")
)

// DeviceMismatchError carries the exact missing/extra device sets required by
// Section 8.5 step 5.
type DeviceMismatchError struct {
	Missing []string
	Extra   []string
}

func (e *DeviceMismatchError) Error() string {
	return ErrDeviceMismatch.Error()
}

// Unwrap makes errors.Is(err, ErrDeviceMismatch) work.
func (e *DeviceMismatchError) Unwrap() error { return ErrDeviceMismatch }

// EnvelopeInput is one recipient device's opaque ciphertext.
type EnvelopeInput struct {
	RecipientDeviceID string
	EnvelopeType      int16
	Ciphertext        []byte
}

// SendRequest is the POST /messages payload.
type SendRequest struct {
	ConversationID  string
	SenderDeviceID  string
	ClientMessageID string
	Envelopes       []EnvelopeInput
}

// SendResult is the POST /messages 201 body.
type SendResult struct {
	MessageID string    `json:"message_id"`
	CreatedAt time.Time `json:"created_at"`
}

// EnvelopeEvent is written to outbox and passed to the immediate-delivery
// hook after a message commits.
type EnvelopeEvent struct {
	EnvelopeID        string `json:"envelope_id"`
	RecipientDeviceID string `json:"recipient_device_id"`
	ConversationID    string `json:"conversation_id"`
	MessageID         string `json:"message_id"`
}

// EnvelopeHook performs immediate realtime delivery. The outbox is the
// guaranteed fallback when this hook is unavailable or fails.
type EnvelopeHook interface {
	EnvelopeCreated(ctx context.Context, event EnvelopeEvent) error
}

// NoopEnvelopeHook discards immediate-delivery notifications.
type NoopEnvelopeHook struct{}

// EnvelopeCreated implements EnvelopeHook.
func (NoopEnvelopeHook) EnvelopeCreated(context.Context, EnvelopeEvent) error { return nil }

// SetEnvelopeHook installs a delivery hook after construction.
func (s *Service) SetEnvelopeHook(hook EnvelopeHook) {
	if hook == nil {
		hook = NoopEnvelopeHook{}
	}
	s.envelopes = hook
}

// Send validates and stores a message and its per-device envelopes in one
// transaction, following the eight steps of Section 8.5.
func (s *Service) Send(ctx context.Context, callerID, sessionID string, req SendRequest) (*SendResult, error) {
	caller, err := uuid.Parse(callerID)
	if err != nil {
		return nil, ErrMessageInvalid
	}
	conversationID, err := uuid.Parse(req.ConversationID)
	if err != nil {
		return nil, ErrNotFound
	}
	senderDevice, err := uuid.Parse(req.SenderDeviceID)
	if err != nil {
		return nil, ErrMessageInvalid
	}
	clientMessageID, err := uuid.Parse(req.ClientMessageID)
	if err != nil {
		return nil, ErrMessageInvalid
	}

	// Step 1: the sending device belongs to the caller, is active, and is
	// bound to the current session.
	var deviceOwner uuid.UUID
	var deviceStatus string
	var deviceSession uuid.UUID
	if err := s.DB.Pool.QueryRow(ctx, `
		SELECT user_id, status, session_id FROM devices WHERE id = $1`, senderDevice).
		Scan(&deviceOwner, &deviceStatus, &deviceSession); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("load sender device: %w", err)
	}
	if deviceOwner != caller || deviceStatus != "active" || deviceSession.String() != sessionID {
		return nil, ErrNotFound
	}

	// Step 2: the caller is an active member.
	var member bool
	if err := s.DB.Pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM conversation_members
			WHERE conversation_id = $1 AND user_id = $2 AND left_at IS NULL
		)`, conversationID, caller).Scan(&member); err != nil {
		return nil, fmt.Errorf("check membership: %w", err)
	}
	if !member {
		return nil, ErrNotFound
	}

	// Step 3: direct chats require no block in either direction.
	var convType string
	if err := s.DB.Pool.QueryRow(ctx,
		`SELECT type FROM conversations WHERE id = $1`, conversationID).Scan(&convType); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("load conversation: %w", err)
	}
	if convType == "direct" {
		var blocked bool
		if err := s.DB.Pool.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM blocks b
				JOIN conversation_members cm ON cm.conversation_id = $1
				  AND cm.user_id <> $2 AND cm.left_at IS NULL
				WHERE (b.blocker_id = $2 AND b.blocked_id = cm.user_id)
				   OR (b.blocker_id = cm.user_id AND b.blocked_id = $2)
			)`, conversationID, caller).Scan(&blocked); err != nil {
			return nil, fmt.Errorf("check block relationship: %w", err)
		}
		if blocked {
			return nil, ErrNotFound
		}
	}

	if err := validateEnvelopes(req.Envelopes); err != nil {
		return nil, err
	}

	// Step 4: expected recipient devices.
	expected, err := s.expectedDevices(ctx, conversationID, senderDevice)
	if err != nil {
		return nil, err
	}

	// Step 5: exact set equality, with actionable details for the client.
	supplied := make(map[uuid.UUID]bool, len(req.Envelopes))
	for _, envelope := range req.Envelopes {
		id, err := uuid.Parse(envelope.RecipientDeviceID)
		if err != nil {
			return nil, ErrMessageInvalid
		}
		supplied[id] = true
	}
	missing := make([]string, 0)
	extra := make([]string, 0)
	for id := range expected {
		if !supplied[id] {
			missing = append(missing, id.String())
		}
	}
	for id := range supplied {
		if !expected[id] {
			extra = append(extra, id.String())
		}
	}
	if len(missing) > 0 || len(extra) > 0 {
		sort.Strings(missing)
		sort.Strings(extra)
		return nil, &DeviceMismatchError{Missing: missing, Extra: extra}
	}

	// Step 6: idempotency by (sender_device_id, client_message_id).
	existing, err := s.existingMessage(ctx, senderDevice, clientMessageID)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		same, err := s.sameEnvelopes(ctx, existing.MessageID, req.Envelopes)
		if err != nil {
			return nil, err
		}
		if !same {
			return nil, ErrConflict
		}
		return &SendResult{MessageID: existing.MessageID, CreatedAt: existing.CreatedAt}, nil
	}

	// Step 7: insert metadata, envelopes, receipts, and outbox events in one
	// transaction. A concurrent duplicate send is handled by re-reading the
	// existing row below.
	messageID := uuid.New()
	var createdAt time.Time
	var recipients []uuid.UUID
	events := make([]EnvelopeEvent, 0, len(req.Envelopes))
	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			INSERT INTO messages (id, conversation_id, sender_user_id, sender_device_id, client_message_id)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (sender_device_id, client_message_id) DO NOTHING
			RETURNING id, created_at`, messageID, conversationID, caller, senderDevice, clientMessageID).
			Scan(&messageID, &createdAt); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return errDuplicateMessage
			}
			return fmt.Errorf("insert message: %w", err)
		}

		recipients, err = memberUsers(ctx, tx, conversationID, caller)
		if err != nil {
			return err
		}
		for _, userID := range recipients {
			if _, err := tx.Exec(ctx, `
				INSERT INTO message_receipts (message_id, recipient_user_id)
				VALUES ($1, $2) ON CONFLICT DO NOTHING`, messageID, userID); err != nil {
				return fmt.Errorf("insert message receipt: %w", err)
			}
		}

		for _, envelope := range req.Envelopes {
			recipient, err := uuid.Parse(envelope.RecipientDeviceID)
			if err != nil {
				return ErrMessageInvalid
			}
			envelopeID := uuid.New()
			tag, err := tx.Exec(ctx, `
				INSERT INTO message_envelopes (
					id, message_id, conversation_id, recipient_user_id,
					recipient_device_id, envelope_type, ciphertext
				) SELECT $1, $2, $3, cm.user_id, $4, $5, $6
				  FROM conversation_members cm
				  JOIN devices d ON d.user_id = cm.user_id
				 WHERE cm.conversation_id = $3 AND cm.left_at IS NULL
				   AND d.id = $4 AND d.status = 'active'`, envelopeID, messageID,
				conversationID, recipient, envelope.EnvelopeType, envelope.Ciphertext)
			if err != nil {
				return fmt.Errorf("insert message envelope: %w", err)
			}
			if tag.RowsAffected() != 1 {
				return ErrMessageInvalid
			}
			payload, err := json.Marshal(EnvelopeEvent{
				EnvelopeID: envelopeID.String(), RecipientDeviceID: recipient.String(),
				ConversationID: conversationID.String(), MessageID: messageID.String(),
			})
			if err != nil {
				return fmt.Errorf("encode envelope event: %w", err)
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO outbox (topic, payload) VALUES ('envelope.created', $1)`, payload); err != nil {
				return fmt.Errorf("queue envelope event: %w", err)
			}
			events = append(events, EnvelopeEvent{
				EnvelopeID: envelopeID.String(), RecipientDeviceID: recipient.String(),
				ConversationID: conversationID.String(), MessageID: messageID.String(),
			})
		}
		return nil
	})
	if errors.Is(err, errDuplicateMessage) {
		existing, err := s.existingMessage(ctx, senderDevice, clientMessageID)
		if err != nil {
			return nil, err
		}
		if existing == nil {
			return nil, ErrConflict
		}
		same, err := s.sameEnvelopes(ctx, existing.MessageID, req.Envelopes)
		if err != nil {
			return nil, err
		}
		if !same {
			return nil, ErrConflict
		}
		return &SendResult{MessageID: existing.MessageID, CreatedAt: existing.CreatedAt}, nil
	}
	if err != nil {
		return nil, err
	}

	// Step 8: best-effort immediate delivery; the outbox is authoritative.
	for _, event := range events {
		_ = s.envelopes.EnvelopeCreated(ctx, event)
	}
	// Push only announces that something arrived. No message content, sender,
	// or conversation id crosses this boundary (Section 8.8).
	for _, recipient := range recipients {
		_ = s.pushes.NotifyNewMessage(ctx, recipient.String())
	}
	return &SendResult{MessageID: messageID.String(), CreatedAt: createdAt}, nil
}

var errDuplicateMessage = errors.New("duplicate message")

type existingRow struct {
	MessageID string
	CreatedAt time.Time
}

func (s *Service) existingMessage(ctx context.Context, senderDevice, clientMessageID uuid.UUID) (*existingRow, error) {
	var row existingRow
	var id uuid.UUID
	err := s.DB.Pool.QueryRow(ctx, `
		SELECT id, created_at FROM messages
		WHERE sender_device_id = $1 AND client_message_id = $2`, senderDevice, clientMessageID).
		Scan(&id, &row.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load existing message: %w", err)
	}
	row.MessageID = id.String()
	return &row, nil
}

func (s *Service) sameEnvelopes(ctx context.Context, messageID string, supplied []EnvelopeInput) (bool, error) {
	id, err := uuid.Parse(messageID)
	if err != nil {
		return false, ErrMessageInvalid
	}
	rows, err := s.DB.Pool.Query(ctx, `
		SELECT recipient_device_id, envelope_type, ciphertext FROM message_envelopes
		WHERE message_id = $1`, id)
	if err != nil {
		return false, fmt.Errorf("load existing envelopes: %w", err)
	}
	defer rows.Close()
	existing := make([]EnvelopeInput, 0, len(supplied))
	for rows.Next() {
		var recipient uuid.UUID
		var envelope EnvelopeInput
		if err := rows.Scan(&recipient, &envelope.EnvelopeType, &envelope.Ciphertext); err != nil {
			return false, fmt.Errorf("scan existing envelope: %w", err)
		}
		envelope.RecipientDeviceID = recipient.String()
		existing = append(existing, envelope)
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("iterate existing envelopes: %w", err)
	}
	if len(existing) != len(supplied) {
		return false, nil
	}
	key := func(e EnvelopeInput) string {
		return fmt.Sprintf("%s|%d|%x", e.RecipientDeviceID, e.EnvelopeType, e.Ciphertext)
	}
	left := make([]string, 0, len(existing))
	right := make([]string, 0, len(supplied))
	for _, envelope := range existing {
		left = append(left, key(envelope))
	}
	for _, envelope := range supplied {
		right = append(right, key(envelope))
	}
	sort.Strings(left)
	sort.Strings(right)
	for i := range left {
		if left[i] != right[i] {
			return false, nil
		}
	}
	return true, nil
}

func (s *Service) expectedDevices(ctx context.Context, conversationID, senderDevice uuid.UUID) (map[uuid.UUID]bool, error) {
	rows, err := s.DB.Pool.Query(ctx, `
		SELECT d.id
		FROM conversation_members cm
		JOIN devices d ON d.user_id = cm.user_id AND d.status = 'active'
		WHERE cm.conversation_id = $1 AND cm.left_at IS NULL
		  AND d.id <> $2`, conversationID, senderDevice)
	if err != nil {
		return nil, fmt.Errorf("query expected devices: %w", err)
	}
	defer rows.Close()
	expected := make(map[uuid.UUID]bool)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan expected device: %w", err)
		}
		expected[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate expected devices: %w", err)
	}
	return expected, nil
}

func memberUsers(ctx context.Context, tx pgx.Tx, conversationID, exclude uuid.UUID) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `
		SELECT user_id FROM conversation_members
		WHERE conversation_id = $1 AND left_at IS NULL AND user_id <> $2`, conversationID, exclude)
	if err != nil {
		return nil, fmt.Errorf("query member users: %w", err)
	}
	defer rows.Close()
	users := make([]uuid.UUID, 0)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan member user: %w", err)
		}
		users = append(users, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate member users: %w", err)
	}
	return users, nil
}

func validateEnvelopes(envelopes []EnvelopeInput) error {
	if len(envelopes) == 0 {
		return ErrMessageInvalid
	}
	for _, envelope := range envelopes {
		if envelope.EnvelopeType < 1 || envelope.EnvelopeType > 3 {
			return ErrMessageInvalid
		}
		if len(envelope.Ciphertext) == 0 || len(envelope.Ciphertext) > MaxCiphertextBytes {
			return ErrMessageInvalid
		}
	}
	return nil
}
