package tools_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/skills"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func setupSkillContext(t *testing.T) (*tools.SkillContext, string) {
	t.Helper()

	skillsDir := t.TempDir()
	dataDir := t.TempDir()

	// Create a test skill.
	skillDir := filepath.Join(skillsDir, "test-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := `---
name: test-skill
description: A test skill for unit tests
tools: [cli]
---

# Test Skill Knowledge

Use the CLI to do test things.
`
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cat, err := skills.LoadCatalogFromDirs(skillsDir)
	if err != nil {
		t.Fatal(err)
	}

	state, err := skills.LoadState(dataDir)
	if err != nil {
		t.Fatal(err)
	}

	return &tools.SkillContext{Catalog: cat, State: state}, dataDir
}

func TestSyscallSkillList_Empty(t *testing.T) {
	t.Parallel()
	skCtx, _ := setupSkillContext(t)

	tool := tools.NewSyscallSkillListTool(skCtx)
	if tool.Name() != "syscall.skill.list" {
		t.Errorf("Name() = %q", tool.Name())
	}

	result, err := tool.Execute(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d", result.ExitCode)
	}
	if !strings.Contains(result.Output, "test-skill") {
		t.Errorf("output should contain 'test-skill', got: %s", result.Output)
	}
	if !strings.Contains(result.Output, "not acquired") {
		t.Errorf("output should show 'not acquired', got: %s", result.Output)
	}
}

func TestSyscallSkillAcquire(t *testing.T) {
	t.Parallel()
	skCtx, _ := setupSkillContext(t)

	acquireTool := tools.NewSyscallSkillAcquireTool(skCtx)
	if acquireTool.Name() != "syscall.skill.acquire" {
		t.Errorf("Name() = %q", acquireTool.Name())
	}

	result, err := acquireTool.Execute(context.Background(), map[string]any{"skill": "test-skill"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}
	if !strings.Contains(result.Output, "acquired") {
		t.Errorf("output should contain 'acquired', got: %s", result.Output)
	}

	// Verify state.
	active := skCtx.State.Active()
	if len(active) != 1 || active[0] != "test-skill" {
		t.Errorf("Active() = %v, want [test-skill]", active)
	}
}

func TestSyscallSkillAcquire_NotFound(t *testing.T) {
	t.Parallel()
	skCtx, _ := setupSkillContext(t)

	acquireTool := tools.NewSyscallSkillAcquireTool(skCtx)
	result, err := acquireTool.Execute(context.Background(), map[string]any{"skill": "nonexistent"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1 for missing skill, got %d", result.ExitCode)
	}
}

func TestSyscallSkillAcquire_Reactivate(t *testing.T) {
	t.Parallel()
	skCtx, _ := setupSkillContext(t)

	// Acquire then deactivate.
	if err := skCtx.State.Acquire("test-skill"); err != nil {
		t.Fatal(err)
	}
	if err := skCtx.State.Deactivate("test-skill"); err != nil {
		t.Fatal(err)
	}

	// Acquiring again should reactivate.
	acquireTool := tools.NewSyscallSkillAcquireTool(skCtx)
	result, err := acquireTool.Execute(context.Background(), map[string]any{"skill": "test-skill"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}
	if !strings.Contains(result.Output, "reactivated") {
		t.Errorf("output should contain 'reactivated', got: %s", result.Output)
	}
}

func TestSyscallSkillDrop(t *testing.T) {
	t.Parallel()
	skCtx, _ := setupSkillContext(t)

	if err := skCtx.State.Acquire("test-skill"); err != nil {
		t.Fatal(err)
	}

	dropTool := tools.NewSyscallSkillDropTool(skCtx)
	if dropTool.Name() != "syscall.skill.drop" {
		t.Errorf("Name() = %q", dropTool.Name())
	}

	result, err := dropTool.Execute(context.Background(), map[string]any{"skill": "test-skill"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 {
		t.Errorf("ExitCode = %d, output: %s", result.ExitCode, result.Output)
	}

	if len(skCtx.State.Active()) != 0 {
		t.Errorf("Active() should be empty after drop, got %v", skCtx.State.Active())
	}
}

func TestSyscallSkillDrop_NotAcquired(t *testing.T) {
	t.Parallel()
	skCtx, _ := setupSkillContext(t)

	dropTool := tools.NewSyscallSkillDropTool(skCtx)
	result, err := dropTool.Execute(context.Background(), map[string]any{"skill": "nope"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 1 {
		t.Errorf("expected ExitCode=1 for missing skill, got %d", result.ExitCode)
	}
}

func TestSyscallSkillList_WithAcquired(t *testing.T) {
	t.Parallel()
	skCtx, _ := setupSkillContext(t)

	if err := skCtx.State.Acquire("test-skill"); err != nil {
		t.Fatal(err)
	}

	listTool := tools.NewSyscallSkillListTool(skCtx)
	result, err := listTool.Execute(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Output, "active") {
		t.Errorf("output should show 'active' status, got: %s", result.Output)
	}
	if !strings.Contains(result.Output, "1 acquired") {
		t.Errorf("output should show '1 acquired', got: %s", result.Output)
	}
}

func TestSkillToolsEnforceAllowedSkills(t *testing.T) {
	t.Parallel()
	skCtx, _ := setupSkillContext(t)
	skCtx.AllowedSkills = map[string]bool{}

	list, err := tools.NewSyscallSkillListTool(skCtx).Execute(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(list.Output, "test-skill") {
		t.Fatalf("restricted list exposed test-skill: %s", list.Output)
	}

	for name, tool := range map[string]interface {
		Execute(context.Context, map[string]any) (*types.ToolResult, error)
	}{
		"acquire":  tools.NewSyscallSkillAcquireTool(skCtx),
		"activate": tools.NewSyscallSkillActivateTool(skCtx),
		"drop":     tools.NewSyscallSkillDropTool(skCtx),
	} {
		result, err := tool.Execute(context.Background(), map[string]any{"skill": "test-skill"})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if result.ExitCode == 0 {
			t.Fatalf("%s allowed a restricted skill", name)
		}
	}
}

func TestSyscallSkillActivate_AllowedSkill(t *testing.T) {
	t.Parallel()
	skCtx, _ := setupSkillContext(t)
	skCtx.AllowedSkills = map[string]bool{"test-skill": true}

	result, err := tools.NewSyscallSkillActivateTool(skCtx).Execute(context.Background(), map[string]any{"skill": "test-skill"})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 || !strings.Contains(result.Output, "Test Skill Knowledge") {
		t.Fatalf("allowed skill did not activate: %s", result.Output)
	}
}

func TestSyscallSkillAcquire_MissingParam(t *testing.T) {
	t.Parallel()
	skCtx, _ := setupSkillContext(t)

	acquireTool := tools.NewSyscallSkillAcquireTool(skCtx)
	_, err := acquireTool.Execute(context.Background(), map[string]any{})
	if err == nil {
		t.Error("expected error for missing 'skill' param")
	}
}
