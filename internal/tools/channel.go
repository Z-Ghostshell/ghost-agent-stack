package tools

import (
	"context"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"

	"github.com/Z-Ghostshell/ghost/internal/chanctx"
	"github.com/Z-Ghostshell/ghost/pkg/types"
)

// ---------------------------------------------------------------------------
// channel.send — post a message to the originating channel
// ---------------------------------------------------------------------------

// ChannelSendTool lets the agent send a standalone message to the external
// channel (Slack thread, Discord channel, etc.) that triggered this activation.
// Each call posts a separate message, independent of the final response.
// Useful for progress updates, confirmations, or multi-part replies.
type ChannelSendTool struct{}

func NewChannelSendTool() *ChannelSendTool { return &ChannelSendTool{} }

func (t *ChannelSendTool) Name() string { return "channel.send" }
func (t *ChannelSendTool) Description() string {
	return "Post a standalone message to the external channel (Slack, Discord, etc.) that triggered this activation. Each call sends a separate message."
}

func (t *ChannelSendTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"text": map[string]any{
					"type":        "string",
					"description": "The message text to send",
				},
			},
			"required": []string{"text"},
		},
	}
}

func (t *ChannelSendTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	chCtx := chanctx.From(ctx)
	if chCtx == nil {
		return &types.ToolResult{
			Output:   "no channel context — message did not originate from an external channel",
			ExitCode: 1,
		}, nil
	}

	text, ok := params["text"].(string)
	if !ok || text == "" {
		return nil, fmt.Errorf("channel.send: 'text' parameter required")
	}

	if err := chCtx.SendMessage(text); err != nil {
		return &types.ToolResult{
			Output:   fmt.Sprintf("failed to send message: %v", err),
			ExitCode: 1,
		}, nil
	}

	return &types.ToolResult{Output: "message sent to channel", ExitCode: 0}, nil
}

// ---------------------------------------------------------------------------
// channel.file_attach — attach a workspace file to the response
// ---------------------------------------------------------------------------

// ChannelFileAttachTool lets the agent attach a file from its workspace to
// the current response. The channel layer uploads the file alongside the
// agent's text reply (e.g. as a Slack file upload, Discord attachment, etc.).
// Only files under /mnt/workspace/ are allowed.
type ChannelFileAttachTool struct{}

func NewChannelFileAttachTool() *ChannelFileAttachTool { return &ChannelFileAttachTool{} }

func (t *ChannelFileAttachTool) Name() string { return "channel.file_attach" }
func (t *ChannelFileAttachTool) Description() string {
	return "Attach a file from the agent workspace to the current response. The file will be uploaded to the channel (Slack, Discord, etc.) alongside the text reply."
}

func (t *ChannelFileAttachTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"file_path": map[string]any{
					"type":        "string",
					"description": "Absolute path to the file (must be under /mnt/workspace/)",
				},
				"filename": map[string]any{
					"type":        "string",
					"description": "Display name for the file; use empty string to use the basename of file_path.",
				},
			},
			"required": []string{"file_path", "filename"},
		},
	}
}

func (t *ChannelFileAttachTool) Execute(_ context.Context, params map[string]any) (*types.ToolResult, error) {
	filePath, _ := params["file_path"].(string)
	if filePath == "" {
		return &types.ToolResult{Output: "error: file_path is required", ExitCode: 1}, nil
	}

	clean := filepath.Clean(filePath)
	if !strings.HasPrefix(clean, "/mnt/workspace/") {
		return &types.ToolResult{
			Output:   fmt.Sprintf("error: file must be under /mnt/workspace/ (got %s)", clean),
			ExitCode: 1,
		}, nil
	}

	info, err := os.Stat(clean)
	if err != nil {
		return &types.ToolResult{
			Output:   fmt.Sprintf("error: %v", err),
			ExitCode: 1,
		}, nil
	}
	if info.IsDir() {
		return &types.ToolResult{Output: "error: path is a directory, not a file", ExitCode: 1}, nil
	}

	fileName := filepath.Base(clean)
	if override, ok := params["filename"].(string); ok && override != "" {
		fileName = override
	}

	return &types.ToolResult{
		Output: fmt.Sprintf("attached %s (%d bytes)", fileName, info.Size()),
		Artifacts: []types.Attachment{{
			FilePath: clean,
			FileName: fileName,
			MimeType: mimeFromExt(clean),
			Size:     info.Size(),
		}},
	}, nil
}

func mimeFromExt(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	if mt := mime.TypeByExtension(ext); mt != "" {
		return mt
	}
	switch ext {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	default:
		return "application/octet-stream"
	}
}

// ---------------------------------------------------------------------------
// channel.handoff — transfer conversation to another agent
// ---------------------------------------------------------------------------

// ChannelHandoffTool lets the agent pass the current channel conversation to
// another agent. Subsequent messages in the same thread will be routed to the
// target agent. Only available when the request originated from a channel that
// supports handoff (e.g. Slack threads).
type ChannelHandoffTool struct{}

func NewChannelHandoffTool() *ChannelHandoffTool { return &ChannelHandoffTool{} }

func (t *ChannelHandoffTool) Name() string { return "channel.handoff" }
func (t *ChannelHandoffTool) Description() string {
	return "Pass this conversation to another agent. Subsequent messages in this thread will go to the target agent."
}

func (t *ChannelHandoffTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agent_id": map[string]any{
					"type":        "string",
					"description": "The ID of the agent to hand off to",
				},
				"summary": map[string]any{
					"type":        "string",
					"description": "Message to post when handing off (context for the user or next agent); use empty string if none.",
				},
			},
			"required": []string{"agent_id", "summary"},
		},
	}
}

func (t *ChannelHandoffTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	chCtx := chanctx.From(ctx)
	if chCtx == nil {
		return &types.ToolResult{
			Output:   "no channel context — handoff only works when the conversation came from an external channel",
			ExitCode: 1,
		}, nil
	}
	if chCtx.Handoff == nil {
		return &types.ToolResult{
			Output:   "handoff not supported by this channel",
			ExitCode: 1,
		}, nil
	}

	agentID, _ := params["agent_id"].(string)
	if agentID == "" {
		return &types.ToolResult{
			Output:   "agent_id is required",
			ExitCode: 1,
		}, nil
	}
	summary, _ := params["summary"].(string)

	if err := chCtx.Handoff(agentID, summary); err != nil {
		return &types.ToolResult{
			Output:   err.Error(),
			ExitCode: 1,
		}, nil
	}
	return &types.ToolResult{Output: "handoff complete; next message in this thread will go to " + agentID, ExitCode: 0}, nil
}

// RegisterChannelTools registers the full channel tool suite into the given
// registry. Archetypes opt in by listing "channel" in their tools.
func RegisterChannelTools(reg *Registry) {
	reg.Register(NewChannelSendTool())
	reg.Register(NewChannelFileAttachTool())
	reg.Register(NewChannelHandoffTool())
}
