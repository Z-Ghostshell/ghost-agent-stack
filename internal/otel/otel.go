package otel

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.39.0"
)

const TracerName = "ghost-engine"

// Init configures OpenTelemetry tracing with an OTLP/HTTP exporter.
// Returns a shutdown function that flushes pending spans.
//
// Configuration via environment variables:
//   - OTEL_EXPORTER_OTLP_ENDPOINT  (e.g. https://us.cloud.langfuse.com/api/public/otel)
//   - LANGFUSE_PUBLIC_KEY / LANGFUSE_SECRET_KEY  (used for Basic Auth header)
//   - OTEL_EXPORTER_OTLP_HEADERS   (fallback if Langfuse keys are not set)
//
// If OTEL_EXPORTER_OTLP_ENDPOINT is empty, tracing is disabled (noop).
func Init(ctx context.Context, version string) (shutdown func(context.Context) error, err error) {
	endpoint := os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	if endpoint == "" {
		slog.Info("otel: OTEL_EXPORTER_OTLP_ENDPOINT not set, tracing disabled")
		return func(context.Context) error { return nil }, nil
	}

	// otlptracehttp.WithEndpointURL uses the URL as-is (no /v1/traces appended),
	// so we must include the signal path ourselves.
	traceURL := strings.TrimSuffix(endpoint, "/") + "/v1/traces"

	opts := []otlptracehttp.Option{
		otlptracehttp.WithEndpointURL(traceURL),
	}

	if authHeader := langfuseAuthHeader(); authHeader != "" {
		opts = append(opts, otlptracehttp.WithHeaders(map[string]string{
			"Authorization": authHeader,
		}))
	}

	exporter, err := otlptracehttp.New(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("otel: create exporter: %w", err)
	}

	res, err := resource.Merge(
		resource.Default(),
		resource.NewWithAttributes(
			semconv.SchemaURL,
			semconv.ServiceNameKey.String("ghost-engine"),
			semconv.ServiceVersionKey.String(version),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("otel: create resource: %w", err)
	}

	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
	)

	otel.SetTracerProvider(tp)

	slog.Info("otel: tracing enabled", "endpoint", endpoint)
	return tp.Shutdown, nil
}

// langfuseAuthHeader builds a Basic Auth header from LANGFUSE_PUBLIC_KEY and
// LANGFUSE_SECRET_KEY. Returns "" if either key is unset.
func langfuseAuthHeader() string {
	pub := os.Getenv("LANGFUSE_PUBLIC_KEY")
	sec := os.Getenv("LANGFUSE_SECRET_KEY")
	if pub == "" || sec == "" {
		return ""
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(pub + ":" + sec))
	return "Basic " + encoded
}
