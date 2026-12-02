package config_test

import (
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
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

func TestResolveToolAccess_World9_syscall_task_intake_public(t *testing.T) {
	t.Parallel()
	// Mirrors config/world9-config.yaml: syscall.task.intake is not listed under any group,
	// so it must remain public (reachable when tool-access mode filters builtins).
	worldPriv := map[string][]string{
		"admin": {
			"syscall.agent.list", "syscall.agent.create", "syscall.agent.stop", "syscall.agent.start",
			"syscall.agent.inspect", "syscall.resource.usage", "syscall.state.read", "syscall.state.write", "syscall.reflect",
		},
		"developer":       {"workspace.read", "workspace.write", "tool.cli"},
		"task-manager":    {"syscall.task.create", "syscall.task.update", "syscall.task.delete"},
		"communicator":    {"syscall.broadcast"},
		"http-client":     {"tool.fetch", "tool.python"},
		"google-searcher": {"tool.google_search"},
		"not-ready":       {"tool.browser"},
		"utility-user":    {"schedule.at", "schedule.cron", "schedule.list", "schedule.cancel", "util.watch"},
	}
	ta := config.ResolveToolAccess(worldPriv, []string{"developer", "http-client"}, nil)
	if !ta.CanAccess("syscall.task.intake") {
		t.Error("syscall.task.intake should be public (not in any privilege group)")
	}
	if !ta.IsPublic("syscall.task.intake") {
		t.Error("syscall.task.intake should be public")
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

// Password-book tools must be privileged even in a world whose config never
// mentions them. Privilege is otherwise opt-in, so without the built-in list a
// world config that forgot the group would hand every agent the user's
// credentials — silently, with no error to notice.
func TestResolveToolAccess_PasswordToolsPrivilegedWithoutWorldConfig(t *testing.T) {
	t.Parallel()
	ta := config.ResolveToolAccess(nil, nil, nil)

	for _, name := range config.AlwaysPrivilegedTools[config.PasswordBookPrivilegeGroup] {
		if ta.IsPublic(name) {
			t.Errorf("%s is public with an empty world config; it must be privileged by default", name)
		}
		if ta.CanAccess(name) {
			t.Errorf("%s accessible without a grant", name)
		}
	}
}

func TestResolveToolAccess_TaskGetSelfPrivilegedWithoutWorldConfig(t *testing.T) {
	t.Parallel()

	denied := config.ResolveToolAccess(nil, nil, nil)
	if denied.IsPublic("syscall.task.getself") {
		t.Error("syscall.task.getself must be privileged by default")
	}
	if denied.CanAccess("syscall.task.getself") {
		t.Error("syscall.task.getself accessible without a grant")
	}

	granted := config.ResolveToolAccess(nil, []string{config.SelfTaskReadPrivilegeGroup}, nil)
	if !granted.CanAccess("syscall.task.getself") {
		t.Errorf("syscall.task.getself should be accessible through %q", config.SelfTaskReadPrivilegeGroup)
	}
}

func TestResolveToolAccess_PasswordGroupGrant(t *testing.T) {
	t.Parallel()
	granted := config.ResolveToolAccess(nil, []string{config.PasswordBookPrivilegeGroup}, nil)
	for _, name := range config.AlwaysPrivilegedTools[config.PasswordBookPrivilegeGroup] {
		if !granted.CanAccess(name) {
			t.Errorf("%s should be accessible to an agent granted %q", name, config.PasswordBookPrivilegeGroup)
		}
	}

	// A different group must not confer access.
	other := config.ResolveToolAccess(map[string][]string{"notes": {"syscall.vault.read"}}, []string{"notes"}, nil)
	if other.CanAccess("syscall.password.reveal") {
		t.Error("an unrelated group granted access to syscall.password.reveal")
	}

	// A single-tool override still works, for a deliberately narrow grant.
	override := config.ResolveToolAccess(nil, nil, []string{"syscall.password.get"})
	if !override.CanAccess("syscall.password.get") {
		t.Error("override did not grant syscall.password.get")
	}
	for _, name := range []string{"syscall.password.reveal", "syscall.password.request", "syscall.password.request_status"} {
		if override.CanAccess(name) {
			t.Errorf("override for .get leaked access to %s", name)
		}
	}
}

// The built-in list must extend a world's own groups, not replace them.
func TestResolveToolAccess_BuiltinsMergeWithWorldGroups(t *testing.T) {
	t.Parallel()
	worldPriv := map[string][]string{"admin": {"syscall.agent.create"}}
	ta := config.ResolveToolAccess(worldPriv, []string{"admin"}, nil)

	if !ta.CanAccess("syscall.agent.create") {
		t.Error("world-declared group grant was lost")
	}
	if ta.CanAccess("syscall.password.reveal") {
		t.Error("password tool accessible via an unrelated world group")
	}
}

// A world may add its own tools to the password_book group; those additions must
// coexist with the built-ins rather than overwrite them.
func TestResolveToolAccess_WorldMayExtendPasswordGroup(t *testing.T) {
	t.Parallel()
	worldPriv := map[string][]string{
		config.PasswordBookPrivilegeGroup: {"tool.custom.audit"},
	}
	ta := config.ResolveToolAccess(worldPriv, []string{config.PasswordBookPrivilegeGroup}, nil)

	if !ta.CanAccess("tool.custom.audit") {
		t.Error("world-added tool in password_book was dropped")
	}
	if !ta.CanAccess("syscall.password.reveal") {
		t.Error("built-in password tool was dropped when the world extended the group")
	}
}
