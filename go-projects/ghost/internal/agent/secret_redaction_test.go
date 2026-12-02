package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/events"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/llm"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/memory"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

const diagnosticCanary = "synthetic-secret-<A&B>+/\"-not-a-real-credential"

type diagnosticProvider struct {
	responses []*types.ChatResponse
	requests  []*types.ChatRequest
	err       error
}

func (p *diagnosticProvider) Name() string { return "synthetic" }
func (p *diagnosticProvider) Chat(_ context.Context, req *types.ChatRequest) (*types.ChatResponse, error) {
	copyReq := *req
	copyReq.Messages = append([]types.Message(nil), req.Messages...)
	p.requests = append(p.requests, &copyReq)
	if len(p.responses) == 0 {
		return nil, p.err
	}
	resp := p.responses[0]
	p.responses = p.responses[1:]
	return resp, nil
}
func (p *diagnosticProvider) StreamChat(context.Context, *types.ChatRequest) (<-chan types.ChatChunk, error) {
	return nil, errors.New("unused")
}

type diagnosticTool struct {
	name   string
	result *types.ToolResult
	err    error
	params map[string]any
}

func (t *diagnosticTool) Name() string         { return t.name }
func (t *diagnosticTool) Description() string  { return "synthetic tool" }
func (t *diagnosticTool) Spec() types.ToolSpec { return types.ToolSpec{Name: t.name} }
func (t *diagnosticTool) Execute(_ context.Context, params map[string]any) (*types.ToolResult, error) {
	t.params = params
	return t.result, t.err
}

type diagnosticMemory struct{ saved []string }

func (m *diagnosticMemory) Retrieve() (string, error) { return "", nil }
func (m *diagnosticMemory) Save(s string, _ memory.Source) error {
	m.saved = append(m.saved, s)
	return nil
}
func (m *diagnosticMemory) TotalBytes() (int64, error)    { return 0, nil }
func (m *diagnosticMemory) Consolidate(string, int) error { return nil }

func assertNoCanary(t *testing.T, label, text string) {
	t.Helper()
	encoded, _ := json.Marshal(diagnosticCanary)
	for _, canary := range []string{diagnosticCanary, string(encoded[1 : len(encoded)-1]), url.QueryEscape(diagnosticCanary), url.PathEscape(diagnosticCanary), base64.StdEncoding.EncodeToString([]byte(diagnosticCanary))} {
		if strings.Contains(text, canary) {
			t.Errorf("synthetic credential leaked into %s", label)
		}
	}
}

func encodeDiagnosticTest(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSensitiveDiagnosticsActualPipeline(t *testing.T) {
	for _, name := range []string{"syscall.password.put", "syscall.password.reveal", "syscall.password.delete", "tool.browser_live", "syscall.password.request", "syscall.password.request_status"} {
		for _, scenario := range []string{"success", "tool_error", "truncated", "provider_error"} {
			failure := scenario == "tool_error"
			t.Run(fmt.Sprintf("%s/%s", name, scenario), func(t *testing.T) {
				exporter := tracetest.NewInMemoryExporter()
				tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
				previous := otel.GetTracerProvider()
				otel.SetTracerProvider(tp)
				t.Cleanup(func() { otel.SetTracerProvider(previous); _ = tp.Shutdown(context.Background()) })
				root, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				loader, err := config.NewLoader(root)
				if err != nil {
					t.Fatal(err)
				}
				params := map[string]any{"action": "type", "text": diagnosticCanary, "future_custom_field": map[string]any{diagnosticCanary: diagnosticCanary}}
				call := types.ToolCall{ID: "call-safe-id", Name: name, Params: params}
				output := diagnosticCanary
				if name == "syscall.password.request" || name == "syscall.password.request_status" {
					output = `{"request_id":"safe-request-id","status":"pending"}`
				}
				if name == "tool.browser_live" {
					output = `{"status":"ok"}`
				}
				tool := &diagnosticTool{name: name, result: &types.ToolResult{Output: output}}
				if failure {
					tool.err = errors.New(diagnosticCanary)
					// Broker/browser error safety is owned by their implementations;
					// this pipeline test verifies the diagnostic boundary independently.
				}
				reg := tools.NewRegistry()
				reg.Register(tool)
				first := &types.ChatResponse{Content: diagnosticCanary, ToolCalls: []types.ToolCall{call}, RawModelTurn: map[string]any{"raw_secret": diagnosticCanary}}
				p := &diagnosticProvider{responses: []*types.ChatResponse{first, {Content: "Use the secure UI.", Usage: &types.TokenUsage{InputTokens: 3, OutputTokens: 4}}}}
				if scenario == "truncated" {
					first.FinishReason = "length"
				}
				if scenario == "provider_error" {
					p.responses = p.responses[:1]
					p.err = &llm.LLMError{Kind: llm.ErrKindBadRequest, Message: diagnosticCanary, Cause: errors.New(diagnosticCanary)}
				}
				store := events.NewMemoryStore(events.WithCapacity(50), events.WithWAL(filepath.Join(root, "wal")))
				t.Cleanup(func() { _ = store.Close() })
				stream, unsubscribe := store.Subscribe(context.Background(), events.Filter{})
				defer unsubscribe()
				mem := &diagnosticMemory{}
				bundles := 0
				a := New(types.AgentConfig{ID: "synthetic", LLMProvider: "synthetic", MaxIterations: 3}, Deps{
					ConfigLoader: loader, ToolRegistry: reg, LLMProvider: llm.NewTracedProvider(p), Memory: mem,
					EventEmitter: events.NewStoreEmitter(store, nil), PromptDebugDir: filepath.Join(root, "captures"),
					ActionEnvSnapshot: func(context.Context, ActionEnvParams) { bundles++ },
				})
				var logs bytes.Buffer
				a.log = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
				ws := a.Subscribe()
				defer a.Unsubscribe(ws)
				a.handleMessageWithSnapshot(context.Background(), &Envelope{AgentID: "human", Message: types.Message{Role: "user", Content: "Perform the synthetic action."}}, &AgentSnapshot{})
				if len(p.requests) != 2 {
					t.Fatalf("provider requests = %d, want 2", len(p.requests))
				}
				if scenario == "truncated" && !strings.Contains(encodeDiagnosticTest(t, p.requests[1]), truncationNotice) {
					t.Fatal("truncation continuation did not run")
				}
				if !reflect.DeepEqual(tool.params, params) || !reflect.DeepEqual(first.ToolCalls[0].Params, params) {
					t.Fatal("execution params were mutated")
				}
				if first.RawModelTurn == nil {
					t.Fatal("provider response was mutated")
				}
				for _, m := range p.requests[1].Messages {
					assertNoCanary(t, "refed raw provider turn", fmt.Sprint(m.RawModelTurn))
					assertNoCanary(t, "provider request", encodeDiagnosticTest(t, m))
				}
				if legacyPasswordTool(name) && !strings.Contains(encodeDiagnosticTest(t, p.requests[1]), "secure_action_required") {
					t.Fatal("legacy guidance missing")
				}
				if !failure && strings.Contains(name, "request") && !strings.Contains(encodeDiagnosticTest(t, p.requests[1]), "safe-request-id") {
					t.Fatal("broker reference hidden from model")
				}
				evs, _, err := store.Query(context.Background(), events.Filter{Limit: 50})
				if err != nil || len(evs) == 0 {
					t.Fatal("events missing", err)
				}
				assertNoCanary(t, "events", encodeDiagnosticTest(t, evs))
				for len(stream) > 0 {
					assertNoCanary(t, "event subscriber", encodeDiagnosticTest(t, <-stream))
				}
				for len(ws) > 0 {
					assertNoCanary(t, "WS envelope", encodeDiagnosticTest(t, <-ws))
				}
				assertNoCanary(t, "warnings", logs.String())
				spans := encodeDiagnosticTest(t, exporter.GetSpans())
				assertNoCanary(t, "spans", spans)
				if !strings.Contains(spans, "gen_ai.request.tool_count") || (scenario != "provider_error" && !strings.Contains(spans, "gen_ai.usage.output_tokens")) {
					t.Fatal("safe provider trace metadata/usage missing")
				}
				assertNoCanary(t, "memory", encodeDiagnosticTest(t, mem.saved))
				if bundles != 0 {
					t.Fatal("sensitive action launched deep debug bundle")
				}
				dumps := 0
				err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
					if err != nil {
						return err
					}
					if d.IsDir() {
						return nil
					}
					b, err := os.ReadFile(path)
					if err != nil {
						return err
					}
					assertNoCanary(t, "capture/WAL", string(b))
					if strings.HasSuffix(path, ".json") {
						dumps++
						info, _ := d.Info()
						if info.Mode().Perm() != 0o600 {
							t.Errorf("capture permissions = %o", info.Mode().Perm())
						}
					}
					return nil
				})
				if err != nil || dumps == 0 {
					t.Fatalf("prompt captures absent: dumps=%d err=%v", dumps, err)
				}
			})
		}
	}
}
