package tools

import (
	"context"
	"encoding/base64"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// PythonTool runs a Python 3 snippet in the agent sandbox (same runner as
// tool.cli / tool.fetch). Source is passed without shell interpolation by
// writing base64-decoded bytes to a temp file under .ghost/, then invoking
// python3. This is a first-class alternative to embedding python in tool.cli.
type PythonTool struct {
	executor sandbox.Runner
	cfg      config.CLIConfig
}

func NewPythonTool(executor sandbox.Runner, cfg config.CLIConfig) *PythonTool {
	return &PythonTool{executor: executor, cfg: cfg}
}

func (t *PythonTool) Name() string    { return "tool.python" }
func (t *PythonTool) ActionCost() int { return 4 }

func (t *PythonTool) Description() string {
	return "Execute Python 3 source code in the agent workspace sandbox and return stdout/stderr"
}

func (t *PythonTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"code": map[string]any{
					"type":        "string",
					"description": "Complete Python 3 source to run as a script (use a main block or top-level statements)",
				},
				"args": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "Optional argv values after script path (sys.argv[1:])",
				},
				"cwd": map[string]any{
					"type":        "string",
					"description": "Optional workspace-relative working directory for the interpreter",
				},
			},
			"required": []string{"code"},
		},
	}
}

func (t *PythonTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	code, ok := params["code"].(string)
	if !ok || strings.TrimSpace(code) == "" {
		return nil, fmt.Errorf("python: 'code' parameter required")
	}

	cwd, _ := params["cwd"].(string)
	if cwd != "" {
		cleaned := filepath.Clean(cwd)
		if filepath.IsAbs(cleaned) || strings.HasPrefix(cleaned, "..") {
			return nil, fmt.Errorf("python: cwd must be a relative path within the workspace")
		}
	}

	args, err := coerceStringSliceParam(params["args"])
	if err != nil {
		return nil, fmt.Errorf("python: args: %w", err)
	}

	cmd := buildPythonCommand(code, cwd, args)
	result, err := t.executor.Run(ctx, cmd)
	if err != nil {
		return nil, fmt.Errorf("python: execute: %w", err)
	}

	out := result.FormatOutput()
	out = t.truncateOutput(out)
	return &types.ToolResult{
		Output:   out,
		ExitCode: result.ExitCode,
	}, nil
}

func (t *PythonTool) truncateOutput(output string) string {
	maxB := t.cfg.MaxOutputBytes
	if maxB <= 0 {
		maxB = 65536
	}
	if len(output) > maxB {
		return output[:maxB] + "\n... (truncated)"
	}
	return output
}

func coerceStringSliceParam(v any) ([]string, error) {
	if v == nil {
		return nil, nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("expected array of strings")
	}
	out := make([]string, 0, len(arr))
	for i, x := range arr {
		s, ok := x.(string)
		if !ok {
			return nil, fmt.Errorf("element %d is not a string", i)
		}
		out = append(out, s)
	}
	return out, nil
}

// buildPythonCommand returns a bash -c string: decode base64 to .ghost/*.py, run python3, delete script.
func buildPythonCommand(code, cwd string, args []string) string {
	b64 := base64.StdEncoding.EncodeToString([]byte(code))
	var b strings.Builder
	b.WriteString("set -euo pipefail; mkdir -p .ghost; ")
	b.WriteString(`script=".ghost/gis_py_$$_$RANDOM.py"; `)
	fmt.Fprintf(&b, `printf '%%s' %s | base64 -d > "$script"; `, shellQuote(b64))
	b.WriteString(`root=$(pwd); `)
	b.WriteString(`cleanup() { rm -f "$script"; }; trap cleanup EXIT; `)
	if cwd != "" {
		fmt.Fprintf(&b, `(cd %s && python3 "$root/$script"`, shellQuote(cwd))
	} else {
		b.WriteString(`python3 "$script"`)
	}
	for _, a := range args {
		b.WriteByte(' ')
		b.WriteString(shellQuote(a))
	}
	if cwd != "" {
		b.WriteString(")")
	}
	return b.String()
}
