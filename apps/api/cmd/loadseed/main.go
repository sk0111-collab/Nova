// Command loadseed provisions disposable local data for the k6 load tests.
// It writes access tokens only to a local artifact directory and never logs
// them. Everything it creates is rooted at a caller-supplied prefix so a run
// can be cleaned up by rerunning with the same prefix.
package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
)

type wsRow struct {
	Token     string `json:"token"`
	DeviceID  string `json:"device_id"`
	ClientIP  string `json:"client_ip"`
	Ticket    string `json:"ticket"`
	UserID    string `json:"-"`
	SessionID string `json:"-"`
}

type burstRow struct {
	Token           string `json:"token"`
	SenderDeviceID  string `json:"sender_device_id"`
	ConversationID  string `json:"conversation_id"`
	RecipientDevice string `json:"recipient_device_id"`
	ClientIP        string `json:"client_ip"`
}

// loadTicketTTL outlives a full k6 WebSocket run. The server consumes each
// ticket exactly once when the socket connects.
const loadTicketTTL = 20 * time.Minute

type issuedToken struct {
	AccessToken string
	SessionID   uuid.UUID
}

type seededUser struct {
	ID       uuid.UUID
	Token    issuedToken
	DeviceID uuid.UUID
	ClientIP string
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "loadseed:", err)
		os.Exit(1)
	}
}

func run() error {
	prefix := flag.String("prefix", "ld", "lowercase alphanumeric prefix for disposable usernames/emails")
	wsUsers := flag.Int("ws-users", 1000, "users seeded for WebSocket and feed tests")
	devicesPerUser := flag.Int("devices-per-user", 10, "active devices per WebSocket user")
	burstUsers := flag.Int("burst-users", 1000, "single-device users seeded for message burst tests")
	out := flag.String("out", os.Getenv("NOVA_LOAD_OUT"), "artifact directory for JSONL token files")
	ticketsOnly := flag.Bool("tickets-only", false, "issue synthetic single-use WS tickets without touching Postgres")
	flag.Parse()

	if *out == "" {
		*out = filepath.Join("..", "..", "data", "load")
	}
	if !filepath.IsAbs(*out) {
		if abs, err := filepath.Abs(*out); err == nil {
			*out = abs
		}
	}
	fmt.Println("loadseed: output", *out)
	if *wsUsers < 1 || *devicesPerUser < 1 {
		return fmt.Errorf("ws-users and devices-per-user must be >= 1")
	}
	if !*ticketsOnly && *burstUsers < 2 {
		return fmt.Errorf("burst-users must be >= 2")
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	// The WebSocket load test only needs single-use Redis tickets: the upgrade
	// path consumes the ticket and never validates the device in Postgres. The
	// tickets-only mode therefore exercises the real socket path without a
	// large, checkpoint-triggering database seed.
	if *ticketsOnly {
		return issueSyntheticTickets(ctx, cfg, *wsUsers**devicesPerUser, *out)
	}

	database, err := db.New(ctx, cfg.DBURL)
	if err != nil {
		return err
	}
	defer database.Close()

	hash, err := auth.HashPassword("LoadTestPassword9!")
	if err != nil {
		return fmt.Errorf("hash disposable password: %w", err)
	}

	wsRows := make([]wsRow, 0, *wsUsers**devicesPerUser)
	burstRows := make([]burstRow, 0, *burstUsers)
	fmt.Printf("loadseed: cleaning prefix %s\n", *prefix)
	if err := database.WithTx(ctx, func(tx pgx.Tx) error {
		pattern := fmt.Sprintf("%s%%@load.test", *prefix)
		if _, err := tx.Exec(ctx, `
			DELETE FROM group_events WHERE conversation_id IN (
				SELECT id FROM conversations WHERE created_by IN (
					SELECT id FROM users WHERE email LIKE $1))`, pattern); err != nil {
			return fmt.Errorf("clean previous load events: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			DELETE FROM conversations WHERE created_by IN (
				SELECT id FROM users WHERE email LIKE $1)`, pattern); err != nil {
			return fmt.Errorf("clean previous load conversations: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM users WHERE email LIKE $1`, pattern); err != nil {
			return fmt.Errorf("clean previous load users: %w", err)
		}

		for i := 0; i < *wsUsers; i++ {
			user, err := createUser(ctx, tx, cfg, hash, fmt.Sprintf("%su%04d", *prefix, i), i)
			if err != nil {
				return err
			}
			for d := 0; d < *devicesPerUser; d++ {
				device, err := createDevice(ctx, tx, user.ID, user.Token.SessionID, d+1, "k6-ws")
				if err != nil {
					return err
				}
				wsRows = append(wsRows, wsRow{
					Token:     user.Token.AccessToken,
					DeviceID:  device.String(),
					ClientIP:  clientIP(i**devicesPerUser + d),
					UserID:    user.ID.String(),
					SessionID: user.Token.SessionID.String(),
				})
			}
			if (i+1)%100 == 0 {
				fmt.Printf("loadseed: ws users %d/%d\n", i+1, *wsUsers)
			}
		}

		burstSeeded := make([]seededUser, 0, *burstUsers)
		for i := 0; i < *burstUsers; i++ {
			user, err := createUser(ctx, tx, cfg, hash, fmt.Sprintf("%sb%04d", *prefix, i), 100000+i)
			if err != nil {
				return err
			}
			device, err := createDevice(ctx, tx, user.ID, user.Token.SessionID, 1, "k6-burst")
			if err != nil {
				return err
			}
			user.DeviceID = device
			burstSeeded = append(burstSeeded, user)
			if (i+1)%100 == 0 {
				fmt.Printf("loadseed: burst users %d/%d\n", i+1, *burstUsers)
			}
		}
		for i := 0; i+1 < len(burstSeeded); i += 2 {
			left, right := burstSeeded[i], burstSeeded[i+1]
			conversation, err := createDirect(ctx, tx, left.ID, right.ID)
			if err != nil {
				return err
			}
			burstRows = append(burstRows,
				burstRow{
					Token:           left.Token.AccessToken,
					SenderDeviceID:  left.DeviceID.String(),
					ConversationID:  conversation.String(),
					RecipientDevice: right.DeviceID.String(),
					ClientIP:        left.ClientIP,
				},
				burstRow{
					Token:           right.Token.AccessToken,
					SenderDeviceID:  right.DeviceID.String(),
					ConversationID:  conversation.String(),
					RecipientDevice: left.DeviceID.String(),
					ClientIP:        right.ClientIP,
				},
			)
		}
		return nil
	}); err != nil {
		return err
	}

	// Pre-provision the single-use WebSocket tickets so a 10k-socket run does
	// not also have to issue 10k HTTP tickets on this small host. The ticket
	// format is identical to Server.CreateTicket: random bytes in Redis under
	// their SHA-256 hash, with the raw value returned to the client.
	redisOptions, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		return fmt.Errorf("parse redis URL: %w", err)
	}
	redisOptions.PoolSize = 64
	redisOptions.ReadTimeout = 30 * time.Second
	redisOptions.WriteTimeout = 30 * time.Second
	redisOptions.PoolTimeout = 30 * time.Second
	rdb := redis.NewClient(redisOptions)
	defer func() { _ = rdb.Close() }()
	if err := rdb.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("ping redis: %w", err)
	}
	pipe := rdb.Pipeline()
	for i := range wsRows {
		ticket, key, claims, err := newLoadTicket(wsRows[i].UserID, wsRows[i].SessionID, wsRows[i].DeviceID)
		if err != nil {
			return err
		}
		pipe.Set(ctx, key, claims, loadTicketTTL)
		wsRows[i].Ticket = ticket
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("store load tickets: %w", err)
	}

	if err := writeWSRows(filepath.Join(*out, "ws.jsonl"), wsRows); err != nil {
		return err
	}
	if err := writeBurstRows(filepath.Join(*out, "burst.jsonl"), burstRows); err != nil {
		return err
	}
	fmt.Printf("loadseed: seeded %d ws devices and %d burst rows into %s\n", len(wsRows), len(burstRows), *out)
	return nil
}

// newLoadTicket returns the raw ticket, its Redis key, and the JSON claims.
// It mirrors realtime.CreateTicket without logging the raw value.
func newLoadTicket(userID, sessionID, deviceID string) (string, string, []byte, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", nil, fmt.Errorf("generate load ticket: %w", err)
	}
	ticket := base64.RawURLEncoding.EncodeToString(raw)
	claims, err := json.Marshal(struct {
		UserID    string `json:"user_id"`
		DeviceID  string `json:"device_id"`
		SessionID string `json:"session_id"`
	}{UserID: userID, DeviceID: deviceID, SessionID: sessionID})
	if err != nil {
		return "", "", nil, fmt.Errorf("encode load ticket claims: %w", err)
	}
	sum := sha256.Sum256([]byte(ticket))
	key := "wsticket:" + base64.RawURLEncoding.EncodeToString(sum[:])
	return ticket, key, claims, nil
}

// issueSyntheticTickets writes count single-use tickets to Redis and records
// the raw values in ws.jsonl. Claims use fresh UUIDs because the WebSocket
// upgrade path trusts the ticket and does not look up the device; the drain
// query simply finds no envelopes. This keeps the 10k socket target isolated
// from a heavy Postgres seed on small load generators.
func issueSyntheticTickets(ctx context.Context, cfg *config.Config, count int, out string) error {
	if count < 1 {
		return fmt.Errorf("ticket count must be >= 1")
	}
	redisOptions, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		return fmt.Errorf("parse redis URL: %w", err)
	}
	redisOptions.PoolSize = 64
	redisOptions.ReadTimeout = 30 * time.Second
	redisOptions.WriteTimeout = 30 * time.Second
	redisOptions.PoolTimeout = 30 * time.Second
	rdb := redis.NewClient(redisOptions)
	defer func() { _ = rdb.Close() }()
	if err := rdb.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("ping redis: %w", err)
	}

	rows := make([]wsRow, 0, count)
	pipe := rdb.Pipeline()
	for i := 0; i < count; i++ {
		row := wsRow{
			DeviceID:  uuid.NewString(),
			ClientIP:  clientIP(i),
			UserID:    uuid.NewString(),
			SessionID: uuid.NewString(),
		}
		ticket, key, claims, err := newLoadTicket(row.UserID, row.SessionID, row.DeviceID)
		if err != nil {
			return err
		}
		pipe.Set(ctx, key, claims, loadTicketTTL)
		row.Ticket = ticket
		rows = append(rows, row)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("store load tickets: %w", err)
	}
	if err := writeWSRows(filepath.Join(out, "ws.jsonl"), rows); err != nil {
		return err
	}
	fmt.Printf("loadseed: issued %d synthetic ws tickets into %s\n", len(rows), out)
	return nil
}

func createUser(ctx context.Context, tx pgx.Tx, cfg *config.Config, hash, username string, index int) (seededUser, error) {
	var result seededUser
	id := uuid.New()
	email := fmt.Sprintf("%s@load.test", username)
	refresh, err := auth.NewToken()
	if err != nil {
		return result, fmt.Errorf("create refresh token: %w", err)
	}
	sessionID := uuid.New()
	if _, err := tx.Exec(ctx, `
		INSERT INTO users (id, email, username, email_verified_at)
		VALUES ($1, $2, $3, now())`, id, email, username); err != nil {
		return result, fmt.Errorf("insert user: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO user_profiles (user_id, display_name) VALUES ($1, 'Load Test')`, id); err != nil {
		return result, fmt.Errorf("insert profile: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO user_credentials (user_id, password_hash) VALUES ($1, $2)`, id, hash); err != nil {
		return result, fmt.Errorf("insert credentials: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO sessions (id, user_id, family_id, refresh_token_hash, client, expires_at)
		VALUES ($1, $2, $3, $4, 'ios', $5)`,
		sessionID, id, uuid.New(), refresh.Hash, time.Now().UTC().Add(30*24*time.Hour)); err != nil {
		return result, fmt.Errorf("insert session: %w", err)
	}
	access, err := auth.IssueAccessToken(cfg.JWTSecret, id.String(), sessionID.String(), time.Now().UTC())
	if err != nil {
		return result, fmt.Errorf("issue access token: %w", err)
	}
	result.ID = id
	result.Token = issuedToken{AccessToken: access, SessionID: sessionID}
	result.ClientIP = clientIP(index)
	return result, nil
}

func createDevice(ctx context.Context, tx pgx.Tx, userID, sessionID uuid.UUID, keySeed int, name string) (uuid.UUID, error) {
	id := uuid.New()
	if _, err := tx.Exec(ctx, `
		INSERT INTO devices (id, user_id, session_id, name, platform, registration_id,
		                     identity_key, signed_prekey_id, signed_prekey, signed_prekey_sig)
		VALUES ($1, $2, $3, $4, 'web', $5, $6, $5, $7, $8)`,
		id, userID, sessionID, fmt.Sprintf("%s-%d", name, keySeed), keySeed,
		bytesOf(keySeed, 65), bytesOf(keySeed+1, 65), bytesOf(keySeed+2, 64)); err != nil {
		return uuid.Nil, fmt.Errorf("insert device: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO one_time_prekeys (device_id, key_id, public_key) VALUES ($1, $2, $3)`,
		id, keySeed, bytesOf(keySeed+1, 65)); err != nil {
		return uuid.Nil, fmt.Errorf("insert prekey: %w", err)
	}
	return id, nil
}

func createDirect(ctx context.Context, tx pgx.Tx, left, right uuid.UUID) (uuid.UUID, error) {
	id := uuid.New()
	ids := []string{left.String(), right.String()}
	sort.Strings(ids)
	if _, err := tx.Exec(ctx, `
		INSERT INTO conversations (id, type, direct_key, created_by)
		VALUES ($1, 'direct', $2, $3)`, id, ids[0]+":"+ids[1], left); err != nil {
		return uuid.Nil, fmt.Errorf("insert conversation: %w", err)
	}
	for _, member := range []uuid.UUID{left, right} {
		if _, err := tx.Exec(ctx, `
			INSERT INTO conversation_members (conversation_id, user_id, role)
			VALUES ($1, $2, 'member')`, id, member); err != nil {
			return uuid.Nil, fmt.Errorf("insert member: %w", err)
		}
	}
	return id, nil
}

func writeWSRows(path string, rows []wsRow) error {
	file, err := createArtifact(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	for _, row := range rows {
		if err := json.NewEncoder(file).Encode(row); err != nil {
			return fmt.Errorf("write row: %w", err)
		}
	}
	return nil
}

func writeBurstRows(path string, rows []burstRow) error {
	file, err := createArtifact(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	for _, row := range rows {
		if err := json.NewEncoder(file).Encode(row); err != nil {
			return fmt.Errorf("write row: %w", err)
		}
	}
	return nil
}

func createArtifact(path string) (*os.File, error) {
	clean, err := localArtifactPath(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(clean), 0o755); err != nil {
		return nil, fmt.Errorf("create artifact dir: %w", err)
	}
	file, err := os.Create(clean)
	if err != nil {
		return nil, fmt.Errorf("create %s: %w", clean, err)
	}
	return file, nil
}

// localArtifactPath confines artifact writes to the workspace. -out is
// operator-supplied, so resolve and validate it explicitly rather than
// trusting the raw flag value as a filesystem path.
func localArtifactPath(path string) (string, error) {
	root, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("resolve workspace: %w", err)
	}
	abs := path
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(root, abs)
	}
	abs = filepath.Clean(abs)
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("artifact path must be inside the workspace: %q", path)
	}
	return filepath.Join(root, rel), nil
}

func bytesOf(value, length int) []byte {
	out := make([]byte, length)
	for i := range out {
		// Mask to the byte range: value and i are arbitrary ints.
		out[i] = byte((value + i) & 0xff)
	}
	return out
}

func clientIP(index int) string {
	return fmt.Sprintf("10.0.%d.%d", 1+(index/254)%254, 1+index%254)
}
