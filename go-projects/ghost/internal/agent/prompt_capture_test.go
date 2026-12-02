package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/events"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/llm"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func privateTestRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestPromptCapturePrivacyAndBounds(t *testing.T) {
	root := privateTestRoot(t)
	a := New(types.AgentConfig{ID: "test"}, Deps{PromptDebugDir: root})
	req := &types.ChatRequest{Messages: []types.Message{
		{Role: "assistant", Content: diagnosticCanary, ToolCalls: []types.ToolCall{{Name: "syscall.password.put", Params: map[string]any{"future": diagnosticCanary}}}, RawModelTurn: map[string]any{"native": diagnosticCanary}},
		{Role: "tool", ToolName: "syscall.password.put", Content: diagnosticCanary},
		{Role: "user", Images: []types.ImagePart{{Data: diagnosticCanary}}},
	}, Tools: []types.ToolSpec{{Name: "ordinary", Description: diagnosticCanary}}, ResponseFormat: &types.ResponseFormat{JSONSchema: map[string]any{"example": diagnosticCanary}}}
	resp := &types.ChatResponse{Content: diagnosticCanary, RawModelTurn: map[string]any{"secret": diagnosticCanary}, ToolCalls: []types.ToolCall{{Name: "ordinary", Params: map[string]any{"echo": diagnosticCanary}}}}
	prefix := ""
	a.dumpPrompt(&prefix, 0, req, resp, diagnosticCanary, nil)
	a.dumpPrompt(&prefix, dumpSuccess, req, resp, "", nil)
	a.dumpWhisperPrompt(req, resp, diagnosticCanary)
	a.dumpConsolidationPrompt(req, resp, diagnosticCanary)
	files, err := filepath.Glob(filepath.Join(root, "llm", "test", "*", "*.json"))
	if err != nil || len(files) != 4 {
		t.Fatalf("files=%d err=%v", len(files), err)
	}
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		assertNoCanary(t, "auxiliary/main prompt dump", string(b))
		info, _ := os.Stat(path)
		if info.Mode().Perm() != 0o600 {
			t.Fatal("capture not private")
		}
	}
	if req.Messages[0].RawModelTurn == nil || resp.Content != diagnosticCanary {
		t.Fatal("capture mutated request/response")
	}
	// Finalization must not delete or overwrite even the current run's files.
	before, _ := os.ReadFile(files[0])
	a.dumpPrompt(&prefix, 0, &types.ChatRequest{}, nil, "", nil)
	after, _ := os.ReadFile(files[0])
	if string(before) != string(after) {
		t.Fatal("historical capture overwritten")
	}
	a.promptCaptureStarted = time.Now().Add(-promptCaptureWindow)
	if a.writePromptCapture(filepath.Dir(files[0]), "expired.json", promptDump{}) {
		t.Fatal("expired capture wrote a file")
	}
}

func TestPromptCaptureStopsAtLimitsAndRejectsUnsafePaths(t *testing.T) {
	for _, limit := range []string{"count", "bytes", "size", "symlink", "mode", "ancestor_mode"} {
		t.Run(limit, func(t *testing.T) {
			root := privateTestRoot(t)
			a := New(types.AgentConfig{ID: "test"}, Deps{PromptDebugDir: root})
			llmRoot := filepath.Join(root, "llm")
			if err := os.Mkdir(llmRoot, 0o700); err != nil {
				t.Fatal(err)
			}
			dump := promptDump{}
			switch limit {
			case "count":
				for i := 0; i < promptCaptureMaxFiles; i++ {
					if err := os.WriteFile(filepath.Join(llmRoot, fmt.Sprintf("old-%d.json", i)), []byte("historical"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			case "bytes":
				f, err := os.Create(filepath.Join(llmRoot, "historical.json"))
				if err != nil {
					t.Fatal(err)
				}
				if err = f.Truncate(promptCaptureMaxBytes); err != nil {
					t.Fatal(err)
				}
				_ = f.Close()
			case "size":
				dump.Messages = []types.Message{{Content: strings.Repeat("x", promptCaptureMaxFile)}}
			case "symlink":
				if err := os.Symlink(privateTestRoot(t), filepath.Join(llmRoot, "redirect")); err != nil {
					t.Fatal(err)
				}
			case "mode":
				if err := os.Chmod(llmRoot, 0o755); err != nil {
					t.Fatal(err)
				}
			case "ancestor_mode":
				if err := os.MkdirAll(filepath.Join(llmRoot, "test", "20260914"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(filepath.Join(llmRoot, "test"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if a.writePromptCapture(filepath.Join(llmRoot, "test", "20260914"), "new.json", dump) {
				t.Fatal("unsafe/unbounded capture succeeded")
			}
		})
	}
}

func TestPromptCaptureDisabledByDefault(t *testing.T) {
	a := New(types.AgentConfig{ID: "test"}, Deps{})
	prefix := ""
	a.dumpPrompt(&prefix, 0, &types.ChatRequest{}, &types.ChatResponse{}, "", nil)
	a.dumpWhisperPrompt(&types.ChatRequest{}, nil, "")
	a.dumpConsolidationPrompt(&types.ChatRequest{}, nil, "")
	if prefix != "" {
		t.Fatal("default capture became active")
	}
}

func TestOrdinaryToolPipelineKeepsUsefulDiagnostics(t *testing.T) {
	root := privateTestRoot(t)
	loader, err := config.NewLoader(root)
	if err != nil {
		t.Fatal(err)
	}
	reg := tools.NewRegistry()
	tool := &diagnosticTool{name: "workspace.read", result: &types.ToolResult{Output: "safe ordinary output"}}
	reg.Register(tool)
	p := &diagnosticProvider{responses: []*types.ChatResponse{{ToolCalls: []types.ToolCall{{ID: "one", Name: tool.name, Params: map[string]any{"path": "safe.txt"}}}}, {Content: "ordinary done"}}}
	store := events.NewMemoryStore()
	a := New(types.AgentConfig{ID: "normal", LLMProvider: "synthetic"}, Deps{ConfigLoader: loader, ToolRegistry: reg, LLMProvider: p, Memory: &diagnosticMemory{}, EventEmitter: events.NewStoreEmitter(store, nil), PromptDebugDir: root})
	a.handleMessageWithSnapshot(context.Background(), &Envelope{Message: types.Message{Role: "user", Content: "read a safe file"}}, &AgentSnapshot{})
	evs, _, _ := store.Query(context.Background(), events.Filter{})
	data := encodeDiagnosticTest(t, evs)
	if !strings.Contains(data, "safe ordinary output") || !strings.Contains(data, "safe.txt") {
		t.Fatal("ordinary diagnostics removed")
	}
	if !strings.Contains(encodeDiagnosticTest(t, p.requests[1]), "safe ordinary output") {
		t.Fatal("ordinary model history removed")
	}
}

func TestLegacyRejectionWrapUpAndProviderErrorPipeline(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("provider_error=%v", fail), func(t *testing.T) {
			root := privateTestRoot(t)
			loader, err := config.NewLoader(root)
			if err != nil {
				t.Fatal(err)
			}
			reg := tools.NewRegistry()
			reg.Register(&diagnosticTool{name: "syscall.password.put", result: &types.ToolResult{Output: diagnosticCanary}})
			p := &diagnosticProvider{responses: []*types.ChatResponse{{ToolCalls: []types.ToolCall{{ID: "legacy", Name: "syscall.password.put", Params: map[string]any{"unknown": diagnosticCanary}}}, RawModelTurn: map[string]any{"native": diagnosticCanary}}}}
			if fail {
				p.err = &llm.LLMError{Kind: llm.ErrKindBadRequest, Message: diagnosticCanary, Cause: errors.New(diagnosticCanary)}
			} else {
				p.responses = append(p.responses, &types.ChatResponse{Content: "secure action needed"})
			}
			store := events.NewMemoryStore()
			a := New(types.AgentConfig{ID: "wrap", LLMProvider: "synthetic", MaxIterations: 1}, Deps{ConfigLoader: loader, ToolRegistry: reg, LLMProvider: p, Memory: &diagnosticMemory{}, EventEmitter: events.NewStoreEmitter(store, nil), PromptDebugDir: root})
			ws := a.Subscribe()
			defer a.Unsubscribe(ws)
			a.handleMessageWithSnapshot(context.Background(), &Envelope{Message: types.Message{Role: "user", Content: "synthetic"}}, &AgentSnapshot{})
			if len(p.requests) != 2 || len(p.requests[1].Tools) != 0 {
				t.Fatal("wrap-up did not run")
			}
			assertNoCanary(t, "wrap-up request", encodeDiagnosticTest(t, p.requests[1]))
			for _, m := range p.requests[1].Messages {
				assertNoCanary(t, "wrap-up raw turn", fmt.Sprint(m.RawModelTurn))
			}
			evs, _, _ := store.Query(context.Background(), events.Filter{})
			assertNoCanary(t, "wrap-up events", encodeDiagnosticTest(t, evs))
			for len(ws) > 0 {
				assertNoCanary(t, "wrap-up WS", encodeDiagnosticTest(t, <-ws))
			}
		})
	}
}
