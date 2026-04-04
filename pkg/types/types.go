package types

import (
	"strings"
	"time"
)

type AgentStatus string

const (
	AgentStatusRunning AgentStatus = "running"
	AgentStatusIdle    AgentStatus = "idle"
	AgentStatusStopped AgentStatus = "stopped"
)

type AgentKind string

const (
	AgentKindPersistent AgentKind = "persistent"
	AgentKindDynamic    AgentKind = "dynamic"
	AgentKindSystem     AgentKind = "system"
)

// SandboxLimits defines resource constraints enforced by the sandbox executor.
// Zero values mean "use control-plane defaults."
type SandboxLimits struct {
	MemoryMB        int64    `json:"memory_mb"`
	CPUQuotaPercent int      `json:"cpu_quota_percent"`
	MaxPIDs         int      `json:"max_pids"`
	DenyCommands    []string `json:"deny_commands,omitempty"`
}

// InitialKnowledgeEntry holds optional content, title, and team_id for a knowledge entry
// when creating an agent. Keys in the parent map are knowledge slugs (e.g. business-profile, agent-team).
// If TeamID is set, the created knowledge is also granted to that team (write).
type InitialKnowledgeEntry struct {
	Content string `json:"content"`
	Title   string `json:"title,omitempty"`
	TeamID  string `json:"team_id,omitempty"`
}

type AgentConfig struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Archetype    string    `json:"archetype,omitempty"`
	TeamID       string    `json:"team_id,omitempty"`
	Kind         AgentKind `json:"kind"`
	Privileged   bool      `json:"privileged,omitempty"`
	LLMProvider  string    `json:"llm_provider"`
	LLMModel     string    `json:"llm_model"`
	WhisperModel string    `json:"whisper_model,omitempty"`
	// WhisperContext is "compact" or "full" (default full). Controls Ghost Whisper user message size.
	WhisperContext string `json:"whisper_context,omitempty"`
	// WhisperFingerprintSkipDisabled disables skipping Whisper when the evaluation fingerprint is unchanged (see docs).
	WhisperFingerprintSkipDisabled bool `json:"whisper_fingerprint_skip_disabled,omitempty"`
	// WhisperMinIntervalSec is a minimum seconds between Ghost Whisper LLM calls when the fingerprint is unchanged (0 = off).
	WhisperMinIntervalSec    int                              `json:"whisper_min_interval_sec,omitempty"`
	HeartbeatSec             int                              `json:"heartbeat_sec"`
	MaxMemoryBytes           int64                            `json:"max_memory_bytes"`
	MaxTokens                int                              `json:"max_tokens"`
	MaxIterations            int                              `json:"max_iterations"`
	MaxActionPoints          int                              `json:"max_action_points"`
	Temperature              float64                          `json:"temperature"`
	ConfigDir                string                           `json:"config_dir"`
	DataDir                  string                           `json:"data_dir"`
	WorkspaceDir             string                           `json:"workspace_dir"`
	TickMessage              string                           `json:"tick_message,omitempty"`
	ConsolidationIntervalSec int                              `json:"consolidation_interval_sec,omitempty"`
	Tools                    []string                         `json:"tools"`
	Env                      map[string]string                `json:"env"`
	Sandbox                  SandboxLimits                    `json:"sandbox"`
	InitialKnowledge         map[string]InitialKnowledgeEntry `json:"initial_knowledge,omitempty"`
	InitialStatus            AgentStatus                      `json:"initial_status,omitempty"`
	VisionDisabled           bool                             `json:"vision_disabled,omitempty"`
}

// ImagePart represents an inline image sent as part of a message (e.g. from a
// WebSocket client). Data is base64-encoded and stays as a string end-to-end
// through the LLM provider layer to avoid decode/re-encode overhead.
type ImagePart struct {
	Data     string `json:"data"`      // base64-encoded image bytes
	MimeType string `json:"mime_type"` // e.g. "image/png", "image/jpeg", "image/webp", "image/gif"
}

// RepoContext is optional metadata from the dashboard for GitHub workspace repos.
type RepoContext struct {
	Name   string `json:"name"`
	Branch string `json:"branch,omitempty"`
	Path   string `json:"path,omitempty"`
}

// Attachment represents a file artifact produced by a tool (image, video, etc.).
type Attachment struct {
	FilePath string `json:"file_path"`
	FileName string `json:"file_name"`
	MimeType string `json:"mime_type"`
	Size     int64  `json:"size,omitempty"`
}

type Message struct {
	Role         string       `json:"role"`
	Content      string       `json:"content"`
	ToolName     string       `json:"tool_name,omitempty"`
	CallID       string       `json:"call_id,omitempty"`
	ToolCalls    []ToolCall   `json:"tool_calls,omitempty"`
	Images       []ImagePart  `json:"images,omitempty"`
	Attachments  []Attachment `json:"attachments,omitempty"`
	RawModelTurn any          `json:"-"`
	Timestamp    time.Time    `json:"timestamp"`
}

type ToolCall struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Params map[string]any `json:"params"`
}

type ToolResult struct {
	CallID    string       `json:"call_id"`
	Output    string       `json:"output"`
	Error     string       `json:"error,omitempty"`
	ExitCode  int          `json:"exit_code"`
	Artifacts []Attachment `json:"artifacts,omitempty"`

	// ActionCost, when non-nil, overrides the registry-level action-point
	// cost for this specific invocation. Used by CLITool to report
	// per-command costs based on the CLI policy tier.
	ActionCost *int `json:"-"`
}

// ResponseFormat optionally constrains the model to return schema-valid JSON in Content.
// Used when no tools; e.g. Ghost Whisper.
type ResponseFormat struct {
	JSONSchema map[string]any `json:"json_schema"`
}

type ChatRequest struct {
	Messages         []Message       `json:"messages"`
	Tools            []ToolSpec      `json:"tools,omitempty"`
	Model            string          `json:"model,omitempty"`
	MaxTokens        int             `json:"max_tokens,omitempty"`
	Temperature      float64         `json:"temperature,omitempty"`
	Stream           bool            `json:"stream,omitempty"`
	ResponseFormat   *ResponseFormat `json:"response_format,omitempty"`
	StrictToolParams bool            `json:"strict_tool_params,omitempty"`
}

type TokenUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

type ChatResponse struct {
	Content   string      `json:"content"`
	ToolCalls []ToolCall  `json:"tool_calls,omitempty"`
	Usage     *TokenUsage `json:"usage,omitempty"`
	// RawModelTurn holds the provider-specific raw response parts.
	// Used by providers like Gemini that require exact replay of model turns
	// (e.g., thought signatures).
	RawModelTurn any `json:"-"`
}

type ChatChunk struct {
	Content  string    `json:"content,omitempty"`
	ToolCall *ToolCall `json:"tool_call,omitempty"`
	Done     bool      `json:"done"`
	Err      error     `json:"-"`
}

type ToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type HealthReport struct {
	AgentID   string      `json:"agent_id"`
	Status    AgentStatus `json:"status"`
	Timestamp time.Time   `json:"timestamp"`
	Uptime    string      `json:"uptime"`
	MemoryMB  float64     `json:"memory_mb"`
}

func (c AgentConfig) EffectiveMaxIterations() int {
	if c.MaxIterations > 0 {
		return c.MaxIterations
	}
	return 30
}

func (c AgentConfig) EffectiveMaxTokens() int {
	if c.MaxTokens > 0 {
		return c.MaxTokens
	}
	return 4096
}

func (c AgentConfig) EffectiveTemperature() float64 {
	if c.Temperature > 0 {
		return c.Temperature
	}
	return 0.7
}

// EffectiveWhisperModel returns the model for Ghost Whisper and memory consolidation
// when those calls share the whisper provider. If WhisperModel is unset, uses LLMModel.
func (c AgentConfig) EffectiveWhisperModel() string {
	if s := strings.TrimSpace(c.WhisperModel); s != "" {
		return s
	}
	return strings.TrimSpace(c.LLMModel)
}

// EffectiveWhisperContext returns "compact" or "full" for BuildWhisperUserMessage. Default is full.
func (c AgentConfig) EffectiveWhisperContext() string {
	switch strings.ToLower(strings.TrimSpace(c.WhisperContext)) {
	case "compact":
		return "compact"
	default:
		return "full"
	}
}
