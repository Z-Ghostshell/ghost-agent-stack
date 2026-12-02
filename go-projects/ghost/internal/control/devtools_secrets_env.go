package control

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"strings"

	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/store"
)

// When PostgreSQL devtools_secrets is enabled, MergeAgentSecrets upserts agent-scoped rows only;
// legacy agent-secrets/*.enc is no longer written (still read for merge precedence until migrated).

const maxDevtoolsSecretKeyLen = 128
const maxDevtoolsSecretPlainBytes = 64 * 1024

var devtoolsSecretKeyRe = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

func reservedDevtoolsEnvKey(k string) bool {
	switch strings.ToUpper(strings.TrimSpace(k)) {
	case "AGENT_ID", "AGENT_WORKSPACE":
		return true
	default:
		return false
	}
}

func validateDevtoolsSecretKey(k string) error {
	k = strings.TrimSpace(k)
	if k == "" {
		return fmt.Errorf("secret key must not be empty")
	}
	if len(k) > maxDevtoolsSecretKeyLen {
		return fmt.Errorf("secret key too long")
	}
	if !devtoolsSecretKeyRe.MatchString(k) {
		return fmt.Errorf("secret key must match [A-Z_][A-Z0-9_]*")
	}
	return nil
}

func validateDevtoolsSecretValue(v string) error {
	if len(v) > maxDevtoolsSecretPlainBytes {
		return fmt.Errorf("secret value exceeds max length")
	}
	return nil
}

// mergeScopedDevtoolsSecretMaps applies precedence: global → team → legacy file → agent (PG). Later wins per key.
func mergeScopedDevtoolsSecretMaps(global, team, legacyFile, agentPG map[string]string) map[string]string {
	out := make(map[string]string)
	mergeIn := func(m map[string]string) {
		for k, v := range m {
			if reservedDevtoolsEnvKey(k) {
				continue
			}
			out[k] = v
		}
	}
	mergeIn(global)
	mergeIn(team)
	mergeIn(legacyFile)
	mergeIn(agentPG)
	mergeGitHubTokenAliases(out)
	return out
}

func (p *Plane) resolveTeamIDForAgent(ctx context.Context, agentID string) string {
	if p.cfg.PGStore != nil && p.cfg.PGStore.Agents != nil {
		rec, err := p.cfg.PGStore.Agents.Get(ctx, agentID)
		if err == nil && rec != nil && strings.TrimSpace(rec.TeamID) != "" {
			return strings.TrimSpace(rec.TeamID)
		}
	}
	p.mu.RLock()
	ma := p.agents[agentID]
	p.mu.RUnlock()
	if ma != nil {
		return strings.TrimSpace(ma.agent.Config.TeamID)
	}
	return ""
}

func (p *Plane) resolvePersistentDevtoolsSecrets(ctx context.Context, agentID string) (map[string]string, error) {
	master := strings.TrimSpace(p.cfg.SecretsMasterKey)

	global := make(map[string]string)
	teamM := make(map[string]string)
	agentPG := make(map[string]string)

	if p.cfg.PGStore != nil && p.cfg.PGStore.DevtoolsSecrets != nil {
		if master == "" {
			return nil, fmt.Errorf("secrets storage is not configured")
		}
		teamID := p.resolveTeamIDForAgent(ctx, agentID)
		rows, err := p.cfg.PGStore.DevtoolsSecrets.ListForAgent(ctx, teamID, agentID)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if reservedDevtoolsEnvKey(r.SecretKey) {
				continue
			}
			plain, usedPrevious, err := p.decryptSecretBlob(r.ValueEnc)
			if err != nil {
				slog.Warn("skip undecryptable devtools secret for agent env", "agent_id", agentID, "secret_key", r.SecretKey, "error", err)
				continue
			}
			if usedPrevious {
				if err := p.maybeReencryptPGSecret(ctx, r, plain, usedPrevious); err != nil {
					slog.Warn("lazy re-encrypt devtools secret failed", "agent_id", agentID, "secret_key", r.SecretKey, "error", err)
				}
			}
			switch r.Scope {
			case "global":
				global[r.SecretKey] = string(plain)
			case "team":
				teamM[r.SecretKey] = string(plain)
			case "agent":
				agentPG[r.SecretKey] = string(plain)
			}
		}
	}

	var legacy map[string]string
	if master != "" {
		m, err := p.readDecryptedAgentSecrets(agentID)
		if err != nil {
			return nil, err
		}
		legacy = m
	} else {
		legacy = map[string]string{}
	}

	merged := mergeScopedDevtoolsSecretMaps(global, teamM, legacy, agentPG)
	return merged, nil
}

func (p *Plane) refreshManagedAgentPersistentDevtoolsEnv(ma *managedAgent, agentID string) error {
	if ma == nil || ma.devtoolsRemote == nil {
		return nil
	}
	ctx := context.Background()
	m, err := p.resolvePersistentDevtoolsSecrets(ctx, agentID)
	if err != nil {
		return err
	}
	ma.devtoolsEnvMu.Lock()
	ma.persistentDevtoolsEnv = maps.Clone(m)
	ma.devtoolsEnvMu.Unlock()
	ma.rebuildDevtoolsEnv()
	return nil
}

// RefreshDevtoolsEnvAfterScopedSecretChange rebuilds devtools env for running agents affected by a PG row change.
func (p *Plane) RefreshDevtoolsEnvAfterScopedSecretChange(ctx context.Context, scope, teamID, agentID string) {
	var ids []string
	switch scope {
	case "global":
		p.mu.RLock()
		for id := range p.agents {
			ids = append(ids, id)
		}
		p.mu.RUnlock()
	case "team":
		want := strings.TrimSpace(teamID)
		if p.cfg.PGStore != nil && p.cfg.PGStore.Agents != nil {
			all, err := p.cfg.PGStore.Agents.List(ctx, store.AgentFilter{})
			if err == nil {
				p.mu.RLock()
				for _, a := range all {
					if strings.TrimSpace(a.TeamID) != want {
						continue
					}
					if _, ok := p.agents[a.ID]; ok {
						ids = append(ids, a.ID)
					}
				}
				p.mu.RUnlock()
			}
		}
		if len(ids) == 0 {
			p.mu.RLock()
			for id, ma := range p.agents {
				if strings.TrimSpace(ma.agent.Config.TeamID) == want {
					ids = append(ids, id)
				}
			}
			p.mu.RUnlock()
		}
	case "agent":
		ids = append(ids, strings.TrimSpace(agentID))
	}

	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		p.mu.RLock()
		ma := p.agents[id]
		p.mu.RUnlock()
		if ma != nil {
			if err := p.refreshManagedAgentPersistentDevtoolsEnv(ma, id); err != nil {
				slog.Warn("devtools persistent env refresh failed", "agent_id", id, "error", err)
			}
		}
	}
}
