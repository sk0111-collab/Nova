//go:build integration

package admin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/admin"
	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
)

// TestAdminRoleChecksAndAudit verifies that a protected admin endpoint
// enforces its minimum role and writes one audit row for allowed and denied
// calls alike (P11-T2).
func TestAdminRoleChecksAndAudit(t *testing.T) {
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

	router := admin.NewHandler(admin.NewService(database, rdb, cfg))
	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	password := "AdminRolePass9!"
	hash, err := auth.HashPassword(password)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	moderatorID, superID := uuid.New(), uuid.New()
	for _, entry := range []struct {
		id   uuid.UUID
		role string
	}{
		{moderatorID, admin.RoleModerator},
		{superID, admin.RoleSuperAdmin},
	} {
		if _, err := database.Pool.Exec(ctx, `
			INSERT INTO admin_users (id, email, password_hash, role)
			VALUES ($1, $2, $3, $4)`, entry.id, "role-"+entry.role+"-"+suffix+"@example.test",
			hash, entry.role); err != nil {
			t.Fatalf("seed %s admin: %v", entry.role, err)
		}
	}
	t.Cleanup(func() {
		_, _ = database.Pool.Exec(ctx, `DELETE FROM admin_users WHERE id = ANY($1::uuid[])`,
			[]uuid.UUID{moderatorID, superID})
	})

	token := func(id uuid.UUID, role string) string {
		t.Helper()
		raw, err := admin.IssueAccessToken(cfg.AdminJWTSecret, id.String(), role, time.Now().UTC())
		if err != nil {
			t.Fatalf("issue %s token: %v", role, err)
		}
		return raw
	}
	body := map[string]string{
		"email":    "created-" + suffix + "@example.test",
		"password": "CreatedAdminPass9!",
		"role":     admin.RoleSupport,
	}

	denied := postAdminJSONWithToken(t, router, "/admins", body, token(moderatorID, admin.RoleModerator))
	if denied.Code != http.StatusForbidden {
		t.Fatalf("moderator status = %d (%s)", denied.Code, denied.Body.String())
	}
	allowed := postAdminJSONWithToken(t, router, "/admins", body, token(superID, admin.RoleSuperAdmin))
	if allowed.Code != http.StatusCreated {
		t.Fatalf("super_admin status = %d (%s)", allowed.Code, allowed.Body.String())
	}
	var created struct {
		ID           uuid.UUID `json:"id"`
		Email        string    `json:"email"`
		Role         string    `json:"role"`
		TOTPRequired bool      `json:"totp_required"`
	}
	if err := json.Unmarshal(allowed.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created admin: %v", err)
	}
	if created.ID == uuid.Nil || created.Email != body["email"] || created.Role != admin.RoleSupport ||
		!created.TOTPRequired {
		t.Fatalf("created admin body = %#v", created)
	}
	t.Cleanup(func() {
		_, _ = database.Pool.Exec(ctx, `DELETE FROM admin_users WHERE id = $1`, created.ID)
	})

	assertAuditRow(t, ctx, database, moderatorID, "POST /admins denied", "403", admin.RoleModerator, "insufficient_role")
	assertAuditRow(t, ctx, database, superID, "POST /admins", "201", admin.RoleSuperAdmin, "")
}

// TestAdminAuditLogsAppendOnly is verification T-017.
func TestAdminAuditLogsAppendOnly(t *testing.T) {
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

	adminID := uuid.New()
	for _, statement := range []string{
		`UPDATE admin_audit_logs SET action = 'changed' WHERE admin_id = $1`,
		`DELETE FROM admin_audit_logs WHERE admin_id = $1`,
	} {
		// Each probe gets its own transaction: the first failure aborts it,
		// and the rollback removes the probe row without touching real logs.
		tx, err := database.Pool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin transaction: %v", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO admin_audit_logs (admin_id, action) VALUES ($1, 'append-only probe')`, adminID); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("insert audit row: %v", err)
		}
		_, err = tx.Exec(ctx, statement, adminID)
		_ = tx.Rollback(ctx)
		if err == nil || !strings.Contains(err.Error(), "admin_audit_logs is append-only") {
			t.Fatalf("statement %q error = %v, want append-only rejection", statement, err)
		}
	}
}

func postAdminJSONWithToken(t *testing.T, router http.Handler, path string, body any, token string) *httptest.ResponseRecorder {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("encode request: %v", err)
	}
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, path, bytes.NewReader(encoded))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func assertAuditRow(t *testing.T, ctx context.Context, database *db.DB, adminID uuid.UUID, action, status, role, reason string) {
	t.Helper()
	var gotAction, gotStatus, gotRole, gotReason string
	err := database.Pool.QueryRow(ctx, `
		SELECT action, metadata->>'status', metadata->>'role', COALESCE(metadata->>'reason', '')
		FROM admin_audit_logs WHERE admin_id = $1 ORDER BY id DESC LIMIT 1`, adminID).
		Scan(&gotAction, &gotStatus, &gotRole, &gotReason)
	if err != nil {
		t.Fatalf("query audit row for %s: %v", adminID, err)
	}
	if gotAction != action || gotStatus != status || gotRole != role || gotReason != reason {
		t.Fatalf("audit row = (%q, %q, %q, %q), want (%q, %q, %q, %q)",
			gotAction, gotStatus, gotRole, gotReason, action, status, role, reason)
	}
}
