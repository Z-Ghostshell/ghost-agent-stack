package control

import (
	"context"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/actionenv"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/agent"
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/pkg/types"
)

func (p *Plane) newActionEnvSnapshot(cfg types.AgentConfig) agent.ActionEnvSnapshot {
	if p.cfg.PGStore == nil {
		return nil
	}
	ws := cfg.WorkspaceDir
	aid := cfg.ID
	return func(_ context.Context, par agent.ActionEnvParams) {
		st, err := p.cfg.PGStore.AgentRuntimeDebug.Get(context.Background(), aid)
		if err != nil || st == nil || !st.DeepDebugEnabled {
			return
		}
		ag, err := p.cfg.PGStore.Agents.Get(context.Background(), aid)
		if err != nil || ag == nil {
			return
		}
		pool := p.cfg.PGStore.Pool()
		if pool == nil {
			return
		}
		promptDir := p.cfg.PromptDebugDir
		v := actionenv.VersionString()
		go func() {
			c := context.Background()
			_ = actionenv.Write(c, actionenv.WriteParams{
				Pool:           pool,
				Agent:          ag,
				Debug:          st,
				GhostVersion:   v,
				RunPrefix:      par.RunPrefix,
				Trigger:        par.Trigger,
				Terminal:       par.Terminal,
				TaskID:         par.TaskID,
				UserText:       par.UserMessage,
				PromptDebugDir: promptDir,
				WorkspaceDir:   ws,
			})
		}()
	}
}
