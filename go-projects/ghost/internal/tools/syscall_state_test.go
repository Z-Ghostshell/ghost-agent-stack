package tools_test

import (
	"context"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/world"
)

func TestWorldStateClaimTool(t *testing.T) {
	t.Parallel()
	state, err := world.NewState(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tool := tools.NewWorldStateClaimTool(state)
	params := map[string]any{"key": "daily", "value": "posting"}

	first, err := tool.Execute(context.Background(), params)
	if err != nil {
		t.Fatal(err)
	}
	if first.ExitCode != 0 {
		t.Fatalf("first claim failed: %s", first.Output)
	}
	second, err := tool.Execute(context.Background(), params)
	if err != nil {
		t.Fatal(err)
	}
	if second.ExitCode == 0 {
		t.Fatalf("second claim succeeded: %s", second.Output)
	}
}
