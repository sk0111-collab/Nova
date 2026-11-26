//go:build integration

package db_test

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/docker/go-connections/nat"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/nova/nova/apps/api/internal/db"
)

// hostPortReady waits from the test process instead of using testcontainers'
// default internal exec check. Docker's exec API intermittently times out on
// this host even after Postgres is accepting connections; a direct pgx Ping
// through the mapped port is both closer to how the test uses the container
// and independent of that flaky exec path.
type hostPortReady struct {
	port    nat.Port
	timeout time.Duration
}

var _ wait.Strategy = (*hostPortReady)(nil)

func (h *hostPortReady) WaitUntilReady(ctx context.Context, target wait.StrategyTarget) error {
	deadline := time.Now().Add(h.timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		host, err := target.Host(ctx)
		if err != nil {
			lastErr = err
		} else if port, err := target.MappedPort(ctx, h.port); err != nil {
			lastErr = err
		} else {
			dsn := fmt.Sprintf("postgres://nova:nova_dev@%s/nova?sslmode=disable",
				net.JoinHostPort(host, port.Port()))
			conn, err := sql.Open("pgx", dsn)
			if err != nil {
				lastErr = err
			} else {
				pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				lastErr = conn.PingContext(pingCtx)
				cancel()
				_ = conn.Close()
				if lastErr == nil {
					return nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("wait for host port %s: %w", h.port, lastErr)
}

// sectionSixTables is every table defined by NOVA_BUILD_SPEC.md Section 6.
var sectionSixTables = []string{
	"users", "user_profiles", "user_credentials", "mfa_recovery_codes", "passkeys",
	"email_tokens", "sessions", "email_outbox", "devices", "one_time_prekeys",
	"conversations", "conversation_members", "group_events", "messages",
	"message_envelopes", "message_receipts", "attachments", "outbox", "follows",
	"blocks", "posts", "post_media", "post_hashtags", "comments", "likes",
	"stories", "story_views", "notifications", "push_tokens", "reports",
	"admin_users", "moderation_actions", "admin_audit_logs",
}

func TestMigrationsUpDownUpOnEmptyPostgres(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	ctx := context.Background()
	container, err := postgres.Run(ctx, "postgres:16-alpine",
		postgres.WithDatabase("nova"),
		postgres.WithUsername("nova"),
		postgres.WithPassword("nova_dev"),
		testcontainers.WithWaitStrategyAndDeadline(5*time.Minute, &hostPortReady{
			port:    nat.Port("5432/tcp"),
			timeout: 5 * time.Minute,
		}),
	)
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}
	t.Cleanup(func() { _ = container.Terminate(context.Background()) })

	conn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("connection string: %v", err)
	}

	for round := 1; round <= 2; round++ {
		if err := db.Up(conn); err != nil {
			t.Fatalf("up round %d: %v", round, err)
		}
		assertTablesExist(t, conn)
		if round == 1 {
			if err := db.Down(conn, 0); err != nil {
				t.Fatalf("down: %v", err)
			}
			assertNoSectionSixTables(t, conn)
		}
	}
}

func assertTablesExist(t *testing.T, dsn string) {
	t.Helper()
	conn, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer conn.Close()

	for _, table := range sectionSixTables {
		var name string
		err := conn.QueryRow(`SELECT tablename FROM pg_tables WHERE schemaname = 'public' AND tablename = $1`, table).Scan(&name)
		if err != nil {
			t.Errorf("table %q missing after migration: %v", table, err)
		}
	}
}

func assertNoSectionSixTables(t *testing.T, dsn string) {
	t.Helper()
	conn, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer conn.Close()

	for _, table := range sectionSixTables {
		var count int
		if err := conn.QueryRow(`SELECT COUNT(*) FROM pg_tables WHERE schemaname = 'public' AND tablename = $1`, table).Scan(&count); err != nil {
			t.Fatalf("query table %q: %v", table, err)
		}
		if count != 0 {
			t.Errorf("table %q still exists after down migration", table)
		}
	}
}

func TestSectionSixTableListIsUnique(t *testing.T) {
	seen := make(map[string]bool, len(sectionSixTables))
	for _, table := range sectionSixTables {
		if seen[table] {
			t.Fatalf("duplicate table %q in expected list", table)
		}
		seen[table] = true
	}
	if len(seen) != 33 {
		t.Fatalf("expected 33 Section 6 tables, got %d", len(seen))
	}
}
