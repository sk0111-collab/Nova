package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/db"
)

// pubMessage is the Redis pub/sub payload published to dev:{device_id}.
// Envelope events carry only the id; the receiving node loads the row from
// Postgres so ciphertext never travels through Redis (Section 10.4).
type pubMessage struct {
	Type       string          `json:"type"`
	EnvelopeID string          `json:"envelope_id,omitempty"`
	Frame      json.RawMessage `json:"frame,omitempty"`
}

// Publish sends a realtime event to every node subscribed for a device.
func (s *Server) Publish(ctx context.Context, deviceID string, msg pubMessage) error {
	payload, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return s.Redis.Publish(ctx, "dev:"+deviceID, payload).Err()
}

// PublishEnvelopeMessage publishes an envelope.created trigger to a device's
// Redis channel. It is shared by the API's immediate path (EnvelopeCreated)
// and the worker's outbox publisher so both emit an identical payload.
func PublishEnvelopeMessage(ctx context.Context, rdb *redis.Client, envelopeID, deviceID string) error {
	payload, err := json.Marshal(pubMessage{Type: frameEnvelope, EnvelopeID: envelopeID})
	if err != nil {
		return err
	}
	return rdb.Publish(ctx, "dev:"+deviceID, payload).Err()
}

// PublishEnvelope publishes an envelope.created trigger for a recipient device.
func (s *Server) PublishEnvelope(ctx context.Context, envelopeID, deviceID string) error {
	return PublishEnvelopeMessage(ctx, s.Redis, envelopeID, deviceID)
}

// PublishFrame publishes a ready-to-send server frame to a device (receipts,
// device events, presence, etc.).
func (s *Server) PublishFrame(ctx context.Context, deviceID string, f marshaledFrame) error {
	return s.Publish(ctx, deviceID, pubMessage{Type: "frame", Frame: json.RawMessage(f)})
}

// PublishFrameToDevices publishes a ready-to-send frame to every active device
// of a user. When excludeSessionID is non-empty, the device bound to that
// session is skipped (used for self-originated device events). Routing through
// Redis reaches sockets held by any API node (Section 10.4).
func PublishFrameToDevices(ctx context.Context, database *db.DB, rdb *redis.Client, userID, excludeSessionID string, frame []byte) error {
	user, err := uuid.Parse(userID)
	if err != nil {
		return err
	}
	query := `SELECT id FROM devices WHERE user_id = $1 AND status = 'active'`
	args := []any{user}
	if excludeSessionID != "" {
		exclude, err := uuid.Parse(excludeSessionID)
		if err != nil {
			return fmt.Errorf("parse excluded session: %w", err)
		}
		query += ` AND (session_id IS NULL OR session_id <> $2::uuid)`
		args = append(args, exclude)
	}
	rows, err := database.Pool.Query(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("query user devices: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var deviceID uuid.UUID
		if err := rows.Scan(&deviceID); err != nil {
			return fmt.Errorf("scan user device: %w", err)
		}
		payload, err := json.Marshal(pubMessage{Type: "frame", Frame: json.RawMessage(frame)})
		if err != nil {
			return fmt.Errorf("encode frame message: %w", err)
		}
		if err := rdb.Publish(ctx, "dev:"+deviceID.String(), payload).Err(); err != nil {
			return fmt.Errorf("publish frame to device %s: %w", deviceID, err)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate user devices: %w", err)
	}
	return nil
}

// Start subscribes this node to all device channels and routes messages to
// locally connected sockets. It must be called once before serving traffic.
func (s *Server) Start(ctx context.Context) error {
	pubsub := s.Redis.PSubscribe(ctx, "dev:*")
	if _, err := pubsub.Receive(ctx); err != nil {
		_ = pubsub.Close()
		return err
	}
	s.pubsub = pubsub
	go s.consume(ctx, pubsub)
	return nil
}

// Stop releases the node's Redis subscription.
func (s *Server) Stop() {
	if s.pubsub != nil {
		_ = s.pubsub.Close()
		s.pubsub = nil
	}
}

func (s *Server) consume(ctx context.Context, pubsub *redis.PubSub) {
	ch := pubsub.Channel()
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			s.route(ctx, msg.Channel, []byte(msg.Payload))
		}
	}
}

func (s *Server) route(ctx context.Context, channel string, payload []byte) {
	var msg pubMessage
	if err := json.Unmarshal(payload, &msg); err != nil {
		return
	}
	deviceID := strings.TrimPrefix(channel, "dev:")
	switch msg.Type {
	case frameEnvelope:
		if err := s.deliverEnvelope(ctx, deviceID, msg.EnvelopeID); err != nil &&
			s.Logger != nil {
			s.Logger.Error("pubsub envelope delivery failed", "device_id", deviceID, "error", err)
		}
	case "frame":
		if len(msg.Frame) > 0 {
			s.deliver(deviceID, marshaledFrame(msg.Frame))
		}
	}
}

// deliverEnvelope loads an envelope from Postgres and sends it to the local
// socket for a device. A missing socket or an already-acked envelope is a no-op.
func (s *Server) deliverEnvelope(ctx context.Context, deviceID, envelopeID string) error {
	id, err := uuid.Parse(envelopeID)
	if err != nil {
		return err
	}
	row := s.DB.Pool.QueryRow(ctx, `
		SELECT e.id, e.message_id, e.conversation_id, m.sender_user_id,
		       m.sender_device_id, e.envelope_type, e.ciphertext, e.created_at
		FROM message_envelopes e
		JOIN messages m ON m.id = e.message_id
		WHERE e.id = $1`, id)
	frameValue, err := scanEnvelope(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	s.deliver(deviceID, frame(frameValue))
	return nil
}
