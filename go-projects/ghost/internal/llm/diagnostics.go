package llm

import (
	"context"
	"errors"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

type diagnosticPrivacyKey struct{}

func sensitiveDiagnosticTool(name string) bool {
	return name == "tool.browser_live" || strings.HasPrefix(name, "syscall.password.")
}

func responseHasSensitiveTools(resp *types.ChatResponse) bool {
	for _, call := range resp.ToolCalls {
		if sensitiveDiagnosticTool(call.Name) {
			return true
		}
	}
	return false
}

// WithPrivateDiagnostics suppresses provider request/response/error bodies in
// telemetry without changing the executable request. Metadata and usage spans
// remain available. Callers must set it before invoking a traced provider.
func WithPrivateDiagnostics(ctx context.Context) context.Context {
	return context.WithValue(ctx, diagnosticPrivacyKey{}, true)
}

func privateDiagnostics(ctx context.Context) bool {
	private, _ := ctx.Value(diagnosticPrivacyKey{}).(bool)
	return private
}

// DiagnosticError removes provider-controlled text before logs/span exception
// events. Return values from Chat remain unchanged for typed error handling.
func DiagnosticError(ctx context.Context, err error) error {
	if err != nil && privateDiagnostics(ctx) {
		return errors.New("provider request failed (sensitive diagnostic body withheld)")
	}
	return err
}

func diagnosticBody(ctx context.Context, body string) string {
	if privateDiagnostics(ctx) {
		return "[redacted: sensitive provider body]"
	}
	return body
}
