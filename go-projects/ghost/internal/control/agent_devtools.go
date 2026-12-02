package control

import (
	"context"
	"fmt"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/sandbox"
)

// mergedDevtoolsEnv returns the same key/value map passed to the devtools sidecar on the next /exec.
func (ma *managedAgent) mergedDevtoolsEnv() map[string]string {
	ma.devtoolsEnvMu.Lock()
	base := ma.baseDevtoolsEnv
	pers := ma.persistentDevtoolsEnv
	patch := ma.runtimePatchDevtoolsEnv
	ma.devtoolsEnvMu.Unlock()

	out := make(map[string]string, len(base)+len(pers)+len(patch))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range pers {
		if reservedDevtoolsEnvKey(k) {
			continue
		}
		out[k] = v
	}
	for k, v := range patch {
		if reservedDevtoolsEnvKey(k) {
			continue
		}
		out[k] = v
	}
	mergeGitHubTokenAliases(out)
	for k, v := range base {
		out[k] = v
	}
	return out
}

func (ma *managedAgent) rebuildDevtoolsEnv() {
	if ma.devtoolsRemote == nil {
		return
	}
	ma.devtoolsRemote.SetEnv(ma.mergedDevtoolsEnv())
}

// PatchAgentRuntimeEnv merges env into the devtools sidecar request environment until the agent stops.
func (p *Plane) PatchAgentRuntimeEnv(agentID string, env map[string]string) ([]string, error) {
	if len(env) == 0 {
		return nil, fmt.Errorf("control: env must not be empty")
	}
	p.mu.RLock()
	ma, ok := p.agents[agentID]
	p.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("control: agent %q not found", agentID)
	}
	if ma.devtoolsRemote == nil {
		return nil, fmt.Errorf("control: devtools sidecar not available for agent %q", agentID)
	}
	var updated []string
	ma.devtoolsEnvMu.Lock()
	if ma.runtimePatchDevtoolsEnv == nil {
		ma.runtimePatchDevtoolsEnv = make(map[string]string)
	}
	for k, v := range env {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if reservedDevtoolsEnvKey(k) {
			continue
		}
		if len(k) > maxDevtoolsSecretKeyLen {
			ma.devtoolsEnvMu.Unlock()
			return nil, fmt.Errorf("control: env key %q too long", k)
		}
		ma.runtimePatchDevtoolsEnv[k] = v
		updated = append(updated, k)
	}
	ma.devtoolsEnvMu.Unlock()
	ma.rebuildDevtoolsEnv()
	return updated, nil
}

// RunDevtoolsCommand runs a shell command in the agent's devtools sandbox (same env as tool.cli).
func (p *Plane) RunDevtoolsCommand(ctx context.Context, agentID, command string) (*sandbox.Result, error) {
	p.mu.RLock()
	ma, ok := p.agents[agentID]
	p.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("control: agent %q not found", agentID)
	}
	if ma.devtoolsRemote == nil {
		return nil, fmt.Errorf("control: devtools sidecar not available for agent %q", agentID)
	}
	return ma.devtoolsRemote.Run(ctx, command)
}

func mergeGitHubTokenAliases(m map[string]string) {
	if m == nil {
		return
	}
	if t := strings.TrimSpace(m["GITHUB_TOKEN"]); t != "" {
		m["GH_TOKEN"] = t
	} else if t := strings.TrimSpace(m["GH_TOKEN"]); t != "" {
		m["GITHUB_TOKEN"] = t
	}
}
