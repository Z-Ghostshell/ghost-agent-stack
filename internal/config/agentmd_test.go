package config_test

import (
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/Z-Ghostshell/ghost/internal/config"
)

func TestParseAgentMD(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		content string
		want    config.AgentMD
	}{
		{
			name:    "empty",
			content: "",
			want:    config.AgentMD{},
		},
		{
			name: "full config",
			content: `# Agent Configuration

provider: anthropic
model: claude-sonnet-4-20250514
max_tokens: 8192
max_iterations: 25
temperature: 0.5
interval: 30s
`,
			want: config.AgentMD{
				Provider:      "anthropic",
				Model:         "claude-sonnet-4-20250514",
				MaxTokens:     8192,
				MaxIterations: 25,
				Temperature:   0.5,
				Tick:          30 * time.Second,
			},
		},
		{
			name: "partial config",
			content: `provider: openai
model: gpt-5
`,
			want: config.AgentMD{
				Provider: "openai",
				Model:    "gpt-5",
			},
		},
		{
			name: "whisper_model",
			content: `model: gpt-5
whisper_model: gpt-5-nano
`,
			want: config.AgentMD{
				Model:        "gpt-5",
				WhisperModel: "gpt-5-nano",
			},
		},
		{
			name: "whisperModel camelCase",
			content: `model: gpt-5
whisperModel: gpt-5-nano
`,
			want: config.AgentMD{
				Model:        "gpt-5",
				WhisperModel: "gpt-5-nano",
			},
		},
		{
			name: "whisper_context and intervals",
			content: `model: gpt-5
whisper_context: compact
whisper_skip_unchanged: false
whisper_min_interval_sec: 120
`,
			want: config.AgentMD{
				Model:                          "gpt-5",
				WhisperContext:                 "compact",
				WhisperFingerprintSkipDisabled: true,
				WhisperMinIntervalSec:          120,
			},
		},
		{
			name: "skips comments and list items outside sections",
			content: `# This is a heading
- this is a list item
provider: gemini
| table | row |
model: gemini-2
`,
			want: config.AgentMD{
				Provider: "gemini",
				Model:    "gemini-2",
			},
		},
		{
			name:    "ignores malformed values",
			content: "max_tokens: notanumber\ntemperature: alsonotanumber\n",
			want:    config.AgentMD{},
		},
		{
			name: "duration parsing",
			content: `interval: 5m
`,
			want: config.AgentMD{Tick: 5 * time.Minute},
		},
		{
			name:    "consolidation_interval",
			content: "consolidation_interval: 6h\n",
			want:    config.AgentMD{ConsolidationInterval: 6 * time.Hour},
		},
		{
			name:    "key with spaces ignored",
			content: "some key: value\n",
			want:    config.AgentMD{},
		},
		{
			name:    "empty value ignored",
			content: "provider:\n",
			want:    config.AgentMD{},
		},
		{
			name: "skills section",
			content: `provider: gemini

## Skills

skills: build-business-website, task-management
`,
			want: config.AgentMD{
				Provider:      "gemini",
				DefaultSkills: []string{"build-business-website", "task-management"},
			},
		},
		{
			name: "skills section ends at next heading",
			content: `## Skills

skills: my-skill

## Limits

max_tokens: 4096
`,
			want: config.AgentMD{
				MaxTokens:     4096,
				DefaultSkills: []string{"my-skill"},
			},
		},
		{
			name: "key-value lines and skills coexist",
			content: `# Agent

## Provider

provider: anthropic
model: claude-sonnet-4-20250514

## Limits

max_tokens: 32768
max_iterations: 15
temperature: 0.4

## Skills

skills: build-business-website
`,
			want: config.AgentMD{
				Provider:      "anthropic",
				Model:         "claude-sonnet-4-20250514",
				MaxTokens:     32768,
				MaxIterations: 15,
				Temperature:   0.4,
				DefaultSkills: []string{"build-business-website"},
			},
		},
		{
			name: "max_action_points",
			content: `max_iterations: 30
max_action_points: 20
`,
			want: config.AgentMD{
				MaxIterations:   30,
				MaxActionPoints: 20,
			},
		},
		{
			name: "tool access with privilege groups and overrides",
			content: `provider: gemini

## Tool Access

privilege_groups: admin, manager
tools: workspace.write, tool.browser
`,
			want: config.AgentMD{
				Provider:        "gemini",
				HasToolAccess:   true,
				PrivilegeGroups: []string{"admin", "manager"},
				OverrideTools:   []string{"workspace.write", "tool.browser"},
			},
		},
		{
			name: "tool access groups only",
			content: `## Tool Access

privilege_groups: communicator
`,
			want: config.AgentMD{
				HasToolAccess:   true,
				PrivilegeGroups: []string{"communicator"},
			},
		},
		{
			name: "tool access overrides only",
			content: `## Tool Access

tools: tool.cli, syscall.reflect
`,
			want: config.AgentMD{
				HasToolAccess: true,
				OverrideTools: []string{"tool.cli", "syscall.reflect"},
			},
		},
		{
			name: "empty tool access section activates tool access",
			content: `provider: gemini

## Tool Access

## Toolbox

source: toolbox/devtools/toolbox.yaml
tools: repo-git
`,
			want: config.AgentMD{
				Provider:      "gemini",
				HasToolAccess: true,
				Toolbox: []config.ToolboxRef{
					{Source: "toolbox/devtools/toolbox.yaml", Tools: []string{"repo-git"}},
				},
			},
		},
		{
			name: "toolbox section",
			content: `## Toolbox

source: toolbox/devtools/toolbox.yaml
tools: repo-git, cursor-agent
`,
			want: config.AgentMD{
				Toolbox: []config.ToolboxRef{
					{Source: "toolbox/devtools/toolbox.yaml", Tools: []string{"repo-git", "cursor-agent"}},
				},
			},
		},
		{
			name: "full agent.md with all sections",
			content: `# Agent

## Provider

provider: gemini
model: gemini-3.1-pro-preview

## Limits

max_tokens: 32768
max_iterations: 20
temperature: 0.4

## Skills

skills: build-business-website

## Tool Access

privilege_groups: manager, communicator
tools: workspace.write, tool.browser

## Toolbox

source: toolbox/devtools/toolbox.yaml
tools: repo-git, cursor-agent
`,
			want: config.AgentMD{
				Provider:        "gemini",
				Model:           "gemini-3.1-pro-preview",
				MaxTokens:       32768,
				MaxIterations:   20,
				Temperature:     0.4,
				DefaultSkills:   []string{"build-business-website"},
				HasToolAccess:   true,
				PrivilegeGroups: []string{"manager", "communicator"},
				OverrideTools:   []string{"workspace.write", "tool.browser"},
				Toolbox: []config.ToolboxRef{
					{Source: "toolbox/devtools/toolbox.yaml", Tools: []string{"repo-git", "cursor-agent"}},
				},
			},
		},
		{
			name: "toolbox without filter",
			content: `## Toolbox

source: toolbox/universe/toolbox.yaml
`,
			want: config.AgentMD{
				Toolbox: []config.ToolboxRef{
					{Source: "toolbox/universe/toolbox.yaml"},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := config.ParseAgentMD(tt.content)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParseAgentMD() =\n  %+v\nwant\n  %+v", got, tt.want)
			}
		})
	}
}

func TestParseAgentMD_BaseDefault(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile("../../architect/bases/agent/default/config.md")
	if err != nil {
		t.Fatalf("read base config.md: %v", err)
	}
	got := config.ParseAgentMD(string(content))

	if got.Provider != "gemini" {
		t.Errorf("Provider = %q, want gemini", got.Provider)
	}
	if got.Model != "gemini-3-flash-preview" {
		t.Errorf("Model = %q, want gemini-3-flash-preview", got.Model)
	}
	if got.MaxTokens != 1024 {
		t.Errorf("MaxTokens = %d, want 1024", got.MaxTokens)
	}
	if got.Temperature != 0.5 {
		t.Errorf("Temperature = %f, want 0.5", got.Temperature)
	}
	if len(got.DefaultSkills) != 0 {
		t.Errorf("DefaultSkills = %v, want empty (base has no defaults)", got.DefaultSkills)
	}
}

func TestParseAgentMD_BaseAdmin(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile("../../architect/bases/agent/admin/config.md")
	if err != nil {
		t.Fatalf("read admin config.md: %v", err)
	}
	got := config.ParseAgentMD(string(content))

	wantSkills := []string{"channel-use"}
	if !reflect.DeepEqual(got.DefaultSkills, wantSkills) {
		t.Errorf("DefaultSkills = %v, want %v", got.DefaultSkills, wantSkills)
	}
	if !got.HasToolAccess {
		t.Error("HasToolAccess = false, want true")
	}
	wantGroups := []string{"admin", "task-manager", "communicator", "skill-learner", "utility-user"}
	if !reflect.DeepEqual(got.PrivilegeGroups, wantGroups) {
		t.Errorf("PrivilegeGroups = %v, want %v", got.PrivilegeGroups, wantGroups)
	}
	if len(got.Toolbox) != 1 {
		t.Fatalf("Toolbox len = %d, want 1", len(got.Toolbox))
	}
	wantTools := []string{"cursor-agent", "claude-agent", "repo-git", "git"}
	if !reflect.DeepEqual(got.Toolbox[0].Tools, wantTools) {
		t.Errorf("Toolbox[0].Tools = %v, want %v", got.Toolbox[0].Tools, wantTools)
	}
}
