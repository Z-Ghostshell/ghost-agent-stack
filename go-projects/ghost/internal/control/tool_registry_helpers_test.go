package control

import (
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
)

func TestResolveAgentToolsMD_ToolAccessExpandsPrivileges(t *testing.T) {
	t.Parallel()

	p := &Plane{
		cfg: Config{
			ToolPrivileges: map[string][]string{
				"standalone-root": {
					"syscall.vault.discover",
					"syscall.vault.search",
					"workspace.read",
				},
			},
		},
	}

	md := &config.MDFiles{
		Config: `# Agent

## Tool Access

privilege_groups: standalone-root
`,
	}

	tm, toolAccess, useToolAccess := p.resolveAgentToolsMD(md, "test-agent")
	if !useToolAccess {
		t.Fatal("expected tool access mode")
	}
	if toolAccess == nil {
		t.Fatal("expected tool access policy")
	}
	got := tm.AllTools()
	if len(got) == 0 {
		t.Fatal("expected privileged tools to be expanded")
	}
	for _, want := range []string{"syscall.vault.discover", "syscall.vault.search", "workspace.read"} {
		found := false
		for _, name := range got {
			if name == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing privileged tool %q in %v", want, got)
		}
	}
}

func TestResolveAgentToolsMD_NoToolAccessUsesToolsSection(t *testing.T) {
	t.Parallel()

	p := &Plane{cfg: Config{}}
	md := &config.MDFiles{
		Config: `# Agent

## Tools

- tool.cli
- workspace.read
`,
	}

	tm, toolAccess, useToolAccess := p.resolveAgentToolsMD(md, "legacy-agent")
	if useToolAccess {
		t.Fatal("did not expect tool access mode")
	}
	if toolAccess != nil {
		t.Fatal("expected nil tool access")
	}
	got := tm.AllTools()
	if len(got) != 2 || got[0] != "tool.cli" || got[1] != "workspace.read" {
		t.Fatalf("AllTools() = %v", got)
	}
}
