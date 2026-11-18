// Package jobs contains idempotent background work run by cmd/worker.
package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/mail"
	"net/smtp"
	"strings"
	"time"

	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
)

const emailBatchSize = 20

type pendingEmail struct {
	ID       string
	To       string
	Template string
	Data     []byte
}

// SendPending delivers unsent email_outbox rows through the configured SMTP
// server. Each row is marked sent only after the server accepts it, so a retry
// is safe after a crash.
func SendPending(ctx context.Context, database *db.DB, cfg *config.Config) (int, error) {
	rows, err := database.Pool.Query(ctx, `
		SELECT id, to_email, template, data
		FROM email_outbox
		WHERE sent_at IS NULL AND attempts < 5
		ORDER BY created_at
		LIMIT $1
		FOR UPDATE SKIP LOCKED`, emailBatchSize)
	if err != nil {
		return 0, fmt.Errorf("query pending emails: %w", err)
	}
	defer rows.Close()

	var pending []pendingEmail
	for rows.Next() {
		var item pendingEmail
		if err := rows.Scan(&item.ID, &item.To, &item.Template, &item.Data); err != nil {
			return 0, fmt.Errorf("scan pending email: %w", err)
		}
		pending = append(pending, item)
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("iterate pending emails: %w", err)
	}
	rows.Close()
	if len(pending) == 0 {
		return 0, nil
	}

	from, err := mail.ParseAddress(cfg.MailFrom)
	if err != nil {
		return 0, fmt.Errorf("parse NOVA_MAIL_FROM: %w", err)
	}
	sent := 0
	for _, item := range pending {
		message, err := renderEmail(cfg, item)
		if err != nil {
			markEmailAttempt(ctx, database, item.ID)
			continue
		}
		if err := smtp.SendMail(cfg.SMTPAddr, nil, from.Address, []string{item.To}, message); err != nil {
			markEmailAttempt(ctx, database, item.ID)
			continue
		}
		if _, err := database.Pool.Exec(ctx, `
			UPDATE email_outbox SET sent_at = now(), attempts = attempts + 1 WHERE id = $1`, item.ID); err != nil {
			return sent, fmt.Errorf("mark email sent: %w", err)
		}
		sent++
	}
	return sent, nil
}

func markEmailAttempt(ctx context.Context, database *db.DB, id string) {
	// Delivery failures are expected during temporary Mailpit outages. The row
	// remains queued with an incremented attempt count for later retries.
	_, _ = database.Pool.Exec(ctx, `
		UPDATE email_outbox SET attempts = attempts + 1 WHERE id = $1`, id)
}

func renderEmail(cfg *config.Config, item pendingEmail) ([]byte, error) {
	var data map[string]string
	if err := json.Unmarshal(item.Data, &data); err != nil {
		return nil, fmt.Errorf("decode email data: %w", err)
	}
	var subject, body string
	switch item.Template {
	case "verify_email":
		subject = "Verify your Nova email"
		body = "Confirm your Nova email address:\n\n" +
			strings.TrimRight(cfg.PublicAPIURL, "/") + "/v1/auth/verify-email?token=" + data["token"] + "\n"
	case "reset_password":
		subject = "Reset your Nova password"
		body = "Reset your Nova password:\n\n" +
			strings.TrimRight(cfg.PublicAPIURL, "/") + "/reset-password?token=" + data["token"] + "\n"
	case "new_device":
		subject = "A new device was added to Nova"
		body = "A new device signed in to your Nova account.\n"
	case "security_alert":
		subject = "Nova security alert"
		body = "A security event affected your Nova account.\n"
	default:
		return nil, fmt.Errorf("unknown email template %q", item.Template)
	}
	from, err := mail.ParseAddress(cfg.MailFrom)
	if err != nil {
		return nil, fmt.Errorf("parse NOVA_MAIL_FROM: %w", err)
	}
	header := "From: " + from.String() + "\r\n" +
		"To: " + item.To + "\r\n" +
		"Subject: " + subject + "\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n"
	return []byte(header + body), nil
}

// DeleteStaleOutbox removes rows older than the retention window. It is kept
// here so the worker can call it from a periodic job without importing jobs
// from the API package.
func DeleteStaleOutbox(ctx context.Context, database *db.DB, olderThan time.Duration) (int64, error) {
	tag, err := database.Pool.Exec(ctx, `
		DELETE FROM email_outbox
		WHERE sent_at IS NOT NULL AND sent_at < now() - $1`, olderThan)
	if err != nil {
		return 0, fmt.Errorf("delete stale email outbox rows: %w", err)
	}
	return tag.RowsAffected(), nil
}
