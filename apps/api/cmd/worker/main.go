// Command worker runs Nova background jobs on tickers. Jobs are added in the
// phases that need them; the runner is idempotent and shares no memory with the
// API process (Section 5.1, L7).
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel/codes"

	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/jobs"
	"github.com/nova/nova/apps/api/internal/observability"
	"github.com/nova/nova/apps/api/internal/platform"
)

// tickInterval is the finest job cadence: the outbox publisher polls every
// 500 ms (Section 10.4). Slower jobs are gated by their own `every` values.
const tickInterval = 500 * time.Millisecond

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
	logger := slog.New(observability.NewJSONLogHandler(os.Stdout))
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	tracerProvider, err := observability.SetupTracing(ctx, observability.TraceConfig{
		Exporter:    cfg.OTelExporter,
		Endpoint:    cfg.OTelEndpoint,
		ServiceName: "nova-worker",
		Env:         cfg.Env,
	})
	if err != nil {
		return err
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := observability.ShutdownTracing(shutdownCtx, tracerProvider); err != nil {
			logger.Error("trace shutdown failed", "error", err)
		}
	}()
	tracer := tracerProvider.Tracer("nova-worker")

	database, err := db.New(ctx, cfg.DBURL)
	if err != nil {
		return err
	}
	defer database.Close()

	redisOptions, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		return fmt.Errorf("parse NOVA_REDIS_URL: %w", err)
	}
	rdb := redis.NewClient(redisOptions)
	defer func() { _ = rdb.Close() }()

	blob, err := platform.NewS3Blob(cfg.S3)
	if err != nil {
		return fmt.Errorf("create S3 blob adapter: %w", err)
	}

	// Jobs are registered here starting in P2 (email_sender) and P4 (outbox).
	registered := []job{
		{
			name:  "outbox_publisher",
			every: 500 * time.Millisecond,
			run: func(ctx context.Context) error {
				published, err := jobs.PublishOutbox(ctx, database, rdb)
				if err == nil && published > 0 {
					logger.Info("outbox_publisher republished events", "count", published)
				}
				return err
			},
		},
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
		{
			name:  "envelope_expiry",
			every: 10 * time.Minute,
			run: func(ctx context.Context) error {
				deleted, err := jobs.ExpireEnvelopes(ctx, database)
				if err == nil && deleted > 0 {
					logger.Info("envelope_expiry removed expired envelopes", "count", deleted)
				}
				return err
			},
		},
		{
			name:  "message_meta_purge",
			every: time.Hour,
			run: func(ctx context.Context) error {
				deleted, err := jobs.PurgeMessageMeta(ctx, database)
				if err == nil && deleted > 0 {
					logger.Info("message_meta_purge removed old messages", "count", deleted)
				}
				return err
			},
		},
		{
			name:  "attachment_expiry",
			every: time.Hour,
			run: func(ctx context.Context) error {
				deleted, err := jobs.ExpireAttachments(ctx, database, blob)
				if err == nil && deleted > 0 {
					logger.Info("attachment_expiry removed attachments", "count", deleted)
				}
				return err
			},
		},
		{
			name:  "story_expiry",
			every: time.Minute,
			run: func(ctx context.Context) error {
				deleted, err := jobs.ExpireStories(ctx, database)
				if err == nil && deleted > 0 {
					logger.Info("story_expiry removed expired stories", "count", deleted)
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
				spanCtx, span := tracer.Start(ctx, "worker."+j.name)
				err := j.run(spanCtx)
				if err != nil {
					span.RecordError(err)
					span.SetStatus(codes.Error, err.Error())
					logger.ErrorContext(spanCtx, "job failed", "job", j.name, "error", err)
				}
				span.End()
			}
		}
	}
}
