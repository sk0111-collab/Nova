//go:build integration

package auth_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/pquerna/otp/totp"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
)

func TestTOTPSetupConfirmDisableAndTicketFlow(t *testing.T) {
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
	email := "mfa-" + suffix + "@example.test"
	username := "mf_" + suffix[:12]
	password := "CorrectHorse9!"
	userID := seedLoginUser(t, database, email, username, password, true)
	t.Cleanup(func() {
		_, _ = database.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})

	accessToken := loginWithPassword(t, router, email, password)

	setup := authenticatedRequest(t, router, http.MethodPost, "/v1/auth/mfa/totp/setup", "web", nil, accessToken)
	if setup.Code != http.StatusOK {
		t.Fatalf("setup status = %d (%s)", setup.Code, setup.Body.String())
	}
	var totpSetup struct {
		OTPAuthURI string `json:"otpauth_uri"`
		Secret     string `json:"secret"`
	}
	if err := json.Unmarshal(setup.Body.Bytes(), &totpSetup); err != nil {
		t.Fatalf("decode setup: %v", err)
	}
	if totpSetup.Secret == "" || !strings.HasPrefix(totpSetup.OTPAuthURI, "otpauth://totp/") {
		t.Fatalf("setup body = %#v", totpSetup)
	}
	assertTOTPEnabled(t, database, userID, false)

	badConfirm := authenticatedRequest(t, router, http.MethodPost, "/v1/auth/mfa/totp/confirm", "web", map[string]string{
		"code": "000000",
	}, accessToken)
	if badConfirm.Code != http.StatusBadRequest {
		t.Fatalf("bad confirm status = %d", badConfirm.Code)
	}
	code, err := totp.GenerateCode(totpSetup.Secret, time.Now())
	if err != nil {
		t.Fatalf("generate TOTP code: %v", err)
	}
	confirm := authenticatedRequest(t, router, http.MethodPost, "/v1/auth/mfa/totp/confirm", "web", map[string]string{
		"code": code,
	}, accessToken)
	if confirm.Code != http.StatusOK {
		t.Fatalf("confirm status = %d (%s)", confirm.Code, confirm.Body.String())
	}
	var confirmed struct {
		RecoveryCodes []string `json:"recovery_codes"`
	}
	if err := json.Unmarshal(confirm.Body.Bytes(), &confirmed); err != nil {
		t.Fatalf("decode confirm: %v", err)
	}
	if len(confirmed.RecoveryCodes) != 10 {
		t.Fatalf("recovery codes = %d, want 10", len(confirmed.RecoveryCodes))
	}
	assertTOTPEnabled(t, database, userID, true)
	var storedCodes int
	if err := database.Pool.QueryRow(ctx, `SELECT count(*) FROM mfa_recovery_codes WHERE user_id = $1`, userID).Scan(&storedCodes); err != nil {
		t.Fatalf("count recovery codes: %v", err)
	}
	if storedCodes != 10 {
		t.Fatalf("stored recovery codes = %d", storedCodes)
	}

	// A password login now yields an MFA ticket instead of tokens.
	ticket := mfaTicket(t, router, email, password)
	for i := 0; i < 5; i++ {
		wrong := doAuthRequest(t, router, http.MethodPost, "/v1/auth/mfa/verify", "web", map[string]string{
			"mfa_ticket": ticket, "code": "000000",
		}, nil)
		if wrong.Code != http.StatusBadRequest {
			t.Fatalf("wrong MFA attempt %d status = %d", i+1, wrong.Code)
		}
	}
	exhausted := doAuthRequest(t, router, http.MethodPost, "/v1/auth/mfa/verify", "web", map[string]string{
		"mfa_ticket": ticket, "code": code,
	}, nil)
	if exhausted.Code != http.StatusUnauthorized {
		t.Fatalf("exhausted ticket status = %d (%s)", exhausted.Code, exhausted.Body.String())
	}

	// A recovery code works once and cannot be replayed.
	ticket = mfaTicket(t, router, email, password)
	withRecovery := doAuthRequest(t, router, http.MethodPost, "/v1/auth/mfa/verify", "web", map[string]string{
		"mfa_ticket": ticket, "code": confirmed.RecoveryCodes[0],
	}, nil)
	if withRecovery.Code != http.StatusOK {
		t.Fatalf("recovery verify status = %d (%s)", withRecovery.Code, withRecovery.Body.String())
	}
	ticket = mfaTicket(t, router, email, password)
	replayedRecovery := doAuthRequest(t, router, http.MethodPost, "/v1/auth/mfa/verify", "web", map[string]string{
		"mfa_ticket": ticket, "code": confirmed.RecoveryCodes[0],
	}, nil)
	if replayedRecovery.Code != http.StatusBadRequest {
		t.Fatalf("replayed recovery status = %d", replayedRecovery.Code)
	}

	// A current TOTP code completes the ticket flow.
	ticket = mfaTicket(t, router, email, password)
	code, err = totp.GenerateCode(totpSetup.Secret, time.Now())
	if err != nil {
		t.Fatalf("generate TOTP code: %v", err)
	}
	verified := doAuthRequest(t, router, http.MethodPost, "/v1/auth/mfa/verify", "web", map[string]string{
		"mfa_ticket": ticket, "code": code,
	}, nil)
	if verified.Code != http.StatusOK {
		t.Fatalf("TOTP verify status = %d (%s)", verified.Code, verified.Body.String())
	}
	var tokens struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(verified.Body.Bytes(), &tokens); err != nil {
		t.Fatalf("decode verify: %v", err)
	}
	if tokens.AccessToken == "" {
		t.Fatal("MFA verify returned no access token")
	}

	// Disabling requires both factors and clears all stored MFA material.
	wrongDisable := authenticatedRequest(t, router, http.MethodPost, "/v1/auth/mfa/totp/disable", "web", map[string]string{
		"password": "WrongHorse9!", "code": code,
	}, tokens.AccessToken)
	if wrongDisable.Code != http.StatusUnauthorized {
		t.Fatalf("wrong disable password status = %d", wrongDisable.Code)
	}
	disable := authenticatedRequest(t, router, http.MethodPost, "/v1/auth/mfa/totp/disable", "web", map[string]string{
		"password": password, "code": code,
	}, tokens.AccessToken)
	if disable.Code != http.StatusNoContent {
		t.Fatalf("disable status = %d (%s)", disable.Code, disable.Body.String())
	}
	assertTOTPEnabled(t, database, userID, false)
	var remaining int
	if err := database.Pool.QueryRow(ctx, `SELECT count(*) FROM mfa_recovery_codes WHERE user_id = $1`, userID).Scan(&remaining); err != nil {
		t.Fatalf("count remaining recovery codes: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("%d recovery codes remain after disable", remaining)
	}
	var encrypted []byte
	if err := database.Pool.QueryRow(ctx, `SELECT totp_secret_enc FROM user_credentials WHERE user_id = $1`, userID).Scan(&encrypted); err != nil {
		t.Fatalf("query TOTP secret: %v", err)
	}
	if len(encrypted) != 0 {
		t.Fatal("TOTP secret was not cleared on disable")
	}

	// Password login no longer asks for a second factor.
	if loginWithPassword(t, router, email, password) == "" {
		t.Fatal("password login failed after disabling TOTP")
	}
}

func loginWithPassword(t *testing.T, router http.Handler, email, password string) string {
	t.Helper()
	rec := doAuthRequest(t, router, http.MethodPost, "/v1/auth/login", "web", map[string]string{
		"identifier": email, "password": password,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("login status = %d (%s)", rec.Code, rec.Body.String())
	}
	var tokens struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &tokens); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	return tokens.AccessToken
}

func mfaTicket(t *testing.T, router http.Handler, email, password string) string {
	t.Helper()
	rec := doAuthRequest(t, router, http.MethodPost, "/v1/auth/login", "web", map[string]string{
		"identifier": email, "password": password,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("MFA login status = %d (%s)", rec.Code, rec.Body.String())
	}
	var body struct {
		MFARequired bool   `json:"mfa_required"`
		MFATicket   string `json:"mfa_ticket"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode MFA login: %v", err)
	}
	if !body.MFARequired || body.MFATicket == "" {
		t.Fatalf("login did not return an MFA ticket: %s", rec.Body.String())
	}
	return body.MFATicket
}

func assertTOTPEnabled(t *testing.T, database *db.DB, userID uuid.UUID, want bool) {
	t.Helper()
	var got bool
	err := database.Pool.QueryRow(context.Background(), `
		SELECT totp_enabled FROM user_credentials WHERE user_id = $1`, userID).Scan(&got)
	if err != nil {
		t.Fatalf("query TOTP state: %v", err)
	}
	if got != want {
		t.Fatalf("totp_enabled = %t, want %t", got, want)
	}
}
