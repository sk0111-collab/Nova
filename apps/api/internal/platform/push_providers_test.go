package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nova/nova/apps/api/internal/config"
)

type capturedPush struct {
	path          string
	authorization string
	topic         string
	body          map[string]any
}

type pushRecorder struct {
	mu       sync.Mutex
	requests []capturedPush
}

func (r *pushRecorder) add(request capturedPush) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests = append(r.requests, request)
}

func (r *pushRecorder) all() []capturedPush {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]capturedPush(nil), r.requests...)
}

func capturePusher(t *testing.T) (*httptest.Server, *pushRecorder) {
	t.Helper()
	recorder := &pushRecorder{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode push body: %v", err)
		}
		recorder.add(capturedPush{
			path:          r.URL.Path,
			authorization: r.Header.Get("Authorization"),
			topic:         r.Header.Get("apns-topic"),
			body:          body,
		})
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	return server, recorder
}

func assertGenericPayload(t *testing.T, raw any, kind string) {
	t.Helper()
	payload, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("generic payload is %T, want object", raw)
	}
	if len(payload) != 2 {
		t.Fatalf("generic payload has %d fields, want exactly 2: %#v", len(payload), payload)
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal generic payload: %v", err)
	}
	want := `{"title":"New message","type":"` + kind + `"}`
	if string(encoded) != want {
		t.Fatalf("generic payload = %s, want %s", encoded, want)
	}
}

func TestNewPusherDefaultsToLog(t *testing.T) {
	pusher, err := NewPusher(config.Push{}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := pusher.(LogPusher); !ok {
		t.Fatalf("default pusher = %T, want LogPusher", pusher)
	}
}

func TestNewPusherRequiresFullCredentials(t *testing.T) {
	cases := map[string]config.Push{
		"fcm missing token":        {Provider: config.PushProviderFCM, FCMEndpoint: "https://fcm.test/send"},
		"fcm missing endpoint":     {Provider: config.PushProviderFCM, FCMToken: "secret"},
		"apns missing topic":       {Provider: config.PushProviderAPNS, APNSEndpoint: "https://apns.test", APNSToken: "secret"},
		"webpush missing token":    {Provider: config.PushProviderWebPush, WebPushEndpoint: "https://push.test/send"},
		"webpush missing endpoint": {Provider: config.PushProviderWebPush, WebPushToken: "secret"},
		"unknown provider":         {Provider: "carrier-pigeon"},
	}
	for name, cfg := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := NewPusher(cfg, nil); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestNewPusherSelectsConfiguredAdapters(t *testing.T) {
	cases := []struct {
		name string
		cfg  config.Push
		want string
	}{
		{"fcm", config.Push{Provider: config.PushProviderFCM, FCMEndpoint: "https://fcm.test/send", FCMToken: "secret"}, "platform.FCMPusher"},
		{"apns", config.Push{Provider: config.PushProviderAPNS, APNSEndpoint: "https://apns.test", APNSToken: "secret", APNSTopic: "com.example.nova"}, "platform.APNSPusher"},
		{"webpush", config.Push{Provider: config.PushProviderWebPush, WebPushEndpoint: "https://push.test/send", WebPushToken: "secret"}, "platform.WebPushPusher"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pusher, err := NewPusher(tc.cfg, nil)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := fmt.Sprintf("%T", pusher); got != tc.want {
				t.Fatalf("pusher = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestAdaptersSendOnlyGenericContent(t *testing.T) {
	server, recorder := capturePusher(t)
	cases := []struct {
		name   string
		kind   string
		secret string
		pusher Pusher
		path   string
		topic  string
		trim   func(map[string]any) any
	}{
		{
			name: "fcm", kind: "new_message", secret: "fcm-secret", path: "/send",
			pusher: FCMPusher{Endpoint: server.URL + "/send", Token: "fcm-secret", Client: server.Client()},
			trim: func(body map[string]any) any {
				message, ok := body["message"].(map[string]any)
				if !ok {
					return nil
				}
				return message["data"]
			},
		},
		{
			name: "apns", kind: "notification", secret: "apns-secret", path: "/3/device/device-token", topic: "com.example.nova",
			pusher: APNSPusher{
				Endpoint: server.URL + "/3/device", Token: "apns-secret",
				Topic: "com.example.nova", Client: server.Client(),
			},
			trim: func(body map[string]any) any { return body["data"] },
		},
		{
			name: "webpush", kind: "new_message", secret: "webpush-secret", path: "/send",
			pusher: WebPushPusher{Endpoint: server.URL + "/send", Token: "webpush-secret", Client: server.Client()},
			trim:   func(body map[string]any) any { return body["payload"] },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := len(recorder.all())
			err := tc.pusher.Send(context.Background(), []string{"device-token"}, PushMessage{
				Type: tc.kind, Title: "New message",
			})
			if err != nil {
				t.Fatalf("send: %v", err)
			}
			after := recorder.all()
			if len(after) != before+1 {
				t.Fatalf("requests = %d, want %d", len(after), before+1)
			}
			got := after[len(after)-1]
			if got.path != tc.path {
				t.Fatalf("path = %q, want %q", got.path, tc.path)
			}
			if got.authorization != "Bearer "+tc.secret {
				t.Fatalf("authorization = %q, want bearer credential", got.authorization)
			}
			if got.topic != tc.topic {
				t.Fatalf("apns-topic = %q, want %q", got.topic, tc.topic)
			}
			assertGenericPayload(t, tc.trim(got.body), tc.kind)
			for _, forbidden := range []string{"alice", "ciphertext", "conversation-id", "attachment"} {
				if strings.Contains(string(mustMarshal(t, got.body)), forbidden) {
					t.Fatalf("request body leaked %q: %#v", forbidden, got.body)
				}
			}
		})
	}
}

func TestAdaptersSkipEmptyTokenList(t *testing.T) {
	server, recorder := capturePusher(t)
	pusher := FCMPusher{Endpoint: server.URL, Token: "secret", Client: server.Client()}
	if err := pusher.Send(context.Background(), nil, PushMessage{Type: "new_message", Title: "New message"}); err != nil {
		t.Fatalf("send: %v", err)
	}
	if len(recorder.all()) != 0 {
		t.Fatal("empty token list still produced a request")
	}
}

func TestProviderErrorsNeverExposeResponseBodies(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("device-token secret-response"))
	}))
	defer server.Close()
	pusher := FCMPusher{Endpoint: server.URL, Token: "secret", Client: server.Client()}
	err := pusher.Send(context.Background(), []string{"device-token"}, PushMessage{Type: "new_message", Title: "New message"})
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, forbidden := range []string{"device-token", "secret-response"} {
		if strings.Contains(err.Error(), forbidden) {
			t.Fatalf("error leaked %q: %v", forbidden, err)
		}
	}
}

func TestLogPusherNeverLogsTokens(t *testing.T) {
	var logs bytes.Buffer
	pusher := LogPusher{Logger: slog.New(slog.NewJSONHandler(&logs, nil))}
	if err := pusher.Send(context.Background(), []string{"secret-token-1"}, PushMessage{
		Type: "new_message", Title: "New message",
	}); err != nil {
		t.Fatalf("send: %v", err)
	}
	if strings.Contains(logs.String(), "secret-token-1") {
		t.Fatalf("log pusher leaked a token: %s", logs.String())
	}
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return raw
}
