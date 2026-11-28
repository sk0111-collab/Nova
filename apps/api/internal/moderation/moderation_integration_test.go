//go:build integration

package moderation_test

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

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/moderation"
)

func TestCreateReportAndEvidenceBoundary(t *testing.T) {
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

	identity := auth.NewService(database, rdb, cfg, nil)
	router := moderation.NewHandler(moderation.NewService(database), identity.RequireAuth)
	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	reporterID, targetID, sessionID := uuid.New(), uuid.New(), uuid.New()
	for _, entry := range []struct {
		id   uuid.UUID
		name string
	}{
		{reporterID, "rep_" + suffix[:12]},
		{targetID, "tgt_" + suffix[:12]},
	} {
		if _, err := database.Pool.Exec(ctx, `
			INSERT INTO users (id, username, email) VALUES ($1, $2, $3)`,
			entry.id, entry.name, entry.name+"@example.test"); err != nil {
			t.Fatalf("seed user: %v", err)
		}
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO sessions (id, user_id, family_id, refresh_token_hash, client, expires_at)
		VALUES ($1, $2, $3, $4, 'web', $5)`, sessionID, reporterID, uuid.New(),
		[]byte("report-refresh-"+suffix), time.Now().UTC().Add(time.Hour)); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	t.Cleanup(func() {
		_, _ = database.Pool.Exec(ctx, `DELETE FROM users WHERE id = ANY($1::uuid[])`,
			[]uuid.UUID{reporterID, targetID})
	})
	token, err := auth.IssueAccessToken(cfg.JWTSecret, reporterID.String(), sessionID.String(), time.Now().UTC())
	if err != nil {
		t.Fatalf("issue user token: %v", err)
	}

	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	created := post(`{"target_type":"user","target_id":"` + targetID.String() +
		`","reason":"spam","details":"Repeated spam"}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("user report status = %d (%s)", created.Code, created.Body.String())
	}
	var report struct {
		ID        uuid.UUID `json:"id"`
		Status    string    `json:"status"`
		CreatedAt time.Time `json:"created_at"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if report.ID == uuid.Nil || report.Status != "open" || report.CreatedAt.IsZero() {
		t.Fatalf("report body = %#v", report)
	}
	var reporterIDFromDB uuid.UUID
	var hasEvidence bool
	if err := database.Pool.QueryRow(ctx, `
		SELECT reporter_id, evidence IS NOT NULL FROM reports WHERE id = $1`, report.ID).
		Scan(&reporterIDFromDB, &hasEvidence); err != nil {
		t.Fatalf("query report: %v", err)
	}
	if reporterIDFromDB != reporterID || hasEvidence {
		t.Fatalf("stored reporter = %s, evidence present = %v", reporterIDFromDB, hasEvidence)
	}

	messageID := uuid.New()
	messageBody := `{"target_type":"message","target_id":"` + messageID.String() +
		`","reason":"harassment","evidence":{"conversation_id":"` + uuid.NewString() +
		`","sender_user_id":"` + targetID.String() + `","excerpt":"selected text","extra":"ignored"}}`
	messageReport := post(messageBody)
	if messageReport.Code != http.StatusCreated {
		t.Fatalf("message report status = %d (%s)", messageReport.Code, messageReport.Body.String())
	}
	var messageReportID uuid.UUID
	if err := json.Unmarshal(messageReport.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode message report: %v", err)
	}
	messageReportID = report.ID
	var rawEvidence []byte
	if err := database.Pool.QueryRow(ctx, `
		SELECT evidence::text FROM reports WHERE id = $1`, messageReportID).Scan(&rawEvidence); err != nil {
		t.Fatalf("query message evidence: %v", err)
	}
	var evidence map[string]any
	if err := json.Unmarshal(rawEvidence, &evidence); err != nil {
		t.Fatalf("decode evidence: %v", err)
	}
	if len(evidence) != 3 || evidence["excerpt"] != "selected text" || evidence["sender_user_id"] != targetID.String() {
		t.Fatalf("stored evidence = %#v", evidence)
	}
	if _, ok := evidence["extra"]; ok {
		t.Fatal("extra evidence field was persisted")
	}

	badCases := []struct {
		name string
		body string
		code int
	}{
		{"missing evidence", `{"target_type":"message","target_id":"` + uuid.NewString() + `","reason":"spam"}`, http.StatusBadRequest},
		{"evidence on user report", `{"target_type":"user","target_id":"` + targetID.String() +
			`","reason":"spam","evidence":{"conversation_id":"` + uuid.NewString() +
			`","sender_user_id":"` + targetID.String() + `","excerpt":"x"}}`, http.StatusBadRequest},
		{"unknown field", `{"target_type":"user","target_id":"` + targetID.String() +
			`","reason":"spam","unexpected":true}`, http.StatusBadRequest},
		{"missing target", `{"target_type":"user","target_id":"` + uuid.NewString() +
			`","reason":"spam"}`, http.StatusNotFound},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := post(tc.body)
			if rec.Code != tc.code {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, tc.code, rec.Body.String())
			}
		})
	}

	anonymous := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/",
		bytes.NewReader([]byte(`{"target_type":"user","target_id":"`+targetID.String()+`","reason":"spam"}`)))
	anonymous.Header.Set("Content-Type", "application/json")
	anonRec := httptest.NewRecorder()
	router.ServeHTTP(anonRec, anonymous)
	if anonRec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", anonRec.Code)
	}
}
