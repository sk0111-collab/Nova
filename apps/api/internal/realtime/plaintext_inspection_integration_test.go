//go:build integration

package realtime_test

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nova/nova/apps/api/internal/db"
)

// TestNoPlaintextStoredAfterSend proves the confidentiality invariant from
// Section 9.5/P4-T8: after an end-to-end encrypted message is sent, no table
// in the database contains the plaintext bytes. Only the opaque ciphertext
// the server was given is persisted.
func TestNoPlaintextStoredAfterSend(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test")
	}
	env := newTestEnv(t)
	ctx := context.Background()

	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	emailA := "pt-a-" + suffix + "@example.test"
	emailB := "pt-b-" + suffix + "@example.test"
	userA := rtSeedUser(t, env.database, emailA, "pt_a_"+suffix)
	userB := rtSeedUser(t, env.database, emailB, "pt_b_"+suffix)
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = env.database.Pool.Exec(cleanupCtx, `
			DELETE FROM conversations WHERE created_by = ANY($1::uuid[])`, []uuid.UUID{userA, userB})
		_, _ = env.database.Pool.Exec(cleanupCtx, `DELETE FROM users WHERE id = ANY($1::uuid[])`, []uuid.UUID{userA, userB})
	})

	tokenA := rtLogin(t, env.router, emailA)
	tokenB := rtLogin(t, env.router, emailB)
	deviceA := rtRegisterDevice(t, env.router, tokenA, 18)
	deviceB := rtRegisterDevice(t, env.router, tokenB, 19)
	conversation := rtCreateDirect(t, env.router, tokenA, userB.String())

	// Simulate client-side encryption: the plaintext is transformed into
	// opaque ciphertext before it ever reaches the server. The server only
	// ever sees the ciphertext bytes.
	plaintext := "E2EE_PLAINTEXT_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	ciphertext := make([]byte, len(plaintext))
	for i := range plaintext {
		ciphertext[i] = plaintext[i] ^ 0x5a
	}
	messageID := rtSend(t, env, tokenA, deviceA, conversation.ID, deviceB, string(ciphertext))

	// Positive control: the exact ciphertext the server received is stored.
	// This proves the inspection below is reading real message data.
	var stored []byte
	if err := env.database.Pool.QueryRow(ctx,
		`SELECT ciphertext FROM message_envelopes WHERE message_id = $1`, uuid.MustParse(messageID)).
		Scan(&stored); err != nil {
		t.Fatalf("load stored ciphertext: %v", err)
	}
	if !bytes.Equal(stored, ciphertext) {
		t.Fatal("stored ciphertext does not match what was sent")
	}

	assertNoPlaintextAnywhere(t, env.database, plaintext)
}

// assertNoPlaintextAnywhere scans every base table and bytea column in the
// public schema for the given secret, failing if it appears anywhere.
func assertNoPlaintextAnywhere(t *testing.T, database *db.DB, secret string) {
	t.Helper()
	ctx := context.Background()

	tables, err := database.Pool.Query(ctx, `
		SELECT table_name FROM information_schema.tables
		WHERE table_schema = 'public' AND table_type = 'BASE TABLE'
		ORDER BY table_name`)
	if err != nil {
		t.Fatalf("list tables: %v", err)
	}
	var names []string
	for tables.Next() {
		var name string
		if err := tables.Scan(&name); err != nil {
			tables.Close()
			t.Fatalf("scan table name: %v", err)
		}
		names = append(names, name)
	}
	tables.Close()

	for _, name := range names {
		query := fmt.Sprintf(
			`SELECT count(*) FROM public."%s" t WHERE to_jsonb(t)::text LIKE '%%' || $1 || '%%'`, name)
		var count int
		if err := database.Pool.QueryRow(ctx, query, secret).Scan(&count); err != nil {
			t.Fatalf("inspect table %s: %v", name, err)
		}
		if count > 0 {
			t.Errorf("plaintext found in table %s (%d rows)", name, count)
		}
	}

	// to_jsonb renders bytea as hex, so inspect raw bytes in dedicated columns.
	byteCols, err := database.Pool.Query(ctx, `
		SELECT table_name, column_name FROM information_schema.columns
		WHERE table_schema = 'public' AND data_type = 'bytea'
		ORDER BY table_name, column_name`)
	if err != nil {
		t.Fatalf("list bytea columns: %v", err)
	}
	type column struct{ table, name string }
	var columns []column
	for byteCols.Next() {
		var c column
		if err := byteCols.Scan(&c.table, &c.name); err != nil {
			byteCols.Close()
			t.Fatalf("scan bytea column: %v", err)
		}
		columns = append(columns, c)
	}
	byteCols.Close()

	for _, c := range columns {
		query := fmt.Sprintf(
			`SELECT count(*) FROM public."%s" WHERE position(convert_to($1, 'UTF8') in "%s") > 0`,
			c.table, c.name)
		var count int
		if err := database.Pool.QueryRow(ctx, query, secret).Scan(&count); err != nil {
			t.Fatalf("inspect bytea %s.%s: %v", c.table, c.name, err)
		}
		if count > 0 {
			t.Errorf("plaintext bytes found in %s.%s (%d rows)", c.table, c.name, count)
		}
	}
}
