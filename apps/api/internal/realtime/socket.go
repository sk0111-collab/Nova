package realtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nova/nova/apps/api/internal/messaging"
)

const (
	// readLimit is the 128 KiB client-to-server frame limit from Section 10.1.
	readLimit = 128 << 10
	// writeTimeout bounds a single frame write so a stuck socket cannot block
	// its writer goroutine indefinitely.
	writeTimeout = 10 * time.Second
	// heartbeatTimeout closes a socket that has not received any frame in 60 s.
	heartbeatTimeout = 60 * time.Second
	// heartbeatCheck is how often the timeout is evaluated.
	heartbeatCheck = 5 * time.Second
)

// ServeWS upgrades the connection, consumes the single-use ticket, and runs
// the socket until either side closes it.
func (s *Server) ServeWS(w http.ResponseWriter, r *http.Request) {
	opts := &websocket.AcceptOptions{}
	if len(s.Origins) > 0 {
		opts.OriginPatterns = s.Origins
	}
	ws, err := websocket.Accept(w, r, opts)
	if err != nil {
		if s.Logger != nil {
			s.Logger.Debug("websocket upgrade failed", "error", err)
		}
		return
	}
	ws.SetReadLimit(readLimit)

	claims, err := s.consumeTicket(r.Context(), r.URL.Query().Get("ticket"))
	if err != nil {
		_ = ws.Close(closeInvalidTicket, "invalid ticket")
		return
	}
	s.serveConnection(r, ws, claims)
}

func (s *Server) serveConnection(r *http.Request, ws *websocket.Conn, claims *ticketClaims) {
	ctx := context.WithoutCancel(r.Context())
	c := &connection{
		deviceID: claims.DeviceID, userID: claims.UserID, sessionID: claims.SessionID,
		ws: ws, send: make(chan marshaledFrame, sendBuffer), done: make(chan struct{}),
	}
	if old := s.register(c); old != nil {
		old.close(closeReplaced, "new connection for device")
	}
	defer s.unregister(c)

	writerDone := make(chan struct{})
	go s.writeLoop(ctx, c, writerDone)

	lastFrame := &atomic.Int64{}
	lastFrame.Store(time.Now().UnixNano())
	heartbeatDone := make(chan struct{})
	go s.heartbeatLoop(c, lastFrame, heartbeatDone)

	c.enqueue(frame(helloFrame{
		Type: frameHello, DeviceID: c.deviceID, ServerTime: time.Now().UTC().Format(time.RFC3339Nano),
	}))
	// Draining is bounded and asynchronous: the hello goes out immediately, the
	// read loop can service heartbeats, and a connect storm cannot monopolize
	// the database pool that ticket creation also needs.
	go s.drainPending(ctx, c)

	for {
		_, data, err := ws.Read(ctx)
		if err != nil {
			code := websocket.CloseStatus(err)
			if code < 0 {
				code = websocket.StatusNormalClosure
			}
			c.close(code, "connection closed")
			break
		}
		lastFrame.Store(time.Now().UnixNano())
		s.touchPresence(ctx, c.userID)

		var inbound clientFrame
		if err := json.Unmarshal(data, &inbound); err != nil {
			c.enqueue(frame(simpleFrame{
				Type: frameError, Code: "invalid_frame", Message: "Malformed JSON frame",
			}))
			continue
		}
		switch inbound.Type {
		case "ping":
			c.enqueue(frame(pongFrame{Type: framePong}))
		case "ack":
			if err := s.handleAck(ctx, c, inbound.EnvelopeIDs); err != nil && s.Logger != nil {
				s.Logger.Error("ack failed", "device_id", c.deviceID, "error", err)
			}
		case "typing":
			// Typing relay is added with group messaging (P9); the server
			// intentionally ignores it for direct conversations in v1.
		default:
			// Unknown frame types are ignored for forward compatibility.
		}
	}
	<-writerDone
	<-heartbeatDone
}

func (s *Server) writeLoop(ctx context.Context, c *connection, done chan<- struct{}) {
	defer close(done)
	for {
		select {
		case <-c.done:
			return
		case payload := <-c.send:
			writeCtx, cancel := context.WithTimeout(ctx, writeTimeout)
			err := c.ws.Write(writeCtx, websocket.MessageText, payload)
			cancel()
			if err != nil {
				c.close(websocket.StatusInternalError, "write failed")
				return
			}
		}
	}
}

func (s *Server) heartbeatLoop(c *connection, lastFrame *atomic.Int64, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(heartbeatCheck)
	defer ticker.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-ticker.C:
			if time.Since(time.Unix(0, lastFrame.Load())) > heartbeatTimeout {
				c.close(closeHeartbeat, "heartbeat timeout")
				return
			}
		}
	}
}

// drainPending runs the connect-time backlog drain under a bounded slot and
// stops waiting as soon as the connection is gone.
func (s *Server) drainPending(ctx context.Context, c *connection) {
	slots, ok := s.acquireDrainSlot(c.done)
	if !ok {
		return
	}
	if slots != nil {
		defer func() { <-slots }()
	}
	select {
	case <-c.done:
		return
	default:
	}
	if err := s.drain(ctx, c); err != nil && s.Logger != nil {
		s.Logger.Error("envelope drain failed", "device_id", c.deviceID, "error", err)
	}
}

// drain sends all pending envelopes for a device ordered by creation time
// (Section 10.1 step 4).
func (s *Server) drain(ctx context.Context, c *connection) error {
	deviceID, err := uuid.Parse(c.deviceID)
	if err != nil {
		return err
	}
	rows, err := s.DB.Pool.Query(ctx, `
		SELECT e.id, e.message_id, e.conversation_id, m.sender_user_id,
		       m.sender_device_id, e.envelope_type, e.ciphertext, e.created_at
		FROM message_envelopes e
		JOIN messages m ON m.id = e.message_id
		WHERE e.recipient_device_id = $1
		ORDER BY e.created_at ASC, e.id ASC`, deviceID)
	if err != nil {
		return fmt.Errorf("query pending envelopes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		frameValue, err := scanEnvelope(rows)
		if err != nil {
			return err
		}
		c.enqueue(frame(frameValue))
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate pending envelopes: %w", err)
	}
	return nil
}

type envelopeScanner interface {
	Scan(dest ...any) error
}

func scanEnvelope(row envelopeScanner) (envelopeFrame, error) {
	var id, messageID, conversationID, senderUser, senderDevice uuid.UUID
	var envelopeType int16
	var ciphertext []byte
	var createdAt time.Time
	if err := row.Scan(&id, &messageID, &conversationID, &senderUser, &senderDevice,
		&envelopeType, &ciphertext, &createdAt); err != nil {
		return envelopeFrame{}, fmt.Errorf("scan envelope: %w", err)
	}
	return envelopeFrame{
		Type: frameEnvelope, EnvelopeID: id.String(), MessageID: messageID.String(),
		ConversationID: conversationID.String(), SenderUserID: senderUser.String(),
		SenderDeviceID: senderDevice.String(), EnvelopeType: envelopeType,
		Ciphertext: base64.StdEncoding.EncodeToString(ciphertext),
		CreatedAt:  createdAt.UTC().Format(time.RFC3339Nano),
	}, nil
}

// EnvelopeCreated implements the immediate realtime path: it publishes an
// envelope.created trigger to the recipient's Redis channel, which reaches
// every API node holding a socket for that device (Section 10.4). The outbox
// row written by messaging.Send is the guaranteed fallback if this path fails.
func (s *Server) EnvelopeCreated(ctx context.Context, event messaging.EnvelopeEvent) error {
	return s.PublishEnvelope(ctx, event.EnvelopeID, event.RecipientDeviceID)
}

// ackOutcome is one receipt produced by an ack.
type ackOutcome struct {
	messageID      uuid.UUID
	conversationID uuid.UUID
}

func (s *Server) handleAck(ctx context.Context, c *connection, envelopeIDs []string) error {
	ids := make([]uuid.UUID, 0, len(envelopeIDs))
	for _, raw := range envelopeIDs {
		id, err := uuid.Parse(raw)
		if err == nil {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	deviceID, err := uuid.Parse(c.deviceID)
	if err != nil {
		return err
	}
	userID, err := uuid.Parse(c.userID)
	if err != nil {
		return err
	}

	outcomes := make([]ackOutcome, 0, len(ids))
	err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			DELETE FROM message_envelopes
			WHERE id = ANY($1::uuid[]) AND recipient_device_id = $2
			RETURNING message_id, conversation_id`, ids, deviceID)
		if err != nil {
			return fmt.Errorf("delete acked envelopes: %w", err)
		}
		for rows.Next() {
			var outcome ackOutcome
			if err := rows.Scan(&outcome.messageID, &outcome.conversationID); err != nil {
				rows.Close()
				return fmt.Errorf("scan acked envelope: %w", err)
			}
			outcomes = append(outcomes, outcome)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("iterate acked envelopes: %w", err)
		}
		rows.Close()

		for _, outcome := range outcomes {
			if _, err := tx.Exec(ctx, `
				UPDATE message_receipts SET delivered_at = now()
				WHERE message_id = $1 AND recipient_user_id = $2 AND delivered_at IS NULL`,
				outcome.messageID, userID); err != nil {
				return fmt.Errorf("set delivered receipt: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}

	for _, outcome := range outcomes {
		var senderID uuid.UUID
		if err := s.DB.Pool.QueryRow(ctx,
			`SELECT sender_user_id FROM messages WHERE id = $1`, outcome.messageID).Scan(&senderID); err != nil {
			continue
		}
		receipt := frame(receiptFrame{
			Type: frameReceipt, MessageID: outcome.messageID.String(),
			ConversationID: outcome.conversationID.String(), UserID: c.userID,
			Kind: "delivered", At: time.Now().UTC().Format(time.RFC3339Nano),
		})
		if err := PublishFrameToDevices(ctx, s.DB, s.Redis, senderID.String(), "", receipt); err != nil && s.Logger != nil {
			s.Logger.Error("publish receipt failed", "message_id", outcome.messageID, "error", err)
		}
	}
	return nil
}

// ReceiptChanged implements messaging.ReceiptHook. It publishes the Section
// 10.2 receipt frame to every device of the message's sender so their clients
// can advance sent/delivered/read ticks. The frame is routed through Redis so
// it reaches the sender's devices on any API node.
func (s *Server) ReceiptChanged(ctx context.Context, event messaging.ReceiptEvent) error {
	messageID, err := uuid.Parse(event.MessageID)
	if err != nil {
		return err
	}
	var senderID uuid.UUID
	if err := s.DB.Pool.QueryRow(ctx,
		`SELECT sender_user_id FROM messages WHERE id = $1`, messageID).Scan(&senderID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	receipt := frame(receiptFrame{
		Type:           frameReceipt,
		MessageID:      event.MessageID,
		ConversationID: event.ConversationID,
		UserID:         event.UserID,
		Kind:           event.Kind,
		At:             event.At,
	})
	return PublishFrameToDevices(ctx, s.DB, s.Redis, senderID.String(), "", receipt)
}

// PreKeysLow implements keys.PreKeyHook. It notifies a device that its
// one-time prekey supply has dropped below the threshold so it can replenish
// (Section 10.2). The frame is routed only to that device's own channel.
func (s *Server) PreKeysLow(ctx context.Context, deviceID string, count int) error {
	low := frame(prekeysLowFrame{Type: framePrekeysLow, Count: count})
	return s.PublishFrame(ctx, deviceID, low)
}

const presencePrefix = "presence:"

func (s *Server) touchPresence(ctx context.Context, userID string) {
	if s.Redis == nil {
		return
	}
	key := presencePrefix + userID
	_ = s.Redis.Set(ctx, key, "1", heartbeatTimeout).Err()
}
