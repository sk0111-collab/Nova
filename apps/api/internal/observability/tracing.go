package observability

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// Trace exporter names accepted by NOVA_OTEL_TRACES_EXPORTER.
const (
	TraceExporterNone     = "none"
	TraceExporterStdout   = "stdout"
	TraceExporterOTLPHTTP = "otlphttp"
)

// TraceConfig selects the OpenTelemetry span exporter.
type TraceConfig struct {
	Exporter    string
	Endpoint    string
	ServiceName string
	Env         string
}

// SetupTracing installs a process-wide tracer provider and W3C propagators.
// "none" still installs a provider so request spans exist in logs, but emits
// no exported spans. Callers must call ShutdownTracing during shutdown.
func SetupTracing(ctx context.Context, cfg TraceConfig) (*sdktrace.TracerProvider, error) {
	var exporter sdktrace.SpanExporter
	var err error

	switch cfg.Exporter {
	case TraceExporterNone:
	case TraceExporterStdout:
		exporter, err = stdouttrace.New(stdouttrace.WithPrettyPrint())
		if err != nil {
			return nil, fmt.Errorf("create stdout trace exporter: %w", err)
		}
	case TraceExporterOTLPHTTP:
		if cfg.Endpoint == "" {
			return nil, fmt.Errorf("NOVA_OTEL_EXPORTER_OTLP_ENDPOINT is required for %s", TraceExporterOTLPHTTP)
		}
		exporter, err = otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(cfg.Endpoint))
		if err != nil {
			return nil, fmt.Errorf("create OTLP HTTP trace exporter: %w", err)
		}
	default:
		return nil, fmt.Errorf("NOVA_OTEL_TRACES_EXPORTER must be one of %q, %q, %q",
			TraceExporterNone, TraceExporterStdout, TraceExporterOTLPHTTP)
	}

	res := resource.NewSchemaless(
		attribute.String("service.name", cfg.ServiceName),
		attribute.String("deployment.environment", cfg.Env),
	)
	options := []sdktrace.TracerProviderOption{sdktrace.WithResource(res)}
	if exporter != nil {
		options = append(options, sdktrace.WithBatcher(exporter))
	}
	provider := sdktrace.NewTracerProvider(options...)
	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{},
	))
	return provider, nil
}

// ShutdownTracing flushes buffered spans and releases exporter resources.
func ShutdownTracing(ctx context.Context, provider *sdktrace.TracerProvider) error {
	if provider == nil {
		return nil
	}
	if err := provider.ForceFlush(ctx); err != nil {
		return fmt.Errorf("flush traces: %w", err)
	}
	if err := provider.Shutdown(ctx); err != nil {
		return fmt.Errorf("shutdown traces: %w", err)
	}
	return nil
}
