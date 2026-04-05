package control

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// DevtoolsSecretMaskedRow is returned by ListDevtoolsSecretsMasked (values are never plaintext).
type DevtoolsSecretMaskedRow struct {
	ID          string    `json:"id"`
	Scope       string    `json:"scope"`
	TeamID      string    `json:"team_id,omitempty"`
	AgentID     string    `json:"agent_id,omitempty"`
	SecretKey   string    `json:"secret_key"`
	MaskedValue string    `json:"masked_value"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (p *Plane) ListDevtoolsSecretsMasked(ctx context.Context) ([]DevtoolsSecretMaskedRow, error) {
	if strings.TrimSpace(p.cfg.SecretsMasterKey) == "" {
		return nil, fmt.Errorf("secrets storage is not configured")
	}
	if p.cfg.PGStore == nil || p.cfg.PGStore.DevtoolsSecrets == nil {
		return nil, fmt.Errorf("devtools secrets store is not available")
	}
	rows, err := p.cfg.PGStore.DevtoolsSecrets.ListAll(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]DevtoolsSecretMaskedRow, 0, len(rows))
	master := strings.TrimSpace(p.cfg.SecretsMasterKey)
	for _, r := range rows {
		plain, err := decryptAgentSecretsBlob(master, r.ValueEnc)
		if err != nil {
			return nil, fmt.Errorf("decrypt devtools secret row %s: %w", r.ID, err)
		}
		out = append(out, DevtoolsSecretMaskedRow{
			ID:          r.ID,
			Scope:       r.Scope,
			TeamID:      r.TeamID,
			AgentID:     r.AgentID,
			SecretKey:   r.SecretKey,
			MaskedValue: maskSecretPreview(string(plain)),
			CreatedAt:   r.CreatedAt,
			UpdatedAt:   r.UpdatedAt,
		})
	}
	return out, nil
}

func (p *Plane) UpsertScopedDevtoolsSecret(ctx context.Context, scope, teamID, agentID, key, value string) (string, error) {
	if strings.TrimSpace(p.cfg.SecretsMasterKey) == "" {
		return "", fmt.Errorf("secrets storage is not configured")
	}
	if p.cfg.PGStore == nil || p.cfg.PGStore.DevtoolsSecrets == nil {
		return "", fmt.Errorf("devtools secrets store is not available")
	}
	if err := validateDevtoolsSecretKey(key); err != nil {
		return "", err
	}
	if err := validateDevtoolsSecretValue(value); err != nil {
		return "", err
	}
	scope = strings.TrimSpace(scope)
	switch scope {
	case "global":
		teamID, agentID = "", ""
	case "team":
		teamID = strings.TrimSpace(teamID)
		if teamID == "" {
			return "", fmt.Errorf("team_id is required for team scope")
		}
		agentID = ""
	case "agent":
		agentID = strings.TrimSpace(agentID)
		if agentID == "" {
			return "", fmt.Errorf("agent_id is required for agent scope")
		}
		teamID = ""
	default:
		return "", fmt.Errorf("invalid scope %q", scope)
	}
	blob, err := encryptAgentSecretsBlob(p.cfg.SecretsMasterKey, []byte(value))
	if err != nil {
		return "", err
	}
	id, err := p.cfg.PGStore.DevtoolsSecrets.Upsert(ctx, scope, teamID, agentID, key, blob)
	if err != nil {
		return "", err
	}
	if scope == "global" {
		if err := ApplyGhostProcessEnvFromKeyValue(key, value); err != nil {
			return "", err
		}
	}
	p.RefreshDevtoolsEnvAfterScopedSecretChange(ctx, scope, teamID, agentID)
	return id, nil
}

func (p *Plane) DeleteDevtoolsSecretByID(ctx context.Context, id string) error {
	if p.cfg.PGStore == nil || p.cfg.PGStore.DevtoolsSecrets == nil {
		return fmt.Errorf("devtools secrets store is not available")
	}
	scope, teamID, agentID, err := p.cfg.PGStore.DevtoolsSecrets.Delete(ctx, id)
	if err != nil {
		return err
	}
	p.RefreshDevtoolsEnvAfterScopedSecretChange(ctx, scope, teamID, agentID)
	return nil
}
