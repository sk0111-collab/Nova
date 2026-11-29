// Command api runs the Nova HTTP API and WebSocket server.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/nova/nova/apps/api/internal/admin"
	"github.com/nova/nova/apps/api/internal/auth"
	"github.com/nova/nova/apps/api/internal/config"
	"github.com/nova/nova/apps/api/internal/db"
	"github.com/nova/nova/apps/api/internal/devices"
	"github.com/nova/nova/apps/api/internal/keys"
	"github.com/nova/nova/apps/api/internal/media"
	"github.com/nova/nova/apps/api/internal/messaging"
	"github.com/nova/nova/apps/api/internal/middleware"
	"github.com/nova/nova/apps/api/internal/moderation"
	"github.com/nova/nova/apps/api/internal/notifications"
	"github.com/nova/nova/apps/api/internal/observability"
	"github.com/nova/nova/apps/api/internal/platform"
	"github.com/nova/nova/apps/api/internal/realtime"
	"github.com/nova/nova/apps/api/internal/search"
	"github.com/nova/nova/apps/api/internal/security"
	"github.com/nova/nova/apps/api/internal/social"
	"github.com/nova/nova/apps/api/internal/users"
)

const shutdownTimeout = 10 * time.Second

func main() {
	if err := run(); err != nil {
		slog.Error("api exited", "error", err)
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
		ServiceName: "nova-api",
		Env:         cfg.Env,
	})
	if err != nil {
		return err
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := observability.ShutdownTracing(shutdownCtx, tracerProvider); err != nil {
			logger.Error("trace shutdown failed", "error", err)
		}
	}()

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

	metrics := observability.NewMetrics(database)
	metricsServer := metrics.Server(cfg.MetricsAddr)

	identity := auth.NewService(database, rdb, cfg, logger)
	adminService := admin.NewService(database, rdb, cfg)
	adminService.SetUserOperations(identity, rdb)
	securityService := security.NewService(database, rdb, logger)
	identity.SetFailedLoginHook(func(ctx context.Context, ip, identifier string) {
		securityService.RecordFailedLogin(ctx, "user", ip, identifier)
	})
	adminService.SetSecurity(securityService)
	reportService := moderation.NewService(database)
	blob, err := platform.NewS3Blob(cfg.S3)
	if err != nil {
		return fmt.Errorf("create S3 blob adapter: %w", err)
	}
	profiles := users.NewService(database, identity, blob)
	deviceEvents := devices.OutboxHook{DB: database, Logger: logger}
	deviceService := devices.NewService(database, deviceEvents, identity)
	deviceService.SetRegistrationHook(securityService.RecordDeviceRegistration)
	realtimeServer := realtime.NewServer(database, rdb, logger, []string{cfg.WebOrigin, cfg.AdminOrigin})
	realtimeServer.SetMetrics(metrics)
	keyService := keys.NewService(database)
	// A device whose one-time prekeys run low is notified over its own socket.
	keyService.SetPreKeyHook(realtimeServer)
	if err := realtimeServer.Start(ctx); err != nil {
		return fmt.Errorf("start realtime pub/sub: %w", err)
	}
	defer realtimeServer.Stop()
	messagingService := messaging.NewService(database, realtimeServer)
	// Receipt changes are fanned out to the message sender's devices so their
	// clients can advance sent/delivered/read ticks (Section 10.2).
	messagingService.SetReceiptHook(realtimeServer)
	// Only the configured provider is enabled; credentials gate real adapters.
	pusher, err := platform.NewPusher(cfg.Push, logger)
	if err != nil {
		return fmt.Errorf("create push adapter: %w", err)
	}
	pushService := notifications.NewService(database, pusher)
	messagingService.SetPushHook(pushService)
	mediaService := media.NewService(database, blob)
	// Public social uploads use a dedicated service so P7 attachment callers
	// keep their private-bucket-only constructor (Section 8.7).
	publicMediaService := media.NewPublicService(database, blob)
	postService := social.NewService(database, blob, pushService)
	posts := social.NewHandler(postService, identity.RequireAuth)
	feed := social.NewFeedHandler(postService, identity.RequireAuth)
	stories := social.NewStoriesHandler(postService, identity.RequireAuth)
	searchService := search.NewService(database)
	searchRoutes := search.NewHandler(searchService, identity.RequireAuth)
	inbox := notifications.NewInboxHandler(pushService, identity.RequireAuth)
	rateLimitHit := func(ctx context.Context, key, path string, count int64) {
		metrics.ObserveRateLimitHit()
		securityService.RecordRateLimitHit(ctx, key, path, count)
	}
	router := newRouterWithSecurity(cfg, database, redisPinger{client: rdb}, middleware.RedisCounter{Client: rdb}, logger,
		routerHooks{RateLimitHit: rateLimitHit, Metrics: metrics},
		auth.NewHandler(identity), users.NewHandler(profiles, identity.RequireAuth, posts.RegisterUserPosts),
		devices.NewHandler(deviceService, identity.RequireAuth),
		keys.NewHandler(keyService, identity.RequireAuth),
		messaging.NewHandler(messagingService, identity.RequireAuth),
		messaging.NewMessagesHandler(messagingService, identity.RequireAuth),
		realtimeServer.NewHandler(identity.RequireAuth),
		messaging.NewReceiptsHandler(messagingService, identity.RequireAuth),
		notifications.NewHandler(pushService, identity.RequireAuth),
		media.NewHandler(mediaService, identity.RequireAuth),
		users.NewFollowRequestsHandler(profiles, identity.RequireAuth),
		users.NewBlocksHandler(profiles, identity.RequireAuth),
		media.NewPublicHandler(publicMediaService, identity.RequireAuth),
		posts,
		social.NewCommentsHandler(postService, identity.RequireAuth),
		feed,
		stories,
		searchRoutes,
		inbox,
		admin.NewHandler(adminService),
		moderation.NewHandler(reportService, identity.RequireAuth))
	tracedRouter := otelhttp.NewHandler(router, "nova-api", otelhttp.WithTracerProvider(tracerProvider))
	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           tracedRouter,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	serveErr := make(chan error, 2)
	go func() {
		logger.Info("api listening", "addr", cfg.HTTPAddr, "env", cfg.Env)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- fmt.Errorf("api listener: %w", err)
		}
	}()
	go func() {
		logger.Info("metrics listening", "addr", cfg.MetricsAddr, "path", "/metrics")
		if err := metricsServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- fmt.Errorf("metrics listener: %w", err)
		}
	}()

	select {
	case err := <-serveErr:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
		logger.Info("api shutting down")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	if err := metricsServer.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("metrics graceful shutdown: %w", err)
	}
	return nil
}
