// Command migrate applies or rolls back the embedded SQL migrations.
//
// Usage:
//
//	migrate up
//	migrate down [n]
//	migrate force <version>
//	migrate version
package main

import (
	"fmt"
	"os"
	"strconv"

	"github.com/nova/nova/apps/api/internal/db"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "migrate:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	databaseURL := os.Getenv("NOVA_DB_URL")
	if databaseURL == "" {
		return fmt.Errorf("NOVA_DB_URL is required (copy .env.example to .env)")
	}
	if len(args) == 0 {
		return fmt.Errorf("usage: migrate up|down [n]|force <version>|version")
	}

	switch args[0] {
	case "up":
		return db.Up(databaseURL)
	case "down":
		steps := 1
		if len(args) > 1 {
			parsed, err := strconv.Atoi(args[1])
			if err != nil || parsed < 0 {
				return fmt.Errorf("down expects a non-negative integer, got %q", args[1])
			}
			steps = parsed
		}
		return db.Down(databaseURL, steps)
	case "force":
		if len(args) != 2 {
			return fmt.Errorf("usage: migrate force <version>")
		}
		version, err := strconv.Atoi(args[1])
		if err != nil || version < 0 {
			return fmt.Errorf("force expects a non-negative integer, got %q", args[1])
		}
		return db.Force(databaseURL, version)
	case "version":
		version, dirty, err := db.Version(databaseURL)
		if err != nil {
			return err
		}
		fmt.Printf("version=%d dirty=%t\n", version, dirty)
		return nil
	default:
		return fmt.Errorf("unknown command %q (want up, down, force, or version)", args[0])
	}
}
