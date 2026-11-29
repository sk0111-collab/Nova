// Package observability owns Nova's Prometheus metrics and OpenTelemetry
// tracing setup (NOVA_BUILD_SPEC.md Section 14, P13-T1). Metrics are served on
// a dedicated internal listener; no private message content is ever recorded.
package observability

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/nova/nova/apps/api/internal/db"
)

// Metrics is the API's metric registry and its named collectors.
type Metrics struct {
	Registry      *prometheus.Registry
	HTTPRequests  *prometheus.CounterVec
	HTTPDuration  *prometheus.HistogramVec
	WSConnections prometheus.Gauge
	WSEvents      *prometheus.CounterVec
	RateLimitHits prometheus.Counter

	database *db.DB
}

// NewMetrics creates a private registry so tests and processes do not share
// global collector state. Database gauges are collected on scrape.
func NewMetrics(database *db.DB) *Metrics {
	registry := prometheus.NewRegistry()
	registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	m := &Metrics{
		Registry: registry,
		HTTPRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "nova_http_requests_total",
			Help: "Total HTTP requests handled by the API.",
		}, []string{"method", "route", "status"}),
		HTTPDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "nova_http_request_duration_seconds",
			Help:    "HTTP request latency in seconds.",
			Buckets: prometheus.DefBuckets,
		}, []string{"method", "route"}),
		WSConnections: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "nova_websocket_connections",
			Help: "Current authenticated WebSocket connections on this API node.",
		}),
		WSEvents: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "nova_websocket_events_total",
			Help: "WebSocket lifecycle events on this API node.",
		}, []string{"event"}),
		RateLimitHits: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "nova_rate_limit_hits_total",
			Help: "Rate-limit hits; keys, paths, and identifiers are never recorded.",
		}),
		database: database,
	}

	registry.MustRegister(m.HTTPRequests, m.HTTPDuration, m.WSConnections, m.WSEvents, m.RateLimitHits)
	m.WSConnections.Set(0)
	registry.MustRegister(newDBCollector(database))
	return m
}

// Handler exposes the registry in Prometheus text format.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.Registry, promhttp.HandlerOpts{EnableOpenMetrics: true})
}

// Server builds the dedicated internal HTTP server for /metrics. It has no
// CORS, authentication, or application routes.
func (m *Metrics) Server(addr string) *http.Server {
	mux := http.NewServeMux()
	mux.Handle("/metrics", m.Handler())
	return &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
}

// ObserveHTTP records one request. callers pass a low-cardinality chi route
// pattern, never a raw URL with identifiers or query strings.
func (m *Metrics) ObserveHTTP(method, route string, status int, duration time.Duration) {
	m.HTTPRequests.WithLabelValues(method, route, strconv.Itoa(status)).Inc()
	m.HTTPDuration.WithLabelValues(method, route).Observe(duration.Seconds())
}

// Connected records a newly registered authenticated socket.
func (m *Metrics) Connected() {
	m.WSConnections.Inc()
	m.WSEvents.WithLabelValues("opened").Inc()
}

// Disconnected records removal of the current socket for a device.
func (m *Metrics) Disconnected() {
	m.WSConnections.Dec()
	m.WSEvents.WithLabelValues("closed").Inc()
}

// Replaced records a device connection superseding an older socket.
func (m *Metrics) Replaced() {
	m.WSEvents.WithLabelValues("replaced").Inc()
}

// ObserveRateLimitHit records a rate-limit hit without its key or path.
func (m *Metrics) ObserveRateLimitHit() {
	m.RateLimitHits.Inc()
}

// dbCollector reports database health and unpublished outbox age from the real
// tables, with no payload inspection or user identifiers in labels.
type dbCollector struct {
	database *db.DB
	dbUp     *prometheus.Desc
	pending  *prometheus.Desc
	lag      *prometheus.Desc
}

func newDBCollector(database *db.DB) *dbCollector {
	return &dbCollector{
		database: database,
		dbUp: prometheus.NewDesc(
			"nova_db_up", "Whether PostgreSQL responded to a scrape-time ping.", nil, nil),
		pending: prometheus.NewDesc(
			"nova_outbox_pending", "Unpublished outbox rows.", nil, nil),
		lag: prometheus.NewDesc(
			"nova_outbox_pending_lag_seconds", "Age of the oldest unpublished outbox row.", nil, nil),
	}
}

func (c *dbCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.dbUp
	ch <- c.pending
	ch <- c.lag
}

func (c *dbCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	up := 0.0
	if c.database != nil && c.database.Ping(ctx) == nil {
		up = 1
	}

	var pending int64
	var lag sql.NullFloat64
	if up == 1 {
		if err := c.database.Pool.QueryRow(ctx,
			`SELECT count(*) FROM outbox WHERE published_at IS NULL`).Scan(&pending); err != nil {
			up = 0
		}
		if err := c.database.Pool.QueryRow(ctx, `
			SELECT EXTRACT(EPOCH FROM (now() - min(created_at)))::float8
			FROM outbox WHERE published_at IS NULL`).Scan(&lag); err != nil {
			up = 0
		}
	}
	ch <- prometheus.MustNewConstMetric(c.dbUp, prometheus.GaugeValue, up)
	ch <- prometheus.MustNewConstMetric(c.pending, prometheus.GaugeValue, float64(pending))
	if lag.Valid && lag.Float64 > 0 {
		ch <- prometheus.MustNewConstMetric(c.lag, prometheus.GaugeValue, lag.Float64)
	} else {
		ch <- prometheus.MustNewConstMetric(c.lag, prometheus.GaugeValue, 0)
	}
}
