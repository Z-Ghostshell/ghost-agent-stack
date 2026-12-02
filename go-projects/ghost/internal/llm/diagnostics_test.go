package llm

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

type diagnosticRoundTripper func(*http.Request) (*http.Response, error)

func (f diagnosticRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPrivateProviderErrorLogsAndSpans(t *testing.T) {
	const canary = "synthetic-provider-error-secret"
	for _, kind := range []string{"openai", "gemini", "anthropic"} {
		for _, transportError := range []bool{false, true} {
			t.Run(kind+map[bool]string{false: "/http", true: "/transport"}[transportError], func(t *testing.T) {
				var logs bytes.Buffer
				oldLog := slog.Default()
				slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
				t.Cleanup(func() { slog.SetDefault(oldLog) })
				exporter := tracetest.NewInMemoryExporter()
				tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
				oldTP := otel.GetTracerProvider()
				otel.SetTracerProvider(tp)
				t.Cleanup(func() { otel.SetTracerProvider(oldTP); _ = tp.Shutdown(context.Background()) })
				client := &http.Client{Transport: diagnosticRoundTripper(func(r *http.Request) (*http.Response, error) {
					_, _ = io.Copy(io.Discard, r.Body)
					if transportError {
						return nil, errors.New(canary)
					}
					return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(canary)), Header: make(http.Header), Request: r}, nil
				})}
				var provider Provider
				switch kind {
				case "openai":
					provider = &OpenAIProvider{model: "synthetic", client: client}
				case "gemini":
					provider = &GeminiProvider{model: "synthetic", client: client}
				case "anthropic":
					provider = &AnthropicProvider{model: "synthetic", client: client}
				}
				traced := NewTracedProvider(provider)
				ctx := WithPrivateDiagnostics(context.Background())
				req := &types.ChatRequest{Model: "synthetic", Messages: []types.Message{{Role: "user", Content: canary}}}
				if _, err := traced.Chat(ctx, req); err == nil {
					t.Fatal("expected HTTP failure")
				}
				if _, err := traced.StreamChat(ctx, req); err == nil {
					t.Fatal("expected stream HTTP failure")
				}
				if strings.Contains(logs.String(), canary) {
					t.Fatal("provider log exposed body")
				}
				spans := exporter.GetSpans()
				if len(spans) != 2 {
					t.Fatalf("lost metadata spans: %d", len(spans))
				}
				for _, span := range spans {
					if strings.Contains(span.Status.Description, canary) {
						t.Fatal("span status exposed body")
					}
					for _, attr := range span.Attributes {
						if strings.Contains(attr.Value.Emit(), canary) {
							t.Fatal("span attribute exposed body")
						}
					}
					for _, event := range span.Events {
						for _, attr := range event.Attributes {
							if strings.Contains(attr.Value.Emit(), canary) {
								t.Fatal("exception event exposed body")
							}
						}
					}
				}
			})
		}
	}
}
