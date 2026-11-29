package observability_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"go.opentelemetry.io/otel/trace"

	"github.com/nova/nova/apps/api/internal/middleware"
	"github.com/nova/nova/apps/api/internal/observability"
)

func TestMetricsHandlerExposesObservabilityCollectors(t *testing.T) {
	m := observability.NewMetrics(nil)
	m.ObserveHTTP(http.MethodGet, "/healthz", http.StatusOK, 5*time.Millisecond)
	m.Connected()
	m.Replaced()
	m.Disconnected()
	m.ObserveRateLimitHit()

	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"nova_http_requests_total",
		"nova_http_request_duration_seconds",
		"nova_websocket_connections",
		"nova_websocket_events_total",
		"nova_rate_limit_hits_total",
		"nova_db_up",
		"nova_outbox_pending",
		"nova_outbox_pending_lag_seconds",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics body missing %q", want)
		}
	}
	if testutil.ToFloat64(m.WSConnections) != 0 {
		t.Fatalf("websocket gauge = %v", testutil.ToFloat64(m.WSConnections))
	}
}

func TestMetricsMiddlewareUsesRoutePatternNotRawPath(t *testing.T) {
	m := observability.NewMetrics(nil)
	router := chi.NewRouter()
	router.Use(middleware.Metrics(m))
	router.Get("/users/{id}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/users/secret-id?token=secret", nil))

	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	if !strings.Contains(body, `route="/users/{id}"`) {
		t.Fatalf("metrics did not use the chi route pattern: %s", body)
	}
	if strings.Contains(body, "secret-id") || strings.Contains(body, "token=secret") {
		t.Fatalf("metrics leaked raw path or query string: %s", body)
	}
}

func TestTraceLogHandlerAddsCorrelationIDs(t *testing.T) {
	var out bytes.Buffer
	handler := observability.NewJSONLogHandler(&out)
	traceID := trace.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	spanID := trace.SpanID{1, 2, 3, 4, 5, 6, 7, 8}
	spanContext := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled,
	})
	ctx := trace.ContextWithSpanContext(context.Background(), spanContext)
	record := slog.NewRecord(time.Now(), slog.LevelInfo, "request", 0)
	if err := handler.Handle(ctx, record); err != nil {
		t.Fatalf("handle: %v", err)
	}
	logged := out.String()
	if !strings.Contains(logged, `"trace_id":"0102030405060708090a0b0c0d0e0f10"`) {
		t.Fatalf("log missing trace id: %s", logged)
	}
	if !strings.Contains(logged, `"span_id":"0102030405060708"`) {
		t.Fatalf("log missing span id: %s", logged)
	}
}

func TestSetupTracingRejectsUnknownExporter(t *testing.T) {
	if _, err := observability.SetupTracing(context.Background(), observability.TraceConfig{Exporter: "unknown"}); err == nil {
		t.Fatal("expected error")
	}
}
