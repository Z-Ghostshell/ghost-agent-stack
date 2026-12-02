package control

import (
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/config"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store/pgstore"
)

// ConfigFromWorldCfg builds a control.Config from a WorldCfg after env and path helpers
// have been applied (ApplyEnvOverrides, ApplyWorldIDStoragePaths).
func ConfigFromWorldCfg(cfg *config.WorldCfg, pg *pgstore.Store, sharedDirs map[string]string, requireRemoteDevtools bool, secretsMasterKey string, secretsMasterKeyPrevious []string) Config {
	artifactRepos := config.ArtifactReposDirFromConfig(cfg)
	return Config{
		DataDir:                  cfg.Paths.Data,
		WorkspaceDir:             cfg.Paths.Workspace,
		AgentsDir:                cfg.Paths.Agents,
		SkillsDir:                cfg.Paths.Skills,
		SkillsInclude:            cfg.Paths.SkillsInclude,
		SkillsExclude:            cfg.Paths.SkillsExclude,
		SkillsExtra:              cfg.Paths.SkillsExtra,
		TasksDir:                 cfg.Paths.Tasks,
		WorldsDir:                cfg.Paths.Worlds,
		SnippetsDir:              cfg.Paths.Snippets,
		BasesDir:                 cfg.Paths.Bases,
		World:                    cfg.World,
		WorldID:                  cfg.WorldID,
		Agents:                   cfg.Agents,
		Toolboxes:                cfg.Toolboxes,
		WorldState:               cfg.WorldState,
		Syscalls:                 cfg.Syscalls,
		ToolCosts:                cfg.ToolCosts,
		ToolPrivileges:           cfg.ToolPrivileges,
		CLIPolicy:                cfg.CLIPolicy,
		SharedChat:               cfg.SharedChat,
		ChatPolicy:               cfg.ChatPolicy,
		Vault:                    cfg.Vault,
		ReminderTZ:               cfg.ReminderTZ,
		ArtifactReposDir:         artifactRepos,
		PGStore:                  pg,
		PromptDebugDir:           cfg.Paths.PromptDebug,
		SharedDirs:               sharedDirs,
		RequireRemoteDevtools:    requireRemoteDevtools,
		SecretsMasterKey:         secretsMasterKey,
		SecretsMasterKeyPrevious: secretsMasterKeyPrevious,
	}
}
