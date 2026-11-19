// Package realtime implements the WebSocket protocol from Section 10: single-use
// tickets, connection management, envelope drain, acknowledgements, receipts,
// and heartbeat/backpressure close codes.
package realtime

import "encoding/json"

// Server-to-client frame type values.
const (
	frameHello          = "hello"
	frameEnvelope       = "envelope"
	frameReceipt        = "receipt"
	framePrekeysLow     = "prekeys_low"
	frameDeviceAdded    = "device_added"
	frameDeviceRevoked  = "device_revoked"
	frameSessionRevoked = "session_revoked"
	frameNotification   = "notification"
	framePong           = "pong"
	frameError          = "error"
)

// helloFrame is the first frame sent on a new connection.
type helloFrame struct {
	Type       string `json:"type"`
	DeviceID   string `json:"device_id"`
	ServerTime string `json:"server_time"`
}

// envelopeFrame delivers one pending message envelope.
type envelopeFrame struct {
	Type           string `json:"type"`
	EnvelopeID     string `json:"envelope_id"`
	MessageID      string `json:"message_id"`
	ConversationID string `json:"conversation_id"`
	SenderUserID   string `json:"sender_user_id"`
	SenderDeviceID string `json:"sender_device_id"`
	EnvelopeType   int16  `json:"envelope_type"`
	Ciphertext     string `json:"ciphertext"`
	CreatedAt      string `json:"created_at"`
}

// receiptFrame reports a delivered or read receipt.
type receiptFrame struct {
	Type           string `json:"type"`
	MessageID      string `json:"message_id"`
	ConversationID string `json:"conversation_id"`
	UserID         string `json:"user_id"`
	Kind           string `json:"kind"`
	At             string `json:"at"`
}

// prekeysLowFrame tells a device its one-time prekey supply is low. Count is
// always present, including zero (Section 10.2).
type prekeysLowFrame struct {
	Type  string `json:"type"`
	Count int    `json:"count"`
}

// simpleFrame carries the remaining one-field server frames.
type simpleFrame struct {
	Type           string          `json:"type"`
	Count          int             `json:"count,omitempty"`
	DeviceID       string          `json:"device_id,omitempty"`
	NotificationID string          `json:"notification_id,omitempty"`
	Device         json.RawMessage `json:"device,omitempty"`
	Code           string          `json:"code,omitempty"`
	Message        string          `json:"message,omitempty"`
}

// pongFrame is the application-level reply to a ping frame.
type pongFrame struct {
	Type string `json:"type"`
}

// clientFrame is the decoded shape of an inbound frame. Unknown types are
// ignored so the protocol can be extended without breaking older clients.
type clientFrame struct {
	Type           string   `json:"type"`
	EnvelopeIDs    []string `json:"envelope_ids"`
	ConversationID string   `json:"conversation_id"`
	State          string   `json:"state"`
}

// marshaledFrame is a ready-to-write JSON text frame.
type marshaledFrame []byte

func frame(v any) marshaledFrame {
	b, err := json.Marshal(v)
	if err != nil {
		return marshaledFrame(`{"type":"error","code":"internal","message":"encode frame"}`)
	}
	return b
}
