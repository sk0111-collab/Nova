// Command worker runs Nova background jobs on tickers. Jobs are added in the
// phases that need them; the runner is idempotent and shares no memory with the
// API process (Section 5.1, L7).
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/jobs"
)

// tickInterval is how often the runner checks the registered jobs.
const tickInterval = 30 * time.Second

// job is one periodic unit of work. run must be safe to re-execute.
type job struct {
	name  string
	every time.Duration
	run   func(context.Context) error
}

func main() {
	if err := run(); err != nil {
		slog.Error("worker exited", "error", err)
		os.Exit(1)
	}
}

func run() error {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	database, err := db.New(ctx, cfg.DBURL)
	if err != nil {
		return err
	}
	defer database.Close()

	// Jobs are registered here starting in P2 (email_sender) and P4 (outbox).
	registered := []job{
		{
			name:  "email_sender",
			every: 5 * time.Second,
			run: func(ctx context.Context) error {
				sent, err := jobs.SendPending(ctx, database, cfg)
				if err == nil && sent > 0 {
					logger.Info("email_sender delivered messages", "count", sent)
				}
				return err
			},
		},
	}
	lastRun := make(map[string]time.Time, len(registered))

	ticker := time.NewTicker(tickInterval)
	defer ticker.Stop()
	logger.Info("worker started", "env", cfg.Env, "jobs", len(registered), "tick", tickInterval.String())

	for {
		select {
		case <-ctx.Done():
			logger.Info("worker stopping")
			return nil
		case now := <-ticker.C:
			for _, j := range registered {
				if previous, ok := lastRun[j.name]; ok && now.Sub(previous) < j.every {
					continue
				}
				lastRun[j.name] = now
				if err := j.run(ctx); err != nil {
					logger.Error("job failed", "job", j.name, "error", err)
				}
			}
		}
	}
}
