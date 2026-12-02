package tools

import (
	"context"
	"sort"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// SyscallHTTPDiscoverTool lists the agent's HTTP connections so an operator or
// the agent can see which credential profiles are bound and which headers get
// injected — WITHOUT revealing secret values. Mirrors syscall.vault.discover.
type SyscallHTTPDiscoverTool struct{ cc *ConnectionContext }

func NewSyscallHTTPDiscoverTool(cc *ConnectionContext) *SyscallHTTPDiscoverTool {
	return &SyscallHTTPDiscoverTool{cc: cc}
}

func (t *SyscallHTTPDiscoverTool) Name() string { return "syscall.http.discover" }
func (t *SyscallHTTPDiscoverTool) Description() string {
	return "List the HTTP connections (credential profiles) bound to this agent: names, roles, base URLs, and which header NAMES are injected. Secret values are never shown. Use a connection name with tool.fetch."
}
func (t *SyscallHTTPDiscoverTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
	}
}

func (t *SyscallHTTPDiscoverTool) Execute(_ context.Context, _ map[string]any) (*types.ToolResult, error) {
	conns := make([]map[string]any, 0)
	if t.cc != nil {
		for _, c := range t.cc.Connections {
			authNames := make([]string, 0, len(c.AuthHeaders))
			for k := range c.AuthHeaders {
				authNames = append(authNames, k)
			}
			sort.Strings(authNames)
			// static_headers values are non-secret by definition, but redact to
			// header names too for a uniform, leak-proof surface.
			staticNames := make([]string, 0, len(c.StaticHeaders))
			for k := range c.StaticHeaders {
				staticNames = append(staticNames, k)
			}
			sort.Strings(staticNames)
			authType := "header"
			if c.OAuth1 != nil {
				authType = "oauth1"
			}
			conns = append(conns, map[string]any{
				"name":                c.Name,
				"role":                c.Role,
				"base_url":            c.BaseURL,
				"auth_type":           authType,
				"auth_header_names":   authNames,
				"static_header_names": staticNames,
				"inject_dialog_id":    c.InjectDialogID,
			})
		}
	}
	sort.Slice(conns, func(i, j int) bool {
		return conns[i]["name"].(string) < conns[j]["name"].(string)
	})
	return connJSON(map[string]any{"connections": conns}), nil
}
