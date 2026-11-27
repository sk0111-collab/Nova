// Package notifications builds privacy-safe push payloads and stores the
// device push tokens used to deliver them (Section 8.8 of NOVA_BUILD_SPEC.md).
package notifications

import "github.com/nova/nova/apps/api/internal/platform"

// PayloadType is the only kind of signal a push is allowed to carry.
type PayloadType string

const (
	NewMessage   PayloadType = "new_message"
	Notification PayloadType = "notification"

	// GenericTitle is the fixed, content-free title on every push.
	GenericTitle = "New message"
)

// Payload is the complete body serialized into a push. It deliberately has
// only two fields: sender names, message text, conversation IDs and attachment
// metadata are unrepresentable here (Section 8.8 "CRITICAL" rule).
type Payload struct {
	Type  PayloadType `json:"type"`
	Title string      `json:"title"`
}

// NewPayload builds a generic payload for the given signal. It accepts no
// message, sender or conversation data so a caller cannot leak private detail
// into a push notification.
func NewPayload(kind PayloadType) Payload {
	return Payload{Type: kind, Title: GenericTitle}
}

// PusherMessage is the only bridge from a payload to a Pusher. It copies just
// the two allowed fields so a later addition to platform.PushMessage cannot
// inherit private data from here.
func PusherMessage(kind PayloadType) platform.PushMessage {
	payload := NewPayload(kind)
	return platform.PushMessage{Type: string(payload.Type), Title: payload.Title}
}
