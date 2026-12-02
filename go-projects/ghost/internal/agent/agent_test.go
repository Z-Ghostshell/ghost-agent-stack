package agent_test

import (
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/agent"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func TestSetToolRegistry_and_ToolSpecs(t *testing.T) {
	t.Parallel()
	reg1 := tools.NewRegistry()
	reg1.Register(tools.NewReadFileTool("/tmp", nil))
	reg2 := tools.NewRegistry()
	reg2.Register(tools.NewWatchFileTool())

	a := agent.New(types.AgentConfig{ID: "test"}, agent.Deps{
		ToolRegistry: reg1,
	})
	specs1 := a.ToolSpecs()
	if len(specs1) != 1 || specs1[0].Name != "workspace.read" {
		t.Errorf("initial ToolSpecs() = %v, want one spec named workspace.read", specs1)
	}

	a.SetToolRegistry(reg2)
	specs2 := a.ToolSpecs()
	if len(specs2) != 1 || specs2[0].Name != "util.watch" {
		t.Errorf("after SetToolRegistry ToolSpecs() = %v, want one spec named util.watch", specs2)
	}
}
