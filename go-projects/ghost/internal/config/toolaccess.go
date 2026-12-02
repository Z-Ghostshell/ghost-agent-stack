package config

import "sort"

// ToolAccess is the resolved tool-access policy for a single agent.
// Built once at agent load time from the world's privilege group definitions
// and the agent's declared groups + override tools.
//
// A tool is accessible if it is "public" (not in any privilege group) or
// if the agent has been granted access via a group or an override.
type ToolAccess struct {
	Groups    []string
	Overrides []string

	allPrivileged map[string]bool // union of tools across all privilege groups
	granted       map[string]bool // tools this agent is explicitly granted
}

const (
	// PasswordBookPrivilegeGroup is the conventional group name granting access to
	// the password book.
	PasswordBookPrivilegeGroup = "password_book"
	// SelfTaskReadPrivilegeGroup gates access to full self-owned task details,
	// including template instructions and intake values.
	SelfTaskReadPrivilegeGroup = "self_task_read"
)

// AlwaysPrivilegedTools are privileged regardless of what any world config says.
//
// Privilege is otherwise opt-in: a tool named by no group is public to every
// agent, which is a sensible default for tools whose worst case is noise. It is
// the wrong default for tools that read a user's stored credentials, and it
// fails silently — a world config that simply forgets the group grants every
// agent full access with no error anywhere. Listing them here makes the deny
// structural, so access requires an explicit grant even in a world whose config
// never mentions them.
//
// Adding a name here is a breaking change for any agent relying on it being
// public; that is the intent.
var AlwaysPrivilegedTools = map[string][]string{
	PasswordBookPrivilegeGroup: {
		"syscall.password.list",
		"syscall.password.get",
		"syscall.password.reveal",
		"syscall.password.put",
		"syscall.password.delete",
		"syscall.password.seal",
		"syscall.password.capture",
		"syscall.password.request",
		"syscall.password.request_status",
	},
	SelfTaskReadPrivilegeGroup: {
		"syscall.task.getself",
	},
	"state_claim": {
		"syscall.state.claim",
	},
}

// ResolveToolAccess computes the tool access policy for an agent.
//
//   - worldPrivileges: group-name → tool-names, from world-config.yaml.
//   - groups: the privilege groups declared in agent.md.
//   - overrides: individual tool overrides declared in agent.md.
//
// AlwaysPrivilegedTools are folded in as if the world had declared them, so
// their groups can be granted by name from agent.md without any world config.
func ResolveToolAccess(worldPrivileges map[string][]string, groups []string, overrides []string) *ToolAccess {
	ta := &ToolAccess{
		Groups:        groups,
		Overrides:     overrides,
		allPrivileged: make(map[string]bool),
		granted:       make(map[string]bool),
	}

	effective := make(map[string][]string, len(worldPrivileges)+len(AlwaysPrivilegedTools))
	for g, tools := range worldPrivileges {
		effective[g] = tools
	}
	for g, tools := range AlwaysPrivilegedTools {
		effective[g] = append(append([]string{}, effective[g]...), tools...)
	}
	worldPrivileges = effective

	for _, tools := range worldPrivileges {
		for _, t := range tools {
			ta.allPrivileged[t] = true
		}
	}

	for _, g := range groups {
		for _, t := range worldPrivileges[g] {
			ta.granted[t] = true
		}
	}
	for _, t := range overrides {
		ta.granted[t] = true
	}

	return ta
}

// CanAccess reports whether the agent may use the named tool.
// Public tools (not in any privilege group) are always accessible.
// Privileged tools require an explicit grant via group or override.
func (ta *ToolAccess) CanAccess(toolName string) bool {
	if ta == nil {
		return true
	}
	if !ta.allPrivileged[toolName] {
		return true
	}
	return ta.granted[toolName]
}

// IsPublic reports whether the tool is not gated by any privilege group.
func (ta *ToolAccess) IsPublic(toolName string) bool {
	if ta == nil {
		return true
	}
	return !ta.allPrivileged[toolName]
}

// GrantedPrivileged returns the sorted list of privileged tool names
// this agent has been granted access to (via groups + overrides).
func (ta *ToolAccess) GrantedPrivileged() []string {
	if ta == nil {
		return nil
	}
	out := make([]string, 0, len(ta.granted))
	for t := range ta.granted {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}
