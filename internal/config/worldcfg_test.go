package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Z-Ghostshell/ghost/internal/config"
)

func TestDefaultWorldCfg(t *testing.T) {
	t.Parallel()
	cfg := config.DefaultWorldCfg()

	if cfg.World != "world0" {
		t.Errorf("World = %q, want world0", cfg.World)
	}
	if cfg.Server.Addr != ":2368" {
		t.Errorf("Server.Addr = %q, want :2368", cfg.Server.Addr)
	}
	if cfg.Server.ShutdownTimeout != 30 {
		t.Errorf("Server.ShutdownTimeout = %d, want 30", cfg.Server.ShutdownTimeout)
	}
	if cfg.Channels.Slack.Enabled {
		t.Error("Slack should be disabled by default")
	}
	if cfg.Paths.Agents != "architect/agents" {
		t.Errorf("Paths.Agents = %q, want architect/agents", cfg.Paths.Agents)
	}
	if cfg.Paths.Skills != "architect/skills" {
		t.Errorf("Paths.Skills = %q, want architect/skills", cfg.Paths.Skills)
	}
	if cfg.Paths.Worlds != "architect/worlds" {
		t.Errorf("Paths.Worlds = %q, want architect/worlds", cfg.Paths.Worlds)
	}
}

func TestLoadWorldCfg(t *testing.T) {
	t.Parallel()

	yaml := `world: testworld
player:
  id: tester
server:
  addr: ":9090"
  log_level: debug
`
	dir := t.TempDir()
	path := filepath.Join(dir, "world-config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadWorldCfg(path)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.World != "testworld" {
		t.Errorf("World = %q, want testworld", cfg.World)
	}
	if cfg.Player.ID != "tester" {
		t.Errorf("Player.ID = %q, want tester", cfg.Player.ID)
	}
	if cfg.Server.Addr != ":9090" {
		t.Errorf("Server.Addr = %q, want :9090", cfg.Server.Addr)
	}
	if cfg.Server.LogLevel != "debug" {
		t.Errorf("Server.LogLevel = %q, want debug", cfg.Server.LogLevel)
	}
	// Unset fields keep defaults
	if cfg.Server.ShutdownTimeout != 30 {
		t.Errorf("ShutdownTimeout = %d, want default 30", cfg.Server.ShutdownTimeout)
	}
	if cfg.Paths.Data != "data" {
		t.Errorf("Paths.Data = %q, want default 'data'", cfg.Paths.Data)
	}
}

func TestLoadWorldCfg_Paths(t *testing.T) {
	t.Parallel()

	yaml := `world: w1
paths:
  data: mydata
  agents: architect/agents
  skills: architect/skills
  worlds: architect/worlds
`
	dir := t.TempDir()
	path := filepath.Join(dir, "world-config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadWorldCfg(path)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Paths.Agents != "architect/agents" {
		t.Errorf("Paths.Agents = %q, want architect/agents", cfg.Paths.Agents)
	}
	if cfg.Paths.Skills != "architect/skills" {
		t.Errorf("Paths.Skills = %q, want architect/skills", cfg.Paths.Skills)
	}
	if cfg.Paths.Worlds != "architect/worlds" {
		t.Errorf("Paths.Worlds = %q, want architect/worlds", cfg.Paths.Worlds)
	}
	if cfg.Paths.Data != "mydata" {
		t.Errorf("Paths.Data = %q, want mydata", cfg.Paths.Data)
	}
	if len(cfg.Paths.SkillsExtra) != 0 {
		t.Errorf("SkillsExtra = %v, want empty", cfg.Paths.SkillsExtra)
	}
}

func TestLoadWorldCfg_SkillsExtra(t *testing.T) {
	t.Parallel()

	yaml := `world: w1
paths:
  skills: architect/skills
  skills_extra:
    - extra/skills
    - other/skills
  worlds: architect/worlds
`
	dir := t.TempDir()
	path := filepath.Join(dir, "world-config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadWorldCfg(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"extra/skills", "other/skills"}
	if len(cfg.Paths.SkillsExtra) != len(want) {
		t.Fatalf("SkillsExtra = %v, want %v", cfg.Paths.SkillsExtra, want)
	}
	for i := range want {
		if cfg.Paths.SkillsExtra[i] != want[i] {
			t.Errorf("SkillsExtra[%d] = %q, want %q", i, cfg.Paths.SkillsExtra[i], want[i])
		}
	}
}

func TestLoadWorldCfg_Agents(t *testing.T) {
	t.Parallel()

	yamlData := `world: world0
agents:
  - id: player
    archetype: sarah-secretary
  - id: sysadmin
    archetype: sysadmin
`
	dir := t.TempDir()
	path := filepath.Join(dir, "world-config.yaml")
	if err := os.WriteFile(path, []byte(yamlData), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadWorldCfg(path)
	if err != nil {
		t.Fatal(err)
	}

	if len(cfg.Agents) != 2 {
		t.Fatalf("Agents length = %d, want 2", len(cfg.Agents))
	}
	if cfg.Agents[0].ID != "player" {
		t.Errorf("Agents[0].ID = %q, want player", cfg.Agents[0].ID)
	}
	if cfg.Agents[0].Archetype != "sarah-secretary" {
		t.Errorf("Agents[0].Archetype = %q, want sarah-secretary", cfg.Agents[0].Archetype)
	}
	if cfg.Agents[1].ID != "sysadmin" {
		t.Errorf("Agents[1].ID = %q, want sysadmin", cfg.Agents[1].ID)
	}
	if cfg.Agents[1].Archetype != "sysadmin" {
		t.Errorf("Agents[1].Archetype = %q, want sysadmin", cfg.Agents[1].Archetype)
	}
}

func TestLoadWorldCfg_NoAgents(t *testing.T) {
	t.Parallel()

	yamlData := `world: world0
`
	dir := t.TempDir()
	path := filepath.Join(dir, "world-config.yaml")
	if err := os.WriteFile(path, []byte(yamlData), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadWorldCfg(path)
	if err != nil {
		t.Fatal(err)
	}

	if len(cfg.Agents) != 0 {
		t.Errorf("Agents length = %d, want 0 (nil)", len(cfg.Agents))
	}
}

func TestLoadWorldCfg_MissingFile(t *testing.T) {
	t.Parallel()
	_, err := config.LoadWorldCfg("/nonexistent/path/world-config.yaml")
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestLoadWorldCfg_InvalidYAML(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(path, []byte("{{not yaml"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := config.LoadWorldCfg(path)
	if err == nil {
		t.Fatal("expected error for invalid YAML")
	}
}

func TestLoadWorldCfg_Syscalls(t *testing.T) {
	t.Parallel()

	yaml := `world: w1
syscalls:
  default:
    action_cost: 0
  calls:
    syscall.task.create:
      action_cost: 0
    syscall.knowledge.read:
      action_cost: 1
`
	dir := t.TempDir()
	path := filepath.Join(dir, "world-config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadWorldCfg(path)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Syscalls == nil {
		t.Fatal("Syscalls should be non-nil")
	}
	if cfg.Syscalls.Default.ActionCost == nil {
		t.Error("Syscalls.Default.ActionCost should be set")
	} else if *cfg.Syscalls.Default.ActionCost != 0 {
		t.Errorf("Syscalls.Default.ActionCost = %d, want 0", *cfg.Syscalls.Default.ActionCost)
	}
	if len(cfg.Syscalls.Calls) != 2 {
		t.Fatalf("Syscalls.Calls length = %d, want 2", len(cfg.Syscalls.Calls))
	}
	if ac := cfg.Syscalls.Calls["syscall.task.create"].ActionCost; ac == nil || *ac != 0 {
		t.Errorf("syscall.task.create action_cost = %v, want 0", ac)
	}
	if ac := cfg.Syscalls.Calls["syscall.knowledge.read"].ActionCost; ac == nil || *ac != 1 {
		t.Errorf("syscall.knowledge.read action_cost = %v, want 1", ac)
	}
}

func TestLoadWorldCfg_ToolCosts(t *testing.T) {
	t.Parallel()

	yaml := `world: w1
tool_costs:
  default: 1
  tools:
    tool.cli: 10
    tool.browser: 10
    workspace.read: 1
    cursor-agent: 7
`
	dir := t.TempDir()
	path := filepath.Join(dir, "world-config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadWorldCfg(path)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.ToolCosts == nil {
		t.Fatal("ToolCosts should be non-nil")
	}
	if cfg.ToolCosts.Default != 1 {
		t.Errorf("ToolCosts.Default = %d, want 1", cfg.ToolCosts.Default)
	}
	if len(cfg.ToolCosts.Tools) != 4 {
		t.Fatalf("ToolCosts.Tools length = %d, want 4", len(cfg.ToolCosts.Tools))
	}
	if v := cfg.ToolCosts.Tools["tool.cli"]; v != 10 {
		t.Errorf("ToolCosts.Tools[tool.cli] = %d, want 10", v)
	}
	if v := cfg.ToolCosts.Tools["tool.browser"]; v != 10 {
		t.Errorf("ToolCosts.Tools[tool.browser] = %d, want 10", v)
	}
	if v := cfg.ToolCosts.Tools["workspace.read"]; v != 1 {
		t.Errorf("ToolCosts.Tools[workspace.read] = %d, want 1", v)
	}
	if v := cfg.ToolCosts.Tools["cursor-agent"]; v != 7 {
		t.Errorf("ToolCosts.Tools[cursor-agent] = %d, want 7", v)
	}
}

func TestLoadWorldCfg_ToolCostsAbsent(t *testing.T) {
	t.Parallel()

	yaml := `world: w1
`
	dir := t.TempDir()
	path := filepath.Join(dir, "world-config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadWorldCfg(path)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.ToolCosts != nil {
		t.Error("ToolCosts should be nil when absent from YAML")
	}
}

func TestLoadWorldCfg_CLIPolicy(t *testing.T) {
	t.Parallel()

	yaml := `world: w1
cli_policy:
  mode: allowlist
  default_cost: 3
  tiers:
    free:
      cost: 0
      commands: [ls, pwd, echo]
    standard:
      cost: 2
      commands: [git, curl]
    denied:
      commands: [sudo, apt]
`
	dir := t.TempDir()
	path := filepath.Join(dir, "world-config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadWorldCfg(path)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.CLIPolicy == nil {
		t.Fatal("CLIPolicy should be non-nil")
	}
	if cfg.CLIPolicy.Mode != "allowlist" {
		t.Errorf("CLIPolicy.Mode = %q, want allowlist", cfg.CLIPolicy.Mode)
	}
	if cfg.CLIPolicy.DefaultCost != 3 {
		t.Errorf("CLIPolicy.DefaultCost = %d, want 3", cfg.CLIPolicy.DefaultCost)
	}
	if len(cfg.CLIPolicy.Tiers) != 3 {
		t.Fatalf("CLIPolicy.Tiers length = %d, want 3", len(cfg.CLIPolicy.Tiers))
	}
	if free := cfg.CLIPolicy.Tiers["free"]; free.Cost != 0 || len(free.Commands) != 3 {
		t.Errorf("free tier: cost=%d commands=%d, want cost=0 commands=3", free.Cost, len(free.Commands))
	}
	if std := cfg.CLIPolicy.Tiers["standard"]; std.Cost != 2 || len(std.Commands) != 2 {
		t.Errorf("standard tier: cost=%d commands=%d, want cost=2 commands=2", std.Cost, len(std.Commands))
	}
	if denied := cfg.CLIPolicy.Tiers["denied"]; len(denied.Commands) != 2 {
		t.Errorf("denied tier: commands=%d, want 2", len(denied.Commands))
	}
}

func TestLoadWorldCfg_CLIPolicyAbsent(t *testing.T) {
	t.Parallel()

	yaml := `world: w1
`
	dir := t.TempDir()
	path := filepath.Join(dir, "world-config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadWorldCfg(path)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.CLIPolicy != nil {
		t.Error("CLIPolicy should be nil when absent from YAML")
	}
}

func TestLoadWorldCfg_SharedChatStartup(t *testing.T) {
	t.Parallel()

	yaml := `world: w1
shared_chat:
  startup:
    - name: Townfolks
      creator_id: moderator
      members:
        - town-2
        - town-1
      team_id: team-red
`
	dir := t.TempDir()
	path := filepath.Join(dir, "world-config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.LoadWorldCfg(path)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.SharedChat == nil || len(cfg.SharedChat.Startup) != 1 {
		t.Fatalf("SharedChat.Startup = %#v, want one entry", cfg.SharedChat)
	}
	s := cfg.SharedChat.Startup[0]
	if s.Name != "Townfolks" || s.CreatorID != "moderator" || s.TeamID != "team-red" {
		t.Errorf("startup[0] = %#v", s)
	}
	if len(s.Members) != 2 || s.Members[0] != "town-2" || s.Members[1] != "town-1" {
		t.Errorf("Members = %v", s.Members)
	}
}

func TestApplyWorldIDStoragePaths(t *testing.T) {
	t.Run("derives mnt paths", func(t *testing.T) {
		t.Setenv("GHOST_DATA_DIR", "")
		t.Setenv("WORKSPACE_DIR", "")
		t.Setenv("GHOST_PROMPT_DEBUG_DIR", "")
		cfg := config.DefaultWorldCfg()
		cfg.WorldID = "world0"
		config.ApplyWorldIDStoragePaths(&cfg)
		if got, want := cfg.Paths.Data, filepath.Join("/mnt/data", "world0"); got != want {
			t.Errorf("Paths.Data = %q, want %q", got, want)
		}
		if got, want := cfg.Paths.Workspace, filepath.Join("/mnt/workspace", "world0"); got != want {
			t.Errorf("Paths.Workspace = %q, want %q", got, want)
		}
		if got, want := cfg.Paths.PromptDebug, filepath.Join("/mnt/prompt_debug", "world0"); got != want {
			t.Errorf("Paths.PromptDebug = %q, want %q", got, want)
		}
	})

	t.Run("no world_id", func(t *testing.T) {
		t.Setenv("GHOST_DATA_DIR", "")
		t.Setenv("WORKSPACE_DIR", "")
		t.Setenv("GHOST_PROMPT_DEBUG_DIR", "")
		cfg := config.DefaultWorldCfg()
		orig := cfg.Paths.Data
		config.ApplyWorldIDStoragePaths(&cfg)
		if cfg.Paths.Data != orig {
			t.Errorf("Paths.Data changed without world_id: %q", cfg.Paths.Data)
		}
	})

	t.Run("env overrides", func(t *testing.T) {
		t.Setenv("GHOST_DATA_DIR", "/custom/data")
		t.Setenv("WORKSPACE_DIR", "")
		t.Setenv("GHOST_PROMPT_DEBUG_DIR", "")
		cfg := config.DefaultWorldCfg()
		cfg.WorldID = "world0"
		cfg.Paths.Data = "/custom/data" // as after applyEnvOverrides
		config.ApplyWorldIDStoragePaths(&cfg)
		if cfg.Paths.Data != "/custom/data" {
			t.Errorf("Paths.Data = %q, want /custom/data (must not be replaced from world_id)", cfg.Paths.Data)
		}
	})
}

func TestArtifactReposDirFromConfig(t *testing.T) {
	t.Run("from world_id", func(t *testing.T) {
		t.Setenv("ARTIFACT_REPOS_DIR", "")
		cfg := config.DefaultWorldCfg()
		cfg.WorldID = "world0"
		want := filepath.Join("/mnt/repos", "world0")
		if got := config.ArtifactReposDirFromConfig(&cfg); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("env wins", func(t *testing.T) {
		t.Setenv("ARTIFACT_REPOS_DIR", "/mnt/repos/other")
		cfg := config.DefaultWorldCfg()
		cfg.WorldID = "world0"
		if got := config.ArtifactReposDirFromConfig(&cfg); got != "/mnt/repos/other" {
			t.Errorf("got %q", got)
		}
	})
}
