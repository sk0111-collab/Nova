# Observability

Nova exposes metrics on a dedicated internal listener so the public API origin
never serves operational data. The default address is `:9090`; override it with
`NOVA_METRICS_ADDR` (host:port). Keep this port reachable only from the internal
network or a metrics sidecar.

## Local metrics check

Start the local services and API, then request the endpoint:

```powershell
make up
make migrate-up
make dev-api
curl.exe http://localhost:9090/metrics
```

Expected series include:

- `nova_http_requests_total` — request count by method, chi route pattern, and status
- `nova_http_request_duration_seconds` — request latency by method and route
- `nova_websocket_connections` — current authenticated sockets on the node
- `nova_websocket_events_total` — socket opened/closed/replaced events
- `nova_rate_limit_hits_total` — rate-limit rejections (no keys or paths)
- `nova_db_up` — scrape-time PostgreSQL ping result
- `nova_outbox_pending` and `nova_outbox_pending_lag_seconds` — outbox backlog health

Labels never include request bodies, query strings, user IDs, device IDs,
ciphertext, tokens, or secrets. Unmatched routes use the constant label
`unmatched` to avoid high-cardinality identifiers.

## Tracing and logs

`NOVA_OTEL_TRACES_EXPORTER` accepts `none` (default), `stdout`, or `otlphttp`.
For `otlphttp`, set `NOVA_OTEL_EXPORTER_OTLP_ENDPOINT` to an absolute URL; it
must use HTTPS in production. Both `cmd/api` and `cmd/worker` install a W3C
propagator and a trace-aware JSON `slog` handler, so log records carry
`trace_id` and `span_id` when a span is active. No log record contains message
plaintext, ciphertext, private keys, or credentials.

Grafana dashboard: `deploy/grafana/nova-dashboard.json`.
Prometheus alert rules: `deploy/prometheus/alerts.yml`.
