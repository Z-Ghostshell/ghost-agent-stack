package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// WorldCfg is the top-level runtime configuration loaded from world-config.yaml.
type WorldCfg struct {
	World string `yaml:"world"`
	// WorldID is a single path segment for Docker shared volumes (e.g. world0, world9).
	// When set, ApplyWorldIDStoragePaths may set data/workspace under /mnt/* unless env overrides are set.
	// Prompt capture is never enabled implicitly by WorldID.
	WorldID        string                     `yaml:"world_id,omitempty"`
	TimeScale      string                     `yaml:"time_scale,omitempty"`
	Agents         []WorldCfgAgent            `yaml:"agents"`
	Player         WorldCfgPlayer             `yaml:"player"`
	Server         WorldCfgServer             `yaml:"server"`
	Paths          WorldCfgPaths              `yaml:"paths"`
	Channels       WorldCfgChannels           `yaml:"channels"`
	Toolboxes      map[string]WorldCfgToolbox `yaml:"toolboxes"`
	WorldState     map[string]string          `yaml:"world_state,omitempty"`
	Syscalls       *WorldCfgSyscalls          `yaml:"syscalls,omitempty"`
	ToolCosts      *WorldCfgToolCosts         `yaml:"tool_costs,omitempty"`
	ToolPrivileges map[string][]string        `yaml:"tool_privileges,omitempty"`
	CLIPolicy      *CLIPolicy                 `yaml:"cli_policy,omitempty"`

	// SharedChat configures in-world syscall.chat channels (distinct from channels.slack).
	// Deprecated: prefer ChatPolicy.StartupChannels for new worlds.
	SharedChat *WorldCfgSharedChat `yaml:"shared_chat,omitempty"`

	// ChatPolicy defines send-side chat permissions and startup channels.
	// When present, ChatPolicy.StartupChannels takes precedence over SharedChat.Startup.
	ChatPolicy *WorldCfgChatPolicy `yaml:"chat_policy,omitempty"`

	// Vault binds Ghost agents to a GhostVault tenant.
	// When set, agents granted syscall.vault.* tools talk to this tenant.
	Vault *WorldCfgVault `yaml:"vault,omitempty"`

	// ReminderTZ is the IANA zone syscall.reminder.set interprets times in
	// when the agent does not name one (e.g. "America/Los_Angeles"). Ghost
	// runs as UTC in Docker, so leaving this empty makes "9am every Tuesday"
	// arm at 9am UTC — the middle of the night for the user who asked.
	ReminderTZ string `yaml:"reminder_tz,omitempty"`
}

// WorldCfgVault configures the per-world GhostVault binding.
// Endpoint and TenantID are tenant-wide; APIKey is read from APIKeyEnv at runtime
// (e.g. /run/secrets/ghost-vault-key surfaced as GHOST_VAULT_KEY).
type WorldCfgVault struct {
	Endpoint           string   `yaml:"endpoint"`
	TenantID           string   `yaml:"tenant_id"`
	APIKeyEnv          string   `yaml:"api_key_env"`
	DefaultCollections []string `yaml:"default_collections,omitempty"`
}

// WorldCfgSharedChat configures shared world channels created at boot and related options.
type WorldCfgSharedChat struct {
	// Startup lists channels to create after agents boot. Creator is added automatically;
	// members and team_id are merged into membership (same semantics as syscall.chat.create).
	Startup []WorldCfgStartupChannel `yaml:"startup,omitempty"`
}

// WorldCfgStartupChannel declares one shared channel to create on world boot.
type WorldCfgStartupChannel struct {
	Name      string   `yaml:"name"`
	CreatorID string   `yaml:"creator_id"`
	Members   []string `yaml:"members,omitempty"`
	TeamID    string   `yaml:"team_id,omitempty"`
	// Gated suppresses inbox delivery for messages sent to this channel.
	// Messages are still stored in history and forwarded to external subscribers.
	// Use with a moderator that grants speaking turns via syscall.ask.
	Gated bool `yaml:"gated,omitempty"`
}

// WorldCfgChatPolicy defines send-side chat permissions and startup channels.
// Send rules are additive: if ANY rule permits A→B, the communication is allowed.
// When no ChatPolicy is set or Send is empty, the default is unrestricted ("all").
type WorldCfgChatPolicy struct {
	// Send lists permission rules evaluated in order (union). Supported types:
	//   "all"  — unrestricted
	//   "team" — agents sharing the same team_id can reach each other
	//   "list" — any agent can reach the listed IDs/archetypes (one-directional)
	Send []ChatSendRule `yaml:"send,omitempty"`

	// StartupChannels lists channels to create after agents boot (same semantics
	// as the legacy SharedChat.Startup). Co-membership in a startup channel also
	// grants implicit send permission between members.
	StartupChannels []WorldCfgStartupChannel `yaml:"startup_channels,omitempty"`
}

// ChatSendRule is one entry in chat_policy.send.
type ChatSendRule struct {
	Type       string   `yaml:"type"`                 // "all", "team", "list"
	Targets    []string `yaml:"targets,omitempty"`    // agent IDs (type=list)
	Archetypes []string `yaml:"archetypes,omitempty"` // archetype names (type=list)
}

// WorldCfgSyscalls configures syscall tools (action cost and future settings).
// When absent, syscalls use cost 0 (backward compatible).
type WorldCfgSyscalls struct {
	Default WorldCfgSyscallEntry            `yaml:"default,omitempty"`
	Calls   map[string]WorldCfgSyscallEntry `yaml:"calls,omitempty"`
}

// WorldCfgSyscallEntry holds per-call config. Nil fields inherit from default.
type WorldCfgSyscallEntry struct {
	ActionCost *int `yaml:"action_cost,omitempty"`
}

// WorldCfgToolCosts configures action costs for all tools from the world config.
// When present, per-tool overrides in Tools take highest priority, followed by
// the tool's own ActionCost() method, then Default as the catch-all.
// When absent, the system falls back to the legacy Syscalls section for
// syscall.* tools and tool-level ActionCost() for everything else.
type WorldCfgToolCosts struct {
	Default int            `yaml:"default"`
	Tools   map[string]int `yaml:"tools,omitempty"`
}

// CLIPolicy classifies shell commands into cost tiers by binary name.
// The CLITool extracts the first token from a command and looks it up in
// the tier map to determine allow/deny and action-point cost.
//
// Mode "allowlist" denies any binary not listed in a tier.
// Mode "denylist" allows unknown binaries at DefaultCost.
type CLIPolicy struct {
	Mode        string                   `yaml:"mode"`         // "allowlist" or "denylist"
	DefaultCost int                      `yaml:"default_cost"` // cost for unclassified commands (denylist mode only)
	Tiers       map[string]CLIPolicyTier `yaml:"tiers"`
}

// CLIPolicyTier defines a group of commands sharing the same action-point cost.
// A tier with no Cost field (zero value) means the commands are free.
// The special tier name "denied" blocks commands entirely regardless of cost.
type CLIPolicyTier struct {
	Cost     int      `yaml:"cost"`
	Commands []string `yaml:"commands"`
}

// WorldCfgToolbox controls whether a toolbox (keyed by manifest name) is
// available in this world. A nil/empty Toolboxes map means all toolboxes
// are allowed (backward compatible).
type WorldCfgToolbox struct {
	Enabled bool `yaml:"enabled"`
}

// WorldCfgAgent declares an agent to boot with the world.
// Each agent is instantiated from an archetype in architect/agents/.
// The same archetype can be instantiated multiple times with different IDs.
//
// When Count > 1 the entry is expanded into Count agents with IDs
// formatted as "{ID}-01", "{ID}-02", etc.
type WorldCfgAgent struct {
	ID        string `yaml:"id"`
	Name      string `yaml:"name,omitempty"`
	Archetype string `yaml:"archetype,omitempty"`
	TeamID    string `yaml:"team_id,omitempty"`
	Count     int    `yaml:"count,omitempty"`
}

type WorldCfgPlayer struct {
	ID string `yaml:"id"`
}

type WorldCfgServer struct {
	Addr            string `yaml:"addr"`
	LogLevel        string `yaml:"log_level"`
	ShutdownTimeout int    `yaml:"shutdown_timeout"`
}

type WorldCfgChannels struct {
	Slack WorldCfgSlack `yaml:"slack"`
}

type WorldCfgSlack struct {
	Enabled bool   `yaml:"enabled"`
	AgentID string `yaml:"agent_id"`
}

type WorldCfgPaths struct {
	Data      string `yaml:"data"`
	Workspace string `yaml:"workspace"`
	Agents    string `yaml:"agents"`
	Skills    string `yaml:"skills"`
	// SkillsExtra lists additional skill catalog roots merged after Skills and before
	// {worlds}/{world}/skills. Later roots override earlier on duplicate names.
	SkillsExtra []string `yaml:"skills_extra,omitempty"`
	// SkillsInclude, when non-empty, restricts which subdirectory names are loaded from Paths.Skills only.
	// World and skills_extra roots are unaffected.
	SkillsInclude []string `yaml:"skills_include,omitempty"`
	// SkillsExclude skips these subdirectory names when loading from Paths.Skills only.
	SkillsExclude []string `yaml:"skills_exclude,omitempty"`
	Tasks         string   `yaml:"tasks,omitempty"`
	Worlds        string   `yaml:"worlds"`
	Snippets      string   `yaml:"snippets,omitempty"`
	Bases         string   `yaml:"bases,omitempty"`
	PromptDebug   string   `yaml:"prompt_debug,omitempty"`
}

// IdleWorldCfg returns a safe baseline when no world is loaded at process start.
// World and WorldID are empty so BootWorld skips; agents manifest is empty.
func IdleWorldCfg() WorldCfg {
	c := DefaultWorldCfg()
	c.World = ""
	c.WorldID = ""
	c.Agents = nil
	c.WorldState = nil
	c.Toolboxes = nil
	c.SharedChat = nil
	c.ChatPolicy = nil
	return c
}

func DefaultWorldCfg() WorldCfg {
	return WorldCfg{
		World:  "world0",
		Player: WorldCfgPlayer{ID: "player"},
		Server: WorldCfgServer{
			Addr:            ":2368",
			LogLevel:        "info",
			ShutdownTimeout: 30,
		},
		Paths: WorldCfgPaths{
			Data:     "data",
			Agents:   "architect/agents",
			Skills:   "architect/skills",
			Tasks:    "architect/tasks",
			Worlds:   "architect/worlds",
			Snippets: "architect/snippets",
			Bases:    "architect/bases",
		},
		Channels: WorldCfgChannels{
			Slack: WorldCfgSlack{
				Enabled: false,
				AgentID: "player",
			},
		},
	}
}

// LoadWorldCfg reads and parses a world-config.yaml file.
// Missing fields keep their defaults. Agents with Count > 1 are
// expanded into numbered instances (e.g. villager-01 .. villager-10).
func LoadWorldCfg(path string) (WorldCfg, error) {
	cfg := DefaultWorldCfg()

	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("config: read %s: %w", path, err)
	}

	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("config: parse %s: %w", path, err)
	}

	cfg.Agents = expandAgents(cfg.Agents)
	return cfg, nil
}

// expandAgents replaces any agent entry with Count > 1 with numbered copies.
func expandAgents(agents []WorldCfgAgent) []WorldCfgAgent {
	var out []WorldCfgAgent
	for _, a := range agents {
		if a.Count <= 1 {
			out = append(out, a)
			continue
		}
		for i := 1; i <= a.Count; i++ {
			out = append(out, WorldCfgAgent{
				ID:        fmt.Sprintf("%s-%02d", a.ID, i),
				Archetype: a.Archetype,
				TeamID:    a.TeamID,
			})
		}
	}
	return out
}

// ApplyEnvOverrides lets environment variables override config file values (same as ghost main).
func ApplyEnvOverrides(cfg *WorldCfg) {
	if cfg == nil {
		return
	}
	if v := os.Getenv("GHOST_ADDR"); v != "" {
		cfg.Server.Addr = v
	}
	if v := os.Getenv("GHOST_LOG_LEVEL"); v != "" {
		cfg.Server.LogLevel = v
	}
	if v := os.Getenv("GHOST_WORLD"); v != "" {
		cfg.World = v
	}
	if v := os.Getenv("GHOST_DATA_DIR"); v != "" {
		cfg.Paths.Data = v
	}
	if v := os.Getenv("WORKSPACE_DIR"); v != "" {
		cfg.Paths.Workspace = v
	}
	if v := os.Getenv("GHOST_AGENTS_DIR"); v != "" {
		cfg.Paths.Agents = v
	}
	if v := os.Getenv("GHOST_SKILLS_DIR"); v != "" {
		cfg.Paths.Skills = v
	}
	if v := os.Getenv("GHOST_WORLDS_DIR"); v != "" {
		cfg.Paths.Worlds = v
	}
	if v := os.Getenv("GHOST_PROMPT_DEBUG_DIR"); v != "" {
		cfg.Paths.PromptDebug = v
	}
	if v := os.Getenv("SLACK_AGENT_ID"); v != "" {
		cfg.Channels.Slack.AgentID = v
	}
}

// ApplyWorldIDStoragePaths sets paths under /mnt/data and /mnt/workspace from
// cfg.WorldID when non-empty. Skips paths overridden by GHOST_DATA_DIR or
// WORKSPACE_DIR. Prompt diagnostics require an explicit paths.prompt_debug or
// GHOST_PROMPT_DEBUG_DIR opt-in; world loading must not start capturing bodies.
func ApplyWorldIDStoragePaths(cfg *WorldCfg) {
	if cfg == nil {
		return
	}
	id := strings.TrimSpace(cfg.WorldID)
	if id == "" {
		return
	}
	if os.Getenv("GHOST_DATA_DIR") == "" {
		cfg.Paths.Data = filepath.Join("/mnt/data", id)
	}
	if os.Getenv("WORKSPACE_DIR") == "" {
		cfg.Paths.Workspace = filepath.Join("/mnt/workspace", id)
	}
}

// ArtifactReposDirFromConfig returns os.Getenv("ARTIFACT_REPOS_DIR") when set; otherwise
// "/mnt/repos". Bare business repos are shared across worlds: each repo lives at
// {base}/{repo_id} (repo_id = business slug), not under a world_id segment.
func ArtifactReposDirFromConfig(cfg *WorldCfg) string {
	if v := os.Getenv("ARTIFACT_REPOS_DIR"); v != "" {
		return v
	}
	if cfg == nil {
		return ""
	}
	return "/mnt/repos"
}
