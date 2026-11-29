package observability

import (
	"context"
	"io"
	"log/slog"

	"go.opentelemetry.io/otel/trace"
)

// TraceLogHandler decorates structured log records with the active OTel trace
// and span IDs. It never changes the message or attribute values.
type TraceLogHandler struct {
	slog.Handler
}

// NewJSONLogHandler returns the Nova JSON log handler with trace correlation.
func NewJSONLogHandler(w io.Writer) slog.Handler {
	return &TraceLogHandler{Handler: slog.NewJSONHandler(w, nil)}
}

// Handle adds correlation IDs from ctx when a valid span is active.
func (h *TraceLogHandler) Handle(ctx context.Context, record slog.Record) error {
	span := trace.SpanFromContext(ctx)
	if span.SpanContext().IsValid() {
		record.AddAttrs(
			slog.String("trace_id", span.SpanContext().TraceID().String()),
			slog.String("span_id", span.SpanContext().SpanID().String()),
		)
	}
	return h.Handler.Handle(ctx, record)
}

// WithAttrs returns a handler with the same trace decoration.
func (h *TraceLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &TraceLogHandler{Handler: h.Handler.WithAttrs(attrs)}
}

// WithGroup returns a handler with the same trace decoration.
func (h *TraceLogHandler) WithGroup(name string) slog.Handler {
	return &TraceLogHandler{Handler: h.Handler.WithGroup(name)}
}
