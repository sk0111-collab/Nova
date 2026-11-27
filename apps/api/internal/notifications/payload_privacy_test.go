package notifications

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/nova/nova/apps/api/internal/platform"
)

// allowedPushTypes is the complete set of Section 8.8 signals. Every push
// payload must be exactly one of these types plus the generic title.
var allowedPushTypes = map[string]bool{
	"new_message":  true,
	"notification": true,
}

// assertAllowedPushJSON rejects any body that is not exactly {"type": …,
// "title": "New message"}. It is deliberately strict: an extra field, even an
// empty one, is a privacy failure.
func assertAllowedPushJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return fmt.Errorf("decode push payload: %w", err)
	}
	if len(fields) != 2 {
		return fmt.Errorf("push payload has %d fields, want exactly 2: %s", len(fields), raw)
	}
	for _, key := range []string{"type", "title"} {
		value, ok := fields[key]
		if !ok {
			return fmt.Errorf("push payload missing %q: %s", key, raw)
		}
		var decoded string
		if err := json.Unmarshal(value, &decoded); err != nil {
			return fmt.Errorf("push payload %q is not a string: %s", key, raw)
		}
		switch key {
		case "type":
			if !allowedPushTypes[decoded] {
				return fmt.Errorf("push payload type %q is not allowed: %s", decoded, raw)
			}
		case "title":
			if decoded != GenericTitle {
				return fmt.Errorf("push payload title = %q, want %q: %s", decoded, GenericTitle, raw)
			}
		}
	}
	return nil
}

func mustPushJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal push payload: %v", err)
	}
	return raw
}

func assertPayloadStruct(t *testing.T, typ reflect.Type) {
	t.Helper()
	if typ.NumField() != 2 {
		t.Fatalf("%s has %d fields, want exactly 2", typ, typ.NumField())
	}
	for i, want := range []string{"type", "title"} {
		field := typ.Field(i)
		if got := field.Tag.Get("json"); got != want {
			t.Fatalf("%s field %d has json tag %q, want %q", typ, i, got, want)
		}
		if field.Type.Kind() != reflect.String {
			t.Fatalf("%s field %d is %s, want a string", typ, i, field.Type)
		}
	}
}

// TestPushPayloadPrivacy is the Section 8.8 guard. It checks the stored
// payload, the Pusher transport message, and the exact struct fields so no
// caller or adapter can add sender, message, conversation or attachment data.
func TestPushPayloadPrivacy(t *testing.T) {
	for _, kind := range []PayloadType{NewMessage, Notification} {
		t.Run(string(kind), func(t *testing.T) {
			payload := NewPayload(kind)
			if err := assertAllowedPushJSON(mustPushJSON(t, payload)); err != nil {
				t.Fatalf("stored payload: %v", err)
			}
			message := PusherMessage(kind)
			if err := assertAllowedPushJSON(mustPushJSON(t, message)); err != nil {
				t.Fatalf("pusher message: %v", err)
			}
			if message.Type != string(payload.Type) || message.Title != payload.Title {
				t.Fatalf("pusher message = %#v, payload = %#v", message, payload)
			}
		})
	}

	t.Run("struct fields are exhaustive", func(t *testing.T) {
		assertPayloadStruct(t, reflect.TypeOf(Payload{}))
		assertPayloadStruct(t, reflect.TypeOf(platform.PushMessage{}))
	})

	t.Run("extra fields fail", func(t *testing.T) {
		type leakyPayload struct {
			Type   PayloadType `json:"type"`
			Title  string      `json:"title"`
			Sender string      `json:"sender"`
		}
		raw := mustPushJSON(t, leakyPayload{Type: NewMessage, Title: GenericTitle, Sender: "alice"})
		if err := assertAllowedPushJSON(raw); err == nil {
			t.Fatalf("strict validator accepted an extra field: %s", raw)
		}
	})
}
