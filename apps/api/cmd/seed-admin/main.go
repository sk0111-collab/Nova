// Command seed-admin creates a development administrator. It never prints or
// logs the supplied password.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/nova/nova/apps/api/internal/admin"
	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/db"
)

func main() {
	if err := run(); err != nil {
		slog.Error("seed-admin failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	databaseURL := strings.TrimSpace(os.Getenv("NOVA_DB_URL"))
	email := strings.ToLower(strings.TrimSpace(os.Getenv("NOVA_ADMIN_EMAIL")))
	password := os.Getenv("NOVA_ADMIN_PASSWORD")
	role := strings.TrimSpace(os.Getenv("NOVA_ADMIN_ROLE"))

	if databaseURL == "" || email == "" || password == "" || role == "" {
		return errors.New("NOVA_DB_URL, NOVA_ADMIN_EMAIL, NOVA_ADMIN_PASSWORD and NOVA_ADMIN_ROLE are required")
	}
	if !admin.ValidRole(role) {
		return fmt.Errorf("NOVA_ADMIN_ROLE %q is not a recognized admin role", role)
	}
	if err := auth.ValidatePassword(password, "", email); err != nil {
		return fmt.Errorf("NOVA_ADMIN_PASSWORD: %w", err)
	}

	ctx := context.Background()
	database, err := db.New(ctx, databaseURL)
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	defer database.Close()

	var existing int
	err = database.Pool.QueryRow(ctx, `SELECT 1 FROM admin_users WHERE email = $1`, email).Scan(&existing)
	if err == nil {
		fmt.Printf("admin %s already exists; no changes made\n", email)
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("check admin: %w", err)
	}

	hash, err := auth.HashPassword(password)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	if _, err := database.Pool.Exec(ctx, `
		INSERT INTO admin_users (email, password_hash, role)
		VALUES ($1, $2, $3)`, email, hash, role); err != nil {
		return fmt.Errorf("insert admin: %w", err)
	}
	fmt.Printf("seeded admin %s with role %s; TOTP setup is required at first login\n", email, role)
	return nil
}
