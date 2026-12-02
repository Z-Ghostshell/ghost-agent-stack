package agent

import (
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

const (
	redactedToolOutput = "[redacted: sensitive tool output]"
	redactedToolError  = "[redacted: sensitive tool error]"
	redactedContent    = "[redacted: sensitive turn]"
	// Runtime implementations of these legacy tools also reject the operation.
	// Keep model-facing guidance constant: even an error or an accidentally
	// reintroduced plaintext result must not cross this boundary.
	secureActionRequired = `{"status":"secure_action_required","hint":"This call did not return a password. Use syscall.password.get and paste references[].markdown so the app can render a password wrap. Secrets never enter this conversation. For approved browser/API use, call syscall.password.request. Never ask the user to paste secrets into chat."}`
)

func diagnosticContent(content string, sensitive bool, max int) string {
	if sensitive {
		return redactedContent
	}
	return truncate(content, max)
}

func legacyPasswordTool(name string) bool {
	return name == "syscall.password.put" || name == "syscall.password.reveal" || name == "syscall.password.delete"
}

// sensitiveTool identifies diagnostic boundaries, not tool permissions. Browser
// observations can contain credentials independently of the action (including
// autofilled inputs), so all browser bodies are withheld from diagnostics.
func sensitiveTool(name string) bool {
	if name == "tool.browser_live" {
		return true
	}
	return strings.HasPrefix(name, "syscall.password.")
}

func sensitiveCalls(calls []types.ToolCall) bool {
	for _, call := range calls {
		if sensitiveTool(call.Name) {
			return true
		}
	}
	return false
}

func sensitiveMessages(messages []types.Message) bool {
	for _, m := range messages {
		if sensitiveTool(m.ToolName) || sensitiveCalls(m.ToolCalls) {
			return true
		}
	}
	return false
}

func sensitiveSpecs(specs []types.ToolSpec) bool {
	for _, spec := range specs {
		if sensitiveTool(spec.Name) {
			return true
		}
	}
	return false
}

// diagnosticCall creates the representation before any event subscriber can
// retain it. Omit the whole payload, including unknown/custom future fields.
// Never mutate executable params or the provider's original response.
func diagnosticCall(call types.ToolCall) types.ToolCall {
	if sensitiveTool(call.Name) {
		call.Params = map[string]any{"redacted": true}
	}
	return call
}

func diagnosticResult(name string, result *types.ToolResult) types.ToolResult {
	safe := *result
	if sensitiveTool(name) {
		safe.Output = redactedToolOutput
		if safe.Error != "" {
			safe.Error = redactedToolError
		}
		safe.Images = nil
		safe.Artifacts = nil
	}
	return safe
}

func modelToolResult(name string, result *types.ToolResult) *types.ToolResult {
	if !legacyPasswordTool(name) {
		if sensitiveTool(name) && (result.ExitCode != 0 || result.Error != "") {
			safe := diagnosticResult(name, result)
			return &safe
		}
		return result
	}
	safe := *result
	safe.Output = secureActionRequired
	safe.Error = ""
	safe.Images = nil
	safe.Artifacts = nil
	return &safe
}

// modelAssistantMessage removes sensitive arguments and all opaque provider
// fields on the same turn. Providers may prefer RawModelTurn over ToolCalls;
// sanitizing only the parsed call would silently refeed the original secret.
func modelAssistantMessage(resp *types.ChatResponse) types.Message {
	m := types.Message{Role: "assistant", Content: resp.Content, ToolCalls: resp.ToolCalls, RawModelTurn: resp.RawModelTurn}
	if sensitiveCalls(resp.ToolCalls) {
		m.Content = redactedContent
		m.RawModelTurn = nil
		m.ToolCalls = make([]types.ToolCall, len(resp.ToolCalls))
		for i, call := range resp.ToolCalls {
			m.ToolCalls[i] = diagnosticCall(call)
		}
	}
	return m
}

// promptDiagnostics never serializes provider-native fields, media, or an
// unclassified response error. A sensitive turn/history suppresses every body
// (including sibling prose/tool calls and schemas that could echo a value).
func promptDiagnostics(req *types.ChatRequest, resp *types.ChatResponse, errMsg string) ([]types.Message, *promptResponse, bool) {
	sensitive := sensitiveSpecs(req.Tools) || sensitiveMessages(req.Messages) || (resp != nil && sensitiveCalls(resp.ToolCalls))
	messages := make([]types.Message, len(req.Messages))
	for i, m := range req.Messages {
		messages[i] = types.Message{Role: m.Role, Content: m.Content, ToolName: m.ToolName, CallID: m.CallID, Timestamp: m.Timestamp}
		if sensitive {
			messages[i].Content = redactedContent
		}
		if len(m.ToolCalls) > 0 {
			messages[i].ToolCalls = make([]types.ToolCall, len(m.ToolCalls))
			for j, call := range m.ToolCalls {
				if sensitive {
					call.Params = map[string]any{"redacted": true}
				}
				messages[i].ToolCalls[j] = call
			}
		}
	}
	var pr *promptResponse
	if resp != nil {
		pr = &promptResponse{Content: resp.Content, Usage: resp.Usage}
		if sensitive {
			pr.Content = redactedContent
		}
		if len(resp.ToolCalls) > 0 {
			pr.ToolCalls = make([]types.ToolCall, len(resp.ToolCalls))
			for i, call := range resp.ToolCalls {
				if sensitive {
					call.Params = map[string]any{"redacted": true}
				}
				pr.ToolCalls[i] = call
			}
		}
	}
	if errMsg != "" {
		if pr == nil {
			pr = &promptResponse{}
		}
		// A provider error can include the entire request/response, even when
		// no parsed tool call exists (invalid JSON, truncation, HTTP errors).
		pr.Error = "[redacted: provider error body]"
	}
	return messages, pr, sensitive
}
