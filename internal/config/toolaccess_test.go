package config_test

import (
	"testing"

	"github.com/Z-Ghostshell/ghost/internal/config"
)

func TestResolveToolAccess_PublicTools(t *testing.T) {
	t.Parallel()
	worldPriv := map[string][]string{
		"admin": {"syscall.agent.create", "syscall.agent.stop"},
	}
	ta := config.ResolveToolAccess(worldPriv, nil, nil)

	if !ta.CanAccess("tool.cli") {
		t.Error("tool.cli should be public (not in any group)")
	}
	if !ta.IsPublic("tool.cli") {
		t.Error("tool.cli should be public")
	}
	if ta.CanAccess("syscall.agent.create") {
		t.Error("syscall.agent.create should be denied without admin group")
	}
}

func TestResolveToolAccess_GroupGrant(t *testing.T) {
	t.Parallel()
	worldPriv := map[string][]string{
		"admin":   {"syscall.agent.create", "syscall.agent.stop"},
		"manager": {"syscall.task.create", "syscall.knowledge.write"},
	}
	ta := config.ResolveToolAccess(worldPriv, []string{"manager"}, nil)

	if !ta.CanAccess("syscall.task.create") {
		t.Error("manager group should grant syscall.task.create")
	}
	if !ta.CanAccess("syscall.knowledge.write") {
		t.Error("manager group should grant syscall.knowledge.write")
	}
	if ta.CanAccess("syscall.agent.create") {
		t.Error("admin-only tool should be denied")
	}
	if !ta.CanAccess("workspace.read") {
		t.Error("public tool should always be accessible")
	}
}

func TestResolveToolAccess_OverrideGrant(t *testing.T) {
	t.Parallel()
	worldPriv := map[string][]string{
		"admin": {"syscall.agent.create", "syscall.agent.stop"},
	}
	ta := config.ResolveToolAccess(worldPriv, nil, []string{"syscall.agent.create"})

	if !ta.CanAccess("syscall.agent.create") {
		t.Error("override should grant access to syscall.agent.create")
	}
	if ta.CanAccess("syscall.agent.stop") {
		t.Error("syscall.agent.stop should still be denied")
	}
}

func TestResolveToolAccess_GroupPlusOverride(t *testing.T) {
	t.Parallel()
	worldPriv := map[string][]string{
		"admin":        {"syscall.agent.create"},
		"communicator": {"channel", "syscall.ask"},
	}
	ta := config.ResolveToolAccess(worldPriv, []string{"communicator"}, []string{"syscall.agent.create"})

	if !ta.CanAccess("channel") {
		t.Error("communicator group should grant channel")
	}
	if !ta.CanAccess("syscall.agent.create") {
		t.Error("override should grant syscall.agent.create")
	}
	if !ta.CanAccess("tool.cli") {
		t.Error("public tool should be accessible")
	}
}

func TestResolveToolAccess_NilWorldPrivileges(t *testing.T) {
	t.Parallel()
	ta := config.ResolveToolAccess(nil, []string{"admin"}, []string{"tool.cli"})

	if !ta.CanAccess("anything") {
		t.Error("with no privilege groups defined, everything should be public")
	}
}

func TestResolveToolAccess_NilReceiver(t *testing.T) {
	t.Parallel()
	var ta *config.ToolAccess
	if !ta.CanAccess("anything") {
		t.Error("nil ToolAccess should allow everything")
	}
	if !ta.IsPublic("anything") {
		t.Error("nil ToolAccess should report everything as public")
	}
}

func TestResolveToolAccess_GrantedPrivileged(t *testing.T) {
	t.Parallel()
	worldPriv := map[string][]string{
		"admin":   {"syscall.agent.create", "syscall.agent.stop"},
		"manager": {"syscall.task.create"},
	}
	ta := config.ResolveToolAccess(worldPriv, []string{"admin"}, []string{"syscall.task.create"})

	got := ta.GrantedPrivileged()
	want := []string{"syscall.agent.create", "syscall.agent.stop", "syscall.task.create"}
	if len(got) != len(want) {
		t.Fatalf("GrantedPrivileged() = %v, want %v", got, want)
	}
	for i, v := range want {
		if got[i] != v {
			t.Errorf("GrantedPrivileged()[%d] = %q, want %q", i, got[i], v)
		}
	}
}
