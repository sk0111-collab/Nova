// Package migrations embeds the SQL migration files so the migration command
// can run from any working directory.
package migrations

import "embed"

// FS contains every *.sql migration file in this directory.
//
//go:embed *.sql
var FS embed.FS
