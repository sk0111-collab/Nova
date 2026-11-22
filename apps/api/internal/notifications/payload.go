// Package notifications builds privacy-safe push payloads and stores the
// device push tokens used to deliver them (Section 8.8 of NOVA_BUILD_SPEC.md).
package notifications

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
