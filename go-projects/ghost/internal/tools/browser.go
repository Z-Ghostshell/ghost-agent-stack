package tools

import (
	"context"
	"fmt"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// BrowserTool provides headless browser automation via a CLI-based approach.
// The executor may be a local sandbox.Executor or a remote toolbox.RemoteExecutor.
type BrowserTool struct {
	executor sandbox.Runner
	cfg      config.BrowserConfig
}

func NewBrowserTool(executor sandbox.Runner, cfg config.BrowserConfig) *BrowserTool {
	return &BrowserTool{executor: executor, cfg: cfg}
}

func (t *BrowserTool) Name() string    { return "tool.browser" }
func (t *BrowserTool) ActionCost() int { return 10 }
func (t *BrowserTool) Description() string {
	return "Navigate to a URL and retrieve page content using a headless browser"
}

func (t *BrowserTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url": map[string]any{
					"type":        "string",
					"description": "The URL to navigate to",
				},
				"action": map[string]any{
					"type":        "string",
					"description": "Action to perform: 'get' (fetch page text), 'screenshot' (capture screenshot)",
					"enum":        []string{"get", "screenshot"},
				},
			},
			"required": []string{"url", "action"},
		},
	}
}

func (t *BrowserTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	url, ok := params["url"].(string)
	if !ok || url == "" {
		return nil, fmt.Errorf("browser: 'url' parameter required")
	}

	action, _ := params["action"].(string)
	if action == "" {
		action = "get"
	}

	timeout := t.cfg.TimeoutSec
	if timeout <= 0 {
		timeout = 60
	}

	var command string
	switch action {
	case "get":
		command = fmt.Sprintf("curl -sL --max-time %d %q", timeout, url)
	case "screenshot":
		headlessFlag := "--headless"
		if !t.cfg.Headless {
			headlessFlag = ""
		}
		command = fmt.Sprintf("chromium %s --disable-gpu --screenshot=/tmp/screenshot.png --window-size=1280,720 %q 2>/dev/null && base64 /tmp/screenshot.png | head -c 10000", headlessFlag, url)
	default:
		return nil, fmt.Errorf("browser: unknown action %q", action)
	}

	result, err := t.executor.Run(ctx, command)
	if err != nil {
		return nil, fmt.Errorf("browser: execute: %w", err)
	}

	return &types.ToolResult{
		Output:   result.FormatOutput(),
		ExitCode: result.ExitCode,
	}, nil
}
