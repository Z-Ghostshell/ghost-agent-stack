package config_test

import (
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
)

func TestParseToolsMD_Empty(t *testing.T) {
	t.Parallel()
	tm := config.ParseToolsMD("")
	if len(tm.Tools) != 0 {
		t.Errorf("expected no tools, got %v", tm.Tools)
	}
	if len(tm.AllTools()) != 0 {
		t.Errorf("AllTools() = %v, want empty", tm.AllTools())
	}
	if tm.Config.CLI != config.DefaultCLIConfig() {
		t.Errorf("expected default CLI config, got %+v", tm.Config.CLI)
	}
	if tm.Config.Browser != config.DefaultBrowserConfig() {
		t.Errorf("expected default browser config, got %+v", tm.Config.Browser)
	}
}

func TestParseToolsMD_Full(t *testing.T) {
	t.Parallel()
	content := `## Tools
- tool.cli: run shell commands
- workspace.read
- workspace.write
- syscall.reflect
- syscall.agent.list

## CLI Configuration
shell: /bin/zsh
timeout_sec: 60
max_output_bytes: 131072

## Browser Configuration
headless: false
timeout_sec: 120

## Command Patterns
Some skill knowledge here.

## Usage Guide
More skill content.
`
	tm := config.ParseToolsMD(content)

	wantTools := []string{"tool.cli", "workspace.read", "workspace.write", "syscall.reflect", "syscall.agent.list"}
	if !slicesEqual(tm.Tools, wantTools) {
		t.Errorf("Tools = %v, want %v", tm.Tools, wantTools)
	}
	if !slicesEqual(tm.AllTools(), wantTools) {
		t.Errorf("AllTools() = %v, want %v", tm.AllTools(), wantTools)
	}

	if tm.Config.CLI.Shell != "/bin/zsh" {
		t.Errorf("CLI.Shell = %q, want /bin/zsh", tm.Config.CLI.Shell)
	}
	if tm.Config.CLI.TimeoutSec != 60 {
		t.Errorf("CLI.TimeoutSec = %d, want 60", tm.Config.CLI.TimeoutSec)
	}
	if tm.Config.CLI.MaxOutputBytes != 131072 {
		t.Errorf("CLI.MaxOutputBytes = %d, want 131072", tm.Config.CLI.MaxOutputBytes)
	}

	if tm.Config.Browser.Headless != false {
		t.Errorf("Browser.Headless = %v, want false", tm.Config.Browser.Headless)
	}
	if tm.Config.Browser.TimeoutSec != 120 {
		t.Errorf("Browser.TimeoutSec = %d, want 120", tm.Config.Browser.TimeoutSec)
	}

	if tm.Skills == "" {
		t.Error("expected skills content, got empty string")
	}
}

func TestParseToolsMD_ToolListItemWithColon(t *testing.T) {
	t.Parallel()
	content := `## Tools
- tool.cli: run shell commands
- workspace.read
`
	tm := config.ParseToolsMD(content)
	if len(tm.Tools) != 2 || tm.Tools[0] != "tool.cli" || tm.Tools[1] != "workspace.read" {
		t.Errorf("Tools = %v, want [tool.cli workspace.read]", tm.Tools)
	}
}

func TestDefaultCLIConfig(t *testing.T) {
	t.Parallel()
	c := config.DefaultCLIConfig()
	if c.Shell != "/bin/bash" {
		t.Errorf("Shell = %q", c.Shell)
	}
	if c.TimeoutSec != 30 {
		t.Errorf("TimeoutSec = %d", c.TimeoutSec)
	}
	if c.MaxOutputBytes != 65536 {
		t.Errorf("MaxOutputBytes = %d", c.MaxOutputBytes)
	}
}

func TestDefaultBrowserConfig(t *testing.T) {
	t.Parallel()
	c := config.DefaultBrowserConfig()
	if !c.Headless {
		t.Error("Headless should be true")
	}
	if c.TimeoutSec != 60 {
		t.Errorf("TimeoutSec = %d", c.TimeoutSec)
	}
}

func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
