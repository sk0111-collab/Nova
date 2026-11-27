package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nova/nova/apps/api/internal/config"
)

const pushRequestTimeout = 10 * time.Second

// NewPusher selects the configured provider. Real adapters are inert unless
// their complete credential set is present: a missing credential is an error
// rather than a silent fall back to a live provider. The default is the
// log-only development stub.
func NewPusher(cfg config.Push, logger *slog.Logger) (Pusher, error) {
	client := &http.Client{Timeout: pushRequestTimeout}
	switch cfg.Provider {
	case "", config.PushProviderLog:
		return LogPusher{Logger: logger}, nil
	case config.PushProviderFCM:
		if cfg.FCMEndpoint == "" || cfg.FCMToken == "" {
			return nil, errors.New("fcm push adapter requires an endpoint and token")
		}
		return FCMPusher{Endpoint: cfg.FCMEndpoint, Token: cfg.FCMToken, Client: client}, nil
	case config.PushProviderAPNS:
		if cfg.APNSEndpoint == "" || cfg.APNSToken == "" || cfg.APNSTopic == "" {
			return nil, errors.New("apns push adapter requires an endpoint, token and topic")
		}
		return APNSPusher{
			Endpoint: cfg.APNSEndpoint,
			Token:    cfg.APNSToken,
			Topic:    cfg.APNSTopic,
			Client:   client,
		}, nil
	case config.PushProviderWebPush:
		if cfg.WebPushEndpoint == "" || cfg.WebPushToken == "" {
			return nil, errors.New("webpush adapter requires an endpoint and token")
		}
		return WebPushPusher{
			Endpoint: cfg.WebPushEndpoint,
			Token:    cfg.WebPushToken,
			Client:   client,
		}, nil
	default:
		return nil, fmt.Errorf("unknown push provider %q", cfg.Provider)
	}
}

// genericPayload is the only user-visible body any adapter emits. It cannot
// carry sender names, message text, conversation ids or attachment metadata.
func genericPayload(message PushMessage) map[string]string {
	return map[string]string{"type": message.Type, "title": message.Title}
}

type httpPusher struct {
	endpoint    string
	authToken   string
	client      *http.Client
	endpointFor func(deviceToken string) string
	extraHeader func() map[string]string
	build       func(deviceToken string, message PushMessage) ([]byte, error)
}

func (p httpPusher) Send(ctx context.Context, tokens []string, message PushMessage) error {
	if len(tokens) == 0 {
		return nil
	}
	client := p.client
	if client == nil {
		client = &http.Client{Timeout: pushRequestTimeout}
	}
	for _, token := range tokens {
		if token == "" {
			continue
		}
		body, err := p.build(token, message)
		if err != nil {
			return err
		}
		endpoint := p.endpoint
		if p.endpointFor != nil {
			endpoint = p.endpointFor(token)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return fmt.Errorf("build push request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+p.authToken)
		if p.extraHeader != nil {
			for key, value := range p.extraHeader() {
				req.Header.Set(key, value)
			}
		}

		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("deliver push: %w", err)
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		_ = resp.Body.Close()
		if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
			// Provider response bodies and device tokens are never logged.
			return fmt.Errorf("push provider returned %s", resp.Status)
		}
	}
	return nil
}

// FCMPusher sends the generic payload through the FCM v1 HTTP API.
type FCMPusher struct {
	Endpoint string
	Token    string
	Client   *http.Client
}

type fcmRequest struct {
	Message fcmMessage `json:"message"`
}

type fcmMessage struct {
	Token string            `json:"token"`
	Data  map[string]string `json:"data"`
}

// Send implements Pusher.
func (p FCMPusher) Send(ctx context.Context, tokens []string, message PushMessage) error {
	return httpPusher{
		endpoint:  p.Endpoint,
		authToken: p.Token,
		client:    p.Client,
		build: func(token string, message PushMessage) ([]byte, error) {
			return json.Marshal(fcmRequest{Message: fcmMessage{
				Token: token,
				Data:  genericPayload(message),
			}})
		},
	}.Send(ctx, tokens, message)
}

// APNSPusher sends the generic payload as custom APNs data. It does not sign
// provider credentials; the token is supplied by configuration.
type APNSPusher struct {
	Endpoint string
	Token    string
	Topic    string
	Client   *http.Client
}

type apnsRequest struct {
	APS  apnsPayload       `json:"aps"`
	Data map[string]string `json:"data"`
}

type apnsPayload struct {
	Alert apnsAlert `json:"alert"`
	Badge int       `json:"badge"`
}

type apnsAlert struct {
	Title string `json:"title"`
}

// Send implements Pusher.
func (p APNSPusher) Send(ctx context.Context, tokens []string, message PushMessage) error {
	return httpPusher{
		endpoint:  strings.TrimRight(p.Endpoint, "/") + "/",
		authToken: p.Token,
		client:    p.Client,
		endpointFor: func(token string) string {
			return strings.TrimRight(p.Endpoint, "/") + "/" + url.PathEscape(token)
		},
		extraHeader: func() map[string]string { return map[string]string{"apns-topic": p.Topic} },
		build: func(token string, message PushMessage) ([]byte, error) {
			return json.Marshal(apnsRequest{
				APS: apnsPayload{
					Alert: apnsAlert{Title: message.Title},
					Badge: 1,
				},
				Data: genericPayload(message),
			})
		},
	}.Send(ctx, tokens, message)
}

// WebPushPusher sends the generic payload through a configured Web Push relay.
// VAPID signing and subscription encryption are the relay's responsibility.
type WebPushPusher struct {
	Endpoint string
	Token    string
	Client   *http.Client
}

type webPushRequest struct {
	Endpoint string            `json:"endpoint"`
	Payload  map[string]string `json:"payload"`
}

// Send implements Pusher.
func (p WebPushPusher) Send(ctx context.Context, tokens []string, message PushMessage) error {
	return httpPusher{
		endpoint:  p.Endpoint,
		authToken: p.Token,
		client:    p.Client,
		build: func(token string, message PushMessage) ([]byte, error) {
			return json.Marshal(webPushRequest{
				Endpoint: token,
				Payload:  genericPayload(message),
			})
		},
	}.Send(ctx, tokens, message)
}
