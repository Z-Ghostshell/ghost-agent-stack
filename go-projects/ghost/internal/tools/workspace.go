package tools

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/chanctx"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// WorkspaceTool wraps a single CLI binary from an external workspace.
// It runs commands through a sandbox.Runner whose working directory and
// environment are configured to match the target workspace. The runner
// may be a local process sandbox or a remote HTTP-based executor.
type WorkspaceTool struct {
	name            string
	binary          string
	description     string
	executor        sandbox.Runner
	promptDebugRoot string
	agentID         string
}

// NewWorkspaceTool creates a tool that invokes binary via executor.
// The name should be prefixed (e.g. "devtools.github-repo").
// promptDebugRoot and agentID enable JSON dumps under cursor-cli/ for coding-agent tools when root is non-empty.
func NewWorkspaceTool(name, binary, description string, executor sandbox.Runner, promptDebugRoot, agentID string) *WorkspaceTool {
	return &WorkspaceTool{
		name:            name,
		binary:          binary,
		description:     description,
		executor:        executor,
		promptDebugRoot: strings.TrimSpace(promptDebugRoot),
		agentID:         strings.TrimSpace(agentID),
	}
}

func (t *WorkspaceTool) Name() string        { return t.name }
func (t *WorkspaceTool) Description() string { return t.description }

func (t *WorkspaceTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.name,
		Description: t.description,
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"args": map[string]any{
					"type":        "string",
					"description": "Arguments to pass to " + t.binary,
				},
			},
			"required": []string{"args"},
		},
	}
}

func (t *WorkspaceTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	args, _ := params["args"].(string)
	command := t.binary
	if args != "" {
		command += " " + args
	}

	chCtx := chanctx.From(ctx)
	streamer, canStream := t.executor.(sandbox.StreamingRunner)

	var streamRaw []string
	var streamProgress []string

	var result *sandbox.Result
	var err error

	if canStream && chCtx != nil {
		progressFn := chCtx.SendProgress
		if progressFn == nil {
			progressFn = chCtx.SendMessage
		}
		result, err = streamer.RunStream(ctx, command, func(evt sandbox.ProgressEvent) {
			line := evt.Line
			streamRaw = append(streamRaw, line)
			summary := ParseCursorStreamLine(line)
			if summary != "" {
				streamProgress = append(streamProgress, summary)
			}
			if summary == "" {
				return
			}
			if sendErr := progressFn(summary); sendErr != nil {
				slog.Debug("stream progress: channel send failed", "error", sendErr)
			}
		})
	} else {
		result, err = t.executor.Run(ctx, command)
		if result != nil && result.Stdout != "" {
			for _, line := range splitStdoutLines(result.Stdout) {
				streamRaw = append(streamRaw, line)
				if s := ParseCursorStreamLine(line); s != "" {
					streamProgress = append(streamProgress, s)
				}
			}
		}
	}

	if err != nil {
		return nil, fmt.Errorf("workspace tool %s: %w", t.name, err)
	}

	output := result.FormatOutput()
	if isCodingAgent(t.name) {
		if compact := ExtractCursorResult(result.Stdout); compact != "" {
			output = compact
		}
	}
	if len(output) > 131072 {
		output = output[:131072] + "\n... (truncated)"
	}

	tr := &types.ToolResult{
		Output:   output,
		ExitCode: result.ExitCode,
	}

	for _, a := range result.Artifacts {
		tr.Artifacts = append(tr.Artifacts, types.Attachment{
			FilePath: a.Path,
			FileName: filepath.Base(a.Path),
			MimeType: a.MimeType,
			Size:     a.Size,
		})
	}

	if t.promptDebugRoot != "" && t.agentID != "" && isCodingAgent(t.name) {
		dumpCursorCLIPrompt(t.agentID, t.name, t.promptDebugRoot, params, streamRaw, streamProgress, result, tr.Output, tr.Artifacts)
	}

	return tr, nil
}

// BuildToolDescription combines a short description with usage examples
// into the string the LLM sees in the tool spec.
func BuildToolDescription(description, usage string) string {
	desc := strings.TrimSpace(description)
	u := strings.TrimSpace(usage)
	if u == "" {
		return desc
	}
	return desc + "\n\nUsage examples:\n" + u
}

func isCodingAgent(name string) bool {
	return strings.HasSuffix(name, "cursor-agent") || strings.HasSuffix(name, "claude-agent")
}
