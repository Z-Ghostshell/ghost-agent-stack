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
	// AudioDisabled rejects user messages with inline audio (WebSocket multimodal).
	AudioDisabled bool `json:"audio_disabled,omitempty"`

	// Dialog feature limits. Defaults applied by control plane when zero.
	// See go-projects/ghost/docs/dialog.md and dialog-schema.md.
	//   DialogMaxTurns   — most recent N turns injected into <active_dialog>.
	//   DialogMaxChars   — hard character cap on the <active_dialog> slot.
	//   DialogTTLSeconds — per-dialog TTL applied at create time; matches the
	//                      forget_policy on the user_dialog Vault collection.
	DialogMaxTurns   int `json:"dialog_max_turns,omitempty"`
	DialogMaxChars   int `json:"dialog_max_chars,omitempty"`
	DialogTTLSeconds int `json:"dialog_ttl_seconds,omitempty"`
	// DialogContext enables dialog recording, Vault persistence, <active_dialog>
	// injection, and syscall.dialog.* tools (default false).
	DialogContext bool `json:"dialog_context,omitempty"`
	// GlobalMemoryContext injects agent-wide <memory> into the briefing (default true).
	GlobalMemoryContext bool `json:"global_memory_context,omitempty"`

	// Metadata is an opaque map persisted to store.Agent.Metadata. Keys
	// recognized today: vault_tenant_id (string), vault_grants ([]string),
	// vault_default_collections ([]string). Unknown keys are preserved but
	// ignored by Ghost itself.
	Metadata map[string]any `json:"metadata,omitempty"`
}

// ImagePart represents an inline image sent as part of a message (e.g. from a
// WebSocket client). Data is base64-encoded and stays as a string end-to-end
// through the LLM provider layer to avoid decode/re-encode overhead.
type ImagePart struct {
	Data     string `json:"data"`      // base64-encoded image bytes
	MimeType string `json:"mime_type"` // e.g. "image/png", "image/jpeg", "image/webp", "image/gif"
}

// AudioPart represents inline audio sent with a user message (e.g. WebSocket).
// Data is base64-encoded; MimeType is e.g. "audio/wav", "audio/mp3".
type AudioPart struct {
	Data     string `json:"data"`
	MimeType string `json:"mime_type"`
}

// RepoContext is optional metadata from the dashboard for GitHub workspace repos.
type RepoContext struct {
	Name   string `json:"name"`
	Branch string `json:"branch,omitempty"`
	Path   string `json:"path,omitempty"`
}

// VaultContext is optional metadata from Ghost Agent App for the user's active vault note.
type VaultContext struct {
	Collection string `json:"collection"`
	Path       string `json:"path"`
	Role       string `json:"role,omitempty"`
	HasDraft   bool   `json:"has_draft,omitempty"`
	DraftStale bool   `json:"draft_stale,omitempty"`
}

// NoteRef is an explicit vault document attached via @ mention in Ghost Agent App.
type NoteRef struct {
	Collection string `json:"collection"`
	Path       string `json:"path"`
}

// FolderRef is a vault folder attached via @ mention in Ghost Agent App. The
// client expands the folder at pick time and sends the immediate children by
// name — a map of the folder, never file contents.
//
// Listed=false means Files/Subfolders are absent rather than empty: the
// expansion is still in flight, it failed, or the folder holds more files than
// the client inlines. TotalFiles still carries the count, so the hint can point
// the agent at syscall.vault.list instead of showing a partial list.
type FolderRef struct {
	Collection string `json:"collection"`
	Path       string `json:"path"`
	// Immediate child filenames (basenames), excluding nested descendants.
	Files []string `json:"files,omitempty"`
	// Immediate child folder names (single segments, no trailing slash).
	Subfolders []string `json:"subfolders,omitempty"`
	TotalFiles int      `json:"total_files,omitempty"`
	Listed     bool     `json:"listed,omitempty"`
}

// Attachment represents a file artifact produced by a tool (image, video, etc.).
type Attachment struct {
	FilePath string `json:"file_path"`
	FileName string `json:"file_name"`
	MimeType string `json:"mime_type"`
	Size     int64  `json:"size,omitempty"`
	// Content carries the bytes inline when FilePath is not readable from this
	// process — the agent workspace may live on a toolbox-server. Never
	// serialized: event streams and telemetry carry metadata only.
	Content []byte `json:"-"`
}

type Message struct {
	Role         string       `json:"role"`
	Content      string       `json:"content"`
	ToolName     string       `json:"tool_name,omitempty"`
	CallID       string       `json:"call_id,omitempty"`
	ToolCalls    []ToolCall   `json:"tool_calls,omitempty"`
	Images       []ImagePart  `json:"images,omitempty"`
	Audio        []AudioPart  `json:"audio,omitempty"`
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
	// Images are optional inline images from a tool (e.g. browser_live screenshot).
	// The agent loop attaches them as a follow-up user message because tool-role
	// content cannot carry multimodal parts on OpenAI/Gemini.
	Images []ImagePart `json:"-"`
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
	// SecretSend marks a prompt that must not be written to prompt dumps.
	SecretSend bool `json:"-"`
	// GeminiThinkingBudget, when non-nil, sets generationConfig.thinkingConfig.thinkingBudget (Generative Language API). Whisper uses 0 to reduce internal reasoning spend on short verdicts.
	GeminiThinkingBudget *int `json:"-"`
}

type TokenUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

type ChatResponse struct {
	Content   string      `json:"content"`
	ToolCalls []ToolCall  `json:"tool_calls,omitempty"`
	Usage     *TokenUsage `json:"usage,omitempty"`
	// FinishReason is the provider stop reason when known (openai: "stop" /
	// "length" / "tool_calls"; anthropic: "end_turn" / "max_tokens" /
	// "tool_use"; gemini: "STOP" / "MAX_TOKENS"). Empty when the provider
	// omitted it. The agent loop treats length / max_tokens / MAX_TOKENS as
	// output truncation.
	FinishReason string `json:"finish_reason,omitempty"`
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
