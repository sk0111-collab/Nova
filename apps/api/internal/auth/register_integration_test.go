//go:build integration

package auth_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/jobs"
)

func TestRegisterQueuesAndSendsVerificationEmail(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx := context.Background()
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v (run tests via make test-integration)", err)
	}
	database, err := db.New(ctx, cfg.DBURL)
	if err != nil {
		t.Fatalf("connect database: %v", err)
	}
	defer database.Close()

	redisOptions, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		t.Fatalf("parse Redis URL: %v", err)
	}
	rdb := redis.NewClient(redisOptions)
	defer func() { _ = rdb.Close() }()

	service := auth.NewService(database, rdb, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	router := chi.NewRouter()
	router.Mount("/v1/auth", auth.NewHandler(service))

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	email := "nova-" + suffix + "@example.test"
	username := "u_" + suffix[:12]
	password := "CorrectHorse9!"

	t.Cleanup(func() {
		_, _ = database.Pool.Exec(ctx, `DELETE FROM users WHERE email = $1`, email)
		_, _ = database.Pool.Exec(ctx, `DELETE FROM email_outbox WHERE to_email = $1`, email)
	})

	var userID string
	rec := postRegister(t, router, email, username, password)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register status = %d (%s)", rec.Code, rec.Body.String())
	}
	var created struct {
		UserID           string `json:"user_id"`
		VerificationSent bool   `json:"verification_sent"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode register response: %v", err)
	}
	if created.UserID == "" || !created.VerificationSent {
		t.Fatalf("register body = %#v", created)
	}
	userID = created.UserID
	if _, err := uuid.Parse(userID); err != nil {
		t.Fatalf("user_id %q is not a UUID: %v", userID, err)
	}

	var token string
	if err := database.Pool.QueryRow(ctx, `
		SELECT data->>'token'
		FROM email_outbox
		WHERE to_email = $1 AND template = 'verify_email'
		ORDER BY created_at DESC LIMIT 1`, email).Scan(&token); err != nil {
		t.Fatalf("query queued verification email: %v", err)
	}
	if token == "" {
		t.Fatal("queued verification email has no token")
	}

	// Other suites can leave older unsent rows, so a single SendPending batch
	// may deliver those first. Keep sending until this test's own row is sent.
	delivered := false
	for attempt := 0; attempt < 5 && !delivered; attempt++ {
		sent, err := jobs.SendPending(ctx, database, cfg)
		if err != nil {
			t.Fatalf("email_sender: %v", err)
		}
		if sent == 0 {
			break
		}
		if err := database.Pool.QueryRow(ctx, `
			SELECT sent_at IS NOT NULL
			FROM email_outbox
			WHERE to_email = $1 AND template = 'verify_email'
			ORDER BY created_at DESC LIMIT 1`, email).Scan(&delivered); err != nil {
			t.Fatalf("query delivered verification email: %v", err)
		}
	}
	if !delivered {
		t.Fatalf("verification email for %s was not delivered", email)
	}
	assertMailpitMessage(t, email, "Verify your Nova email")

	// The same email with a different username returns the same response and
	// queues no second verification message (anti-enumeration).
	duplicate := postRegister(t, router, email, "u_"+suffix[4:16], password)
	if duplicate.Code != http.StatusCreated {
		t.Fatalf("duplicate-email status = %d (%s)", duplicate.Code, duplicate.Body.String())
	}
	var duplicateBody struct {
		UserID string `json:"user_id"`
	}
	if err := json.Unmarshal(duplicate.Body.Bytes(), &duplicateBody); err != nil {
		t.Fatalf("decode duplicate response: %v", err)
	}
	if duplicateBody.UserID != userID {
		t.Fatalf("duplicate response user_id = %q, want %q", duplicateBody.UserID, userID)
	}

	// Username conflicts remain visible, as specified.
	conflict := postRegister(t, router, "other-"+email, username, password)
	if conflict.Code != http.StatusConflict {
		t.Fatalf("username-conflict status = %d (%s)", conflict.Code, conflict.Body.String())
	}
}

func postRegister(t *testing.T, router http.Handler, email, username, password string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]string{
		"email":    email,
		"username": username,
		"password": password,
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/auth/register", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Nova-Client", "web")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func assertMailpitMessage(t *testing.T, to, subject string) {
	t.Helper()
	// Mailpit defaults to the newest 50 messages. Page through the mailbox so a
	// freshly delivered message is still found after earlier suites fill it up.
	const pageSize = 250
	for start := 0; ; start += pageSize {
		url := "http://localhost:8025/api/v1/messages?limit=" +
			strconv.Itoa(pageSize) + "&start=" + strconv.Itoa(start)
		var resp *http.Response
		var err error
		for attempt := 0; attempt < 3; attempt++ {
			resp, err = http.Get(url)
			if err == nil && resp.StatusCode == http.StatusOK {
				break
			}
			if resp != nil {
				_ = resp.Body.Close()
			}
			if attempt == 2 {
				if err != nil {
					t.Fatalf("query Mailpit: %v", err)
				}
				t.Fatalf("Mailpit status = %d", resp.StatusCode)
			}
			time.Sleep(500 * time.Millisecond)
		}
		var inbox struct {
			Messages []struct {
				Subject string `json:"Subject"`
				To      []struct {
					Address string `json:"Address"`
				} `json:"To"`
			} `json:"messages"`
		}
		decodeErr := json.NewDecoder(resp.Body).Decode(&inbox)
		closeErr := resp.Body.Close()
		if decodeErr != nil {
			t.Fatalf("decode Mailpit response: %v", decodeErr)
		}
		if closeErr != nil {
			t.Fatalf("close Mailpit response: %v", closeErr)
		}
		for _, message := range inbox.Messages {
			if message.Subject != subject {
				continue
			}
			for _, recipient := range message.To {
				if strings.EqualFold(recipient.Address, to) {
					return
				}
			}
		}
		if len(inbox.Messages) < pageSize {
			break
		}
	}
	t.Fatalf("Mailpit has no %q message for %s", subject, to)
}
