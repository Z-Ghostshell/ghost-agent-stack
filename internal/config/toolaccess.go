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

// ResolveToolAccess computes the tool access policy for an agent.
//
//   - worldPrivileges: group-name → tool-names, from world-config.yaml.
//   - groups: the privilege groups declared in agent.md.
//   - overrides: individual tool overrides declared in agent.md.
func ResolveToolAccess(worldPrivileges map[string][]string, groups []string, overrides []string) *ToolAccess {
	ta := &ToolAccess{
		Groups:        groups,
		Overrides:     overrides,
		allPrivileged: make(map[string]bool),
		granted:       make(map[string]bool),
	}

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
