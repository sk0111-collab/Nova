//go:build integration

package admin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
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

// TestAdminOperations exercises every Section 8.11 surface added in P11-T4:
// user search/detail, suspension, reinstatement, session revocation, report
// queue/detail/resolve, public content removal, dashboard counts and audit
// logs. It also proves message reports expose only submitted evidence.
func TestAdminOperations(t *testing.T) {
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
	service := admin.NewService(database, rdb, cfg)
	service.SetUserOperations(identity, rdb)
	router := admin.NewHandler(service)

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	adminID, moderatorID, supportID := uuid.New(), uuid.New(), uuid.New()
	targetID, reporterID := uuid.New(), uuid.New()
	sessionID, deviceID := uuid.New(), uuid.New()
	postID, secondPostID, commentID, storyID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	userReportID, postReportID, messageReportID := uuid.New(), uuid.New(), uuid.New()

	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO admin_users (id, email, password_hash, role) VALUES
		  ($1, $2, 'not-used', $3), ($4, $5, 'not-used', $6), ($7, $8, 'not-used', $9)`,
		adminID, "ops-super-"+suffix+"@example.test", admin.RoleSuperAdmin,
		supportID, "ops-support-"+suffix+"@example.test", admin.RoleSupport,
		moderatorID, "ops-moderator-"+suffix+"@example.test", admin.RoleModerator); err != nil {
		t.Fatalf("seed admins: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO users (id, username, email) VALUES
		  ($1, $2, $3), ($4, $5, $6)`,
		targetID, "ops_target_"+suffix[:10], "target-"+suffix+"@example.test",
		reporterID, "ops_report_"+suffix[:10], "reporter-"+suffix+"@example.test"); err != nil {
		t.Fatalf("seed users: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO sessions (id, user_id, family_id, refresh_token_hash, client, expires_at)
		VALUES ($1, $2, $3, $4, 'web', $5)`,
		sessionID, targetID, uuid.New(), []byte("ops-refresh-"+suffix), time.Now().UTC().Add(time.Hour)); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO devices (id, user_id, session_id, name, platform, registration_id,
		                     identity_key, signed_prekey_id, signed_prekey, signed_prekey_sig)
		VALUES ($1, $2, $3, 'Web', 'web', 1, $4, 1, $5, $6)`,
		deviceID, targetID, sessionID, []byte("identity"), []byte("prekey"), []byte("sig")); err != nil {
		t.Fatalf("seed device: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO posts (id, author_id, body, visibility) VALUES
		  ($1, $2, 'Public post body', 'public'), ($3, $2, 'Second post body', 'public')`,
		postID, targetID, secondPostID); err != nil {
		t.Fatalf("seed posts: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO comments (id, post_id, author_id, body) VALUES ($1, $2, $3, 'Public comment body')`,
		commentID, postID, targetID); err != nil {
		t.Fatalf("seed comment: %v", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO stories (id, author_id, storage_key, kind, audience)
		VALUES ($1, $2, $3, 'image', 'followers')`, storyID, targetID, "public/story-"+suffix); err != nil {
		t.Fatalf("seed story: %v", err)
	}
	evidence := `{"conversation_id":"` + uuid.NewString() + `","sender_user_id":"` + targetID.String() +
		`","excerpt":"selected private text","extra":"must not be stored"}`
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO reports (id, reporter_id, target_type, target_id, reason, evidence) VALUES
		  ($1, $2, 'user', $3, 'spam', NULL),
		  ($4, $2, 'post', $5, 'harassment', NULL),
		  ($6, $2, 'message', $7, 'harassment', $8::jsonb)`,
		userReportID, reporterID, targetID, postReportID, postID, messageReportID, uuid.New(), evidence); err != nil {
		t.Fatalf("seed reports: %v", err)
	}
	t.Cleanup(func() {
		cleanup := []string{
			`DELETE FROM moderation_actions WHERE report_id = ANY($1::uuid[])`,
			`DELETE FROM reports WHERE id = ANY($1::uuid[])`,
			`DELETE FROM comments WHERE id = $1`,
			`DELETE FROM posts WHERE id = ANY($1::uuid[])`,
			`DELETE FROM stories WHERE id = $1`,
			`DELETE FROM devices WHERE id = $1`,
			`DELETE FROM sessions WHERE id = $1`,
			`DELETE FROM users WHERE id = ANY($1::uuid[])`,
			`DELETE FROM admin_users WHERE id = ANY($3::uuid[])`,
		}
		reportIDs := []uuid.UUID{userReportID, postReportID, messageReportID}
		_, _ = database.Pool.Exec(ctx, cleanup[0], reportIDs)
		_, _ = database.Pool.Exec(ctx, cleanup[1], reportIDs)
		_, _ = database.Pool.Exec(ctx, cleanup[2], commentID)
		_, _ = database.Pool.Exec(ctx, cleanup[3], []uuid.UUID{postID, secondPostID})
		_, _ = database.Pool.Exec(ctx, cleanup[4], storyID)
		_, _ = database.Pool.Exec(ctx, cleanup[5], deviceID)
		_, _ = database.Pool.Exec(ctx, cleanup[6], sessionID)
		_, _ = database.Pool.Exec(ctx, cleanup[7], []uuid.UUID{targetID, reporterID})
		_, _ = database.Pool.Exec(ctx, cleanup[8], []uuid.UUID{adminID, supportID}, []uuid.UUID{moderatorID})
	})

	token := func(id uuid.UUID, role string) string {
		t.Helper()
		raw, err := admin.IssueAccessToken(cfg.AdminJWTSecret, id.String(), role, time.Now().UTC())
		if err != nil {
			t.Fatalf("issue %s token: %v", role, err)
		}
		return raw
	}
	superToken := token(adminID, admin.RoleSuperAdmin)
	moderatorToken := token(moderatorID, admin.RoleModerator)
	supportToken := token(supportID, admin.RoleSupport)

	do := func(method, path string, body any, bearer string) *httptest.ResponseRecorder {
		t.Helper()
		var reader io.Reader
		if body != nil {
			encoded, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("encode request: %v", err)
			}
			reader = bytes.NewReader(encoded)
		}
		req := httptest.NewRequest(method, path, reader)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+bearer)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	expect := func(rec *httptest.ResponseRecorder, want int) {
		t.Helper()
		if rec.Code != want {
			t.Fatalf("status = %d, want %d (%s)", rec.Code, want, rec.Body.String())
		}
	}

	users := do(http.MethodGet, "/users?q="+suffix[:10]+"&status=active", nil, superToken)
	expect(users, http.StatusOK)
	assertExactKeys(t, users, "items", "next_cursor")
	var userPage struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(users.Body.Bytes(), &userPage); err != nil {
		t.Fatalf("decode users page: %v", err)
	}
	if len(userPage.Items) == 0 {
		t.Fatal("user search returned no rows")
	}
	assertExactKeys(t, userPage.Items[0], "id", "username", "email", "status", "visibility", "created_at")

	detail := do(http.MethodGet, "/users/"+targetID.String(), nil, superToken)
	expect(detail, http.StatusOK)
	assertExactKeys(t, detail, "id", "username", "email", "status", "visibility", "created_at",
		"display_name", "bio", "sessions", "device_count", "reports")

	dashboard := do(http.MethodGet, "/dashboard", nil, superToken)
	expect(dashboard, http.StatusOK)
	assertExactKeys(t, dashboard, "open_reports", "suspended_users", "active_sessions")

	denied := do(http.MethodPost, "/users/"+targetID.String()+"/suspend",
		map[string]string{"reason": "role check"}, supportToken)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("support suspend status = %d (%s)", denied.Code, denied.Body.String())
	}
	suspended := do(http.MethodPost, "/users/"+targetID.String()+"/suspend",
		map[string]string{"reason": "policy violation"}, superToken)
	expect(suspended, http.StatusOK)
	var status string
	if err := database.Pool.QueryRow(ctx, `SELECT status FROM users WHERE id = $1`, targetID).Scan(&status); err != nil {
		t.Fatalf("query suspended status: %v", err)
	}
	if status != "suspended" {
		t.Fatalf("user status = %q, want suspended", status)
	}
	assertRevoked(ctx, t, database, sessionID, deviceID)

	reinstated := do(http.MethodPost, "/users/"+targetID.String()+"/reinstate",
		map[string]string{"reason": "appeal accepted"}, superToken)
	expect(reinstated, http.StatusOK)
	if err := database.Pool.QueryRow(ctx, `SELECT status FROM users WHERE id = $1`, targetID).Scan(&status); err != nil {
		t.Fatalf("query reinstated status: %v", err)
	}
	if status != "active" {
		t.Fatalf("user status = %q, want active", status)
	}

	// Reinstate does not restore sessions; seed a fresh one for revocation.
	freshSession := uuid.New()
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO sessions (id, user_id, family_id, refresh_token_hash, client, expires_at)
		VALUES ($1, $2, $3, $4, 'web', $5)`, freshSession, targetID, uuid.New(),
		[]byte("ops-refresh-2-"+suffix), time.Now().UTC().Add(time.Hour)); err != nil {
		t.Fatalf("seed fresh session: %v", err)
	}
	t.Cleanup(func() { _, _ = database.Pool.Exec(ctx, `DELETE FROM sessions WHERE id = $1`, freshSession) })
	revoked := do(http.MethodPost, "/users/"+targetID.String()+"/revoke-sessions", nil, superToken)
	expect(revoked, http.StatusOK)
	var revokedAt any
	if err := database.Pool.QueryRow(ctx, `
		SELECT revoked_at FROM sessions WHERE id = $1`, freshSession).Scan(&revokedAt); err != nil {
		t.Fatalf("query revoked session: %v", err)
	}
	if revokedAt == nil {
		t.Fatal("revoke-sessions left a live session")
	}

	queue := do(http.MethodGet, "/reports?status=open", nil, superToken)
	expect(queue, http.StatusOK)
	assertExactKeys(t, queue, "items", "next_cursor")
	var queuePage struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(queue.Body.Bytes(), &queuePage); err != nil {
		t.Fatalf("decode reports page: %v", err)
	}
	if len(queuePage.Items) == 0 {
		t.Fatal("report queue returned no rows")
	}
	assertExactKeys(t, queuePage.Items[0], "id", "target_type", "target_id", "reason", "status", "created_at")

	messageDetail := do(http.MethodGet, "/reports/"+messageReportID.String(), nil, superToken)
	expect(messageDetail, http.StatusOK)
	var messageReport map[string]json.RawMessage
	if err := json.Unmarshal(messageDetail.Body.Bytes(), &messageReport); err != nil {
		t.Fatalf("decode message report: %v", err)
	}
	expectedDetailKeys := []string{"id", "target_type", "target_id", "reporter_id", "reason",
		"details", "status", "created_at", "resolved_at", "target", "evidence"}
	assertExactKeys(t, messageDetail, expectedDetailKeys...)
	var target any
	if err := json.Unmarshal(messageReport["target"], &target); err != nil || target != nil {
		t.Fatalf("message report target = %s, want null", messageReport["target"])
	}
	var evidenceObject map[string]any
	if err := json.Unmarshal(messageReport["evidence"], &evidenceObject); err != nil {
		t.Fatalf("decode evidence: %v", err)
	}
	if len(evidenceObject) != 3 || evidenceObject["excerpt"] != "selected private text" {
		t.Fatalf("evidence = %#v", evidenceObject)
	}
	if _, ok := evidenceObject["extra"]; ok {
		t.Fatal("submitted evidence exposed an extra field")
	}

	postDetail := do(http.MethodGet, "/reports/"+postReportID.String(), nil, superToken)
	expect(postDetail, http.StatusOK)
	var postReport struct {
		Target struct {
			Body string `json:"body"`
		} `json:"target"`
	}
	if err := json.Unmarshal(postDetail.Body.Bytes(), &postReport); err != nil {
		t.Fatalf("decode post report: %v", err)
	}
	if postReport.Target.Body != "Public post body" {
		t.Fatalf("reported public body = %q", postReport.Target.Body)
	}

	// P11 DoD: a moderator, not only a super admin, can action a report. The
	// same call must produce an audited 200 for the moderator role.
	resolved := do(http.MethodPost, "/reports/"+postReportID.String()+"/resolve",
		map[string]string{"action": "remove_content", "note": "Public spam removed"}, moderatorToken)
	expect(resolved, http.StatusOK)
	var moderatorResolveAudits int
	if err := database.Pool.QueryRow(ctx, `
		SELECT count(*) FROM admin_audit_logs
		WHERE admin_id = $1 AND action = 'POST /reports/{id}/resolve'
		  AND metadata->>'status' = '200' AND metadata->>'role' = 'moderator'`, moderatorID).
		Scan(&moderatorResolveAudits); err != nil {
		t.Fatalf("count moderator resolve audits: %v", err)
	}
	if moderatorResolveAudits == 0 {
		t.Fatal("moderator report action was not audited with status 200")
	}
	var reportStatus string
	if err := database.Pool.QueryRow(ctx, `SELECT status FROM reports WHERE id = $1`, postReportID).
		Scan(&reportStatus); err != nil {
		t.Fatalf("query resolved report: %v", err)
	}
	if reportStatus != "actioned" {
		t.Fatalf("resolved report status = %q", reportStatus)
	}
	var action string
	if err := database.Pool.QueryRow(ctx, `
		SELECT action FROM moderation_actions WHERE report_id = $1`, postReportID).Scan(&action); err != nil {
		t.Fatalf("query moderation action: %v", err)
	}
	if action != "remove_content" {
		t.Fatalf("moderation action = %q", action)
	}
	var deletedAt any
	if err := database.Pool.QueryRow(ctx, `SELECT deleted_at FROM posts WHERE id = $1`, postID).
		Scan(&deletedAt); err != nil {
		t.Fatalf("query removed post: %v", err)
	}
	if deletedAt == nil {
		t.Fatal("remove_content did not soft-delete the reported post")
	}

	userResolve := do(http.MethodPost, "/reports/"+userReportID.String()+"/resolve",
		map[string]string{"action": "suspend_user", "note": "Repeated abuse"}, superToken)
	expect(userResolve, http.StatusOK)
	if err := database.Pool.QueryRow(ctx, `SELECT status FROM users WHERE id = $1`, targetID).
		Scan(&status); err != nil {
		t.Fatalf("query report-suspended status: %v", err)
	}
	if status != "suspended" {
		t.Fatalf("user status after resolve = %q, want suspended", status)
	}

	deletedComment := do(http.MethodDelete, "/comments/"+commentID.String(), nil, superToken)
	expect(deletedComment, http.StatusOK)
	deletedPost := do(http.MethodDelete, "/posts/"+secondPostID.String(), nil, superToken)
	expect(deletedPost, http.StatusOK)

	audit := do(http.MethodGet, "/audit-logs", nil, superToken)
	expect(audit, http.StatusOK)
	assertExactKeys(t, audit, "items", "next_cursor")
	var auditPage struct {
		Items []struct {
			ID       int64           `json:"id"`
			AdminID  string          `json:"admin_id"`
			Action   string          `json:"action"`
			Metadata json.RawMessage `json:"metadata"`
		} `json:"items"`
	}
	if err := json.Unmarshal(audit.Body.Bytes(), &auditPage); err != nil {
		t.Fatalf("decode audit page: %v", err)
	}
	count := 0
	actions := make([]string, 0)
	for _, item := range auditPage.Items {
		if item.AdminID != adminID.String() {
			continue
		}
		count++
		actions = append(actions, item.Action)
		var metadata map[string]any
		if err := json.Unmarshal(item.Metadata, &metadata); err != nil {
			t.Fatalf("decode audit metadata: %v", err)
		}
		for key := range metadata {
			if key != "role" && key != "status" && key != "reason" {
				t.Fatalf("audit metadata contains unexpected key %q", key)
			}
		}
	}
	if count < 10 {
		t.Fatalf("audited actions for test admin = %d, want at least 10; got %v", count, actions)
	}
	sort.Strings(actions)
	joined := strings.Join(actions, "\n")
	for _, want := range []string{"GET /users", "GET /users/{id}", "POST /users/{id}/suspend",
		"POST /users/{id}/revoke-sessions", "GET /reports", "GET /reports/{id}",
		"POST /reports/{id}/resolve", "DELETE /comments/{id}", "DELETE /posts/{id}"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("audit actions missing %q: %v", want, actions)
		}
	}
	var deniedAudits int
	if err := database.Pool.QueryRow(ctx, `
		SELECT count(*) FROM admin_audit_logs
		WHERE admin_id = $1 AND action = 'POST /users/{id}/suspend denied'`, supportID).
		Scan(&deniedAudits); err != nil {
		t.Fatalf("count denied audits: %v", err)
	}
	if deniedAudits == 0 {
		t.Fatal("role denial was not audited")
	}
}

func assertRevoked(ctx context.Context, t *testing.T, database *db.DB, sessionID, deviceID uuid.UUID) {
	t.Helper()
	var revokedAt any
	if err := database.Pool.QueryRow(ctx, `SELECT revoked_at FROM sessions WHERE id = $1`, sessionID).
		Scan(&revokedAt); err != nil {
		t.Fatalf("query revoked session: %v", err)
	}
	if revokedAt == nil {
		t.Fatal("suspension left a live session")
	}
	var status string
	if err := database.Pool.QueryRow(ctx, `SELECT status FROM devices WHERE id = $1`, deviceID).
		Scan(&status); err != nil {
		t.Fatalf("query device status: %v", err)
	}
	if status != "revoked" {
		t.Fatalf("device status = %q, want revoked", status)
	}
}

// assertExactKeys checks only the top-level JSON object keys, keeping wire
// shapes explicit without depending on map iteration order.
func assertExactKeys(t *testing.T, source any, want ...string) {
	t.Helper()
	var raw []byte
	switch value := source.(type) {
	case *httptest.ResponseRecorder:
		raw = value.Body.Bytes()
	case io.Reader:
		data, err := io.ReadAll(value)
		if err != nil {
			t.Fatalf("read JSON: %v", err)
		}
		raw = data
	case map[string]any:
		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		assertStringSet(t, keys, want)
		return
	default:
		t.Fatalf("unsupported JSON source %T", source)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatalf("decode JSON object: %v; body = %s", err, raw)
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	assertStringSet(t, keys, want)
}

func assertStringSet(t *testing.T, got, want []string) {
	t.Helper()
	gotCopy := append([]string(nil), got...)
	wantCopy := append([]string(nil), want...)
	sort.Strings(gotCopy)
	sort.Strings(wantCopy)
	if strings.Join(gotCopy, ",") != strings.Join(wantCopy, ",") {
		t.Fatalf("JSON keys = %v, want %v", gotCopy, wantCopy)
	}
}
