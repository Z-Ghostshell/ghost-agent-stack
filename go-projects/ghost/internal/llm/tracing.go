package llm

import (
	"context"
	"encoding/json"
	"fmt"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	ghostotel "github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/otel"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// TracedProvider wraps any Provider with OpenTelemetry spans that follow the
// GenAI semantic conventions (gen_ai.*) for automatic mapping in Langfuse.
type TracedProvider struct {
	inner  Provider
	tracer trace.Tracer
}

// NewTracedProvider wraps p so every Chat/StreamChat call emits an OTel span.
func NewTracedProvider(p Provider) *TracedProvider {
	return &TracedProvider{
		inner:  p,
		tracer: otel.Tracer(ghostotel.TracerName),
	}
}

func (t *TracedProvider) Name() string { return t.inner.Name() }

func (t *TracedProvider) Chat(ctx context.Context, req *types.ChatRequest) (*types.ChatResponse, error) {
	model := req.Model
	if model == "" {
		model = "default"
	}

	ctx, span := t.tracer.Start(ctx, fmt.Sprintf("llm.chat %s", model),
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("gen_ai.system", t.inner.Name()),
			attribute.String("gen_ai.request.model", model),
			attribute.Float64("gen_ai.request.temperature", req.Temperature),
			attribute.Int("gen_ai.request.max_tokens", req.MaxTokens),
			attribute.Int("gen_ai.request.tool_count", len(req.Tools)),
			attribute.String("langfuse.observation.type", "generation"),
		))
	defer span.End()

	if !privateDiagnostics(ctx) {
		setInputAttributes(span, req)
	}

	resp, err := t.inner.Chat(ctx, req)
	if err != nil {
		safeErr := DiagnosticError(ctx, err)
		span.RecordError(safeErr)
		span.SetStatus(codes.Error, safeErr.Error())
		return nil, err
	}

	// Parsed tool calls can reveal sensitivity even when the model invoked a
	// tool absent from its advertised schema. Never trace accompanying prose.
	if privateDiagnostics(ctx) || responseHasSensitiveTools(resp) {
		safe := *resp
		safe.Content = ""
		setOutputAttributes(span, &safe)
	} else {
		setOutputAttributes(span, resp)
	}
	return resp, nil
}

func (t *TracedProvider) StreamChat(ctx context.Context, req *types.ChatRequest) (<-chan types.ChatChunk, error) {
	model := req.Model
	if model == "" {
		model = "default"
	}

	ctx, span := t.tracer.Start(ctx, fmt.Sprintf("llm.stream_chat %s", model),
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("gen_ai.system", t.inner.Name()),
			attribute.String("gen_ai.request.model", model),
			attribute.Float64("gen_ai.request.temperature", req.Temperature),
			attribute.Int("gen_ai.request.max_tokens", req.MaxTokens),
			attribute.String("langfuse.observation.type", "generation"),
		))

	if !privateDiagnostics(ctx) {
		setInputAttributes(span, req)
	}

	innerCh, err := t.inner.StreamChat(ctx, req)
	if err != nil {
		safeErr := DiagnosticError(ctx, err)
		span.RecordError(safeErr)
		span.SetStatus(codes.Error, safeErr.Error())
		span.End()
		return nil, err
	}

	outCh := make(chan types.ChatChunk, 64)
	go func() {
		defer span.End()
		defer close(outCh)

		var totalContent string
		var toolCalls int
		private := privateDiagnostics(ctx)
		for chunk := range innerCh {
			if chunk.Content != "" {
				totalContent += chunk.Content
			}
			if chunk.ToolCall != nil {
				toolCalls++
				private = private || sensitiveDiagnosticTool(chunk.ToolCall.Name)
			}
			if chunk.Err != nil {
				errCtx := ctx
				if private {
					errCtx = WithPrivateDiagnostics(ctx)
				}
				safeErr := DiagnosticError(errCtx, chunk.Err)
				span.RecordError(safeErr)
				span.SetStatus(codes.Error, safeErr.Error())
			}
			outCh <- chunk
		}

		span.SetAttributes(
			attribute.Int("gen_ai.response.tool_call_count", toolCalls),
		)
		if !private && totalContent != "" {
			span.SetAttributes(attribute.String("gen_ai.completion", truncateForSpan(totalContent, 4000)))
		}
	}()

	return outCh, nil
}

func setInputAttributes(span trace.Span, req *types.ChatRequest) {
	if len(req.Messages) > 0 {
		last := req.Messages[len(req.Messages)-1]
		span.SetAttributes(attribute.String("gen_ai.prompt", truncateForSpan(last.Content, 4000)))
	}
	if len(req.Tools) > 0 {
		names := make([]string, len(req.Tools))
		for i, t := range req.Tools {
			names[i] = t.Name
		}
		if b, err := json.Marshal(names); err == nil {
			span.SetAttributes(attribute.String("gen_ai.request.available_tools", string(b)))
		}
	}
}

func setOutputAttributes(span trace.Span, resp *types.ChatResponse) {
	if resp.Usage != nil {
		span.SetAttributes(
			attribute.Int("gen_ai.usage.input_tokens", resp.Usage.InputTokens),
			attribute.Int("gen_ai.usage.output_tokens", resp.Usage.OutputTokens),
		)
	}
	if resp.Content != "" {
		span.SetAttributes(attribute.String("gen_ai.completion", truncateForSpan(resp.Content, 4000)))
	}
	if len(resp.ToolCalls) > 0 {
		span.SetAttributes(attribute.Int("gen_ai.response.tool_call_count", len(resp.ToolCalls)))
		names := make([]string, len(resp.ToolCalls))
		for i, tc := range resp.ToolCalls {
			names[i] = tc.Name
		}
		if b, err := json.Marshal(names); err == nil {
			span.SetAttributes(attribute.String("gen_ai.response.tool_calls", string(b)))
		}
	}
}

func truncateForSpan(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "...[truncated]"
}
