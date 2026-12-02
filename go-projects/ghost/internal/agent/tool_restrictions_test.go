package agent

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/trace/noop"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestToolSpecsForRestrictions(t *testing.T) {
	t.Parallel()
	specs := []types.ToolSpec{
		{Name: "syscall.vault.read"},
		{Name: "syscall.dialog.read"},
		{Name: "syscall.skill.acquire"},
		{Name: "workspace.read"},
	}

	unrestricted := toolSpecsForRestrictions(nil, specs)
	if len(unrestricted) != len(specs) {
		t.Fatalf("unrestricted specs = %v, want all tools", unrestricted)
	}

	restricted := toolSpecsForRestrictions([]string{"vault"}, specs)
	if len(restricted) != 3 || restricted[0].Name != "syscall.dialog.read" || restricted[1].Name != "syscall.skill.acquire" || restricted[2].Name != "workspace.read" {
		t.Fatalf("restricted specs = %v, want only Vault removed", restricted)
	}
	if len(specs) != 4 {
		t.Fatal("filter mutated source specs")
	}

	unknown := toolSpecsForRestrictions([]string{"unknown"}, specs)
	if len(unknown) != len(specs) {
		t.Fatalf("unknown group specs = %v, want all tools", unknown)
	}
}

func TestVaultRestrictionRuntimeDenyDoesNotMutateRegistry(t *testing.T) {
	t.Parallel()
	reg := tools.NewRegistry()
	reg.Register(&countingTool{name: "syscall.vault.read"})
	reg.Register(&countingTool{name: "syscall.dialog.read"})
	a := New(types.AgentConfig{ID: "test"}, Deps{ToolRegistry: reg})
	tracer := noop.NewTracerProvider().Tracer("test")

	vaultCall := types.ToolCall{ID: "call-1", Name: "syscall.vault.read"}
	denied := a.executeToolTraced(context.Background(), tracer, []string{"vault"}, vaultCall)
	if denied.ExitCode == 0 || denied.Error == "" {
		t.Fatalf("restricted result = %#v, want denial", denied)
	}
	vaultTool, err := reg.Get(vaultCall.Name)
	if err != nil {
		t.Fatalf("registry mutated after denial: %v", err)
	}
	vaultCounter := vaultTool.(*countingTool)
	if vaultCounter.calls != 0 {
		t.Fatalf("denied tool executed %d times", vaultCounter.calls)
	}

	dialogCall := types.ToolCall{ID: "call-2", Name: "syscall.dialog.read"}
	dialogResult := a.executeToolTraced(context.Background(), tracer, []string{"vault"}, dialogCall)
	dialogTool, err := reg.Get(dialogCall.Name)
	if err != nil {
		t.Fatal(err)
	}
	if dialogResult.ExitCode != 0 || dialogTool.(*countingTool).calls != 1 {
		t.Fatalf("dialog result = %#v, calls = %d", dialogResult, dialogTool.(*countingTool).calls)
	}

	allowed := a.executeToolTraced(context.Background(), tracer, nil, vaultCall)
	if allowed.ExitCode != 0 || vaultCounter.calls != 1 {
		t.Fatalf("unrestricted result = %#v, calls = %d", allowed, vaultCounter.calls)
	}
}

type countingTool struct {
	name  string
	calls int
}

func (t *countingTool) Name() string        { return t.name }
func (t *countingTool) Description() string { return "test tool" }
func (t *countingTool) Spec() types.ToolSpec {
	return types.ToolSpec{Name: t.name}
}
func (t *countingTool) Execute(context.Context, map[string]any) (*types.ToolResult, error) {
	t.calls++
	return &types.ToolResult{Output: "ok"}, nil
}
