package tools_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/tools"
)

func TestHTTPDiscover_RedactsSecretValues(t *testing.T) {
	cc := tools.NewConnectionContext("agent-1", []*tools.Connection{
		{
			Name: "agent-mail", Role: "mail", BaseURL: "https://mail/api/v1/ext",
			AuthHeaders: map[string]string{"X-API-Key": "bk_SUPERSECRET"},
		},
		{
			Name: "inbox-app", Role: "", BaseURL: "https://gw/api/v1/ext",
			AuthHeaders:   map[string]string{"X-API-Key": "gw_TOPSECRET"},
			StaticHeaders: map[string]string{"X-GIS-Agent-Id": "agent-1"},
		},
	})
	res, err := tools.NewSyscallHTTPDiscoverTool(cc).Execute(context.Background(), nil)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("discover exec: err=%v exit=%d", err, res.ExitCode)
	}
	// Secret values must NEVER appear.
	if strings.Contains(res.Output, "SUPERSECRET") || strings.Contains(res.Output, "TOPSECRET") {
		t.Fatalf("discover leaked a secret value:\n%s", res.Output)
	}
	// Header names and base URLs SHOULD appear.
	for _, want := range []string{"agent-mail", "inbox-app", "X-API-Key", "auth_header_names", "https://mail/api/v1/ext"} {
		if !strings.Contains(res.Output, want) {
			t.Errorf("discover output missing %q:\n%s", want, res.Output)
		}
	}
}

func TestHTTPDiscover_Empty(t *testing.T) {
	cc := tools.NewConnectionContext("agent-1", nil)
	res, err := tools.NewSyscallHTTPDiscoverTool(cc).Execute(context.Background(), nil)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("discover exec: err=%v exit=%d", err, res.ExitCode)
	}
	if !strings.Contains(res.Output, "connections") {
		t.Errorf("expected connections key: %s", res.Output)
	}
}
