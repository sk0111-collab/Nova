//go:build integration

package admin_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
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
	"github.com/nova/nova/apps/api/internal/devices"
	"github.com/nova/nova/apps/api/internal/middleware"
	"github.com/nova/nova/apps/api/internal/security"
)

// TestSecurityEventsEndpointAndHooks verifies that rejected logins, rate-limit
// rejections, and device registrations create durable events plus one-hour Redis
// counters, and that only security-role admins can read them.
func TestSecurityEventsEndpointAndHooks(t *testing.T) {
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

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	identity := auth.NewService(database, rdb, cfg, logger)
	securityService := security.NewService(database, rdb, logger)
	identity.SetFailedLoginHook(func(ctx context.Context, ip, identifier string) {
		securityService.RecordFailedLogin(ctx, "user", ip, identifier)
	})
	adminService := admin.NewService(database, rdb, cfg)
	adminService.SetSecurity(securityService)
	router := admin.NewHandler(adminService)

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	securityAdminID, supportAdminID := uuid.New(), uuid.New()
	userID, sessionID := uuid.New(), uuid.New()
	failedIP := "203.0.113.8"
	rateLimitIP := "203.0.113.10"

	var baseline int64
	if err := database.Pool.QueryRow(ctx, `SELECT COALESCE(max(id), 0) FROM security_events`).Scan(&baseline); err != nil {
		t.Fatalf("read event baseline: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO admin_users (id, email, password_hash, role) VALUES
		  ($1, $2, 'not-used', $3), ($4, $5, 'not-used', $6)`,
		securityAdminID, "sec-admin-"+suffix+"@example.test", admin.RoleSecurity,
		supportAdminID, "sec-support-"+suffix+"@example.test", admin.RoleSupport); err != nil {
		t.Fatalf("seed admins: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO users (id, username, email) VALUES ($1, $2, $3)`,
		userID, "sec_user_"+suffix[:10], "sec-user-"+suffix+"@example.test"); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO sessions (id, user_id, family_id, refresh_token_hash, client, ip, expires_at)
		VALUES ($1, $2, $3, $4, 'web', $5, $6)`,
		sessionID, userID, uuid.New(), []byte("sec-refresh-"+suffix), failedIP,
		time.Now().UTC().Add(time.Hour)); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	t.Cleanup(func() {
		_, _ = database.Pool.Exec(ctx, `DELETE FROM security_events WHERE id > $1`, baseline)
		_ = rdb.Del(ctx,
			security.CounterKeyFailedLogin,
			security.CounterKeyFailedLogin+":ip:"+failedIP,
			security.CounterKeyRateLimitHit,
			security.CounterKeyDeviceRegistration,
			security.CounterKeyDeviceRegistration+":user:"+userID.String()).Err()
		_, _ = database.Pool.Exec(ctx, `DELETE FROM admin_users WHERE id = ANY($1::uuid[])`,
			[]uuid.UUID{securityAdminID, supportAdminID})
	})

	// User and admin password failures both go through the security hook.
	missingUser := "sec-missing-" + suffix + "@example.test"
	if _, err := identity.Login(ctx, missingUser, "wrong-user-password", "web", "", failedIP); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("user login error = %v", err)
	}
	missingAdmin := "sec-missing-admin-" + suffix + "@example.test"
	if _, err := adminService.Login(ctx, missingAdmin, "wrong-admin-password", "203.0.113.9", ""); !errors.Is(err, admin.ErrInvalidCredentials) {
		t.Fatalf("admin login error = %v", err)
	}

	// A rejected limiter request invokes the router's HitHook.
	limited := middleware.RateLimit{
		Counter: overLimitCounter{}, Limit: 5, Window: time.Minute,
		HitHook: securityService.RecordRateLimitHit,
	}.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	limitedRequest := httptest.NewRequest(http.MethodGet, "/v1/auth/login", nil)
	limitedRequest.RemoteAddr = rateLimitIP + ":1234"
	limitedRecorder := httptest.NewRecorder()
	limited.ServeHTTP(limitedRecorder, limitedRequest)
	if limitedRecorder.Code != http.StatusTooManyRequests {
		t.Fatalf("rate-limit status = %d, want 429", limitedRecorder.Code)
	}

	// A successful device registration invokes the registration hook.
	devicesService := devices.NewService(database, devices.NoopHook{}, identity)
	devicesService.SetRegistrationHook(securityService.RecordDeviceRegistration)
	if _, err := devicesService.Register(ctx, userID.String(), sessionID.String(), devices.RegisterRequest{
		Name: "Security Test Device", Platform: "web", RegistrationID: 1,
		IdentityKey: []byte("identity"), SignedPreKeyID: 1, SignedPreKey: []byte("prekey"),
		SignedPreKeySig: []byte("signature"),
		OneTimePreKeys:  []devices.PreKeyInput{{ID: 1, PublicKey: []byte("one-time")}},
	}); err != nil {
		t.Fatalf("register device: %v", err)
	}

	kinds := make(map[string]int)
	rows, err := database.Pool.Query(ctx, `SELECT kind FROM security_events WHERE id > $1`, baseline)
	if err != nil {
		t.Fatalf("query events: %v", err)
	}
	for rows.Next() {
		var kind string
		if err := rows.Scan(&kind); err != nil {
			rows.Close()
			t.Fatalf("scan event: %v", err)
		}
		kinds[kind]++
	}
	rows.Close()
	for _, kind := range []string{security.KindFailedLogin, security.KindRateLimitHit, security.KindDeviceRegistration} {
		if kinds[kind] == 0 {
			t.Fatalf("no %s events recorded; got %#v", kind, kinds)
		}
	}
	if kinds[security.KindFailedLogin] != 2 {
		t.Fatalf("failed-login events = %d, want 2", kinds[security.KindFailedLogin])
	}
	counters := securityService.Counters(ctx, failedIP, userID.String())
	if counters.FailedLogins1H < 2 || counters.FailedLoginsIP1H < 1 ||
		counters.RateLimitHits1H < 1 || counters.DeviceRegistrations1H < 1 {
		t.Fatalf("counters = %+v", counters)
	}

	token := func(id uuid.UUID, role string) string {
		t.Helper()
		raw, err := admin.IssueAccessToken(cfg.AdminJWTSecret, id.String(), role, time.Now().UTC())
		if err != nil {
			t.Fatalf("issue %s token: %v", role, err)
		}
		return raw
	}
	do := func(path, bearer string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+bearer)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	securityToken := token(securityAdminID, admin.RoleSecurity)
	events := do("/security/events?limit=50", securityToken)
	if events.Code != http.StatusOK {
		t.Fatalf("security events status = %d (%s)", events.Code, events.Body.String())
	}
	assertExactKeys(t, events, "items", "next_cursor", "counters")
	var page struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(events.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode events page: %v", err)
	}
	if len(page.Items) == 0 {
		t.Fatal("security events endpoint returned no rows")
	}
	assertExactKeys(t, page.Items[0], "id", "kind", "ip", "user_id", "scope", "detail", "created_at")
	var counterObject map[string]any
	if err := json.Unmarshal([]byte(mustField(t, events.Body.Bytes(), "counters")), &counterObject); err != nil {
		t.Fatalf("decode counters: %v", err)
	}
	assertExactKeys(t, counterObject, "failed_logins_1h", "failed_logins_ip_1h",
		"rate_limit_hits_1h", "device_registrations_1h")
	if strings.Contains(events.Body.String(), missingUser) ||
		strings.Contains(events.Body.String(), "wrong-user-password") ||
		strings.Contains(events.Body.String(), "wrong-admin-password") {
		t.Fatal("security events response leaked an identifier or password")
	}

	filtered := do("/security/events?kind=failed_login&ip="+failedIP, securityToken)
	if filtered.Code != http.StatusOK {
		t.Fatalf("filtered status = %d (%s)", filtered.Code, filtered.Body.String())
	}
	var filteredPage struct {
		Items []struct {
			Kind string  `json:"kind"`
			IP   *string `json:"ip"`
		} `json:"items"`
	}
	if err := json.Unmarshal(filtered.Body.Bytes(), &filteredPage); err != nil {
		t.Fatalf("decode filtered page: %v", err)
	}
	if len(filteredPage.Items) == 0 {
		t.Fatal("filtered page returned no failed logins")
	}
	for _, item := range filteredPage.Items {
		if item.Kind != security.KindFailedLogin || item.IP == nil || *item.IP != failedIP {
			t.Fatalf("filtered item = kind:%q ip:%v, want kind:%q ip:%q; all=%+v",
				item.Kind, item.IP, security.KindFailedLogin, failedIP, filteredPage.Items)
		}
	}

	supportToken := token(supportAdminID, admin.RoleSupport)
	denied := do("/security/events", supportToken)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("support status = %d (%s)", denied.Code, denied.Body.String())
	}
	var deniedAudits int
	if err := database.Pool.QueryRow(ctx, `
		SELECT count(*) FROM admin_audit_logs
		WHERE admin_id = $1 AND action = 'GET /security/events denied' AND target_id IS NULL`,
		supportAdminID).Scan(&deniedAudits); err != nil {
		t.Fatalf("count denied audits: %v", err)
	}
	if deniedAudits == 0 {
		t.Fatal("security events role denial was not audited")
	}
}

type overLimitCounter struct{}

func (overLimitCounter) Increment(context.Context, string, time.Duration) (int64, time.Duration, error) {
	return 6, time.Minute, nil
}

func mustField(t *testing.T, body []byte, key string) string {
	t.Helper()
	var object map[string]json.RawMessage
	if err := json.Unmarshal(body, &object); err != nil {
		t.Fatalf("decode object: %v", err)
	}
	value, ok := object[key]
	if !ok {
		t.Fatalf("missing field %q", key)
	}
	return string(value)
}
