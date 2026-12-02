package tools

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/usage"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

// AgentSummary is a snapshot of one agent's state, used by syscall tools
// to report on the world without importing the control package.
type AgentSummary struct {
	ID        string
	Archetype string
	Status    string
	Uptime    string
	Provider  string
	Model     string
}

// SystemContext bridges syscall tools to the control plane via callbacks,
// avoiding a circular dependency between tools and control.
type SystemContext struct {
	WorldName     func() string
	Agents        func() []AgentSummary
	StopAgent     func(id string) error
	StartAgent    func(ctx context.Context, id string) error
	CreateAgent   func(ctx context.Context, id, archetype string) error
	CleanAgent    func(ctx context.Context, id string) error
	InspectMemory func(id string) (string, error)
	TokenStats    func() []usage.AgentStats

	SendToAgent    func(ctx context.Context, agentID, message string) (string, error)
	BroadcastToAll func(ctx context.Context, senderID, message string) (int, error)
}

// --- syscall.reflect ---

// SyscallReflectTool returns a snapshot of the world: name, time, and all agents.
type SyscallReflectTool struct {
	sys *SystemContext
}

func NewSyscallReflectTool(sys *SystemContext) *SyscallReflectTool {
	return &SyscallReflectTool{sys: sys}
}

func (t *SyscallReflectTool) Name() string { return "syscall.reflect" }
func (t *SyscallReflectTool) Description() string {
	return "Get a snapshot of world status, running agents, and system time"
}

func (t *SyscallReflectTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}

func (t *SyscallReflectTool) Execute(_ context.Context, _ map[string]any) (*types.ToolResult, error) {
	agents := t.sys.Agents()

	var runningCount int
	for _, a := range agents {
		if a.Status == "running" {
			runningCount++
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "## World Status\n")
	fmt.Fprintf(&b, "World: %s\n", t.sys.WorldName())
	fmt.Fprintf(&b, "Time: %s\n", time.Now().Format(time.RFC3339))
	fmt.Fprintf(&b, "Agents: %d total (%d running)\n\n", len(agents), runningCount)

	fmt.Fprintf(&b, "| Agent | Archetype | Status | Provider | Model | Uptime |\n")
	fmt.Fprintf(&b, "|-------|-----------|--------|----------|-------|--------|\n")
	for _, a := range agents {
		archetype := "-"
		if a.Archetype != "" {
			archetype = a.Archetype
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n", a.ID, archetype, a.Status, a.Provider, a.Model, a.Uptime)
	}

	if t.sys.TokenStats != nil {
		stats := t.sys.TokenStats()
		if len(stats) > 0 {
			fmt.Fprintf(&b, "\n## Token Usage (since server start)\n")
			fmt.Fprintf(&b, "| Agent | Model | Input Tokens | Output Tokens | Total | Calls |\n")
			fmt.Fprintf(&b, "|-------|-------|-------------|--------------|-------|-------|\n")
			for _, s := range stats {
				fmt.Fprintf(&b, "| %s | %s | %d | %d | %d | %d |\n",
					s.AgentID, s.Model, s.InputTokens, s.OutputTokens,
					s.InputTokens+s.OutputTokens, s.Calls)
			}
		}
	}

	return &types.ToolResult{
		Output:   b.String(),
		ExitCode: 0,
	}, nil
}

// --- syscall.agent.list ---

type SyscallAgentListTool struct {
	sys *SystemContext
}

func NewSyscallAgentListTool(sys *SystemContext) *SyscallAgentListTool {
	return &SyscallAgentListTool{sys: sys}
}

func (t *SyscallAgentListTool) Name() string        { return "syscall.agent.list" }
func (t *SyscallAgentListTool) Description() string { return "List all agents logged into the world" }

func (t *SyscallAgentListTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}

func (t *SyscallAgentListTool) Execute(_ context.Context, _ map[string]any) (*types.ToolResult, error) {
	agents := t.sys.Agents()

	var b strings.Builder
	fmt.Fprintf(&b, "| Agent | Archetype | Status | Uptime |\n")
	fmt.Fprintf(&b, "|-------|-----------|--------|--------|\n")
	for _, a := range agents {
		archetype := "-"
		if a.Archetype != "" {
			archetype = a.Archetype
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", a.ID, archetype, a.Status, a.Uptime)
	}
	fmt.Fprintf(&b, "\nTotal: %d agents\n", len(agents))

	return &types.ToolResult{Output: b.String(), ExitCode: 0}, nil
}

// --- syscall.agent.stop ---

type SyscallAgentStopTool struct {
	sys *SystemContext
}

func NewSyscallAgentStopTool(sys *SystemContext) *SyscallAgentStopTool {
	return &SyscallAgentStopTool{sys: sys}
}

func (t *SyscallAgentStopTool) Name() string { return "syscall.agent.stop" }
func (t *SyscallAgentStopTool) Description() string {
	return "Log out an agent from the world by ID. Data is preserved for re-login."
}

func (t *SyscallAgentStopTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agent_id": map[string]any{
					"type":        "string",
					"description": "The ID of the agent to stop",
				},
			},
			"required": []string{"agent_id"},
		},
	}
}

func (t *SyscallAgentStopTool) Execute(_ context.Context, params map[string]any) (*types.ToolResult, error) {
	id, ok := params["agent_id"].(string)
	if !ok || id == "" {
		return nil, fmt.Errorf("syscall.agent.stop: 'agent_id' parameter required")
	}

	if err := t.sys.StopAgent(id); err != nil {
		return &types.ToolResult{
			Output:   fmt.Sprintf("failed to stop agent %q: %v", id, err),
			ExitCode: 1,
		}, nil
	}

	return &types.ToolResult{
		Output:   fmt.Sprintf("agent %q stopped", id),
		ExitCode: 0,
	}, nil
}

// --- syscall.agent.start ---

type SyscallAgentStartTool struct {
	sys *SystemContext
}

func NewSyscallAgentStartTool(sys *SystemContext) *SyscallAgentStartTool {
	return &SyscallAgentStartTool{sys: sys}
}

func (t *SyscallAgentStartTool) Name() string { return "syscall.agent.start" }
func (t *SyscallAgentStartTool) Description() string {
	return "Resume a stopped agent by ID. If already running, this is a no-op."
}

func (t *SyscallAgentStartTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agent_id": map[string]any{
					"type":        "string",
					"description": "The ID of the agent to start",
				},
			},
			"required": []string{"agent_id"},
		},
	}
}

func (t *SyscallAgentStartTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	id, ok := params["agent_id"].(string)
	if !ok || id == "" {
		return nil, fmt.Errorf("syscall.agent.start: 'agent_id' parameter required")
	}

	if err := t.sys.StartAgent(ctx, id); err != nil {
		return &types.ToolResult{
			Output:   fmt.Sprintf("failed to start agent %q: %v", id, err),
			ExitCode: 1,
		}, nil
	}

	return &types.ToolResult{
		Output:   fmt.Sprintf("agent %q started", id),
		ExitCode: 0,
	}, nil
}

// --- syscall.agent.create ---

type SyscallAgentCreateTool struct {
	sys *SystemContext
}

func NewSyscallAgentCreateTool(sys *SystemContext) *SyscallAgentCreateTool {
	return &SyscallAgentCreateTool{sys: sys}
}

func (t *SyscallAgentCreateTool) Name() string { return "syscall.agent.create" }
func (t *SyscallAgentCreateTool) Description() string {
	return "Log in a new agent to the world from an archetype. If the agent was previously active, existing data is preserved."
}

func (t *SyscallAgentCreateTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agent_id": map[string]any{
					"type":        "string",
					"description": "The ID for the new agent",
				},
				"archetype": map[string]any{
					"type":        "string",
					"description": "Agent template directory name (e.g. 'default', 'player'). Use empty string to auto-resolve from agent_id or fall back to 'default'.",
				},
			},
			"required": []string{"agent_id", "archetype"},
		},
	}
}

func (t *SyscallAgentCreateTool) Execute(ctx context.Context, params map[string]any) (*types.ToolResult, error) {
	id, ok := params["agent_id"].(string)
	if !ok || id == "" {
		return nil, fmt.Errorf("syscall.agent.create: 'agent_id' parameter required")
	}

	archetype, _ := params["archetype"].(string)

	if err := t.sys.CreateAgent(ctx, id, archetype); err != nil {
		return &types.ToolResult{
			Output:   fmt.Sprintf("failed to create agent %q: %v", id, err),
			ExitCode: 1,
		}, nil
	}

	return &types.ToolResult{
		Output:   fmt.Sprintf("agent %q created and started", id),
		ExitCode: 0,
	}, nil
}

// --- syscall.agent.inspect ---

type SyscallAgentInspectTool struct {
	sys *SystemContext
}

func NewSyscallAgentInspectTool(sys *SystemContext) *SyscallAgentInspectTool {
	return &SyscallAgentInspectTool{sys: sys}
}

func (t *SyscallAgentInspectTool) Name() string { return "syscall.agent.inspect" }
func (t *SyscallAgentInspectTool) Description() string {
	return "Read another agent's memory files (read-only)"
}

func (t *SyscallAgentInspectTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agent_id": map[string]any{
					"type":        "string",
					"description": "The ID of the agent whose memory to inspect",
				},
			},
			"required": []string{"agent_id"},
		},
	}
}

func (t *SyscallAgentInspectTool) Execute(_ context.Context, params map[string]any) (*types.ToolResult, error) {
	id, ok := params["agent_id"].(string)
	if !ok || id == "" {
		return nil, fmt.Errorf("syscall.agent.inspect: 'agent_id' parameter required")
	}

	content, err := t.sys.InspectMemory(id)
	if err != nil {
		return &types.ToolResult{
			Output:   fmt.Sprintf("failed to inspect agent %q: %v", id, err),
			ExitCode: 1,
		}, nil
	}

	if content == "" {
		return &types.ToolResult{
			Output:   fmt.Sprintf("agent %q has no memory files", id),
			ExitCode: 0,
		}, nil
	}

	const maxBytes = 32768
	if len(content) > maxBytes {
		content = content[:maxBytes] + "\n... (truncated)"
	}

	return &types.ToolResult{Output: content, ExitCode: 0}, nil
}

// --- syscall.resource.usage ---

type SyscallResourceUsageTool struct{}

func NewSyscallResourceUsageTool() *SyscallResourceUsageTool {
	return &SyscallResourceUsageTool{}
}

func (t *SyscallResourceUsageTool) Name() string { return "syscall.resource.usage" }
func (t *SyscallResourceUsageTool) Description() string {
	return "Query host CPU, memory, and disk usage"
}

func (t *SyscallResourceUsageTool) Spec() types.ToolSpec {
	return types.ToolSpec{
		Name:        t.Name(),
		Description: t.Description(),
		Parameters: map[string]any{
			"type":       "object",
			"properties": map[string]any{},
		},
	}
}

func (t *SyscallResourceUsageTool) Execute(_ context.Context, _ map[string]any) (*types.ToolResult, error) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)

	var b strings.Builder
	fmt.Fprintf(&b, "## Resource Usage\n")
	fmt.Fprintf(&b, "Time: %s\n\n", time.Now().Format(time.RFC3339))

	fmt.Fprintf(&b, "### Process Memory (Go runtime)\n")
	fmt.Fprintf(&b, "Alloc: %d MB\n", mem.Alloc/1024/1024)
	fmt.Fprintf(&b, "TotalAlloc: %d MB\n", mem.TotalAlloc/1024/1024)
	fmt.Fprintf(&b, "Sys: %d MB\n", mem.Sys/1024/1024)
	fmt.Fprintf(&b, "NumGC: %d\n", mem.NumGC)
	fmt.Fprintf(&b, "Goroutines: %d\n\n", runtime.NumGoroutine())

	fmt.Fprintf(&b, "### Host\n")
	fmt.Fprintf(&b, "CPUs: %d\n", runtime.NumCPU())

	if wd, err := os.Getwd(); err == nil {
		var stat os.FileInfo
		stat, err = os.Stat(wd)
		if err == nil {
			_ = stat
			fmt.Fprintf(&b, "WorkDir: %s\n", wd)
		}
	}

	return &types.ToolResult{Output: b.String(), ExitCode: 0}, nil
}
