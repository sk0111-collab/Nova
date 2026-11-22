package notifications

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestPayloadIsGeneric guards the Section 8.8 privacy rule: a push may only
// ever carry a type and the fixed title "New message".
func TestPayloadIsGeneric(t *testing.T) {
	for _, kind := range []PayloadType{NewMessage, Notification} {
		t.Run(string(kind), func(t *testing.T) {
			raw, err := json.Marshal(NewPayload(kind))
			if err != nil {
				t.Fatalf("marshal payload: %v", err)
			}

			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatalf("unmarshal payload: %v", err)
			}
			if len(fields) != 2 {
				t.Fatalf("payload has %d fields, want exactly 2: %s", len(fields), raw)
			}
			for _, key := range []string{"type", "title"} {
				if _, ok := fields[key]; !ok {
					t.Fatalf("payload missing %q: %s", key, raw)
				}
			}

			var payload Payload
			if err := json.Unmarshal(raw, &payload); err != nil {
				t.Fatalf("decode typed payload: %v", err)
			}
			if payload.Type != kind {
				t.Fatalf("type = %q, want %q", payload.Type, kind)
			}
			if GenericTitle != "New message" {
				t.Fatalf("GenericTitle = %q, want %q", GenericTitle, "New message")
			}
			if payload.Title != GenericTitle {
				t.Fatalf("title = %q, want %q", payload.Title, GenericTitle)
			}
		})
	}
}

// TestPayloadNeverContainsPrivateData fails if a future change adds private
// fields or embeds identifiers in the serialized push body.
func TestPayloadNeverContainsPrivateData(t *testing.T) {
	raw, err := json.Marshal([]Payload{NewPayload(NewMessage), NewPayload(Notification)})
	if err != nil {
		t.Fatalf("marshal payloads: %v", err)
	}
	body := strings.ToLower(string(raw))

	forbidden := []string{
		"sender", "from", "body", "text", "message_text", "content",
		"conversation", "conversation_id", "attachment", "filename",
		"alice", "bob", "nova-private",
	}
	for _, needle := range forbidden {
		if strings.Contains(body, needle) {
			t.Fatalf("push payload leaked private field/value %q: %s", needle, raw)
		}
	}
}
